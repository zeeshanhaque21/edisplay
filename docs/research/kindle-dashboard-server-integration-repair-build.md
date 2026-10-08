# Kindle dashboard server integration repair build (combined, WIP)

This report records the repair of the five findings the independent combined review raised against the interactive Scribe dashboard server.
It is written for a fresh independent review before any acceptance.
It is not a claim that the combined server is product-ready, merged, deployed, or verified against real Google, Home Assistant, OAuth, or a physical device.

## Scope and boundaries

- Assigned tree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/1/edisplay`, branch `feat/scribe-dashboard`.
- Baseline at resume: `ad2d9be` (reviewed core, reviewed provider, integration, formatting, provider merge all present; `73921ea` is now an ancestor).
- Owned server paths only: `server/cmd/edisplayd/`, `server/internal/api/`, `server/internal/dashboard/`, `server/internal/scribe/`, `server/internal/config/`, `server/config.example.yaml`, server tests.
- No `AccountIdentity`, `writeToken`, or pagination helper file was modified; the seam check over `b02346f..HEAD` for those names, plus `CHANGELOG`, `graph`, and `generated`, returned none.
- No live Google, Home Assistant, OAuth, Bitwarden, or `hass` call was made; no real credential file was read; no SSH, deploy, preview, or device action was taken.
- The independent review document `docs/research/kindle-dashboard-server-integration-review.md` and the original build document `docs/research/kindle-dashboard-server-integration-build.md` are preserved unmodified.
- All commands below were run from `server/` in the assigned tree, with fakes only.

## Repair commits

- `544b26c` fix(scribe): wire climate and calendar as independent opt-ins (F1, plus the runtime test seam).
- `e38b864` fix(scribe): durable provider-operation guard for calendar and climate (F2, F3).
- `3913e84` fix(scribe): truthful ledger references and safe provider injection (F4, F5).
- `57027fd` test(scribe): operation-ledger durability and concurrency coverage (F2/F3 durability depth).

HEAD is `57027fdf57679fa3ad866a91c3bc079ed1b072f2`; the worktree is clean at that commit.

## Red reproduction before each fix

Every finding was reproduced through the real startup to API path first, not a direct helper call.
The reproduction lives in `server/cmd/edisplayd/runtime_test.go`, the first test of the `cmd/edisplayd` seam that previously had zero tests.
It builds the real runtime providers over a fake Home Assistant and a fake Google Calendar served over `httptest`, creates a protected `0600` synthetic token file, opens the real device registry, and drives the real authenticated `/api/dashboard` routes with the device key header.

- F1 red: `TestRuntimeClimateOnlyServesThermostat` failed with `thermostat unavailable in climate-only config: map[reason:thermostat provider is not configured status:unavailable]`.
  This is the documented example configuration, where calendar is commented out and only a climate entity is set.
- F2 red: after F1 unblocked the route, `TestRuntimeCalendarCreateChangedBodyConflicts` failed with `changed-body replay = 200` returning the first event `name:Alpha`, exactly the false success the review described.
- F3 red: `TestRuntimeThermostatRetrySameBodyNoRepeatWrite` failed with `HA service calls = 2 after identical retry, want exactly 1`, and `TestRuntimeThermostatChangedBodyConflicts` failed with `changed-body apply = 200`, the blind repeat and the changed-body false success.

## Finding dispositions

### F1 HIGH climate-only config broken

Provider wiring is now two independent opt-ins.
`scribe.NewAdapter` accepts a nil calendar or a nil climate as long as one source is present.
The adapter calendar methods return an honest not-configured error instead of dereferencing a nil client.
`wireScribe` validates and builds the calendar source and the climate source separately, so a rejected calendar credential never disables an otherwise valid climate provider and vice versa.
When neither source is configured the server installs no provider, so the route is an honest 503.
`buildRuntime` is the single seam both `run` and the tests use, so the startup path is covered.

Evidence (all green): `TestRuntimeClimateOnlyServesThermostat`, `TestRuntimeNeitherSourceIsUnavailable`, `TestRuntimeDisabledInteractiveNoProvider`, `TestRuntimeInvalidCalendarCredentialKeepsClimate`.
The last proves a missing calendar token file leaves the thermostat apply at 200 with exactly one HA write while the calendar create is an honest 503.

### F2 MEDIUM changed-body calendar Create replay false 200

The durable guard binds the operation before any remote I/O.
The HTTP layer reserves the intent with `Store.ReserveOperation` keyed by device, operation name, target, and request id, and fingerprinted over the normalized payload (calendar id, name, description, start, end, all-day for create; calendar id, event id, etag, name, description, start, end, all-day for update).
A fresh key proceeds; a same-fingerprint completed key returns the cached result; a same key with a different fingerprint is a 409 conflict; a pending or unresolved intent is an honest 409 that tells the client to inspect state.
The deterministic event id from the existing provider seam keeps the create retry-safe, and the request id is part of the key so two devices or two operation names cannot collide.

Evidence (all green): `TestRuntimeCalendarCreateChangedBodyConflicts` (first create 200, same-body replay 200 with one insert, changed-body replay 409 with one insert), `TestRuntimeCalendarCreateRestartNoDuplicate` (same body after a real restart is 200 with one insert, changed body after restart is 409 with one insert), `TestRuntimeCalendarCreateWriteFailureNoRemote` (a rejected create makes no remote call).

### F3 MEDIUM ambiguous thermostat retry repeats HA service write

`thermostatApply` reserves a durable per-device, per-intent record BEFORE the physical call, fingerprinted over mode and every setpoint.
On success the confirmed result is persisted and a same-id unchanged retry returns the cached result without a second call.
On an ambiguous failure the intent is marked unresolved, and a retry is reported InFlight and authorizes no new call.
The store layer enforces this for any caller.

Evidence (all green): `TestRuntimeThermostatRetrySameBodyNoRepeatWrite` (identical retry, exactly one HA write), `TestRuntimeThermostatChangedBodyConflicts` (changed body 409, exactly one HA write), `TestRuntimeThermostatRestartSameBodyNoRepeat` (identical retry across a real restart, exactly one HA write), `TestRuntimeThermostatInvalidModeNoWrite` (unsupported mode, zero writes).
Store-level depth: `TestReserveOperationProceedThenReplay`, `TestReserveOperationPendingNeverRepeats` (an unresolved intent is never repeated and a done result is never downgraded), `TestReserveOperationSurvivesRestart`, `TestReserveOperationDiskFailureBeforeCallNoProceed` (a failed persist rolls the reservation back and does not authorize a call), `TestOperationConcurrentSameKey` (sixteen concurrent reservations of one key yield exactly one Proceed).

Ordinary calendar update and delete now follow the same reservation policy; delete reads the request id from the query string and requires the ETag header.

### F4 LOW outbox ack stored calendarID in RemoteEventID

`syncItem` now returns the actual per-segment remote event id from each `Upsert`.
A new `Store.AckOutboxSegments(id, calendarID, remoteEventIDs)` records the real per-segment event ids together with the real calendar id, and refuses an empty reference set.
`LedgerReference(id)` exposes the recorded reference read-only for inspection.
The legacy single `RemoteEventID` field is preserved, and a state file written before the change still loads and reads back honestly with an empty per-segment reference.
The ack still happens only after every interval is verified remote, and a pause yields separate segments with separate references.

Evidence (all green): `TestAckRecordsTruthfulPerSegmentRemoteIDs` (two-segment pause/resume session, ledger references match the emitted per-segment events, calendar id is not stored as an event id), `TestLegacyLedgerReferenceLoads` (legacy state loads with an empty per-segment reference and the old field intact), `TestAckOutboxSegmentsRefusesEmpty`.

### F5 LOW unsynchronized SetProviders

The provider pointers are now swapped under a provider `sync.RWMutex` in `SetProviders` and read through `calendarProvider` and `thermostatProvider` accessors.
The lifecycle contract stays init-only, documented on the method; the lock only makes an accidental post-start injection safe rather than a data race.
The runtime tests build the runtime providers over the real server and then serve, so injection happens before serving by construction.

## Schema and API seams added

- `dashboard.State.Ops map[string]OpRecord` plus `OpRecord`, `OpStatus` (`pending`, `done`, `unresolved`), and `OpDecision` (`OpProceed`, `OpReplayDone`, `OpInFlight`).
- `dashboard.Store.ReserveOperation`, `CompleteOperation`, `MarkUnresolved`, `Operation`.
- `dashboard.LedgerEntry.RemoteEventIDs []string` and `RemoteCalendarID string`; `dashboard.Store.AckOutboxSegments`, `LedgerReference`.
- No new framework, database, or external dependency.

## Exact commands and results

All run from `server/` at `57027fd`.

- `go build ./...` clean.
- `go vet ./...` clean.
- `go test -count=1 ./...` all packages ok.
- `go test -race -count=1 ./...` all packages ok.
- `gofmt -l server/` from the tree root is empty for the files this work authored or changed; pre-existing baseline drift in `dashboard/store_test.go`, `device/device.go`, and `render/profile.go` was left as found.
- `git diff --check` over the repair commits is clean.

## Remaining gates and undone work

- No live Google OAuth, Home Assistant, or device verification was performed; consent was not run.
- No push, pull request, issue, merge into dev, or lease return was performed; no remote is configured.
- The focus-log reconciler and the interactive providers stay off by default unless the interactive config enables them; tracker check-ins stay disabled; weather and picture remain honest unavailable.
- The native Kindle client branch was not touched.
- A fresh independent combined review is required before acceptance; this report does not claim the server is product-ready.
