# Scribe server build: Calendar + Pomodoro focus slice

## Scope and status

This report covers the server-side slice that makes Google Calendar event editing and the Pomodoro focus timer genuinely shippable on the Scribe device.
It is the canonical build record for this slice, superseding the prior repair report for these two defects only.
The build is complete and gate-green in the leased worktree, but the slice is NOT yet deployed and NOT yet through a fresh adversarial review, so it remains DO-NOT-MERGE by default.

The branch is `feat/scribe-dashboard`.
The feature head is `22576d5` on top of `c5a037a` and `57027fd`.

## Defects repaired in this build

### F2: a changed calendar target reused the request id as a fresh operation

The provider-operation ledger key included the calendar target.
That meant a client reusing one request id against a different allowlisted calendar produced a different key, so the ledger treated it as a brand-new operation and returned HTTP 200 while inserting a second event into the second calendar and echoing a fresh event id.
The defect was reproduced through the real startup to HTTP path before the fix, not from a unit-level simulation.

The fix makes the reservation key `deviceID + operation + request_id`, so a request id is a stable per-device, per-operation namespace.
The target moves into the fingerprint, which binds the operation name, the target and the normalized payload together.
A reused request id with a changed target is therefore a fingerprint mismatch and returns 409, never a fresh key.
Ordinary same-target, same-body retries stay a cached 200 with exactly one insert, so idempotent retry behavior is preserved.
The rejection is durable: after a process restart over the same data directory a changed-target replay still returns 409, because the ledger persists.

### F3: a missing or empty request id bypassed the idempotency guard entirely

An absent, empty or whitespace-only request id skipped the durability ledger and returned `proceed=true`.
Two identical thermostat applies with no request id therefore issued two physical Home Assistant service calls.
The defect was reproduced through the real startup to HTTP path: a missing id returned 200 with a real provider call, a create missing an id inserted an event, and a delete missing an id deleted one.

The fix fails closed at the HTTP layer for every external mutation.
A new `requireRequestID` guard rejects an absent, empty, whitespace-only or over-long request id with HTTP 400 BEFORE any provider I/O, across calendar create, calendar update, calendar delete and thermostat apply.
The server never synthesizes an id, because a server-made id would defeat client retry identity and could turn a lost acknowledgment into a blind repeat.
`reserveOp` additionally refuses an empty id outright, so a future caller cannot silently reintroduce the gap.

## OAuth scope completion

The runtime credential loader (`RequiredCalendarScopes`) and the operator helper (`requiredScopes` in `calendar-auth`) now both request exactly four Calendar-only scopes:

- `https://www.googleapis.com/auth/calendar.events.owned`
- `https://www.googleapis.com/auth/calendar.calendarlist.readonly`
- `https://www.googleapis.com/auth/calendar.app.created`
- `https://www.googleapis.com/auth/calendar.events.readonly`

The fourth scope, `calendar.events.readonly`, is required to read events on shared calendars the account can see, including reader-only shared calendars.
The set stays Calendar-only: no gmail, drive, userinfo or openid scope is requested.
The existing user credential already carries all four grants from consent, so no new consent step is needed.
A credential carrying only the old three scopes now fails closed at load time in both the helper and the runtime, so an operator cannot serve shared calendars with a token that cannot read them.

## Focus Log provisioning gate

Focus Log remote writes are now OFF until the operator explicitly sets `interactive.focus_log_calendar`.
Before this change `FocusLogCalendar` was declared but never read, so any calendar-enabled install would start the reconciler and could create a Focus Log calendar and write focus events without an explicit opt-in.
The reconciler is wired only when `focus_log_calendar` is non-empty, and the named id is pinned through `FocusLog.SetCalendarID` so writes go only to the operator-provisioned calendar rather than a discovery-created second one.
Local Pomodoro recording is unaffected; only the remote Focus Log write is gated.

## Configuration

`config.example.yaml` now documents real Google calendar identifiers rather than dashboard nicknames, since a nickname is not a calendar id and is rejected as not allowed.
The verified identifiers are the primary calendar `zhaque.mail@gmail.com` (owner), Layla `layla.ghaznavi@gmail.com` (owner) and Akkasuddin `akkasuddin@gmail.com` (owner).
The example also documents the four-scope token requirement and the fail-closed behavior for a short-scoped token.

## Tests

All defect reproductions and fixes are enforced through the real startup to HTTP API path in `server/cmd/edisplayd/runtime_test.go`:

- `TestRuntimeCalendarCreateChangedTargetConflicts`: a reused request id against a different allowlisted calendar is 409 with no second insert.
- `TestRuntimeCalendarCreateSameTargetSameBodyReplays`: an ordinary replay is a cached 200 with exactly one insert.
- `TestRuntimeCalendarCreateChangedTargetConflictsAfterRestart`: the changed-target conflict survives a restart over the same store.
- `TestRuntimeThermostatMissingRequestIDFailsClosed`, `…EmptyRequestIDFailsClosed`, `…WhitespaceRequestIDFailsClosed`, `…OverlongRequestIDFailsClosed`: each is 400 with zero Home Assistant calls.
- `TestRuntimeCalendarCreateMissingRequestIDFailsClosed`, `TestRuntimeCalendarUpdateMissingRequestIDFailsClosed`, `TestRuntimeCalendarDeleteMissingRequestIDFailsClosed`: each is 400 with no provider I/O.
- `TestRuntimeThermostatConcurrentSameRequestIDOneWrite`: eight concurrent same-id applies produce exactly one Home Assistant call, race-clean.
- `TestRuntimeFocusLogWiringGate` and `TestRuntimeFocusLogEndToEnd`: the provisioning gate and the full real cmd-runtime to authenticated timer API to wired reconciler to restart path.

Scope enforcement is covered by `TestProvisionRejectsLegacyThreeGrant`, `TestRequiredScopesExactSet` and `TestProvisionRejectsInsufficientScopes` in `calendar-auth`, and by `TestRuntimeRequiredScopesIncludeSharedRead` and `TestRuntimeRejectsLegacyThreeGrantFile` in `internal/scribe`.

## Gate results

Run in the leased worktree from `server/` at `22576d5`:

- `gofmt -l cmd/ internal/`: clean.
- `go build ./...`: clean.
- `go vet ./...`: clean.
- `go test -count=1 ./...`: all packages ok.
- `go test -race -count=1 ./...`: all packages ok.
- `git diff --check`: clean.

## Installable artifact

A static linux/arm64 server binary was built with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` and `-trimpath` into `server/build-beta/edisplayd` in the leased worktree.

- Local `file` verification: `ELF 64-bit LSB executable, ARM aarch64, statically linked`.
- SHA-256: `cbe3e8eb3fee6b9047ffe2165f96d3111ef7263a8af52cdd91f51a18aa77002c`.
- Size: 13,803,099 bytes.
- The `server/build-beta/` directory is gitignored, so the artifact is a build output and not committed.

## What is NOT verified here

- No live Google, Home Assistant, OAuth or hass calls were made from this build; all provider interaction is against fakes.
- No Bitwarden token or real credential file was read.
- No SSH, deploy, preview or Kindle action was taken.
- The artifact has not been run on the target device; operator install and a fresh adversarial review remain out of this build's remit.

## Remaining gates before deploy

1. Fresh adversarial review of the two repairs and the scope change against this report.
2. Operator install of the `server/build-beta/edisplayd` artifact on the target host with a provisioned calendar credential.
3. Live smoke test of calendar create/update/delete and thermostat apply with a real request id, confirming one remote write per intent.
4. Explicit operator provisioning of `focus_log_calendar` before any Focus Log write is expected.
