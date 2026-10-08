package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGoogle is a minimal in-memory Google Calendar v3 stand-in. It verifies the
// wire shape the client produces and returns realistic responses, including
// If-Match conflicts and paging.
type fakeGoogle struct {
	mu        sync.Mutex
	calendars map[string]*fakeCalendar
	events    map[string]map[string]*wireEvent // calendarID -> eventID -> event
	clist     []wireCalendarListEntry
	// hits counts requests per "METHOD path" for cache/pagination assertions.
	hits map[string]int
	// failNext, when set, makes the next matching request return this status.
	nextStatus int
	nextMatch  string
	// pageSize caps events.list; 0 means all.
	pageSize int
}

type fakeCalendar struct {
	id          string
	summary     string
	description string
	accessRole  string
	primary     bool
}

func newFakeGoogle() *fakeGoogle {
	return &fakeGoogle{
		calendars: map[string]*fakeCalendar{},
		events:    map[string]map[string]*wireEvent{},
		hits:      map[string]int{},
	}
}

func (f *fakeGoogle) addCalendar(id, summary, role, desc string) {
	f.calendars[id] = &fakeCalendar{id: id, summary: summary, description: desc, accessRole: role}
	if f.events[id] == nil {
		f.events[id] = map[string]*wireEvent{}
	}
}

func (f *fakeGoogle) count(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[method+" "+path]
}

func (f *fakeGoogle) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeGoogle) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	f.hits[key]++

	if f.nextStatus != 0 && strings.Contains(key, f.nextMatch) {
		code := f.nextStatus
		f.nextStatus, f.nextMatch = 0, ""
		http.Error(w, `{"error":{"code":`+fmt.Sprint(code)+`}}`, code)
		return
	}

	p := r.URL.Path
	switch {
	case r.Method == "GET" && p == "/users/me/calendarList":
		var items []wireCalendarListEntry
		for _, c := range f.calendars {
			items = append(items, wireCalendarListEntry{ID: c.id, Summary: c.summary, AccessRole: c.accessRole, Primary: c.primary})
		}
		json.NewEncoder(w).Encode(wireCalendarList{Items: items})
	case r.Method == "GET" && strings.HasPrefix(p, "/users/me/calendarList/"):
		id := lastSegment(p)
		c, ok := f.calendars[id]
		if !ok {
			http.Error(w, `{"error":{"code":404}}`, 404)
			return
		}
		json.NewEncoder(w).Encode(wireCalendarListEntry{ID: c.id, Summary: c.summary, AccessRole: c.accessRole, Description: c.description})
	case r.Method == "POST" && p == "/calendars":
		var body wireCalendarListEntry
		json.NewDecoder(r.Body).Decode(&body)
		id := "cal-focus-1"
		f.addCalendar(id, body.Summary, "owner", body.Description)
		json.NewEncoder(w).Encode(wireCalendarListEntry{ID: id, Summary: body.Summary, AccessRole: "owner"})
	case r.Method == "GET" && strings.Contains(p, "/events/"):
		cal, ev := f.lookup(w, p)
		if ev == nil {
			return
		}
		_ = cal
		json.NewEncoder(w).Encode(ev)
	case r.Method == "GET" && strings.Contains(p, "/events"):
		f.listEvents(w, r)
	case r.Method == "POST" && strings.Contains(p, "/events"):
		f.insertEvent(w, r)
	case r.Method == "PATCH" && strings.Contains(p, "/events/"):
		f.patchEvent(w, r)
	case r.Method == "DELETE" && strings.Contains(p, "/events/"):
		f.deleteEvent(w, r)
	default:
		http.Error(w, "unhandled: "+key, 501)
	}
}

func (f *fakeGoogle) lookup(w http.ResponseWriter, p string) (string, *wireEvent) {
	// /calendars/{cal}/events/{id} -> ["calendars","{cal}","events","{id}"]
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) != 4 {
		http.Error(w, "bad path", 400)
		return "", nil
	}
	calID := parts[1]
	evID := parts[3]
	m, ok := f.events[calID]
	if !ok {
		http.Error(w, `{"error":{"code":404}}`, 404)
		return "", nil
	}
	ev := m[evID]
	if ev == nil {
		http.Error(w, `{"error":{"code":404}}`, 404)
		return "", nil
	}
	return calID, ev
}

func (f *fakeGoogle) listEvents(w http.ResponseWriter, r *http.Request) {
	calID := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[1]
	q := r.URL.Query()
	var items []wireEvent
	for _, ev := range f.events[calID] {
		if ev.Status == "cancelled" {
			continue
		}
		items = append(items, *ev)
	}
	// Stable order by start dateTime/date.
	sortWireEvents(items)
	resp := wireEventsList{Items: items}
	if f.pageSize > 0 && len(items) > f.pageSize {
		start := 0
		if pt := q.Get("pageToken"); pt != "" {
			fmt.Sscanf(pt, "page-%d", &start)
		}
		end := start + f.pageSize
		if end > len(items) {
			end = len(items)
		}
		resp.Items = items[start:end]
		if end < len(items) {
			resp.NextPageToken = fmt.Sprintf("page-%d", end)
		}
	}
	json.NewEncoder(w).Encode(resp)
}

func (f *fakeGoogle) insertEvent(w http.ResponseWriter, r *http.Request) {
	calID := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[1]
	var ev wireEvent
	json.NewDecoder(r.Body).Decode(&ev)
	if ev.ID == "" {
		ev.ID = "auto-" + fmt.Sprint(len(f.events[calID])+1)
	}
	if _, dup := f.events[calID][ev.ID]; dup {
		http.Error(w, `{"error":{"code":409,"message":"duplicate"}}`, 409)
		return
	}
	ev.ETag = `"etag-` + ev.ID + `"`
	ev.Status = "confirmed"
	f.events[calID][ev.ID] = &ev
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(ev)
}

func (f *fakeGoogle) patchEvent(w http.ResponseWriter, r *http.Request) {
	_, ev := f.lookup(w, r.URL.Path)
	if ev == nil {
		return
	}
	im := r.Header.Get("If-Match")
	if im != "" && im != ev.ETag {
		http.Error(w, `{"error":{"code":412,"message":"precondition failed"}}`, 412)
		return
	}
	var patch wireEvent
	json.NewDecoder(r.Body).Decode(&patch)
	// PATCH preserves unrelated fields: only apply the bounded ones.
	ev.Summary = patch.Summary
	ev.Description = patch.Description
	ev.Start = patch.Start
	ev.End = patch.End
	ev.ETag = `"etag-` + ev.ID + `-v2"`
	json.NewEncoder(w).Encode(ev)
}

func (f *fakeGoogle) deleteEvent(w http.ResponseWriter, r *http.Request) {
	calID, ev := f.lookup(w, r.URL.Path)
	if ev == nil {
		return
	}
	im := r.Header.Get("If-Match")
	if im != "" && im != ev.ETag {
		http.Error(w, `{"error":{"code":412}}`, 412)
		return
	}
	delete(f.events[calID], ev.ID)
	w.WriteHeader(http.StatusNoContent)
}

func sortWireEvents(ev []wireEvent) {
	less := func(i, j int) bool {
		return startKey(ev[i]) < startKey(ev[j])
	}
	for i := 1; i < len(ev); i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			ev[j], ev[j-1] = ev[j-1], ev[j]
		}
	}
}

func startKey(e wireEvent) string {
	if e.Start == nil {
		return ""
	}
	if e.Start.Date != "" {
		return e.Start.Date
	}
	return e.Start.DateTime
}

func lastSegment(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	return parts[len(parts)-1]
}

func newTestClient(t *testing.T, f *fakeGoogle) *Client {
	t.Helper()
	srv := f.server(t)
	c, err := NewWithBase(srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// --- tests ---

func TestListCalendarsReportsWritable(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	f.addCalendar("partner", "Partner", "owner", "")
	f.addCalendar("rgtFPFFo7J", "Family", "writer", "")
	f.addCalendar("holidays", "Holidays", "reader", "")
	c := newTestClient(t, f)
	cals, err := c.ListCalendars(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, cal := range cals {
		got[cal.ID] = cal.Writable
	}
	if !got["primary"] || !got["partner"] || !got["rgtFPFFo7J"] {
		t.Fatalf("expected owner/writer writable, got %+v", got)
	}
	if got["holidays"] {
		t.Fatalf("reader calendar must not be writable: %+v", got)
	}
}

func TestCRUDRoundTrip(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	ctx := context.Background()

	loc, _ := time.LoadLocation("America/Los_Angeles")
	start := time.Date(2026, 10, 6, 9, 0, 0, 0, loc)
	ev, err := c.CreateEvent(ctx, "primary", EventInput{
		Name: "Design review", Description: "<b>Agenda</b> &amp; notes",
		Start: start, End: start.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID == "" || ev.ETag == "" {
		t.Fatalf("create returned no id/etag: %+v", ev)
	}
	if ev.Description != "Agenda & notes" {
		t.Fatalf("description not plain-texted: %q", ev.Description)
	}

	got, err := c.GetEvent(ctx, "primary", ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Design review" || got.ETag != ev.ETag {
		t.Fatalf("get mismatch: %+v", got)
	}

	edited, err := c.UpdateEvent(ctx, "primary", ev.ID, got.ETag, EventInput{
		Name: "Design review v2", Description: "tightened",
		Start: start, End: start.Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Name != "Design review v2" || edited.ETag == got.ETag {
		t.Fatalf("edit mismatch: %+v", edited)
	}

	if err := c.DeleteEvent(ctx, "primary", ev.ID, edited.ETag); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetEvent(ctx, "primary", ev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found after delete, got %v", err)
	}
}

func TestUpdateStaleETagConflicts(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	ctx := context.Background()
	loc, _ := time.LoadLocation("America/Los_Angeles")
	start := time.Date(2026, 10, 6, 9, 0, 0, 0, loc)
	ev, err := c.CreateEvent(ctx, "primary", EventInput{Name: "A", Start: start, End: start.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	// Someone else edited it: our old etag is stale.
	_, err = c.UpdateEvent(ctx, "primary", ev.ID, `"etag-stale"`, EventInput{Name: "B", Start: start, End: start.Add(time.Hour)})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	if err := c.DeleteEvent(ctx, "primary", ev.ID, `"etag-stale"`); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on delete, got %v", err)
	}
}

func TestDeleteRequiresETag(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	loc, _ := time.LoadLocation("America/Los_Angeles")
	start := time.Date(2026, 10, 6, 9, 0, 0, 0, loc)
	ev, _ := c.CreateEvent(context.Background(), "primary", EventInput{Name: "A", Start: start, End: start.Add(time.Hour)})
	if err := c.DeleteEvent(context.Background(), "primary", ev.ID, ""); err == nil {
		t.Fatal("expected delete without etag to fail")
	}
	if _, err := c.UpdateEvent(context.Background(), "primary", ev.ID, "", EventInput{Name: "B", Start: start, End: start.Add(time.Hour)}); err == nil {
		t.Fatal("expected update without etag to fail")
	}
}

func TestPaginationTraversesAllPages(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	f.pageSize = 2
	loc, _ := time.LoadLocation("America/Los_Angeles")
	base := time.Date(2026, 10, 6, 8, 0, 0, 0, loc)
	for i := 0; i < 5; i++ {
		s := base.Add(time.Duration(i) * time.Hour)
		f.events["primary"][fmt.Sprintf("ev%d", i)] = &wireEvent{
			ID: fmt.Sprintf("ev%d", i), Summary: fmt.Sprintf("E%d", i), Status: "confirmed",
			Start: &wireDateTime{DateTime: s.Format(time.RFC3339)},
			End:   &wireDateTime{DateTime: s.Add(30 * time.Minute).Format(time.RFC3339)},
		}
	}
	c := newTestClient(t, f)
	evs, err := c.ListEvents(context.Background(), "primary", ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 5 {
		t.Fatalf("expected 5 events across pages, got %d", len(evs))
	}
	if f.count("GET", "/calendars/primary/events") < 3 {
		t.Fatalf("expected at least 3 page requests, got %d", f.count("GET", "/calendars/primary/events"))
	}
}

func TestUnauthorizedAndForbidden(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	f.nextMatch = "calendarList"
	f.nextStatus = 401
	if _, err := c.ListCalendars(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
	f.nextMatch = "calendarList"
	f.nextStatus = 403
	if _, err := c.ListCalendars(context.Background()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestListEventsSendsQuery(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	// capture query via a wrapping handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("singleEvents") != "true" || q.Get("orderBy") != "startTime" {
			t.Errorf("missing expansion query: %v", q)
		}
		if q.Get("timeMin") == "" || q.Get("timeMax") == "" {
			t.Errorf("missing bounds: %v", q)
		}
		json.NewEncoder(w).Encode(wireEventsList{})
	}))
	defer srv.Close()
	cc, _ := NewWithBase(srv.URL, srv.Client())
	if _, err := cc.ListEvents(context.Background(), "primary", ListOptions{
		TimeMin: "2026-10-06T00:00:00-07:00", TimeMax: "2026-10-07T00:00:00-07:00", TimeZone: "America/Los_Angeles",
	}); err != nil {
		t.Fatal(err)
	}
	_ = c
}
