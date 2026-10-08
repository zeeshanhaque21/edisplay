// Package scribe wires the reviewed Google Calendar and Home Assistant climate
// providers to the interactive Scribe dashboard. It contains two pieces:
//
//   - Adapter, which implements the dashboard's CalendarProvider and
//     ThermostatProvider seams over calendar.Client and hass.Climate, mapping
//     provider-owned types onto the shared dashboard DTOs and enforcing
//     server-side permission and allowlist checks.
//   - Reconciler, which drains each device's durable Focus Log outbox into the
//     one owned Focus Log calendar, acknowledging an item only after every
//     interval is verified remotely.
//
// Nothing here acquires, copies or prints a credential: the calendar client is
// constructed by the caller from the server-owned Calendar-only token file, and
// the Home Assistant client from the server's configured HA token.
package scribe

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"edisplay/internal/api"
	"edisplay/internal/calendar"
	"edisplay/internal/dashboard"
	"edisplay/internal/hass"
)

// errCalendarNotConfigured is returned by the calendar methods of an adapter
// built without a calendar client (climate-only). The API maps an unmapped
// provider error to an honest 503, so a missing calendar never looks like a
// client error or a fabricated success.
var errCalendarNotConfigured = errors.New("scribe: calendar is not configured")

// Calendar is the slice of calendar.Client the Adapter uses. It is an interface
// so tests can drive the adapter over a fake HTTP transport without a live
// Google server.
type Calendar interface {
	ListCalendars(ctx context.Context) ([]calendar.Calendar, error)
	AccessRoleOf(ctx context.Context, calendarID string) (calendar.AccessRole, error)
	ListEvents(ctx context.Context, calendarID string, o calendar.ListOptions) ([]calendar.Event, error)
	GetEvent(ctx context.Context, calendarID, eventID string) (calendar.Event, error)
	CreateEvent(ctx context.Context, calendarID string, in calendar.EventInput) (calendar.Event, error)
	UpdateEvent(ctx context.Context, calendarID, eventID, etag string, in calendar.EventInput) (calendar.Event, error)
	DeleteEvent(ctx context.Context, calendarID, eventID, etag string) error
}

// Climate is the slice of hass.Climate the Adapter uses.
type Climate interface {
	EntityID() string
	State(ctx context.Context) (hass.ClimateState, error)
	Apply(ctx context.Context, req hass.ClimateTarget) (hass.ClimateOutcome, error)
}

// Adapter implements api.CalendarProvider and api.ThermostatProvider.
//
// The calendar allowlist and the single climate entity come from server-owned
// configuration, never from the device. Writes re-check the caller's access
// role freshly on the server before any mutation, so a reader can never write
// and a calendar that was removed from the account cannot be edited.
type Adapter struct {
	cal       Calendar
	allowed   map[string]bool
	order     []string
	climate   Climate
	loc       *time.Location
	now       func() time.Time
	eventPage int // agenda window, in days, either side of now
}

// Options configures an Adapter.
type Options struct {
	// Calendars is the server-side allowlist of calendar ids. Calendar ids not
	// listed here are never read or written, even if the account can see them.
	Calendars []string
	// Climate is the single configured climate controller; nil keeps the
	// thermostat section unavailable.
	Climate Climate
	// Loc is the zone used to render event bounds; nil defaults to UTC.
	Loc *time.Location
	// Now is injectable for deterministic agenda windows in tests.
	Now func() time.Time
	// AgendaDays is how many days forward the agenda covers. Default 7.
	AgendaDays int
}

// NewAdapter returns an Adapter over the given calendar client and options.
//
// Either source may be absent: a nil calendar client yields an adapter that
// serves only the thermostat, and a nil Climate yields an adapter that serves
// only the calendar. At least one must be present, otherwise there is nothing to
// serve and the call is an error.
func NewAdapter(cal Calendar, opt Options) (*Adapter, error) {
	if cal == nil && opt.Climate == nil {
		return nil, errors.New("scribe: a calendar client or a climate source is required")
	}
	allowed := make(map[string]bool, len(opt.Calendars))
	order := make([]string, 0, len(opt.Calendars))
	for _, id := range opt.Calendars {
		id = strings.TrimSpace(id)
		if id == "" || allowed[id] {
			continue
		}
		allowed[id] = true
		order = append(order, id)
	}
	loc := opt.Loc
	if loc == nil {
		loc = time.UTC
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	days := opt.AgendaDays
	if days <= 0 {
		days = 7
	}
	return &Adapter{
		cal: cal, allowed: allowed, order: order, climate: opt.Climate,
		loc: loc, now: now, eventPage: days,
	}, nil
}

// Events implements api.CalendarProvider. It returns the agenda across the
// allowlisted calendars only, with each calendar's server-side role resolved
// from the account (so a READER calendar is reported read-only).
func (a *Adapter) Events(ctx context.Context) (any, error) {
	return a.EventsExcluding(ctx, nil)
}

// EventsExcluding implements api.CalendarFilter: every allowlisted calendar is
// listed, but events are only fetched for the calendars that are not hidden.
func (a *Adapter) EventsExcluding(ctx context.Context, hidden map[string]bool) (any, error) {
	if a.cal == nil {
		return nil, errCalendarNotConfigured
	}
	cals, err := a.cal.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]calendar.Calendar, len(cals))
	for _, c := range cals {
		byID[c.ID] = c
	}
	view := api.CalendarView{Status: dashboard.StatusOK, Calendars: []api.CalendarMetaView{}, Events: []api.CalendarEventView{}}
	for _, id := range a.order {
		c, ok := byID[id]
		name := id
		role, rerr := a.cal.AccessRoleOf(ctx, id)
		writable := false
		if rerr == nil {
			writable = role.CanWrite()
		}
		if ok && c.Name != "" {
			name = c.Name
		}
		view.Calendars = append(view.Calendars, api.CalendarMetaView{ID: id, Name: name, Writable: writable})
	}
	now := a.now().In(a.loc)
	// The agenda covers the whole local day, so events that already started
	// (or finished) earlier today still appear on the timeline.
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, a.loc)
	timeMin := dayStart.Format(time.RFC3339)
	timeMax := dayStart.AddDate(0, 0, a.eventPage).Format(time.RFC3339)
	for _, id := range a.order {
		if hidden[id] {
			continue
		}
		role, rerr := a.cal.AccessRoleOf(ctx, id)
		writable := rerr == nil && role.CanWrite()
		evs, lerr := a.cal.ListEvents(ctx, id, calendar.ListOptions{
			TimeMin: timeMin, TimeMax: timeMax, TimeZone: a.loc.String(),
		})
		if lerr != nil {
			continue // one calendar's read failure must not blank the whole agenda
		}
		for _, e := range evs {
			view.Events = append(view.Events, eventToView(e, writable))
		}
	}
	sort.SliceStable(view.Events, func(i, j int) bool {
		if view.Events[i].Start == view.Events[j].Start {
			return view.Events[i].ID < view.Events[j].ID
		}
		return view.Events[i].Start < view.Events[j].Start
	})
	return view, nil
}

// Event implements api.CalendarProvider. A calendar id off the allowlist is a
// forbidden conflict the API maps to 403; the event's plain-text description is
// included.
func (a *Adapter) Event(ctx context.Context, calendarID, eventID string) (any, error) {
	if a.cal == nil {
		return nil, errCalendarNotConfigured
	}
	if !a.allowed[calendarID] {
		return nil, fmt.Errorf("%w: calendar is not allowed", dashboard.ErrForbidden)
	}
	role, err := a.cal.AccessRoleOf(ctx, calendarID)
	if err != nil {
		return nil, err
	}
	e, err := a.cal.GetEvent(ctx, calendarID, eventID)
	if err != nil {
		return nil, mapCalendarErr(err)
	}
	return eventToView(e, role.CanWrite()), nil
}

// CreateEvent implements api.CalendarProvider. It re-derives the caller's write
// role freshly on the server and only then creates the event. When the request
// carries a request id, a deterministic event id is derived from it so a retry
// after an ambiguous transport failure cannot create a second event.
func (a *Adapter) CreateEvent(ctx context.Context, req api.CalendarWrite) (any, error) {
	if a.cal == nil {
		return nil, errCalendarNotConfigured
	}
	if !a.allowed[req.CalendarID] {
		return nil, fmt.Errorf("%w: calendar is not allowed", dashboard.ErrForbidden)
	}
	role, err := a.cal.AccessRoleOf(ctx, req.CalendarID)
	if err != nil {
		return nil, mapCalendarErr(err)
	}
	if !role.CanWrite() {
		return nil, fmt.Errorf("%w: calendar is read-only", dashboard.ErrForbidden)
	}
	in := calendar.EventInput{
		Name: req.Name, Description: req.Description,
		Start: req.Start, End: req.End, AllDay: req.AllDay,
	}
	if req.RequestID != "" {
		in.ID = DeterministicEventID(req.RequestID)
	}
	e, err := a.cal.CreateEvent(ctx, req.CalendarID, in)
	if err != nil {
		// A deterministic-id create that conflicts on retry means the previous
		// attempt actually succeeded; read it back and return it rather than
		// reporting a spurious conflict or creating a duplicate.
		if in.ID != "" && errors.Is(err, calendar.ErrConflict) {
			existing, gerr := a.cal.GetEvent(ctx, req.CalendarID, in.ID)
			if gerr == nil {
				return eventToView(existing, true), nil
			}
		}
		return nil, mapCalendarErr(err)
	}
	return eventToView(e, true), nil
}

// UpdateEvent implements api.CalendarProvider. It re-checks the write role
// freshly and applies the caller's ETag via If-Match, so a stale edit is a
// conflict rather than a silent overwrite. The event id comes from the URL; the
// body's calendar id selects the calendar.
func (a *Adapter) UpdateEvent(ctx context.Context, eventID string, req api.CalendarWrite) (any, error) {
	if a.cal == nil {
		return nil, errCalendarNotConfigured
	}
	if !a.allowed[req.CalendarID] {
		return nil, fmt.Errorf("%w: calendar is not allowed", dashboard.ErrForbidden)
	}
	if req.ETag == "" {
		return nil, fmt.Errorf("%w: an etag is required", dashboard.ErrInvalid)
	}
	role, err := a.cal.AccessRoleOf(ctx, req.CalendarID)
	if err != nil {
		return nil, mapCalendarErr(err)
	}
	if !role.CanWrite() {
		return nil, fmt.Errorf("%w: calendar is read-only", dashboard.ErrForbidden)
	}
	e, err := a.cal.UpdateEvent(ctx, req.CalendarID, eventID, req.ETag, calendar.EventInput{
		Name: req.Name, Description: req.Description,
		Start: req.Start, End: req.End, AllDay: req.AllDay,
	})
	if err != nil {
		return nil, mapCalendarErr(err)
	}
	return eventToView(e, true), nil
}

// DeleteEvent implements api.CalendarProvider. It re-checks the write role
// freshly and deletes with the caller's If-Match ETag.
func (a *Adapter) DeleteEvent(ctx context.Context, calendarID, eventID, etag string) error {
	if a.cal == nil {
		return errCalendarNotConfigured
	}
	if !a.allowed[calendarID] {
		return fmt.Errorf("%w: calendar is not allowed", dashboard.ErrForbidden)
	}
	if etag == "" {
		return fmt.Errorf("%w: an etag is required", dashboard.ErrInvalid)
	}
	role, err := a.cal.AccessRoleOf(ctx, calendarID)
	if err != nil {
		return mapCalendarErr(err)
	}
	if !role.CanWrite() {
		return fmt.Errorf("%w: calendar is read-only", dashboard.ErrForbidden)
	}
	return mapCalendarErr(a.cal.DeleteEvent(ctx, calendarID, eventID, etag))
}

// Read implements api.ThermostatProvider: a fresh read mapped to the dashboard
// thermostat DTO, with the entity's own bounds, modes and step surfaced.
func (a *Adapter) Read(ctx context.Context) (any, error) {
	if a.climate == nil {
		return nil, errors.New("thermostat is not configured")
	}
	st, err := a.climate.State(ctx)
	if err != nil {
		return nil, err
	}
	return stateToView(st), nil
}

// Apply implements api.ThermostatProvider: one validated service call with a
// bounded fresh readback. A readback that does not yet confirm the change is
// reported as pending, never as success.
func (a *Adapter) Apply(ctx context.Context, req api.ThermostatWrite) (any, error) {
	if a.climate == nil {
		return nil, errors.New("thermostat is not configured")
	}
	out, err := a.climate.Apply(ctx, hass.ClimateTarget{
		Mode: req.Mode, Target: req.Target, TargetLow: req.TargetLow, TargetHigh: req.TargetHigh,
	})
	if err != nil {
		return nil, err
	}
	view := stateToView(out.State)
	view.Pending = out.Pending
	if out.ReadbackError != nil {
		view.Pending = true
		view.Reason = "The thermostat did not confirm the change yet."
	}
	return view, nil
}

// eventToView maps a provider event onto the dashboard DTO, stamping the
// server-derived writability (never the event's own flag).
func eventToView(e calendar.Event, writable bool) api.CalendarEventView {
	return api.CalendarEventView{
		ID:               e.ID,
		CalendarID:       e.CalendarID,
		Name:             e.Name,
		Description:      e.Description,
		Start:            e.Start,
		End:              e.End,
		AllDay:           e.AllDay,
		ETag:             e.ETag,
		RecurringEventID: e.RecurringEventID,
		Writable:         writable,
	}
}

// stateToView maps a climate read onto the dashboard DTO.
func stateToView(st hass.ClimateState) api.ThermostatView {
	modes := append([]string(nil), st.Modes...)
	if modes == nil {
		modes = []string{}
	}
	observed := ""
	if !st.ObservedAt.IsZero() {
		observed = st.ObservedAt.UTC().Format(time.RFC3339)
	}
	return api.ThermostatView{
		Status:            dashboard.StatusOK,
		IndoorTemperature: st.CurrentTemp,
		Unit:              st.Unit,
		Mode:              st.Mode,
		Target:            st.Target,
		TargetLow:         st.TargetLow,
		TargetHigh:        st.TargetHigh,
		MinTemp:           st.MinTemp,
		MaxTemp:           st.MaxTemp,
		Step:              st.Step,
		Modes:             modes,
		ObservedAt:        observed,
	}
}

// mapCalendarErr converts provider calendar errors onto the dashboard's
// sentinels so the API maps them to the right HTTP status. A conflict becomes
// dashboard.ErrConflict (HTTP 409); a not-found becomes dashboard.ErrNotFound;
// everything else passes through as an opaque provider error (HTTP 503).
func mapCalendarErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, calendar.ErrConflict):
		return fmt.Errorf("%w: %v", dashboard.ErrConflict, err)
	case errors.Is(err, calendar.ErrNotFound):
		return fmt.Errorf("%w: %v", dashboard.ErrNotFound, err)
	default:
		return err
	}
}

// Compile-time proof that the adapter satisfies both dashboard provider seams.
var (
	_ api.CalendarProvider   = (*Adapter)(nil)
	_ api.ThermostatProvider = (*Adapter)(nil)
)

// DeterministicEventID derives a stable, valid Google event id from a request
// id so a repeated create cannot produce a second event. It uses Google's
// caller-supplied id alphabet (a-v and digits) and always yields a value within
// the documented length bound.
func DeterministicEventID(requestID string) string {
	sum := sha256Sum(requestID)
	// base32hex (RFC 4648) uses 0-9 and a-v, exactly Google's id alphabet.
	id := "ed" + base32hex(sum)
	if len(id) > 200 {
		id = id[:200]
	}
	return id
}
