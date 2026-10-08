# Kindle dashboard server integration repair review (combined)

Independent critic review of the repaired combined server, not the builder.

Scope: combined server repairs only (F1-F5 of the original
`docs/research/kindle-dashboard-server-integration-review.md`).
Reviewed commit `57027fd` on `feat/scribe-dashboard` in the assigned tree
`/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/1/edisplay`.
Rejected baseline `ad2d9be`. Repair commits `544b26c`, `e38b864`, `3913e84`, `57027fd`.
Read-only on tracked source; one bounded untracked probe written and deleted in the assigned tree.
No fix, commit, merge, push, lease action, or deploy. The client slot-4 work was not touched or inspected.

This report is not a product-ready claim and does not mean the product is deployed.

## Verdict

DO-NOT-MERGE for the repaired combined server, on two independently reproduced gaps in the new durable operation guard.
Both are in the F2/F3 reservation seam the repair added.
The four mechanical gates and the entire new runtime suite pass, and F1 is genuinely fixed, but the guard is not yet the contract's complete idempotency boundary.

Finding counts: 2 proven (F2-REPAIR-MEDIUM, F3-REPAIR-MEDIUM), 0 proven in F1/F4/F5, plus noted-unproven items below.

## Checks run independently at 57027fd

All from the assigned tree `server/`, fakes only, no live Google/HA/OAuth.

- `go build ./...` - CLEAN.
- `go vet ./...` - CLEAN.
- `go test -count=1 ./...` - all packages ok.
- `go test -race -count=1 ./...` - all packages ok.
- `gofmt -l .` - empty.
- `git diff --check` - clean.
- `git status --porcelain` - empty after the probe was deleted.

Verbose run confirmed the named runtime and store tests execute and assert, not merely exist:

- cmd/edisplayd: `TestRuntimeClimateOnlyServesThermostat`, `TestRuntimeNeitherSourceIsUnavailable`, `TestRuntimeDisabledInteractiveNoProvider`, `TestRuntimeInvalidCalendarCredentialKeepsClimate`, `TestRuntimeCalendarCreateChangedBodyConflicts`, `TestRuntimeThermostatRetrySameBodyNoRepeatWrite`, `TestRuntimeThermostatChangedBodyConflicts`, `TestRuntimeCalendarCreateRestartNoDuplicate`, `TestRuntimeCalendarCreateWriteFailureNoRemote`, `TestRuntimeThermostatRestartSameBodyNoRepeat`, `TestRuntimeThermostatInvalidModeNoWrite` - 11 PASS.
- internal/dashboard: `TestReserveOperationProceedThenReplay`, `TestReserveOperationPendingNeverRepeats`, `TestReserveOperationSurvivesRestart`, `TestReserveOperationDiskFailureBeforeCallNoProceed`, `TestOperationConcurrentSameKey`, `TestAckOutboxSegmentsRefusesEmpty` - 6 PASS.

Graph index `edisplay-scribe-dashboard` exists, status ready, 1410 nodes, head_sha `57027fdf57679fa3ad866a91c3bc079ed1b072f2` matching HEAD; `search_graph` resolves `ReserveOperation`, `AckOutboxSegments`, `LedgerReference`.

## F1 HIGH - climate-only wiring (fixed)

Disposition: PASS.

Evidence:
- `server/cmd/edisplayd/main.go:204` `buildRuntime` is the single seam `run()` and the tests both call; `server/cmd/edisplayd/runtime_test.go:258` drives it, so the startup path is covered, not just `NewAdapter`.
- `server/internal/scribe/adapter.go` `NewAdapter` accepts a nil calendar or nil climate when one source is present; calendar methods return `errCalendarNotConfigured` on a nil client rather than dereferencing.
- `server/cmd/edisplayd/main.go:236-270` builds the calendar and climate sources independently; a rejected calendar credential logs and leaves the thermostat wired.
- `TestRuntimeClimateOnlyServesThermostat` (calendar absent) asserts the dashboard thermostat is not unavailable and a real apply yields exactly one HA call.
- `TestRuntimeInvalidCalendarCredentialKeepsClimate` (missing token file) asserts thermostat apply 200 with exactly one HA write while calendar create is 503.
- `TestRuntimeNeitherSourceIsUnavailable` asserts honest 503 with no provider and no panic.
- `TestRuntimeDisabledInteractiveNoProvider` asserts no provider, no HA call.

Missing vs malformed credential: both fail closed per-source (`main.go:236-256`); a missing file leaves only the calendar unwired, the thermostat independent. This is the intended honest fail-closed startup behavior.

Off-by-default / Wemos compatibility: `interactive.enabled` gates the block; `TestRuntimeDisabledInteractiveNoProvider` covers disabled; the image/TRMNL path is untouched by the diff (only api/dashboard/scribe-adapter/scribe-reconciler/cmd changed).

## F2 MEDIUM - changed-body calendar create replay (fixed for changed body; target namespace gap proven)

Disposition: PARTIAL. Same-key changed-payload is now a true 409 and same-body replay is safe. A changed TARGET with the same request id is NOT caught.

Fixed evidence:
- `server/internal/api/dashboard.go:685` reserves before any remote call with `reserveOp(d.ID, "calendar.create", req.CalendarID, req.RequestID, hash...)`; `server/internal/dashboard/store.go:1125` `ReserveOperation` returns `ErrConflict` when a reused key carries a different fingerprint.
- `TestRuntimeCalendarCreateChangedBodyConflicts` asserts first create 200, same-body replay 200 with one insert, changed-body replay 409 with the same event name not returned and still one insert.

Proven gap (new, independent probe):
- Location: `server/internal/api/dashboard.go:933` key is `deviceID + "\x00" + op + "\x00" + target + "\x00" + requestID`, and `target` is the calendar id (`dashboard.go:685`). Because the key already contains the target, a changed calendar id produces a different key, so the reservation namespace does not collide and both calls reserve and proceed.
- Probe (`server/cmd/edisplayd/`, untracked, deleted after run): two calendars `[primary, second]` allowlisted; first create `request_id=ct-1, calendar_id=primary` -> HTTP 200, id `edf0sov...`, one insert; second create `request_id=ct-1, calendar_id=second` (same name/time) -> HTTP 200, `calendar_id:second`, SAME id `edf0sov...`, still one insert.
- What the caller sees: a success in `second` carrying the `primary` event's id. The deterministic event id is derived from request id only (`adapter.go` `DeterministicEventID`), so the provider-level duplicate is read back and relabelled as the other calendar. This is a false success / cross-calendar misattribution, the same failure class the original F2 described, reached through the target axis.
- The task's requirement that a changed `calendar target` cannot slip through the reservation namespace is therefore not met; severity MEDIUM.

Reuse policy the canonical contract supports: the build doc (`docs/research/kindle-dashboard-server-integration-build.md:23`) makes the deterministic-id create retry-safe per request id within one calendar. It does not define a cross-calendar idempotency rule, so the guard's key should bind request id scoped to device + operation, with the target part of the fingerprint (conflict), not part of the key (new namespace). Both axes must be covered to honor the stated review requirement.

## F3 MEDIUM - identical thermostat retry reissuing HA write (fixed for present request id; empty-request-id gap proven)

Disposition: PARTIAL. Same request id is now idempotent with a durable reservation written before the physical call. A request with no request id has NO guard and repeats the write.

Fixed evidence:
- `server/internal/api/dashboard.go:840` reserves `thermostat.apply` before `th.Apply`; success caches, ambiguous failure calls `markOpUnresolved` so a retry is InFlight and never reissues.
- `TestRuntimeThermostatRetrySameBodyNoRepeatWrite`, `TestRuntimeThermostatChangedBodyConflicts`, `TestRuntimeThermostatRestartSameBodyNoRepeat` each assert exactly one HA call; `TestReserveOperationPendingNeverRepeats` and `TestReserveOperationDiskFailureBeforeCallNoProceed` cover the store layer (unresolved never repeats; a failed persist rolls back and authorizes no call).

Proven gap (new, independent probe):
- Location: `server/internal/api/dashboard.go:930-932` `reserveOp` returns `proceed=true` with an empty key when `requestID` is empty, i.e. no durable record at all. The thermostat fingerprint (`dashboard.go:841`) also cannot be keyed.
- Probe: two identical POSTs to `/api/dashboard/thermostat` with body `{"mode":"heat","target":22}` (no request_id) -> 200 then 200, HA service calls = 2. The blind repeat the contract forbids ("ambiguous climate never blind repeated write") occurs whenever the client omits request id.
- `request_id` is optional by design at the adapter seam (build doc line 53: "The adapter sets it only when a request carries a request id"), so this is reachable by an ordinary client. Severity MEDIUM; if the native client always sends a request id it is latent, which the client branch was not inspected to confirm.
- For calendar create with no request id the probe returned 200 then 409, but that 409 is a provider-fake artifact (the empty deterministic id collides), not the durable guard; the guard is still absent. Do not read that as protection.

## F4 LOW - outbox ack stored calendar id as RemoteEventID (fixed)

Disposition: PASS.

Evidence:
- `server/internal/dashboard/store.go:1015` `AckOutboxSegments` records the real per-segment ids and the real calendar id and refuses an empty reference set; `LedgerReference` (`store.go:1044`) exposes them read-only; the legacy `RemoteEventID` field is preserved (`store.go:1059` `AckOutbox`).
- `server/internal/scribe/reconciler.go:165` acks with the actual ids from `syncItem` (`reconciler.go:207` records `res.EventID`), only after every interval is verified remote.
- `TestAckRecordsTruthfulPerSegmentRemoteIDs` drives a two-segment pause/resume session through the real reconciler into a fake Google and asserts the ledger ids match the emitted per-segment events and the calendar id is not stored as an event id.
- `TestLegacyLedgerReferenceLoads` writes an old-schema state and asserts it loads with an empty per-segment reference and the old field intact.
- Failed ack persist cannot lose intent: mutating state is atomic with a deep-copy rollback (`store.go:350-366`), so a persist failure restores the outbox item.
- Provider calls run outside the store lock: `reconcileDevice` copies `Outbox()` then calls `Upsert` with no lock; `Ack`/`Fail` take the lock only to persist.

## F5 LOW - unsynchronized SetProviders (fixed)

Disposition: PASS.

Evidence:
- `server/internal/api/api.go` adds `provMu sync.RWMutex`; `dashboard.go:150` `SetProviders` writes under `Lock`; `dashboard.go:163` `calendarProvider` and `dashboard.go:174` `thermostatProvider` read under `RLock`; read handlers (`dashboard.go:387`, `:412`) and write guards (`dashboard.go:597`, `:608`) all go through the accessors, so injection and handlers share one synchronization.
- Lifecycle stays init-only (documented); the lock only makes an accidental post-start injection safe. `go test -race` passes, which exercises the runtime tests that build providers over the real server and then serve.

## Original standalone and provider gates rechecked

- `73921ea` is an ancestor of HEAD; the repair diff (`ad2d9be..57027fd`) touches only `server/cmd/edisplayd/`, `server/internal/api/`, `server/internal/dashboard/`, `server/internal/scribe/` (adapter + reconciler). `server/internal/calendar` and `server/internal/hass` are unchanged; `AccountIdentity`, `writeToken`, pagination helpers, `CHANGELOG`, `generated`, `graph` are not touched.
- Weather and picture remain honest `unavailableState` placeholders (`dashboard.go:360-366`), never fabricated.
- Tracker check-ins are gated by `interactive.tracker_check_ins` and disabled by default (`config.go:70`).
- Calendar-only credential scopes and `ExpectedAccount` enforcement are intact (`server/internal/scribe/credentials.go:24-26`, `:95`); `TestCredentialLoadingFailsClosed` covers absent/short/loose/expected-account cases. No broad vendor token store or device admin credential was added.
- ETag requirement and selected-calendar allowlist are preserved (`dashboard.go:730`, `:781`, `:646`). The new delete path reads the request id from the query string and requires `If-Match`.
- All test tokens are synthetic fakes; no real credential was read.

## Unresolved (not tested, not claimed here)

- No live Google, Home Assistant, OAuth consent, or physical e-ink verification was performed; the device/password path was not used.
- Native client behavior (whether it always sends `request_id`) remains unverified; the slot-4 client was not inspected by instruction.
- Weather and picture are still unimplemented honest feature gates, not silently done.
- Ordinary edit/delete no-silent-queue behavior was not probed beyond the code paths reviewed; delete with an empty request id shares the F3-style no-guard property.

## Findings requiring runnable proof

Both proven findings above carry a path:line and a reproduced HTTP/HA-count observation from the untracked probe run at 57027fd in the assigned tree. The reuse-policy analysis for F2 rests on the build doc's stated per-request-id semantics; no other cross-calendar contract text was found to contradict it, and no other namespace risk is asserted beyond the target-key gap proven here.

## Boundaries honored

Read-only on tracked source; the only write was one untracked probe file, deleted after use; no fix, commit, merge, push, PR, issue, lease action, deploy, or preview. The report file is the only artifact in the main checkout; no git mutation was performed in main.
