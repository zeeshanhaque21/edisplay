package dashboard

import (
	"fmt"
	"time"
)

// FocusEdit is the editable part of a finished focus slice.
type FocusEdit struct {
	Name  string
	Start time.Time
	End   time.Time
}

const minFocusSpan = time.Minute

func hhmm(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04") }

// entrySynced reports whether the slice already exists in Google. Such a slice
// cannot be changed here without leaving the calendar copy behind.
func entrySynced(e LedgerEntry) bool {
	return e.Synced || e.RemoteEventID != "" || len(e.RemoteEventIDs) > 0
}

// validateFocusSpan applies the editing rules: at least a minute, one local day,
// not in the future, and no overlap with another slice or the running session.
func (s *Store) validateFocusSpan(st *State, id string, start, end, now time.Time) error {
	if !end.After(start) || end.Sub(start) < minFocusSpan {
		return fmt.Errorf("%w: a session must be at least 1 minute long", ErrInvalid)
	}
	ls, le := start.In(s.loc), end.In(s.loc)
	if ls.Year() != le.Year() || ls.YearDay() != le.YearDay() {
		return fmt.Errorf("%w: a session must start and end on the same day", ErrInvalid)
	}
	if end.After(now) {
		return fmt.Errorf("%w: a session cannot end in the future", ErrInvalid)
	}
	for _, other := range st.Ledger {
		if other.ID == id {
			continue
		}
		if start.Before(other.End) && other.Start.Before(end) {
			return fmt.Errorf("%w: overlaps %s, %s - %s", ErrInvalid, other.Name, hhmm(other.Start, s.loc), hhmm(other.End, s.loc))
		}
	}
	t := st.Timer
	if (t.Status == StatusRunning || t.Status == StatusPaused) && t.Phase == PhaseFocus && t.SessionStarted != nil {
		if start.Before(now) && t.SessionStarted.Before(end) {
			return fmt.Errorf("%w: overlaps the running session, started %s", ErrInvalid, hhmm(*t.SessionStarted, s.loc))
		}
	}
	return nil
}

func findEntry(st *State, id string) int {
	for i := range st.Ledger {
		if st.Ledger[i].ID == id {
			return i
		}
	}
	return -1
}

// EditFocusEntry renames or retimes one finished slice. Its focus time becomes
// end minus start; pause detail is dropped, so the record matches the timeline.
func (s *Store) EditFocusEntry(id string, e FocusEdit, requestID string, revision int64) (Snapshot, error) {
	var out Snapshot
	err := s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		s.reconcileLocked(st, now)
		name, nerr := validName(e.Name)
		fp := fmt.Sprintf("focus-edit|%s|%s|%s|%s", id, name, e.Start.UTC().Format(time.RFC3339), e.End.UTC().Format(time.RFC3339))
		if replay, cerr := s.requestReplay(st, requestID, fp); cerr != nil {
			return cerr
		} else if replay {
			out, _ = s.snapshotLocked(st, now)
			return nil
		}
		if revision != st.Revision {
			return ErrStaleRevision
		}
		if nerr != nil {
			return nerr
		}
		i := findEntry(st, id)
		if i < 0 {
			return ErrNotFound
		}
		if entrySynced(st.Ledger[i]) {
			return fmt.Errorf("%w: this session is already in Google Calendar; change it there", ErrInvalid)
		}
		if err := s.validateFocusSpan(st, id, e.Start, e.End, now); err != nil {
			return err
		}
		ent := &st.Ledger[i]
		ent.Name = name
		ent.Start, ent.End = e.Start, e.End
		ent.FocusedSeconds = int(e.End.Sub(e.Start) / time.Second)
		ent.Intervals = []Interval{{Start: e.Start, End: e.End}}
		for j := range st.Outbox { // a slice not yet sent follows the edit
			if st.Outbox[j].ID == id {
				st.Outbox[j].Name = name
				st.Outbox[j].Start, st.Outbox[j].End = e.Start, e.End
				st.Outbox[j].Intervals = []Interval{{Start: e.Start, End: e.End}}
			}
		}
		st.Revision++
		s.recordRequestID(st, requestID, fp)
		out, _ = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}

// DeleteFocusEntry removes one finished slice and its pending sync item.
func (s *Store) DeleteFocusEntry(id, requestID string, revision int64) (Snapshot, error) {
	var out Snapshot
	err := s.mutate(func(st *State) error {
		now := s.clock().In(s.loc)
		s.reconcileLocked(st, now)
		fp := "focus-delete|" + id
		if replay, cerr := s.requestReplay(st, requestID, fp); cerr != nil {
			return cerr
		} else if replay {
			out, _ = s.snapshotLocked(st, now)
			return nil
		}
		if revision != st.Revision {
			return ErrStaleRevision
		}
		i := findEntry(st, id)
		if i < 0 {
			return ErrNotFound
		}
		if entrySynced(st.Ledger[i]) {
			return fmt.Errorf("%w: this session is already in Google Calendar; delete it there", ErrInvalid)
		}
		st.Ledger = append(st.Ledger[:i], st.Ledger[i+1:]...)
		kept := st.Outbox[:0]
		for _, o := range st.Outbox {
			if o.ID != id {
				kept = append(kept, o)
			}
		}
		st.Outbox = kept
		st.Revision++
		s.recordRequestID(st, requestID, fp)
		out, _ = s.snapshotLocked(st, now)
		return nil
	})
	return out, err
}
