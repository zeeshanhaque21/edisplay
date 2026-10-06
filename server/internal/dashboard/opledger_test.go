package dashboard

// Durability tests for the provider-operation ledger (F2/F3 support). They
// prove the reservation is written BEFORE any remote call, survives restart, is
// never blindly repeated after an ambiguous failure, and refuses a reused key
// with a changed fingerprint. They inject disk failures through the store's save
// seam (a real filesystem path is used, so a restart is a real reopen).

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestReserveOperationProceedThenReplay proves a fresh key proceeds, a same
// fingerprint replay returns the cached done result, and a different
// fingerprint for the same key is a conflict.
func TestReserveOperationProceedThenReplay(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)

	dec, _, err := s.ReserveOperation("dev\x00op\x00tgt\x00req-1", "fp-A")
	if err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	if dec != OpProceed {
		t.Fatalf("first decision = %v, want Proceed", dec)
	}
	if err := s.CompleteOperation("dev\x00op\x00tgt\x00req-1", "fp-A", `{"ok":true}`); err != nil {
		t.Fatalf("complete: %v", err)
	}
	// Same fingerprint: replay the cached result, no new work.
	dec, rec, err := s.ReserveOperation("dev\x00op\x00tgt\x00req-1", "fp-A")
	if err != nil {
		t.Fatalf("replay reserve: %v", err)
	}
	if dec != OpReplayDone || rec.Status != OpDone || rec.Result != `{"ok":true}` {
		t.Fatalf("replay = %v/%+v, want ReplayDone/done", dec, rec)
	}
	// Different fingerprint: a conflict, never a silent replay.
	if _, _, err := s.ReserveOperation("dev\x00op\x00tgt\x00req-1", "fp-B"); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed-fingerprint reserve err = %v, want ErrConflict", err)
	}
}

// TestReserveOperationPendingNeverRepeats proves that once an intent is reserved
// and left unresolved, a retry with the same fingerprint is reported InFlight
// and authorizes NO new remote call. This is the F3 "ambiguous retry must not
// issue a second write" guarantee at the store layer.
func TestReserveOperationPendingNeverRepeats(t *testing.T) {
	s := newTestStore(t, &fakeClock{t: time.Now()})
	key := "dev\x00thermostat.apply\x00climate\x00th-1"

	dec, _, err := s.ReserveOperation(key, "fp-1")
	if err != nil || dec != OpProceed {
		t.Fatalf("reserve = %v/%v, want Proceed/nil", dec, err)
	}
	// The remote call was made but the outcome is unknown: mark unresolved.
	if err := s.MarkUnresolved(key, "fp-1"); err != nil {
		t.Fatalf("mark unresolved: %v", err)
	}
	// A retry must NOT proceed.
	dec, rec, err := s.ReserveOperation(key, "fp-1")
	if err != nil {
		t.Fatalf("retry reserve: %v", err)
	}
	if dec != OpInFlight || rec.Status != OpUnresolved {
		t.Fatalf("retry = %v/%s, want InFlight/unresolved", dec, rec.Status)
	}
	// A confirmed result is never downgraded.
	if err := s.CompleteOperation(key, "fp-1", `{"done":1}`); err != nil {
		t.Fatalf("complete after unresolved: %v", err)
	}
	if err := s.MarkUnresolved(key, "fp-1"); err != nil {
		t.Fatalf("re-mark: %v", err)
	}
	if rec, _ := s.Operation(key); rec.Status != OpDone {
		t.Fatalf("status = %s, want done (never downgraded)", rec.Status)
	}
}

// TestReserveOperationSurvivesRestart proves a reserved-and-completed operation
// is durable: after reopening the same file, the same fingerprint replays and a
// changed fingerprint conflicts.
func TestReserveOperationSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dashboard.json")
	loc, _ := time.LoadLocation("UTC")
	clk := &fakeClock{t: time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)}
	s, err := Open(Options{Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	key := "dev\x00calendar.create\x00primary\x00cr-1"
	if dec, _, err := s.ReserveOperation(key, "fp-x"); err != nil || dec != OpProceed {
		t.Fatalf("reserve = %v/%v", dec, err)
	}
	if err := s.CompleteOperation(key, "fp-x", `{"id":"evt-1"}`); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// Reopen: a real restart over the same file.
	s2, err := Open(Options{Path: path, Clock: clk.now, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	dec, rec, err := s2.ReserveOperation(key, "fp-x")
	if err != nil || dec != OpReplayDone || rec.Result != `{"id":"evt-1"}` {
		t.Fatalf("post-restart replay = %v/%+v/%v, want ReplayDone cached", dec, rec, err)
	}
	if _, _, err := s2.ReserveOperation(key, "fp-y"); !errors.Is(err, ErrConflict) {
		t.Fatalf("post-restart changed fingerprint err = %v, want ErrConflict", err)
	}
}

// TestReserveOperationDiskFailureBeforeCallNoProceed proves that when the
// reservation cannot be persisted, the caller is told to NOT proceed (an error
// is returned), so no remote call is made without a durable intent. The failed
// reservation is rolled back, so once disk recovers a retry reserves cleanly.
func TestReserveOperationDiskFailureBeforeCallNoProceed(t *testing.T) {
	s := newTestStore(t, &fakeClock{t: time.Now()})
	s.save = func(string, []byte) error { return errors.New("disk full") }

	dec, _, err := s.ReserveOperation("dev\x00op\x00t\x00r1", "fp-1")
	if err == nil {
		t.Fatalf("reserve with a failing disk = %v, want an error (must not proceed)", dec)
	}
	// The failed reservation rolled back: no record survives.
	if _, ok := s.Operation("dev\x00op\x00t\x00r1"); ok {
		t.Fatalf("failed persistence left a durable record; want rollback")
	}
	// Once disk recovers, a retry reserves cleanly and may proceed.
	s.save = atomicWrite
	dec, _, err = s.ReserveOperation("dev\x00op\x00t\x00r1", "fp-1")
	if err != nil {
		t.Fatalf("reserve after recovery: %v", err)
	}
	if dec != OpProceed {
		t.Fatalf("post-recovery reserve = %v, want Proceed", dec)
	}
}

// TestOperationConcurrentSameKey proves concurrent reservations of the same key
// never both proceed: exactly one caller gets Proceed and the other sees the
// reserved intent, so a duplicate never reaches the remote.
func TestOperationConcurrentSameKey(t *testing.T) {
	s := newTestStore(t, &fakeClock{t: time.Now()})
	key := "dev\x00op\x00t\x00race"

	const n = 16
	var wg sync.WaitGroup
	results := make([]OpDecision, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			dec, _, err := s.ReserveOperation(key, "fp-1")
			if err != nil {
				t.Errorf("reserve %d: %v", i, err)
				return
			}
			results[i] = dec
		}(i)
	}
	wg.Wait()

	proceed := 0
	for _, d := range results {
		if d == OpProceed {
			proceed++
		}
	}
	if proceed != 1 {
		t.Fatalf("proceed count = %d, want exactly 1 across %d concurrent reserves", proceed, n)
	}
}

// TestAckOutboxSegmentsRefusesEmpty proves an ack with no verified reference is
// refused, so the ledger can never claim a sync it cannot point at.
func TestAckOutboxSegmentsRefusesEmpty(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC)}
	s := newTestStore(t, clk)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "S", Revision: 0}); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	snap := s.Snapshot()
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("setup: entries = %d, want 1", len(snap.FocusLog.Entries))
	}
	items := s.Outbox()
	if len(items) != 1 {
		t.Fatalf("setup: outbox = %d, want 1", len(items))
	}
	if err := s.AckOutboxSegments(items[0].ID, "primary", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty ack err = %v, want ErrInvalid", err)
	}
	// A real ack with one reference succeeds and records it truthfully.
	if err := s.AckOutboxSegments(items[0].ID, "primary", []string{"evt-1"}); err != nil {
		t.Fatalf("real ack: %v", err)
	}
	calID, ids, synced, ok := s.LedgerReference(items[0].ID)
	if !ok || !synced || calID != "primary" || len(ids) != 1 || ids[0] != "evt-1" {
		t.Fatalf("reference = %q/%v/%v/%v, want primary/[evt-1]/true/true", calID, ids, synced, ok)
	}
}
