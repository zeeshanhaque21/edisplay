package dashboard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeClock is a controllable clock.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func newTestStore(t *testing.T, clk *fakeClock) *Store {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{
		Path:     filepath.Join(t.TempDir(), "dashboard.json"),
		Clock:    clk.now,
		Location: loc,
		// The tests written before overtime expect a session to end at its planned
		// 25 minutes; a cap of 25 minutes reproduces that. Overtime has its own tests.
		MaxSessionMinutes: 25,
		Trackers:          []TrackerSpec{{ID: "alpha", Name: "Alpha"}, {ID: "bravo", Name: "Bravo"}, {ID: "charlie", Name: "Charlie"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTimerStartAdvanceExpiry(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)

	snap, err := s.Timer(TimerAction{Action: "start", Name: "Write report"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Timer.Status != StatusRunning || snap.Timer.Name != "Write report" {
		t.Fatalf("unexpected start: %+v", snap.Timer)
	}
	if snap.Timer.RemainingSeconds != 25*60 {
		t.Fatalf("remaining = %d, want 1500", snap.Timer.RemainingSeconds)
	}

	// Advance 10 minutes; focused seconds accumulate without polling.
	clk.add(10 * time.Minute)
	got := s.Snapshot()
	if got.Timer.FocusedSeconds != 600 {
		t.Fatalf("focused = %d, want 600", got.Timer.FocusedSeconds)
	}

	// Expiry stops at the deadline, banks the completed session in the ledger
	// and outbox, and waits for an explicit next action.
	clk.add(20 * time.Minute)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	got = s.Snapshot()
	if got.Timer.Status != StatusCompleted {
		t.Fatalf("status after expiry = %s, want completed", got.Timer.Status)
	}
	if len(got.FocusLog.Entries) != 1 {
		t.Fatalf("ledger entries after expiry = %d, want 1", len(got.FocusLog.Entries))
	}
	if got.FocusLog.Entries[0].FocusedSeconds != 25*60 {
		t.Fatalf("banked focused = %d, want 1500", got.FocusLog.Entries[0].FocusedSeconds)
	}
	if len(s.Outbox()) != 1 {
		t.Fatalf("outbox after expiry = %d, want 1", len(s.Outbox()))
	}
}

func TestPauseStopsAccumulation(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, err := s.Timer(TimerAction{Action: "start", Name: "Deep work", Revision: 0})
	if err != nil {
		t.Fatal(err)
	}
	clk.add(5 * time.Minute)
	if _, err := s.Timer(TimerAction{Action: "pause", Revision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	// Time passing while paused must not accumulate.
	clk.add(30 * time.Minute)
	got := s.Snapshot()
	if got.Timer.FocusedSeconds != 300 {
		t.Fatalf("paused focused = %d, want 300", got.Timer.FocusedSeconds)
	}
	// A paused timer reports what is left, not zero: 25 min minus 5 min banked.
	if got.Timer.RemainingSeconds != 20*60 {
		t.Fatalf("paused remaining = %d, want %d", got.Timer.RemainingSeconds, 20*60)
	}
	// Resume banks the remaining budget.
	if _, err := s.Timer(TimerAction{Action: "resume", Revision: got.Revision}); err != nil {
		t.Fatal(err)
	}
	got = s.Snapshot()
	if got.Timer.RemainingSeconds != 20*60 {
		t.Fatalf("resume remaining = %d, want 1200", got.Timer.RemainingSeconds)
	}
}

func TestEarlyStopRecordsLedgerAndOutbox(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, err := s.Timer(TimerAction{Action: "start", Name: "Early", Revision: 0})
	if err != nil {
		t.Fatal(err)
	}
	clk.add(7 * time.Minute)
	snap, err = s.Timer(TimerAction{Action: "stop", Revision: snap.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("ledger entries = %d, want 1", len(snap.FocusLog.Entries))
	}
	if snap.FocusLog.Entries[0].FocusedSeconds != 420 {
		t.Fatalf("early stop focused = %d, want 420", snap.FocusLog.Entries[0].FocusedSeconds)
	}
	if len(s.Outbox()) != 1 {
		t.Fatalf("outbox = %d, want 1", len(s.Outbox()))
	}
}

func TestPauseExcludedFromIntervals(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, _ := s.Timer(TimerAction{Action: "start", Name: "Intervals", Revision: 0})
	clk.add(3 * time.Minute)
	snap, _ = s.Timer(TimerAction{Action: "pause", Revision: snap.Revision})
	clk.add(10 * time.Minute) // gap must not appear in intervals
	snap, _ = s.Timer(TimerAction{Action: "resume", Revision: snap.Revision})
	clk.add(2 * time.Minute)
	snap, _ = s.Timer(TimerAction{Action: "stop", Revision: snap.Revision})
	e := snap.FocusLog.Entries[0]
	if len(e.Intervals) != 2 {
		t.Fatalf("intervals = %d, want 2 (%+v)", len(e.Intervals), e.Intervals)
	}
	if e.FocusedSeconds != 300 {
		t.Fatalf("focused = %d, want 300", e.FocusedSeconds)
	}
	gap := e.Intervals[1].Start.Sub(e.Intervals[0].End)
	if gap != 10*time.Minute {
		t.Fatalf("gap = %v, want 10m", gap)
	}
}

func TestStaleRevisionRejected(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, _ := s.Timer(TimerAction{Action: "start", Name: "A"})
	_, err := s.Timer(TimerAction{Action: "pause", Revision: snap.Revision - 1})
	if !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("err = %v, want ErrStaleRevision", err)
	}
}

func TestDuplicateRequestIDIdempotent(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	first, err := s.Timer(TimerAction{Action: "start", Name: "Once", RequestID: "req-1"})
	if err != nil {
		t.Fatal(err)
	}
	// Replay with the same request id must not advance the revision.
	second, err := s.Timer(TimerAction{Action: "start", Name: "Once", RequestID: "req-1"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision != first.Revision {
		t.Fatalf("replay advanced revision %d -> %d", first.Revision, second.Revision)
	}
}

func TestRestartRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Persisted"}); err != nil {
		t.Fatal(err)
	}
	clk.add(4 * time.Minute)

	// Reopen: a fresh store must recover the running timer and its ledger.
	s2, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Snapshot()
	if got.Timer.Status != StatusRunning || got.Timer.Name != "Persisted" {
		t.Fatalf("recovered timer = %+v", got.Timer)
	}
	if got.Timer.FocusedSeconds != 240 {
		t.Fatalf("recovered focused = %d, want 240", got.Timer.FocusedSeconds)
	}
	// Recovery must be independent of any client poll: expiry with no reads.
	clk.add(30 * time.Minute)
	if err := s2.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if s2.Snapshot().Timer.Status != StatusCompleted {
		t.Fatal("expired timer should be completed after reconciliation")
	}
}

func TestPersistenceFailureRollsBack(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	boom := errors.New("disk full")
	s.save = func(string, []byte) error { return boom }
	_, err := s.Timer(TimerAction{Action: "start", Name: "Nope"})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want disk failure", err)
	}
	// In-memory state must be rolled back: no acknowledged transition.
	s.save = atomicWrite
	if got := s.Snapshot(); got.Timer.Status != StatusIdle {
		t.Fatalf("status = %s, want idle after rollback", got.Timer.Status)
	}
}

func TestRecentNamesLRU(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	rev := int64(0)
	for i := 0; i < 12; i++ {
		name := string(rune('a' + i))
		snap, err := s.Timer(TimerAction{Action: "start", Name: name, Revision: rev})
		if err != nil {
			t.Fatal(err)
		}
		rev = snap.Revision
	}
	snap := s.Snapshot()
	if len(snap.RecentNames) != 10 {
		t.Fatalf("recent names = %d, want 10", len(snap.RecentNames))
	}
	if snap.RecentNames[0] != "l" {
		t.Fatalf("most recent = %q, want l", snap.RecentNames[0])
	}
	// Reusing an existing name moves it to the front without duplication.
	if _, err := s.Timer(TimerAction{Action: "start", Name: "c", Revision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if snap.RecentNames[0] != "c" {
		t.Fatalf("front = %q, want c", snap.RecentNames[0])
	}
	seen := map[string]int{}
	for _, n := range snap.RecentNames {
		seen[n]++
	}
	if seen["c"] != 1 {
		t.Fatalf("name c appears %d times", seen["c"])
	}
}

func TestBreakSessionDoesNotTouchLRU(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, _ := s.Timer(TimerAction{Action: "start", Name: "Focus A", Revision: 0})
	snap, _ = s.Timer(TimerAction{Action: "stop", Revision: snap.Revision})
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Break", Phase: PhaseBreak, Revision: snap.Revision}); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if len(snap.RecentNames) != 1 || snap.RecentNames[0] != "Focus A" {
		t.Fatalf("break polluted LRU: %v", snap.RecentNames)
	}
}

func TestTrackersSeparateAnswersIdempotent(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap := s.Snapshot()
	if snap.Trackers.Configured {
		t.Fatal("trackers must start unconfigured")
	}
	if len(snap.Trackers.Items) != 3 {
		t.Fatalf("trackers = %d, want 3", len(snap.Trackers.Items))
	}
	for _, it := range snap.Trackers.Items {
		if it.Days != nil {
			t.Fatalf("tracker %s days should be nil until confirmed", it.ID)
		}
	}
	// Disabled by default: check-ins must be rejected.
	_, err := s.CheckIn("alpha", "2026-01-02", true, "r1", snap.Revision, false)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("disabled check-in err = %v, want ErrInvalid", err)
	}
	// Enabled answers are separate per tracker.
	if _, err := s.CheckIn("alpha", "2026-01-02", true, "r2", snap.Revision, true); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	if _, err := s.CheckIn("bravo", "2026-01-02", false, "r3", snap.Revision, true); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	byID := map[string]TrackerView{}
	for _, it := range snap.Trackers.Items {
		byID[it.ID] = it
	}
	if len(byID["alpha"].Answers) != 1 || !byID["alpha"].Answers[0].OnTrack {
		t.Fatalf("alpha answers = %+v", byID["alpha"].Answers)
	}
	if len(byID["bravo"].Answers) != 1 || byID["bravo"].Answers[0].OnTrack {
		t.Fatalf("bravo answers = %+v", byID["bravo"].Answers)
	}
	if len(byID["charlie"].Answers) != 0 {
		t.Fatalf("charlie should be untouched, got %+v", byID["charlie"].Answers)
	}
	// Duplicate tracker/date must not count twice.
	snap = s.Snapshot()
	if _, err := s.CheckIn("alpha", "2026-01-02", false, "r4", snap.Revision, true); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	for _, it := range snap.Trackers.Items {
		if it.ID == "alpha" && len(it.Answers) != 1 {
			t.Fatalf("duplicate answer counted: %d", len(it.Answers))
		}
	}
}

func TestPendingDatesNotInferred(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if err := s.MarkPendingDates([]string{"2026-01-01", "2026-01-02"}); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	for _, it := range snap.Trackers.Items {
		if len(it.DueDates) != 2 {
			t.Fatalf("tracker %s due dates = %v", it.ID, it.DueDates)
		}
		if len(it.Answers) != 0 {
			t.Fatalf("pending must not create answers: %+v", it.Answers)
		}
	}
	// Answering one date clears it from pending for that tracker only.
	snap = s.Snapshot()
	if _, err := s.CheckIn("alpha", "2026-01-01", true, "r1", snap.Revision, true); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	for _, it := range snap.Trackers.Items {
		if it.ID == "alpha" && len(it.DueDates) != 1 {
			t.Fatalf("alpha due dates = %v, want 1", it.DueDates)
		}
		if it.ID == "bravo" && len(it.DueDates) != 2 {
			t.Fatalf("bravo due dates = %v, want 2", it.DueDates)
		}
	}
}

func TestOutboxAckAndFail(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, _ := s.Timer(TimerAction{Action: "start", Name: "Sync", Revision: 0})
	clk.add(5 * time.Minute)
	s.Timer(TimerAction{Action: "stop", Revision: snap.Revision})
	items := s.Outbox()
	if len(items) != 1 {
		t.Fatalf("outbox = %d", len(items))
	}
	if err := s.FailOutbox(items[0].ID, "timeout"); err != nil {
		t.Fatal(err)
	}
	items = s.Outbox()
	if items[0].Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", items[0].Attempts)
	}
	if err := s.AckOutbox(items[0].ID, "evt-123"); err != nil {
		t.Fatal(err)
	}
	if len(s.Outbox()) != 0 {
		t.Fatal("outbox should be empty after ack")
	}
}

func TestOutboxSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s, _ := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: time.UTC})
	snap, _ := s.Timer(TimerAction{Action: "start", Name: "R", Revision: 0})
	clk.add(3 * time.Minute)
	s.Timer(TimerAction{Action: "stop", Revision: snap.Revision})
	s2, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.Outbox()) != 1 {
		t.Fatal("outbox must survive restart until acknowledged")
	}
}

func TestStateFilePermissions(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	s.Timer(TimerAction{Action: "start", Name: "x", Revision: 0})
	fi, err := os.Stat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file perms = %o, want 600", fi.Mode().Perm())
	}
}
