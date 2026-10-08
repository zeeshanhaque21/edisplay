package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// FocusLogName is the summary of the dedicated Focus Log calendar.
const FocusLogName = "Focus Log"

// focusLogDiscoveryKey is the stable tag id for the Focus Log calendar. It is
// embedded in the calendar description as focusLogMarkerLine so discovery can
// find the calendar we created instead of creating a second one.
const focusLogDiscoveryKey = "edisplayFocusLog"

// focusLogMarkerLine is the exact marker the provisioning path writes into the
// Focus Log calendar description. Discovery requires the EXACT line so an
// unrelated writable calendar cannot be adopted merely because its description
// happens to contain the marker substring. The stable value is also the tag id
// so callers can match a returned tag without re-parsing.
const focusLogMarkerLine = "Marker: " + focusLogDiscoveryKey

// googleIDRe is Google's caller-supplied event ID alphabet: lowercase
// base32hex characters (a-v) and digits 0-9. Length 5-1024 is enforced
// separately because RE2 caps repeat counts at 1000.
var googleIDRe = regexp.MustCompile(`^[a-v0-9]+$`)

// maxGoogleIDLen is Google's documented maximum caller-supplied event ID length.
const maxGoogleIDLen = 1024

// hexRe matches a plain hexadecimal string (a UUID without dashes).
var hexRe = regexp.MustCompile(`^[0-9a-f]+$`)

// correlationKey is the private extended-property key holding the focus
// segment's internal ID. Reading it back after a duplicate response proves the
// existing event is ours rather than an unrelated collision.
const correlationKey = "edisplayFocusSegmentId"

// DeterministicEventID derives a stable, Google-valid event ID from a focus
// segment ID. The same segment always maps to the same ID, so a retry after an
// ambiguous network failure cannot create a second entry.
//
// A UUID without dashes is hex, a subset of Google's base32hex alphabet, so it
// is already legal. Any other input is SHA-256 hashed to a stable hex string.
func DeterministicEventID(segmentID string) (string, error) {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(segmentID), "-", ""))
	if s == "" || !hexRe.MatchString(s) {
		h := sha256.Sum256([]byte(strings.TrimSpace(segmentID)))
		s = hex.EncodeToString(h[:])
	}
	id := "focus" + s
	if len(id) < 5 || len(id) > maxGoogleIDLen || !googleIDRe.MatchString(id) {
		return "", fmt.Errorf("focus log: derived id %q is not a valid Google event id", id)
	}
	return id, nil
}

// FocusLog ensures exactly one Focus Log calendar exists and upserts focus
// intervals into it. The caller (core) owns durable state and serialises calls.
type FocusLog struct {
	c          *Client
	calendarID string
}

// NewFocusLog returns a FocusLog backed by c.
func NewFocusLog(c *Client) *FocusLog { return &FocusLog{c: c} }

// CalendarID returns the resolved Focus Log calendar ID, empty before Ensure.
func (f *FocusLog) CalendarID() string { return f.calendarID }

// SetCalendarID pins the Focus Log to an operator-provisioned calendar id. It is
// the explicit-provisioning gate: when the operator names the calendar, the
// Focus Log writes only there and never creates a new one. An empty id is a
// no-op, so the discovery path in Ensure is preserved when nothing is pinned.
func (f *FocusLog) SetCalendarID(id string) {
	if strings.TrimSpace(id) != "" {
		f.calendarID = id
	}
}

// Ensure finds or creates the single dedicated Focus Log calendar without
// duplicating it on repeated setup.
//
// Discovery order, cheapest first:
//  1. an already-resolved ID in this instance;
//  2. a writable calendar previously tagged with the discovery key;
//  3. a writable calendar whose summary is exactly FocusLogName;
//  4. create a new secondary calendar.
//
// Step 3 trusts an exact-name match only when we can write to it, so a shared
// read-only calendar named "Focus Log" is never adopted.
func (f *FocusLog) Ensure(ctx context.Context) (string, error) {
	if f.calendarID != "" {
		return f.calendarID, nil
	}
	cals, err := f.c.ListCalendars(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range cals {
		if !c.Writable {
			continue
		}
		tag, err := f.c.ReadCalendarTag(ctx, c.ID)
		if err != nil {
			if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
				continue
			}
			return "", err
		}
		if tag == focusLogDiscoveryKey {
			f.calendarID = c.ID
			return c.ID, nil
		}
	}
	for _, c := range cals {
		if c.Writable && c.Name == FocusLogName {
			f.calendarID = c.ID
			return c.ID, nil
		}
	}
	id, err := f.CreateCalendar(ctx)
	if err != nil {
		return "", err
	}
	f.calendarID = id
	return id, nil
}

// CreateCalendar creates the tagged Focus Log calendar. It is separate from
// Ensure so a caller that deliberately re-provisions can do so explicitly.
func (f *FocusLog) CreateCalendar(ctx context.Context) (string, error) {
	body := map[string]any{
		"summary":     FocusLogName,
		"description": "Private focus-session log written by edisplay. " + focusLogMarkerLine,
		"timeZone":    "America/Los_Angeles",
	}
	b, _, err := f.c.do(ctx, "POST", "/calendars", nil, "", body)
	if err != nil {
		return "", err
	}
	var e struct {
		ID string `json:"id"`
	}
	if err := jsonUnmarshal(b, &e); err != nil {
		return "", fmt.Errorf("focus log: create calendar: %w", err)
	}
	if e.ID == "" {
		return "", fmt.Errorf("focus log: created calendar without an id")
	}
	return e.ID, nil
}

// UpsertResult describes what happened to one interval.
type UpsertResult struct {
	EventID    string
	Created    bool
	Reconciled bool // the event already existed and matched our segment
}

// Upsert writes one focus interval using its deterministic ID and correlation
// metadata.
//
// Retry safety: if Google reports a conflict because the ID already exists (a
// previous attempt actually succeeded), Upsert reads the existing event and
// verifies its private correlation property equals this segment's ID before
// reporting success. A collision that is not ours is an error, never a silent
// overwrite or a false success.
func (f *FocusLog) Upsert(ctx context.Context, iv FocusInterval) (UpsertResult, error) {
	if iv.SegmentID == "" {
		return UpsertResult{}, fmt.Errorf("focus log: segment id is required")
	}
	if !iv.End.After(iv.Start) {
		return UpsertResult{}, fmt.Errorf("focus log: end must be after start")
	}
	if f.calendarID == "" {
		if _, err := f.Ensure(ctx); err != nil {
			return UpsertResult{}, err
		}
	}
	id, err := DeterministicEventID(iv.SegmentID)
	if err != nil {
		return UpsertResult{}, err
	}
	body := f.eventBody(iv)
	body["id"] = id
	_, _, err = f.c.do(ctx, "POST", "/calendars/"+url.PathEscape(f.calendarID)+"/events", nil, "", body)
	if err == nil {
		return UpsertResult{EventID: id, Created: true}, nil
	}
	if !errors.Is(err, ErrConflict) {
		return UpsertResult{}, err
	}
	// Reconcile: read the existing event back and verify the correlation.
	got, gErr := f.c.ReadEventCorrelation(ctx, f.calendarID, id)
	if gErr != nil {
		return UpsertResult{}, fmt.Errorf("focus log: reconcile %s: %w", id, gErr)
	}
	if got == iv.SegmentID {
		return UpsertResult{EventID: id, Reconciled: true}, nil
	}
	return UpsertResult{}, fmt.Errorf("focus log: id %s already taken by a non-focus event", id)
}

func (f *FocusLog) eventBody(iv FocusInterval) map[string]any {
	name := iv.Name
	if name == "" {
		name = "Focus session"
	}
	return map[string]any{
		"summary": name,
		"description": fmt.Sprintf(
			"Focused %s. Recorded by edisplay Focus Log; timer activity, not an observation of work.",
			(time.Duration(iv.FocusedSeconds) * time.Second).String(),
		),
		"start": map[string]string{"dateTime": iv.Start.UTC().Format(time.RFC3339), "timeZone": "America/Los_Angeles"},
		"end":   map[string]string{"dateTime": iv.End.UTC().Format(time.RFC3339), "timeZone": "America/Los_Angeles"},
		"extendedProperties": map[string]any{
			"private": map[string]string{
				correlationKey:    iv.SegmentID,
				"edisplaySession": iv.SessionID,
			},
		},
	}
}
