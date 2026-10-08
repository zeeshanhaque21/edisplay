// Package calendar is a small Google Calendar REST client plus the Focus Log
// provisioning and upsert logic the interactive Scribe dashboard needs.
//
// It deliberately avoids the broad Google API client: it talks to
// https://www.googleapis.com/calendar/v3 with an injected *http.Client whose
// transport carries an oauth2.TokenSource. Provider-owned types live here; the
// core dashboard package maps them onto the shared wire contract.
package calendar

import "time"

// Event is one calendar event as the dashboard consumes it.
//
// Timed bounds are RFC3339 instants. All-day bounds use YYYY-MM-DD with an
// exclusive end date, matching the shared JSON contract.
type Event struct {
	ID               string `json:"id"`
	CalendarID       string `json:"calendar_id"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	Start            string `json:"start"`
	End              string `json:"end"`
	AllDay           bool   `json:"all_day"`
	ETag             string `json:"etag"`
	RecurringEventID string `json:"recurring_event_id"`
	Writable         bool   `json:"writable"`
	// Location and Status are preserved across edits even though the compact
	// dashboard contract does not display them.
	Location string `json:"location,omitempty"`
	Status   string `json:"status,omitempty"`
}

// Calendar is one calendar's metadata plus the caller's access role.
type Calendar struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Writable bool   `json:"writable"`
}

// AccessRole reports the caller's role on a calendar.
type AccessRole string

const (
	RoleOwner    AccessRole = "owner"
	RoleWriter   AccessRole = "writer"
	RoleReader   AccessRole = "reader"
	RoleFreeBusy AccessRole = "freeBusyReader"
)

// CanWrite reports whether the role permits create/edit/delete.
func (r AccessRole) CanWrite() bool {
	return r == RoleOwner || r == RoleWriter
}

// EventInput is the bounded set of fields a dashboard create or edit may set.
// request_id is carried by the caller; provider methods are idempotent on their
// own deterministic identifiers rather than on request_id.
//
// ID, when non-empty, is a caller-supplied deterministic event id used to make
// an ordinary create retry-safe: a repeated create with the same id is a
// conflict the caller can read back rather than a second event. It must be a
// valid Google event id (lowercase base32hex characters); an invalid value is
// rejected before any request is sent.
type EventInput struct {
	ID          string
	Name        string
	Description string
	Start       time.Time
	End         time.Time
	AllDay      bool
}

// FocusInterval is one actual (non-paused) focus segment to write to the Focus
// Log calendar.
type FocusInterval struct {
	// SegmentID is the internal focus-segment UUID; it is the correlation key
	// and its deterministic Google event ID is derived from it.
	SegmentID string
	Name      string
	Start     time.Time
	End       time.Time
	// FocusedSeconds is what the durable ledger recorded for this segment.
	FocusedSeconds int
	// SessionID groups segments of one timer session.
	SessionID string
}
