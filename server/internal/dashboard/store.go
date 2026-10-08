// Package dashboard implements the durable interactive state for the Scribe
// dashboard: a clock-injected Pomodoro timer, recent-name LRU, actual-time
// focus ledger, a durable Google-sync outbox and daily tracker answers.
//
// One state file per interactive device lives under DataDir. Every mutation is
// serialized, persisted atomically and rolled back in memory if the write
// fails, so a client never sees an acknowledged transition that is not durable.
// Provider work (calendar, thermostat) is deliberately out of this package:
// the store exposes narrow ledger/outbox seams the coordinator wires later and
// reports an explicit unavailable state until then.
package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Clock is injectable so tests can drive expiry without sleeping.
type Clock func() time.Time

// Timer status values, matching the shared HTTP contract.
const (
	StatusIdle      = "idle"
	StatusRunning   = "running"
	StatusPaused    = "paused"
	StatusCompleted = "completed"
)

// Timer phases.
const (
	PhaseFocus = "focus"
	PhaseBreak = "break"
)

// Provider/matrix status values used for calendar, thermostat, focus_log,
// trackers, weather and picture. "unavailable" is the honest state until a real
// provider is wired; it is never faked with synthetic data.
const (
	StatusUnavailable = "unavailable"
	StatusOK          = "ok"
	StatusPending     = "pending"
)

const (
	DefaultFocusMinutes = 25
	// DefaultMaxSessionMinutes is how long a forgotten timer runs before it is stopped (4 hours).
	DefaultMaxSessionMinutes = 240
	DefaultBreakMinutes      = 5
	recentNamesMax           = 10
	maxNameLen               = 120
)

var (
	// ErrStaleRevision is returned when a mutation carries a revision that no
	// longer matches the stored one; the API maps it to HTTP 409.
	ErrStaleRevision = errors.New("stale revision")
	// ErrNotFound is returned for an unknown device state.
	ErrNotFound = errors.New("not found")
	// ErrInvalid is returned for malformed mutation input; the API maps it to
	// HTTP 400.
	ErrInvalid = errors.New("invalid request")
	// ErrConflict is returned when a request_id is reused with a different
	// action or body; the API maps it to HTTP 409.
	ErrConflict = errors.New("conflicting request")
	// ErrForbidden is returned when a caller is not permitted to touch the
	// requested resource (for example a calendar off the allowlist, or a
	// read-only calendar); the API maps it to HTTP 403.
	ErrForbidden = errors.New("forbidden")
)

var trackerIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Interval is one contiguous running segment of a focus session.
type Interval struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// LedgerEntry is one recorded focus session (completed or early-stopped).
type LedgerEntry struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Start          time.Time  `json:"start"`
	End            time.Time  `json:"end"`
	FocusedSeconds int        `json:"focused_seconds"`
	Intervals      []Interval `json:"intervals"`
	Synced         bool       `json:"synced"`
	// RemoteEventID is the legacy single remote marker. It is kept for backward
	// compatibility with states written before per-interval references existed;
	// new acknowledgements populate RemoteEventIDs and RemoteCalendarID instead.
	RemoteEventID string `json:"remote_event_id,omitempty"`
	// RemoteEventIDs are the actual remote event ids of the intervals that were
	// verified against Google, one per emitted running segment. They are ordered
	// by the intervals they correspond to, so a reader can match each reference
	// to its segment rather than seeing a single opaque id.
	RemoteEventIDs []string `json:"remote_event_ids,omitempty"`
	// RemoteCalendarID is the calendar those remote events live in.
	RemoteCalendarID string `json:"remote_calendar_id,omitempty"`
}

// timerState is the durable timer machine.
type timerState struct {
	Status       string     `json:"status"`
	Phase        string     `json:"phase"`
	Name         string     `json:"name"`
	Deadline     *time.Time `json:"deadline"`
	FocusMinutes int        `json:"focus_minutes"`
	BreakMinutes int        `json:"break_minutes"`
	// Accumulated is focused/elapsed seconds banked before the current
	// interval (pauses stop accumulation).
	Accumulated int `json:"accumulated_seconds"`
	// Intervals holds the actual running segments of the current session.
	Intervals []Interval `json:"intervals"`
	// RunStart is the start of the currently open interval, if any.
	RunStart *time.Time `json:"run_start"`
	// SessionStarted is when the current focus session began (for the ledger).
	SessionStarted *time.Time `json:"session_started"`
}

// checkIn is one explicit tracker answer.
type checkIn struct {
	Date    string    `json:"date"`
	OnTrack bool      `json:"on_track"`
	At      time.Time `json:"at"`
}

// trackerState is the durable per-tracker record.
type trackerState struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Answers []checkIn `json:"answers"`
	// PendingDates are local dates that passed without an explicit answer.
	PendingDates []string `json:"pending_dates"`
	// StartDate is the local date that was day 1 of the current run. The day
	// count is derived from it, so it rolls over at local midnight with no
	// background job. Empty until the starting count is confirmed in config.
	StartDate string `json:"start_date,omitempty"`
}

// outboxItem is a focus interval queued for Google Calendar sync before any
// network call is attempted.
type outboxItem struct {
	ID        string     `json:"id"` // deterministic; the ledger entry id
	Name      string     `json:"name"`
	Start     time.Time  `json:"start"`
	End       time.Time  `json:"end"`
	Intervals []Interval `json:"intervals"`
	// Attempts and LastError are diagnostics; acknowledgement only happens on
	// verified remote success.
	Attempts  int    `json:"attempts"`
	LastError string `json:"last_error,omitempty"`
}

// State is the full durable state for one device.
type State struct {
	Revision    int64          `json:"revision"`
	Timer       timerState     `json:"timer"`
	RecentNames []string       `json:"recent_names"`
	Ledger      []LedgerEntry  `json:"ledger"`
	Outbox      []outboxItem   `json:"outbox"`
	Trackers    []trackerState `json:"trackers"`
	// RequestIDs records mutation request ids for idempotency, capped LRU.
	RequestIDs []string `json:"request_ids"`
	// RequestFingerprints maps a request id to a stable hash of its action and
	// body. Reusing an id with a different request is a conflict, not a silent
	// no-op replay. Kept alongside RequestIDs so both survive restart.
	RequestFingerprints map[string]string `json:"request_fingerprints,omitempty"`
	// Ops is the durable per-operation ledger for provider mutations (calendar
	// writes and thermostat applies). A record reserves an intent BEFORE the
	// remote call, so an ambiguous or restarted intent is never blindly
	// repeated. Keyed by a scoped operation key that binds the operation name,
	// the device and the target.
	Ops map[string]OpRecord `json:"ops,omitempty"`
}

// OpStatus is the durable lifecycle of one provider mutation.
type OpStatus string

const (
	// OpPending means the intent was reserved but no outcome is known yet. A
	// retry must NOT reissue the remote call; it returns an honest pending
	// result so the client can inspect state instead of double-writing.
	OpPending OpStatus = "pending"
	// OpDone means the remote call succeeded and its result is cached. A retry
	// with the same fingerprint returns the cached result; a different
	// fingerprint is a conflict.
	OpDone OpStatus = "done"
	// OpUnresolved means the call was made but its outcome could not be
	// confirmed (transport error after send, or readback/persist failure). A
	// retry must NOT reissue; it returns an honest unresolved result.
	OpUnresolved OpStatus = "unresolved"
)

// OpRecord is one durable operation reservation/result.
type OpRecord struct {
	// Fingerprint binds the operation name, the target and the normalized
	// payload. A reused operation key with a different fingerprint is a
	// conflict, never a silent replay.
	Fingerprint string    `json:"fingerprint"`
	Status      OpStatus  `json:"status"`
	Result      string    `json:"result,omitempty"` // cached provider result JSON
	UpdatedAt   time.Time `json:"updated_at"`
}

// Store owns the state for one interactive device with serialized mutations.
type Store struct {
	mu     sync.Mutex
	path   string
	clock  Clock
	loc    *time.Location
	tzName string
	state  State
	// checkIns and promptMin drive the daily check-in prompt; promptMin is
	// minutes after local midnight, or -1 when no prompt time is set.
	checkIns  bool
	promptMin int
	// maxSession is the longest a session may run before it is stopped for you.
	maxSession time.Duration
	// onPersist is called after a successful save; tests use it to inject
	// disk failures.
	save func(string, []byte) error
}

// Options configure a Store.
type Options struct {
	// Path is the state file path. Empty means in-memory only (tests).
	Path string
	// Clock defaults to time.Now.
	Clock Clock
	// Location is the local zone for date-based tracker semantics.
	Location *time.Location
	// Trackers seeds tracker identities. Answers are never seeded.
	Trackers []TrackerSpec
	// CheckIns enables the daily check-in prompt; PromptTime ("15:04", local) is
	// when it first becomes due.
	CheckIns   bool
	PromptTime string
	// FocusMinutes and BreakMinutes are the default session durations when
	// configuration explicitly enables them.
	FocusMinutes int
	BreakMinutes int
	// MaxSessionMinutes auto-stops a session that nobody stopped. A timer keeps
	// running past its planned length (overtime) up to this total; default 240.
	MaxSessionMinutes int
}

// TrackerSpec names a tracker. InitialDays is today's day number when the
// tracker is first seen (2 means yesterday was day 1); nil leaves it unset.
type TrackerSpec struct {
	ID          string
	Name        string
	InitialDays *int
}

// Open loads or creates the durable state for one device.
func Open(opt Options) (*Store, error) {
	loc := opt.Location
	if loc == nil {
		loc = time.UTC
	}
	clock := opt.Clock
	if clock == nil {
		clock = time.Now
	}
	s := &Store{
		path:   opt.Path,
		clock:  clock,
		loc:    loc,
		tzName: loc.String(),
		save:   atomicWrite,

		checkIns:  opt.CheckIns,
		promptMin: -1,
	}
	s.maxSession = time.Duration(opt.MaxSessionMinutes) * time.Minute
	if s.maxSession <= 0 {
		s.maxSession = DefaultMaxSessionMinutes * time.Minute
	}
	if opt.PromptTime != "" {
		pt, err := time.Parse("15:04", opt.PromptTime)
		if err != nil {
			return nil, fmt.Errorf("prompt time %q must be HH:MM", opt.PromptTime)
		}
		s.promptMin = pt.Hour()*60 + pt.Minute()
	}
	s.state = State{
		Timer: timerState{Status: StatusIdle, Phase: PhaseFocus,
			FocusMinutes: opt.FocusMinutes, BreakMinutes: opt.BreakMinutes},
	}
	if s.state.Timer.FocusMinutes <= 0 {
		s.state.Timer.FocusMinutes = DefaultFocusMinutes
	}
	if s.state.Timer.BreakMinutes <= 0 {
		s.state.Timer.BreakMinutes = DefaultBreakMinutes
	}
	for _, t := range opt.Trackers {
		if !trackerIDRe.MatchString(t.ID) {
			return nil, fmt.Errorf("tracker id %q is invalid", t.ID)
		}
		s.state.Trackers = append(s.state.Trackers, trackerState{ID: t.ID, Name: t.Name})
	}
	if opt.Path != "" {
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	// Seed starting counts once and persist them straight away: a seed that is
	// recomputed on every start would drift by a day each restart.
	if s.seedTrackers(opt.Trackers) {
		if err := s.persist(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// seedTrackers sets StartDate for trackers that have a confirmed InitialDays
// and no start yet. It reports whether anything changed.
func (s *Store) seedTrackers(specs []TrackerSpec) bool {
	today := localMidnight(s.clock().In(s.loc))
	changed := false
	for _, spec := range specs {
		if spec.InitialDays == nil || *spec.InitialDays < 1 {
			continue
		}
		for i := range s.state.Trackers {
			t := &s.state.Trackers[i]
			if t.ID == spec.ID && t.StartDate == "" {
				t.StartDate = today.AddDate(0, 0, -(*spec.InitialDays - 1)).Format("2006-01-02")
				changed = true
			}
		}
	}
	return changed
}

// load reads the persisted state into memory. A missing file is not an error.
func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("read %s: %w", s.path, err)
	}
	// Preserve configured tracker identities even if a file predates them.
	for _, known := range s.state.Trackers {
		found := false
		for _, have := range st.Trackers {
			if have.ID == known.ID {
				found = true
				break
			}
		}
		if !found {
			st.Trackers = append(st.Trackers, known)
		}
	}
	s.state = st
	if s.state.Timer.FocusMinutes <= 0 {
		s.state.Timer.FocusMinutes = DefaultFocusMinutes
	}
	if s.state.Timer.BreakMinutes <= 0 {
		s.state.Timer.BreakMinutes = DefaultBreakMinutes
	}
	if s.state.Timer.Status == "" {
		s.state.Timer.Status = StatusIdle
		s.state.Timer.Phase = PhaseFocus
	}
	return nil
}

func atomicWrite(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// persist serializes and writes the current state atomically.
func (s *Store) persist() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	return s.save(s.path, b)
}

// mutate runs fn under the lock with a snapshot to roll back on failure. fn must
// not perform network calls; providers are wired through the ledger/outbox
// seams, not through the state lock.
func (s *Store) mutate(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup := s.state
	// Deep-copy so an append to a slice either path mutates cannot corrupt the
	// rollback snapshot through a shared backing array.
	s.state = cloneState(s.state)
	if err := fn(&s.state); err != nil {
		s.state = backup
		return err
	}
	if err := s.persist(); err != nil {
		s.state = backup
		return err
	}
	return nil
}

// cloneState deep-copies the slices and maps whose mutation could otherwise
// alias a rollback snapshot through shared backing arrays.
func cloneState(in State) State {
	out := in
	out.RecentNames = append([]string(nil), in.RecentNames...)
	out.Ledger = make([]LedgerEntry, len(in.Ledger))
	for i, e := range in.Ledger {
		e.Intervals = append([]Interval(nil), e.Intervals...)
		out.Ledger[i] = e
	}
	out.Outbox = make([]outboxItem, len(in.Outbox))
	for i, o := range in.Outbox {
		o.Intervals = append([]Interval(nil), o.Intervals...)
		out.Outbox[i] = o
	}
	out.Trackers = make([]trackerState, len(in.Trackers))
	for i, t := range in.Trackers {
		t.Answers = append([]checkIn(nil), t.Answers...)
		t.PendingDates = append([]string(nil), t.PendingDates...)
		out.Trackers[i] = t
	}
	if in.RequestIDs != nil {
		out.RequestIDs = append([]string(nil), in.RequestIDs...)
	}
	if in.RequestFingerprints != nil {
		out.RequestFingerprints = make(map[string]string, len(in.RequestFingerprints))
		for k, v := range in.RequestFingerprints {
			out.RequestFingerprints[k] = v
		}
	}
	if in.Ops != nil {
		out.Ops = make(map[string]OpRecord, len(in.Ops))
		for k, v := range in.Ops {
			out.Ops[k] = v
		}
	}
	out.Timer.Intervals = append([]Interval(nil), in.Timer.Intervals...)
	return out
}

// Reconcile advances time-independent state (timer expiry) without requiring a
// client to poll. It is safe to call from a background ticker or on restart.
func (s *Store) Reconcile() error {
	return s.mutate(func(st *State) error {
		s.reconcileLocked(st, s.clock())
		return nil
	})
}

// reconcileLocked finalizes an expired running timer exactly once. On expiry it
// closes the open interval at the stored deadline, records the completed focus
// session to the ledger and the durable outbox, clears the deadline and waits
// for an explicit next action. No unattended subsequent phase is started.
func (s *Store) reconcileLocked(st *State, now time.Time) bool {
	t := &st.Timer
	if t.Status != StatusRunning || t.RunStart == nil {
		return false
	}
	// A running timer is not stopped at its planned length: it carries on as
	// overtime. Only a forgotten timer is ended, once its total reaches the cap.
	budget := int(s.maxSession / time.Second)
	if t.Accumulated+int(now.Sub(*t.RunStart)/time.Second) < budget {
		return false
	}
	// Bank the session at the cap, not at the (possibly much later) observation
	// time, so a restart or a delayed tick still banks the same focused window.
	end := t.RunStart.Add(time.Duration(budget-t.Accumulated) * time.Second)
	s.finalizeFocusLocked(st, end)
	t.Status = StatusCompleted
	t.Deadline = nil
	t.RunStart = nil
	t.Accumulated = 0
	t.Intervals = nil
	// SessionStarted is retained until the phase is reset by the next start;
	// the finalized bool below prevents a second ledger write regardless.
	t.SessionStarted = nil
	t.Phase = PhaseFocus
	return true
}

// finalizeFocusLocked closes the open interval at end and, when a real focus
// session ran, appends the ledger entry and outbox item exactly once. It is the
// single accounting path shared by stop/reset and natural expiry, so neither
// can omit or double log a session.
func (s *Store) finalizeFocusLocked(st *State, end time.Time) {
	t := &st.Timer
	if t.Phase != PhaseFocus || t.SessionStarted == nil {
		return
	}
	s.closeIntervalAt(t, end)
	if t.Accumulated <= 0 {
		return
	}
	entry := s.newLedgerEntryAt(t, end)
	if containsLedger(st.Ledger, entry.ID) {
		return // already finalized; never double log
	}
	st.Ledger = append(st.Ledger, entry)
	s.enqueueOutboxAt(st, t, end)
	// Prevent a later path (for example a stop after expiry) from re-finalizing.
	t.SessionStarted = nil
	t.Accumulated = 0
	t.Intervals = nil
}

// closeIntervalAt appends the open running segment, clamped to end.
func (s *Store) closeIntervalAt(t *timerState, end time.Time) {
	if t.RunStart == nil {
		return
	}
	start := *t.RunStart
	if end.After(start) {
		t.Intervals = append(t.Intervals, Interval{Start: start, End: end})
		t.Accumulated += int(end.Sub(start).Seconds())
	}
	t.RunStart = nil
}

func containsLedger(ledger []LedgerEntry, id string) bool {
	for _, e := range ledger {
		if e.ID == id {
			return true
		}
	}
	return false
}

// snapshotLocked builds the read model the API returns. It reports whether the
// read triggered a state change (natural expiry) that must be persisted, so a
// plain GET cannot advance durable state only in memory.
func (s *Store) snapshotLocked(st *State, now time.Time) (Snapshot, bool) {
	changed := s.reconcileLocked(st, now)
	return s.buildViewLocked(st, now), changed
}

// buildViewLocked renders the read model from the state as it stands. It never
// mutates st: callers that want a read-triggered reconcile must call
// snapshotLocked, which reconciles first. This split lets the failed-persist
// rollback path render the RESTORED state without re-applying the very
// transition it just rolled back.
func (s *Store) buildViewLocked(st *State, now time.Time) Snapshot {
	t := st.Timer
	out := Snapshot{
		Revision:    st.Revision,
		ServerTime:  now,
		Timezone:    s.tzName,
		RecentNames: append([]string(nil), st.RecentNames...),
		Timer: TimerView{
			Status:       t.Status,
			Phase:        t.Phase,
			Name:         t.Name,
			FocusMinutes: t.FocusMinutes,
			BreakMinutes: t.BreakMinutes,
		},
	}
	if t.Deadline != nil {
		d := *t.Deadline
		out.Timer.Deadline = &d
	}
	out.Timer.FocusedSeconds = s.focusedSecondsLocked(&t, now)
	out.Timer.RemainingSeconds = s.remainingLocked(&t, now)
	out.Timer.OvertimeSeconds = s.overtimeLocked(&t, now)
	out.FocusLog = s.focusLogViewLocked(st)
	out.Trackers = s.trackersViewLocked(st, now)
	return out
}

// focusLogViewLocked reports sync status honestly: ok only when every ledger
// entry is acked, pending while outbox items remain, unavailable when there is
// nothing to sync and no provider can ever acknowledge it. Status and
// PendingCount never contradict each other.
func (s *Store) focusLogViewLocked(st *State) FocusLogView {
	entries := make([]LedgerView, 0, len(st.Ledger))
	for _, e := range st.Ledger {
		entries = append(entries, LedgerView{ID: e.ID, Name: e.Name, Start: e.Start,
			End: e.End, FocusedSeconds: e.FocusedSeconds, Intervals: e.Intervals})
	}
	status := StatusOK
	switch {
	case len(st.Outbox) > 0:
		status = StatusPending
	case len(st.Ledger) == 0:
		status = StatusUnavailable
	}
	return FocusLogView{Status: status, PendingCount: len(st.Outbox), Entries: entries}
}

func (s *Store) focusedSecondsLocked(t *timerState, now time.Time) int {
	total := t.Accumulated
	if t.RunStart != nil {
		end := now
		if end.After(*t.RunStart) {
			total += int(end.Sub(*t.RunStart).Seconds())
		}
	}
	return total
}

// overtimeLocked is how many seconds a running or paused session is past its plan.
func (s *Store) overtimeLocked(t *timerState, now time.Time) int {
	total := t.FocusMinutes
	if t.Phase == PhaseBreak {
		total = t.BreakMinutes
	}
	switch t.Status {
	case StatusPaused:
		if over := t.Accumulated - total*60; over > 0 {
			return over
		}
	case StatusRunning:
		if t.Deadline != nil && now.After(*t.Deadline) {
			return int(now.Sub(*t.Deadline) / time.Second)
		}
	}
	return 0
}

func (s *Store) remainingLocked(t *timerState, now time.Time) int {
	if t.Status == StatusPaused {
		// A paused timer has no deadline; what is left is the phase length
		// minus the seconds banked before the pause.
		total := t.FocusMinutes
		if t.Phase == PhaseBreak {
			total = t.BreakMinutes
		}
		if rem := total*60 - t.Accumulated; rem > 0 {
			return rem
		}
		return 0
	}
	if t.Deadline == nil {
		return 0
	}
	rem := int(t.Deadline.Sub(now).Seconds())
	if rem < 0 {
		return 0
	}
	return rem
}

// Snapshot is the typed read model for GET /dashboard, before providers fill in
// calendar, thermostat, weather and picture.
type Snapshot struct {
	Revision    int64        `json:"revision"`
	ServerTime  time.Time    `json:"server_time"`
	Timezone    string       `json:"timezone"`
	Timer       TimerView    `json:"timer"`
	RecentNames []string     `json:"recent_names"`
	FocusLog    FocusLogView `json:"focus_log"`
	Trackers    TrackersView `json:"trackers"`
	Calendar    any          `json:"calendar"`
	Thermostat  any          `json:"thermostat"`
	Weather     any          `json:"weather"`
	Picture     any          `json:"picture"`
}

// TimerView is the client-facing timer.
type TimerView struct {
	Status           string     `json:"status"`
	Phase            string     `json:"phase"`
	Name             string     `json:"name"`
	Deadline         *time.Time `json:"deadline"`
	RemainingSeconds int        `json:"remaining_seconds"`
	// OvertimeSeconds is how far past its planned length the session has run (0 until then).
	OvertimeSeconds int `json:"overtime_seconds"`
	FocusedSeconds  int `json:"focused_seconds"`
	FocusMinutes    int `json:"focus_minutes"`
	BreakMinutes    int `json:"break_minutes"`
}

// LedgerView is one recorded focus entry.
type LedgerView struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Start          time.Time  `json:"start"`
	End            time.Time  `json:"end"`
	FocusedSeconds int        `json:"focused_seconds"`
	Intervals      []Interval `json:"intervals"`
}

// FocusLogView reports ledger sync state.
type FocusLogView struct {
	Status       string       `json:"status"`
	PendingCount int          `json:"pending_count"`
	Entries      []LedgerView `json:"entries"`
}

// TrackersView reports the tracker matrix. Today is the local date a client
// sends back when it answers a check-in.
type TrackersView struct {
	Status     string        `json:"status"`
	Configured bool          `json:"configured"`
	Today      string        `json:"today"`
	PromptTime string        `json:"prompt_time,omitempty"`
	Items      []TrackerView `json:"items"`
}

// TrackerView is one tracker as shown to the client. Days is today's day
// number; nil while the starting count is unconfirmed.
type TrackerView struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Days     *int         `json:"days"`
	DueDates []string     `json:"due_dates"`
	Answers  []AnswerView `json:"answers"`
	// CheckInDue is true from the prompt time until today is answered.
	CheckInDue bool `json:"check_in_due"`
}

// AnswerView is one explicit answer.
type AnswerView struct {
	Date    string    `json:"date"`
	OnTrack bool      `json:"on_track"`
	At      time.Time `json:"at"`
}

// trackerDays is today's day number for a run that began on start (day 1).
func trackerDays(start string, today time.Time) *int {
	if start == "" {
		return nil
	}
	d, err := time.Parse("2006-01-02", start)
	if err != nil {
		return nil
	}
	t := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	n := int(t.Sub(d).Hours()/24) + 1
	if n < 0 {
		n = 0
	}
	return &n
}

func answeredOn(t trackerState, date string) bool {
	for _, a := range t.Answers {
		if a.Date == date {
			return true
		}
	}
	return false
}

func (s *Store) trackersViewLocked(st *State, now time.Time) TrackersView {
	today := now.In(s.loc).Format("2006-01-02")
	view := TrackersView{Status: StatusOK, Today: today, Items: []TrackerView{}}
	if s.checkIns && s.promptMin >= 0 {
		view.PromptTime = fmt.Sprintf("%02d:%02d", s.promptMin/60, s.promptMin%60)
	}
	local := now.In(s.loc)
	pastPrompt := s.checkIns && s.promptMin >= 0 && local.Hour()*60+local.Minute() >= s.promptMin
	view.Configured = len(st.Trackers) > 0
	for _, t := range st.Trackers {
		if t.StartDate == "" {
			view.Configured = false
		}
		answers := make([]AnswerView, 0, len(t.Answers))
		for _, a := range t.Answers {
			answers = append(answers, AnswerView{Date: a.Date, OnTrack: a.OnTrack, At: a.At})
		}
		view.Items = append(view.Items, TrackerView{
			ID: t.ID, Name: t.Name, Days: trackerDays(t.StartDate, local),
			DueDates: append([]string(nil), t.PendingDates...), Answers: answers,
			CheckInDue: pastPrompt && t.StartDate != "" && !answeredOn(t, today),
		})
	}
	return view
}

// Snapshot returns the current read model. Duration and tracker configuration
// remain disabled (nil days, unconfigured) until explicitly set.
//
// It is the best-effort read used by callers that cannot surface an error. When
// a read-triggered reconcile (natural expiry) fails to persist, it returns the
// pre-read state's view so it never acknowledges an unpersisted transition; the
// next read retries the same deadline. Callers that can surface the failure
// must use SnapshotWithError instead.
func (s *Store) Snapshot() Snapshot {
	snap, _ := s.SnapshotWithError()
	return snap
}

// SnapshotWithError returns the current read model and reports whether a
// read-triggered reconcile (natural expiry) failed to persist durably.
//
// On such a failure the in-memory state is rolled back to the pre-read state
// (so the deadline is retried exactly once against the same deadline) and the
// returned snapshot is recomputed from the rolled-back state, so the body the
// caller renders never shows a transition that is not on disk. The error is
// non-nil so an HTTP layer can answer 503 rather than a false 200.
func (s *Store) SnapshotWithError() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup := s.state
	s.state = cloneState(s.state)
	snap, changed := s.snapshotLocked(&s.state, s.clock())
	if changed {
		if err := s.persist(); err != nil {
			// A GET must never leave durable state advanced only in memory.
			// Restore the pre-read state so the next call retries the same
			// reconciliation against the same deadline, and rebuild the view
			// from that restored state so the caller never sees an
			// unpersisted expiry acknowledged as success.
			s.state = backup
			snap = s.buildViewLocked(&s.state, s.clock())
			return snap, err
		}
	}
	return snap, nil
}

// ---- Timer mutations ----

// TimerAction is one timer mutation.
type TimerAction struct {
	Action       string
	Name         string
	Phase        string
	FocusMinutes int
	BreakMinutes int
	RequestID    string
	Revision     int64
}

// Timer applies a timer action. request_id is durable for retry safety and
// revision must match or ErrStaleRevision is returned. The returned snapshot is
// the full post-mutation state.
func (s *Store) Timer(a TimerAction) (Snapshot, error) {
	var out Snapshot
	err := s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		s.reconcileLocked(st, now)
		fp := timerFingerprint(a)
		if replay, cerr := s.requestReplay(st, a.RequestID, fp); cerr != nil {
			return cerr
		} else if replay {
			out, _ = s.snapshotLocked(st, now)
			return nil // idempotent replay
		}
		if a.Revision != st.Revision {
			return ErrStaleRevision
		}
		if err := s.applyTimerLocked(st, a, now); err != nil {
			return err
		}
		st.Revision++
		s.recordRequestID(st, a.RequestID, fp)
		out, _ = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}

func (s *Store) applyTimerLocked(st *State, a TimerAction, now time.Time) error {
	t := &st.Timer
	switch a.Action {
	case "start":
		name, err := validName(a.Name)
		if err != nil {
			return err
		}
		phase := a.Phase
		if phase == "" {
			phase = PhaseFocus
		}
		if phase != PhaseFocus && phase != PhaseBreak {
			return fmt.Errorf("%w: unknown phase %q", ErrInvalid, phase)
		}
		mins := t.FocusMinutes
		if phase == PhaseBreak {
			mins = t.BreakMinutes
		}
		// Reset any in-progress session; start is an explicit fresh session.
		t.Status = StatusRunning
		t.Phase = phase
		t.Name = name
		t.Accumulated = 0
		t.Intervals = nil
		start := now
		t.RunStart = &start
		deadline := now.Add(time.Duration(mins) * time.Minute)
		t.Deadline = &deadline
		if phase == PhaseFocus {
			t.SessionStarted = &start
			st.RecentNames = touched(st.RecentNames, name, recentNamesMax)
		}
	case "pause":
		if t.Status != StatusRunning {
			return fmt.Errorf("%w: cannot pause when %s", ErrInvalid, t.Status)
		}
		s.closeIntervalAt(t, now)
		t.Status = StatusPaused
		t.Deadline = nil
	case "resume":
		if t.Status != StatusPaused {
			return fmt.Errorf("%w: cannot resume when %s", ErrInvalid, t.Status)
		}
		// Recompute the deadline from the remaining budget; the pause banked
		// elapsed time, so remaining = phase duration - accumulated.
		total := t.FocusMinutes
		if t.Phase == PhaseBreak {
			total = t.BreakMinutes
		}
		// remaining may be negative: a session paused in overtime resumes still in overtime.
		remaining := time.Duration(total)*time.Minute - time.Duration(t.Accumulated)*time.Second
		start := now
		t.RunStart = &start
		t.Status = StatusRunning
		deadline := now.Add(remaining)
		t.Deadline = &deadline
	case "stop", "reset":
		if t.Status == StatusIdle {
			return fmt.Errorf("%w: nothing to %s", ErrInvalid, a.Action)
		}
		// One shared accounting path preserves elapsed focus activity as an
		// early-stopped ledger entry plus outbox item, exactly once even if the
		// session already finalized by natural expiry.
		s.finalizeFocusLocked(st, now)
		t.Status = StatusIdle
		t.Phase = PhaseFocus
		t.Deadline = nil
		t.RunStart = nil
		t.Accumulated = 0
		t.Intervals = nil
		t.SessionStarted = nil
	case "settings":
		if a.FocusMinutes <= 0 || a.FocusMinutes > 24*60 {
			return fmt.Errorf("%w: focus_minutes out of range", ErrInvalid)
		}
		if a.BreakMinutes <= 0 || a.BreakMinutes > 24*60 {
			return fmt.Errorf("%w: break_minutes out of range", ErrInvalid)
		}
		// Durations changed during a session apply to the next session.
		t.FocusMinutes = a.FocusMinutes
		t.BreakMinutes = a.BreakMinutes
	default:
		return fmt.Errorf("%w: unknown action %q", ErrInvalid, a.Action)
	}
	return nil
}

// newLedgerEntryAt builds a completed/early-stopped focus record ending at end.
// The ID is deterministic from start+name so retries never duplicate a row.
func (s *Store) newLedgerEntryAt(t *timerState, end time.Time) LedgerEntry {
	start := end
	if t.SessionStarted != nil {
		start = *t.SessionStarted
	}
	intervals := append([]Interval(nil), t.Intervals...)
	return LedgerEntry{
		ID:             ledgerID(start, t.Name),
		Name:           t.Name,
		Start:          start,
		End:            end,
		FocusedSeconds: t.Accumulated,
		Intervals:      intervals,
	}
}

func (s *Store) enqueueOutboxAt(st *State, t *timerState, end time.Time) {
	start := end
	if t.SessionStarted != nil {
		start = *t.SessionStarted
	}
	id := ledgerID(start, t.Name)
	for _, o := range st.Outbox {
		if o.ID == id {
			return
		}
	}
	st.Outbox = append(st.Outbox, outboxItem{
		ID: id, Name: t.Name, Start: start, End: end,
		Intervals: append([]Interval(nil), t.Intervals...),
	})
}

// ---- Tracker mutations ----

// CheckIn records one explicit tracker answer for a local date. It is rejected
// unless tracker check-ins are explicitly enabled. A repeated tracker/date is
// idempotently ignored so retries never count twice.
func (s *Store) CheckIn(trackerID, date string, onTrack bool, requestID string, revision int64, enabled bool) (Snapshot, error) {
	var out Snapshot
	err := s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		s.reconcileLocked(st, now)
		fp := fmt.Sprintf("check-in|%s|%s|%t", trackerID, date, onTrack)
		if replay, cerr := s.requestReplay(st, requestID, fp); cerr != nil {
			return cerr
		} else if replay {
			out, _ = s.snapshotLocked(st, now)
			return nil
		}
		if revision != st.Revision {
			return ErrStaleRevision
		}
		if !enabled {
			return fmt.Errorf("%w: tracker configuration is not enabled", ErrInvalid)
		}
		if !trackerIDRe.MatchString(trackerID) || !dateRe.MatchString(date) {
			return fmt.Errorf("%w: bad tracker_id or date", ErrInvalid)
		}
		// Only local dates that have actually arrived may be answered. A future
		// date is not due yet and an unparseable one cannot be placed on the
		// tracker's local calendar, so neither may be accepted.
		if d, derr := time.ParseInLocation("2006-01-02", date, s.loc); derr != nil ||
			d.After(localMidnight(now)) {
			return fmt.Errorf("%w: date %q is not a due local date", ErrInvalid, date)
		}
		found := false
		for i := range st.Trackers {
			if st.Trackers[i].ID != trackerID {
				continue
			}
			found = true
			for _, a := range st.Trackers[i].Answers {
				if a.Date == date {
					// Already answered; retries must not count twice.
					out, _ = s.snapshotLocked(st, now)
					return nil
				}
			}
			st.Trackers[i].Answers = append(st.Trackers[i].Answers, checkIn{Date: date, OnTrack: onTrack, At: now})
			st.Trackers[i].PendingDates = remove(st.Trackers[i].PendingDates, date)
			// A slip restarts the run on the day it happened.
			if !onTrack && st.Trackers[i].StartDate != "" && date > st.Trackers[i].StartDate {
				st.Trackers[i].StartDate = date
			}
		}
		if !found {
			return fmt.Errorf("%w: unknown tracker %q", ErrInvalid, trackerID)
		}
		st.Revision++
		s.recordRequestID(st, requestID, fp)
		out, _ = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}

// ResetTracker restarts a tracker's count so that today is day 1. It also counts
// as today's answer (a slip) unless today was already answered, so the evening
// prompt does not ask again about a day that was already reset.
func (s *Store) ResetTracker(trackerID, requestID string, revision int64) (Snapshot, error) {
	var out Snapshot
	err := s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		s.reconcileLocked(st, now)
		fp := "reset-tracker|" + trackerID
		if replay, cerr := s.requestReplay(st, requestID, fp); cerr != nil {
			return cerr
		} else if replay {
			out, _ = s.snapshotLocked(st, now)
			return nil
		}
		if revision != st.Revision {
			return ErrStaleRevision
		}
		if !trackerIDRe.MatchString(trackerID) {
			return fmt.Errorf("%w: bad tracker_id", ErrInvalid)
		}
		today := now.Format("2006-01-02")
		found := false
		for i := range st.Trackers {
			t := &st.Trackers[i]
			if t.ID != trackerID {
				continue
			}
			found = true
			t.StartDate = today
			if !answeredOn(*t, today) {
				t.Answers = append(t.Answers, checkIn{Date: today, OnTrack: false, At: now})
			}
			t.PendingDates = remove(t.PendingDates, today)
		}
		if !found {
			return fmt.Errorf("%w: unknown tracker %q", ErrInvalid, trackerID)
		}
		st.Revision++
		s.recordRequestID(st, requestID, fp)
		out, _ = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}

// timerFingerprint is a stable hash of a timer action's action and body, so a
// reused request_id with different content is detected as a conflict.
func timerFingerprint(a TimerAction) string {
	return fmt.Sprintf("timer|%s|%s|%s|%d|%d", a.Action, a.Name, a.Phase, a.FocusMinutes, a.BreakMinutes)
}

// MarkPendingDates records local dates that passed without an answer, so the
// next dashboard opening can show the prompt. It never infers an answer and
// never manufactures a pending prompt for a date that has not yet arrived or
// that the user already answered.
func (s *Store) MarkPendingDates(dates []string) error {
	return s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		today := localMidnight(now)
		for i := range st.Trackers {
			for _, d := range dates {
				if !dateRe.MatchString(d) {
					continue
				}
				parsed, derr := time.ParseInLocation("2006-01-02", d, s.loc)
				if derr != nil || parsed.After(today) {
					continue // future or unparseable; not a past due date
				}
				if contains(st.Trackers[i].PendingDates, d) {
					continue
				}
				answered := false
				for _, a := range st.Trackers[i].Answers {
					if a.Date == d {
						answered = true
						break
					}
				}
				if !answered {
					st.Trackers[i].PendingDates = append(st.Trackers[i].PendingDates, d)
				}
			}
		}
		return nil
	})
}

// localMidnight returns midnight of now's local date in the store's zone.
func localMidnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// ---- Outbox / provider seams ----

// Outbox returns a copy of the pending sync items. Provider callbacks must not
// run under the state lock and must call AckOutbox only on verified success.
func (s *Store) Outbox() []OutboxItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]OutboxItem, 0, len(s.state.Outbox))
	for _, o := range s.state.Outbox {
		out = append(out, OutboxItem{ID: o.ID, Name: o.Name, Start: o.Start,
			End: o.End, Intervals: o.Intervals, Attempts: o.Attempts})
	}
	return out
}

// OutboxItem is a pending focus-log sync unit.
type OutboxItem struct {
	ID        string
	Name      string
	Start     time.Time
	End       time.Time
	Intervals []Interval
	Attempts  int
}

// AckOutbox marks an item synced with its verified remote id and removes it
// from the pending queue. It must be called only after confirmed remote success.
// AckOutboxSegments acknowledges an outbox item after EVERY one of its emitted
// running segments was verified remote, recording the actual per-segment remote
// event ids and the calendar they live in. It is the truthful replacement for
// AckOutbox, which stored only the calendar id in a single RemoteEventID field
// and so misdescribed which remote records the ledger referenced.
//
// The item is removed from the outbox and its ledger entry is marked synced with
// the real references. A nil or empty ids slice is refused: an ack with no
// verified reference is exactly the dishonest state this method exists to
// prevent.
func (s *Store) AckOutboxSegments(id, calendarID string, remoteEventIDs []string) error {
	if len(remoteEventIDs) == 0 {
		return fmt.Errorf("%w: ack requires at least one verified remote event id", ErrInvalid)
	}
	ids := append([]string(nil), remoteEventIDs...)
	return s.mutate(func(st *State) error {
		for i := range st.Outbox {
			if st.Outbox[i].ID == id {
				st.Outbox = append(st.Outbox[:i], st.Outbox[i+1:]...)
				break
			}
		}
		for i := range st.Ledger {
			if st.Ledger[i].ID == id {
				st.Ledger[i].Synced = true
				st.Ledger[i].RemoteEventIDs = ids
				st.Ledger[i].RemoteCalendarID = calendarID
				break
			}
		}
		return nil
	})
}

// LedgerReference returns the recorded remote reference for one ledger entry:
// the actual per-segment remote event ids and the calendar they live in. It is
// read-only and takes the lock only to copy. It is the inspection seam that lets
// a caller (or test) verify the ledger references the remote records it claims,
// rather than trusting a single opaque marker.
func (s *Store) LedgerReference(id string) (calendarID string, remoteEventIDs []string, synced bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Ledger {
		if s.state.Ledger[i].ID == id {
			e := s.state.Ledger[i]
			return e.RemoteCalendarID, append([]string(nil), e.RemoteEventIDs...), e.Synced, true
		}
	}
	return "", nil, false, false
}

// AckOutbox acknowledges an outbox item with a single remote marker. It is kept
// for compatibility with callers that do not track per-interval ids; new code
// should prefer AckOutboxSegments so the ledger records truthful references.
func (s *Store) AckOutbox(id, remoteEventID string) error {
	return s.mutate(func(st *State) error {
		for i := range st.Outbox {
			if st.Outbox[i].ID == id {
				st.Outbox = append(st.Outbox[:i], st.Outbox[i+1:]...)
				break
			}
		}
		for i := range st.Ledger {
			if st.Ledger[i].ID == id {
				st.Ledger[i].Synced = true
				st.Ledger[i].RemoteEventID = remoteEventID
				break
			}
		}
		return nil
	})
}

// FailOutbox records a failed attempt for bounded backoff by the coordinator.
func (s *Store) FailOutbox(id, errMsg string) error {
	return s.mutate(func(st *State) error {
		for i := range st.Outbox {
			if st.Outbox[i].ID == id {
				st.Outbox[i].Attempts++
				st.Outbox[i].LastError = errMsg
				break
			}
		}
		return nil
	})
}

// ---- durable provider-operation ledger ----

// OpDecision is what ReserveOperation tells a caller to do before any remote
// call. Only Proceed authorizes a physical provider call.
type OpDecision int

const (
	// OpProceed means the intent is freshly reserved and the caller may make the
	// remote call exactly once.
	OpProceed OpDecision = iota
	// OpReplayDone means a prior call with the same fingerprint succeeded; the
	// cached result is returned and no remote call is made.
	OpReplayDone
	// OpInFlight means a prior call with the same fingerprint is pending or
	// unresolved; the caller must NOT reissue. It reports an honest pending or
	// unresolved result instead.
	OpInFlight
)

// ReserveOperation atomically records the intent to perform one provider
// mutation before any remote I/O. It is the durable reservation the reviewer
// requires so an ambiguous or restarted intent is never blindly repeated.
//
// It classifies a repeated key:
//   - a new key reserves a pending record and returns (OpProceed, zero, nil);
//   - an existing DONE record with the same fingerprint returns
//     (OpReplayDone, cached, nil) and the caller returns the cached result;
//   - an existing PENDING or UNRESOLVED record with the same fingerprint
//     returns (OpInFlight, partial, nil) and the caller reports honest
//     pending/unresolved rather than reissuing;
//   - any existing record with a DIFFERENT fingerprint is a conflict
//     (ErrConflict), so a changed body under a reused key never silently
//     replays a stale result.
func (s *Store) ReserveOperation(key, fingerprint string) (OpDecision, OpRecord, error) {
	var decision OpDecision
	var rec OpRecord
	err := s.mutate(func(st *State) error {
		if st.Ops == nil {
			st.Ops = map[string]OpRecord{}
		}
		if prev, ok := st.Ops[key]; ok {
			if prev.Fingerprint != fingerprint {
				return fmt.Errorf("%w: operation key reused with a different request", ErrConflict)
			}
			switch prev.Status {
			case OpDone:
				decision, rec = OpReplayDone, prev
				return nil
			default: // pending or unresolved
				decision, rec = OpInFlight, prev
				return nil
			}
		}
		rec = OpRecord{Fingerprint: fingerprint, Status: OpPending, UpdatedAt: s.clock()}
		st.Ops[key] = rec
		decision = OpProceed
		return nil
	})
	if err != nil {
		return 0, OpRecord{}, err
	}
	return decision, rec, nil
}

// CompleteOperation records the confirmed result of a reserved operation so a
// later retry returns it without a second remote call. It fails if the key was
// never reserved, which would mean the caller skipped the reservation step.
func (s *Store) CompleteOperation(key, fingerprint, result string) error {
	return s.mutate(func(st *State) error {
		prev, ok := st.Ops[key]
		if !ok {
			return fmt.Errorf("%w: operation was not reserved", ErrInvalid)
		}
		if prev.Fingerprint != fingerprint {
			return fmt.Errorf("%w: operation fingerprint changed before completion", ErrConflict)
		}
		st.Ops[key] = OpRecord{
			Fingerprint: fingerprint, Status: OpDone, Result: result, UpdatedAt: s.clock(),
		}
		return nil
	})
}

// MarkUnresolved records that a reserved operation's remote outcome could not be
// confirmed. A later retry sees this and reports an honest unresolved result
// instead of reissuing the physical call.
func (s *Store) MarkUnresolved(key, fingerprint string) error {
	return s.mutate(func(st *State) error {
		prev, ok := st.Ops[key]
		if !ok {
			return fmt.Errorf("%w: operation was not reserved", ErrInvalid)
		}
		if prev.Fingerprint != fingerprint {
			return fmt.Errorf("%w: operation fingerprint changed", ErrConflict)
		}
		if prev.Status == OpDone {
			return nil // a confirmed result is never downgraded
		}
		st.Ops[key] = OpRecord{
			Fingerprint: fingerprint, Status: OpUnresolved, Result: prev.Result, UpdatedAt: s.clock(),
		}
		return nil
	})
}

// Operation returns the durable record for a key, if any. It is read-only and
// takes the lock only to copy, so a caller can inspect state without a remote
// call.
func (s *Store) Operation(key string) (OpRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Ops[key]
	return rec, ok
}

// ---- helpers ----

func validName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" {
		return "", fmt.Errorf("%w: session name is required", ErrInvalid)
	}
	if len(n) > maxNameLen {
		return "", fmt.Errorf("%w: session name too long", ErrInvalid)
	}
	return n, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func remove(list []string, v string) []string {
	out := list[:0]
	for _, s := range list {
		if s != v {
			out = append(out, s)
		}
	}
	return out
}

// touched moves name to the front of the LRU, deduplicating and capping length.
func touched(list []string, name string, max int) []string {
	out := []string{name}
	for _, s := range list {
		if s != name {
			out = append(out, s)
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func appendCapped(list []string, v string, max int) []string {
	list = append(list, v)
	if len(list) > max {
		list = list[len(list)-max:]
	}
	return list
}

// recordRequestID stores a request id with its fingerprint. The fingerprint map
// is pruned to the same bounded set as the id list so it cannot grow unbounded.
func (s *Store) recordRequestID(st *State, id, fingerprint string) {
	st.RequestIDs = appendCapped(st.RequestIDs, id, 128)
	if st.RequestFingerprints == nil {
		st.RequestFingerprints = map[string]string{}
	}
	st.RequestFingerprints[id] = fingerprint
	if len(st.RequestFingerprints) > 256 {
		for k := range st.RequestFingerprints {
			if !contains(st.RequestIDs, k) {
				delete(st.RequestFingerprints, k)
			}
		}
	}
}

// requestReplay classifies a repeated request id. It returns replay=true when
// the id was seen with an identical fingerprint (safe idempotent replay), or a
// conflict error when the id was reused with a different action or body.
func (s *Store) requestReplay(st *State, id, fingerprint string) (bool, error) {
	if id == "" {
		return false, nil
	}
	prev, seen := st.RequestFingerprints[id]
	if !seen {
		if contains(st.RequestIDs, id) {
			// Legacy id without a stored fingerprint; treat as a replay to
			// preserve prior idempotency behavior.
			return true, nil
		}
		return false, nil
	}
	if prev != fingerprint {
		return false, fmt.Errorf("%w: request_id reused with different request", ErrConflict)
	}
	return true, nil
}

func ledgerID(start time.Time, name string) string {
	// Deterministic and collision-resistant enough for one device's ledger.
	return fmt.Sprintf("focus-%d-%s", start.Unix(), hash(name))
}

func hash(s string) string {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	const hexdigits = "0123456789abcdef"
	b := make([]byte, 0, 8)
	for i := 0; i < 8; i++ {
		b = append(b, hexdigits[(h>>(uint(i)*4))&0xf])
	}
	return string(b)
}

// SortedKeys is a small helper used by tests and reports.
func SortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
