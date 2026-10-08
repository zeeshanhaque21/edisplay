// Command edisplayd serves e-paper dashboards to TRMNL-protocol devices from Home Assistant data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // zone database for minimal containers

	"edisplay/internal/api"
	"edisplay/internal/calendar"
	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
	"edisplay/internal/render"
	"edisplay/internal/scribe"
	"edisplay/internal/weather"
)

var version = "dev"

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to the YAML config")
	check := flag.Bool("check", false, "validate the config and exit")
	showVersion := flag.Bool("version", false, "print the version and exit")
	health := flag.String("health", "", "probe this URL (a /healthz) and exit 0 if it answers 200; for container healthchecks")
	flag.Parse()
	if *health != "" {
		os.Exit(probe(*health))
	}
	if *showVersion {
		fmt.Println(version)
		return
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log, *cfgPath, *check); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// probe is a healthcheck for images that have no shell or curl.
func probe(url string) int {
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(url)
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

type dataSource interface {
	render.Data
	api.Publisher
}

type offlineSource struct{ hass.Offline }

func (offlineSource) PublishState(context.Context, string, string, map[string]any) error {
	return hass.ErrNotConfigured
}

func run(log *slog.Logger, cfgPath string, checkOnly bool) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("%s: %w", cfgPath, err)
	}
	if checkOnly {
		fmt.Printf("%s ok: %d screens, %d devices, %d profiles\n", cfgPath, len(cfg.Screens), len(cfg.Devices), len(cfg.AllProfiles))
		return nil
	}

	var src dataSource
	switch {
	case cfg.HA.Demo:
		src = hass.Demo{}
		log.Warn("homeassistant.demo is on: showing fake data")
	case cfg.HA.URL != "":
		c := hass.New(cfg.HA.URL, cfg.HA.Token)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		tz, err := c.Config(ctx)
		cancel()
		if err != nil {
			log.Warn("cannot reach home assistant yet; screens will show -- until it answers", "err", err)
		} else if cfg.Timezone == "" && tz != "" {
			if loc, lerr := time.LoadLocation(tz); lerr == nil {
				cfg.Loc = loc
				log.Info("using home assistant time zone", "zone", tz)
			}
		}
		src = c
	default:
		src = offlineSource{}
		log.Warn("homeassistant is not configured: only static text and clock widgets will work")
	}
	if cfg.AdminToken == "" {
		log.Warn("admin_token is empty: /api/devices and /preview are open to your whole network")
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}
	reg, err := device.Open(filepath.Join(cfg.DataDir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile,
		DefaultPlaylist: cfg.DefaultPlaylist, DefaultRefresh: cfg.DefaultRefresh,
		ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		return err
	}

	srvAPI, scribeReconciler, err := buildRuntime(cfg, reg, src, log)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srvAPI.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// Reconcile interactive timers on a slow ticker so a running timer expires
	// at its deadline independently of any Kindle poll. When a Focus Log
	// reconciler is wired, the same ticker drains each device's durable outbox
	// into the owned Focus Log calendar.
	stopReconcile := make(chan struct{})
	if cfg.Interactive.Enabled {
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			interval := reconcileInterval(cfg)
			var lastOutbox time.Time
			for {
				select {
				case <-stopReconcile:
					return
				case now := <-t.C:
					srvAPI.ReconcileAll()
					if scribeReconciler != nil && now.Sub(lastOutbox) >= interval {
						lastOutbox = now
						// One bounded pass per interval; no sleeping inside.
						ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
						scribeReconciler.RunOnce(ctx)
						cancel()
					}
				}
			}
		}()
	}
	log.Info("listening", "addr", cfg.Listen, "version", version, "screens", len(cfg.Screens), "devices", len(cfg.Devices))

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errc:
		close(stopReconcile)
		return err
	case <-stop:
	}
	close(stopReconcile)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// reconcileInterval is how often the Focus Log outbox is drained. Zero in
// configuration means the built-in default of 60s; the reconciler never sleeps
// itself, the caller controls cadence.
func reconcileInterval(cfg *config.Config) time.Duration {
	if s := cfg.Interactive.ReconcileIntervalSeconds; s > 0 {
		return time.Duration(s) * time.Second
	}
	return 60 * time.Second
}

// buildRuntime constructs the HTTP server and, when configured, the interactive
// Scribe providers and Focus Log reconciler. It is the single seam run() calls,
// so the runtime wiring is exercised by tests over the real server and routes.
//
// The calendar and climate sources are INDEPENDENT opt-ins. A configured climate
// entity wires the thermostat even when no calendar credential exists (the
// documented example config), and a rejected calendar credential never disables
// an otherwise valid climate provider. A nil provider stays an honest
// unavailable section, never a fabricated success. Nothing here reads or emits a
// device key, admin token or provider credential.
func buildRuntime(cfg *config.Config, reg *device.Registry, src dataSource, log *slog.Logger) (*api.Server, *scribe.Reconciler, error) {
	srvAPI := api.New(cfg, reg, src, publisher(src, cfg), log)
	rec := wireScribe(log, cfg, srvAPI)
	return srvAPI, rec, nil
}

// publisher returns the telemetry publisher only when HA is a real source.
func publisher(src dataSource, cfg *config.Config) api.Publisher {
	if cfg.HA.PublishTelemetry && !cfg.HA.Demo && cfg.HA.URL != "" {
		return src
	}
	return nil
}

// wireScribe builds the optional Calendar and climate adapters and the Focus Log
// reconciler, installing the providers on the server. It returns nil when no
// provider is configured, so the caller skips the outbox pass.
//
// Failure discipline: each source fails CLOSED and INDEPENDENTLY. The calendar
// credential is validated (scopes, account, file mode) at load; any error leaves
// the calendar provider unwired rather than half-wired, and does NOT disable the
// thermostat. The thermostat is wired only when Home Assistant itself is
// configured and a climate entity is named. Neither path ever reads a device key
// or admin token.
func wireScribe(log *slog.Logger, cfg *config.Config, srvAPI *api.Server) *scribe.Reconciler {
	in := cfg.Interactive
	if !in.Enabled {
		return nil
	}

	var calProvider api.CalendarProvider
	var focus *calendar.FocusLog
	if in.CalendarCredential != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cc, err := scribe.LoadCalendarCredentials(ctx, scribe.CredentialOptions{
			Path:            in.CalendarCredential,
			ClientID:        in.CalendarClientID,
			ClientSecret:    in.CalendarClientSecret,
			BaseURL:         in.CalendarAPIBase,
			ExpectedAccount: in.CalendarAccount,
		})
		cancel()
		if err != nil {
			log.Error("calendar credential rejected; calendar stays unavailable", "err", err)
		} else {
			adapter, aerr := scribe.NewAdapter(cc, scribe.Options{Calendars: in.Calendars, Loc: in.Loc})
			if aerr != nil {
				log.Error("calendar adapter could not be built; calendar stays unavailable", "err", aerr)
			} else {
				calProvider = adapter
				focus = calendar.NewFocusLog(cc)
			}
		}
	}

	// The climate provider is INDEPENDENT of the calendar source. A nil calendar
	// client is accepted here: the adapter serves the thermostat on its own.
	var thProvider api.ThermostatProvider
	if in.ClimateEntity != "" && !cfg.HA.Demo && cfg.HA.URL != "" {
		climate := hass.NewClimate(hass.New(cfg.HA.URL, cfg.HA.Token), in.ClimateEntity)
		adapter, aerr := scribe.NewAdapter(nil, scribe.Options{Climate: climate, Loc: in.Loc})
		if aerr != nil {
			log.Error("climate adapter could not be built; thermostat stays unavailable", "err", aerr)
		} else {
			thProvider = adapter
		}
	}

	if calProvider != nil || thProvider != nil {
		srvAPI.SetProviders(calProvider, thProvider)
	}
	if w := in.Weather; w != nil {
		wc, werr := weather.New(weather.Options{Latitude: w.Latitude, Longitude: w.Longitude, Label: w.Label, Unit: w.Unit})
		if werr != nil {
			log.Error("weather could not be built; weather stays unavailable", "err", werr)
		} else {
			srvAPI.SetWeather(wc)
		}
	}
	// Focus Log sync is OFF until the operator explicitly provisions a Focus Log
	// calendar id. Without an explicit id, no Focus Log calendar is created and
	// nothing is written, so the device beta cannot write user-visible Calendar
	// state before the operator opts in. Persistent local Pomodoro recording
	// continues regardless; only the remote Focus Log write is gated.
	if in.FocusLogCalendar == "" {
		log.Info("focus log sync off; set interactive.focus_log_calendar to provision it")
		return nil
	}
	if focus == nil {
		// No focus writer means nothing to drain; the reconciler is not started.
		return nil
	}
	focus.SetCalendarID(in.FocusLogCalendar)
	rec, err := scribe.NewReconciler(srvAPI, focus, scribe.ReconcilerOptions{Log: log})
	if err != nil {
		log.Error("focus reconciler could not be built; Focus Log sync stays off", "err", err)
		return nil
	}
	log.Info("focus log reconciler enabled", "interval", reconcileInterval(cfg).String())
	return rec
}
