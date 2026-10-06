// Package device keeps the device registry: identity, API keys, playlists and telemetry.
package device

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Spec is the configured identity of a device (the `devices:` entries, and auto-registered ones).
type Spec struct {
	ID          string   `yaml:"id" json:"id"`
	MAC         string   `yaml:"mac" json:"mac"`
	APIKey      string   `yaml:"api_key" json:"-"` // optional; a key you choose, for clients that cannot call /api/setup
	Profile     string   `yaml:"profile" json:"profile"`
	Refresh     int      `yaml:"refresh" json:"refresh"` // seconds between wakes
	Playlist    []string `yaml:"playlist" json:"playlist"`
	BatteryMinV float64  `yaml:"battery_min_v" json:"-"` // for estimating percent from volts
	BatteryMaxV float64  `yaml:"battery_max_v" json:"-"`
}

// Telemetry is what a device reports about itself on each wake.
type Telemetry struct {
	Volts   *float64 `json:"battery_voltage,omitempty"`
	Percent *float64 `json:"battery_percent,omitempty"`
	RSSI    *int     `json:"rssi,omitempty"`
	FW      string   `json:"fw_version,omitempty"`
	Board   string   `json:"board,omitempty"` // hardware family the firmware was built for, e.g. esp8266
}

// Device is a snapshot of one device. The API key is never serialized.
type Device struct {
	Spec
	Key           string    `json:"-"`
	Friendly      string    `json:"friendly_id"`
	Auto          bool      `json:"auto_registered"`
	LastSeen      time.Time `json:"last_seen"`
	Screen        string    `json:"screen"`
	Override      string    `json:"override,omitempty"`
	OverrideUntil time.Time `json:"override_until,omitempty"`
	Telemetry
}

type entry struct {
	Device
	idx   int
	reset bool
}

type persisted struct {
	Keys       map[string]string `json:"keys"`     // generated api keys by device id
	Friendly   map[string]string `json:"friendly"` // friendly ids by device id
	Registered []Spec            `json:"registered"`
	Auto       map[string]string `json:"auto_keys"` // api keys of auto-registered devices
}

// Options configure auto-registration.
type Options struct {
	Auto            bool
	DefaultProfile  string
	DefaultPlaylist []string
	DefaultRefresh  int
	// ProfileOK reports whether a profile name exists.
	ProfileOK func(string) bool
}

// Registry is safe for concurrent use.
type Registry struct {
	mu    sync.Mutex
	path  string
	opt   Options
	devs  map[string]*entry
	byKey map[string]string
	byMAC map[string]string
	state persisted
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidID reports whether s is a well-formed device or tracker id.
func ValidID(s string) bool { return idRe.MatchString(s) }


// NormalizeMAC returns AA:BB:CC:DD:EE:FF for any common spelling, or false.
func NormalizeMAC(s string) (string, bool) {
	s = strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(strings.ToUpper(s))
	if len(s) != 12 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	var parts []string
	for i := 0; i < 12; i += 2 {
		parts = append(parts, s[i:i+2])
	}
	return strings.Join(parts, ":"), true
}

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Open builds the registry from configured specs plus whatever was persisted at path.
func Open(path string, specs []Spec, opt Options) (*Registry, error) {
	r := &Registry{
		path: path, opt: opt,
		devs: map[string]*entry{}, byKey: map[string]string{}, byMAC: map[string]string{},
		state: persisted{Keys: map[string]string{}, Friendly: map[string]string{}, Auto: map[string]string{}},
	}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &r.state); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		if r.state.Keys == nil {
			r.state.Keys = map[string]string{}
		}
		if r.state.Friendly == nil {
			r.state.Friendly = map[string]string{}
		}
		if r.state.Auto == nil {
			r.state.Auto = map[string]string{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, s := range specs {
		key := s.APIKey
		if key == "" {
			if key = r.state.Keys[s.ID]; key == "" {
				key = randToken(18)
				r.state.Keys[s.ID] = key
			}
		}
		if err := r.add(s, key, false); err != nil {
			return nil, err
		}
	}
	for _, s := range r.state.Registered {
		if _, ok := r.devs[s.ID]; ok {
			continue // configured explicitly since it was auto-registered
		}
		if opt.ProfileOK != nil && !opt.ProfileOK(s.Profile) {
			s.Profile = opt.DefaultProfile
		}
		if err := r.add(s, r.state.Auto[s.ID], true); err != nil {
			return nil, fmt.Errorf("persisted device %s: %w", s.ID, err)
		}
	}
	return r, r.save()
}

func (r *Registry) add(s Spec, key string, auto bool) error {
	if !idRe.MatchString(s.ID) {
		return fmt.Errorf("device id %q must be lowercase letters, digits, - or _ (max 32)", s.ID)
	}
	if _, dup := r.devs[s.ID]; dup {
		return fmt.Errorf("duplicate device id %q", s.ID)
	}
	if s.MAC != "" {
		mac, ok := NormalizeMAC(s.MAC)
		if !ok {
			return fmt.Errorf("device %s: invalid mac %q", s.ID, s.MAC)
		}
		if other, dup := r.byMAC[mac]; dup {
			return fmt.Errorf("device %s: mac %s already used by %s", s.ID, mac, other)
		}
		s.MAC = mac
		r.byMAC[mac] = s.ID
	}
	if other, dup := r.byKey[key]; dup {
		return fmt.Errorf("device %s: api_key already used by %s", s.ID, other)
	}
	fid := r.state.Friendly[s.ID]
	if fid == "" {
		b := make([]byte, 3)
		_, _ = rand.Read(b)
		fid = strings.ToUpper(hex.EncodeToString(b))
		r.state.Friendly[s.ID] = fid
	}
	r.byKey[key] = s.ID
	r.devs[s.ID] = &entry{Device: Device{Spec: s, Key: key, Friendly: fid, Auto: auto}}
	return nil
}

func (r *Registry) save() error {
	if r.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(r.state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

// Register adds an auto-registered device for mac (if enabled) or returns the existing one.
func (r *Registry) Register(mac, profile string) (Device, error) {
	mac, ok := NormalizeMAC(mac)
	if !ok {
		return Device{}, errors.New("invalid mac address")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.byMAC[mac]; ok {
		return r.devs[id].Device, nil
	}
	if !r.opt.Auto {
		return Device{}, errors.New("unknown device and auto_register is off")
	}
	if profile == "" || r.opt.ProfileOK != nil && !r.opt.ProfileOK(profile) {
		profile = r.opt.DefaultProfile
	}
	s := Spec{
		ID: "dev-" + strings.ToLower(strings.ReplaceAll(mac[9:], ":", "")), MAC: mac, Profile: profile,
		Refresh: r.opt.DefaultRefresh, Playlist: append([]string(nil), r.opt.DefaultPlaylist...),
	}
	key := randToken(18)
	if err := r.add(s, key, true); err != nil {
		return Device{}, err
	}
	r.state.Registered = append(r.state.Registered, s)
	r.state.Auto[s.ID] = key
	if err := r.save(); err != nil {
		return Device{}, err
	}
	return r.devs[s.ID].Device, nil
}

// ByKey finds a device by its access token.
func (r *Registry) ByKey(key string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byKey[key]
	if !ok || key == "" {
		return Device{}, false
	}
	return r.devs[id].Device, true
}

// ByMAC finds a device by hardware address (any spelling).
func (r *Registry) ByMAC(mac string) (Device, bool) {
	mac, ok := NormalizeMAC(mac)
	r.mu.Lock()
	defer r.mu.Unlock()
	id, found := r.byMAC[mac]
	if !ok || !found {
		return Device{}, false
	}
	return r.devs[id].Device, true
}

// Get returns a device by id.
func (r *Registry) Get(id string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return Device{}, false
	}
	return e.Device, true
}

// List returns all devices sorted by id.
func (r *Registry) List() []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Device, 0, len(r.devs))
	for _, e := range r.devs {
		out = append(out, e.Device)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Next picks the screen for this wake and advances the playlist (an active override does not advance it).
func (r *Registry) Next(id string, now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok || len(e.Playlist) == 0 {
		return "", false
	}
	if e.Override != "" && now.Before(e.OverrideUntil) {
		e.Screen = e.Override
		return e.Screen, true
	}
	e.Override = ""
	e.Screen = e.Playlist[e.idx%len(e.Playlist)]
	e.idx++
	return e.Screen, true
}

// Peek returns the screen currently shown without advancing.
func (r *Registry) Peek(id string, now time.Time) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok || len(e.Playlist) == 0 {
		return "", false
	}
	if e.Override != "" && now.Before(e.OverrideUntil) {
		return e.Override, true
	}
	if e.idx == 0 {
		return e.Playlist[0], true
	}
	return e.Playlist[(e.idx-1)%len(e.Playlist)], true
}

// Touch records telemetry from a wake and returns the updated snapshot.
func (r *Registry) Touch(id string, t Telemetry, now time.Time) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return Device{}, false
	}
	e.LastSeen = now
	if t.FW != "" {
		e.FW = t.FW
	}
	if t.Board != "" {
		e.Board = t.Board
	}
	e.RSSI = t.RSSI
	e.Volts = t.Volts
	e.Percent = t.Percent
	if e.Percent == nil && e.Volts != nil {
		p := EstimatePercent(*e.Volts, e.BatteryMinV, e.BatteryMaxV)
		e.Percent = &p
	}
	return e.Device, true
}

// EstimatePercent maps a cell voltage to 0-100 linearly (defaults: 3.3 V empty, 4.2 V full).
func EstimatePercent(v, minV, maxV float64) float64 {
	if minV == 0 {
		minV = 3.3
	}
	if maxV == 0 {
		maxV = 4.2
	}
	p := (v - minV) / (maxV - minV) * 100
	switch {
	case p < 0:
		return 0
	case p > 100:
		return 100
	}
	return float64(int(p + 0.5))
}

// SetOverride pins a screen on a device until the duration passes.
func (r *Registry) SetOverride(id, screen string, d time.Duration, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return false
	}
	e.Override, e.OverrideUntil = screen, now.Add(d)
	return true
}

// ClearOverride removes a pinned screen.
func (r *Registry) ClearOverride(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return false
	}
	e.Override, e.OverrideUntil = "", time.Time{}
	return true
}

// SetReset asks the device to wipe its Wi-Fi and key on its next wake (one-shot).
func (r *Registry) SetReset(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return false
	}
	e.reset = true
	return true
}

// TakeReset returns and clears the pending reset flag.
func (r *Registry) TakeReset(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.devs[id]
	if !ok {
		return false
	}
	v := e.reset
	e.reset = false
	return v
}
