# Interactive Scribe core repair build

Repair build: coder agent, resumed after the independent core review.
Date: 2026-10-06.
Branch: `feat/scribe-core`.
Repair commit: `522b9e5` (on top of `817c269`, `18364f5`, `b48cbc0`).
Repair worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/2/edisplay`.
Reviewed artifact: `817c269` per `docs/research/kindle-dashboard-core-review.md` (preserved verbatim).
Report path: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/docs/research/kindle-dashboard-core-repair-build.md`.

Scope of this report: the core only (`server/internal/dashboard/`, `server/internal/api/`, `server/internal/config/`, `server/internal/device/`, `server/cmd/edisplayd/`, `server/config.example.yaml`).
Not in scope: real calendar/thermostat provider implementations (integration worker) and the Kindle client lane.
No merge, no push, no lease return, no live provider writes.

## Verdict

All reported core findings are repaired with new red-then-green tests.
The durable natural-expiry accounting defect is fixed at the store seam and reproduced end to end over HTTP.
Fresh independent re-review is still required before merge.

## Finding dispositions

### H1 - Natural expiry lost completed sessions (high)

Reproduced first.
`TestReproNaturalExpiryLosesLedger` drove Start, elapsed the full 25 minute focus window with zero client polls, then reconciled.
Pre-fix red evidence: `RED: entries=0 outbox=0 after natural expiry, want 1/1`.

Fix at the store seam: `reconcileLocked` now calls the shared `finalizeFocusLocked`, which closes the open interval at the original deadline, appends the ledger entry and outbox item exactly once (deduplicated by deterministic ledger ID), then clears the session and waits for a manual next start.
`stop`/`reset` route through the same helper, so neither can omit or double log a natural completion.
No unattended subsequent phase is started.

### H2 - Read-path reconcile not persisted (high)

`snapshotLocked` now returns a `changed` flag; `Snapshot()` persists when the read triggered a reconciliation, and restores the pre-read state if the write fails.
`mutate` and `Snapshot` deep-copy state before mutation (`cloneState`) so an append cannot alias a rollback snapshot through a shared backing array.
`TestExpiryPersistFailureRollsBack` proves a failed disk write leaves no phantom completion and the deadline is retried exactly once.
`TestExpiryConvergesAcrossRestart` proves a GET after reopen converges and persists, and a third reopen observes it from disk.

### M1 - Tracker timezone was host-local (medium)

Added `interactive.timezone`, an IANA zone that is required and must resolve when interactive is enabled; `Local` is rejected.
The interactive store uses `Interactive.Loc`; noninteractive server behavior keeps `cfg.Loc` unchanged.
`TestDashboardTimezoneFromConfig` asserts the served `timezone` is `America/Los_Angeles`.
`TestTrackerDSTBoundaryUsesContractZone` proves a local-date boundary follows the contract zone across the US spring-forward day, not UTC or the host.

### M2 - Future and out-of-policy tracker dates accepted (medium)

`CheckIn` now rejects any date that is not a due local date: a future local date and an unparseable date both return `ErrInvalid` (HTTP 400). Only the local date and earlier are accepted.
`TestTrackerRejectsFutureAndUnparseableDates` covers due today, due yesterday, future, and malformed.
No user policy, count, or time is auto-confirmed.

### M3 - focus_log status hardcoded ok (medium)

`focusLogViewLocked` reports status honestly: `unavailable` when the ledger is empty, `pending` while outbox items remain, `ok` only when every entry is acked. `pending_count` always equals the outbox length, so status and count cannot contradict.
`TestFocusLogStatusHonesty` asserts unavailable/0, pending/1, then ok/0 after `AckOutbox`.

### M4 - Shared rate limiter (medium, partially rejected)

The shared per-device **mutation** budget is not a defect: it is 60/min per device, far above real user mutation rates, and a pathological client is exactly what the bucket should throttle regardless of route.
The demonstrated gap was that GET load was unbounded. Added a separate, generous per-device read limiter (600/min) on GET `/api/dashboard`, so polling never consumes the mutation budget and vice versa. No unnecessary extra buckets.
`TestDashboardReadLimiterProtectsPolling` proves 120 realistic polls pass, a mutation still succeeds afterward, and a runaway loop is eventually throttled with 429.

### L1 - request_id reuse with a different body was a silent no-op (low)

State now carries `RequestFingerprints` (id to action/body hash), durable across restart.
`requestReplay` returns a replay only on an identical fingerprint, and `ErrConflict` (HTTP 409) on a reused id with a different action or body. Legacy id-only records still replay safely.
`TestRequestIDReuseConflict` covers exact replay, reuse conflict before and after restart.
`TestTimerRequestIDReuseHTTP` covers HTTP body-change and action-change conflict plus exact replay with a stale revision.

### L3 - MarkPendingDates manufactured future prompts (low)

`MarkPendingDates` now skips future and unparseable dates and never re-prompts an answered date.
`TestMarkPendingDatesSkipsFutureAndAnswered` proves the future date and the answered date are absent from `due_dates` while a real due date is present.

## Red-to-green evidence

Pre-fix red (recorded before any repair):
`TestReproNaturalExpiryLosesLedger` - `RED: entries=0 outbox=0 after natural expiry, want 1/1`.

Post-fix green (all named tests pass):
`TestReproNaturalExpiryLosesLedger`, `TestNaturalExpiryBanksAtDeadline`, `TestPostExpiryStopDoesNotDoubleLog`, `TestExpiryConvergesAcrossRestart`, `TestExpiryPersistFailureRollsBack`, `TestPauseExcludesIntervalFromBankedFocus`, `TestNoUnattendedNextPhase`, `TestFocusLogStatusHonesty`, `TestRequestIDReuseConflict`, `TestTrackerRejectsFutureAndUnparseableDates`, `TestMarkPendingDatesSkipsFutureAndAnswered`, `TestTrackerDSTBoundaryUsesContractZone`, `TestTimerRequestIDReuseHTTP`, `TestDashboardReadLimiterProtectsPolling`, `TestDashboardTimezoneFromConfig`.

Existing named smoke tests still pass:
`TestTimerEndToEndHTTP`, `TestExpiryRecoveryWithoutPolling`, `TestTrackersCheckInPersistsAcrossRestart`, `TestDashboardRequiresAllowlist`, `TestSetupRefusesInteractiveKey`.

Assertions verify real durable counts and segments (ledger entry count, banked `focused_seconds`, interval count and interval end at the deadline), not only timer display state.

## Verification commands

Run from the repair worktree `server/`:

- `rtk proxy go vet ./...` - clean.
- `rtk proxy go test ./...` - all packages pass.
- `rtk proxy go test -race ./internal/dashboard/ ./internal/api/` - pass, no data races.

## Coordinator seam and exact signatures

Provider injection is now explicit; the core never imports the unfinished provider package and never fakes a successful write.

`func (s *Server) SetProviders(cal CalendarProvider, th ThermostatProvider)`
`func (s *Server) DashboardStore(deviceID string) (*dashboard.Store, error)`
`func (s *Server) InteractiveDeviceIDs() []string`

Expanded interfaces in `server/internal/api/dashboard.go`:

```
CalendarProvider:
  Events(ctx) (any, error)
  Event(ctx, calendarID, eventID string) (any, error)
  CreateEvent(ctx, req CalendarWrite) (any, error)
  UpdateEvent(ctx, eventID string, req CalendarWrite) (any, error)
  DeleteEvent(ctx, calendarID, eventID, etag string) error
ThermostatProvider:
  Read(ctx) (any, error)
  Apply(ctx, req ThermostatWrite) (any, error)
```

New provider-facing DTOs (no provider-owned imports):
`CalendarWrite{RequestID, CalendarID, Name, Description, Start, End, AllDay, ETag}`.
`ThermostatWrite{RequestID, Mode, Target, TargetLow, TargetHigh}`.

Store seam for a future outbox reconciler (existing):
`Store.Outbox() []OutboxItem`, `Store.AckOutbox(id, remoteEventID string) error`, `Store.FailOutbox(id, errMsg string) error`.
Provider callbacks must run outside the store mutex and must call `AckOutbox` only on verified remote success.
`ReconcileAll` iterates opened stores on the background ticker; a reconciler can iterate `InteractiveDeviceIDs()` with `DashboardStore`.

## Remaining integration wiring (not done here)

1. Coordinator: implement `CalendarProvider`/`ThermostatProvider` against the integrations branch and inject via `Server.SetProviders`.
2. Coordinator: replace the `providerUnavailable` handlers on the calendar/thermostat routes with live handlers that call the injected providers; unavailable behavior is preserved until then, and allowlist/security is enforced first.
3. Coordinator: wire an outbox reconciler that drains `Store.Outbox()` per device and acks on verified remote success.
4. Coordinator: reconcile `522b9e5` with the integrations and client branches; no merge performed.

## Unresolved blockers

- No git remote is configured; the commit is local only.
- Tracker initial counts, evening prompt time and reset policy remain unconfirmed by the user; trackers stay explicitly disabled until configured.
- Real providers do not exist yet; calendar/thermostat routes return explicit unavailable states.

This report claims the core repair only; it does not claim a merge or whole-product completion.
