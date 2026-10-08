package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"edisplay/internal/dashboard"
)

var threeCalendars = []CalendarMetaView{
	{ID: "primary", Name: "Zeeshan", Writable: true},
	{ID: "layla", Name: "Layla", Writable: true},
	{ID: "akkasuddin", Name: "Akkasuddin", Writable: false},
}

func hideEvents() []CalendarEventView {
	return []CalendarEventView{
		{ID: "e1", CalendarID: "primary", Name: "Mine"},
		{ID: "e2", CalendarID: "layla", Name: "Hers"},
		{ID: "e3", CalendarID: "akkasuddin", Name: "His"},
	}
}

// filterProvider additionally implements CalendarFilter and records what it was asked to hide.
type filterProvider struct {
	fakeProvider
	seenHidden map[string]bool
	filtered   int
}

func (p *filterProvider) EventsExcluding(ctx context.Context, hidden map[string]bool) (any, error) {
	p.filtered++
	p.seenHidden = hidden
	var evs []CalendarEventView
	for _, e := range p.events {
		if !hidden[e.CalendarID] {
			evs = append(evs, e)
		}
	}
	return CalendarView{Status: dashboard.StatusOK, Calendars: threeCalendars, Events: evs}, nil
}

func eventNames(t *testing.T, dash map[string]any) []string {
	t.Helper()
	cal, _ := dash["calendar"].(map[string]any)
	evs, _ := cal["events"].([]any)
	var out []string
	for _, e := range evs {
		out = append(out, e.(map[string]any)["name"].(string))
	}
	return out
}

func calendarIDs(t *testing.T, dash map[string]any) string {
	t.Helper()
	cal, _ := dash["calendar"].(map[string]any)
	var ids []string
	for _, c := range cal["calendars"].([]any) {
		ids = append(ids, c.(map[string]any)["id"].(string))
	}
	return strings.Join(ids, ",")
}

// A provider without CalendarFilter still honours ?hide= (events are filtered after the fact).
func TestHiddenCalendarsFilteredForPlainProvider(t *testing.T) {
	fp := &fakeProvider{events: hideEvents()}
	e := setupPrompt(t, fp)
	_, all := e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if got := strings.Join(eventNames(t, all), ","); got != "Mine,Hers,His" {
		t.Fatalf("no hide: %s", got)
	}
	_, hid := e.req(t, "GET", "/api/dashboard?hide=layla", "scribe-key-123456", "")
	if got := strings.Join(eventNames(t, hid), ","); got != "Mine,His" {
		t.Fatalf("hide=layla: %s", got)
	}
	_, none := e.req(t, "GET", "/api/dashboard?hide=primary,layla,akkasuddin", "scribe-key-123456", "")
	if got := eventNames(t, none); len(got) != 0 {
		t.Fatalf("hiding every calendar must leave no events, got %v", got)
	}
}

// A CalendarFilter provider is told what to skip, and every calendar is still listed
// so the client can show a switch for each.
func TestHiddenCalendarsPassedToFilterProvider(t *testing.T) {
	fp := &filterProvider{fakeProvider: fakeProvider{events: hideEvents()}}
	e := setupInteractive(t)
	e.api.SetProviders(fp, fp)

	_, plain := e.req(t, "GET", "/api/dashboard", "scribe-key-123456", "")
	if fp.filtered != 0 {
		t.Fatal("without ?hide= the plain Events path must be used")
	}
	if got := strings.Join(eventNames(t, plain), ","); got != "Mine,Hers,His" {
		t.Fatalf("no hide: %s", got)
	}

	_, hid := e.req(t, "GET", "/api/dashboard?hide=layla,akkasuddin", "scribe-key-123456", "")
	if fp.filtered != 1 || !fp.seenHidden["layla"] || !fp.seenHidden["akkasuddin"] || fp.seenHidden["primary"] {
		t.Fatalf("provider saw hidden=%v after %d calls", fp.seenHidden, fp.filtered)
	}
	if got := strings.Join(eventNames(t, hid), ","); got != "Mine" {
		t.Fatalf("hide two: %s", got)
	}
	if got := calendarIDs(t, hid); got != "primary,layla,akkasuddin" {
		t.Fatalf("every calendar must stay listed, got %s", got)
	}
}

func TestHideListIsBounded(t *testing.T) {
	var ids []string
	for i := 0; i < 40; i++ {
		ids = append(ids, fmt.Sprintf("cal%d", i))
	}
	r := httptest.NewRequest("GET", "/api/dashboard?hide=,,"+strings.Join(ids, ",")+","+strings.Repeat("x", 500), nil)
	got := hiddenCalendars(r)
	if len(got) != maxHiddenCalendars {
		t.Fatalf("hide list must be capped at %d, got %d", maxHiddenCalendars, len(got))
	}
	if got[strings.Repeat("x", 500)] {
		t.Fatal("an over-long id must be ignored")
	}
	if hiddenCalendars(httptest.NewRequest("GET", "/api/dashboard", nil)) != nil {
		t.Fatal("no ?hide= means no filtering")
	}
}
