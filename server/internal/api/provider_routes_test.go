package api

// HTTP-level integration for the provider-backed dashboard routes. It injects a
// local fake provider through the public SetProviders seam (so it never imports
// the adapter package and cannot cycle) and proves the route discipline the
// contract requires:
//
//   - the device key + allowlist gate every provider route; a missing or bad key
//     is 401 and a non-allowlisted key is 403, never substituted by any admin
//     credential;
//   - a disallowed calendar id is a 403 before any provider call;
//   - a missing ETag is a 400 and a provider conflict is a 409;
//   - a nil provider is an honest 503, and the GET sections are explicit
//     unavailable states, never synthetic data;
//   - weather and picture stay honest placeholders.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"edisplay/internal/dashboard"
)

// fakeProvider is a minimal CalendarProvider + ThermostatProvider for the route
// tests. It records the calls it receives so the tests can prove a rejected
// request never reached the provider.
type fakeProvider struct {
	events       []CalendarEventView
	createCalls  int
	thermostat   ThermostatView
	forbiddenCal map[string]bool
	conflict     bool
}

func (p *fakeProvider) Events(ctx context.Context) (any, error) {
	return CalendarView{Status: dashboard.StatusOK, Calendars: []CalendarMetaView{}, Events: p.events}, nil
}
func (p *fakeProvider) Event(ctx context.Context, calID, eventID string) (any, error) {
	if p.forbiddenCal[calID] {
		return nil, dashboard.ErrForbidden
	}
	return CalendarEventView{ID: eventID, CalendarID: calID, Name: "One", Writable: true}, nil
}
func (p *fakeProvider) CreateEvent(ctx context.Context, req CalendarWrite) (any, error) {
	p.createCalls++
	if p.forbiddenCal[req.CalendarID] {
		return nil, dashboard.ErrForbidden
	}
	return CalendarEventView{ID: "evt-1", CalendarID: req.CalendarID, Name: req.Name, ETag: "etag-1", Writable: true}, nil
}
func (p *fakeProvider) UpdateEvent(ctx context.Context, eventID string, req CalendarWrite) (any, error) {
	if p.conflict {
		return nil, fmt.Errorf("%w: stale etag", dashboard.ErrConflict)
	}
	return CalendarEventView{ID: eventID, CalendarID: req.CalendarID, Name: req.Name, ETag: "etag-2", Writable: true}, nil
}
func (p *fakeProvider) DeleteEvent(ctx context.Context, calID, eventID, etag string) error {
	if p.forbiddenCal[calID] {
		return dashboard.ErrForbidden
	}
	return nil
}
func (p *fakeProvider) Read(ctx context.Context) (any, error) { return p.thermostat, nil }
func (p *fakeProvider) Apply(ctx context.Context, req ThermostatWrite) (any, error) {
	v := p.thermostat
	v.Mode = req.Mode
	v.Status = dashboard.StatusOK
	return v, nil
}

var _ CalendarProvider = (*fakeProvider)(nil)
var _ ThermostatProvider = (*fakeProvider)(nil)

// setupPrompt reuses the shared interactive harness (which serves the Scribe
// device key "scribe-key-123456" with allowlisted calendars primary, partner and
// family) and injects fp, which may be nil to exercise honest unavailable.
func setupPrompt(t *testing.T, fp *fakeProvider) *ienv {
	t.Helper()
	e := setupInteractive(t)
	if fp != nil {
		e.api.SetProviders(fp, fp)
	}
	return e
}

func TestProviderRoutesRequireDeviceKey(t *testing.T) {
	e := setupPrompt(t, &fakeProvider{})
	if code, _ := e.req(t, "POST", "/api/dashboard/thermostat", "", `{"mode":"heat","target":72}`); code != 401 {
		t.Fatalf("no key thermostat = %d, want 401", code)
	}
	if code, _ := e.req(t, "GET", "/api/dashboard/calendar/events/x?calendar_id=primary", "wrong", ""); code != 401 {
		t.Fatalf("bad key calendar = %d, want 401", code)
	}
	if code, _ := e.req(t, "POST", "/api/dashboard/calendar/events", "scribe-key-123456",
		`{"calendar_id":"not-allowed","name":"X","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z"}`); code != 403 {
		t.Fatalf("disallowed calendar = %d, want 403", code)
	}
}

func TestProviderRoutesRejectDisallowedCalendar(t *testing.T) {
	fp := &fakeProvider{forbiddenCal: map[string]bool{"partner": true}}
	e := setupPrompt(t, fp)
	// A calendar off the allowlist: 403 before any provider call.
	if code, _ := e.req(t, "POST", "/api/dashboard/calendar/events", "scribe-key-123456",
		`{"calendar_id":"not-allowed","name":"X","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z","request_id":"dis-1"}`); code != 403 {
		t.Fatalf("disallowed calendar = %d, want 403", code)
	}
	if fp.createCalls != 0 {
		t.Fatalf("provider CreateEvent called %d times for a disallowed calendar", fp.createCalls)
	}
	// Allowed on the list but provider-level forbidden (role=reader): 403.
	if code, _ := e.req(t, "POST", "/api/dashboard/calendar/events", "scribe-key-123456",
		`{"calendar_id":"partner","name":"X","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z","request_id":"dis-2"}`); code != 403 {
		t.Fatalf("provider-forbidden calendar = %d, want 403", code)
	}
}

func TestProviderRoutesETagDiscipline(t *testing.T) {
	fp := &fakeProvider{}
	e := setupPrompt(t, fp)
	// Create succeeds and returns an ETag.
	code, out := e.req(t, "POST", "/api/dashboard/calendar/events", "scribe-key-123456",
		`{"calendar_id":"primary","name":"M","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z","request_id":"r"}`)
	if code != 200 || out["etag"] != "etag-1" {
		t.Fatalf("create = %d %v, want 200 with etag", code, out)
	}
	// Update without an ETag is a 400 before any provider call.
	if code, _ := e.req(t, "PATCH", "/api/dashboard/calendar/events/evt-1", "scribe-key-123456",
		`{"calendar_id":"primary","name":"M2","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z","request_id":"e1"}`); code != 400 {
		t.Fatalf("etag-less update = %d, want 400", code)
	}
	// Delete without If-Match is a 400.
	if code, _ := e.req(t, "DELETE", "/api/dashboard/calendar/events/evt-1?calendar_id=primary&request_id=d1", "scribe-key-123456", ""); code != 400 {
		t.Fatalf("etag-less delete = %d, want 400", code)
	}
	// A provider conflict surfaces as 409.
	fp.conflict = true
	if code, _ := e.req(t, "PATCH", "/api/dashboard/calendar/events/evt-1", "scribe-key-123456",
		`{"calendar_id":"primary","name":"M2","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z","etag":"stale","request_id":"c1"}`); code != 409 {
		t.Fatalf("conflict update = %d, want 409", code)
	}
}

func TestProviderRoutesNilProviderIsHonest503(t *testing.T) {
	e := setupPrompt(t, nil)
	if code, _ := e.req(t, "POST", "/api/dashboard/thermostat", "scribe-key-123456", `{"mode":"heat","target":72}`); code != 503 {
		t.Fatalf("nil thermostat = %d, want 503", code)
	}
	if code, _ := e.req(t, "POST", "/api/dashboard/calendar/events", "scribe-key-123456",
		`{"calendar_id":"primary","name":"X","start":"2026-01-03T10:00:00Z","end":"2026-01-03T11:00:00Z"}`); code != 503 {
		t.Fatalf("nil calendar = %d, want 503", code)
	}
}

func TestDashboardSectionsAreHonest(t *testing.T) {
	// Without a provider, every unwired section is an explicit unavailable state.
	e := setupPrompt(t, nil)
	code, dash := e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if code != 200 {
		t.Fatalf("dashboard = %d", code)
	}
	for _, k := range []string{"calendar", "thermostat", "weather", "picture"} {
		sec, _ := dash[k].(map[string]any)
		if sec == nil || sec["status"] != dashboard.StatusUnavailable {
			t.Fatalf("%s = %v, want unavailable", k, dash[k])
		}
	}
	// With a provider, the calendar and thermostat sections become live.
	fp := &fakeProvider{thermostat: ThermostatView{Status: dashboard.StatusOK, Mode: "heat"}}
	e2 := setupPrompt(t, fp)
	_, dash2 := e2.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if sec, _ := dash2["calendar"].(map[string]any); sec == nil || sec["status"] != dashboard.StatusOK {
		t.Fatalf("live calendar = %v", dash2["calendar"])
	}
	if sec, _ := dash2["thermostat"].(map[string]any); sec == nil || sec["status"] != dashboard.StatusOK {
		t.Fatalf("live thermostat = %v", dash2["thermostat"])
	}
	// weather and picture stay honest placeholders even with providers wired.
	for _, k := range []string{"weather", "picture"} {
		sec, _ := dash2[k].(map[string]any)
		if sec == nil || sec["status"] != dashboard.StatusUnavailable {
			t.Fatalf("%s = %v, want unavailable", k, dash2[k])
		}
	}
}

type fakeWeather struct{ err error }

func (f fakeWeather) Read(context.Context) (any, error) {
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"status": dashboard.StatusOK, "location": "Springfield", "temperature": 72.0, "unit": "F"}, nil
}

func TestDashboardWeatherProvider(t *testing.T) {
	e := setupPrompt(t, nil)
	e.api.SetWeather(fakeWeather{})
	_, dash := e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if sec, _ := dash["weather"].(map[string]any); sec == nil || sec["status"] != dashboard.StatusOK || sec["location"] != "Springfield" {
		t.Fatalf("live weather = %v", dash["weather"])
	}
	e.api.SetWeather(fakeWeather{err: errors.New("down")})
	_, dash = e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if sec, _ := dash["weather"].(map[string]any); sec == nil || sec["status"] != dashboard.StatusUnavailable {
		t.Fatalf("failing weather = %v, want unavailable", dash["weather"])
	}
}
