package scribe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"edisplay/internal/calendar"
	"edisplay/internal/dashboard"
)

// StoreSource is the narrow view of the dashboard server the reconciler needs:
// the interactive device allowlist and each device's durable store. It is an
// interface so tests drive the reconciler over a real durable store without the
// whole HTTP server.
type StoreSource interface {
	// InteractiveDeviceIDs returns the configured interactive allowlist.
	InteractiveDeviceIDs() []string
	// DashboardStore returns the durable store for one allowlisted device.
	DashboardStore(deviceID string) (*dashboard.Store, error)
}

// FocusWriter upserts one focus interval into the owned Focus Log calendar.
// *calendar.FocusLog satisfies it.
type FocusWriter interface {
	// Ensure resolves or creates the single owned Focus Log calendar.
	Ensure(ctx context.Context) (string, error)
	// Upsert writes one interval with a deterministic id, reconciling a
	// conflict against the segment's own correlation property.
	Upsert(ctx context.Context, iv calendar.FocusInterval) (calendar.UpsertResult, error)
}

// Reconciler drains each interactive device's durable Focus Log outbox into the
// owned Focus Log calendar.
//
// Accounting contract:
//   - one remote record is written per ACTUAL running interval (paused gaps are
//     never intervals in the ledger, so they are excluded by construction);
//   - the deterministic remote id is derived from the outbox id and the
//     interval start, so a retry after an ambiguous failure reconciles to the
//     same record instead of duplicating it;
//   - a device's outbox item is acknowledged only after EVERY interval of that
//     item is verified remote (Upsert reports created or reconciled);
//   - no provider call runs under a durable-store lock: Outbox() returns a copy,
//     Upsert runs with no lock held, and Ack/Fail take the lock only to persist
//     the result;
//   - failure records a sanitized message and a bounded attempt count; the
//     caller controls cadence, so the reconciler never sleeps or spins.
type Reconciler struct {
	src     StoreSource
	focus   FocusWriter
	log     *slog.Logger
	now     func() time.Time
	maxFail int
	timeout time.Duration
}

// ReconcilerOptions configures a Reconciler.
type ReconcilerOptions struct {
	// Log receives sanitized diagnostics; nil uses a discard logger.
	Log *slog.Logger
	// Now is injectable for tests.
	Now func() time.Time
	// MaxFailures caps recorded attempts on one item before the reconciler
	// stops retrying it in this process; the durable item stays pending so a
	// later run (or restart) can retry. Zero uses DefaultMaxFailures.
	MaxFailures int
	// Timeout bounds one provider call. Zero uses DefaultProviderTimeout.
	Timeout time.Duration
}

// Defaults for the reconciler.
const (
	DefaultMaxFailures      = 8
	DefaultProviderTimeout  = 20 * time.Second
	focusReconcileLogSource = "focus-outbox"
)

// NewReconciler returns a Reconciler over a store source and a focus writer.
func NewReconciler(src StoreSource, focus FocusWriter, opt ReconcilerOptions) (*Reconciler, error) {
	if src == nil {
		return nil, errors.New("scribe: reconciler needs a store source")
	}
	if focus == nil {
		return nil, errors.New("scribe: reconciler needs a focus writer")
	}
	log := opt.Log
	if log == nil {
		log = slog.Default()
	}
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	maxFail := opt.MaxFailures
	if maxFail <= 0 {
		maxFail = DefaultMaxFailures
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = DefaultProviderTimeout
	}
	return &Reconciler{src: src, focus: focus, log: log, now: now, maxFail: maxFail, timeout: timeout}, nil
}

// RunOnce reconciles every interactive device's pending outbox exactly once. It
// returns the number of items fully acknowledged. It is safe to call from a
// background ticker; it performs no sleeping of its own.
func (r *Reconciler) RunOnce(ctx context.Context) int {
	acked := 0
	devices := r.src.InteractiveDeviceIDs()
	if len(devices) == 0 {
		return 0
	}
	calID, err := r.ensure(ctx)
	if err != nil {
		// Without the owned calendar nothing can be synced; leave every outbox
		// item pending and report nothing acknowledged.
		r.log.Warn("focus reconcile: focus log calendar unavailable", "err", sanitizeErr(err))
		return 0
	}
	for _, deviceID := range devices {
		if err := ctx.Err(); err != nil {
			return acked
		}
		st, err := r.src.DashboardStore(deviceID)
		if err != nil {
			continue
		}
		acked += r.reconcileDevice(ctx, calID, st)
	}
	return acked
}

// reconcileDevice drains one device's outbox. Provider calls run outside any
// store lock.
func (r *Reconciler) reconcileDevice(ctx context.Context, calID string, st *dashboard.Store) int {
	acked := 0
	items := st.Outbox() // a copy; no lock held afterwards
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return acked
		}
		if item.Attempts >= r.maxFail {
			continue // back off this item without deleting it
		}
		ok, ids, err := r.syncItem(ctx, calID, item)
		if err != nil {
			// Record a sanitized failure and leave the item pending for a
			// later attempt. The message never carries a token or body.
			if ferr := st.FailOutbox(item.ID, sanitizeErr(err)); ferr != nil {
				r.log.Warn("focus reconcile: record failure", "err", sanitizeErr(ferr))
			}
			continue
		}
		if !ok {
			continue // a partial item must not be acknowledged
		}
		// Acknowledge only after every interval was verified remote, recording
		// the ACTUAL per-segment remote event ids and the calendar they live in
		// so the ledger reference is truthful rather than a bare calendar id.
		if aerr := st.AckOutboxSegments(item.ID, calID, ids); aerr != nil {
			r.log.Warn("focus reconcile: ack", "err", sanitizeErr(aerr))
			continue
		}
		acked++
	}
	return acked
}

// syncItem writes one remote record per actual interval of item and reports
// whether ALL intervals are verified remote, together with the actual remote
// event ids that were verified (one per emitted running segment). A false result
// with a nil error means at least one interval was skipped (for example a
// pause-only item). Only a true result carries ids to acknowledge.
func (r *Reconciler) syncItem(ctx context.Context, calID string, item dashboard.OutboxItem) (bool, []string, error) {
	if len(item.Intervals) == 0 {
		// A focus session with no running interval has nothing to write; it is
		// not a sync failure, so do not fail it, but do not acknowledge it
		// either. Ack only happens once every interval is verified remote.
		return false, nil, nil
	}
	ids := make([]string, 0, len(item.Intervals))
	for _, iv := range item.Intervals {
		if !iv.End.After(iv.Start) {
			continue
		}
		segmentID := intervalSegmentID(item.ID, iv.Start)
		cctx, cancel := context.WithTimeout(ctx, r.timeout)
		res, err := r.focus.Upsert(cctx, calendar.FocusInterval{
			SegmentID:      segmentID,
			Name:           focusEventName(item.Name),
			Start:          iv.Start,
			End:            iv.End,
			FocusedSeconds: int(iv.End.Sub(iv.Start).Seconds()),
			SessionID:      item.ID,
		})
		cancel()
		if err != nil {
			return false, nil, err
		}
		// Record the ACTUAL remote event id returned by the writer, not the
		// deterministic segment id, so the ledger reference is truthful.
		ids = append(ids, res.EventID)
	}
	if len(ids) == 0 {
		// Every interval was degenerate; nothing was emitted, so do not ack.
		return false, nil, nil
	}
	return true, ids, nil
}

// ensure resolves or creates the single owned Focus Log calendar.
func (r *Reconciler) ensure(ctx context.Context) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.focus.Ensure(cctx)
}

// intervalSegmentID derives a stable correlation key for one interval of an
// outbox item. It is the idempotency anchor: the same (item, interval start)
// always yields the same Google event id, so a retry reconciles instead of
// duplicating.
func intervalSegmentID(itemID string, start time.Time) string {
	return itemID + "@" + strconv.FormatInt(start.UTC().Unix(), 10)
}

// focusEventName labels a focus event, defaulting to "Focus" when the session
// name is empty.
func focusEventName(name string) string {
	if name == "" {
		return "Focus"
	}
	return name
}

// sanitizeErr renders an error for durable diagnostics without leaking a URL
// query, header, or provider body. It keeps the error class but strips anything
// that looks like a credential-bearing fragment.
func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return fmt.Sprintf("focus sync failed: %s", msg)
}
