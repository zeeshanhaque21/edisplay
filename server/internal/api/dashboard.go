package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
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
	// ThermostatProvider reads and applies the allowlisted climate entity.
	ThermostatProvider interface {
		Read(ctx context.Context) (any, error)
		// Apply changes an allowlisted mode/setpoint and returns a fresh
		// readback so the client never infers success.
		Apply(ctx context.Context, req ThermostatWrite) (any, error)
	}
)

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
	RequestID string
	Mode      string
	Target    *float64
	TargetLow *float64
	TargetHigh *float64
}

// dashProvider holds the optional provider seams.
type dashProvider struct {
	cal CalendarProvider
	th  ThermostatProvider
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
	m      map[string]*dashboard.Store
	opened map[string]error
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
		FocusMinutes: d.focusM, BreakMinutes: d.breakM,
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
		track = append(track, dashboard.TrackerSpec{ID: t.ID, Name: t.Name})
	}
	loc := in.Loc
	if loc == nil {
		// Pre-existing noninteractive behavior stays as configured; interactive
		// validation above guarantees a real zone whenever enabled.
		loc = s.cfg.Loc
	}
	s.dash = newDashStores(s.cfg.DataDir, s.now, loc, track,
		in.FocusMinutes, in.BreakMinutes)
	s.prov = &dashProvider{}
}

// SetProviders injects the optional calendar and thermostat providers. It is
// the coordinator seam: call it after construction, once the integrations
// branch is reviewed. A nil provider keeps that feature in its explicit
// unavailable state; a non-nil provider makes its allowlisted routes live. The
// core never fakes success and never imports the provider package.
func (s *Server) SetProviders(cal CalendarProvider, th ThermostatProvider) {
	if s.prov == nil {
		s.prov = &dashProvider{}
	}
	s.prov.cal = cal
	s.prov.th = th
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
		writeErr(w, http.StatusBadRequest, "invalid", err.Error())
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
	snap := store.Snapshot()
	out := s.dashboardResponse(snap)
	writeJSON(w, http.StatusOK, out)
}

// dashboardResponse renders the typed read model, substituting explicit
// unavailable states for unwired calendar, thermostat, weather and picture.
func (s *Server) dashboardResponse(snap dashboard.Snapshot) map[string]any {
	cal := any(snap.Calendar)
	if cal == nil {
		cal = map[string]any{"status": dashboard.StatusUnavailable, "calendars": []any{}, "events": []any{}}
	}
	th := any(snap.Thermostat)
	if th == nil {
		th = unavailableState("thermostat")
	}
	weather := any(snap.Weather)
	if weather == nil {
		weather = unavailableState("weather")
	}
	pic := any(snap.Picture)
	if pic == nil {
		pic = unavailableState("picture")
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

// providerUnavailable answers calendar/thermostat routes until a real provider
// is injected. Security (allowlist, method, body) is still enforced first.
func (s *Server) providerUnavailable(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.interactiveDevice(w, r); !ok {
			return
		}
		writeErr(w, http.StatusServiceUnavailable, "unavailable", providerLabel(kind)+" is not configured.")
	}
}

// providerLabel returns a capitalised provider name for the error message.
func providerLabel(kind string) string {
	if kind == "" {
		return "Provider"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}
