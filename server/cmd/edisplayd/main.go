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
	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
	"edisplay/internal/render"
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

	var pub api.Publisher
	if cfg.HA.PublishTelemetry && !cfg.HA.Demo && cfg.HA.URL != "" {
		pub = src
	}
	srvAPI := api.New(cfg, reg, src, pub, log)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srvAPI.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	// Reconcile interactive timers on a slow ticker so a running timer expires
	// at its deadline independently of any Kindle poll.
	stopReconcile := make(chan struct{})
	if cfg.Interactive.Enabled {
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-stopReconcile:
					return
				case <-t.C:
					srvAPI.ReconcileAll()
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
