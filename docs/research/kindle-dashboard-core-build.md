# Interactive Scribe core build report

Branch: `feat/scribe-core`, based on `b5a0e60`.
Worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/2/edisplay`.
This documents the core worker's owned surface only: the durable dashboard store and the device-scoped interactive HTTP API.
It is not evidence of a deployed product or a completed physical Kindle client.

## Commits

- `b48cbc0` feat(scribe): durable dashboard store with timer, ledger, outbox, trackers.
- `18364f5` feat(scribe): device-scoped interactive dashboard API with opt-in allowlist.
- `817c269` test(scribe): http+durable expiry, tracker restart and rate-limit coverage.

No remote is configured, so nothing was pushed and no GitHub issue was filed.

## Owned changed paths

- `server/internal/dashboard/store.go` and `store_test.go` (new package).
- `server/internal/api/dashboard.go` and `dashboard_test.go` (new interactive surface).
- `server/internal/api/api.go` (routes, Server fields, setup guard).
- `server/internal/config/config.go` and `config_test.go` (opt-in `interactive` block).
- `server/internal/device/device.go` (exported `ValidID`).
- `server/cmd/edisplayd/main.go` (reconcile ticker wiring).
- `server/config.example.yaml` (documented, commented interactive block).

No changes were made to `go.mod`, `go.sum`, `server/internal/calendar/`, `server/internal/hass/`, `server/cmd/calendar-auth/`, or anything under `kindle/`.

## What was implemented

Durable store (`server/internal/dashboard`):
- Clock-injected timer state machine with `start`, `pause`, `resume`, `stop`, `reset` and `settings`.
- Pauses stop accumulation; expiry stops at the stored deadline and then waits for an explicit next action, never starting a subsequent phase unattended.
- Stop/reset preserves elapsed focus activity as an early-stopped ledger entry instead of deleting it.
- Actual active focus intervals are recorded as separate segments, so paused gaps never appear as worked time.
- Absolute expiry plus `Reconcile` lets a timer expire independently of any Kindle poll, including after a restart.
- Durable mutation `revision`; stale revisions return `ErrStaleRevision` (HTTP 409). Durable `request_id` list gives retry-safe idempotency.
- 10-entry unique LRU of session names, updated only when a focus session starts.
- Serialized mutations, atomic temp-file plus rename, and in-memory rollback when persistence fails.
- Durable outbox queued before any sync attempt, with deterministic ids, acknowledged only after verified success.
- Tracker state for SPAA, Edge and Lying keyed by tracker id and local calendar date, separate answers, pending unanswered dates, no inferred answers.

Config (`server/internal/config`):
- Opt-in `interactive` block: `enabled`, `devices` allowlist, `climate_entity`, `calendars`, `focus_log_calendar`, `trackers`, `focus_minutes`, `break_minutes`, `tracker_check_ins`, `tracker_prompt_time`.
- Disabled by default. `tracker_check_ins` requires an explicit `tracker_prompt_time`; `initial_days` stays nil until confirmed.
- Validation rejects an empty allowlist, invalid or duplicate ids, out-of-range durations and a malformed prompt time.

API (`server/internal/api`):
- `GET /api/dashboard`, `POST /api/dashboard/timer`, `POST /api/dashboard/trackers/check-in`.
- Calendar and thermostat routes exist but answer explicit `503 unavailable` until a real provider is injected; they still enforce authentication and the allowlist first.
- Device identity resolves from the `Access-Token` key plus the device allowlist; no caller-supplied target id and no admin credential substitution.
- `/api/setup` refuses to return a key for an interactive-allowlisted device.
- Bounded body (`32 KiB`) with unknown-field rejection, per-device rate limiting, and the shared error envelope `{"error":{"code","message"}}` without credentials or provider bodies.

## Provider seams for the coordinator

- `api.CalendarProvider` and `api.ThermostatProvider` are narrow interfaces injected into the Server.
- `dashboard.Store.Outbox()`, `AckOutbox(id, remoteEventID)` and `FailOutbox(id, errMsg)` expose durable ledger/outbox access for calendar sync wiring.
- Provider callbacks must not run under the state lock and must call `AckOutbox` only on verified remote success.
- Until wiring, `dashboardResponse` substitutes explicit unavailable states for `calendar`, `thermostat`, `weather` and `picture`.

## JSON/API contract notes

- `GET /api/dashboard` returns `revision`, `server_time` (RFC3339), `timezone`, `timer`, `recent_names`, `focus_log`, `calendar`, `thermostat`, `trackers`, `weather`, `picture`.
- `timer` carries `status`, `phase`, `name`, nullable `deadline`, `remaining_seconds`, `focused_seconds`, `focus_minutes`, `break_minutes`.
- `focus_log` carries `status`, `pending_count`, `entries`; each entry has `id`, `name`, `start`, `end`, `focused_seconds`, `intervals`.
- `trackers` carries `status`, `configured` (false until confirmed) and `items`; each item has `id`, `name`, nullable `days`, `due_dates`, `answers`.
- Timer payloads carry `request_id`, `revision`, `action`, plus `name`/`phase`/`focus_minutes`/`break_minutes` when applicable.
- Tracker payloads carry `request_id`, `revision`, `tracker_id`, `date`, `on_track`.
- Mutations return the full dashboard state; conflicts use HTTP 409, unavailable integrations use HTTP 503.

## Runnable exact tests

From the worktree `server/` directory:

```
rtk proxy go vet ./...
rtk proxy go test ./...
rtk proxy go test -race ./...
rtk proxy go test ./internal/dashboard/ -v
rtk proxy go test ./internal/api/ -run "ExpiryRecovery|TrackersCheckInPersists|TimerEndToEnd" -v
```

## End-to-end result

- `go vet ./...`: clean.
- `go test ./...`: all packages pass.
- `go test -race ./...`: all packages pass.
- `TestTimerEndToEndHTTP` authenticates as the Scribe key, drives start/pause/resume/stop over real HTTP, confirms one ledger entry with the paused gap excluded, verifies the state file exists on disk, then reopens a fresh server over the same data dir and confirms the ledger survived the restart.
- `TestExpiryRecoveryWithoutPolling` starts a timer, advances the injected clock past the deadline with no client reads, runs the reconcile path, and confirms `completed` with 1500 focused seconds.
- `TestTrackersCheckInPersistsAcrossRestart` records one SPAA answer, confirms a duplicate does not count twice, restarts the server, and confirms the single answer survived.
- `TestDashboardRequiresAllowlist` and `TestSetupRefusesInteractiveKey` prove unauthorized and non-allowlisted keys cannot reach `/api/dashboard` and that setup never leaks an interactive key.

## Limitations and blockers

- Calendar and thermostat are explicit unavailable states; no real provider is wired and no live HA or Google write was attempted. Provider wiring is the coordinator's follow-up.
- Weather and picture are unavailable placeholders until real sources are configured.
- Tracker check-ins are disabled by default and the counters report nil days; initial counts, prompt time and reset policy remain unconfirmed by the user and were not assumed.
- A reconcile ticker runs only when `interactive.enabled` is true; the deployed moonscape container is not reconfigured here.
- No physical Kindle client, e-ink rendering or on-device keyboard path was exercised; that is the client worker's scope.
- No commit was made to `dev`/`main`, no branch merged, no lease returned.

## Report location

Canonical path: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/docs/research/kindle-dashboard-core-build.md`.
