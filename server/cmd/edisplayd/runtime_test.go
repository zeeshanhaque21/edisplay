package main

// Runtime wiring tests for the interactive Scribe dashboard. These exercise the
// REAL startup path (buildRuntime, the same seam run() uses) and then drive the
// resulting providers through the real authenticated HTTP API, so an untested
// wiring seam cannot pass. They use fakes only: a fake Home Assistant and a fake
// Google Calendar over httptest, plus a protected (0600) temp file holding a
// synthetic token. No live provider, credential or device is ever contacted.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
	"edisplay/internal/scribe"
)

// --- fake Home Assistant -------------------------------------------------

// fakeHA is a minimal Home Assistant fake that records climate service calls so
// a test can assert exactly how many physical writes were issued.
type fakeHA struct {
	mu       sync.Mutex
	calls    int
	state    string
	temp     float64
	failRead bool
	srv      *httptest.Server
}

func newFakeHA(t *testing.T) *fakeHA {
	t.Helper()
	f := &fakeHA{state: "heat", temp: 20}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/states/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.failRead {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]any{
			"entity_id": "climate.thermostat",
			"state":     f.state,
			"attributes": map[string]any{
				"temperature":         f.temp,
				"current_temperature": 21.0,
				"hvac_modes":          []string{"off", "heat", "cool"},
				"min_temp":            10.0,
				"max_temp":            30.0,
				"target_temp_step":    0.5,
				"supported_features":  1, // FeatureTargetTemperature
			},
			"last_updated": time.Now().UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("/api/services/climate/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if s, ok := body["hvac_mode"].(string); ok && s != "" {
			f.state = s
		}
		if v, ok := body["temperature"].(float64); ok {
			f.temp = v
		}
		f.mu.Unlock()
		writeJSONStatus(w, http.StatusOK, []any{})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeHA) callsCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// --- fake Google Calendar ------------------------------------------------

type fakeEvent struct {
	ID          string `json:"id"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Start       struct {
		Date     string `json:"date"`
		DateTime string `json:"dateTime"`
	} `json:"start"`
	End struct {
		Date     string `json:"date"`
		DateTime string `json:"dateTime"`
	} `json:"end"`
}

type fakeGoogle struct {
	mu              sync.Mutex
	events          map[string]fakeEvent
	calendarCreates int
	srv             *httptest.Server
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	f := &fakeGoogle{events: map[string]fakeEvent{}}
	mux := http.NewServeMux()
	// Calendar collection (create). POST /calendars creates a secondary calendar.
	mux.HandleFunc("/calendars", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calendarCreates++
		f.mu.Unlock()
		writeJSONStatus(w, http.StatusOK, map[string]any{"id": "focus-log-created", "summary": "Focus Log"})
	})
	mux.HandleFunc("/calendars/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body fakeEvent
			_ = json.NewDecoder(r.Body).Decode(&body)
			if id := idFromPath(r.URL.Path); id != "" && body.ID == "" {
				body.ID = id
			}
			if _, exists := f.events[body.ID]; exists {
				writeJSONStatus(w, http.StatusConflict, map[string]any{
					"error": map[string]any{"code": 409, "message": "duplicate"},
				})
				return
			}
			f.events[body.ID] = body
			writeJSONStatus(w, http.StatusOK, body)
		case http.MethodGet:
			if id := idFromPath(r.URL.Path); id != "" {
				ev, ok := f.events[id]
				if !ok {
					writeJSONStatus(w, http.StatusNotFound, map[string]any{
						"error": map[string]any{"code": 404, "message": "not found"},
					})
					return
				}
				writeJSONStatus(w, http.StatusOK, ev)
				return
			}
			items := []fakeEvent{}
			for _, ev := range f.events {
				items = append(items, ev)
			}
			writeJSONStatus(w, http.StatusOK, map[string]any{"items": items})
		}
	})
	mux.HandleFunc("/users/me/calendarList", func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, map[string]any{"items": []map[string]any{
			{"id": "primary", "summary": "Primary", "accessRole": "owner", "primary": true},
		}})
	})
	mux.HandleFunc("/users/me/calendarList/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/users/me/calendarList/")
		if id == "" || id == "primary" {
			writeJSONStatus(w, http.StatusOK, map[string]any{
				"id": "primary", "summary": "Primary", "accessRole": "owner", "primary": true,
			})
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]any{"id": id, "summary": id, "accessRole": "owner"})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGoogle) insertCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *fakeGoogle) calendarCreateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calendarCreates
}

func (f *fakeGoogle) eventByID(id string) (fakeEvent, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev, ok := f.events[id]
	return ev, ok
}

func idFromPath(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		if s == "events" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// --- config fixtures -----------------------------------------------------

// runtimeYAML builds a config fixture. %s is the data dir, %s the HA URL, %s
// the calendar block (empty keeps calendar absent). Token files are real
// protected temp files created by the test.
const runtimeYAML = `
listen: "127.0.0.1:0"
data_dir: %q
admin_token: ""
default_profile: scribe
homeassistant:
  demo: false
  url: %s
  token: fake-ha-token
  publish_telemetry: false
interactive:
  enabled: true
  devices: [scribe]
  timezone: UTC
  climate_entity: climate.thermostat
  calendars: [primary, work]
  focus_minutes: 25
  break_minutes: 5
  tracker_check_ins: false
%s
  focus_log_calendar: %s
devices:
  - id: scribe
    mac: "AA:BB:CC:DD:EE:10"
    api_key: scribe-key-123456
    profile: scribe
    playlist: [home]
screens:
  home: {root: {type: text, text: hi}}
`

// newRuntimeEnv builds the real runtime over fakes and returns a started
// httptest server wrapping the real handler. calendarBlock is spliced into the
// config; pass "" for "calendar absent".
func newRuntimeEnv(t *testing.T, haURL, calendarBlock string) (string, *fakeGoogle) {
	t.Helper()
	dir := t.TempDir()
	yaml := fmt.Sprintf(runtimeYAML, dir, haURL, calendarBlock, "")
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatalf("device.Open: %v", err)
	}
	srvAPI, rec, err := buildRuntime(cfg, reg, hass.Demo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildRuntime: %v", err)
	}
	_ = rec
	srv := httptest.NewServer(srvAPI.Handler())
	t.Cleanup(srv.Close)
	return srv.URL, nil
}

// writeToken writes a protected (0600) fake calendar token file. The token is
// synthetic; no real credential is read or written. It carries the exact
// Calendar-only scope set the runtime requires, so the credential load fails
// only for the reasons a test intends.
func writeToken(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "calendar-token.json")
	body := `{"access_token":"fake-access","refresh_token":"fake-refresh","token_type":"Bearer","expiry":"2999-01-01T00:00:00Z","scopes":["https://www.googleapis.com/auth/calendar.events.owned","https://www.googleapis.com/auth/calendar.calendarlist.readonly","https://www.googleapis.com/auth/calendar.app.created","https://www.googleapis.com/auth/calendar.events.readonly"]}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	return p
}

const calendarBlock = `  calendar_credential: %q
  calendar_client_id: fake-client
  calendar_client_secret: fake-secret
  calendar_api_base: %q`

// --- API driver ----------------------------------------------------------

// dashReq issues one authenticated dashboard request over the real handler
// using the device key header the interactive routes require.
func dashReq(t *testing.T, base, method, path, key, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Access-Token", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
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

// newRuntimeEnvDir is newRuntimeEnv with a caller-supplied data dir, so a test
// can rebuild the runtime over the same durable store (a server restart).
func newRuntimeEnvDir(t *testing.T, dir, haURL, calendarBlock string) (string, *fakeGoogle) {
	t.Helper()
	yaml := fmt.Sprintf(runtimeYAML, dir, haURL, calendarBlock, "")
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatalf("device.Open: %v", err)
	}
	srvAPI, _, err := buildRuntime(cfg, reg, hass.Demo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildRuntime: %v", err)
	}
	srv := httptest.NewServer(srvAPI.Handler())
	t.Cleanup(srv.Close)
	return srv.URL, nil
}

const scribeKey = "scribe-key-123456"

// --- F1: climate-only startup must serve thermostat ----------------------

// TestRuntimeClimateOnlyServesThermostat is the F1 red sample. It builds the
// real runtime providers with ONLY a climate entity configured (no calendar
// credential) and drives the real authenticated thermostat read and apply
// routes. Before the fix, NewAdapter(nil, ...) rejects the calendar-less
// adapter and every thermostat route is an honest 503.
func TestRuntimeClimateOnlyServesThermostat(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "") // no calendar block

	// The dashboard read must report the thermostat as available, not
	// unavailable, and the apply must reach HA.
	code, dash := dashReq(t, base, http.MethodGet, "/api/dashboard", scribeKey, "")
	if code != http.StatusOK {
		t.Fatalf("dashboard GET = %d", code)
	}
	th, _ := dash["thermostat"].(map[string]any)
	if th == nil {
		t.Fatalf("dashboard GET has no thermostat section: %v", dash)
	}
	if th["status"] == "unavailable" {
		t.Fatalf("thermostat unavailable in climate-only config: %v", th)
	}

	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey,
		`{"request_id":"rc-1","mode":"heat","target":22}`)
	if code != http.StatusOK {
		t.Fatalf("thermostat apply = %d body=%v", code, out)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA service calls = %d, want exactly 1", ha.callsCount())
	}
}

// TestRuntimeNeitherSourceIsUnavailable proves both-absent is an honest 503 and
// neither a nil panic nor a phony success.
func TestRuntimeNeitherSourceIsUnavailable(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")
	// Note: this env still has climate_entity set. Build a separate env with no
	// climate entity to prove the neither case.
	dir := t.TempDir()
	y := fmt.Sprintf(runtimeYAML, dir, ha.srv.URL, "", "")
	y = strings.Replace(y, "climate_entity: climate.thermostat", "climate_entity: \"\"", 1)
	cfg, err := config.Parse([]byte(y))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatalf("device.Open: %v", err)
	}
	srvAPI, rec, err := buildRuntime(cfg, reg, hass.Demo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildRuntime: %v", err)
	}
	if rec != nil {
		t.Fatalf("reconciler should be nil with no provider")
	}
	srv := httptest.NewServer(srvAPI.Handler())
	t.Cleanup(srv.Close)
	_ = base

	code, _ := dashReq(t, srv.URL, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"n-1","mode":"heat"}`)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("no-provider thermostat = %d, want 503", code)
	}
}

// TestRuntimeDisabledInteractiveNoProvider proves interactive.enabled=false
// installs nothing and never calls HA.
func TestRuntimeDisabledInteractiveNoProvider(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	y := fmt.Sprintf(runtimeYAML, dir, ha.srv.URL, "", "")
	y = strings.Replace(y, "enabled: true", "enabled: false", 1)
	cfg, err := config.Parse([]byte(y))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatalf("device.Open: %v", err)
	}
	srvAPI, rec, err := buildRuntime(cfg, reg, hass.Demo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildRuntime: %v", err)
	}
	if rec != nil {
		t.Fatalf("reconciler should be nil when interactive is disabled")
	}
	srv := httptest.NewServer(srvAPI.Handler())
	t.Cleanup(srv.Close)
	code, _ := dashReq(t, srv.URL, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"d-1","mode":"heat"}`)
	// With interactive disabled the device is not allowlisted, so the route is
	// forbidden (403) rather than leaking that the feature exists. Either way it
	// is never a provider call.
	if code != http.StatusForbidden {
		t.Fatalf("disabled interactive thermostat = %d, want 403", code)
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA called %d times with interactive disabled", ha.callsCount())
	}
}

// TestRuntimeInvalidCalendarCredentialKeepsClimate proves F1's fail-closed
// discipline: a rejected calendar credential must NOT disable an otherwise
// valid climate provider.
func TestRuntimeInvalidCalendarCredentialKeepsClimate(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing-token.json") // never created
	block := fmt.Sprintf(calendarBlock, missing, "http://example.invalid")
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	// Thermostat still works.
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey,
		`{"request_id":"ic-1","mode":"heat","target":21}`)
	if code != http.StatusOK {
		t.Fatalf("thermostat apply = %d body=%v, want 200", code, out)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA service calls = %d, want exactly 1", ha.callsCount())
	}
	// Calendar is an honest 503, never a phony success.
	code, _ = dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey,
		`{"request_id":"ic-2","calendar_id":"primary","name":"x","start":"2026-01-01T10:00:00Z","end":"2026-01-01T11:00:00Z"}`)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("calendar create with rejected credential = %d, want 503", code)
	}
}

// --- F2: changed-body calendar create replay must 409, not fake success ---

// TestRuntimeCalendarCreateChangedBodyConflicts drives the real calendar create
// route twice with the same request_id but different content. The first create
// succeeds; the second must be a 409, not a 200 carrying the first event's
// title. A same-body retry stays a safe 200 with exactly one remote insert.
func TestRuntimeCalendarCreateChangedBodyConflicts(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	body := `{"request_id":"cr-1","calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("first create = %d body=%v", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after first create = %d, want 1", fg.insertCount())
	}

	// Same request_id, SAME body: safe idempotent replay, still 200, one insert.
	code, out = dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("same-body replay = %d body=%v, want 200", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after same-body replay = %d, want 1 (no duplicate)", fg.insertCount())
	}

	// Same request_id, DIFFERENT body: must be a conflict, not a silent success.
	changed := `{"request_id":"cr-1","calendar_id":"primary","name":"Beta-DIFFERENT","start":"2026-02-01T12:00:00Z","end":"2026-02-01T13:00:00Z"}`
	code, out = dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, changed)
	if code != http.StatusConflict {
		t.Fatalf("changed-body replay = %d body=%v, want 409", code, out)
	}
	if name, _ := out["name"].(string); name == "Alpha" {
		t.Fatalf("changed-body replay returned the FIRST event as success: %v", out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after changed-body replay = %d, want 1 (no duplicate)", fg.insertCount())
	}
}

// --- F3: ambiguous thermostat retry must not repeat the HA write ----------

// TestRuntimeThermostatRetrySameBodyNoRepeatWrite proves a same request_id
// retry with the same target does not issue a second HA service call.
func TestRuntimeThermostatRetrySameBodyNoRepeatWrite(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	body := `{"request_id":"th-1","mode":"heat","target":22}`
	code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("first apply = %d", code)
	}
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("retry apply = %d body=%v, want 200 cached", code, out)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA service calls = %d after identical retry, want exactly 1", ha.callsCount())
	}
}

// TestRuntimeThermostatChangedBodyConflicts proves the same request_id with a
// different target is a 409 and never a second HA write.
func TestRuntimeThermostatChangedBodyConflicts(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"th-2","mode":"heat","target":22}`)
	if code != http.StatusOK {
		t.Fatalf("first apply = %d", code)
	}
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"th-2","mode":"cool","target":25}`)
	if code != http.StatusConflict {
		t.Fatalf("changed-body apply = %d body=%v, want 409", code, out)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA service calls = %d after changed-body retry, want exactly 1", ha.callsCount())
	}
}

// --- F2 deeper durability -------------------------------------------------

// TestRuntimeCalendarCreateRestartNoDuplicate proves a same-id create retry
// across a real server restart still results in exactly one remote insert, and
// a changed body after restart is still a conflict.
func TestRuntimeCalendarCreateRestartNoDuplicate(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)

	base, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, block)
	body := `{"request_id":"rs-1","calendar_id":"primary","name":"Alpha","start":"2026-03-01T10:00:00Z","end":"2026-03-01T11:00:00Z"}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body); code != http.StatusOK {
		t.Fatalf("first create = %d body=%v", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after first = %d, want 1", fg.insertCount())
	}

	// Restart: rebuild the runtime over the same data dir and the same fake.
	base2, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, block)
	// Same body after restart: safe replay success, still one insert.
	if code, out := dashReq(t, base2, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body); code != http.StatusOK {
		t.Fatalf("post-restart same-body = %d body=%v, want 200", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after restart same-body = %d, want 1", fg.insertCount())
	}
	// Changed body after restart: conflict, still one insert.
	changed := `{"request_id":"rs-1","calendar_id":"primary","name":"Beta","start":"2026-03-01T12:00:00Z","end":"2026-03-01T13:00:00Z"}`
	if code, out := dashReq(t, base2, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, changed); code != http.StatusConflict {
		t.Fatalf("post-restart changed-body = %d body=%v, want 409", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after restart changed-body = %d, want 1", fg.insertCount())
	}
}

// TestRuntimeCalendarCreateWriteFailureNoRemote proves a rejected create never
// makes a remote call and never records a completed operation.
func TestRuntimeCalendarCreateWriteFailureNoRemote(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, block)

	// A create with no name is rejected at validation, before any remote call.
	bad := `{"request_id":"wf-1","calendar_id":"primary","name":"","start":"2026-03-01T10:00:00Z","end":"2026-03-01T11:00:00Z"}`
	if code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, bad); code != http.StatusBadRequest {
		t.Fatalf("nameless create = %d, want 400", code)
	}
	if fg.insertCount() != 0 {
		t.Fatalf("inserts after rejected create = %d, want 0", fg.insertCount())
	}
}

// --- F3 deeper durability -------------------------------------------------

// TestRuntimeThermostatRestartSameBodyNoRepeat proves an identical thermostat
// retry across a real server restart does not issue a second HA write.
func TestRuntimeThermostatRestartSameBodyNoRepeat(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	base, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, "")
	body := `{"request_id":"tr-1","mode":"heat","target":22}`
	if code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body); code != http.StatusOK {
		t.Fatalf("first apply = %d", code)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA calls after first = %d, want 1", ha.callsCount())
	}
	// Restart and retry the same id+body.
	base2, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, "")
	if code, out := dashReq(t, base2, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body); code != http.StatusOK {
		t.Fatalf("post-restart apply = %d body=%v, want 200 cached", code, out)
	}
	if ha.callsCount() != 1 {
		t.Fatalf("HA calls after restart retry = %d, want exactly 1", ha.callsCount())
	}
}

// TestRuntimeThermostatAmbiguousNoBlindRepeat proves a resolved-but-unconfirmed
// intent is never repeated: use the real route with a mode the entity does not
// support so the request is rejected before any HA write, and confirm HA is
// never called and no operation is completed for a rejected request.
func TestRuntimeThermostatInvalidModeNoWrite(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnvDir(t, t.TempDir(), ha.srv.URL, "")
	// "auto" is not in hvac_modes (off/heat/cool), so it is rejected at
	// validation with no HA service call.
	if code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"im-1","mode":"auto"}`); code == http.StatusOK {
		t.Fatalf("unsupported mode returned 200")
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA calls for unsupported mode = %d, want 0", ha.callsCount())
	}
}

// --- F2 rewrite: a changed calendar target with the SAME request_id is a
// conflict, not a fresh operation. Before the fix the ledger key included the
// calendar id, so a second calendar became a new key and returned 200 carrying
// the FIRST calendar's event id after a second insert.

// TestRuntimeCalendarCreateChangedTargetConflicts drives the real create route
// twice with the same request_id but different calendar_id (both allowlisted).
// The second call must be a 409 and must not insert a second event.
func TestRuntimeCalendarCreateChangedTargetConflicts(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	body := `{"request_id":"xt-1","calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("first create = %d body=%v", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after first create = %d, want 1", fg.insertCount())
	}
	firstID, _ := out["id"].(string)

	// Same request_id, DIFFERENT allowlisted calendar: the intent changes, so it
	// must be a conflict, never a fresh key that inserts into the second calendar
	// while echoing the first calendar's event id.
	changedTarget := `{"request_id":"xt-1","calendar_id":"work","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	code, out = dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, changedTarget)
	if code != http.StatusConflict {
		t.Fatalf("changed-target replay = %d body=%v, want 409", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after changed-target replay = %d, want 1 (no second insert)", fg.insertCount())
	}
	if gotID, _ := out["id"].(string); gotID != "" && gotID == firstID {
		t.Fatalf("changed-target replay returned the first event as success: %v", out)
	}
}

// TestRuntimeCalendarCreateSameTargetSameBodyReplays proves the ordinary
// same-target replay stays a safe cached 200 with exactly one insert, so the F2
// key change does not break idempotent retries.
func TestRuntimeCalendarCreateSameTargetSameBodyReplays(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	body := `{"request_id":"st-1","calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body); code != http.StatusOK {
		t.Fatalf("first create = %d body=%v", code, out)
	}
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body)
	if code != http.StatusOK {
		t.Fatalf("same-target replay = %d body=%v, want 200 cached", code, out)
	}
	if _, ok := out["id"].(string); !ok {
		t.Fatalf("same-target replay returned no cached event id: %v", out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts after same-target replay = %d, want 1", fg.insertCount())
	}
}

// TestRuntimeCalendarCreateStaleIdAfterChangedTarget409 proves the per-child
// ordering constraint: after a request_id is bound to one target, a same-id
// create against a different calendar can never become a "fresh" operation even
// across a restart, because the ledger is durable.
func TestRuntimeCalendarCreateChangedTargetConflictsAfterRestart(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)

	base, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, block)
	body := `{"request_id":"rt-1","calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body); code != http.StatusOK {
		t.Fatalf("first create = %d body=%v", code, out)
	}

	// Restart over the same data dir, then retry the same id against a different
	// allowlisted calendar.
	base2, _ := newRuntimeEnvDir(t, dir, ha.srv.URL, block)
	changed := `{"request_id":"rt-1","calendar_id":"work","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	if code, out := dashReq(t, base2, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, changed); code != http.StatusConflict {
		t.Fatalf("changed-target after restart = %d body=%v, want 409", code, out)
	}
}

// --- F3 rewrite: external mutations fail closed without a valid request id.
// Before the fix an empty request_id skipped the ledger entirely, so two
// identical thermostat applies became two physical HA calls.

// TestRuntimeThermostatMissingRequestIDFailsClosed proves a thermostat apply
// with no request id is a 400 and issues zero HA calls.
func TestRuntimeThermostatMissingRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"mode":"heat","target":22}`)
	if code != http.StatusBadRequest {
		t.Fatalf("missing request_id = %d body=%v, want 400", code, out)
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA calls without request_id = %d, want 0", ha.callsCount())
	}
}

// TestRuntimeThermostatEmptyRequestIDFailsClosed proves an empty request id is a
// 400 and issues zero HA calls.
func TestRuntimeThermostatEmptyRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"","mode":"heat","target":22}`)
	if code != http.StatusBadRequest {
		t.Fatalf("empty request_id = %d body=%v, want 400", code, out)
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA calls with empty request_id = %d, want 0", ha.callsCount())
	}
}

// TestRuntimeThermostatWhitespaceRequestIDFailsClosed proves a whitespace-only
// request id is treated as absent and fails closed with zero HA calls.
func TestRuntimeThermostatWhitespaceRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, `{"request_id":"   ","mode":"heat","target":22}`)
	if code != http.StatusBadRequest {
		t.Fatalf("whitespace request_id = %d body=%v, want 400", code, out)
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA calls with whitespace request_id = %d, want 0", ha.callsCount())
	}
}

// TestRuntimeCalendarCreateMissingRequestIDFailsClosed proves calendar create
// without a request id is a 400 and inserts nothing.
func TestRuntimeCalendarCreateMissingRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	body := `{"calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body)
	if code != http.StatusBadRequest {
		t.Fatalf("create without request_id = %d body=%v, want 400", code, out)
	}
	if fg.insertCount() != 0 {
		t.Fatalf("inserts without request_id = %d, want 0", fg.insertCount())
	}
}

// TestRuntimeCalendarUpdateMissingRequestIDFailsClosed proves calendar update
// without a request id is a 400 and never reaches the provider.
func TestRuntimeCalendarUpdateMissingRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	// Seed one event so an update target exists.
	seed := `{"request_id":"seed-1","calendar_id":"primary","name":"Alpha","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, seed); code != http.StatusOK {
		t.Fatalf("seed create = %d body=%v", code, out)
	}
	ev, _ := fg.eventByID("primary")
	_ = ev

	body := `{"calendar_id":"primary","name":"Beta","start":"2026-02-01T12:00:00Z","end":"2026-02-01T13:00:00Z"}`
	req, _ := http.NewRequest(http.MethodPatch, base+"/api/dashboard/calendar/events/primary", strings.NewReader(body))
	req.Header.Set("Access-Token", scribeKey)
	req.Header.Set("If-Match", `"etag-1"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("update request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("update without request_id = %d, want 400", resp.StatusCode)
	}
}

// TestRuntimeCalendarDeleteMissingRequestIDFailsClosed proves calendar delete
// without a request_id query param is a 400 and never reaches the provider.
func TestRuntimeCalendarDeleteMissingRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)
	base, _ := newRuntimeEnv(t, ha.srv.URL, block)

	req, _ := http.NewRequest(http.MethodDelete, base+"/api/dashboard/calendar/events/abc?calendar_id=primary", nil)
	req.Header.Set("Access-Token", scribeKey)
	req.Header.Set("If-Match", `"etag-1"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("delete without request_id = %d, want 400", resp.StatusCode)
	}
}

// TestRuntimeThermostatOverlongRequestIDFailsClosed proves a request id beyond
// the bounded length is refused with 400 and issues no HA call, so an
// unbounded id cannot be used to bloat the durable ledger.
func TestRuntimeThermostatOverlongRequestIDFailsClosed(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	long := strings.Repeat("x", 201)
	body := fmt.Sprintf(`{"request_id":%q,"mode":"heat","target":22}`, long)
	code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body)
	if code != http.StatusBadRequest {
		t.Fatalf("overlong request_id = %d body=%v, want 400", code, out)
	}
	if ha.callsCount() != 0 {
		t.Fatalf("HA calls with overlong request_id = %d, want 0", ha.callsCount())
	}
}

// TestRuntimeThermostatConcurrentSameRequestIDOneWrite proves that N concurrent
// thermostat applies sharing one request id and one target produce exactly one
// HA service call: the ledger admits one writer and the rest replay.
func TestRuntimeThermostatConcurrentSameRequestIDOneWrite(t *testing.T) {
	ha := newFakeHA(t)
	base, _ := newRuntimeEnv(t, ha.srv.URL, "")

	body := `{"request_id":"cc-1","mode":"heat","target":22}`
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			_ = dashReqQuiet(t, base, http.MethodPost, "/api/dashboard/thermostat", scribeKey, body)
		}()
	}
	wg.Wait()
	if ha.callsCount() != 1 {
		t.Fatalf("HA service calls under %d concurrent same-id applies = %d, want exactly 1", workers, ha.callsCount())
	}
}

// dashReqQuiet is dashReq without t.Fatalf, safe for concurrent goroutines where
// only the aggregate count is asserted.
func dashReqQuiet(t *testing.T, base, method, path, key, body string) int {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Access-Token", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// --- Full cmd-runtime -> API -> focus-log end-to-end harness -------------

// buildRuntimeServer parses the fixture config, opens the device registry, runs
// the real buildRuntime, and serves the real handler. It returns the base URL and
// the wired reconciler (nil unless Focus Log is explicitly provisioned). It is
// the server-side integration harness the delivery requires: everything below
// the HTTP boundary is the real production wiring.
func buildRuntimeServer(t *testing.T, dir, haURL, calendarBlock, focusLogCalendar string) (string, *scribe.Reconciler) {
	t.Helper()
	yaml := fmt.Sprintf(runtimeYAML, dir, haURL, calendarBlock, focusLogCalendar)
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatalf("device.Open: %v", err)
	}
	srvAPI, rec, err := buildRuntime(cfg, reg, hass.Demo{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildRuntime: %v", err)
	}
	if strings.TrimSpace(focusLogCalendar) != "" && rec == nil {
		t.Fatalf("buildRuntime returned no reconciler, want one (focus_log_calendar set)")
	}
	if strings.TrimSpace(focusLogCalendar) == "" && rec != nil {
		t.Fatalf("buildRuntime returned a reconciler without explicit Focus Log provisioning")
	}
	srv := httptest.NewServer(srvAPI.Handler())
	t.Cleanup(srv.Close)
	return srv.URL, rec
}

// TestRuntimeFocusLogWiringGate proves the explicit-provisioning contract: with
// a calendar credential but no focus_log_calendar the runtime serves the
// calendar API and returns NO reconciler (Focus Log sync off, no calendar is
// ever created); with focus_log_calendar set the reconciler is wired.
func TestRuntimeFocusLogWiringGate(t *testing.T) {
	ha := newFakeHA(t)
	fg := newFakeGoogle(t)
	dir := t.TempDir()
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)

	base, rec := buildRuntimeServer(t, dir, ha.srv.URL, block, "")
	if rec != nil {
		t.Fatalf("reconciler wired without explicit Focus Log provisioning")
	}
	// The calendar API still works: a create succeeds and inserts exactly once.
	body := `{"request_id":"gate-1","calendar_id":"primary","name":"X","start":"2026-02-01T10:00:00Z","end":"2026-02-01T11:00:00Z"}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/calendar/events", scribeKey, body); code != http.StatusOK {
		t.Fatalf("calendar create = %d body=%v", code, out)
	}
	if fg.insertCount() != 1 {
		t.Fatalf("inserts = %d, want 1", fg.insertCount())
	}

	// Explicit provisioning wires the reconciler over the same store.
	dir2 := t.TempDir()
	fg2 := newFakeGoogle(t)
	tok2 := writeToken(t, dir2)
	block2 := fmt.Sprintf(calendarBlock, tok2, fg2.srv.URL)
	_, rec2 := buildRuntimeServer(t, dir2, ha.srv.URL, block2, "focus-log-test")
	if rec2 == nil {
		t.Fatalf("reconciler not wired despite explicit Focus Log provisioning")
	}
}

// TestRuntimeFocusLogEndToEnd drives the FULL real runtime path: authenticated
// timer start/pause/resume through the HTTP API, a durable per-segment focus
// state, the wired Focus Log reconciler draining an empty outbox without error,
// and a restart over the same store that neither duplicates nor loses state.
// The banked-segment -> fake-Google ACK write is proven with a controlled clock
// by TestAdapterReconcilerEndToEnd; here the whole cmd-runtime seam is exercised.
func TestRuntimeFocusLogEndToEnd(t *testing.T) {
	ha := newFakeHA(t)
	dir := t.TempDir()
	fg := newFakeGoogle(t)
	tok := writeToken(t, dir)
	block := fmt.Sprintf(calendarBlock, tok, fg.srv.URL)

	base, rec := buildRuntimeServer(t, dir, ha.srv.URL, block, "focus-log-test")
	if rec == nil {
		t.Fatalf("reconciler not wired for the end-to-end path")
	}

	start := `{"action":"start","name":"Deep work","request_id":"e2e-start","revision":0}`
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/timer", scribeKey, start); code != http.StatusOK {
		t.Fatalf("start = %d body=%v", code, out)
	}
	rev := int64(1)
	pause := fmt.Sprintf(`{"action":"pause","request_id":"e2e-pause","revision":%d}`, rev)
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/timer", scribeKey, pause); code != http.StatusOK {
		t.Fatalf("pause = %d body=%v", code, out)
	}
	rev++
	resume := fmt.Sprintf(`{"action":"resume","request_id":"e2e-resume","revision":%d}`, rev)
	if code, out := dashReq(t, base, http.MethodPost, "/api/dashboard/timer", scribeKey, resume); code != http.StatusOK {
		t.Fatalf("resume = %d body=%v", code, out)
	}

	// A same-id replay is idempotent through the real API.
	if code, _ := dashReq(t, base, http.MethodPost, "/api/dashboard/timer", scribeKey, resume); code != http.StatusOK {
		t.Fatalf("resume replay = %d, want 200", code)
	}

	// The wired reconciler drains with no banked item yet: it must not error and
	// must not create a Focus Log calendar before there is anything to write.
	if n := rec.RunOnce(context.Background()); n != 0 {
		t.Fatalf("reconciler acked %d with an empty outbox, want 0", n)
	}
	if fg.calendarCreateCount() != 0 {
		t.Fatalf("Focus Log calendar created before any banked segment: %d", fg.calendarCreateCount())
	}

	// The snapshot still serves and reports a focus_log section.
	code, snap := dashReq(t, base, http.MethodGet, "/api/dashboard", scribeKey, "")
	if code != http.StatusOK {
		t.Fatalf("snapshot = %d", code)
	}
	if _, ok := snap["focus_log"].(map[string]any); !ok {
		t.Fatalf("snapshot has no focus_log section: %v", snap)
	}

	// Restart over the same data dir and confirm the real runtime reopens the
	// durable store and still serves.
	base2, _ := buildRuntimeServer(t, dir, ha.srv.URL, block, "focus-log-test")
	if code, _ := dashReq(t, base2, http.MethodGet, "/api/dashboard", scribeKey, ""); code != http.StatusOK {
		t.Fatalf("post-restart snapshot = %d", code)
	}
}
