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
	DefaultBreakMinutes = 5
	recentNamesMax      = 10
	maxNameLen          = 120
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
	RemoteEventID  string     `json:"remote_event_id,omitempty"`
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
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Answers  []checkIn `json:"answers"`
	// PendingDates are local dates that passed without an explicit answer.
	PendingDates []string `json:"pending_dates"`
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
	Revision    int64        `json:"revision"`
	Timer       timerState   `json:"timer"`
	RecentNames []string     `json:"recent_names"`
	Ledger      []LedgerEntry `json:"ledger"`
	Outbox      []outboxItem `json:"outbox"`
	Trackers    []trackerState `json:"trackers"`
	// RequestIDs records mutation request ids for idempotency, capped LRU.
	RequestIDs []string `json:"request_ids"`
}

// Store owns the state for one interactive device with serialized mutations.
type Store struct {
	mu     sync.Mutex
	path   string
	clock  Clock
	loc    *time.Location
	tzName string
	state  State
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
	// FocusMinutes and BreakMinutes are the default session durations when
	// configuration explicitly enables them.
	FocusMinutes int
	BreakMinutes int
}

// TrackerSpec names a tracker; no initial counts are configured by default.
type TrackerSpec struct {
	ID   string
	Name string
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
	return s, nil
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

// Reconcile advances time-independent state (timer expiry) without requiring a
// client to poll. It is safe to call from a background ticker or on restart.
func (s *Store) Reconcile() error {
	return s.mutate(func(st *State) error {
		s.reconcileLocked(st, s.clock())
		return nil
	})
}

func (s *Store) reconcileLocked(st *State, now time.Time) {
	t := &st.Timer
	if t.Status != StatusRunning || t.Deadline == nil {
		return
	}
	if now.Before(*t.Deadline) {
		return
	}
	// Expiry: close the open interval at the deadline, bank the time, and wait
	// for an explicit next action. No unattended subsequent phase is recorded.
	end := *t.Deadline
	if t.RunStart != nil {
		s.closeInterval(t, end)
	}
	t.Status = StatusCompleted
	t.Deadline = nil
	t.RunStart = nil
}

// closeInterval appends the open running segment, clamped to [RunStart, end].
func (s *Store) closeInterval(t *timerState, end time.Time) {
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

// snapshotLocked builds the read model the API returns.
func (s *Store) snapshotLocked(st *State, now time.Time) Snapshot {
	s.reconcileLocked(st, now)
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
	entries := make([]LedgerView, 0, len(st.Ledger))
	for _, e := range st.Ledger {
		entries = append(entries, LedgerView{ID: e.ID, Name: e.Name, Start: e.Start,
			End: e.End, FocusedSeconds: e.FocusedSeconds, Intervals: e.Intervals})
	}
	out.FocusLog = FocusLogView{Status: StatusOK, PendingCount: len(st.Outbox), Entries: entries}
	out.Trackers = s.trackersViewLocked(st, now)
	return out
}

func (s *Store) focusedSecondsLocked(t *timerState, now time.Time) int {
	total := t.Accumulated
	if t.RunStart != nil {
		end := now
		if t.Deadline != nil && now.After(*t.Deadline) {
			end = *t.Deadline
		}
		if end.After(*t.RunStart) {
			total += int(end.Sub(*t.RunStart).Seconds())
		}
	}
	return total
}

func (s *Store) remainingLocked(t *timerState, now time.Time) int {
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
	Revision       int64          `json:"revision"`
	ServerTime     time.Time      `json:"server_time"`
	Timezone       string         `json:"timezone"`
	Timer          TimerView      `json:"timer"`
	RecentNames    []string       `json:"recent_names"`
	FocusLog       FocusLogView   `json:"focus_log"`
	Trackers       TrackersView   `json:"trackers"`
	Calendar       any            `json:"calendar"`
	Thermostat     any            `json:"thermostat"`
	Weather        any            `json:"weather"`
	Picture        any            `json:"picture"`
}

// TimerView is the client-facing timer.
type TimerView struct {
	Status           string     `json:"status"`
	Phase            string     `json:"phase"`
	Name             string     `json:"name"`
	Deadline         *time.Time `json:"deadline"`
	RemainingSeconds int        `json:"remaining_seconds"`
	FocusedSeconds   int        `json:"focused_seconds"`
	FocusMinutes     int        `json:"focus_minutes"`
	BreakMinutes     int        `json:"break_minutes"`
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

// TrackersView reports the tracker matrix.
type TrackersView struct {
	Status     string        `json:"status"`
	Configured bool          `json:"configured"`
	Items      []TrackerView `json:"items"`
}

// TrackerView is one tracker as shown to the client. Days is the confirmed
// count; nil while configuration is unconfirmed.
type TrackerView struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Days         *int          `json:"days"`
	DueDates     []string      `json:"due_dates"`
	Answers      []AnswerView  `json:"answers"`
}

// AnswerView is one explicit answer.
type AnswerView struct {
	Date    string    `json:"date"`
	OnTrack bool      `json:"on_track"`
	At      time.Time `json:"at"`
}

func (s *Store) trackersViewLocked(st *State, now time.Time) TrackersView {
	view := TrackersView{Status: StatusOK, Configured: false, Items: []TrackerView{}}
	for _, t := range st.Trackers {
		answers := make([]AnswerView, 0, len(t.Answers))
		for _, a := range t.Answers {
			answers = append(answers, AnswerView{Date: a.Date, OnTrack: a.OnTrack, At: a.At})
		}
		view.Items = append(view.Items, TrackerView{
			ID: t.ID, Name: t.Name, Days: nil,
			DueDates: append([]string(nil), t.PendingDates...), Answers: answers,
		})
	}
	return view
}

// Snapshot returns the current read model. Duration and tracker configuration
// remain disabled (nil days, unconfigured) until explicitly set.
func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(&s.state, s.clock())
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
		if a.RequestID != "" && contains(st.RequestIDs, a.RequestID) {
			out = s.snapshotLocked(st, now)
			return nil // idempotent replay
		}
		if a.Revision != st.Revision {
			return ErrStaleRevision
		}
		if err := s.applyTimerLocked(st, a, now); err != nil {
			return err
		}
		st.Revision++
		if a.RequestID != "" {
			st.RequestIDs = appendCapped(st.RequestIDs, a.RequestID, 128)
		}
		out = s.snapshotLocked(st, now)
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
		s.closeInterval(t, now)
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
		remaining := time.Duration(total)*time.Minute - time.Duration(t.Accumulated)*time.Second
		if remaining < time.Second {
			remaining = time.Second
		}
		start := now
		t.RunStart = &start
		t.Status = StatusRunning
		deadline := now.Add(remaining)
		t.Deadline = &deadline
	case "stop", "reset":
		if t.Status == StatusIdle {
			return fmt.Errorf("%w: nothing to %s", ErrInvalid, a.Action)
		}
		s.closeInterval(t, now)
		// Preserve elapsed focus activity as a ledger entry (early stop).
		if t.Phase == PhaseFocus && t.SessionStarted != nil && t.Accumulated > 0 {
			st.Ledger = append(st.Ledger, s.newLedgerEntry(t, now))
			s.enqueueOutbox(st, t, now)
		}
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

// newLedgerEntry builds a completed/early-stopped focus record. The ID is
// deterministic from start+name so retries never duplicate a ledger row.
func (s *Store) newLedgerEntry(t *timerState, now time.Time) LedgerEntry {
	start := now
	if t.SessionStarted != nil {
		start = *t.SessionStarted
	}
	intervals := append([]Interval(nil), t.Intervals...)
	return LedgerEntry{
		ID:             ledgerID(start, t.Name),
		Name:           t.Name,
		Start:          start,
		End:            now,
		FocusedSeconds: t.Accumulated,
		Intervals:      intervals,
	}
}

func (s *Store) enqueueOutbox(st *State, t *timerState, now time.Time) {
	start := now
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
		ID: id, Name: t.Name, Start: start, End: now,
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
		if requestID != "" && contains(st.RequestIDs, requestID) {
			out = s.snapshotLocked(st, now)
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
		found := false
		for i := range st.Trackers {
			if st.Trackers[i].ID != trackerID {
				continue
			}
			found = true
			for _, a := range st.Trackers[i].Answers {
				if a.Date == date {
					// Already answered; retries must not count twice.
					out = s.snapshotLocked(st, now)
					return nil
				}
			}
			st.Trackers[i].Answers = append(st.Trackers[i].Answers, checkIn{Date: date, OnTrack: onTrack, At: now})
			st.Trackers[i].PendingDates = remove(st.Trackers[i].PendingDates, date)
		}
		if !found {
			return fmt.Errorf("%w: unknown tracker %q", ErrInvalid, trackerID)
		}
		st.Revision++
		if requestID != "" {
			st.RequestIDs = appendCapped(st.RequestIDs, requestID, 128)
		}
		out = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}

// MarkPendingDates records local dates that passed without an answer, so the
// next dashboard opening can show the prompt. Never infers an answer.
func (s *Store) MarkPendingDates(dates []string) error {
	return s.mutate(func(st *State) error {
		for i := range st.Trackers {
			for _, d := range dates {
				if !dateRe.MatchString(d) {
					continue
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
