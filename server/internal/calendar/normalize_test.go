package calendar

import (
	"testing"
	"time"
)

var laLoc = mustLoad("America/Los_Angeles")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func TestPlainTextStripsHTML(t *testing.T) {
	cases := map[string]string{
		"<b>bold</b> and <i>italic</i>": "bold and italic",
		"line1<br>line2":                "line1line2",
		"a &amp; b &lt;c&gt;":           "a & b <c>",
		"&lt;b&gt;literal&lt;/b&gt;":    "<b>literal</b>",
		"":                              "",
		"  spaced  ":                    "spaced",
	}
	for in, want := range cases {
		if got := plainText(in); got != want {
			t.Errorf("plainText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeAllDayKeepsExclusiveEnd(t *testing.T) {
	e := Event{ID: "x", AllDay: true, Start: "2026-10-06", End: "2026-10-07", Name: "Holiday"}
	got, err := Normalize(e, laLoc)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AllDay || got.Start != "2026-10-06" || got.End != "2026-10-07" {
		t.Fatalf("all-day not preserved: %+v", got)
	}
}

func TestNormalizeAllDaySingleDayGetsExclusiveEnd(t *testing.T) {
	e := Event{ID: "x", AllDay: true, Start: "2026-10-06", End: ""}
	got, err := Normalize(e, laLoc)
	if err != nil {
		t.Fatal(err)
	}
	if got.End != "2026-10-07" {
		t.Fatalf("missing exclusive end not defaulted: %+v", got)
	}
}

func TestNormalizeAllDayRejectsZeroLength(t *testing.T) {
	// A zero-length all-day range is a caller/source error, not a one-day event.
	e := Event{ID: "x", AllDay: true, Start: "2026-10-06", End: "2026-10-06"}
	if _, err := Normalize(e, laLoc); err == nil {
		t.Fatal("expected rejection of zero-length all-day range (end == start)")
	}
}

func TestNormalizeAllDayRejectsInverted(t *testing.T) {
	e := Event{ID: "x", AllDay: true, Start: "2026-10-07", End: "2026-10-06"}
	if _, err := Normalize(e, laLoc); err == nil {
		t.Fatal("expected rejection of inverted all-day range (end before start)")
	}
}

func TestNormalizeAllDayRejectsMalformedBounds(t *testing.T) {
	cases := []Event{
		{ID: "badstart", AllDay: true, Start: "2026-13-01", End: "2026-13-02"},
		{ID: "badend", AllDay: true, Start: "2026-10-06", End: "2026-10-99"},
	}
	for _, e := range cases {
		if _, err := Normalize(e, laLoc); err == nil {
			t.Fatalf("expected rejection of malformed all-day bounds: %+v", e)
		}
	}
}

func TestNormalizeAllDayExclusiveEndUnchanged(t *testing.T) {
	// A caller-supplied, already-correct exclusive end must not be shifted.
	e := Event{ID: "x", AllDay: true, Start: "2026-10-06", End: "2026-10-08"}
	got, err := Normalize(e, laLoc)
	if err != nil {
		t.Fatal(err)
	}
	if got.End != "2026-10-08" {
		t.Fatalf("exclusive end was changed: %+v", got)
	}
}

func TestNormalizeTimedConvertsToDisplayZone(t *testing.T) {
	// 09:00 America/Los_Angeles in October is PDT (UTC-7) -> 16:00Z.
	e := Event{ID: "x", Start: "2026-10-06T16:00:00Z", End: "2026-10-06T17:00:00Z"}
	got, err := Normalize(e, laLoc)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := time.Parse(time.RFC3339, got.Start)
	if st.Hour() != 9 {
		t.Fatalf("start not in display zone: %s", got.Start)
	}
	if off := st.Format("-07:00"); off != "-07:00" {
		t.Fatalf("expected PDT offset -07:00, got %s", off)
	}
	en, _ := time.Parse(time.RFC3339, got.End)
	if en.Hour() != 10 {
		t.Fatalf("end not in display zone: %s", got.End)
	}
}

func TestDayBoundsHandlesDST(t *testing.T) {
	// 2026 DST in the US ends Nov 1. Nov 1 local day is 25 hours.
	dstEnd, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-01 12:00", laLoc)
	s, e := DayBounds(dstEnd, laLoc)
	if d := e.Sub(s); d != 25*time.Hour {
		t.Fatalf("DST-end day should be 25h, got %v", d)
	}
	// Spring forward 2026-03-08 is 23 hours.
	dstStart, _ := time.ParseInLocation("2006-01-02 15:04", "2026-03-08 12:00", laLoc)
	s2, e2 := DayBounds(dstStart, laLoc)
	if d := e2.Sub(s2); d != 23*time.Hour {
		t.Fatalf("DST-start day should be 23h, got %v", d)
	}
	// A normal day is 24h.
	normal, _ := time.ParseInLocation("2006-01-02 15:04", "2026-07-15 12:00", laLoc)
	s3, e3 := DayBounds(normal, laLoc)
	if d := e3.Sub(s3); d != 24*time.Hour {
		t.Fatalf("normal day should be 24h, got %v", d)
	}
	if s3.Hour() != 0 || e3.Hour() != 0 {
		t.Fatalf("bounds must start/end at local midnight: %v %v", s3, e3)
	}
}

func TestDayBoundsCoversMidnightCrossingEvent(t *testing.T) {
	day, _ := time.ParseInLocation("2006-01-02", "2026-10-06", laLoc)
	s, e := DayBounds(day, laLoc)
	// An event starting 23:00 local and ending 01:00 next day has its START
	// inside the day window, so Google returns it (timeMax is exclusive on the
	// event's start). The caller renders the crossing tail on the next day.
	evStart := s.Add(23 * time.Hour)
	evEnd := evStart.Add(2 * time.Hour)
	if evStart.Before(s) || !evStart.Before(e) {
		t.Fatalf("late-start event should be inside the day window: %v not in %v..%v", evStart, s, e)
	}
	ev := Event{ID: "x", Start: evStart.Format(time.RFC3339), End: evEnd.Format(time.RFC3339)}
	if !SpansMidnight(ev, laLoc) {
		t.Fatal("event should be flagged as spanning midnight so the caller renders the tail")
	}
}

func TestSpansMidnight(t *testing.T) {
	e := Event{ID: "x", Start: "2026-10-06T23:00:00-07:00", End: "2026-10-07T01:00:00-07:00"}
	if !SpansMidnight(e, laLoc) {
		t.Fatal("expected event to span midnight")
	}
	e2 := Event{ID: "y", Start: "2026-10-06T10:00:00-07:00", End: "2026-10-06T11:00:00-07:00"}
	if SpansMidnight(e2, laLoc) {
		t.Fatal("same-day event must not span midnight")
	}
}

func TestSortEventsAllDayFirstThenByStart(t *testing.T) {
	evs := []Event{
		{ID: "b", Start: "2026-10-06T10:00:00-07:00"},
		{ID: "allday", AllDay: true, Start: "2026-10-06"},
		{ID: "a", Start: "2026-10-06T09:00:00-07:00"},
	}
	SortEvents(evs, laLoc)
	if evs[0].ID != "allday" || evs[1].ID != "a" || evs[2].ID != "b" {
		t.Fatalf("bad order: %+v", evs)
	}
}
