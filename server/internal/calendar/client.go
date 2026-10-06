package calendar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the Google Calendar v3 API root.
const DefaultBaseURL = "https://www.googleapis.com/calendar/v3"

const (
	maxBody           = 4 << 20
	defaultMaxResults = 250
	maxPages          = 40 // bounded pagination: a day's agenda cannot legitimately exceed this
)

// Client is a Google Calendar REST client. The injected *http.Client owns the
// transport and token refresh, so this package never sees a raw token and
// never retries an unauthorized request (the token source handles refresh).
type Client struct {
	base string
	http *http.Client
}

// New returns a client whose HTTP calls use hc. hc must carry the OAuth2
// transport, for example oauth2.NewClient(ctx, tokenSource). A nil hc would
// silently make unauthenticated calls, so New rejects it.
func New(hc *http.Client) (*Client, error) {
	if hc == nil {
		return nil, fmt.Errorf("calendar: http client with an oauth2 transport is required")
	}
	return &Client{base: DefaultBaseURL, http: hc}, nil
}

// NewWithBase is New with an overridable API root, used by tests.
func NewWithBase(base string, hc *http.Client) (*Client, error) {
	c, err := New(hc)
	if err != nil {
		return nil, err
	}
	c.base = strings.TrimRight(base, "/")
	return c, nil
}

// do performs one request. It sets the JSON content type, bounds the body and
// classifies the status into the package sentinels. Requests that may conflict
// pass an If-Match value; a 412 becomes ErrConflict.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, ifMatch string, body any) ([]byte, http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return data, resp.Header, nil
	case http.StatusUnauthorized:
		return nil, resp.Header, fmt.Errorf("%w: %s", ErrUnauthorized, snippet(data))
	case http.StatusForbidden:
		return nil, resp.Header, fmt.Errorf("%w: %s", ErrForbidden, snippet(data))
	case http.StatusNotFound:
		return nil, resp.Header, fmt.Errorf("%w: %s", ErrNotFound, snippet(data))
	case http.StatusPreconditionFailed, http.StatusConflict:
		return nil, resp.Header, fmt.Errorf("%w: %s", ErrConflict, snippet(data))
	default:
		return nil, resp.Header, &StatusError{Code: resp.StatusCode, Op: method + " " + path, Snippet: snippet(data)}
	}
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// ReadCalendarTag returns the discovery marker embedded in a calendar's
// description, or "" when this calendar was not created by us.
//
// It requires the exact marker line our provisioning writes. A bare substring
// match would let an unrelated writable calendar whose description merely
// mentions the marker string be adopted, so only a line containing the full
// focusLogMarkerLine counts.
func (c *Client) ReadCalendarTag(ctx context.Context, calendarID string) (string, error) {
	b, _, err := c.do(ctx, http.MethodGet, "/users/me/calendarList/"+url.PathEscape(calendarID), nil, "", nil)
	if err != nil {
		return "", err
	}
	var e struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(b, &e); err != nil {
		return "", fmt.Errorf("calendar tag: %w", err)
	}
	for _, line := range strings.Split(e.Description, "\n") {
		if strings.TrimSpace(line) == focusLogMarkerLine {
			return focusLogDiscoveryKey, nil
		}
	}
	return "", nil
}

// ReadEventCorrelation returns the private focus-segment correlation value on
// an event, or "" when the event has none.
func (c *Client) ReadEventCorrelation(ctx context.Context, calendarID, eventID string) (string, error) {
	b, _, err := c.do(ctx, http.MethodGet, eventPath(calendarID, eventID), nil, "", nil)
	if err != nil {
		return "", err
	}
	var e wireEvent
	if err := json.Unmarshal(b, &e); err != nil {
		return "", fmt.Errorf("read correlation: %w", err)
	}
	if e.ExtendedProps == nil || e.ExtendedProps.Private == nil {
		return "", nil
	}
	return e.ExtendedProps.Private[correlationKey], nil
}

// wire types mirror the Calendar v3 JSON resource we use.

type wireDateTime struct {
	Date     string `json:"date,omitempty"`
	DateTime string `json:"dateTime,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
}

type wireEvent struct {
	ID               string        `json:"id,omitempty"`
	ETag             string        `json:"etag,omitempty"`
	Summary          string        `json:"summary,omitempty"`
	Description      string        `json:"description,omitempty"`
	Location         string        `json:"location,omitempty"`
	Status           string        `json:"status,omitempty"`
	Start            *wireDateTime `json:"start,omitempty"`
	End              *wireDateTime `json:"end,omitempty"`
	Recurrence       []string      `json:"recurrence,omitempty"`
	RecurringEventID string        `json:"recurringEventId,omitempty"`
	ExtendedProps    *wireExtended `json:"extendedProperties,omitempty"`
}

type wireExtended struct {
	Private map[string]string `json:"private,omitempty"`
	Shared  map[string]string `json:"shared,omitempty"`
}

type wireEventsList struct {
	Items         []wireEvent `json:"items"`
	NextPageToken string      `json:"nextPageToken"`
	NextSyncToken string      `json:"nextSyncToken"`
}

type wireCalendarList struct {
	Items         []wireCalendarListEntry `json:"items"`
	NextPageToken string                  `json:"nextPageToken"`
}

type wireCalendarListEntry struct {
	ID          string `json:"id"`
	Summary     string `json:"summary"`
	AccessRole  string `json:"accessRole"`
	Primary     bool   `json:"primary"`
	Description string `json:"description,omitempty"`
	Deleted     bool   `json:"deleted"`
}

// ListCalendars returns the calendars the account can see with their access
// roles. Deleted entries are dropped.
func (c *Client) ListCalendars(ctx context.Context) ([]Calendar, error) {
	var out []Calendar
	token := ""
	for page := 0; page < maxPages; page++ {
		q := url.Values{"maxResults": {"250"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		b, _, err := c.do(ctx, http.MethodGet, "/users/me/calendarList", q, "", nil)
		if err != nil {
			return nil, err
		}
		var r wireCalendarList
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("calendar list: %w", err)
		}
		for _, e := range r.Items {
			if e.Deleted {
				continue
			}
			out = append(out, Calendar{
				ID:       e.ID,
				Name:     e.Summary,
				Writable: AccessRole(e.AccessRole).CanWrite(),
			})
		}
		if r.NextPageToken == "" {
			break
		}
		token = r.NextPageToken
	}
	return out, nil
}

// AccessRoleOf returns the caller's role on one calendar, or ErrNotFound.
func (c *Client) AccessRoleOf(ctx context.Context, calendarID string) (AccessRole, error) {
	b, _, err := c.do(ctx, http.MethodGet, "/users/me/calendarList/"+url.PathEscape(calendarID), nil, "", nil)
	if err != nil {
		return "", err
	}
	var e wireCalendarListEntry
	if err := json.Unmarshal(b, &e); err != nil {
		return "", fmt.Errorf("calendar role: %w", err)
	}
	return AccessRole(e.AccessRole), nil
}

// AccountIdentity returns the authenticated account's identity as Google
// reports it on the PRIMARY calendar of the token's user, using only the
// calendars.calendarlist.readonly scope this client already requires.
//
// The identity seam is the calendarList entry whose read-only `primary` flag is
// true: its `id` is the account's primary calendar identifier, which Google
// sets to the account's own email address. This is authoritative for the
// authenticated user rather than the request-time "primary" keyword alias,
// which is not an identity.
//
// It fails closed:
//   - a calendarList read error on any page is returned (no fallback identity);
//   - no entry is flagged primary across all pages -> error;
//   - more than one entry is flagged primary -> error (ambiguous);
//   - pagination exceeding the bounded page limit -> error (never a silent
//     truncation that could hide a later primary or a second one).
//
// All pages are read within the shared maxPages bound, so a primary that
// appears beyond the first page still resolves and a duplicate spread across
// pages is still rejected. The returned id is trimmed and must be non-empty.
func (c *Client) AccountIdentity(ctx context.Context) (string, error) {
	var found []string
	token := ""
	for page := 0; page < maxPages; page++ {
		q := url.Values{"maxResults": {"250"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		b, _, err := c.do(ctx, http.MethodGet, "/users/me/calendarList", q, "", nil)
		if err != nil {
			return "", err
		}
		var r wireCalendarList
		if err := json.Unmarshal(b, &r); err != nil {
			return "", fmt.Errorf("account identity: %w", err)
		}
		for _, e := range r.Items {
			if e.Deleted || !e.Primary {
				continue
			}
			if id := strings.TrimSpace(e.ID); id != "" {
				found = append(found, id)
			}
		}
		if r.NextPageToken == "" {
			break
		}
		if page == maxPages-1 {
			return "", fmt.Errorf("account identity: calendar list pagination exceeded %d pages", maxPages)
		}
		token = r.NextPageToken
	}
	switch len(found) {
	case 0:
		return "", errors.New("account identity: no primary calendar in calendar list")
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("account identity: %d primary calendars, expected exactly one", len(found))
	}
}

// ListOptions bounds an agenda query.
type ListOptions struct {
	TimeMin  string // RFC3339 lower bound (exclusive) on event end
	TimeMax  string // RFC3339 upper bound (exclusive) on event start
	TimeZone string // IANA zone used to render returned events
}

// ListEvents returns expanded single instances (singleEvents=true) between the
// bounds, following pagination. It is the read side of the agenda; recurring
// series are expanded so each occurrence is addressable by its own ID.
func (c *Client) ListEvents(ctx context.Context, calendarID string, o ListOptions) ([]Event, error) {
	var out []Event
	token := ""
	for page := 0; page < maxPages; page++ {
		q := url.Values{
			"singleEvents": {"true"},
			"orderBy":      {"startTime"},
			"maxResults":   {fmt.Sprint(defaultMaxResults)},
		}
		if o.TimeMin != "" {
			q.Set("timeMin", o.TimeMin)
		}
		if o.TimeMax != "" {
			q.Set("timeMax", o.TimeMax)
		}
		if o.TimeZone != "" {
			q.Set("timeZone", o.TimeZone)
		}
		if token != "" {
			q.Set("pageToken", token)
		}
		b, _, err := c.do(ctx, http.MethodGet, "/calendars/"+url.PathEscape(calendarID)+"/events", q, "", nil)
		if err != nil {
			return nil, err
		}
		var r wireEventsList
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("list events: %w", err)
		}
		for _, e := range r.Items {
			out = append(out, toEvent(calendarID, e))
		}
		if r.NextPageToken == "" {
			break
		}
		token = r.NextPageToken
	}
	return out, nil
}

// GetEvent reads one event, returning its ETag for a later If-Match edit.
func (c *Client) GetEvent(ctx context.Context, calendarID, eventID string) (Event, error) {
	b, _, err := c.do(ctx, http.MethodGet, eventPath(calendarID, eventID), nil, "", nil)
	if err != nil {
		return Event{}, err
	}
	var e wireEvent
	if err := json.Unmarshal(b, &e); err != nil {
		return Event{}, fmt.Errorf("get event: %w", err)
	}
	return toEvent(calendarID, e), nil
}

// CreateEvent inserts a dashboard event. name/description/times are the only
// fields the caller controls; no attendees, reminders or recurrence are added.
func (c *Client) CreateEvent(ctx context.Context, calendarID string, in EventInput) (Event, error) {
	w, err := inputToWire(in)
	if err != nil {
		return Event{}, err
	}
	b, _, err := c.do(ctx, http.MethodPost, "/calendars/"+url.PathEscape(calendarID)+"/events", nil, "", w)
	if err != nil {
		return Event{}, err
	}
	var e wireEvent
	if err := json.Unmarshal(b, &e); err != nil {
		return Event{}, fmt.Errorf("create event: %w", err)
	}
	return toEvent(calendarID, e), nil
}

// UpdateEvent patches the selected event with the given ETag. A mismatch is
// ErrConflict, which the caller must surface as a reload flow. It sends only
// the bounded fields, so unrelated source fields (location, attendees,
// recurrence, extended properties) are preserved by PATCH semantics.
func (c *Client) UpdateEvent(ctx context.Context, calendarID, eventID, etag string, in EventInput) (Event, error) {
	if etag == "" {
		return Event{}, fmt.Errorf("update event: an ETag is required")
	}
	w, err := inputToWire(in)
	if err != nil {
		return Event{}, err
	}
	b, _, err := c.do(ctx, http.MethodPatch, eventPath(calendarID, eventID), nil, etag, w)
	if err != nil {
		return Event{}, err
	}
	var e wireEvent
	if err := json.Unmarshal(b, &e); err != nil {
		return Event{}, fmt.Errorf("update event: %w", err)
	}
	return toEvent(calendarID, e), nil
}

// DeleteEvent deletes the selected occurrence with the given ETag. If-Match
// yields 412 when the event changed, surfaced as ErrConflict.
func (c *Client) DeleteEvent(ctx context.Context, calendarID, eventID, etag string) error {
	if etag == "" {
		return fmt.Errorf("delete event: an ETag is required")
	}
	_, _, err := c.do(ctx, http.MethodDelete, eventPath(calendarID, eventID), nil, etag, nil)
	return err
}

func eventPath(calendarID, eventID string) string {
	return "/calendars/" + url.PathEscape(calendarID) + "/events/" + url.PathEscape(eventID)
}

// inputToWire converts a bounded input into the create/patch payload. The
// caller never supplies the event ID on ordinary creates.
func inputToWire(in EventInput) (*wireEvent, error) {
	if in.Name == "" {
		return nil, fmt.Errorf("event: name is required")
	}
	if !in.End.After(in.Start) {
		return nil, fmt.Errorf("event: end must be after start")
	}
	w := &wireEvent{Summary: in.Name, Description: in.Description}
	if in.ID != "" {
		// A caller-supplied deterministic id must be a valid Google event id, so
		// a retry-safe create never sends an id Google will reject.
		if len(in.ID) < 5 || len(in.ID) > maxGoogleIDLen || !googleIDRe.MatchString(in.ID) {
			return nil, fmt.Errorf("event: supplied id %q is not a valid Google event id", in.ID)
		}
		w.ID = in.ID
	}
	if in.AllDay {
		w.Start = &wireDateTime{Date: in.Start.Format("2006-01-02")}
		// Google uses an exclusive end date for all-day events.
		w.End = &wireDateTime{Date: in.End.Format("2006-01-02")}
	} else {
		w.Start = &wireDateTime{DateTime: in.Start.Format(time.RFC3339)}
		w.End = &wireDateTime{DateTime: in.End.Format(time.RFC3339)}
	}
	return w, nil
}

// toEvent maps a wire event onto the provider-owned Event. It does not
// normalise time zones into a display zone; Normalize does that with the
// configured location, so source date/time semantics stay intact here.
func toEvent(calendarID string, e wireEvent) Event {
	out := Event{
		ID:               e.ID,
		CalendarID:       calendarID,
		Name:             e.Summary,
		Description:      plainText(e.Description),
		ETag:             e.ETag,
		RecurringEventID: e.RecurringEventID,
		Location:         e.Location,
		Status:           e.Status,
	}
	if e.Start != nil && e.Start.Date != "" {
		out.AllDay = true
		out.Start = e.Start.Date
		if e.End != nil {
			out.End = e.End.Date
		}
	} else {
		if e.Start != nil {
			out.Start = e.Start.DateTime
		}
		if e.End != nil {
			out.End = e.End.DateTime
		}
	}
	return out
}
