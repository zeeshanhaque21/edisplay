// Package config loads and validates the YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"edisplay/internal/device"
	"edisplay/internal/render"
)

type HomeAssistant struct {
	URL              string `yaml:"url"`
	Token            string `yaml:"token"`
	PublishTelemetry bool   `yaml:"publish_telemetry"`
	Demo             bool   `yaml:"demo"` // fake data, no Home Assistant needed
}

// Interactive is the opt-in Scribe dashboard block. Everything is disabled
// until explicitly configured: no assumed tracker policy, prompt time or
// initial counts are enabled by default.
type Interactive struct {
	// Enabled turns on the /dashboard endpoints for allowlisted devices only.
	Enabled bool `yaml:"enabled"`
	// Devices is the allowlist of device IDs permitted to use /dashboard. A
	// device must both hold a valid key and appear here.
	Devices []string `yaml:"devices"`
	// ClimateEntity is the single allowlisted HA climate entity.
	ClimateEntity string `yaml:"climate_entity"`
	// Calendars is the allowlist of Google calendar IDs.
	Calendars []string `yaml:"calendars"`
	// FocusLogCalendar is the dedicated Focus Log calendar ID, if provisioned.
	FocusLogCalendar string `yaml:"focus_log_calendar"`

	// CalendarCredential is the operator-written, Calendar-only OAuth token
	// file the runtime reads once at startup. It is never a device credential
	// and is never serialized back into a response. Empty leaves the calendar
	// provider unwired (its routes stay an honest 503).
	CalendarCredential string `yaml:"calendar_credential"`
	// CalendarClientID and CalendarClientSecret are the server's own OAuth
	// client used only to refresh the Calendar token. They are separate from,
	// and never the same as, any device key or admin token.
	CalendarClientID     string `yaml:"calendar_client_id"`
	CalendarClientSecret string `yaml:"calendar_client_secret"`
	// CalendarAccount, when set, must match the token file's account so a
	// credential for the wrong account fails closed at startup.
	CalendarAccount string `yaml:"calendar_account"`
	// CalendarAPIBase overrides the Google Calendar API root. It exists so
	// tests can point the adapter at a fake server; production leaves it empty.
	CalendarAPIBase string `yaml:"calendar_api_base"`
	// ReconcileIntervalSeconds is how often the durable Focus Log outbox is
	// drained. Zero uses the built-in default. It never sleeps inside the
	// reconciler; the ticker lives in the command.
	ReconcileIntervalSeconds int `yaml:"reconcile_interval_seconds"`
	// Trackers names the trackers. Check-ins stay disabled until CheckIns is
	// true and initial counts are confirmed.
	Trackers []TrackerConf `yaml:"trackers"`
	// CheckIns explicitly enables tracker answers. false by default.
	CheckIns bool `yaml:"tracker_check_ins"`
	// PromptTime is the local evening prompt time. Empty until confirmed.
	PromptTime string `yaml:"tracker_prompt_time"`
	// FocusMinutes and BreakMinutes seed the default session durations.
	FocusMinutes int `yaml:"focus_minutes"`
	BreakMinutes int `yaml:"break_minutes"`
	// MaxSessionMinutes stops a timer nobody stopped (it counts overtime until then). Default 240.
	MaxSessionMinutes int `yaml:"max_session_minutes"`
	// Weather enables the dashboard weather box. It stays unavailable until a
	// location is configured; no location is ever assumed.
	Weather *WeatherConf `yaml:"weather"`
	// Timezone is the IANA zone used for all tracker local-date semantics. It
	// must be a real resolvable zone when interactive is enabled; the server
	// time.Local is never used for interactive devices because local-date
	// boundaries would then depend on the host, not the user's contract zone.
	Timezone string `yaml:"timezone"`

	// Loc is the resolved timezone location. It is set during validation and is
	// never serialized.
	Loc *time.Location `yaml:"-"`
}

// WeatherConf places the weather box. Unit is "F" (default) or "C".
type WeatherConf struct {
	Latitude  float64 `yaml:"latitude"`
	Longitude float64 `yaml:"longitude"`
	Label     string  `yaml:"label"`
	Unit      string  `yaml:"unit"`
}

// TrackerConf names one tracker. InitialDays is nil until the user confirms
// the starting count, so a counter is never seeded with an assumed value.
type TrackerConf struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	InitialDays *int   `yaml:"initial_days"`
}

// IsInteractiveDevice reports whether id is allowlisted for interactive calls.
func (c *Config) IsInteractiveDevice(id string) bool {
	if !c.Interactive.Enabled {
		return false
	}
	for _, d := range c.Interactive.Devices {
		if d == id {
			return true
		}
	}
	return false
}

// CalendarAllowed reports whether calID is on the interactive calendar list.
func (c *Config) CalendarAllowed(calID string) bool {
	for _, id := range c.Interactive.Calendars {
		if id == calID {
			return true
		}
	}
	return false
}

type Screen struct {
	Refresh  int                    `yaml:"refresh"` // overrides the device refresh while this screen is shown
	Root     render.Node            `yaml:"root"`
	Variants map[string]render.Node `yaml:"variants"` // per-profile layout, e.g. portrait vs landscape
}

type Config struct {
	Listen          string                    `yaml:"listen"`
	BaseURL         string                    `yaml:"base_url"`
	DataDir         string                    `yaml:"data_dir"`
	Timezone        string                    `yaml:"timezone"`
	AdminToken      string                    `yaml:"admin_token"`
	AutoRegister    bool                      `yaml:"auto_register"`
	DefaultProfile  string                    `yaml:"default_profile"`
	DefaultPlaylist []string                  `yaml:"default_playlist"`
	DefaultRefresh  int                       `yaml:"default_refresh"`
	HA              HomeAssistant             `yaml:"homeassistant"`
	Interactive     Interactive               `yaml:"interactive"`
	Profiles        map[string]render.Profile `yaml:"profiles"`
	Devices         []device.Spec             `yaml:"devices"`
	Screens         map[string]Screen         `yaml:"screens"`

	// Resolved by Load.
	AllProfiles map[string]render.Profile `yaml:"-"`
	Loc         *time.Location            `yaml:"-"`
}

const (
	MinRefresh = 30
	MaxRefresh = 86400
)

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv replaces ${VAR} outside YAML comments, so commented-out examples stay inert.
func expandEnv(b []byte) ([]byte, []string) {
	var missing []string
	lines := strings.Split(string(b), "\n")
	for i, line := range lines {
		code, comment := splitComment(line)
		code = envRe.ReplaceAllStringFunc(code, func(m string) string {
			name := envRe.FindStringSubmatch(m)[1]
			v, ok := os.LookupEnv(name)
			if !ok {
				missing = append(missing, name)
			}
			return v
		})
		lines[i] = code + comment
	}
	return []byte(strings.Join(lines, "\n")), missing
}

// splitComment splits at the first # that starts a comment: not inside quotes, and at the
// start of the line or after whitespace.
func splitComment(line string) (code, comment string) {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return line[:i], line[i:]
		}
	}
	return line, ""
}

// Load reads path, expands ${VARS}, parses strictly and validates.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse is Load for in-memory YAML.
func Parse(b []byte) (*Config, error) {
	b, missing := expandEnv(b)
	if len(missing) > 0 {
		return nil, fmt.Errorf("environment variables not set: %s", strings.Join(missing, ", "))
	}
	c := &Config{
		Listen: ":8080", DataDir: "./data", AutoRegister: true, DefaultProfile: "og",
		DefaultRefresh: 900, HA: HomeAssistant{PublishTelemetry: true},
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return c, c.validate()
}

func clampRefresh(name string, v int) (int, error) {
	if v == 0 {
		return 0, nil
	}
	if v < MinRefresh || v > MaxRefresh {
		return 0, fmt.Errorf("%s: refresh must be %d..%d seconds", name, MinRefresh, MaxRefresh)
	}
	return v, nil
}

func (c *Config) validate() error {
	if c.HA.URL == "" && c.HA.Token == "" && !c.HA.Demo {
		if t := os.Getenv("SUPERVISOR_TOKEN"); t != "" { // running as a Home Assistant add-on
			c.HA.URL, c.HA.Token = "http://supervisor/core", t
		}
	}
	if c.HA.URL != "" && c.HA.Token == "" {
		return errors.New("homeassistant.token is required when homeassistant.url is set")
	}
	if c.BaseURL != "" {
		u, err := url.Parse(c.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("base_url %q must look like http://192.168.1.10:8080", c.BaseURL)
		}
		if h := u.Hostname(); h == "localhost" || h == "0.0.0.0" || h == "::" || net.ParseIP(h).IsLoopback() {
			return fmt.Errorf("base_url %q points at this machine only; devices need the LAN address", c.BaseURL)
		}
		c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	}
	if c.Timezone == "" {
		c.Loc = time.Local
	} else {
		loc, err := time.LoadLocation(c.Timezone)
		if err != nil {
			return fmt.Errorf("timezone: %w", err)
		}
		c.Loc = loc
	}
	var err error
	if c.DefaultRefresh, err = clampRefresh("default_refresh", c.DefaultRefresh); err != nil {
		return err
	}
	if c.DefaultRefresh == 0 {
		c.DefaultRefresh = 900
	}

	c.AllProfiles = map[string]render.Profile{}
	for n, p := range render.Builtin {
		c.AllProfiles[n] = p
	}
	for n, p := range c.Profiles {
		c.AllProfiles[n] = p
	}
	for n, p := range c.AllProfiles {
		p.Name = n
		if err := p.Normalize(); err != nil {
			return err
		}
		c.AllProfiles[n] = p
	}
	if _, ok := c.AllProfiles[c.DefaultProfile]; !ok {
		return fmt.Errorf("default_profile %q is not a known profile", c.DefaultProfile)
	}

	if len(c.Screens) == 0 {
		return errors.New("define at least one screen under screens:")
	}
	names := make([]string, 0, len(c.Screens))
	for name, s := range c.Screens {
		names = append(names, name)
		if s.Refresh, err = clampRefresh("screens."+name, s.Refresh); err != nil {
			return err
		}
		c.Screens[name] = s
		if err := s.Root.Validate("screens." + name + ".root"); err != nil {
			return err
		}
		for prof, v := range s.Variants {
			if _, ok := c.AllProfiles[prof]; !ok {
				return fmt.Errorf("screens.%s.variants: unknown profile %q", name, prof)
			}
			v := v
			if err := v.Validate("screens." + name + ".variants." + prof); err != nil {
				return err
			}
		}
	}
	sort.Strings(names)
	if len(c.DefaultPlaylist) == 0 {
		c.DefaultPlaylist = names
	}
	if err := c.checkPlaylist("default_playlist", c.DefaultPlaylist); err != nil {
		return err
	}

	for i := range c.Devices {
		d := &c.Devices[i]
		where := fmt.Sprintf("devices[%d] (%s)", i, d.ID)
		if d.Profile == "" {
			d.Profile = c.DefaultProfile
		}
		if _, ok := c.AllProfiles[d.Profile]; !ok {
			return fmt.Errorf("%s: unknown profile %q", where, d.Profile)
		}
		if d.Refresh, err = clampRefresh(where, d.Refresh); err != nil {
			return err
		}
		if d.Refresh == 0 {
			d.Refresh = c.DefaultRefresh
		}
		if len(d.Playlist) == 0 {
			d.Playlist = c.DefaultPlaylist
		}
		if err := c.checkPlaylist(where+".playlist", d.Playlist); err != nil {
			return err
		}
		if d.APIKey != "" && len(d.APIKey) < 8 {
			return fmt.Errorf("%s: api_key must be at least 8 characters", where)
		}
	}
	return c.validateInteractive()
}

func (c *Config) validateInteractive() error {
	in := &c.Interactive
	if !in.Enabled {
		return nil
	}
	if len(in.Devices) == 0 {
		return errors.New("interactive.enabled is true but interactive.devices is empty")
	}
	// Resolve the dashboard timezone to a real IANA zone. time.Local is a host
	// detail, not a user contract, so interactive local-date semantics must not
	// fall back to it silently.
	tz := in.Timezone
	if tz == "" {
		return errors.New("interactive.enabled is true but interactive.timezone is empty")
	}
	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		return fmt.Errorf("interactive.timezone: %w", lerr)
	}
	if tz == "Local" {
		return errors.New("interactive.timezone must be a real IANA zone, not Local")
	}
	in.Loc = loc
	seen := map[string]bool{}
	for i, id := range in.Devices {
		if !device.ValidID(id) {
			return fmt.Errorf("interactive.devices[%d]: %q is not a valid device id", i, id)
		}
		if seen[id] {
			return fmt.Errorf("interactive.devices: duplicate id %q", id)
		}
		seen[id] = true
	}
	if in.FocusMinutes < 0 || in.FocusMinutes > 24*60 {
		return errors.New("interactive.focus_minutes must be 0..1440")
	}
	if in.MaxSessionMinutes < 0 || in.MaxSessionMinutes > 24*60 {
		return errors.New("interactive.max_session_minutes must be between 0 and 1440")
	}
	if in.BreakMinutes < 0 || in.BreakMinutes > 24*60 {
		return errors.New("interactive.break_minutes must be 0..1440")
	}
	if in.PromptTime != "" {
		// Local wall-clock time only; a timezone is implied by the server config.
		if _, err := time.Parse("15:04", in.PromptTime); err != nil {
			return fmt.Errorf("interactive.tracker_prompt_time must be HH:MM: %w", err)
		}
	}
	if w := in.Weather; w != nil {
		if w.Latitude < -90 || w.Latitude > 90 || w.Longitude < -180 || w.Longitude > 180 {
			return errors.New("interactive.weather: latitude/longitude out of range")
		}
		if w.Unit != "" && w.Unit != "F" && w.Unit != "C" {
			return errors.New("interactive.weather.unit must be F or C")
		}
	}
	tseen := map[string]bool{}
	for i, t := range in.Trackers {
		if !device.ValidID(t.ID) {
			return fmt.Errorf("interactive.trackers[%d]: %q is not a valid tracker id", i, t.ID)
		}
		if tseen[t.ID] {
			return fmt.Errorf("interactive.trackers: duplicate id %q", t.ID)
		}
		tseen[t.ID] = true
		if t.InitialDays != nil && *t.InitialDays < 0 {
			return fmt.Errorf("interactive.trackers[%d]: initial_days must be >= 0", i)
		}
	}
	if in.CheckIns && in.PromptTime == "" {
		return errors.New("interactive.tracker_check_ins requires tracker_prompt_time")
	}
	// A partially configured credential is a configuration mistake that would
	// otherwise fail opaquely at first request; refuse it at load time. Empty
	// everywhere is the honest "calendar not wired" state and is allowed.
	if in.CalendarCredential != "" {
		if (in.CalendarClientID == "") != (in.CalendarClientSecret == "") {
			return errors.New("interactive: calendar_client_id and calendar_client_secret must be set together")
		}
	}
	if in.ReconcileIntervalSeconds < 0 || in.ReconcileIntervalSeconds > 3600 {
		return errors.New("interactive.reconcile_interval_seconds must be 0..3600")
	}
	return nil
}

func (c *Config) checkPlaylist(where string, p []string) error {
	for _, s := range p {
		if _, ok := c.Screens[s]; !ok {
			return fmt.Errorf("%s: unknown screen %q", where, s)
		}
	}
	return nil
}

// Layout returns the root node to draw for a screen on a profile.
func (c *Config) Layout(screen, profile string) (*render.Node, int, bool) {
	s, ok := c.Screens[screen]
	if !ok {
		return nil, 0, false
	}
	if v, ok := s.Variants[profile]; ok {
		return &v, s.Refresh, true
	}
	return &s.Root, s.Refresh, true
}
