package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
)

// interactiveYAML is a minimal config with the interactive block enabled and a
// single allowlisted Scribe device plus three trackers.
const interactiveYAML = `
homeassistant: {demo: true}
data_dir: %s
interactive:
  enabled: true
  devices: [scribe]
  timezone: America/Los_Angeles
  climate_entity: climate.thermostat
  calendars: [primary, partner, family]
  focus_minutes: 25
  break_minutes: 5
  max_session_minutes: 25 # the pre-overtime tests expect a session to end at its planned length
  trackers:
    - {id: alpha, name: Alpha}
    - {id: bravo, name: Bravo}
    - {id: charlie, name: Charlie}
devices:
  - id: scribe
    mac: "AA:BB:CC:DD:EE:10"
    api_key: scribe-key-123456
    profile: scribe
    playlist: [home]
screens:
  home: {root: {type: text, text: hi}}
`

type ienv struct {
	srv     *httptest.Server
	api     *Server
	dataDir string
}

// fakeClock is an injectable clock for deterministic timer tests.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func setupInteractive(t *testing.T) *ienv { return setupInteractiveClock(t, nil) }

func setupInteractiveClock(t *testing.T, clk *fakeClock) *ienv {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte(fmt.Sprintf(interactiveYAML, dir)))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatal(err)
	}
	a := New(cfg, reg, hass.Demo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.async = func(f func()) { f() }
	if clk != nil {
		a.now = clk.now
		a.dash.clock = clk.now
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return &ienv{srv: srv, api: a, dataDir: dir}
}

func (e *ienv) req(t *testing.T, method, path, key, body string) (int, map[string]any) {
	t.Helper()
	r, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Access-Token", key)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("decode %s %s: %v (%s)", method, path, err, b)
		}
	}
	return resp.StatusCode, out
}

// TestDashboardRequiresAllowlist proves a valid key that is NOT on the
// interactive allowlist is rejected, and no key at all is unauthorized.
func TestDashboardRequiresAllowlist(t *testing.T) {
	e := setupInteractive(t)
	// Unknown key.
	if code, _ := e.req(t, "GET", "/api/dashboard", "nope", ""); code != http.StatusUnauthorized {
		t.Fatalf("unknown key status = %d, want 401", code)
	}
	// An auto-registered device is not interactive.
	code, body := e.req(t, "GET", "/api/setup", "", "")
	_ = body
	_ = code
	r, _ := http.NewRequest("GET", e.srv.URL+"/api/setup", nil)
	r.Header.Set("ID", "AA:BB:CC:DD:EE:99")
	r.Header.Set("Model", "scribe")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	var reg map[string]any
	json.NewDecoder(resp.Body).Decode(&reg)
	resp.Body.Close()
	key, _ := reg["api_key"].(string)
	if key == "" {
		t.Fatal("auto-registration should return a key for a non-interactive device")
	}
	if code, _ := e.req(t, "GET", "/api/dashboard", key, ""); code != http.StatusForbidden {
		t.Fatalf("non-allowlisted key status = %d, want 403", code)
	}
}

// TestSetupRefusesInteractiveKey proves setup never leaks a privileged key.
func TestSetupRefusesInteractiveKey(t *testing.T) {
	e := setupInteractive(t)
	// Give the allowlisted device a MAC so /api/setup would find it.
	r, _ := http.NewRequest("GET", e.srv.URL+"/api/setup", nil)
	r.Header.Set("ID", "AA:BB:CC:DD:EE:10")
	r.Header.Set("Model", "scribe")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reg map[string]any
	json.NewDecoder(resp.Body).Decode(&reg)
	if reg["api_key"] != nil {
		t.Fatalf("setup leaked a key for an interactive device: %v", reg["api_key"])
	}
}

// TestTimerEndToEndHTTP drives start/pause/resume/stop over real HTTP and then
// reopens the store to prove persistence.
func TestTimerEndToEndHTTP(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	e := setupInteractiveClock(t, clk)
	key := "scribe-key-123456"

	code, snap := e.req(t, "GET", "/api/dashboard", key, "")
	if code != 200 {
		t.Fatalf("GET dashboard = %d", code)
	}
	rev := int64(snap["revision"].(float64))

	post := func(action string, extra string) (int, map[string]any) {
		body := fmt.Sprintf(`{"action":%q,"revision":%d,"request_id":"%s"%s}`, action, rev, action+"-1", extra)
		code, out := e.req(t, "POST", "/api/dashboard/timer", key, body)
		if code == 200 {
			rev = int64(out["revision"].(float64))
		}
		return code, out
	}

	if code, out := post("start", `,"name":"Ship the report"`); code != 200 {
		t.Fatalf("start = %d %v", code, out)
	}
	clk.t = clk.t.Add(5 * time.Minute)
	if code, out := post("pause", ""); code != 200 {
		t.Fatalf("pause = %d %v", code, out)
	}
	clk.t = clk.t.Add(2 * time.Minute) // paused time must not accumulate
	if code, out := post("resume", ""); code != 200 {
		t.Fatalf("resume = %d %v", code, out)
	}
	clk.t = clk.t.Add(3 * time.Minute)
	code, out := post("stop", "")
	if code != 200 {
		t.Fatalf("stop = %d %v", code, out)
	}
	fl := out["focus_log"].(map[string]any)
	if len(fl["entries"].([]any)) != 1 {
		t.Fatalf("ledger entries = %v", fl["entries"])
	}

	// The durable file must exist on disk under the data dir.
	statePath := filepath.Join(e.dataDir, "dashboard", "scribe.json")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	// Reopen a fresh server against the same data dir and confirm recovery.
	reg, err := device.Open(filepath.Join(e.dataDir, "state.json"), e.api.cfg.Devices, device.Options{
		Auto: true, DefaultProfile: "og", DefaultPlaylist: []string{"home"}, DefaultRefresh: 900,
		ProfileOK: func(string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	a2 := New(e.api.cfg, reg, hass.Demo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv2 := httptest.NewServer(a2.Handler())
	defer srv2.Close()
	r, _ := http.NewRequest("GET", srv2.URL+"/api/dashboard", nil)
	r.Header.Set("Access-Token", key)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	var snap2 map[string]any
	json.NewDecoder(resp.Body).Decode(&snap2)
	resp.Body.Close()
	if len(snap2["focus_log"].(map[string]any)["entries"].([]any)) != 1 {
		t.Fatal("ledger did not survive a server restart")
	}
}

func TestTimerStaleRevisionIsConflict(t *testing.T) {
	e := setupInteractive(t)
	key := "scribe-key-123456"
	body := `{"action":"start","revision":999,"request_id":"r1","name":"x"}`
	code, out := e.req(t, "POST", "/api/dashboard/timer", key, body)
	if code != http.StatusConflict {
		t.Fatalf("stale revision = %d, want 409 (%v)", code, out)
	}
	errObj, _ := out["error"].(map[string]any)
	if errObj["code"] != "conflict" {
		t.Fatalf("error code = %v, want conflict", errObj["code"])
	}
}

func TestTimerMalformedAndOversize(t *testing.T) {
	e := setupInteractive(t)
	key := "scribe-key-123456"
	if code, _ := e.req(t, "POST", "/api/dashboard/timer", key, `{"action":"start",}`); code != http.StatusBadRequest {
		t.Fatalf("malformed = %d, want 400", code)
	}
	if code, _ := e.req(t, "POST", "/api/dashboard/timer", key, `{"action":"bogus","revision":0}`); code != http.StatusBadRequest {
		t.Fatalf("bad action = %d, want 400", code)
	}
	big := `{"action":"start","name":"` + strings.Repeat("a", 40<<10) + `"}`
	if code, _ := e.req(t, "POST", "/api/dashboard/timer", key, big); code != http.StatusRequestEntityTooLarge && code != http.StatusBadRequest {
		t.Fatalf("oversize = %d, want 413 or 400", code)
	}
	// Unknown field must be rejected.
	if code, _ := e.req(t, "POST", "/api/dashboard/timer", key, `{"action":"start","evil":true}`); code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", code)
	}
}

func TestTrackerCheckInDisabledByDefault(t *testing.T) {
	e := setupInteractive(t)
	key := "scribe-key-123456"
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev := int64(snap["revision"].(float64))
	body := fmt.Sprintf(`{"request_id":"c1","revision":%d,"tracker_id":"alpha","date":"2026-01-02","on_track":true}`, rev)
	code, out := e.req(t, "POST", "/api/dashboard/trackers/check-in", key, body)
	if code != http.StatusBadRequest {
		t.Fatalf("disabled check-in = %d, want 400 (%v)", code, out)
	}
	// Trackers must report unconfigured with nil days.
	tr := snap["trackers"].(map[string]any)
	if tr["configured"].(bool) {
		t.Fatal("trackers should start unconfigured")
	}
}

func TestProviderRoutesUnavailableButSecure(t *testing.T) {
	e := setupInteractive(t)
	key := "scribe-key-123456"
	// Unauthenticated provider call is rejected before anything else.
	if code, _ := e.req(t, "POST", "/api/dashboard/thermostat", "", `{}`); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated thermostat = %d, want 401", code)
	}
	// Authenticated but unwired -> 503 unavailable, never fake data.
	code, out := e.req(t, "POST", "/api/dashboard/thermostat", key, `{}`)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("thermostat = %d, want 503 (%v)", code, out)
	}
	if _, ok := out["indoor_temperature"]; ok {
		t.Fatal("unavailable thermostat must not fabricate a temperature")
	}
	if code, _ := e.req(t, "GET", "/api/dashboard/calendar/events/abc?calendar_id=primary", key, ""); code != http.StatusServiceUnavailable {
		t.Fatalf("calendar event = %d, want 503", code)
	}
}

func TestDashboardUnavailablePlaceholders(t *testing.T) {
	e := setupInteractive(t)
	_, snap := e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	for _, field := range []string{"calendar", "thermostat", "weather", "picture"} {
		obj, ok := snap[field].(map[string]any)
		if !ok {
			t.Fatalf("%s missing", field)
		}
		if obj["status"] != "unavailable" {
			t.Fatalf("%s status = %v, want unavailable", field, obj["status"])
		}
	}
	if snap["timezone"] != "UTC" && snap["timezone"] == "" {
		t.Fatal("timezone must be set")
	}
}

func TestRateLimit(t *testing.T) {
	lim := newRateLimiter(3, time.Minute, func() time.Time { return time.Unix(1000, 0) })
	for i := 0; i < 3; i++ {
		if !lim.allow("d") {
			t.Fatalf("attempt %d should be allowed", i)
		}
	}
	if lim.allow("d") {
		t.Fatal("4th attempt should be rate limited")
	}
}

// TestExpiryRecoveryWithoutPolling proves a running timer expires at its
// deadline via the background reconciliation path, not a client read.
func TestExpiryRecoveryWithoutPolling(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	e := setupInteractiveClock(t, clk)
	key := "scribe-key-123456"
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev := int64(snap["revision"].(float64))
	body := fmt.Sprintf(`{"action":"start","revision":%d,"request_id":"s1","name":"Focus"}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, body); code != 200 {
		t.Fatalf("start = %d %v", code, out)
	}
	// Advance past the 25 minute deadline with no client polling at all.
	clk.t = clk.t.Add(30 * time.Minute)
	e.api.ReconcileAll()
	_, snap = e.req(t, "GET", "/api/dashboard", key, "")
	timer := snap["timer"].(map[string]any)
	if timer["status"] != "completed" {
		t.Fatalf("status = %v, want completed", timer["status"])
	}
	// The completed session is banked in the durable ledger and outbox, not in
	// the transient timer counter.
	log := snap["focus_log"].(map[string]any)
	entries := log["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("ledger entries = %d, want 1", len(entries))
	}
	if int(entries[0].(map[string]any)["focused_seconds"].(float64)) != 25*60 {
		t.Fatalf("banked focused = %v, want 1500", entries[0])
	}
	if int(log["pending_count"].(float64)) != 1 {
		t.Fatalf("pending_count = %v, want 1", log["pending_count"])
	}
}

// TestTrackersCheckInPersistsAcrossRestart is the required one-tracker
// check-in persistence smoke through close/reopen and a server restart.
func TestTrackersCheckInPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	yaml := fmt.Sprintf(interactiveYAMLNoTracker, dir)
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Interactive.CheckIns = true
	cfg.Interactive.PromptTime = "20:00"
	reg, _ := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{Auto: true, DefaultProfile: "og", DefaultPlaylist: []string{"home"}, DefaultRefresh: 900, ProfileOK: func(string) bool { return true }})
	a := New(cfg, reg, hass.Demo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	e := &ienv{srv: srv, api: a, dataDir: dir}
	key := "scribe-key-123456"

	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev := int64(snap["revision"].(float64))
	body := fmt.Sprintf(`{"request_id":"c1","revision":%d,"tracker_id":"alpha","date":"2026-01-02","on_track":true}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/trackers/check-in", key, body); code != 200 {
		t.Fatalf("check-in = %d %v", code, out)
	}
	// Duplicate must not count twice.
	snap2 := mustDashboard(t, e, key)
	rev = int64(snap2["revision"].(float64))
	dup := fmt.Sprintf(`{"request_id":"c2","revision":%d,"tracker_id":"alpha","date":"2026-01-02","on_track":false}`, rev)
	e.req(t, "POST", "/api/dashboard/trackers/check-in", key, dup)

	// Restart: a fresh server over the same data dir must recover the answer.
	reg2, _ := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{Auto: true, DefaultProfile: "og", DefaultPlaylist: []string{"home"}, DefaultRefresh: 900, ProfileOK: func(string) bool { return true }})
	a2 := New(cfg, reg2, hass.Demo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv2 := httptest.NewServer(a2.Handler())
	defer srv2.Close()
	e2 := &ienv{srv: srv2, api: a2, dataDir: dir}
	snap3 := mustDashboard(t, e2, key)
	items := snap3["trackers"].(map[string]any)["items"].([]any)
	var alpha map[string]any
	for _, it := range items {
		m := it.(map[string]any)
		if m["id"] == "alpha" {
			alpha = m
		}
	}
	answers := alpha["answers"].([]any)
	if len(answers) != 1 || answers[0].(map[string]any)["on_track"] != true {
		t.Fatalf("alpha answers after restart = %v", answers)
	}
}

// interactiveYAMLNoTracker omits the tracker config so a test can enable
// check-ins explicitly.
const interactiveYAMLNoTracker = `
homeassistant: {demo: true}
data_dir: %s
interactive:
  enabled: true
  devices: [scribe]
  timezone: America/Los_Angeles
  climate_entity: climate.thermostat
  calendars: [primary]
  trackers:
    - {id: alpha, name: Alpha}
    - {id: bravo, name: Bravo}
    - {id: charlie, name: Charlie}
devices:
  - id: scribe
    api_key: scribe-key-123456
    profile: scribe
    playlist: [home]
screens:
  home: {root: {type: text, text: hi}}
`

func mustDashboard(t *testing.T, e *ienv, key string) map[string]any {
	t.Helper()
	code, snap := e.req(t, "GET", "/api/dashboard", key, "")
	if code != 200 {
		t.Fatalf("dashboard = %d", code)
	}
	return snap
}

// TestTimerRequestIDReuseHTTP proves a reused request_id with a different body
// is a 409 conflict over HTTP, while an exact replay stays success even with a
// stale revision and after a restart.
func TestTimerRequestIDReuseHTTP(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	e := setupInteractiveClock(t, clk)
	key := "scribe-key-123456"
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev := int64(snap["revision"].(float64))

	first := fmt.Sprintf(`{"action":"start","revision":%d,"request_id":"r1","name":"Alpha"}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, first); code != 200 {
		t.Fatalf("first start = %d %v", code, out)
	}
	// Exact replay with the same body and the now-stale revision is safe.
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, first); code != 200 {
		t.Fatalf("exact replay = %d, want 200 (%v)", code, out)
	}
	// Same id, different body -> 409, not a silent no-op.
	changed := fmt.Sprintf(`{"action":"start","revision":%d,"request_id":"r1","name":"Beta"}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, changed); code != http.StatusConflict {
		t.Fatalf("body-change reuse = %d, want 409 (%v)", code, out)
	}
	// Same id, different action -> 409.
	otherAction := fmt.Sprintf(`{"action":"stop","revision":%d,"request_id":"r1"}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, otherAction); code != http.StatusConflict {
		t.Fatalf("action-change reuse = %d, want 409 (%v)", code, out)
	}
}

// TestDashboardReadLimiterProtectsPolling proves normal Kindle polling is never
// starved while a runaway GET loop is bounded, and that reads never consume the
// mutation budget.
func TestDashboardReadLimiterProtectsPolling(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	e := setupInteractiveClock(t, clk)
	key := "scribe-key-123456"
	// A realistic burst of polling within one minute is all accepted.
	for i := 0; i < 120; i++ {
		if code, _ := e.req(t, "GET", "/api/dashboard", key, ""); code != 200 {
			t.Fatalf("poll %d = %d, want 200", i, code)
		}
	}
	// Mutations still work: reads did not consume the mutation budget.
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev := int64(snap["revision"].(float64))
	body := fmt.Sprintf(`{"action":"start","revision":%d,"request_id":"m1","name":"Focus"}`, rev)
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key, body); code != 200 {
		t.Fatalf("mutation after reads = %d, want 200 (%v)", code, out)
	}
	// A pathological poller is eventually throttled rather than unbounded.
	throttled := false
	for i := 0; i < 700; i++ {
		if code, _ := e.req(t, "GET", "/api/dashboard", key, ""); code == http.StatusTooManyRequests {
			throttled = true
			break
		}
	}
	if !throttled {
		t.Fatal("runaway poller was never throttled")
	}
}

// TestDashboardTimezoneFromConfig proves the interactive store uses the
// contract timezone, not the host time.Local.
func TestDashboardTimezoneFromConfig(t *testing.T) {
	e := setupInteractive(t)
	key := "scribe-key-123456"
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	if got := snap["timezone"]; got != "America/Los_Angeles" {
		t.Fatalf("timezone = %v, want America/Los_Angeles", got)
	}
}
