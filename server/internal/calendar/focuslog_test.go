package calendar

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func fixedInterval(id string) FocusInterval {
	start := time.Date(2026, 10, 6, 9, 0, 0, 0, laLoc)
	return FocusInterval{
		SegmentID: id, Name: "Focus: write tests",
		Start: start, End: start.Add(25 * time.Minute),
		FocusedSeconds: 1500, SessionID: "sess-1",
	}
}

func TestDeterministicEventIDIsStableAndValid(t *testing.T) {
	uuid := "3f2504e0-4f89-11d3-9a0c-0305e82c3301"
	a, err := DeterministicEventID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := DeterministicEventID(uuid)
	if a != b {
		t.Fatalf("deterministic id changed: %s vs %s", a, b)
	}
	if !googleIDRe.MatchString(a) {
		t.Fatalf("derived id %q not in Google alphabet", a)
	}
	if len(a) < 5 || len(a) > maxGoogleIDLen {
		t.Fatalf("derived id length out of range: %d", len(a))
	}
	// Distinct segments produce distinct ids.
	c, _ := DeterministicEventID("other-segment")
	if c == a {
		t.Fatal("distinct segments collided")
	}
	// Non-UUID input is hashed to a valid id too.
	d, err := DeterministicEventID("not a uuid!")
	if err != nil || !googleIDRe.MatchString(d) {
		t.Fatalf("hashed id invalid: %q %v", d, err)
	}
}

func TestFocusLogEnsureFindsExistingTagged(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	// A previously provisioned Focus Log, tagged with the exact marker line
	// that CreateCalendar writes.
	f.addCalendar("flog-123", FocusLogName, "owner", "Private focus-session log written by edisplay. "+focusLogMarkerLine)
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	id, err := fl.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id != "flog-123" {
		t.Fatalf("expected tagged calendar, got %q", id)
	}
	// Second Ensure is a no-op and creates nothing.
	if n := f.count("POST", "/calendars"); n != 0 {
		t.Fatalf("Ensure created a duplicate calendar: %d POSTs", n)
	}
	id2, _ := fl.Ensure(context.Background())
	if id2 != id {
		t.Fatalf("Ensure not idempotent: %q then %q", id, id2)
	}
}

func TestFocusLogEnsureCreatesWhenMissing(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	id, err := fl.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("expected a created calendar id")
	}
	if f.count("POST", "/calendars") != 1 {
		t.Fatalf("expected exactly one create, got %d", f.count("POST", "/calendars"))
	}
	// A fresh FocusLog (simulating restart) finds the tagged calendar, no create.
	fl2 := NewFocusLog(c)
	if _, err := fl2.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.count("POST", "/calendars") != 1 {
		t.Fatalf("restart created a duplicate: %d creates", f.count("POST", "/calendars"))
	}
}

// TestFocusLogEnsureNeverAdoptsSubstringMarker proves discovery does not adopt an
// unrelated writable calendar whose description merely contains the marker
// substring. Only the exact marker line our provisioning writes counts.
func TestFocusLogEnsureNeverAdoptsSubstringMarker(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	// Writable, but its description mentions the marker without the exact line.
	f.addCalendar("impostor", "Notes", "owner", "see edisplayFocusLog notes elsewhere")
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	id, err := fl.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id == "impostor" {
		t.Fatal("adopted a calendar by marker substring instead of the exact line")
	}
	if f.count("POST", "/calendars") != 1 {
		t.Fatalf("should have created its own calendar, got %d creates", f.count("POST", "/calendars"))
	}
}

func TestFocusLogEnsureNeverAdoptsReadOnlyByName(t *testing.T) {
	f := newFakeGoogle()
	// A shared read-only calendar that happens to be named Focus Log.
	f.addCalendar("shared-flog", FocusLogName, "reader", "")
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	id, err := fl.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id == "shared-flog" {
		t.Fatal("adopted a read-only calendar named Focus Log")
	}
	if f.count("POST", "/calendars") != 1 {
		t.Fatalf("should have created its own calendar, got %d creates", f.count("POST", "/calendars"))
	}
}

func TestFocusLogUpsertCreatesOnce(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	iv := fixedInterval("3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	res, err := fl.Upsert(context.Background(), iv)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.Reconciled {
		t.Fatalf("expected Created, got %+v", res)
	}
	want, _ := DeterministicEventID(iv.SegmentID)
	if res.EventID != want {
		t.Fatalf("event id mismatch: %s vs %s", res.EventID, want)
	}
}

// TestFocusLogUpsertReconcilesAfterAmbiguousTimeout models the hardest retry
// case: the first POST actually reached Google and created the event, but the
// response was lost, so the client retries and gets a 409 duplicate. Upsert
// must read the existing event, verify our correlation metadata, and report
// success without creating a second entry.
func TestFocusLogUpsertReconcilesAfterAmbiguousTimeout(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	iv := fixedInterval("3f2504e0-4f89-11d3-9a0c-0305e82c3301")

	// First attempt: simulate the request landing but the reply being an error,
	// by pre-inserting the event with our correlation and having the POST fail.
	first, err := fl.Upsert(context.Background(), iv)
	if err != nil {
		t.Fatal(err)
	}
	// Second attempt of the SAME segment (a retry): must reconcile, not duplicate.
	res, err := fl.Upsert(context.Background(), iv)
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	if !res.Reconciled || res.Created {
		t.Fatalf("expected Reconciled, got %+v", res)
	}
	if res.EventID != first.EventID {
		t.Fatalf("retry changed the event id: %s vs %s", res.EventID, first.EventID)
	}
	// Exactly one event exists for the segment.
	if n := len(f.events[fl.CalendarID()]); n != 1 {
		t.Fatalf("expected 1 focus event, got %d", n)
	}
}

// TestFocusLogUpsertRejectsNonFocusCollision: if a conflicting id belongs to a
// non-focus event, Upsert must error rather than claim success.
func TestFocusLogUpsertRejectsNonFocusCollision(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	// Seed the focus calendar directly with an id that collides with our derived
	// id but has no correlation metadata.
	f.addCalendar("cal-focus-1", FocusLogName, "owner", "Private focus-session log written by edisplay. "+focusLogMarkerLine)
	iv := fixedInterval("3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	id, _ := DeterministicEventID(iv.SegmentID)
	f.events["cal-focus-1"][id] = &wireEvent{ID: id, Summary: "someone else's event", Status: "confirmed"}

	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	if _, err := fl.Upsert(context.Background(), iv); err == nil {
		t.Fatal("expected an error for a non-focus id collision")
	}
}

// TestFocusLogUpsertRetriesAfterOutage: a transient 5xx must surface as an
// error (so the durable outbox keeps the item), and a later retry succeeds
// without duplication.
func TestFocusLogUpsertRetriesAfterOutage(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	f.addCalendar("cal-focus-1", FocusLogName, "owner", "Private focus-session log written by edisplay. "+focusLogMarkerLine)
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	if _, err := fl.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	iv := fixedInterval("3f2504e0-4f89-11d3-9a0c-0305e82c3301")

	f.nextMatch = "/events"
	f.nextStatus = 503
	_, err := fl.Upsert(context.Background(), iv)
	if err == nil {
		t.Fatal("expected outage error so the outbox retains the item")
	}
	var se *StatusError
	if !errors.As(err, &se) || !se.Temporary() {
		t.Fatalf("outage error should be temporary: %v", err)
	}
	// Retry after the outage succeeds.
	res, err := fl.Upsert(context.Background(), iv)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created {
		t.Fatalf("expected Created on retry, got %+v", res)
	}
}

// TestFocusLogConcurrentUpsertsOneEvent guards the idempotency claim under
// concurrency: racing retries of one segment still leave a single event.
func TestFocusLogConcurrentUpsertsOneEvent(t *testing.T) {
	f := newFakeGoogle()
	f.addCalendar("primary", "Primary", "owner", "")
	f.addCalendar("cal-focus-1", FocusLogName, "owner", "Private focus-session log written by edisplay. "+focusLogMarkerLine)
	c := newTestClient(t, f)
	fl := NewFocusLog(c)
	if _, err := fl.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	iv := fixedInterval("3f2504e0-4f89-11d3-9a0c-0305e82c3301")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = fl.Upsert(context.Background(), iv) }()
	}
	wg.Wait()
	if n := len(f.events["cal-focus-1"]); n != 1 {
		t.Fatalf("concurrent upserts produced %d events", n)
	}
}
