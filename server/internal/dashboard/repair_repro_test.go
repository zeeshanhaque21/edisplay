package dashboard

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// TestReproNaturalExpiryLosesLedger is the mandatory red reproduction: a focus
// session that ends by natural expiry must persist a ledger entry and an outbox
// item without any client Stop. Before the repair this yielded entries=0 outbox=0.
func TestReproNaturalExpiryLosesLedger(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)

	if _, err := s.Timer(TimerAction{Action: "start", Name: "Session1", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	// Elapse the whole 25 minute focus window with ZERO client polls.
	clk.add(25 * time.Minute)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("entries=%d outbox=%d after natural expiry, want 1/1",
			len(snap.FocusLog.Entries), len(s.Outbox()))
	}
	if len(s.Outbox()) != 1 {
		t.Fatalf("outbox=%d after natural expiry, want 1", len(s.Outbox()))
	}
	if snap.Timer.Status != StatusCompleted {
		t.Fatalf("status = %s, want completed", snap.Timer.Status)
	}
}

// TestNaturalExpiryBanksAtDeadline proves the banked interval ends at the
// original deadline, not the later observation time, so a delayed tick or a
// restart records the same focused window.
func TestNaturalExpiryBanksAtDeadline(t *testing.T) {
	base := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	s := newTestStore(t, clk)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Deep", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	// Observe a full day later than the deadline.
	clk.t = base.Add(24 * time.Hour)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	e := s.Snapshot().FocusLog.Entries[0]
	if e.FocusedSeconds != 25*60 {
		t.Fatalf("banked = %d, want 1500 (clamped to deadline)", e.FocusedSeconds)
	}
	deadline := base.Add(25 * time.Minute)
	if !e.End.Equal(deadline) {
		t.Fatalf("ledger end = %v, want deadline %v", e.End, deadline)
	}
	if len(e.Intervals) != 1 || !e.Intervals[0].End.Equal(deadline) {
		t.Fatalf("interval not closed at deadline: %+v", e.Intervals)
	}
}

// TestPostExpiryStopDoesNotDoubleLog proves a stop after a natural expiry
// cannot omit or double log the completed session.
func TestPostExpiryStopDoesNotDoubleLog(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Once", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	// A stop after expiry is a harmless no-op: the session already finalized,
	// so the ledger and outbox stay at exactly one entry.
	if _, err := s.Timer(TimerAction{Action: "stop", Revision: 1}); err != nil {
		t.Fatalf("stop after expiry err = %v, want nil no-op", err)
	}
	after := s.Snapshot()
	if len(after.FocusLog.Entries) != 1 || len(s.Outbox()) != 1 {
		t.Fatalf("entries=%d outbox=%d, want 1/1", len(after.FocusLog.Entries), len(s.Outbox()))
	}
	// A second stop on an idle timer is a clear invalid request, not a log.
	if _, err := s.Timer(TimerAction{Action: "stop", Revision: after.Revision}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second stop err = %v, want invalid", err)
	}
	if len(s.Snapshot().FocusLog.Entries) != 1 {
		t.Fatal("second stop double logged")
	}
}

// TestExpiryConvergesAcrossRestart proves a fresh store opened from the same
// file observes the finalized session without any client poll or ticker.
func TestExpiryConvergesAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	clk := &fakeClock{t: base}
	s1, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.Timer(TimerAction{Action: "start", Name: "Restart", Revision: 0}); err != nil {
		t.Fatal(err)
	}

	// Reopen after the deadline with a later clock and no reconcile ticker.
	clk.t = base.Add(40 * time.Minute)
	s2, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	// A plain GET must itself converge and persist the completion.
	got := s2.Snapshot()
	if got.Timer.Status != StatusCompleted || len(got.FocusLog.Entries) != 1 {
		t.Fatalf("post-restart GET status=%s entries=%d, want completed/1",
			got.Timer.Status, len(got.FocusLog.Entries))
	}
	// Reopen a third time to prove the GET-durable path wrote to disk.
	s3, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	if len(s3.Snapshot().FocusLog.Entries) != 1 || len(s3.Outbox()) != 1 {
		t.Fatalf("GET was not durable: entries=%d outbox=%d",
			len(s3.Snapshot().FocusLog.Entries), len(s3.Outbox()))
	}
}

// TestExpiryPersistFailureRollsBack proves a disk write failure during a GET
// rollback leaves no phantom completed state, and the deadline is retried.
func TestExpiryPersistFailureRollsBack(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Fail", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)

	boom := errors.New("disk full")
	s.save = func(string, []byte) error { return boom }
	got := s.Snapshot()
	// The read may report the moment-in-time model, but nothing durable may be
	// left claiming a completed session.
	if len(s.Outbox()) != 0 {
		t.Fatalf("outbox = %d after failed persist, want 0", len(s.Outbox()))
	}

	// Restore the writer and prove the completion still lands exactly once.
	s.save = atomicWrite
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	after := s.Snapshot()
	if len(after.FocusLog.Entries) != 1 || len(s.Outbox()) != 1 {
		t.Fatalf("entries=%d outbox=%d after recovery, want 1/1",
			len(after.FocusLog.Entries), len(s.Outbox()))
	}
	// Do not let the unused read value mask a regression.
	_ = got
}

// TestPauseExcludesIntervalFromBankedFocus proves a paused span contributes no
// focused seconds to the finalized session.
func TestPauseExcludesIntervalFromBankedFocus(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap, err := s.Timer(TimerAction{Action: "start", Name: "Pausey", Revision: 0})
	if err != nil {
		t.Fatal(err)
	}
	clk.add(5 * time.Minute)
	paused, err := s.Timer(TimerAction{Action: "pause", Revision: snap.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if paused.Timer.Status != StatusPaused {
		t.Fatalf("status = %s, want paused", paused.Timer.Status)
	}
	// Long paused span: must not count.
	clk.add(2 * time.Hour)
	resumed, err := s.Timer(TimerAction{Action: "resume", Revision: paused.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Timer.Status != StatusRunning {
		t.Fatalf("status = %s, want running", resumed.Timer.Status)
	}
	// Finish the remaining focus window naturally.
	clk.add(30 * time.Minute)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	entries := s.Snapshot().FocusLog.Entries
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e := entries[0]
	// 5 minutes before the pause plus the 20 minute remaining window; the two
	// hour paused span contributes nothing.
	if e.FocusedSeconds != 25*60 {
		t.Fatalf("banked = %d, want 1500 (paused span excluded)", e.FocusedSeconds)
	}
	if len(e.Intervals) != 2 {
		t.Fatalf("intervals = %d, want 2 (running segments only)", len(e.Intervals))
	}
}

// TestNoUnattendedNextPhase proves expiry does not silently start a break.
func TestNoUnattendedNextPhase(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Solo", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	clk.add(3 * time.Hour)
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	got := s.Snapshot()
	if got.Timer.Status != StatusCompleted || got.Timer.Phase != PhaseFocus {
		t.Fatalf("status=%s phase=%s, want completed/focus (no auto break)",
			got.Timer.Status, got.Timer.Phase)
	}
	if got.Timer.RemainingSeconds != 0 {
		t.Fatalf("remaining = %d, want 0 while awaiting manual start", got.Timer.RemainingSeconds)
	}
}

// TestFocusLogStatusHonesty proves status never contradicts pending_count.
func TestFocusLogStatusHonesty(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if got := s.Snapshot().FocusLog; got.Status != StatusUnavailable || got.PendingCount != 0 {
		t.Fatalf("empty log = %+v, want unavailable/0", got)
	}
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Sync", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	snap := s.Snapshot()
	if snap.FocusLog.Status != StatusPending || snap.FocusLog.PendingCount != 1 {
		t.Fatalf("unsynced log = %+v, want pending/1", snap.FocusLog)
	}
	// Acknowledge the outbox; the status must honestly become ok.
	items := s.Outbox()
	if err := s.AckOutbox(items[0].ID, "remote-1"); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().FocusLog; got.Status != StatusOK || got.PendingCount != 0 {
		t.Fatalf("synced log = %+v, want ok/0", got)
	}
}

// TestRequestIDReuseConflict proves reusing a request_id with a different body
// is rejected, while an exact replay stays safe before and after restart.
func TestRequestIDReuseConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	loc, _ := time.LoadLocation("America/Los_Angeles")
	clk := &fakeClock{t: time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)}
	s, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Timer(TimerAction{Action: "start", Name: "A", RequestID: "req-1", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	// Exact replay with the same body is safe even with a now-stale revision.
	if _, err := s.Timer(TimerAction{Action: "start", Name: "A", RequestID: "req-1", Revision: 0}); err != nil {
		t.Fatalf("exact replay err = %v, want nil", err)
	}
	// Same id, different action/body is a conflict, not a silent no-op.
	if _, err := s.Timer(TimerAction{Action: "stop", RequestID: "req-1", Revision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("reuse err = %v, want conflict", err)
	}
	if _, err := s.Timer(TimerAction{Action: "start", Name: "B", RequestID: "req-1", Revision: 1}); !errors.Is(err, ErrConflict) {
		t.Fatalf("reuse-with-different-name err = %v, want conflict", err)
	}

	// Reopen and prove replay is still safe and reuse still conflicts.
	s2, err := Open(Options{MaxSessionMinutes: 25, Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Timer(TimerAction{Action: "start", Name: "A", RequestID: "req-1", Revision: 0}); err != nil {
		t.Fatalf("post-restart replay err = %v, want nil", err)
	}
	if _, err := s2.Timer(TimerAction{Action: "start", Name: "B", RequestID: "req-1", Revision: 5}); !errors.Is(err, ErrConflict) {
		t.Fatalf("post-restart reuse err = %v, want conflict", err)
	}
}

// TestTrackerRejectsFutureAndUnparseableDates proves only a due local date can
// be answered; a future date or a malformed one is rejected.
func TestTrackerRejectsFutureAndUnparseableDates(t *testing.T) {
	// Clock sits at local midday 2026-01-02 in America/Los_Angeles.
	clk := &fakeClock{t: time.Date(2026, 1, 2, 20, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap := s.Snapshot()
	// Today (local 2026-01-02) is due and accepted.
	if _, err := s.CheckIn("alpha", "2026-01-02", true, "a", snap.Revision, true); err != nil {
		t.Fatalf("due date rejected: %v", err)
	}
	// Yesterday is due and accepted.
	if _, err := s.CheckIn("bravo", "2026-01-01", false, "b", snap.Revision+1, true); err != nil {
		t.Fatalf("past date rejected: %v", err)
	}
	// Tomorrow must be rejected.
	if _, err := s.CheckIn("alpha", "2026-01-03", true, "c", snap.Revision+2, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future date err = %v, want invalid", err)
	}
	// Malformed date must be rejected.
	if _, err := s.CheckIn("alpha", "2026-13-40", true, "d", snap.Revision+2, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad date err = %v, want invalid", err)
	}
}

// TestMarkPendingDatesSkipsFutureAndAnswered proves pending prompts are never
// manufactured for a future date or a date already answered.
func TestMarkPendingDatesSkipsFutureAndAnswered(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 1, 2, 20, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap := s.Snapshot()
	if _, err := s.CheckIn("alpha", "2026-01-01", true, "a", snap.Revision, true); err != nil {
		t.Fatal(err)
	}
	// Future date, an answered past date, and a real due date.
	if err := s.MarkPendingDates([]string{"2026-01-09", "2026-01-01", "2026-01-02"}); err != nil {
		t.Fatal(err)
	}
	snap = s.Snapshot()
	var due []string
	for _, tr := range snap.Trackers.Items {
		if tr.ID == "alpha" {
			due = tr.DueDates
		}
	}
	if contains(due, "2026-01-09") {
		t.Fatalf("future date manufactured as pending: %v", due)
	}
	if contains(due, "2026-01-01") {
		t.Fatalf("answered date manufactured as pending: %v", due)
	}
	if !contains(due, "2026-01-02") {
		t.Fatalf("due date missing from pending: %v", due)
	}
}

// TestTrackerDSTBoundaryUsesContractZone proves local-date boundaries follow
// the configured zone across a DST transition, not the host or UTC.
func TestTrackerDSTBoundaryUsesContractZone(t *testing.T) {
	// 2026-03-08 is the US spring-forward day. 07:30 UTC is 23:30 PST on
	// March 7, so the local date is still March 7 while the UTC date has moved
	// to March 8; a correct local-date check must use the contract zone.
	clk := &fakeClock{t: time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	snap := s.Snapshot()
	// Local date is 2026-03-07, so March 8 is still future and must be rejected.
	if _, err := s.CheckIn("alpha", "2026-03-08", true, "a", snap.Revision, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future local date err = %v, want invalid", err)
	}
	if _, err := s.CheckIn("alpha", "2026-03-07", true, "b", snap.Revision, true); err != nil {
		t.Fatalf("due local date rejected: %v", err)
	}
}
