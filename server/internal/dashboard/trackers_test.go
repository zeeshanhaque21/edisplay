package dashboard

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

var pacific = func() *time.Location {
	l, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		panic(err)
	}
	return l
}()

func at(day, hour, min int) time.Time { return time.Date(2026, 10, day, hour, min, 0, 0, pacific) }

func openTrackers(t *testing.T, path string, clk *fakeClock) *Store {
	t.Helper()
	two := 2
	s, err := Open(Options{
		Path: path, Clock: clk.now, Location: pacific,
		CheckIns: true, PromptTime: "20:00",
		Trackers: []TrackerSpec{
			{ID: "alpha", Name: "Alpha", InitialDays: &two},
			{ID: "bravo", Name: "Bravo", InitialDays: &two},
			{ID: "charlie", Name: "Charlie", InitialDays: &two},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func days(t *testing.T, snap Snapshot, id string) int {
	t.Helper()
	for _, it := range snap.Trackers.Items {
		if it.ID == id {
			if it.Days == nil {
				t.Fatalf("%s has no day count", id)
			}
			return *it.Days
		}
	}
	t.Fatalf("no tracker %s", id)
	return 0
}

func due(snap Snapshot, id string) bool {
	for _, it := range snap.Trackers.Items {
		if it.ID == id {
			return it.CheckInDue
		}
	}
	return false
}

// Today is day 2 for every tracker, the count rolls over at local midnight, and
// a restart does not move it.
func TestTrackersStartAtConfiguredDayAndAdvanceDaily(t *testing.T) {
	clk := &fakeClock{t: at(7, 9, 0)}
	path := filepath.Join(t.TempDir(), "d.json")
	s := openTrackers(t, path, clk)
	snap := s.Snapshot()
	if !snap.Trackers.Configured {
		t.Fatal("trackers should be configured once starting counts are set")
	}
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		if got := days(t, snap, id); got != 2 {
			t.Fatalf("%s day = %d, want 2", id, got)
		}
	}

	clk.t = at(7, 23, 59)
	if got := days(t, s.Snapshot(), "alpha"); got != 2 {
		t.Fatalf("before midnight day = %d, want 2", got)
	}
	clk.t = at(8, 0, 1)
	if got := days(t, s.Snapshot(), "alpha"); got != 3 {
		t.Fatalf("after midnight day = %d, want 3", got)
	}

	// Reopening on a later day keeps the original start, not a fresh seed.
	clk.t = at(10, 8, 0)
	s2 := openTrackers(t, path, clk)
	if got := days(t, s2.Snapshot(), "alpha"); got != 5 {
		t.Fatalf("after restart day = %d, want 5", got)
	}
}

func TestTrackersAreUnconfiguredWithoutInitialDays(t *testing.T) {
	clk := &fakeClock{t: at(7, 9, 0)}
	s := newTestStore(t, clk) // no InitialDays
	snap := s.Snapshot()
	if snap.Trackers.Configured {
		t.Fatal("must not invent a starting count")
	}
	for _, it := range snap.Trackers.Items {
		if it.Days != nil {
			t.Fatalf("%s has days %d without confirmed config", it.ID, *it.Days)
		}
	}
}

// Resetting makes today day 1 and only that tracker; tomorrow is day 2.
func TestResetTrackerMakesTodayDayOne(t *testing.T) {
	clk := &fakeClock{t: at(7, 15, 0)}
	s := openTrackers(t, "", clk)
	snap := s.Snapshot()
	snap, err := s.ResetTracker("bravo", "r1", snap.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if days(t, snap, "bravo") != 1 || days(t, snap, "alpha") != 2 || days(t, snap, "charlie") != 2 {
		t.Fatalf("reset touched the wrong trackers: %+v", snap.Trackers.Items)
	}
	clk.t = at(8, 7, 0)
	if got := days(t, s.Snapshot(), "bravo"); got != 2 {
		t.Fatalf("next day = %d, want 2", got)
	}
}

func TestResetTrackerIsIdempotentAndChecksRevision(t *testing.T) {
	clk := &fakeClock{t: at(7, 15, 0)}
	s := openTrackers(t, "", clk)
	rev := s.Snapshot().Revision
	if _, err := s.ResetTracker("alpha", "same", rev); err != nil {
		t.Fatal(err)
	}
	// Same request id again (a retry) succeeds without a second reset.
	clk.t = at(8, 7, 0)
	snap, err := s.ResetTracker("alpha", "same", rev)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := days(t, snap, "alpha"); got != 2 {
		t.Fatalf("a retried reset must not restart the count again, day = %d, want 2", got)
	}
	if _, err := s.ResetTracker("alpha", "other", rev); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := s.ResetTracker("nope", "x", s.Snapshot().Revision); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown tracker: %v", err)
	}
}

// The prompt is due from 20:00 until that tracker is answered today.
func TestCheckInDueFromPromptTimeUntilAnswered(t *testing.T) {
	clk := &fakeClock{t: at(7, 19, 59)}
	s := openTrackers(t, "", clk)
	if due(s.Snapshot(), "alpha") {
		t.Fatal("not due before 20:00")
	}
	clk.t = at(7, 20, 0)
	snap := s.Snapshot()
	if !due(snap, "alpha") || !due(snap, "bravo") || !due(snap, "charlie") {
		t.Fatal("all trackers are due at 20:00")
	}
	if snap.Trackers.PromptTime != "20:00" || snap.Trackers.Today != "2026-10-07" {
		t.Fatalf("view: %+v", snap.Trackers)
	}

	snap, err := s.CheckIn("alpha", "2026-10-07", true, "c1", snap.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if due(snap, "alpha") || !due(snap, "bravo") {
		t.Fatal("only the answered tracker stops being due")
	}
	if days(t, snap, "alpha") != 2 {
		t.Fatal("staying on track keeps the count")
	}

	// Tomorrow evening it is due again; tomorrow morning it is not.
	clk.t = at(8, 9, 0)
	if due(s.Snapshot(), "alpha") {
		t.Fatal("not due in the morning")
	}
	clk.t = at(8, 20, 30)
	if !due(s.Snapshot(), "alpha") {
		t.Fatal("due again the next evening")
	}
}

// Slipping at the check-in restarts the run today; so does a manual reset, and
// a reset counts as the answer so the prompt does not ask again.
func TestSlippedCheckInResetsAndResetCountsAsAnswer(t *testing.T) {
	clk := &fakeClock{t: at(7, 20, 5)}
	s := openTrackers(t, "", clk)
	snap, err := s.CheckIn("charlie", "2026-10-07", false, "c1", s.Snapshot().Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if days(t, snap, "charlie") != 1 {
		t.Fatalf("slipped day = %d, want 1", days(t, snap, "charlie"))
	}
	snap, err = s.ResetTracker("bravo", "r1", snap.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if due(snap, "bravo") || due(snap, "charlie") {
		t.Fatal("a reset or slip today is today's answer")
	}
	if !due(snap, "alpha") {
		t.Fatal("untouched tracker is still due")
	}
}

func TestCheckInNeverDueWhenDisabled(t *testing.T) {
	clk := &fakeClock{t: at(7, 21, 0)}
	two := 2
	s, err := Open(Options{Clock: clk.now, Location: pacific,
		Trackers: []TrackerSpec{{ID: "alpha", Name: "Alpha", InitialDays: &two}}})
	if err != nil {
		t.Fatal(err)
	}
	if due(s.Snapshot(), "alpha") {
		t.Fatal("check-ins are off unless enabled")
	}
}
