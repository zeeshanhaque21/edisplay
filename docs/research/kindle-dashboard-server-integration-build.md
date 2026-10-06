# Kindle dashboard server integration build

## Scope and status

This report covers the server integration pass that connects the reviewed Calendar and Home Assistant climate providers to the authenticated, allowlisted interactive Scribe dashboard routes, and connects the durable Focus Log outbox to deterministic per-active-interval provider operations.

Implementation branch: `feat/scribe-dashboard` in the leased Treehouse worktree.
Combined baseline: `b02346f` from reviewed core `522b9e5` and reviewed provider `70cfbce`.
Integration commit: `44100aa` ("feat(scribe): wire real Calendar and HA providers with a durable Focus Log outbox"), with formatting-only follow-up `1310ca5`.
No remote is configured, so no push, PR or GitHub issue was created.
Status: server integration complete and locally verified; release gates below remain open.

## What was built

### New package `server/internal/scribe`

A single new package holds the two runtime pieces and nothing else.

`adapter.go` implements `api.CalendarProvider` and `api.ThermostatProvider` over `calendar.Client` and `hass.Climate`.
It maps provider-owned types onto the shared dashboard DTOs.
It re-derives the caller's write role freshly on the server before every mutation, so a reader can never write and a calendar removed from the account cannot be edited.
It enforces the server-side calendar allowlist and the single configured climate entity; a calendar off the allowlist is a forbidden conflict before any provider call.
It derives a deterministic event id from a caller request id so a create retry after an ambiguous transport failure reconciles to the existing event instead of creating a second one.

`reconciler.go` drains each device's durable Focus Log outbox into the one owned Focus Log calendar.
One remote record is written per actual running interval; paused gaps are never intervals in the ledger, so they are excluded by construction.
The deterministic remote id is `outboxID + "@" + intervalStartUnix`, so a retry after an ambiguous failure reconciles to the same record instead of duplicating it.
A device's outbox item is acknowledged only after every interval is verified remote.
No provider call runs under a durable-store lock: `Outbox()` returns a copy, the provider call runs with no lock held, and ack/fail take the lock only to persist the result.
A failure records a sanitized message and a bounded attempt count; the reconciler never sleeps or spins, the caller controls cadence.

`credentials.go` loads a Calendar-only token file once at startup and validates it fail-closed: the file mode must be owner-only, the granted scopes must cover the exact required set, and an optional expected account must match.
It never logs, returns or exposes the token or refresh token.

`hash.go` holds the SHA-256 to base32hex helper that keeps a derived event id inside Google's caller-supplied id alphabet.

### Dashboard API wiring

`server/internal/api/dashboard.go` replaces the placeholder `providerUnavailable` handlers with real route handlers: `calendarEvent`, `calendarCreate`, `calendarUpdate`, `calendarDelete` and `thermostatApply`.
Each route authenticates the allowlisted device first, then requires an injected provider, so a nil provider is an honest 503 rather than a fake success.
A disallowed calendar id is a 403 before any provider call; a missing ETag is a 400; a provider conflict is a 409.
The GET dashboard now embeds live calendar and thermostat sections; each section degrades independently to an explicit unavailable state, and the calendar section is never blanked by one calendar's read failure.
Weather and picture remain honest placeholders until a real configured source exists.

`server/internal/api/api.go` registers the real handlers, replacing the placeholder registrations.

### Narrow provider seam changes (reported)

Two exported seams were added because the adapter semantics required them; neither touches the hardening regions the handoff reserved.

`calendar.EventInput.ID` is a caller-supplied deterministic event id used to make an ordinary create retry-safe.
It is validated against the existing `googleIDRe` and `maxGoogleIDLen` in `inputToWire` before any request is sent, so an invalid value is rejected locally.
The adapter sets it only when a request carries a request id.

`dashboard.ErrForbidden` is a new sentinel mapped by `providerErr` to HTTP 403 for allowlist and read-only rejects.

No change was made to `AccountIdentity`, to the `writeToken` helper, or to any pagination helper file or region.

### Runtime configuration and command wiring

`server/internal/config/config.go` adds interactive calendar fields: `calendar_credential`, `calendar_client_id`, `calendar_client_secret`, `calendar_account`, `calendar_api_base` and `reconcile_interval_seconds`.
Validation refuses a partial client id/secret pair and an out-of-range interval, and empty values everywhere are the honest "not wired" state.
`server/config.example.yaml` documents the block and stays disabled by default.

`server/cmd/edisplayd/main.go` builds the adapter and reconciler through `wireScribe`, installs the providers via `SetProviders`, and drains the outbox on the existing slow ticker at the configured interval.
Everything is off by default: with no calendar credential the calendar provider is never constructed, and with no configured Home Assistant and climate entity the thermostat provider is never constructed.
A credential that fails validation leaves the calendar unwired rather than half-wired.

### R1 persistence fix carried on this branch

The core repair finding R1 was completed here: `dashboard.Store.SnapshotWithError()` rolls the in-memory state back to the pre-read state when a read-triggered natural expiry cannot be persisted, and rebuilds the returned view from that restored state without re-applying the transition.
The `dashboardState` handler returns 503 on a persist failure so a GET never answers 200 with a body the disk does not hold.
The previous code recomputed the view from the restored state through `snapshotLocked`, which re-ran the reconcile and re-enqueued the rolled-back outbox item; a new read-only `buildViewLocked` split fixes that, and the pre-existing `TestExpiryPersistFailureRollsBack` passes again.

## Verification

All commands were run from `server/` on the leased worktree at commit `1310ca5`, which is `44100aa` plus one formatting-only follow-up.

- `go build ./...`: clean.
- `go vet ./...`: clean.
- `go test -count=1 ./...`: all packages pass.
- `go test -race -count=1 ./...`: all packages pass.
- `gofmt -l` on files this work created or changed: clean.
- `git diff --check`: clean.

`gofmt` first flagged two files in the integration commit, `internal/api/api.go` and `internal/api/dashboard.go`.
Both misalignments were introduced by field additions in that commit, so they were fixed in `1310ca5` ("style(api): gofmt align const and ThermostatWrite field blocks").
Two other files in the package, `internal/dashboard/store_test.go` and `internal/device/device.go`, are also unformatted, but they were already unformatted at baseline `b02346f` and this work does not touch them, so they are left as found.

### The representative end-to-end sample

`server/internal/scribe/endtoend_test.go` is the required sample, run before the broad suites.
It drives the real `Adapter` and real `Reconciler` over the real `calendar.Client` and a real file-backed `dashboard.Store`, against a fake Google Calendar that speaks the true HTTP wire shapes.

The sample proves, in order:

1. a start, pause, resume and natural expiry banks exactly two running intervals (one either side of the pause) with the 10-minute pause preserved only as a gap, and the recorded running total equals the 25-minute focus budget, not the wall-clock time after the resume;
2. natural expiry banks one durable ledger entry and one outbox item with no device poll;
3. the reconciler writes one remote record per running interval (two inserts for two intervals), acknowledges the item only after every interval is verified remote, and a subsequent pass writes nothing new;
4. reopening the same files after a restart shows an empty outbox and an unchanged remote event count, so the acknowledged item neither reappears nor is lost;
5. calendar create, update and delete round-trip through the adapter with ETags, a stale ETag is `dashboard.ErrConflict`, and a read-only or off-allowlist calendar is `dashboard.ErrForbidden`;
6. thermostat Apply issues exactly one Home Assistant service write and returns a fresh readback;
7. a missing, under-scoped, wrong-account or world-readable credential is refused, so the calendar is never wired with a credential that cannot safely act.

`server/internal/api/provider_routes_test.go` adds the HTTP route discipline over the shared interactive harness with a local fake provider: device-key and allowlist gating, a disallowed calendar as 403 before any provider call, a missing ETag as 400, a provider conflict as 409, a nil provider as honest 503, and honest unavailable GET sections for calendar, thermostat, weather and picture.

## Undone work and blockers (reported explicitly)

- Runtime credential provisioning was not performed. No live Google OAuth consent was run and no Home Assistant credential was transferred, per the release gates. The real token file used in tests is a fake constructed in-process.
- No live Google Calendar, Home Assistant, OAuth or secret-manager call was made; there is no live end-to-end run against real services.
- Tracker check-ins remain disabled by default and were not enabled; the tracker configuration stays off, and no initial counts or prompt time were seeded.
- Weather and picture remain honest unavailable placeholders; no real configured source was added.
- No remote is configured, so no push, PR, GitHub issue, merge or lease return was performed.
- The native client remains unaccepted and unmerged; the server integration pass did not alter it, and no shared-contract mismatch was found.

## Files changed

- `server/internal/scribe/` (new): `adapter.go`, `credentials.go`, `hash.go`, `reconciler.go`, `endtoend_test.go`.
- `server/internal/api/dashboard.go`, `server/internal/api/api.go`, `server/internal/api/provider_routes_test.go` (new).
- `server/internal/calendar/client.go`, `server/internal/calendar/types.go`.
- `server/internal/dashboard/store.go`.
- `server/internal/config/config.go`, `server/config.example.yaml`.
- `server/cmd/edisplayd/main.go`.
