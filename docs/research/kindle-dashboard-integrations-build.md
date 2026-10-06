# Interactive Kindle integrations build report

Status: implementation delivered on branch `feat/scribe-integrations`, local WIP commit `03f73041f2b6d95496c24fbb784a20e8e554e4a9`.
This report is the integrations worker's handoff. It is not a claim that the dashboard feature is deployed or complete.
The coordinator still has to wire these providers to the core API and outbox on a later integration branch.

## Scope and ownership

Owned implementation paths, all under the assigned worktree `server/`:

- `server/internal/calendar/` (new package).
- `server/internal/hass/climate.go`, `server/internal/hass/climate_test.go` (new files in the existing package).
- `server/internal/hass/client.go` (added the cache-invalidation seam only; existing behaviour unchanged).
- `server/go.mod`, `server/go.sum` (added `golang.org/x/oauth2 v0.37.0`).
- `server/cmd/calendar-auth/` (new operator provision helper).

No core or client path was edited. No branch was merged. No remote operation was attempted.

## What was built

A reusable, tested provider layer with context-bound HTTP calls, injected clients and mock tests, exposing standalone provider-owned types:

- Google Calendar REST client used through an injected `*http.Client` whose transport carries an `oauth2.TokenSource`.
- Focus Log provisioning and upsert with deterministic Google-valid event IDs and correlation metadata.
- Home Assistant climate control on the existing `hass.Client` seam, kept separate from `PublishState` telemetry.
- A calendar-auth provision helper that verifies the resulting account and scopes, and never runs consent or copies the Mac token store.

No broad Google API SDK and no `gws` CLI is used at runtime.
The core dashboard package is not imported; all types are provider-owned and mapped to the shared contract below.

## Exact tested commands

Run from the assigned worktree's `server/` directory:

```
rtk proxy go test ./...
rtk proxy go vet ./...
rtk proxy go test -race ./...
```

Observed results at `03f7304`:

- `go test ./...` passes: `internal/calendar`, `internal/hass`, `internal/api`, `internal/config`, `internal/device`, `internal/render` all ok; `cmd/calendar-auth`, `cmd/edisp`, `cmd/edisplayd`, `internal/ui` have no test files.
- `go vet ./...` reports nothing.
- `go test -race ./...` passes with no data races.
- The calendar and hass packages contain 42 passing tests, including 5 preserved baseline `hass` tests (`TestStateCachedAndErrors`, `TestUnauthorizedBacksOff`, `TestTemplateAndError`, `TestHistoryResamplesAndSkipsUnavailable`, `TestPublishAndConfig`).

Representative sample was run first, before the broader suites:

```
rtk proxy go test ./internal/calendar/ -run TestRepresentativeEndToEndMock -count=1 -v
```

## Representative mock end-to-end evidence

`TestRepresentativeEndToEndMock` drives one flow against local fakes only, with no live Google, Home Assistant or OAuth call:

- Calendar create, then read back, then edit with the read ETag, then delete.
- Description `"<p>sync</p>"` is returned as plain text `"sync"`.
- Two focus intervals around a pause are upserted into the Focus Log as two distinct segments.
- A retry of the first segment reconciles to the existing event rather than duplicating, and the Focus Log holds exactly two segments afterward.
- Thermostat Apply of heat at 68 degrees Fahrenheit returns confirmed readback (mode `heat`, target `68`) and sends exactly one service payload `{entity_id, temperature: 68, hvac_mode: heat}`.

## Provider signatures

### package `calendar` (server/internal/calendar)

```
type Event struct { ID, CalendarID, Name, Description, Start, End string; AllDay bool; ETag, RecurringEventID string; Writable bool; Location, Status string }
type Calendar struct { ID, Name string; Writable bool }
type AccessRole string   // RoleOwner, RoleWriter, RoleReader, RoleFreeBusy
func (r AccessRole) CanWrite() bool
type EventInput struct { Name, Description string; Start, End time.Time; AllDay bool }
type FocusInterval struct { SegmentID, Name string; Start, End time.Time; FocusedSeconds int; SessionID string }
type ListOptions struct { TimeMin, TimeMax, TimeZone string }
type UpsertResult struct { EventID string; Created, Reconciled bool }

func New(hc *http.Client) (*Client, error)
func NewWithBase(base string, hc *http.Client) (*Client, error)
func (c *Client) ListCalendars(ctx) ([]Calendar, error)
func (c *Client) AccessRoleOf(ctx, calendarID) (AccessRole, error)
func (c *Client) ListEvents(ctx, calendarID, ListOptions) ([]Event, error)
func (c *Client) GetEvent(ctx, calendarID, eventID) (Event, error)
func (c *Client) CreateEvent(ctx, calendarID, EventInput) (Event, error)
func (c *Client) UpdateEvent(ctx, calendarID, eventID, etag, EventInput) (Event, error)
func (c *Client) DeleteEvent(ctx, calendarID, eventID, etag) error

func NewFocusLog(c *Client) *FocusLog
func (f *FocusLog) Ensure(ctx) (string, error)
func (f *FocusLog) CreateCalendar(ctx) (string, error)
func (f *FocusLog) CalendarID() string
func (f *FocusLog) Upsert(ctx, FocusInterval) (UpsertResult, error)
func DeterministicEventID(segmentID string) (string, error)

func Normalize(Event, *time.Location) (Event, error)
func DayBounds(at time.Time, loc *time.Location) (start, end time.Time)
func SpansMidnight(Event, *time.Location) bool
func SortEvents([]Event, *time.Location)

var ErrUnauthorized, ErrForbidden, ErrConflict, ErrNotFound
type StatusError struct { Code int; Op, Snippet string }
func (e *StatusError) Temporary() bool
```

### package `hass` (server/internal/hass/climate.go)

```
type ClimateFeatures int   // FeatureTargetTemperature, FeatureTargetTemperatureRange, ...
type ClimateState struct { EntityID, Mode, Unit string; CurrentTemp, Target, TargetLow, TargetHigh *float64; MinTemp, MaxTemp, Step float64; Modes []string; Features ClimateFeatures; ObservedAt time.Time }
func (s ClimateState) Supports(ClimateFeatures) bool
func (s ClimateState) SupportsMode(string) bool
type ClimateTarget struct { Mode string; Target, TargetLow, TargetHigh *float64 }
type ClimateOutcome struct { Requested ClimateTarget; State ClimateState; Pending bool; ReadbackError error }

func NewClimate(c *Client, entityID string) *Climate
func (cl *Climate) EntityID() string
func (cl *Climate) State(ctx) (ClimateState, error)
func (cl *Climate) Invalidate()
func (cl *Climate) Apply(ctx, ClimateTarget) (ClimateOutcome, error)
```

### command `calendar-auth` (server/cmd/calendar-auth)

```
go run ./cmd/calendar-auth -credentials <client.json> -out <token.json> [-account <email>] [-port 8790] [-print-url-only]
```

## Mapping to the shared JSON contract

The contract lives in `docs/plans/kindle-dashboard-build-contract.md`. Provider-owned types map as follows; the coordinator maps these into the core dashboard state and action handlers.

| Contract field | Provider source |
|---|---|
| `calendar.status` | unavailable when no client configured; else `ok` |
| `calendar.calendars[].id` | `calendar.Calendar.ID` |
| `calendar.calendars[].name` | `calendar.Calendar.Name` |
| `calendar.calendars[].writable` | `calendar.Calendar.Writable` (owner or writer) |
| `calendar.events[].id` | `calendar.Event.ID` (the occurrence instance ID) |
| `calendar.events[].calendar_id` | `calendar.Event.CalendarID` |
| `calendar.events[].name` | `calendar.Event.Name` |
| `calendar.events[].description` | `calendar.Event.Description` (already plain text) |
| `calendar.events[].start` / `.end` | `calendar.Event.Start` / `.End` after `Normalize` (RFC3339 timed, `YYYY-MM-DD` all-day with exclusive end) |
| `calendar.events[].all_day` | `calendar.Event.AllDay` |
| `calendar.events[].etag` | `calendar.Event.ETag` (send back as `If-Match`) |
| `calendar.events[].recurring_event_id` | `calendar.Event.RecurringEventID` |
| `calendar.events[].writable` | `calendar.AccessRoleOf(...).CanWrite()` for that event's calendar |
| create/edit payload `calendar_id, name, description, start, end, all_day` | `calendar.EventInput` fields |
| `focus_log.entries[].intervals` (`start`/`end`) | `calendar.FocusInterval.Start` / `.End`, one per active segment |
| `focus_log.entries[].id` | `calendar.FocusInterval.SegmentID` (correlation key) |
| `focus_log.pending_count` | core outbox count; provider reports `UpsertResult.Created`/`Reconciled` as verified success |
| `thermostat.status` | unavailable when unconfigured; else `ok` |
| `thermostat.indoor_temperature` | `hass.ClimateState.CurrentTemp` |
| `thermostat.unit` | `hass.ClimateState.Unit` |
| `thermostat.mode` | `hass.ClimateState.Mode` |
| `thermostat.target` | `hass.ClimateState.Target` (single setpoint modes) |
| `thermostat.target_low` / `.target_high` | `hass.ClimateState.TargetLow` / `.TargetHigh` (heat_cool) |
| `thermostat.min_temp` / `.max_temp` / `.step` | `hass.ClimateState.MinTemp` / `.MaxTemp` / `.Step` (from live attributes) |
| `thermostat.modes` | `hass.ClimateState.Modes` |
| `thermostat.observed_at` | `hass.ClimateState.ObservedAt` |
| `thermostat.pending` | `hass.ClimateOutcome.Pending` (true when readback did not confirm) |
| thermostat Apply payload (`request_id, mode, target fields`) | `hass.ClimateTarget` (request_id is core's; the provider validates, applies once and reads back) |

Contract note: the provider treats `hours`-crossing and all-day boundaries per the contract, and never synthesises production events or temperatures; an unavailable provider maps to an explicit unavailable state.

## Behaviour guarantees covered by tests

Calendar:

- Account and calendar access roles: only owner/writer calendars are writable; a reader calendar is never writable.
- Pagination: `ListEvents` follows `nextPageToken` across pages.
- Recurring instances: `ListEvents` sets `singleEvents=true` and `orderBy=startTime`.
- All-day exclusive end: an all-day event keeps `YYYY-MM-DD` bounds; a missing end defaults to start plus one day.
- DST: `DayBounds` returns a 25-hour day at the fall transition, 23 hours at the spring transition, and 24 hours otherwise, always bound to local midnight.
- Midnight crossing: an event starting before local midnight is returned by the day query and flagged by `SpansMidnight`.
- Plain text: HTML tags are stripped and entities unescaped; escaped literal tags remain literal.
- ETag and conflict: updates and deletes require an ETag; a stale `If-Match` returns `ErrConflict` (HTTP 412), never a silent overwrite.
- Safe bounded fields: create and edit send only name, description and times; PATCH preserves unrelated source fields.

Focus Log:

- Find-or-create without duplicates: an already tagged calendar is adopted on a later run, a fresh instance after a restart does not create a second calendar, and a read-only calendar named "Focus Log" is never adopted.
- Deterministic Google-valid IDs: the same segment always maps to the same lowercase base32hex ID within the 5 to 1024 character range.
- Ambiguous timeout and duplicate response: a retried segment reconciles to the existing event only after its correlation metadata is read back and matched; concurrent retries of one segment still leave exactly one event.
- Outage: a transient 5xx surfaces as a temporary `StatusError` so the durable outbox retains the item, and a later retry succeeds without duplicating.
- Non-focus collision: a conflicting ID owned by a non-focus event is an error, never a false success.

Climate:

- Correct service payloads: single target uses `set_temperature` with `temperature`; a mode change adds `hvac_mode`; `off` uses `set_hvac_mode` with no setpoint; `heat_cool` sends paired low/high.
- Fresh-attribute validation: unsupported modes, out-of-bounds values, non-step values and wrong setpoint shapes are rejected before any service call.
- Bounds and step come from the live entity, never hardcoded.
- Cache invalidation: an Apply readback never serves the pre-apply cached mode.
- Honest states: a readback that does not confirm reports `Pending`, and an unreadable state reports `ReadbackError` and never claims applied.
- No blind repeat: an ambiguous service failure surfaces as an error and produces exactly one write, never a retry.

## Provisioning and live blockers

Remaining blockers, stated explicitly:

- Google Calendar OAuth consent has not run. `cmd/calendar-auth` is implemented but was not executed, no consent was performed, and the Mac's Google token store was not read or copied.
- No Google client credentials JSON and no token file exist on the server. The runtime client requires an injected `*http.Client` carrying an `oauth2.TokenSource`; wiring that to a loaded token file is a coordinator and provisioning step, not part of this provider layer.
- The Home Assistant token was not read, printed or written. `NewClimate` was exercised only against a local fake; no real thermostat write was made.
- No `go.sum` entry beyond `golang.org/x/oauth2` (and its transitive `x/sys`, `x/text`, `x/image`, `yaml.v3`) was added; the heavy `golang.org/x/oauth2/google` package and the Google API SDK were deliberately avoided.
- The Focus Log calendar and event IDs are deterministic by construction but have not been exercised against the live Google API.
- No git remote is configured, so no push, PR or GitHub tracking issue was created. Commit `03f7304` is local WIP on `feat/scribe-integrations` only.
- The providers are not yet wired to the core dashboard state, the durable outbox or the HTTP action endpoints. The coordinator performs that integration on a later branch. Provider callbacks are written to be called outside the durable-state mutex and only to mark success after verified remote success.

## Verification limitations

- All provider tests use local `httptest` fakes. No live Google Calendar or Home Assistant call was made.
- The operator provision helper prints to a console and was code-reviewed and built, not run end to end because that requires Google client credentials and a human consent step.
- `staticcheck` is not installed on this machine, so that extra linter was not run; `go vet` was run and is clean.
