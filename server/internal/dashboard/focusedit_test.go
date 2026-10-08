package dashboard

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func entryAt(id, name string, sh, sm, eh, em int) LedgerEntry {
	st, en := at(7, sh, sm), at(7, eh, em)
	return LedgerEntry{ID: id, Name: name, Start: st, End: en, FocusedSeconds: int(en.Sub(st).Seconds()),
		Intervals: []Interval{{Start: st, End: en}}}
}

// newEditStore has two slices today (A 09:00-09:30, B 10:00-10:30) and "now" is 15:00.
func newEditStore(t *testing.T) (*Store, *fakeClock) {
	t.Helper()
	clk := &fakeClock{t: at(7, 15, 0)}
	s := newTestStore(t, clk)
	s.state.Ledger = []LedgerEntry{entryAt("a", "Alpha", 9, 0, 9, 30), entryAt("b", "Beta", 10, 0, 10, 30)}
	return s, clk
}

func edit(s *Store, id, name string, sh, sm, eh, em int, req string) error {
	_, err := s.EditFocusEntry(id, FocusEdit{Name: name, Start: at(7, sh, sm), End: at(7, eh, em)}, req, s.state.Revision)
	return err
}

func TestEditFocusEntryRenamesAndRetimes(t *testing.T) {
	s, _ := newEditStore(t)
	rev := s.state.Revision
	snap, err := s.EditFocusEntry("a", FocusEdit{Name: "  Deep work  ", Start: at(7, 9, 5), End: at(7, 9, 40)}, "r1", rev)
	if err != nil {
		t.Fatal(err)
	}
	e := s.state.Ledger[0]
	if e.Name != "Deep work" || !e.Start.Equal(at(7, 9, 5)) || !e.End.Equal(at(7, 9, 40)) {
		t.Fatalf("entry not updated: %+v", e)
	}
	if e.FocusedSeconds != 35*60 || len(e.Intervals) != 1 || !e.Intervals[0].Start.Equal(at(7, 9, 5)) {
		t.Fatalf("focused time must be end minus start with a single interval: %+v", e)
	}
	if e.ID != "a" {
		t.Fatal("an edit must keep the entry id")
	}
	if snap.Revision != rev+1 {
		t.Fatalf("revision %d, want %d", snap.Revision, rev+1)
	}
	got := snap.FocusLog.Entries
	if len(got) != 2 || got[0].Name != "Deep work" || got[0].FocusedSeconds != 35*60 {
		t.Fatalf("snapshot: %+v", got)
	}
}

func TestEditFocusEntryRules(t *testing.T) {
	cases := []struct {
		name           string
		sh, sm, eh, em int
		want           string
	}{
		{"too short", 9, 0, 9, 0, "at least 1 minute"},
		{"end before start", 9, 30, 9, 10, "at least 1 minute"},
		{"overlaps the next slice", 9, 45, 10, 15, "Overlaps Beta, 10:00 - 10:30"},
		{"swallows another slice", 9, 0, 11, 0, "Overlaps Beta, 10:00 - 10:30"},
		{"in the future", 14, 0, 15, 30, "cannot end in the future"},
	}
	for _, c := range cases {
		s, _ := newEditStore(t)
		err := edit(s, "a", "Alpha", c.sh, c.sm, c.eh, c.em, "r-"+c.name)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(c.want)) {
			t.Fatalf("%s: err = %v, want ErrInvalid containing %q", c.name, err, c.want)
		}
		if !s.state.Ledger[0].Start.Equal(at(7, 9, 0)) {
			t.Fatalf("%s: a refused edit must change nothing", c.name)
		}
	}
	// Touching a neighbour is not an overlap.
	s, _ := newEditStore(t)
	if err := edit(s, "a", "Alpha", 9, 35, 10, 0, "touch"); err != nil {
		t.Fatalf("a slice ending exactly when the next starts must be allowed: %v", err)
	}
	// Two days is not one day.
	s, _ = newEditStore(t)
	_, err := s.EditFocusEntry("a", FocusEdit{Name: "Alpha", Start: at(6, 23, 30), End: at(7, 0, 30)}, "midnight", s.state.Revision)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "same day") {
		t.Fatalf("crossing midnight: %v", err)
	}
	// Name rules.
	s, _ = newEditStore(t)
	if _, err := s.EditFocusEntry("a", FocusEdit{Name: "   ", Start: at(7, 9, 0), End: at(7, 9, 30)}, "blank", s.state.Revision); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank name: %v", err)
	}
}

func TestEditFocusEntryAvoidsTheRunningSession(t *testing.T) {
	s, clk := newEditStore(t)
	clk.t = at(7, 14, 0)
	if _, err := s.Timer(TimerAction{Action: "start", Name: "Now", RequestID: "t1", Revision: s.state.Revision}); err != nil {
		t.Fatal(err)
	}
	clk.t = at(7, 14, 10)
	err := edit(s, "a", "Alpha", 13, 50, 14, 5, "clash")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "running session, started 14:00") {
		t.Fatalf("overlap with the running session: %v", err)
	}
	if err := edit(s, "a", "Alpha", 13, 0, 13, 55, "before"); err != nil {
		t.Fatalf("a slice that ends before the running session starts is fine: %v", err)
	}
}

func TestEditAndDeleteRefuseSyncedEntries(t *testing.T) {
	s, _ := newEditStore(t)
	s.state.Ledger[0].Synced = true
	s.state.Ledger[1].RemoteEventIDs = []string{"g1"}
	for _, id := range []string{"a", "b"} {
		if err := edit(s, id, "x", 9, 0, 9, 10, "e-"+id); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Google Calendar") {
			t.Fatalf("edit %s: %v", id, err)
		}
		if _, err := s.DeleteFocusEntry(id, "d-"+id, s.state.Revision); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Google Calendar") {
			t.Fatalf("delete %s: %v", id, err)
		}
	}
	if len(s.state.Ledger) != 2 {
		t.Fatal("synced entries must stay")
	}
}

func TestDeleteFocusEntryRemovesItAndItsPendingSync(t *testing.T) {
	s, _ := newEditStore(t)
	s.state.Outbox = []outboxItem{{ID: "a", Name: "Alpha"}, {ID: "b", Name: "Beta"}}
	snap, err := s.DeleteFocusEntry("a", "del-1", s.state.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.FocusLog.Entries) != 1 || snap.FocusLog.Entries[0].ID != "b" {
		t.Fatalf("ledger after delete: %+v", snap.FocusLog.Entries)
	}
	if ob := s.Outbox(); len(ob) != 1 || ob[0].ID != "b" {
		t.Fatalf("the pending sync item of a deleted slice must go too: %+v", ob)
	}
	// A retry of the same request is answered, not an error; a new request for it is not found.
	if _, err := s.DeleteFocusEntry("a", "del-1", s.state.Revision); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if _, err := s.DeleteFocusEntry("a", "del-2", s.state.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestEditFollowsIntoThePendingSyncItem(t *testing.T) {
	s, _ := newEditStore(t)
	s.state.Outbox = []outboxItem{{ID: "a", Name: "Alpha", Start: at(7, 9, 0), End: at(7, 9, 30)}}
	if err := edit(s, "a", "Renamed", 9, 10, 9, 20, "ob"); err != nil {
		t.Fatal(err)
	}
	ob := s.Outbox()[0]
	if ob.Name != "Renamed" || !ob.Start.Equal(at(7, 9, 10)) || !ob.End.Equal(at(7, 9, 20)) || len(ob.Intervals) != 1 {
		t.Fatalf("outbox item: %+v", ob)
	}
}

func TestFocusEditIsIdempotentAndChecksRevision(t *testing.T) {
	s, _ := newEditStore(t)
	rev := s.state.Revision
	e := FocusEdit{Name: "Alpha 2", Start: at(7, 9, 0), End: at(7, 9, 20)}
	if _, err := s.EditFocusEntry("a", e, "same", rev); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditFocusEntry("a", e, "same", rev); err != nil { // retry with the old revision
		t.Fatalf("replay: %v", err)
	}
	if s.state.Revision != rev+1 {
		t.Fatalf("a retried edit must not advance the revision twice: %d", s.state.Revision)
	}
	e.Name = "Alpha 3"
	if _, err := s.EditFocusEntry("a", e, "same", s.state.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("reusing a request id for a different edit: %v", err)
	}
	if _, err := s.EditFocusEntry("a", e, "fresh", rev); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := s.EditFocusEntry("zzz", e, "nf", s.state.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}

var _ = time.Second
