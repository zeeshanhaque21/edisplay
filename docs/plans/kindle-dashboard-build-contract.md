# Scribe parallel build contract

The approved design is merged locally into `dev` at `b5a0e60`.
There is no remote, so publishing and GitHub tracking are blocked until the repository is identified.
These are implementation seams for the authorized build, not evidence of a deployed product.

## Ownership

| Worker | Branch | Owned implementation paths |
|---|---|---|
| Core | `feat/scribe-core` | `server/internal/dashboard/`, `server/internal/api/`, `server/internal/config/`, `server/internal/device/`, `server/cmd/edisplayd/`, `server/config.example.yaml` |
| Integrations | `feat/scribe-integrations` | `server/internal/calendar/`, `server/internal/hass/`, `server/go.mod`, `server/go.sum`, new `server/cmd/calendar-auth/` |
| Client | `feat/scribe-client` | `kindle/edisplay-kindle/`, `kindle/tests/`, new `kindle/tests/fixtures/` |

Every worker has a separate leased worktree based on the merged design.
Do not edit another worker's paths, merge branches, deploy, mutate the live preview or change real calendars/thermostats.
The coordinator will connect the standalone providers to the core API after the branches pass their own checks.

All three workers were launched through the in-session subagent tool using `omniroute/wbuddy/deepseek-v4.1-flash`.
The explicitly requested WorkBuddy route overrides the normal native Sonnet default for these workers.
Core session: `ses_eecfea194ffeOLTqopg8cPheGu`, Treehouse slot 2.
Integrations session: `ses_eecfe4428ffexTddCeHvJTKMSX`, Treehouse slot 3.
Client session: `ses_eecfdbc67ffe7Amtdhg3zSVFJ6`, Treehouse slot 4.
Each worker has a bounded implementation task, exclusive paths, mock-provider-first acceptance checks and an absolute primary-checkout report path.
Background completion is event-driven; do not poll or duplicate their owned work while they run.

## Shared HTTP contract

All device calls use the existing `Access-Token` header.
Interactive endpoints are opt-in and resolve the device from that token.
They must never accept an admin credential as a replacement for a device key.
Paths below are relative to the client's existing API base, which ends with `/api`.
Successful interactive responses use plain JSON objects; errors use `{"error":{"code":"conflict","message":"Reload the latest state."}}` without credentials or provider response bodies.
Absent providers are explicit unavailable states, never synthetic production events or temperatures.

| Method | Path | Behavior |
|---|---|---|
| GET | `/dashboard` | Current typed state for the authenticated interactive device |
| POST | `/dashboard/timer` | Start, pause, resume, stop, reset or next-session settings |
| POST | `/dashboard/trackers/check-in` | One tracker/date explicit answer, only when configured |
| GET | `/dashboard/calendar/events/{id}?calendar_id=...` | One allowlisted event, including its plain-text description |
| POST | `/dashboard/calendar/events` | Create after explicit Save |
| PATCH | `/dashboard/calendar/events/{id}` | Update selected occurrence with the saved ETag |
| DELETE | `/dashboard/calendar/events/{id}?calendar_id=...` | Delete selected occurrence after confirmation with `If-Match` |
| POST | `/dashboard/thermostat` | Apply an allowlisted mode/setpoint change and fresh readback |

Timer mutations contain `request_id`, `revision`, `action`, plus `name`, `phase`, `focus_minutes` and `break_minutes` when applicable.
Actions are `start`, `pause`, `resume`, `stop`, `reset` and `settings`.
Phases are `focus` and `break`; defaults are 25 and 5 minutes.
Responses return the updated full dashboard state so clients do not infer a successful transition.
Mutations use durable request IDs for retry safety, reject stale revisions with HTTP 409, and report unavailable integrations with HTTP 503.
No timer action starts an unattended subsequent phase.

The dashboard state has `revision`, `server_time` (RFC3339), `timezone`, `timer`, `recent_names`, `focus_log`, `calendar`, `thermostat`, `trackers`, `weather` and `picture`.
`timer` has `status` (`idle`, `running`, `paused`, `completed`), `phase`, `name`, nullable `deadline`, `remaining_seconds`, `focused_seconds`, `focus_minutes` and `break_minutes`.
`recent_names` is an ordered array of at most ten unique strings.
`focus_log` has `status`, `pending_count` and `entries`; each entry has `id`, `name`, `start`, `end`, `focused_seconds` and its actual `intervals` (`start`/`end`).
`calendar` has `status`, `calendars` and `events`.
Each calendar has `id`, `name`, `writable`; each event has `id`, `calendar_id`, `name`, `description`, `start`, `end`, `all_day`, `etag`, `recurring_event_id` and `writable`.
Timed event bounds use RFC3339, all-day bounds use `YYYY-MM-DD` with an exclusive end date.
`thermostat` has `status`, `indoor_temperature`, `unit`, `mode`, `target`, `target_low`, `target_high`, `min_temp`, `max_temp`, `step`, `modes`, `observed_at` and `pending`.
`trackers` has `status`, `configured` and `items`; each item has `id`, `name`, nullable `days`, `due_dates` and explicit answer history.
`weather` and `picture` may be unavailable until real source data is configured; preserve the approved geometry regardless.
Keep unavailable optional fields nullable and display a clear placeholder rather than crashing or inventing values.

Calendar create/edit payloads contain `request_id`, `calendar_id`, `name`, `description`, `start`, `end`, `all_day` and an edit `etag`.
Thermostat Apply payloads contain `request_id`, `mode` and whichever target fields are valid for that mode.
Tracker check-in payloads contain `request_id`, `revision`, `tracker_id`, `date` and `on_track`.
Streak reset/increment policy, initial counts and prompt time are unconfirmed, so leave tracker configuration disabled by default and do not seed real answers.

## Provider seams

The integrations worker implements standalone Go packages with context-bound HTTP calls, injected clients and mock tests.
Expose reusable calendar list/get/create/update/delete, Focus Log provisioning/upsert and typed thermostat read/apply operations.
Do not import the concurrently created dashboard package; use provider-owned types and document the mapping in the integrations report.
The core worker initially supplies unavailable provider states and durable outbox access methods suitable for coordinator wiring.
Provider callbacks must not run under the durable-state mutex or acknowledge an outbox item before verified remote success.
Use atomic state files, injected clocks and rollback-on-persistence-failure rather than adding a database for one device.

## Validation and delivery

First prove one representative end-to-end sample before bulk validation.
Core: authenticate, start/pause/resume/stop and recover the same ledger through reopen/restart using local fake providers.
Integrations: one mock create/read/edit/delete plus a paused focus interval upsert and climate Apply/readback, then broader outage/conflict coverage.
Client: target ARM build and a rendered 2480 by 1860, 16-level landscape sample exercising real callbacks against a fixture API where practical.
Host-only checks do not prove Kindle keyboard input or physical e-ink quality.
Existing Go baseline passes `go test ./...` and `go vet ./...` when run from `server/`.
Commit verified WIP on the assigned branch, with no agent co-author; pushes cannot run without a remote.
Report exact commands, tested behavior, commit SHA and remaining blockers in the assigned primary-checkout report.
Independent review and coordinator integration precede any implementation merge or deployment.
