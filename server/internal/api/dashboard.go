package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"edisplay/internal/dashboard"
	"edisplay/internal/device"
)

// Dashboard provider seams. The coordinator wires real implementations later;
// while nil, the API reports an explicit unavailable state and never fabricates
// events or temperatures. The coordinator injects real providers through
// Server.SetProviders once the integrations branch is reviewed; the core never
// imports the unfinished provider package and never fakes a successful write.
type (
	// CalendarProvider lists and mutates allowlisted Google calendars. The
	// returned values are provider-owned; the API maps them to the dashboard
	// DTOs in dashboardResponse. Implementations must be safe for concurrent
	// use and must not assume any dashboard lock is held.
	CalendarProvider interface {
		// Events returns the current agenda for the allowlisted calendars.
		Events(ctx context.Context) (any, error)
		// Event returns one allowlisted event with its plain-text description.
		Event(ctx context.Context, calendarID, eventID string) (any, error)
		// CreateEvent creates one event after an explicit Save and returns the
		// created event including its ETag.
		CreateEvent(ctx context.Context, req CalendarWrite) (any, error)
		// UpdateEvent updates one occurrence using the supplied ETag.
		UpdateEvent(ctx context.Context, eventID string, req CalendarWrite) (any, error)
		// DeleteEvent deletes one occurrence guarded by the supplied ETag.
		DeleteEvent(ctx context.Context, calendarID, eventID, etag string) error
	}
	// WeatherProvider reads current conditions for the configured location.
	WeatherProvider interface {
		Read(ctx context.Context) (any, error)
	}
	// ThermostatProvider reads and applies the allowlisted climate entity.
	ThermostatProvider interface {
		Read(ctx context.Context) (any, error)
		// Apply changes an allowlisted mode/setpoint and returns a fresh
		// readback so the client never infers success.
		Apply(ctx context.Context, req ThermostatWrite) (any, error)
	}
)

// CalendarFilter is an optional CalendarProvider extension. A provider that
// implements it skips fetching the hidden calendars; one that does not has its
// events filtered after the fact. Every calendar is still listed, so a client
// can offer a switch for each.
type CalendarFilter interface {
	EventsExcluding(ctx context.Context, hidden map[string]bool) (any, error)
}

// maxHiddenCalendars bounds the ?hide= list a client may send.
const maxHiddenCalendars = 16

// hiddenCalendars parses the comma-separated ?hide= list into a set.
func hiddenCalendars(r *http.Request) map[string]bool {
	raw := r.URL.Query().Get("hide")
	if raw == "" {
		return nil
	}
	out := map[string]bool{}
	for _, id := range strings.Split(raw, ",") {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 200 || len(out) >= maxHiddenCalendars {
			continue
		}
		out[id] = true
	}
	return out
}

// CalendarWrite is the provider-facing calendar mutation input. It mirrors the
// contract payload without importing provider-owned types.
type CalendarWrite struct {
	RequestID   string
	CalendarID  string
	Name        string
	Description string
	Start       time.Time
	End         time.Time
	AllDay      bool
	ETag        string
}

// ThermostatWrite is the provider-facing thermostat mutation input.
type ThermostatWrite struct {
	RequestID  string
	Mode       string
	Target     *float64
	TargetLow  *float64
	TargetHigh *float64
}

// dashProvider holds the optional provider seams.
type dashProvider struct {
	cal CalendarProvider
	th  ThermostatProvider
	wx  WeatherProvider
}

// dashStores lazily opens one durable store per interactive device.
type dashStores struct {
	mu     sync.Mutex
	dir    string
	clock  dashboard.Clock
	loc    *time.Location
	track  []dashboard.TrackerSpec
	focusM int
	breakM int
	maxM   int // longest a session runs before it is stopped for you (minutes)
	// checkIns and promptTime configure the daily tracker check-in prompt.
	checkIns   bool
	promptTime string
	m          map[string]*dashboard.Store
	opened     map[string]error
}

func newDashStores(cfgDir string, clock dashboard.Clock, loc *time.Location, track []dashboard.TrackerSpec, focusM, breakM int) *dashStores {
	return &dashStores{
		dir: cfgDir, clock: clock, loc: loc, track: track, focusM: focusM, breakM: breakM,
		m: map[string]*dashboard.Store{}, opened: map[string]error{},
	}
}

func (d *dashStores) get(deviceID string) (*dashboard.Store, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, ok := d.m[deviceID]; ok {
		return s, nil
	}
	if err, ok := d.opened[deviceID]; ok {
		return nil, err
	}
	path := filepath.Join(d.dir, "dashboard", deviceID+".json")
	s, err := dashboard.Open(dashboard.Options{
		Path: path, Clock: d.clock, Location: d.loc, Trackers: d.track,
		FocusMinutes: d.focusM, BreakMinutes: d.breakM, MaxSessionMinutes: d.maxM,
		CheckIns: d.checkIns, PromptTime: d.promptTime,
	})
	if err != nil {
		d.opened[deviceID] = err
		return nil, err
	}
	d.m[deviceID] = s
	return s, nil
}

// initDashboard builds the dashboard wiring from config and providers.
func (s *Server) initDashboard() {
	in := s.cfg.Interactive
	track := make([]dashboard.TrackerSpec, 0, len(in.Trackers))
	for _, t := range in.Trackers {
		track = append(track, dashboard.TrackerSpec{ID: t.ID, Name: t.Name, InitialDays: t.InitialDays})
	}
	loc := in.Loc
	if loc == nil {
		// Pre-existing noninteractive behavior stays as configured; interactive
		// validation above guarantees a real zone whenever enabled.
		loc = s.cfg.Loc
	}
	s.dash = newDashStores(s.cfg.DataDir, s.now, loc, track,
		in.FocusMinutes, in.BreakMinutes)
	s.dash.checkIns, s.dash.promptTime = in.CheckIns, in.PromptTime
	s.dash.maxM = in.MaxSessionMinutes
	s.prov = &dashProvider{}
}

// SetProviders injects the optional calendar and thermostat providers. It is
// the coordinator seam: call it after construction, once the integrations
// branch is reviewed. A nil provider keeps that feature in its explicit
// unavailable state; a non-nil provider makes its allowlisted routes live. The
// core never fakes success and never imports the provider package.
//
// Lifecycle: SetProviders is meant to be called during startup, before the
// server serves. It takes the provider lock so an accidental call after serving
// has begun is safe (the pointers are swapped atomically with respect to route
// reads) rather than a data race.
func (s *Server) SetProviders(cal CalendarProvider, th ThermostatProvider) {
	s.provMu.Lock()
	defer s.provMu.Unlock()
	if s.prov == nil {
		s.prov = &dashProvider{}
	}
	s.prov.cal = cal
	s.prov.th = th
}

// SetWeather injects the optional weather provider; nil keeps weather in its
// explicit unavailable state. Like SetProviders it is a startup-time seam.
func (s *Server) SetWeather(wx WeatherProvider) {
	s.provMu.Lock()
	defer s.provMu.Unlock()
	if s.prov == nil {
		s.prov = &dashProvider{}
	}
	s.prov.wx = wx
}

func (s *Server) weatherProvider() WeatherProvider {
	s.provMu.RLock()
	defer s.provMu.RUnlock()
	if s.prov == nil {
		return nil
	}
	return s.prov.wx
}

// weatherSection reads the weather provider for the dashboard GET and degrades
// to the explicit unavailable state on any failure.
func (s *Server) weatherSection() any {
	wx := s.weatherProvider()
	if wx == nil {
		return unavailableState("weather")
	}
	ctx, cancel := context.WithTimeout(context.Background(), providerTimeout)
	defer cancel()
	v, err := wx.Read(ctx)
	if err != nil || v == nil {
		return map[string]any{"status": dashboard.StatusUnavailable, "reason": "Weather is temporarily unavailable."}
	}
	return v
}

// calendarProvider returns the injected calendar provider, or nil when none is
// configured. It reads under the provider lock so a concurrent injection is
// safe.
func (s *Server) calendarProvider() CalendarProvider {
	s.provMu.RLock()
	defer s.provMu.RUnlock()
	if s.prov == nil {
		return nil
	}
	return s.prov.cal
}

// thermostatProvider returns the injected thermostat provider, or nil when none
// is configured.
func (s *Server) thermostatProvider() ThermostatProvider {
	s.provMu.RLock()
	defer s.provMu.RUnlock()
	if s.prov == nil {
		return nil
	}
	return s.prov.th
}

// DashboardStore returns the durable store for one allowlisted interactive
// device, opening it on first use. It is the seam a future outbox reconciler
// uses to drain Store.Outbox without touching the state lock: it returns the
// store and its device ID, and callers must invoke provider callbacks outside
// any Store method and call AckOutbox only on verified remote success.
func (s *Server) DashboardStore(deviceID string) (*dashboard.Store, error) {
	if s.dash == nil {
		return nil, dashboard.ErrNotFound
	}
	return s.dash.get(deviceID)
}

// InteractiveDeviceIDs returns the configured interactive allowlist. A future
// outbox reconciler iterates it to reconcile every device's pending sync items.
func (s *Server) InteractiveDeviceIDs() []string {
	if !s.cfg.Interactive.Enabled {
		return nil
	}
	return append([]string(nil), s.cfg.Interactive.Devices...)
}

// interactiveDevice authenticates the caller and requires the device to be on
// the interactive allowlist. It never accepts an admin credential in place of
// a device key.
func (s *Server) interactiveDevice(w http.ResponseWriter, r *http.Request) (device.Device, bool) {
	d, ok := s.deviceFor(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "A valid device key is required.")
		return device.Device{}, false
	}
	if !s.cfg.Interactive.Enabled || !s.cfg.IsInteractiveDevice(d.ID) {
		// Not allowlisted: behave as if the resource does not exist for this
		// caller rather than leaking whether the feature is on.
		writeErr(w, http.StatusForbidden, "forbidden", "This device is not allowed interactive access.")
		return device.Device{}, false
	}
	return d, true
}

// writeErr emits the shared error envelope without credentials or provider text.
func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

// dashErr maps a store error to the shared HTTP envelope.
func dashErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dashboard.ErrStaleRevision):
		writeErr(w, http.StatusConflict, "conflict", "Reload the latest state.")
	case errors.Is(err, dashboard.ErrConflict):
		writeErr(w, http.StatusConflict, "conflict", "request_id was reused with a different request.")
	case errors.Is(err, dashboard.ErrInvalid):
		// Show the reason only ("Overlaps Deep work, 14:00 - 14:30"), without the sentinel prefix.
		msg := strings.TrimPrefix(err.Error(), dashboard.ErrInvalid.Error()+": ")
		if msg != "" {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
		}
		writeErr(w, http.StatusBadRequest, "invalid", msg)
	case errors.Is(err, dashboard.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "Unknown dashboard state.")
	default:
		writeErr(w, http.StatusInternalServerError, "internal", "Could not update state.")
	}
}

// unavailableState is the explicit placeholder for an unwired provider.
func unavailableState(kind string) map[string]any {
	return map[string]any{"status": dashboard.StatusUnavailable, "reason": kind + " provider is not configured"}
}

// dashboardState decodes and validates bounded JSON for a mutation. It rejects
// oversized bodies and unknown fields.
func dashboardState(w http.ResponseWriter, r *http.Request, dst any, max int) bool {
	r.Body = http.MaxBytesReader(w, r.Body, int64(max))
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "Request body too large.")
			return false
		}
		writeErr(w, http.StatusBadRequest, "invalid", "Malformed JSON body.")
		return false
	}
	return true
}

// rateLimiter is a small per-device token bucket for interactive mutations.
type rateLimiter struct {
	mu     sync.Mutex
	window time.Duration
	limit  int
	hits   map[string][]time.Time
	now    func() time.Time
}

func newRateLimiter(limit int, window time.Duration, now func() time.Time) *rateLimiter {
	return &rateLimiter{window: window, limit: limit, hits: map[string][]time.Time{}, now: now}
}

// allow records an attempt and reports whether it is within the limit.
func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cut := now.Add(-l.window)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

// ReconcileAll advances timer expiry for every opened interactive store. It is
// meant to run on a slow background ticker so a running timer expires at its
// deadline even when no Kindle is polling.
func (s *Server) ReconcileAll() {
	if s.dash == nil {
		return
	}
	s.dash.mu.Lock()
	stores := make([]*dashboard.Store, 0, len(s.dash.m))
	for _, st := range s.dash.m {
		stores = append(stores, st)
	}
	s.dash.mu.Unlock()
	for _, st := range stores {
		if err := st.Reconcile(); err != nil {
			s.log.Warn("dashboard reconcile", "err", err)
		}
	}
}

// dashboard handles GET /dashboard.
func (s *Server) dashboardState(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if s.readLimiter != nil && !s.readLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many dashboard reads.")
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	snap, err := store.SnapshotWithError()
	if err != nil {
		// The read triggered a durable transition (natural expiry) that could
		// not be persisted. Never answer 200 with a body the disk does not
		// hold; the deadline is retried on the next read.
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "Could not persist dashboard state.")
		return
	}
	out := s.dashboardResponseHiding(snap, hiddenCalendars(r))
	writeJSON(w, http.StatusOK, out)
}

// dashboardResponse renders the typed read model. Calendar and thermostat are
// filled from the injected providers; when a provider is absent, errors, or
// returns an unexpected type, that section is an explicit unavailable state
// rather than synthetic data. weather and picture remain honest placeholders
// until a real configured source exists.
func (s *Server) dashboardResponse(snap dashboard.Snapshot) map[string]any {
	return s.dashboardResponseHiding(snap, nil)
}

// dashboardResponseHiding is dashboardResponse for a client that hides some
// calendars: their events are not fetched or returned.
func (s *Server) dashboardResponseHiding(snap dashboard.Snapshot, hidden map[string]bool) map[string]any {
	cal := any(snap.Calendar)
	if cal == nil {
		cal = s.calendarSection(hidden)
	}
	th := any(snap.Thermostat)
	if th == nil {
		th = s.thermostatSection()
	}
	weather := any(snap.Weather)
	if weather == nil {
		weather = s.weatherSection()
	}
	pic := any(snap.Picture)
	if pic == nil {
		pic = s.pictureSection()
	}
	return map[string]any{
		"revision":     snap.Revision,
		"server_time":  snap.ServerTime.UTC().Format(time.RFC3339),
		"timezone":     snap.Timezone,
		"timer":        snap.Timer,
		"recent_names": snap.RecentNames,
		"focus_log":    snap.FocusLog,
		"calendar":     cal,
		"thermostat":   th,
		"trackers":     snap.Trackers,
		"weather":      weather,
		"picture":      pic,
	}
}

// calendarSection reads the injected calendar provider for the dashboard GET.
// It never fails the whole response: a nil provider, an error, or an unexpected
// type yields the explicit unavailable calendar section.
func (s *Server) calendarSection(hidden map[string]bool) any {
	cal := s.calendarProvider()
	if cal == nil {
		return CalendarView{Status: dashboard.StatusUnavailable, Calendars: []CalendarMetaView{}, Events: []CalendarEventView{}, Reason: "Calendar is not configured."}
	}
	ctx, cancel := context.WithTimeout(context.Background(), providerTimeout)
	defer cancel()
	var v any
	var err error
	filtered := false
	if f, ok := cal.(CalendarFilter); ok && len(hidden) > 0 {
		v, err = f.EventsExcluding(ctx, hidden)
		filtered = true
	} else {
		v, err = cal.Events(ctx)
	}
	if err != nil {
		return CalendarView{Status: dashboard.StatusUnavailable, Calendars: []CalendarMetaView{}, Events: []CalendarEventView{}, Reason: "Calendar is temporarily unavailable."}
	}
	if cv, ok := v.(CalendarView); ok && len(hidden) > 0 && !filtered {
		kept := make([]CalendarEventView, 0, len(cv.Events))
		for _, e := range cv.Events {
			if !hidden[e.CalendarID] {
				kept = append(kept, e)
			}
		}
		cv.Events = kept
		v = cv
	}
	if cv, ok := v.(CalendarView); ok {
		if cv.Calendars == nil {
			cv.Calendars = []CalendarMetaView{}
		}
		if cv.Events == nil {
			cv.Events = []CalendarEventView{}
		}
		return cv
	}
	return CalendarView{Status: dashboard.StatusUnavailable, Calendars: []CalendarMetaView{}, Events: []CalendarEventView{}, Reason: "Calendar returned an unexpected response."}
}

// thermostatSection reads the injected thermostat provider for the dashboard
// GET. Like calendarSection it degrades to an honest unavailable state.
func (s *Server) thermostatSection() any {
	th := s.thermostatProvider()
	if th == nil {
		return unavailableState("thermostat")
	}
	ctx, cancel := context.WithTimeout(context.Background(), providerTimeout)
	defer cancel()
	v, err := th.Read(ctx)
	if err != nil {
		return ThermostatView{Status: dashboard.StatusUnavailable, Reason: "Thermostat is temporarily unavailable."}
	}
	if tv, ok := v.(ThermostatView); ok {
		if tv.Modes == nil {
			tv.Modes = []string{}
		}
		return tv
	}
	return ThermostatView{Status: dashboard.StatusUnavailable, Reason: "Thermostat returned an unexpected response."}
}

// timerRequest is the POST /dashboard/timer payload.
type timerRequest struct {
	RequestID    string `json:"request_id"`
	Revision     int64  `json:"revision"`
	Action       string `json:"action"`
	Name         string `json:"name"`
	Phase        string `json:"phase"`
	FocusMinutes int    `json:"focus_minutes"`
	BreakMinutes int    `json:"break_minutes"`
}

// timer handles POST /dashboard/timer.
func (s *Server) timer(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.timerLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many timer requests.")
		return
	}
	var req timerRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	valid := map[string]bool{"start": true, "pause": true, "resume": true, "stop": true, "reset": true, "settings": true}
	if !valid[strings.ToLower(req.Action)] {
		writeErr(w, http.StatusBadRequest, "invalid", "Unknown timer action.")
		return
	}
	snap, err := store.Timer(dashboard.TimerAction{
		Action: strings.ToLower(req.Action), Name: req.Name, Phase: req.Phase,
		FocusMinutes: req.FocusMinutes, BreakMinutes: req.BreakMinutes,
		RequestID: req.RequestID, Revision: req.Revision,
	})
	if err != nil {
		dashErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dashboardResponse(snap))
}

// checkInRequest is the POST /dashboard/trackers/check-in payload.
type checkInRequest struct {
	RequestID string `json:"request_id"`
	Revision  int64  `json:"revision"`
	TrackerID string `json:"tracker_id"`
	Date      string `json:"date"`
	OnTrack   bool   `json:"on_track"`
}

// trackersCheckIn handles POST /dashboard/trackers/check-in. It is disabled
// until tracker_check_ins is explicitly enabled in configuration.
func (s *Server) trackersCheckIn(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.timerLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
		return
	}
	var req checkInRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	snap, err := store.CheckIn(req.TrackerID, req.Date, req.OnTrack, req.RequestID, req.Revision, s.cfg.Interactive.CheckIns)
	if err != nil {
		dashErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dashboardResponse(snap))
}

// resetRequest is the POST /dashboard/trackers/reset payload.
type resetRequest struct {
	RequestID string `json:"request_id"`
	Revision  int64  `json:"revision"`
	TrackerID string `json:"tracker_id"`
}

// trackersReset handles POST /dashboard/trackers/reset: today becomes day 1.
func (s *Server) trackersReset(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.timerLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
		return
	}
	var req resetRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	store, err := s.dash.get(d.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "Could not load dashboard state.")
		return
	}
	snap, err := store.ResetTracker(req.TrackerID, req.RequestID, req.Revision)
	if err != nil {
		dashErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.dashboardResponse(snap))
}

// ---- Provider-backed calendar and thermostat routes ----
//
// Every route authenticates the allowlisted device first. A nil provider keeps
// the honest 503 unavailable response; a wired provider performs the write and
// the API maps its provider-owned result to the shared DTO. Provider calls never
// run under the dashboard store lock.

// providerTimeout bounds one provider call so a slow or wedged Google/HA server
// cannot pin a request handler indefinitely.
const providerTimeout = 12 * time.Second

// CalendarEventView is one event in the calendar section of the dashboard DTO.
type CalendarEventView struct {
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
}

// CalendarView is the calendar section of the dashboard DTO.
type CalendarView struct {
	Status    string              `json:"status"`
	Calendars []CalendarMetaView  `json:"calendars"`
	Events    []CalendarEventView `json:"events"`
	Reason    string              `json:"reason,omitempty"`
}

type CalendarMetaView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Writable bool   `json:"writable"`
}

// ThermostatView is the thermostat section of the dashboard DTO.
type ThermostatView struct {
	Status            string   `json:"status"`
	IndoorTemperature *float64 `json:"indoor_temperature"`
	Unit              string   `json:"unit"`
	Mode              string   `json:"mode"`
	Target            *float64 `json:"target"`
	TargetLow         *float64 `json:"target_low"`
	TargetHigh        *float64 `json:"target_high"`
	MinTemp           float64  `json:"min_temp"`
	MaxTemp           float64  `json:"max_temp"`
	Step              float64  `json:"step"`
	Modes             []string `json:"modes"`
	ObservedAt        string   `json:"observed_at"`
	Pending           bool     `json:"pending"`
	Reason            string   `json:"reason,omitempty"`
}

// calendarWriteRequest is the POST/PATCH calendar payload. DisallowUnknownFields
// rejects anything outside this bounded set.
type calendarWriteRequest struct {
	RequestID   string `json:"request_id"`
	Revision    int64  `json:"revision"`
	CalendarID  string `json:"calendar_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"all_day"`
	ETag        string `json:"etag"`
}

// thermostatWriteRequest is the POST /dashboard/thermostat payload.
type thermostatWriteRequest struct {
	RequestID  string   `json:"request_id"`
	Mode       string   `json:"mode"`
	Target     *float64 `json:"target"`
	TargetLow  *float64 `json:"target_low"`
	TargetHigh *float64 `json:"target_high"`
}

// calendarProviderOr503 returns the injected calendar provider or writes the
// honest 503 and reports false.
func (s *Server) calendarProviderOr503(w http.ResponseWriter) (CalendarProvider, bool) {
	cal := s.calendarProvider()
	if cal == nil {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "Calendar is not configured.")
		return nil, false
	}
	return cal, true
}

// thermostatProviderOr503 returns the injected thermostat provider or writes the
// honest 503 and reports false.
func (s *Server) thermostatProviderOr503(w http.ResponseWriter) (ThermostatProvider, bool) {
	th := s.thermostatProvider()
	if th == nil {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "Thermostat is not configured.")
		return nil, false
	}
	return th, true
}

// providerErr maps a provider error to the shared envelope. A conflict (ETag
// mismatch) becomes 409 with the reload message; everything else is a 503 so a
// provider outage never looks like a client error. Provider bodies are never
// echoed to the device.
func providerErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, dashboard.ErrConflict):
		writeErr(w, http.StatusConflict, "conflict", "Reload the latest state.")
	case errors.Is(err, dashboard.ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden", "That calendar is read-only or not allowed.")
	case errors.Is(err, dashboard.ErrInvalid):
		writeErr(w, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, dashboard.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "Unknown calendar event.")
	default:
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "The provider could not complete the request.")
	}
}

// calendarEvent handles GET /dashboard/calendar/events/{id}?calendar_id=...
func (s *Server) calendarEvent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.interactiveDevice(w, r); !ok {
		return
	}
	cal, ok := s.calendarProviderOr503(w)
	if !ok {
		return
	}
	calID := r.URL.Query().Get("calendar_id")
	if !s.cfg.CalendarAllowed(calID) {
		writeErr(w, http.StatusForbidden, "forbidden", "That calendar is not allowed.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	ev, err := cal.Event(ctx, calID, r.PathValue("id"))
	if err != nil {
		providerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

// calendarCreate handles POST /dashboard/calendar/events.
func (s *Server) calendarCreate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	cal, ok := s.calendarProviderOr503(w)
	if !ok {
		return
	}
	var req calendarWriteRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	if !s.cfg.CalendarAllowed(req.CalendarID) {
		writeErr(w, http.StatusForbidden, "forbidden", "That calendar is not allowed.")
		return
	}
	if !requireRequestID(w, req.RequestID) {
		return
	}
	cw, err := writeRequestToCalendar(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	// Durable reservation before any remote call, so a changed-body replay is a
	// conflict and a same-body retry is a safe replay instead of a false success.
	res, err := s.reserveOp(d.ID, "calendar.create", req.CalendarID, req.RequestID,
		hashOpPayload(req.CalendarID, req.Name, req.Description,
			cw.Start.UTC().Format(time.RFC3339), cw.End.UTC().Format(time.RFC3339), boolStr(cw.AllDay)))
	if err != nil {
		providerErr(w, err)
		return
	}
	if !res.proceed {
		opReplay(w, res, http.StatusOK)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	ev, err := cal.CreateEvent(ctx, cw)
	if err != nil {
		// The intent was reserved but no confirmed outcome is known; mark it
		// unresolved so a retry never blindly reissues the create.
		s.markOpUnresolved(d.ID, res)
		providerErr(w, err)
		return
	}
	if b, merr := json.Marshal(ev); merr == nil {
		s.completeOp(d.ID, res, string(b))
	}
	writeJSON(w, http.StatusOK, ev)
}

// calendarUpdate handles PATCH /dashboard/calendar/events/{id}.
func (s *Server) calendarUpdate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	cal, ok := s.calendarProviderOr503(w)
	if !ok {
		return
	}
	var req calendarWriteRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	if !s.cfg.CalendarAllowed(req.CalendarID) {
		writeErr(w, http.StatusForbidden, "forbidden", "That calendar is not allowed.")
		return
	}
	if req.ETag == "" {
		writeErr(w, http.StatusBadRequest, "invalid", "An etag is required to update an event.")
		return
	}
	if !requireRequestID(w, req.RequestID) {
		return
	}
	cw, err := writeRequestToCalendar(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	eventID := r.PathValue("id")
	res, err := s.reserveOp(d.ID, "calendar.update", req.CalendarID+"/"+eventID, req.RequestID,
		hashOpPayload(req.CalendarID, eventID, req.ETag, req.Name, req.Description,
			cw.Start.UTC().Format(time.RFC3339), cw.End.UTC().Format(time.RFC3339), boolStr(cw.AllDay)))
	if err != nil {
		providerErr(w, err)
		return
	}
	if !res.proceed {
		opReplay(w, res, http.StatusOK)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	ev, err := cal.UpdateEvent(ctx, eventID, cw)
	if err != nil {
		s.markOpUnresolved(d.ID, res)
		providerErr(w, err)
		return
	}
	if b, merr := json.Marshal(ev); merr == nil {
		s.completeOp(d.ID, res, string(b))
	}
	writeJSON(w, http.StatusOK, ev)
}

// calendarDelete handles DELETE /dashboard/calendar/events/{id}?calendar_id=...
// with an If-Match ETag.
func (s *Server) calendarDelete(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	cal, ok := s.calendarProviderOr503(w)
	if !ok {
		return
	}
	calID := r.URL.Query().Get("calendar_id")
	if !s.cfg.CalendarAllowed(calID) {
		writeErr(w, http.StatusForbidden, "forbidden", "That calendar is not allowed.")
		return
	}
	etag := r.Header.Get("If-Match")
	if etag == "" {
		writeErr(w, http.StatusBadRequest, "invalid", "An If-Match etag is required to delete an event.")
		return
	}
	eventID := r.PathValue("id")
	reqID := r.URL.Query().Get("request_id")
	if !requireRequestID(w, reqID) {
		return
	}
	res, err := s.reserveOp(d.ID, "calendar.delete", calID+"/"+eventID, reqID,
		hashOpPayload(calID, eventID, etag))
	if err != nil {
		providerErr(w, err)
		return
	}
	if !res.proceed {
		if res.rec.Status == dashboard.OpDone {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeErr(w, http.StatusConflict, "conflict",
			"An operation with this id is still pending or unresolved; inspect state before retrying.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	if err := cal.DeleteEvent(ctx, calID, eventID, etag); err != nil {
		s.markOpUnresolved(d.ID, res)
		providerErr(w, err)
		return
	}
	s.completeOp(d.ID, res, `{"deleted":true}`)
	w.WriteHeader(http.StatusNoContent)
}

// thermostatApply handles POST /dashboard/thermostat.
func (s *Server) thermostatApply(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	th, ok := s.thermostatProviderOr503(w)
	if !ok {
		return
	}
	if !s.timerLimiter.allow("thermostat") {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many thermostat requests.")
		return
	}
	var req thermostatWriteRequest
	if !dashboardState(w, r, &req, maxDashboardBody) {
		return
	}
	if req.Mode == "" {
		writeErr(w, http.StatusBadRequest, "invalid", "A mode is required.")
		return
	}
	if !requireRequestID(w, req.RequestID) {
		return
	}
	// Durable reservation before the physical HA write, so a retry after a lost
	// acknowledgment never issues a second service call. The fingerprint binds
	// the mode and every setpoint, so the same id with a changed target is a
	// conflict rather than a blind repeat.
	res, err := s.reserveOp(d.ID, "thermostat.apply", "climate", req.RequestID,
		hashOpPayload(req.Mode, fptrStr(req.Target), fptrStr(req.TargetLow), fptrStr(req.TargetHigh)))
	if err != nil {
		providerErr(w, err)
		return
	}
	if !res.proceed {
		opReplay(w, res, http.StatusOK)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	view, err := th.Apply(ctx, ThermostatWrite{
		RequestID: req.RequestID, Mode: req.Mode,
		Target: req.Target, TargetLow: req.TargetLow, TargetHigh: req.TargetHigh,
	})
	if err != nil {
		// The HA write may have been applied; mark unresolved so a retry never
		// blindly repeats it. The client inspects state instead.
		s.markOpUnresolved(d.ID, res)
		providerErr(w, err)
		return
	}
	if b, merr := json.Marshal(view); merr == nil {
		s.completeOp(d.ID, res, string(b))
	}
	writeJSON(w, http.StatusOK, view)
}

// writeRequestToCalendar validates and converts the wire payload to the
// provider-facing CalendarWrite. Bounds are RFC3339 for timed and YYYY-MM-DD for
// all-day events, matching the shared contract.
func writeRequestToCalendar(req calendarWriteRequest) (CalendarWrite, error) {
	if strings.TrimSpace(req.Name) == "" {
		return CalendarWrite{}, errors.New("A name is required.")
	}
	start, end, err := parseEventBounds(req.Start, req.End, req.AllDay)
	if err != nil {
		return CalendarWrite{}, err
	}
	return CalendarWrite{
		RequestID: req.RequestID, CalendarID: req.CalendarID, Name: req.Name,
		Description: req.Description, Start: start, End: end, AllDay: req.AllDay, ETag: req.ETag,
	}, nil
}

// parseEventBounds parses bounds by shape: all-day events use YYYY-MM-DD with an
// exclusive end date, timed events use RFC3339 instants.
func parseEventBounds(start, end string, allDay bool) (time.Time, time.Time, error) {
	layout := time.RFC3339
	if allDay {
		layout = "2006-01-02"
	}
	st, err := time.Parse(layout, start)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("Start is not a valid time.")
	}
	en, err := time.Parse(layout, end)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("End is not a valid time.")
	}
	if !en.After(st) {
		return time.Time{}, time.Time{}, errors.New("End must be after start.")
	}
	return st, en, nil
}

// --- durable provider-operation guard ---

// requireRequestID enforces a bounded, non-empty request id for every external
// mutation BEFORE any provider I/O. An absent, empty or whitespace-only id is
// refused with 400 so the durable idempotency guard always has something to key
// on; the server never synthesizes an id, because a server-made id would defeat
// client-side retry identity and could turn a lost acknowledgment into a blind
// repeat. Returns true when the id is present and the caller may continue.
func requireRequestID(w http.ResponseWriter, requestID string) bool {
	id := strings.TrimSpace(requestID)
	if id == "" {
		writeErr(w, http.StatusBadRequest, "invalid", "A non-empty request_id is required to change remote state.")
		return false
	}
	if len(id) > 200 {
		writeErr(w, http.StatusBadRequest, "invalid", "request_id is too long.")
		return false
	}
	return true
}

// opResult is the outcome of reserving a provider operation before any remote
// call. It is the durable idempotency guard for calendar writes and thermostat
// applies, closing the false-success and blind-repeat gaps the review found.
type opResult struct {
	proceed bool // true only when the caller may make the remote call now
	rec     dashboard.OpRecord
	key     string
	fp      string
}

// reserveOp reserves one provider operation for this device. The key binds the
// device, the operation name and the caller's request id, so a request id is a
// stable per-device, per-operation namespace: reusing it for ANY different
// intent (a changed body OR a changed target) is a conflict, never a fresh
// operation. The fingerprint binds the operation name, the target and the
// normalized payload, so a reused id with a changed target or body is rejected
// as a mismatch rather than silently reissued against a new key.
//
// It returns proceed=true only when the caller may make the remote call now. A
// replay or in-flight decision is returned with proceed=false, and a conflict is
// returned as an error the caller maps to 409.
//
// requestID MUST already be validated non-empty by the caller (requireRequestID);
// an empty id here is a programming error, not a "no guard" path, and is refused
// so a future caller cannot reintroduce the blind-repeat gap.
func (s *Server) reserveOp(deviceID, op, target, requestID, payload string) (*opResult, error) {
	if strings.TrimSpace(requestID) == "" {
		return nil, dashboard.ErrInvalid
	}
	key := deviceID + "\x00" + op + "\x00" + requestID
	sum := sha256.Sum256([]byte(op + "\x00" + target + "\x00" + requestID + "\x00" + payload))
	fp := hex.EncodeToString(sum[:])

	st, err := s.DashboardStore(deviceID)
	if err != nil {
		return nil, err
	}
	dec, rec, err := st.ReserveOperation(key, fp)
	if err != nil {
		return nil, err
	}
	if dec != dashboard.OpProceed {
		return &opResult{rec: rec, key: key, fp: fp}, nil
	}
	return &opResult{proceed: true, key: key, fp: fp}, nil
}

// completeOp records the confirmed remote result for a reserved operation.
func (s *Server) completeOp(deviceID string, res *opResult, resultJSON string) {
	if res.key == "" {
		return
	}
	st, err := s.DashboardStore(deviceID)
	if err != nil {
		return
	}
	if err := st.CompleteOperation(res.key, res.fp, resultJSON); err != nil {
		s.log.Warn("dashboard: complete operation", "err", err)
	}
}

// markOpUnresolved records that a reserved operation's remote outcome could not
// be confirmed, so a retry reports an honest unresolved result rather than
// reissuing the physical call.
func (s *Server) markOpUnresolved(deviceID string, res *opResult) {
	if res.key == "" {
		return
	}
	st, err := s.DashboardStore(deviceID)
	if err != nil {
		return
	}
	if err := st.MarkUnresolved(res.key, res.fp); err != nil {
		s.log.Warn("dashboard: mark operation unresolved", "err", err)
	}
}

// opReplay writes the decision for an already-known operation: a completed
// replay returns the cached result, an in-flight/unresolved intent is an honest
// 409 conflict telling the client to inspect state rather than double-write.
func opReplay(w http.ResponseWriter, res *opResult, statusOK int) bool {
	switch res.rec.Status {
	case dashboard.OpDone:
		var cached any
		if err := json.Unmarshal([]byte(res.rec.Result), &cached); err != nil {
			writeErr(w, http.StatusConflict, "conflict", "A prior operation with this id did not complete; inspect state.")
			return true
		}
		writeJSON(w, statusOK, cached)
		return true
	default: // pending or unresolved
		writeErr(w, http.StatusConflict, "conflict",
			"An operation with this id is still pending or unresolved; inspect state before retrying.")
		return true
	}
}

// hashOpPayload builds a stable fingerprint for a request payload from the
// caller-visible fields, so a reordered or re-serialized body still matches
// while a changed field does not.
func hashOpPayload(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

// boolStr renders a bool for a fingerprint without importing strconv at call
// sites.
func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// fptrStr renders an optional float for a fingerprint, distinguishing "unset"
// from a set zero so a changed target is detected.
func fptrStr(f *float64) string {
	if f == nil {
		return "-"
	}
	return strconv.FormatFloat(*f, 'g', -1, 64)
}
