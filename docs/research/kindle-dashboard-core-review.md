# Interactive Scribe core independent review

Reviewer: independent critic subagent.
Date: 2026-10-06.
Reviewed artifact: branch `feat/scribe-core`, HEAD `817c269a74709e8ef490657cf9e860010c0b44cd` (commits `b48cbc0`, `18364f5`, `817c269`).
Read-only worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/2/edisplay`.
Baseline contract read: `docs/plans/kindle-dashboard-build-contract.md`, `docs/plans/kindle-dashboard-requirements.md`, `docs/plans/kindle-dashboard-implementation.md`, `docs/plans/kindle-dashboard-design.json`.
Builder report read: `docs/research/kindle-dashboard-core-build.md`.
Scope judged: core only (`server/internal/dashboard/`, `server/internal/api/`, `server/internal/config/`, `server/internal/device/`, `server/cmd/edisplayd/`, `server/config.example.yaml`).
Not judged: missing calendar/thermostat provider implementations and the Kindle client lane, which are separate workers by design.

## Verdict

DO-NOT-MERGE as-is.

One high-severity correctness defect loses completed focus sessions, one high-severity durability gap leaves an expired session unpersisted on the read path, and several medium issues affect the tracker date contract and client-reconcilable timezone.
None of these are style preferences; each is reproduced below with path, line and a runnable probe.

Severity counts: high 2, medium 4, low 3.

## Tool limitation stated up front

The builder did not index an `edisplay-scribe-core` project into `codebase-memory-mcp`; `list_projects` shows no such entry, so no graph search, snippet or call-trace was possible for this artifact.
Exploration was therefore done with targeted source reads and `rtk proxy go` runs from the assigned tree, which is the explicitly allowed fallback.
All claims below are backed by commands that were actually run in this review.

## Independently run test results

Ran from the assigned worktree `server/` directory, all with `rtk proxy`:

- `go test -count=1 -run 'TestTimerEndToEndHTTP|TestExpiryRecoveryWithoutPolling|TestTrackersCheckInPersistsAcrossRestart|TestDashboardRequiresAllowlist|TestSetupRefusesInteractiveKey' ./internal/dashboard ./internal/api`
  - `edisplay/internal/dashboard` -> `ok ... [no tests to run]` (the five named tests live in `internal/api`, not `internal/dashboard`; the builder report lists them under `./internal/dashboard/ -v`, which would show nothing).
  - `edisplay/internal/api` -> `ok edisplay/internal/api 0.416s`.
- Verbose confirmation of the same five in `./internal/api`: `TestDashboardRequiresAllowlist` PASS, `TestSetupRefusesInteractiveKey` PASS, `TestTimerEndToEndHTTP` PASS, `TestExpiryRecoveryWithoutPolling` PASS, `TestTrackersCheckInPersistsAcrossRestart` PASS.
- `go test ./...` -> all packages `ok`.
- `go vet ./...` -> clean, no output.
- `go test -race ./...` -> `api` ok 4.734s, `config` ok, `dashboard` ok 2.715s, `device` ok 2.059s, `hass` ok, `render` ok.
- Independent probe files (untracked, deleted after each run) reproduced findings F1 through F6 below.

The builder's headline receipts (`go test`, `go vet`, `go test -race`, HTTP restart smoke, tracker disabled by default) all reproduce.
The receipts do not cover the expiry-to-ledger path, which is where the high-severity defects live.

## High severity findings

### H1: a focus session that ends by natural expiry is never recorded to the ledger or outbox

Path: `server/internal/dashboard/store.go` lines 318-335 (`reconcileLocked`), 600-609 (`stop`/`reset`), 635-666 (`newLedgerEntry`, `enqueueOutbox`).

`reconcileLocked` on expiry sets `Status = completed`, clears `Deadline` and `RunStart`, and closes the interval into `Accumulated`.
It never appends a `LedgerEntry` and never calls `enqueueOutbox`.
The only code path that writes the ledger and outbox is `stop`/`reset` (line 606-608), gated on `t.Accumulated > 0` while the timer is still in a focus phase.
A user who starts a session and lets it run to the 25-minute deadline, then starts the next session (the natural next action after `completed`), loses the finished session entirely: `start` (lines 560-573) resets `Accumulated`, `Intervals` and `SessionStarted` without recording anything.

Runnable probe, independently executed:

```
TestProbeExpiryLosesLedger:
  post-expiry: status=completed entries=0 outbox=0
  start2 err=<nil> status=running
  FINAL entries=0 outbox=0 recent=[Session2 Session1]
```

A completed 25-minute focus session produced zero ledger entries and zero outbox items, and `recent_names` shows both sessions even though only the first genuinely ran to completion.
This directly violates the rubric requirement that actual focus segments are durable before provider I/O and that retry or restart cannot miss intervals, and it violates the contract intent that `focus_log` records real work.
The builder report asserts "expiry stops at the stored deadline and then waits for an explicit next action", but that wait silently discards the completed session, and the contract does not require a `stop` after a natural completion.

### H2: the read path mutates timer expiry in memory without persisting, so a GET-triggered expiry is not durable

Path: `server/internal/dashboard/store.go` line 494-498 (`Snapshot`), 351-352 (`snapshotLocked` calls `reconcileLocked`), 311-316 (`Reconcile` persists via `mutate`).

`Snapshot()` takes the mutex and calls `snapshotLocked`, which calls `reconcileLocked`.
`reconcileLocked` mutates `s.state` (status to `completed`, interval closed, `Accumulated` banked) but `Snapshot` never calls `persist`.
`Reconcile()` does persist, so the durability of an expiry depends entirely on the background ticker in `cmd/edisplayd/main.go` (lines 136-149) having run and having run at the right time.
If the process is killed between a GET that observed `completed` and the next mutation or ticker fire, the on-disk state still says `running` with a past deadline, and on reload the timer is a zombie running timer.
The ticker only runs when `interactive.enabled` is true and has a 15-second period, so a crash inside that window loses the transition.
This is a real durability gap behind the "expiry is clock-independent" claim.

## Medium severity findings

### M1: `timezone` is emitted as the non-resolvable string `Local` when config leaves `timezone` unset

Path: `server/internal/config/config.go` line 219 (`c.Loc = time.Local`), `server/internal/dashboard/store.go` line 201 (`tzName: loc.String()`), `server/internal/api/dashboard.go` line 245.

A live GET of `/api/dashboard` returned `timezone: "Local"` in the probe run.
`time.Local.String()` returns `"Local"`, not an IANA zone name.
The client cannot resolve `"Local"` to real DST rules, which undermines the contract requirement that tracker dates use local-calendar DST semantics and that `timezone` is a real zone identifier.
The contract text lists `timezone` as part of the state with no allowance for `"Local"`.

### M2: tracker check-in accepts any syntactically valid date, including future dates

Path: `server/internal/dashboard/store.go` lines 673-718 (`CheckIn`), date validation only via `dateRe` at line 688.

Runnable probe:

```
TestProbeFutureDateCheckIn: future check-in err=<nil>
```

`CheckIn("spaa", "2099-12-31", true, ...)` succeeds.
Nothing constrains the answer date to the tracker's pending set, the prompt window, or a bounded recency, so a client can post an arbitrary far-future or far-past date and it becomes a durable answer and consumes a revision.
The rubric calls for separate explicit answered/pending/due dates; accepting unconstrained dates lets the client manufacture answered dates that were never due.

### M3: `focus_log.status` is hardcoded `ok` even while outbox items are pending, and no seam reports sync progress

Path: `server/internal/dashboard/store.go` line 378.

`FocusLogView{Status: StatusOK, PendingCount: len(st.Outbox), ...}` always reports `ok`.
The contract distinguishes provider states and lists `focus_log` with `status` and `pending_count`.
Since the outbox is never drained inside core (no provider), a client reading `status: ok` with a nonzero `pending_count` sees a contradictory state, and there is no distinct `pending` status surfaced even when items exist.
The builder report claims "acknowledged only after verified success", which is true for the store seam, but the read model does not reflect pending sync.

### M4: the two mutation endpoints share a single rate-limiter instance, and GET has no limiter

Path: `server/internal/api/dashboard.go` lines 274 and 320 both use `s.timerLimiter`; `dashboardState` (line 208) has no limiter at all.

The two mutation endpoints share one per-device token bucket (`timerLimiter` created in `api.go` line 56 with 60/minute), so check-ins can exhaust the timer budget and vice versa.
The contract lists per-device rate limiting for interactive mutations generally; a shared bucket across semantically distinct mutations is a weaker guarantee than the report implies.
GET is unthrottled, which is acceptable for reads but should be a conscious decision recorded, not an implicit gap.

## Low severity findings

### L1: request-id replay returns a fresh snapshot without echoing whether the replay matched the original action

Path: `store.go` lines 521-524 and 678-681.

Runnable probe:

```
TestProbeRequestIDReplayDifferentPayload:
  replay-different-action err=<nil> status=running rev=1
```

Replaying `request_id: r1` with a completely different action (`stop` after a `start` that used `r1`) returns HTTP-equivalent success with the recorded state and no error.
This is safe against duplicate-writes, but a client cannot tell a replayed response from a genuinely applied one, and a buggy client that reuses a request id with changed intent gets a silent no-op.

### L2: `stop` after expiry is required for accounting but is not mandated by the contract

Path: `store.go` lines 600-616.

Runnable probe:

```
TestProbeStopAfterExpiryLedger:
  ledger entry focused=1500 intervals=1 start=2026-01-02 09:00:00 +0000 UTC end=2026-01-02 09:30:00 +0000 UTC
  outbox=1
```

The entry itself is correct (1500 focused seconds, end clamped to the 09:30 deadline, not the 09:15 wall time), so this is not a data-corruption bug.
It is a latent trap: the ledger only appears if the client sends `stop` after a natural expiry, and because `stop` is not required by the contract, the accounting depends on undocumented client behavior. This is H1 viewed from the ledger side.

### L3: `MarkPendingDates` marks pending dates on every tracker and accepts future dates

Path: `store.go` lines 722-746.

`MarkPendingDates` iterates all trackers and adds any date that is syntactically valid and not already answered or already pending, with no check that the date is in the past relative to the injected clock.
Since `MarkPendingDates` is exported for the coordinator, an incorrectly computed date list seeds future or arbitrary dates into `due_dates`.

## Rubric walk-through with evidence

Security gate.
Device-scoped `Access-Token` with allowlist is real: `interactiveDevice` (`dashboard.go` lines 97-110) requires a valid device key plus `IsInteractiveDevice`, returns 403 for valid-but-unlisted keys and 401 for unknown keys, confirmed by `TestDashboardRequiresAllowlist`.
No admin or auto-register allowlist bypass: `/api/setup` (`api.go` lines 337-375) registers the device then refuses with 403 before returning any key when `IsInteractiveDevice` is true, confirmed by `TestSetupRefusesInteractiveKey`.
Auto-registered devices get a normal key but are not allowlisted, confirmed by the same test obtaining a key for a non-interactive device and still getting 403 on `/api/dashboard`.
Setup interactive key leakage: none observed; the 403 path returns `api_key: nil`.
Spoofed MAC: `deviceFor` (`api.go` lines 158-169) rejects a provided `ID` header that normalizes to a different MAC, but accepts a request with no `ID` header when the key matches, which is the intended key-first model; no bypass found.
Configured vs persisted device key: `device.Open` (`device.go` lines 141-152) uses a configured `APIKey` when present and otherwise reuses the persisted key from `state.Keys`, so keys persist across restart, confirmed by the passing `TestKeysPersistAcrossRestart` in the race run.
No admin token substitution for a device key: the dashboard routes never consult `AdminToken`; they only use `deviceFor` plus the allowlist.
Bounded bodies and validation: `maxDashboardBody` is 32 KiB with `MaxBytesReader` and `DisallowUnknownFields` (`dashboard.go` lines 138-152), confirmed by `TestTimerMalformedAndOversize`.
Rate limits exist for mutations, with the M4 caveat.
Response contract: field-level shapes verified live; top-level keys are `revision, server_time, timezone, timer, recent_names, focus_log, calendar, thermostat, trackers, weather, picture`; `timer.deadline` is null when idle; `trackers.items[].days` is null while unconfigured; error envelope is `{"error":{"code","message"}}`, confirmed by `TestTimerStaleRevisionIsConflict` and `TestDashboardUnavailablePlaceholders`.
No credential or provider-body leakage in errors: `writeErr` emits fixed messages; `dashErr` maps `ErrInvalid` to `err.Error()` but those errors are constructed from internal constants and validated input only, so no secret is echoed.

Timer actual-time accounting.
Pause stops accumulation and resume banks the remaining budget, confirmed by `TestPauseStopsAccumulation`.
Pause gaps are excluded from intervals, confirmed by `TestPauseExcludedFromIntervals` (interval gap exactly 10 minutes).
Expiry at an absolute deadline with no polls via `Reconcile`, confirmed by `TestExpiryRecoveryWithoutPolling` and `TestRestartRecovery`.
No unattended next phase: `reconcileLocked` sets `completed` and stops, never starting a break, confirmed by reading lines 326-334 and by the probes.
Next-session settings semantics: `settings` only mutates `FocusMinutes`/`BreakMinutes` and applies to the next session, confirmed by lines 617-626.
LRU unique 10 updated only on focus start: `touched` on line 572 is inside `if phase == PhaseFocus`; the break-start probe produced `recent names after break start: [FocusA]`, confirming break sessions do not touch the LRU.
Name changes are never typed-only recency: `RecentNames` changes only through `touched` in the focus-start branch; no other write path exists in the store.
The H1 and H2 defects are the accounting gaps in this area.

Disk durability.
Atomic temp-file plus rename with 0600, confirmed at lines 268-277 and by `TestStateFilePermissions`.
Rollback on persistence failure restores the in-memory backup, confirmed by `TestPersistenceFailureRollsBack` and by reading `mutate` lines 294-307.
Corrupt files fail closed: the independent probe wrote `{not json` and `Open` returned `invalid character 'n' ...` instead of loading a zero state.
Synchronized multiple requests: all mutations run under `s.mu` via `mutate`.
Idempotency before stale-revision: request-id replay is checked before the revision comparison in both `Timer` (line 521 before 525) and `CheckIn` (line 678 before 682), so a retried request never 409s.
Retry safety after persisted action and acknowledgment loss: a replayed request id returns the stored state without double-applying, confirmed by `TestDuplicateRequestIDIdempotent`.
No token or private check-in content in logs or errors: the store does not log; `api` logs only device ids and store error strings; `TestKeyNeverSerialized` confirms keys are never serialized.

Tracker local-date semantics.
Separate explicit answered, pending and due dates: `trackerState` has `Answers` and `PendingDates` (`store.go` lines 118-124), and `MarkPendingDates` never infers an answer, confirmed by `TestPendingDatesNotInferred`.
Duplicate handling does not count twice, confirmed by the duplicate block in `TestTrackersCheckInPersistsAcrossRestart` and by `TestTrackersSeparateAnswersIdempotent`.
Disabled counts, policy and time are not silently defaulted: `Days` is always nil (`trackersViewLocked` line 485), `configured` is always false, `CheckIns` defaults false, and `CheckIn` rejects when `enabled` is false, confirmed by `TestTrackerCheckInDisabledByDefault` and `TestInteractiveDefaultsDisabled`.
Gaps: M1 (timezone `Local`), M2 (unbounded date), L3 (future pending dates).

Outbox.
Segments are durable before provider I/O: `enqueueOutbox` is called inside the same `mutate` transaction as the ledger append (`store.go` lines 607-608), so the outbox item is persisted atomically with the ledger row, and `TestEarlyStopRecordsLedgerAndOutbox` confirms one outbox item.
Retry or restart cannot miss intervals: `TestOutboxSurvivesRestart` passes, and `Outbox()` returns copies under the mutex.
`AckOutbox` is scoped safe and thread-safe: it matches by id, removes only that item, flips only the matching ledger row, and runs under `mutate`'s lock (lines 775-792), confirmed by `TestOutboxAckAndFail`.
Callback outside the store mutex: `Outbox`, `AckOutbox` and `FailOutbox` each take the lock only for their own work and return copies; nothing in core holds the lock across a callback.
Errors do not expose provider secrets: `FailOutbox` stores the caller-supplied `errMsg` string verbatim, so this is a wiring obligation on the coordinator rather than a defect in core, but core provides no redaction, which is worth recording.
The H1 defect means natural expiry never reaches the outbox at all, which is the more serious outbox failure.

Existing image and TRMNL setup unchanged: the diff only adds the interactive block to `config.go`, new routes to `api.go`, and the reconcile ticker to `main.go`; the TRMNL routes (`setup`, `display`, `current`, `log`, `image`, firmware) are untouched and their tests (`TestSetupThenDisplayAndFetchBothFormats`, `TestNookChosenKeyPortraitPNG`, `TestUnknownCredentialsNeverTriggerFirmwareReset`) pass in the full run.

## API seam signatures for coordinator wiring

From `server/internal/api/dashboard.go` lines 20-32:

```go
type CalendarProvider interface {
	Events(ctx context.Context) (any, error)
	Event(ctx context.Context, calendarID, eventID string) (any, error)
}

type ThermostatProvider interface {
	Read(ctx context.Context) (any, error)
}
```

The seams are read-only and return `any`; there is no create, update, delete, apply or Focus Log upsert method, and `dashProvider` (line 35) holds `cal CalendarProvider` and `th ThermostatProvider` with no setter exposed yet, so the coordinator must add injection accessors plus the mutation methods the contract lists for calendar and thermostat.

From `server/internal/dashboard/store.go` lines 752, 775, 795:

```go
func (s *Store) Outbox() []OutboxItem
func (s *Store) AckOutbox(id, remoteEventID string) error
func (s *Store) FailOutbox(id, errMsg string) error
```

`OutboxItem` (line 764) exposes `ID, Name, Start, End, Intervals, Attempts` only; it does not expose the ledger `FocusedSeconds` or the deterministic segment id directly, so the coordinator joins the outbox item id back to the ledger entry through `Snapshot().FocusLog.Entries`.

`Store` is retrieved per device only through the unexported `dashStores.get` (line 60); there is no exported accessor on `api.Server` for the coordinator to obtain a device's `*dashboard.Store`, so a new seam is required.

## Unresolved acceptance gates

- Natural-expiry ledger and outbox recording (H1) is unproven and currently fails; requires a fix and a new test that completes a session by expiry and asserts one ledger entry plus one outbox item with no `stop`.
- Read-path expiry durability (H2) is unproven; requires either persisting on the read path or documenting and testing that only the ticker persists, with a crash-window test.
- Client-reconcilable timezone (M1) is unresolved; the client lane needs a real IANA zone in the state before it can implement tracker date semantics.
- Tracker date bounds (M2, L3) are unresolved; policy on which dates may be answered is not defined.
- `focus_log` pending status (M3) is unresolved; the read model cannot express partial sync.
- Provider injection and the calendar/thermostat mutation methods are not present; coordinator wiring cannot proceed against the current seam alone.
- No physical Kindle, e-ink or keyboard validation was performed and none is claimed.

## Commands run (verbatim, all from the assigned worktree `server/`)

```
rtk proxy go test -count=1 -run 'TestTimerEndToEndHTTP|TestExpiryRecoveryWithoutPolling|TestTrackersCheckInPersistsAcrossRestart|TestDashboardRequiresAllowlist|TestSetupRefusesInteractiveKey' ./internal/dashboard ./internal/api
rtk proxy go test -count=1 -v -run 'TestTimerEndToEndHTTP|TestExpiryRecoveryWithoutPolling|TestTrackersCheckInPersistsAcrossRestart|TestDashboardRequiresAllowlist|TestSetupRefusesInteractiveKey' ./internal/api
rtk proxy go test ./...
rtk proxy go vet ./...
rtk proxy go test -race ./...
rtk proxy go test -count=1 -v -run TestProbe ./internal/dashboard
rtk proxy go test -count=1 -v -run TestProbeContractShape ./internal/api
```

Repository state verified unchanged after review: `git status --short` clean, `HEAD` still `817c269a74709e8ef490657cf9e860010c0b44cd`, no `zz_probe*` files remain, no commit, no merge, no lease returned.
No live provider network, Home Assistant write, Google write, OAuth read, SSH or device action was performed.
