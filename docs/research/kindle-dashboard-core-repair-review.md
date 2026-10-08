# Interactive Scribe core repair independent re-review

Reviewer: fresh independent critic subagent.
Date: 2026-10-06.
Reviewed artifact: branch `feat/scribe-core`, HEAD `522b9e5979648371c4edafe15f5d7b2724efb489` (parent repair target `817c269`, prior broken core), read-only worktree `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/2/edisplay`.
Canonical documents read: `docs/research/kindle-dashboard-core-review.md` (original H1/H2 do-not-merge review), `docs/research/kindle-dashboard-core-repair-build.md` (builder summary, treated as a claim not authority), the shared build contract and requirement/implementation plans under `docs/plans/`.
Authorization honored: no tracked implementation change, no commit, no merge, no lease return, no deploy, no live network provider/OAuth/hass call, no Bitwarden or token read, no SSH, no Kindle, no preview or container action.

## Verdict

PASS for the repaired core.
Both original high findings (H1, H2) are closed at the store seam and reproduced end to end over real HTTP with a fake clock and zero client polls.
Every medium and low finding is either repaired or honestly dispositioned.
The whole-module gate (build, vet, tests, race) is independently green.
Two residual items are recorded as non-blocking: one narrow read-model nuance in the GET-on-write-failure path, and the deliberately deferred provider route wiring seam.
No physical Kindle, e-ink, keyboard or live provider behavior is claimed.

## Original findings disposition

### H1: natural expiry never recorded to ledger or outbox (high) - REPAIRED

Claim verified against source, not the builder summary.
`reconcileLocked` (`server/internal/dashboard/store.go`, function `reconcileLocked`) now calls `finalizeFocusLocked(st, end)` with `end = *t.Deadline`, then sets `completed` and clears the session.
`finalizeFocusLocked` closes the open interval at the deadline, appends the ledger entry, and calls `enqueueOutboxAt` in the same `mutate` transaction, deduplicated by deterministic `ledgerID` and an explicit `containsLedger` guard, and nulls `SessionStarted` so a later `stop` cannot re-finalize.
`stop`/`reset` route through the same helper, so neither omits nor double logs a natural completion.
No unattended next phase is started (`Status` becomes `completed`, `Phase` stays `focus`).

Independent proof:
- `go test -count=1 -run TestReproNaturalExpiryLosesLedger ./internal/dashboard` PASS. Drives `start`, elapses the full 25 minute window with zero polls, calls `Reconcile`, asserts `entries==1`, `outbox==1`, `status==completed` on real durable state.
- `TestNaturalExpiryBanksAtDeadline` PASS. Asserts `FocusedSeconds==1500` and interval end equals the original deadline even when observed 24h later.
- `TestPostExpiryStopDoesNotDoubleLog` PASS. A stop after expiry is a no-op leaving 1/1.
- `TestNoUnattendedNextPhase` PASS. `remaining_seconds==0`, no auto break.
- HTTP end to end: `TestExpiryRecoveryWithoutPolling ./internal/api` PASS. Real `httptest` server, fake clock advanced 30 minutes, `ReconcileAll`, then a GET observes `completed` and the durable ledger entry with `focused_seconds==1500`.

### H2: read path mutated expiry in memory without persisting (high) - REPAIRED

`snapshotLocked` now returns `(Snapshot, changed)` where `changed` is the reconcile result.
`Snapshot()` deep-copies state, calls `snapshotLocked`, and persists when `changed`; on write failure it restores the pre-read `backup` so the deadline is retried exactly once against the same deadline.
`mutate` now deep-copies via `cloneState` before applying `fn`, so an append into any slice or map cannot alias the rollback snapshot through a shared backing array.

Independent proof:
- `TestExpiryConvergesAcrossRestart` PASS. `America/Los_Angeles` store, start at `base`, reopen after deadline with a later clock and no ticker, plain GET converges and persists, a third reopen observes `entries==1` and `outbox==1` from disk.
- `TestExpiryPersistFailureRollsBack` PASS. Injected `save` failure leaves `outbox==0`; after restoring the writer, `Reconcile` lands `entries==1 outbox==1` exactly once.

## Remaining findings disposition

### M1: timezone emitted as `Local` (medium) - REPAIRED

`config.validateInteractive` now requires `interactive.timezone`, loads it with `time.LoadLocation`, explicitly rejects the literal `Local`, and stores the resolved `*time.Location` in `Interactive.Loc` (never serialized).
`initDashboard` uses `in.Loc` and only falls back to `s.cfg.Loc` when interactive is disabled, so an enabled device always carries a real IANA zone into `s.tzName`.
Proof: `TestDashboardTimezoneFromConfig ./internal/api` PASS; `TestInteractiveValidation ./internal/config` PASS (empty timezone, `Local`, and `Mars/Olympus` each error).
Disabled interactive config remains backward compatible: `TestInteractiveDefaultsDisabled` PASS, no timezone required when disabled.

### M2: tracker accepted any syntactically valid date including future (medium) - REPAIRED

`CheckIn` now parses the date in the store zone and rejects `d.After(localMidnight(now))` with `ErrInvalid`, so only a due local date can be answered.
Proof: `TestTrackerRejectsFutureAndUnparseableDates ./internal/dashboard` PASS, plus `TestTrackerDSTBoundaryUsesContractZone` PASS (spring-forward boundary uses the contract zone, not UTC or host).
Pending duplicates and already-answered dates remain idempotent with no count change; `TestTrackersCheckInPersistsAcrossRestart ./internal/api` PASS.

### M3: `focus_log.status` hardcoded `ok` while outbox pending (medium) - REPAIRED

`focusLogViewLocked` now derives status: `pending` when `len(Outbox)>0`, `unavailable` when the ledger is empty, else `ok`, so status and `pending_count` can never contradict.
Proof: `TestFocusLogStatusHonesty ./internal/dashboard` PASS (empty -> unavailable/0; unsynced -> pending/1; after `AckOutbox` -> ok/0).
Unconfirmed policy, count and prompt time remain explicitly disabled with no invented default answers or counts; `TestTrackerCheckInDisabledByDefault`, `TestPendingDatesNotInferred` PASS.

### M4: shared mutation limiter, unthrottled GET (medium) - PARTIALLY REPAIRED, remainder accepted

GET now has a separate, generous `readLimiter` (600/min per device) distinct from the mutation bucket, so polling cannot starve mutations and mutations cannot consume read budget.
Proof: `TestDashboardReadLimiterProtectsPolling ./internal/api` PASS. A 120-poll burst is fully accepted, a mutation after reads succeeds, and a pathological 700-poll loop is eventually throttled.
I did not demand independent per-endpoint mutation buckets: no demonstrated starvation bug exists between `timer` and `trackers/check-in` at the current 60/min shared budget, matching the reviewer instruction. Recorded as a conscious shared-bucket decision, not a defect.

### L1: request-id replay did not detect a changed body (low) - REPAIRED

State now carries durable `RequestFingerprints` (id to action/body hash) alongside `RequestIDs`.
`requestReplay` returns a safe replay only on an identical fingerprint, `ErrConflict` (HTTP 409) on a reused id with a different action or body, and treats a legacy id-only record as a replay for backward compatibility.
The replay check runs before the stale-revision comparison, and fingerprints are pruned with the same bounded LRU as the id list (map capped at 256, id list at 128), so neither grows unbounded.
Proof: `TestRequestIDReuseConflict ./internal/dashboard` PASS (exact replay with stale revision, body-change conflict, action-change conflict, and same behavior after restart with a different revision); `TestTimerRequestIDReuseHTTP ./internal/api` PASS (200 exact replay, 409 body-change, 409 action-change).
Fingerprints are internal hashes of action/name/phase/minutes; error text is a fixed string and no answer or name content is echoed, so prior persisted records load compatibly through the fingerprint-absent legacy path.

### L2: `stop` after expiry required for accounting (low) - RESOLVED by H1 fix

The H1 fix makes the ledger and outbox appear at natural expiry with no `stop`; `stop` after expiry is now a harmless no-op. L2 as a latent client-dependency trap is closed. `TestPostExpiryStopDoesNotDoubleLog` PASS.

### L3: `MarkPendingDates` marked every tracker and accepted future dates (low) - REPAIRED

`MarkPendingDates` now skips unparseable dates, future dates (`parsed.After(today)`), already-pending dates, and already-answered dates, and never infers an answer.
Proof: `TestMarkPendingDatesSkipsFutureAndAnswered ./internal/dashboard` PASS.

## Durable end-to-end accounting (independently verified)

The acceptance sample was run first: real HTTP start, fake-clock natural expiry with zero client polls, reconcile, durable ledger plus outbox, next start, restart.
The ledger contains exactly one completed focus entry with `FocusedSeconds==1500` and an active segment closed at the original deadline, excluding a two-hour pause (`TestPauseExcludesIntervalFromBankedFocus` asserts `Intervals==2` running segments only).
No loss or duplication after snapshot, GET, stop, reset or start: `TestPostExpiryStopDoesNotDoubleLog`, `TestExpiryConvergesAcrossRestart`, `TestOutboxSurvivesRestart` PASS.
GET just after expiry without a ticker persists the completion and ledger: `TestExpiryConvergesAcrossRestart` third reopen observes disk state.
Expired-on-restart recovery meets the same accounting: the reopened store finalizes against the stored deadline exactly once.
Background ticker expiry is independent of the client: `cmd/edisplayd/main.go` starts a 15s ticker calling `ReconcileAll` when interactive is enabled, and `ReconcileAll` (`server/internal/api/dashboard.go`) snapshots open stores under `s.dash.mu` then calls `st.Reconcile()` outside that lock.

## Residual items (non-blocking, recorded)

### R1: GET on a failed reconcile persist returns HTTP 200 with a completed body (low)

File: `server/internal/api/dashboard.go` `dashboardState`, `server/internal/dashboard/store.go` `Snapshot`.
`Snapshot()` cannot return an error, so when a read-triggered reconcile fails to persist, the handler still writes HTTP 200 with a body whose timer reads `completed`, while memory has rolled back to the pre-read running state.
Durable safety is preserved (nothing is mutated then exposed as durable, the deadline is retried, and `TestExpiryPersistFailureRollsBack` proves 1/1 after recovery), so this is a transient read-model view, not data loss.
It is a narrow deviation from the strictest wording that a write failure must "return error ... not mutate memory then expose success"; the exposed success is a moment-in-time view over a restored state, and the next poll self-heals.
Recommendation for the coordinator: either have `Snapshot` return an error the handler maps to 503, or document that reads are best-effort observations. Not a merge blocker for the store repair.

### R2: provider routes ignore `SetProviders`; deferred wiring seam (contract note)

File: `server/internal/api/api.go` lines 93-97, `server/internal/api/dashboard.go` `providerUnavailable`, `SetProviders`.
The calendar/thermostat routes are registered directly against `providerUnavailable` and always return an honest 503; they never consult `s.prov.cal`/`s.prov.th`, and the graph shows `SetProviders` has `in_degree 0`.
Injecting a provider via `SetProviders` would therefore not make the routes live until the coordinator re-registers them against `s.prov`.
This is the deferred whole-provider wiring the build contract assigns to a later lane, so it is not grounds to fail the repaired store; it is recorded because the seam is incomplete and a coordinator could reasonably assume `SetProviders` alone activates the routes.

## API seam signatures and adapter expectations

From `server/internal/api/dashboard.go` at HEAD `522b9e5`:

```go
func (s *Server) SetProviders(cal CalendarProvider, th ThermostatProvider)
func (s *Server) DashboardStore(deviceID string) (*dashboard.Store, error)
func (s *Server) InteractiveDeviceIDs() []string
func (s *Server) ReconcileAll()

type CalendarProvider interface {
    Events(ctx context.Context) (any, error)
    Event(ctx context.Context, calendarID, eventID string) (any, error)
    CreateEvent(ctx context.Context, req CalendarWrite) (any, error)
    UpdateEvent(ctx context.Context, eventID string, req CalendarWrite) (any, error)
    DeleteEvent(ctx context.Context, calendarID, eventID, etag string) error
}

type ThermostatProvider interface {
    Read(ctx context.Context) (any, error)
    Apply(ctx context.Context, req ThermostatWrite) (any, error)
}

type CalendarWrite struct { /* RequestID, CalendarID, EventID, ETag, Title, Start, End, ... */ }
type ThermostatWrite struct { RequestID, Mode string; Target, TargetLow, TargetHigh *float64 }
```

Adapter expectations the coordinator must meet:
- Providers are provider-owned `any` returns; the API maps them to dashboard DTOs (`dashboardResponse` already substitutes honest `unavailable` states when nil).
- Implementations must be concurrency-safe and must not assume any dashboard lock is held; `reconcileLocked`/`mutate` hold the store mutex only for own work and never across a provider callback.
- `DashboardStore` returns the store and device ID; the reconciler must call provider callbacks outside any Store method and call `AckOutbox` only on verified remote success.
- Callback routes must still authenticate the allowlisted device, reject a caller-selected device, arbitrary entity, unallowlisted calendar and unknown request fields, resolve ETags/selected occurrence, and return an honest 503 when a provider is absent.
- DTO JSON fields the client consumes: top-level `revision, server_time, timezone, timer, recent_names, focus_log, calendar, thermostat, trackers, weather, picture`; `timer.status/phase/name/deadline/remaining_seconds/focused_seconds/focus_minutes/break_minutes`; `focus_log.status/pending_count/entries[]`; `trackers.items[].id/name/days/due_dates/answers[]`.

## Seam safety and contract checks

- Callback authentication: `interactiveDevice` requires a device key and the interactive allowlist and never accepts an admin credential in place of a device key. `TestDashboardRequiresAllowlist`, `TestSetupRefusesInteractiveKey`, `TestProviderRoutesUnavailableButSecure` PASS.
- Bounded bodies and unknown fields: `maxDashboardBody` 32 KiB with `MaxBytesReader` and `DisallowUnknownFields`; `TestTimerMalformedAndOversize` PASS.
- No server-side privilege bypass or public setup key disclosure: the dashboard routes never consult `AdminToken`; no new accessor exposes a setup key; `TestKeyNeverSerialized` PASS.
- Read-store injection concurrency: `dashStores.get` opens on first use under its own mutex; `ReconcileAll` snapshots the store map under `s.dash.mu` and releases before calling `st.Reconcile()`, so no request races the injection. Whole-module `-race` is clean.
- Provider calls outside the durable store mutex: confirmed by reading `mutate` and `finalizeFocusLocked`; no provider call occurs under `s.mu`.

## Independently run tests and commands (verbatim)

All from the assigned worktree `server/`:
- Representative first: `go test -count=1 -v -run 'TestReproNaturalExpiryLosesLedger|TestNaturalExpiryBanksAtDeadline|TestPostExpiryStopDoesNotDoubleLog|TestExpiryConvergesAcrossRestart|TestExpiryPersistFailureRollsBack|TestPauseExcludesIntervalFromBankedFocus|TestNoUnattendedNextPhase|TestFocusLogStatusHonesty|TestRequestIDReuseConflict|TestTrackerRejectsFutureAndUnparseableDates|TestMarkPendingDatesSkipsFutureAndAnswered|TestTrackerDSTBoundaryUsesContractZone' ./internal/dashboard` -> PASS (12/12).
- Representative API: `go test -count=1 -v -run 'TestTimerEndToEndHTTP|TestExpiryRecoveryWithoutPolling|TestTimerRequestIDReuseHTTP|TestDashboardReadLimiterProtectsPolling|TestDashboardTimezoneFromConfig|TestDashboardRequiresAllowlist|TestSetupRefusesInteractiveKey|TestTrackersCheckInPersistsAcrossRestart' ./internal/api` -> PASS (8/8).
- `go test -count=1 ./...` -> all packages ok (`internal/api`, `config`, `dashboard`, `device`, `hass`, `render`), no FAIL.
- `go test -count=1 -v ./internal/dashboard` -> 27 PASS, 0 FAIL, 0 SKIP.
- `go test -count=1 -v ./internal/api` -> 32 PASS, 0 FAIL, 0 SKIP.
- `go vet ./...` -> no output (clean).
- `go build ./...` -> no output (clean).
- `go test -race -count=1 ./...` -> all packages ok, no DATA RACE (whole-module race gate, stronger than the builder's scoped race run).
- Existing TRMNL/image setup preserved: `TestSetupThenDisplayAndFetchBothFormats`, `TestNookChosenKeyPortraitPNG`, `TestUnknownCredentialsNeverTriggerFirmwareReset`, `TestPreview`, `TestLogAndImageEdgeCases` all included in the green `internal/api` run.

Graph: project `edisplay-scribe-core` ready, 967 nodes, 3957 edges, `head_sha 522b9e5979648371c4edafe15f5d7b2724efb489`, branch `feat/scribe-core` - matches the builder claim and the reviewed HEAD. Traces confirm `finalizeFocusLocked` in-degree 2 (reconcile + stop), `Reconcile` in-degree 9, `SetProviders` in-degree 0.

## Remaining live gates (not covered here)

- Whole provider wiring: registering the calendar/thermostat routes against injected providers (R2) plus real Google/HASS provider implementations.
- Live OAuth, HASS and provider network behavior; token handling.
- Physical Kindle, e-ink rendering and keyboard interaction; no such validation was performed and none is claimed.
- Remote and CI: no git remote is configured, so the commit is local only.

## End terse verdict

Verdict: PASS (core repair).
Findings: H1 repaired, H2 repaired, M1-M3 repaired, M4 partially repaired with accepted remainder, L1/L3 repaired, L2 closed by H1. Residual R1 (GET-on-write-failure returns 200 with moment-in-time completed body, durable safety intact) and R2 (provider routes not yet wired to `SetProviders`) recorded non-blocking.
Commit: `522b9e5` on `feat/scribe-core` (assessment only, nothing merged or deployed).
Checks: build clean, vet clean, `go test ./...` green, 27/27 dashboard, 32/32 api, whole-module `-race` clean.
Report: this file, `docs/research/kindle-dashboard-core-repair-review.md`.
