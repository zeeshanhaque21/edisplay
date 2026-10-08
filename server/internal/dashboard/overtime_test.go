package dashboard

import (
	"testing"
	"time"
)

// openOvertime opens a store with the default 4 hour cap, so a timer runs past its plan.
func openOvertime(t *testing.T, clk *fakeClock, capMinutes int) *Store {
	t.Helper()
	s, err := Open(Options{Clock: clk.now, Location: pacific, MaxSessionMinutes: capMinutes})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func act(t *testing.T, s *Store, action, name, id string) Snapshot {
	t.Helper()
	snap, err := s.Timer(TimerAction{Action: action, Name: name, RequestID: id, Revision: s.state.Revision})
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return snap
}

func TestTimerRunsPastItsPlanAsOvertime(t *testing.T) {
	clk := &fakeClock{t: at(7, 14, 0)}
	s := openOvertime(t, clk, 0)
	act(t, s, "start", "Writing", "s1")

	clk.t = at(7, 14, 20)
	if v := s.Snapshot().Timer; v.Status != StatusRunning || v.RemainingSeconds != 5*60 || v.OvertimeSeconds != 0 {
		t.Fatalf("inside the plan: %+v", v)
	}
	clk.t = at(7, 14, 30) // 5 minutes past the planned 25
	snap := s.Snapshot()
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	v := snap.Timer
	if v.Status != StatusRunning {
		t.Fatalf("the timer must keep running past its plan, status = %s", v.Status)
	}
	if v.RemainingSeconds != 0 || v.OvertimeSeconds != 5*60 {
		t.Fatalf("remaining %d overtime %d, want 0 and 300", v.RemainingSeconds, v.OvertimeSeconds)
	}
	if v.FocusedSeconds != 30*60 {
		t.Fatalf("overtime counts as focus time: %d, want 1800", v.FocusedSeconds)
	}
	if len(snap.FocusLog.Entries) != 0 {
		t.Fatal("nothing is logged until the session is stopped")
	}
}

func TestStoppingInOvertimeLogsTheRealDuration(t *testing.T) {
	clk := &fakeClock{t: at(7, 14, 0)}
	s := openOvertime(t, clk, 0)
	act(t, s, "start", "Writing", "s1")
	clk.t = at(7, 14, 47)
	snap := act(t, s, "stop", "", "x1")
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("entries: %+v", snap.FocusLog.Entries)
	}
	e := snap.FocusLog.Entries[0]
	if e.FocusedSeconds != 47*60 || !e.Start.Equal(at(7, 14, 0)) || !e.End.Equal(at(7, 14, 47)) {
		t.Fatalf("logged %+v, want 14:00-14:47 (47 min)", e)
	}
	if snap.Timer.Status != StatusIdle || snap.Timer.OvertimeSeconds != 0 {
		t.Fatalf("after stop: %+v", snap.Timer)
	}
}

// Pausing in overtime keeps the overtime, and resuming carries on from it.
func TestPauseAndResumeInOvertime(t *testing.T) {
	clk := &fakeClock{t: at(7, 14, 0)}
	s := openOvertime(t, clk, 0)
	act(t, s, "start", "Writing", "s1")
	clk.t = at(7, 14, 27) // 2 minutes over
	if v := act(t, s, "pause", "", "p1").Timer; v.Status != StatusPaused || v.OvertimeSeconds != 2*60 {
		t.Fatalf("paused in overtime: %+v", v)
	}
	clk.t = at(7, 14, 37) // ten minutes paused: not focus time, not more overtime
	if v := s.Snapshot().Timer; v.OvertimeSeconds != 2*60 || v.FocusedSeconds != 27*60 {
		t.Fatalf("a pause must not add overtime: %+v", v)
	}
	if v := act(t, s, "resume", "", "r1").Timer; v.Status != StatusRunning || v.OvertimeSeconds != 2*60 {
		t.Fatalf("resumed in overtime: %+v", v)
	}
	clk.t = at(7, 14, 40) // three more minutes
	v := s.Snapshot().Timer
	if v.OvertimeSeconds != 5*60 || v.FocusedSeconds != 30*60 {
		t.Fatalf("overtime %d focused %d, want 300 and 1800", v.OvertimeSeconds, v.FocusedSeconds)
	}
	snap := act(t, s, "stop", "", "x1")
	if e := snap.FocusLog.Entries[0]; e.FocusedSeconds != 30*60 {
		t.Fatalf("logged %d focus seconds, want 1800 (the ten minute pause excluded)", e.FocusedSeconds)
	}
}

// A break counts up too, and a break is never logged.
func TestBreaksCountUpAndAreNotLogged(t *testing.T) {
	clk := &fakeClock{t: at(7, 14, 0)}
	s := openOvertime(t, clk, 0)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Break", Phase: PhaseBreak, RequestID: "b1", Revision: s.state.Revision}); err != nil {
		t.Fatal(err)
	}
	clk.t = at(7, 14, 20) // planned 5 minutes
	v := s.Snapshot().Timer
	if v.Status != StatusRunning || v.OvertimeSeconds != 15*60 || v.RemainingSeconds != 0 {
		t.Fatalf("a break in overtime: %+v", v)
	}
	snap := act(t, s, "stop", "", "x1")
	if len(snap.FocusLog.Entries) != 0 {
		t.Fatalf("a break must not be logged: %+v", snap.FocusLog.Entries)
	}
}

// A forgotten timer is stopped for you at the cap and logged as exactly the cap.
func TestForgottenTimerStopsAtTheCap(t *testing.T) {
	clk := &fakeClock{t: at(7, 8, 0)}
	s := openOvertime(t, clk, 0) // default 4 hours
	act(t, s, "start", "Left running", "s1")

	clk.t = at(7, 11, 59)
	if s.Snapshot().Timer.Status != StatusRunning {
		t.Fatal("still inside the 4 hours")
	}
	clk.t = at(7, 15, 0) // observed hours late
	if err := s.Reconcile(); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if snap.Timer.Status != StatusCompleted {
		t.Fatalf("status = %s, want completed", snap.Timer.Status)
	}
	if len(snap.FocusLog.Entries) != 1 {
		t.Fatalf("entries: %+v", snap.FocusLog.Entries)
	}
	e := snap.FocusLog.Entries[0]
	if e.FocusedSeconds != 4*3600 || !e.End.Equal(at(7, 12, 0)) {
		t.Fatalf("logged %+v, want exactly 4h ending 12:00", e)
	}
	// Stopping afterwards must not log it twice.
	if _, err := s.Timer(TimerAction{Action: "stop", RequestID: "x1", Revision: s.state.Revision}); err == nil {
		if n := len(s.Snapshot().FocusLog.Entries); n != 1 {
			t.Fatalf("stop after the cap logged a second entry (%d)", n)
		}
	}
}

func TestCapIsConfigurable(t *testing.T) {
	clk := &fakeClock{t: at(7, 9, 0)}
	s := openOvertime(t, clk, 60)
	act(t, s, "start", "Short leash", "s1")
	clk.t = at(7, 9, 59)
	if s.Snapshot().Timer.Status != StatusRunning {
		t.Fatal("inside the cap")
	}
	clk.t = at(7, 10, 5)
	snap := s.Snapshot()
	if snap.Timer.Status != StatusCompleted || snap.FocusLog.Entries[0].FocusedSeconds != 3600 {
		t.Fatalf("with a 60 minute cap: %+v / %+v", snap.Timer, snap.FocusLog.Entries)
	}
}

var _ = time.Second
