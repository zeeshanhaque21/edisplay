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
