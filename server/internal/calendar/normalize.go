package calendar

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"
)

// tagRe matches an HTML tag for stripping descriptions to plain text.
var tagRe = regexp.MustCompile(`<[^>]*>`)

// plainText reduces a Google description to plain text. Google descriptions
// can contain HTML; the dashboard treats descriptions as untrusted text and
// must never render markup. It unescapes entities and keeps line breaks.
func plainText(s string) string {
	if s == "" {
		return ""
	}
	// Drop tags first, then unescape, so an escaped "&lt;b&gt;" stays literal.
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(s)
}

// Normalize converts an agenda Event into display-ready fields for loc, the
// display timezone (America/Los_Angeles in production).
//
// Timed events become RFC3339 instants in loc. All-day events keep their
// YYYY-MM-DD bounds with an exclusive end date, and are given a display start
// at local midnight so callers can place them on a timeline without inventing
// a timezone shift. Events crossing local midnight keep their true instants;
// the caller renders them across both days.
func Normalize(e Event, loc *time.Location) (Event, error) {
	if loc == nil {
		loc = time.UTC
	}
	if e.AllDay {
		st, err := time.ParseInLocation("2006-01-02", e.Start, loc)
		if err != nil {
			return Event{}, fmt.Errorf("all-day event %s: bad start date %q: %w", e.ID, e.Start, err)
		}
		if e.End == "" {
			// Google always sends an exclusive end for all-day events; if it is
			// absent, treat the day as a single day so it still renders.
			e.End = st.AddDate(0, 0, 1).Format("2006-01-02")
			return e, nil
		}
		en, err := time.ParseInLocation("2006-01-02", e.End, loc)
		if err != nil {
			return Event{}, fmt.Errorf("all-day event %s: bad end date %q: %w", e.ID, e.End, err)
		}
		// The end is an exclusive contract boundary, not an inclusive one. We
		// do not silently add a day: a zero-length or inverted all-day range is
		// a caller/source error and must fail before any HTTP write, so a
		// malformed range can never be persisted as if it were valid.
		if !en.After(st) {
			return Event{}, fmt.Errorf("all-day event %s: end %q must be after start %q", e.ID, e.End, e.Start)
		}
		return e, nil
	}
	st, err := time.Parse(time.RFC3339, e.Start)
	if err != nil {
		return Event{}, fmt.Errorf("event %s: bad start %q: %w", e.ID, e.Start, err)
	}
	en, err := time.Parse(time.RFC3339, e.End)
	if err != nil {
		return Event{}, fmt.Errorf("event %s: bad end %q: %w", e.ID, e.End, err)
	}
	e.Start = st.In(loc).Format(time.RFC3339)
	e.End = en.In(loc).Format(time.RFC3339)
	return e, nil
}

// DayBounds returns the RFC3339 half-open window [start, end) covering the
// local calendar day that contains at, in loc. It is what the agenda query
// uses, so a DST day is 23 or 25 hours rather than a fixed 24.
func DayBounds(at time.Time, loc *time.Location) (start, end time.Time) {
	a := at.In(loc)
	start = time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, loc)
	// AddDate on the local date yields the next local midnight even across a
	// DST transition, so the window length follows the calendar.
	end = start.AddDate(0, 0, 1)
	return start, end
}

// SpansMidnight reports whether a timed event's local instants fall on more
// than one local calendar day.
func SpansMidnight(e Event, loc *time.Location) bool {
	if e.AllDay {
		return false
	}
	st, err1 := time.Parse(time.RFC3339, e.Start)
	en, err2 := time.Parse(time.RFC3339, e.End)
	if err1 != nil || err2 != nil {
		return false
	}
	s, e2 := st.In(loc), en.In(loc)
	return s.Year() != e2.Year() || s.YearDay() != e2.YearDay()
}

// SortEvents orders events by start instant, then all-day first at equal
// starts. All-day bounds sort lexicographically by date.
func SortEvents(evs []Event, loc *time.Location) {
	key := func(e Event) (time.Time, bool) {
		if e.AllDay {
			t, _ := time.ParseInLocation("2006-01-02", e.Start, loc)
			return t, true
		}
		t, _ := time.Parse(time.RFC3339, e.Start)
		return t, false
	}
	for i := 1; i < len(evs); i++ {
		for j := i; j > 0; j-- {
			tj, aj := key(evs[j])
			tp, ap := key(evs[j-1])
			if tj.Before(tp) || (tj.Equal(tp) && aj && !ap) {
				evs[j], evs[j-1] = evs[j-1], evs[j]
				continue
			}
			break
		}
	}
}
