package calendar

import (
	"errors"
	"fmt"
)

// Sentinel errors callers branch on. All wrapped errors preserve these via
// errors.Is / errors.As.
var (
	// ErrUnauthorized is a 401 from Google: the token source or scope is wrong
	// and retrying will not help until credentials are fixed.
	ErrUnauthorized = errors.New("google calendar rejected the credential")
	// ErrForbidden is a 403: the account or calendar is not permitted.
	ErrForbidden = errors.New("google calendar denied access")
	// ErrConflict is an HTTP 412 (or 409): the event changed elsewhere. Callers
	// must surface a reload flow, never silently overwrite.
	ErrConflict = errors.New("calendar event changed elsewhere")
	// ErrNotFound is an HTTP 404 for the event or calendar.
	ErrNotFound = errors.New("calendar resource not found")
)

// StatusError carries the HTTP status and a body snippet that never includes
// credentials. Google's error bodies are safe to surface to operators but not
// to devices; callers control device-facing masking.
type StatusError struct {
	Code    int
	Op      string
	Snippet string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("calendar %s: HTTP %d: %s", e.Op, e.Code, e.Snippet)
}

// Temporary reports whether the operation is worth retrying with backoff.
func (e *StatusError) Temporary() bool {
	return e.Code >= 500 || e.Code == 429
}
