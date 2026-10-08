package scribe

// End-to-end integration for the reviewed Calendar and climate providers.
//
// This is the representative sample the build requires, exercised at the seam
// the runtime actually uses: the real Adapter and real Reconciler over the real
// calendar.Client and a real file-backed dashboard.Store, against a fake Google
// Calendar that speaks the true HTTP wire shapes. It proves, in order:
//
//  1. the timer runs, pauses and resumes; a pause gap never becomes a recorded
//     interval and never banks focus seconds;
//  2. natural expiry banks exactly one durable ledger entry and one outbox item
//     with no device poll;
//  3. the reconciler writes ONE remote record per actual running interval,
//     acknowledges the item only after every interval is verified remote, and a
//     retry after acknowledgement writes nothing new;
//  4. a restart reopens the same files and neither duplicates nor loses the
//     remote record;
//  5. calendar CRUD round-trips through the adapter with ETags, a stale ETag is
//     a conflict, and a read-only calendar is a forbidden write;
//  6. the thermostat Apply issues exactly ONE Home Assistant service write and
//     reports a fresh readback;
//  7. a credential that is absent, under-scoped, for the wrong account, or
//     world-readable is refused; nothing is faked.
//
// No live Google, Home Assistant, OAuth or secret-manager call is made.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"edisplay/internal/api"
	"edisplay/internal/calendar"
	"edisplay/internal/dashboard"
	"edisplay/internal/hass"
)

// ---- fake Google Calendar ----

type fakeGoogle struct {
	mu        sync.Mutex
	inserts   int
	events    map[string]map[string]any
	etags     map[string]int
	readOnly  map[string]bool
	calendars []map[string]any
}

func newFakeGoogle() *fakeGoogle {
	return &fakeGoogle{
		events: map[string]map[string]any{},
		etags:  map[string]int{},
		calendars: []map[string]any{
			{"id": "primary", "summary": "Primary", "accessRole": "owner", "primary": true},
			{"id": "read-only", "summary": "Read Only", "accessRole": "reader"},
		},
	}
}

func (f *fakeGoogle) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/users/me/calendarList", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSONBody(w, 200, map[string]any{"items": f.calendars})
	})
	mux.HandleFunc("/users/me/calendarList/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/users/me/calendarList/")
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.calendars {
			if c["id"] == id {
				writeJSONBody(w, 200, c)
				return
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	mux.HandleFunc("/calendars", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := "focus-log"
		f.calendars = append(f.calendars, map[string]any{
			"id": id, "summary": body["summary"], "accessRole": "owner",
		})
		writeJSONBody(w, 200, map[string]any{"id": id})
	})
	mux.HandleFunc("/calendars/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		rest := strings.TrimPrefix(r.URL.Path, "/calendars/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		calID, sub := parts[0], parts[1]
		switch {
		case sub == "events" && r.Method == http.MethodGet:
			items := []map[string]any{}
			for _, ev := range f.events {
				if ev["__cal"] == calID {
					items = append(items, ev)
				}
			}
			writeJSONBody(w, 200, map[string]any{"items": items})
		case sub == "events" && r.Method == http.MethodPost:
			if !f.writable(calID) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id, _ := body["id"].(string)
			if id == "" {
				id = fmt.Sprintf("gen-%d", len(f.events)+1)
			}
			if _, exists := f.events[id]; exists {
				http.Error(w, "conflict", http.StatusConflict)
				return
			}
			body["id"] = id
			body["__cal"] = calID
			f.inserts++
			f.etags[id]++
			body["etag"] = fmt.Sprintf("etag-%d", f.etags[id])
			f.events[id] = body
			writeJSONBody(w, 200, body)
		case strings.HasPrefix(sub, "events/"):
			eventID := strings.TrimPrefix(sub, "events/")
			ev, ok := f.events[eventID]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			switch r.Method {
			case http.MethodGet:
				writeJSONBody(w, 200, ev)
			case http.MethodPatch:
				if !f.writable(calID) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				if r.Header.Get("If-Match") != ev["etag"] {
					http.Error(w, "precondition failed", http.StatusPreconditionFailed)
					return
				}
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				body["id"] = eventID
				body["__cal"] = calID
				f.etags[eventID]++
				body["etag"] = fmt.Sprintf("etag-%d", f.etags[eventID])
				f.events[eventID] = body
				writeJSONBody(w, 200, body)
			case http.MethodDelete:
				if !f.writable(calID) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				if r.Header.Get("If-Match") != ev["etag"] {
					http.Error(w, "precondition failed", http.StatusPreconditionFailed)
					return
				}
				delete(f.events, eventID)
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, "method", http.StatusMethodNotAllowed)
			}
		default:
			http.NotFound(w, r)
		}
	})
	return mux
}

func (f *fakeGoogle) writable(id string) bool {
	if ro, ok := f.readOnly[id]; ok {
		return !ro
	}
	for _, c := range f.calendars {
		if c["id"] == id {
			role, _ := c["accessRole"].(string)
			return role == "owner" || role == "writer"
		}
	}
	return false
}

func (f *fakeGoogle) insertCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inserts
}

func (f *fakeGoogle) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

// eventIDs returns the ids of every stored event whose __cal matches calID,
// sorted, so a test can match the ledger's per-segment references against the
// records actually emitted to that calendar.
func (f *fakeGoogle) eventIDs(calID string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for id, ev := range f.events {
		if ev["__cal"] == calID {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func writeJSONBody(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- fake Home Assistant climate ----

type fakeHA struct {
	mu     sync.Mutex
	writes int
	mode   string
	target *float64
}

func (f *fakeHA) EntityID() string { return "climate.thermostat" }

func (f *fakeHA) State(ctx context.Context) (hass.ClimateState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshotLocked(), nil
}

func (f *fakeHA) Apply(ctx context.Context, req hass.ClimateTarget) (hass.ClimateOutcome, error) {
	f.mu.Lock()
	f.writes++
	f.mode = req.Mode
	f.target = req.Target
	st := f.snapshotLocked()
	f.mu.Unlock()
	return hass.ClimateOutcome{Requested: req, State: st}, nil
}

// snapshotLocked builds the current state; the caller must hold f.mu.
func (f *fakeHA) snapshotLocked() hass.ClimateState {
	cur := 70.0
	return hass.ClimateState{
		EntityID: "climate.thermostat", Mode: f.mode, Unit: "F",
		CurrentTemp: &cur, Target: f.target,
		MinTemp: 50, MaxTemp: 90, Step: 1,
		Modes: []string{"off", "heat", "cool"}, ObservedAt: time.Now(),
	}
}

func (f *fakeHA) writeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

// ---- test clock + store ----

type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func newStore(t *testing.T, path string, clk *testClock) *dashboard.Store {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	s, err := dashboard.Open(dashboard.Options{MaxSessionMinutes: 25,
		Path: path, Clock: clk.now, Location: loc,
		FocusMinutes: 25, BreakMinutes: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// noAuthTransport drops the Authorization header so the fake Google server does
// not need to validate a real token; the client still builds its oauth2
// transport and would normally attach one.
type noAuthTransport struct{}

func (noAuthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Del("Authorization")
	return http.DefaultTransport.RoundTrip(r2)
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// calendarClientFor points the real calendar client at the fake Google and logs
// in with a fake bearer token. BaseURL is the test override seam.
func calendarClientFor(t *testing.T, base string) *calendar.Client {
	t.Helper()
	c, err := calendar.NewWithBase(base, &http.Client{Transport: noAuthTransport{}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ---- the end-to-end sample ----

func TestAdapterReconcilerEndToEnd(t *testing.T) {
	fg := newFakeGoogle()
	gsrv := httptest.NewServer(fg.handler())
	defer gsrv.Close()
	cc := calendarClientFor(t, gsrv.URL)

	fha := &fakeHA{}
	clk := &testClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	storePath := filepath.Join(t.TempDir(), "scribe.json")

	adapter, err := NewAdapter(cc, Options{
		Calendars: []string{"primary", "read-only"},
		Climate:   fha,
		Now:       clk.now,
	})
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}

	// ---- Phase 1: start / pause / resume / natural expiry ----
	store := newStore(t, storePath, clk)
	if _, err := store.Timer(dashboard.TimerAction{Action: "start", Name: "Deep work", RequestID: "r1"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	clk.t = clk.t.Add(5 * time.Minute)
	snap := store.Snapshot()
	if _, err := store.Timer(dashboard.TimerAction{Action: "pause", Revision: snap.Revision}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	clk.t = clk.t.Add(10 * time.Minute) // paused gap
	snap = store.Snapshot()
	if _, err := store.Timer(dashboard.TimerAction{Action: "resume", Revision: snap.Revision}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	clk.t = clk.t.Add(30 * time.Minute) // to natural expiry
	if err := store.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	items := store.Outbox()
	if len(items) != 1 {
		t.Fatalf("outbox after expiry = %d, want 1", len(items))
	}
	if len(items[0].Intervals) == 0 {
		t.Fatal("banked item has no running interval")
	}
	// A pause/resume session has TWO running intervals (before and after the
	// pause); the 10-minute pause gap must appear BETWEEN them as a gap, never
	// as recorded running time.
	if got := len(items[0].Intervals); got != 2 {
		t.Fatalf("recorded intervals = %d, want 2 (one either side of the pause)", got)
	}
	gap := items[0].Intervals[1].Start.Sub(items[0].Intervals[0].End)
	if gap != 10*time.Minute {
		t.Fatalf("gap between intervals = %s, want exactly the 10m pause", gap)
	}
	// The recorded running seconds must equal the two real segments and MUST NOT
	// include the paused 10 minutes. The 25-minute focus budget is spent as 5m
	// before the pause plus 20m after the resume; expiry stops at the budget, so
	// the total is 25m, not the 30m of wall-clock after the resume.
	var running time.Duration
	for _, iv := range items[0].Intervals {
		running += iv.End.Sub(iv.Start)
	}
	if running != 25*time.Minute {
		t.Fatalf("recorded running = %s, want 25m (budget, pause excluded)", running)
	}

	// ---- Phase 2: reconciler drains the outbox exactly once ----
	rec, err := NewReconciler(&staticSource{store: store}, calendar.NewFocusLog(cc), ReconcilerOptions{Log: discardLogger()})
	if err != nil {
		t.Fatalf("reconciler: %v", err)
	}
	acked := 0
	for i := 0; i < 3 && acked == 0; i++ {
		acked = rec.RunOnce(context.Background())
	}
	if acked != 1 {
		t.Fatalf("reconciler acked = %d, want 1", acked)
	}
	if len(store.Outbox()) != 0 {
		t.Fatalf("outbox after ack = %d, want 0", len(store.Outbox()))
	}
	insertsAfter := fg.insertCount()
	eventsAfter := fg.eventCount()
	// Two running intervals -> two focus events, one per actual interval. The
	// Focus Log calendar creation is a calendar POST, not an event insert.
	if insertsAfter != 2 {
		t.Fatalf("remote event inserts = %d, want exactly 2 (one per running interval)", insertsAfter)
	}

	// Idempotency: another pass writes nothing new.
	if a := rec.RunOnce(context.Background()); a != 0 {
		t.Fatalf("post-ack pass acked = %d, want 0", a)
	}
	if fg.insertCount() != insertsAfter || fg.eventCount() != eventsAfter {
		t.Fatalf("post-ack pass changed remote state: inserts %d->%d events %d->%d",
			insertsAfter, fg.insertCount(), eventsAfter, fg.eventCount())
	}

	// ---- Phase 3: restart neither duplicates nor loses ----
	store2 := newStore(t, storePath, clk)
	if len(store2.Outbox()) != 0 {
		t.Fatalf("outbox after restart = %d, want 0 (acked item must not reappear)", len(store2.Outbox()))
	}
	if fg.eventCount() != eventsAfter {
		t.Fatalf("restart changed remote event count: %d -> %d", eventsAfter, fg.eventCount())
	}

	// ---- Phase 4: calendar CRUD with ETags through the adapter ----
	created, err := adapter.CreateEvent(context.Background(), api.CalendarWrite{
		CalendarID: "primary", Name: "Meeting", RequestID: "evt-req-1",
		Start: clk.t, End: clk.t.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	cv, ok := created.(api.CalendarEventView)
	if !ok {
		t.Fatalf("create returned %T", created)
	}
	if cv.ID == "" || cv.ETag == "" {
		t.Fatalf("create returned id=%q etag=%q", cv.ID, cv.ETag)
	}
	// Stale ETag -> conflict.
	if _, err := adapter.UpdateEvent(context.Background(), cv.ID, api.CalendarWrite{
		CalendarID: "primary", Name: "Meeting v2", ETag: "stale",
		Start: clk.t, End: clk.t.Add(time.Hour),
	}); !errors.Is(err, dashboard.ErrConflict) {
		t.Fatalf("stale etag update err = %v, want conflict", err)
	}
	// Correct ETag -> new ETag.
	updated, err := adapter.UpdateEvent(context.Background(), cv.ID, api.CalendarWrite{
		CalendarID: "primary", Name: "Meeting v2", ETag: cv.ETag,
		Start: clk.t, End: clk.t.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("update event: %v", err)
	}
	uv := updated.(api.CalendarEventView)
	if uv.ETag == "" || uv.ETag == cv.ETag {
		t.Fatalf("update did not refresh etag: was %q now %q", cv.ETag, uv.ETag)
	}
	// Delete guarded by the fresh ETag.
	if err := adapter.DeleteEvent(context.Background(), "primary", cv.ID, uv.ETag); err != nil {
		t.Fatalf("delete event: %v", err)
	}

	// ---- Phase 5: read-only calendar is a forbidden write ----
	if _, err := adapter.CreateEvent(context.Background(), api.CalendarWrite{
		CalendarID: "read-only", Name: "Nope", Start: clk.t, End: clk.t.Add(time.Hour),
	}); !errors.Is(err, dashboard.ErrForbidden) {
		t.Fatalf("read-only create err = %v, want forbidden", err)
	}
	// A calendar off the allowlist is forbidden before any provider call.
	if _, err := adapter.CreateEvent(context.Background(), api.CalendarWrite{
		CalendarID: "not-allowed", Name: "Nope", Start: clk.t, End: clk.t.Add(time.Hour),
	}); !errors.Is(err, dashboard.ErrForbidden) {
		t.Fatalf("disallowed calendar create err = %v, want forbidden", err)
	}

	// ---- Phase 6: thermostat Apply = exactly ONE service write + readback ----
	before := fha.writeCount()
	setpt := 72.0
	out, err := adapter.Apply(context.Background(), api.ThermostatWrite{Mode: "heat", Target: &setpt})
	if err != nil {
		t.Fatalf("thermostat apply: %v", err)
	}
	if got := fha.writeCount() - before; got != 1 {
		t.Fatalf("thermostat service writes = %d, want exactly 1", got)
	}
	tv, ok := out.(api.ThermostatView)
	if !ok {
		t.Fatalf("apply returned %T", out)
	}
	if tv.Mode != "heat" || tv.Status != dashboard.StatusOK {
		t.Fatalf("thermostat readback = %+v", tv)
	}
}

// TestCredentialLoadingFailsClosed proves a credential is refused when the file
// is missing, under-scoped, for the wrong account, or readable beyond its owner.
func TestCredentialLoadingFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: filepath.Join(dir, "absent.json")}); err == nil {
		t.Fatal("missing credential file was accepted")
	}
	full := writeTokenFile(t, dir, "someone@example.com")
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: full, ExpectedAccount: "other@example.com"}); err == nil {
		t.Fatal("credential for the wrong account was accepted")
	}
	short := filepath.Join(dir, "short.json")
	if err := os.WriteFile(short, []byte(`{"access_token":"x","scopes":["https://www.googleapis.com/auth/calendar.events.owned"],"account":"someone@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: short}); err == nil {
		t.Fatal("credential missing required scopes was accepted")
	}
	loose := writeTokenFile(t, dir, "someone@example.com")
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: loose}); err == nil {
		t.Fatal("world-readable credential was accepted")
	}
	// A correctly formed, owner-only, fully-scoped file is accepted.
	ok := writeTokenFile(t, dir, "someone@example.com")
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: ok}); err != nil {
		t.Fatalf("valid credential was refused: %v", err)
	}
}

// TestRuntimeRequiredScopesIncludeSharedRead locks the runtime required scope set
// to include calendar.events.readonly (shared-calendar event reads) alongside the
// three owned/list/app scopes, and to stay Calendar-only.
func TestRuntimeRequiredScopesIncludeSharedRead(t *testing.T) {
	const sharedRead = "https://www.googleapis.com/auth/calendar.events.readonly"
	found := false
	for _, s := range RequiredCalendarScopes {
		if s == sharedRead {
			found = true
		}
		if !strings.HasPrefix(s, "https://www.googleapis.com/auth/calendar") {
			t.Fatalf("runtime required scope %q is not Calendar-only", s)
		}
	}
	if !found {
		t.Fatalf("RequiredCalendarScopes missing %q; have %v", sharedRead, RequiredCalendarScopes)
	}
	if len(RequiredCalendarScopes) != 4 {
		t.Fatalf("RequiredCalendarScopes = %v, want exactly four scopes", RequiredCalendarScopes)
	}
}

// TestRuntimeRejectsLegacyThreeGrantFile proves a credential file carrying the
// pre-repair three-scope grant is refused at runtime load, so an operator cannot
// serve shared calendars with a credential that cannot read them.
func TestRuntimeRejectsLegacyThreeGrantFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "legacy.json")
	body := `{"access_token":"x","refresh_token":"","scopes":[` +
		`"https://www.googleapis.com/auth/calendar.events.owned",` +
		`"https://www.googleapis.com/auth/calendar.calendarlist.readonly",` +
		`"https://www.googleapis.com/auth/calendar.app.created"],"account":"someone@example.com"}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCalendarCredentials(context.Background(), CredentialOptions{Path: p}); err == nil {
		t.Fatal("legacy three-scope credential was accepted")
	}
}

// writeTokenFile writes a Calendar-only token file with owner-only permissions.
// Each call uses a distinct file name so mode/permission variations in one test
// cannot interfere with another's file.
func writeTokenFile(t *testing.T, dir, account string) string {
	t.Helper()
	scopes := make([]string, 0, len(RequiredCalendarScopes))
	for _, s := range RequiredCalendarScopes {
		scopes = append(scopes, fmt.Sprintf("%q", s))
	}
	body := fmt.Sprintf(`{"access_token":"fake-access","refresh_token":"","scopes":[%s],"account":%q}`,
		strings.Join(scopes, ","), account)
	f, err := os.CreateTemp(dir, "calendar-token-*.json")
	if err != nil {
		t.Fatal(err)
	}
	p := f.Name()
	f.Close()
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// staticSource adapts one durable store to the Reconciler's StoreSource seam.
type staticSource struct{ store *dashboard.Store }

func (s *staticSource) InteractiveDeviceIDs() []string { return []string{"scribe"} }
func (s *staticSource) DashboardStore(string) (*dashboard.Store, error) {
	return s.store, nil
}

// TestAckRecordsTruthfulPerSegmentRemoteIDs is the F4 red reproduction. Before
// the repair, AckOutbox stored the CALENDAR id in a single RemoteEventID field,
// so the ledger claimed one remote marker that was neither an event id nor a
// per-segment reference. This drives a two-segment pause/resume session through
// the real reconciler into the fake Google, then asserts the ledger references
// the ACTUAL emitted per-segment event ids, in order, and the real calendar.
func TestAckRecordsTruthfulPerSegmentRemoteIDs(t *testing.T) {
	fg := newFakeGoogle()
	gsrv := httptest.NewServer(fg.handler())
	defer gsrv.Close()
	cc := calendarClientFor(t, gsrv.URL)

	clk := &testClock{t: time.Date(2026, 2, 3, 9, 0, 0, 0, time.UTC)}
	storePath := filepath.Join(t.TempDir(), "scribe.json")
	store := newStore(t, storePath, clk)

	// Two running intervals around one pause, exactly as the end-to-end sample.
	if _, err := store.Timer(dashboard.TimerAction{Action: "start", Name: "Deep work", RequestID: "f4-1"}); err != nil {
		t.Fatalf("start: %v", err)
	}
	clk.t = clk.t.Add(5 * time.Minute)
	snap := store.Snapshot()
	if _, err := store.Timer(dashboard.TimerAction{Action: "pause", Revision: snap.Revision}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	clk.t = clk.t.Add(10 * time.Minute)
	snap = store.Snapshot()
	if _, err := store.Timer(dashboard.TimerAction{Action: "resume", Revision: snap.Revision}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	clk.t = clk.t.Add(30 * time.Minute)
	if err := store.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	items := store.Outbox()
	if len(items) != 1 || len(items[0].Intervals) != 2 {
		t.Fatalf("setup: outbox=%d intervals=%d, want 1/2", len(items), len(items[0].Intervals))
	}
	itemID := items[0].ID

	rec, err := NewReconciler(&staticSource{store: store}, calendar.NewFocusLog(cc), ReconcilerOptions{Log: discardLogger()})
	if err != nil {
		t.Fatalf("reconciler: %v", err)
	}
	if a := rec.RunOnce(context.Background()); a != 1 {
		t.Fatalf("acked = %d, want 1", a)
	}

	calID, ids, synced, ok := store.LedgerReference(itemID)
	if !ok {
		t.Fatalf("ledger reference for %q missing", itemID)
	}
	if !synced {
		t.Fatalf("ledger entry not marked synced")
	}
	if calID == "" {
		t.Fatalf("ledger reference has no calendar id")
	}
	// The references must be the ACTUAL emitted event ids, one per running
	// segment, not the calendar id and not a single opaque marker.
	if len(ids) != 2 {
		t.Fatalf("ledger remote ids = %v, want 2 (one per running segment)", ids)
	}
	emitted := fg.eventIDs(calID)
	if len(emitted) != 2 {
		t.Fatalf("fake google has %d events in %s, want 2", len(emitted), calID)
	}
	got := append([]string(nil), ids...)
	sort.Strings(got)
	for i := range got {
		if got[i] != emitted[i] {
			t.Fatalf("ledger ids %v do not match emitted %v", got, emitted)
		}
	}
	// The legacy single-marker field must not be repurposed to hold a calendar
	// id by the new path; the calendar id lives in its own field.
	if calID == got[0] {
		t.Fatalf("calendar id %q stored as a remote event id", calID)
	}
}

// TestLegacyLedgerReferenceLoads proves a state file written before per-segment
// references existed still loads and reads back honestly (Synced true, empty
// per-segment ids), so the schema change is backward compatible.
func TestLegacyLedgerReferenceLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scribe.json")
	// A minimal legacy state: one synced ledger entry using the OLD field only.
	legacy := `{"revision":1,"ledger":[{"id":"legacy-1","name":"Old","start":"2026-01-02T09:00:00Z","end":"2026-01-02T09:25:00Z","focused_seconds":1500,"synced":true,"remote_event_id":"old-remote-id"}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("UTC")
	s, err := dashboard.Open(dashboard.Options{MaxSessionMinutes: 25, Path: path, Location: loc, FocusMinutes: 25, BreakMinutes: 5})
	if err != nil {
		t.Fatalf("open legacy state: %v", err)
	}
	calID, ids, synced, ok := s.LedgerReference("legacy-1")
	if !ok || !synced {
		t.Fatalf("legacy reference ok=%v synced=%v, want true/true", ok, synced)
	}
	if calID != "" || len(ids) != 0 {
		t.Fatalf("legacy reference calID=%q ids=%v, want empty (old field only)", calID, ids)
	}
	// The old marker must survive in the ledger view as before.
	snap := s.Snapshot()
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("legacy ledger entries = %d, want 1", len(snap.FocusLog.Entries))
	}
}
