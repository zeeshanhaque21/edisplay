# Independent review: interactive Kindle integrations provider layer

Verdict: PASS with findings for the standalone provider layer, not permission to provision or deploy.
The independent reviewer reported no Critical or High findings, two Medium findings, three Low findings and three additional observations.
The coordinator persisted this report from the reviewer's inline completion receipt because its read-only tool policy rejected document and probe-test writes.
The commands below were independently executed by the reviewer, not rerun by the coordinator.
OAuth provisioning remains blocked until M1 and M2 are repaired and reviewed.

## Scope and method

Worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/3/edisplay`.
Branch: `feat/scribe-integrations`.
Reviewed commit: `03f73041f2b6d95496c24fbb784a20e8e554e4a9`.
Reviewer session: `ses_eecea04efffeFeQQ9LsAsTa5ZH`.
The reviewer observed a clean worktree before and after validation.

Reviewed all new Calendar source and tests, `hass/climate.go`, `climate_test.go`, the existing HA client's cache invalidation seam, `cmd/calendar-auth/main.go`, `go.mod` and `go.sum`.
Compared these artifacts with the canonical build contract and provider builder report.
No branch graph existed; the reviewer used targeted source reads rather than indexing the branch.
Adjacent worker activity does not itself prevent a separate graph index, so this is a disclosed tool-discipline limitation rather than a justified technical restriction.
The reviewer reported a missing `./HTMLParser` module in the context-mode fetch tool and used websearch for external OAuth corroboration.
No additional probe tests could be written because the reviewer harness rejected edits.

## Independently executed checks

Commands ran from the assigned worktree's `server/` directory.

```sh
rtk proxy go test -count=1 -run TestRepresentativeEndToEndMock ./...
rtk proxy go test ./...
rtk proxy go vet ./...
rtk proxy go test -race ./...
rtk proxy go build ./...
rtk proxy gofmt -l internal/calendar internal/hass/climate.go cmd/calendar-auth
rtk proxy go test ./internal/calendar/ ./internal/hass/ -v
rtk git status --porcelain
```

Representative mock, full tests, race tests and build passed.
Vet and formatting checks produced no findings.
Calendar and HA packages had 42 passing tests, independently corroborating the builder's count.
No tracked files changed.

## Representative deliverable

`TestRepresentativeEndToEndMock` uses two local `httptest` servers for Google Calendar v3 and HA.
It exercises create, read, edit with the returned ETag and delete, including HTML-description conversion to plain text.
It provisions Focus Log, upserts two intervals separated by a pause, retries the first interval and verifies two distinct events.
It applies a 68 F heat target against fake HA, verifies fresh readback and exactly one service payload containing `entity_id`, `temperature` and `hvac_mode`.
This is a genuine mock end-to-end deliverable, not live Google, HA or physical Kindle validation.

## Coordinator mapping gates

1. The provider lists all visible calendars; the core must filter to `primary`, `layla.ghaznavi@gmail.com` and `akkasuddin@gmail.com` before exposing data or allowing actions.
2. `Event.Writable` is not populated by `toEvent`; the coordinator must derive permission from `AccessRoleOf(...).CanWrite()` rather than trusting that field or client input.
3. Provider create/update/delete do not independently re-check the access role; the core must gate each write using the configured allowlist and fresh server-side role information.
4. Ordinary-event request-ID replay protection is a durable core responsibility; the provider itself is stateless except for deterministic Focus Log behavior.
5. Provider calls are blocking operations without internal mutexes; invoke them outside the durable-store lock and acknowledge outbox records only after verified remote success.

The reviewer verified the public provider signatures against the builder report.
Use [the builder report](kindle-dashboard-integrations-build.md) for the complete signature inventory and field mapping.

## Findings

### M1: account verification cannot succeed with the declared Calendar-only scopes

Locations: `server/cmd/calendar-auth/main.go:49-53`, `:130` and `:251-275`.
Declared scopes are `calendar.events.owned`, `calendar.calendarlist.readonly` and `calendar.app.created`.
Account verification calls `https://www.googleapis.com/oauth2/v3/userinfo`, which requires identity/email authorization not granted by those Calendar-only scopes.
The source mismatch and external references support this finding; live consent was deliberately not run.
Provisioning fails closed rather than creating an account-verified token.
Repair account verification through a reliable Calendar-authorized identity seam without silently requesting broader scopes.

### M2: missing granted scopes are treated as fully verified

Locations: `main.go:121`, `:126` and `:243-248`.
When the token response omits `scope`, `splitScopes` substitutes the requested scopes.
Consequently `verifyScopes` accepts inferred grants rather than verified grants.
Reject unknown grants or independently verify them before persisting a usable credential.

### L1: Focus Log discovery adopts substring marker matches

Locations: `server/internal/calendar/client.go:126` and `focuslog.go:93-103`.
`strings.Contains(description, focusLogDiscoveryKey)` can adopt an unrelated writable calendar whose description merely contains `edisplayFocusLog`.
Use an exact owned marker and preserve safe find-or-create behavior.

### L2: caller must supply exclusive all-day end dates

Locations: `client.go:374-377` and `normalize.go:43-50`.
Create sends the caller's end unchanged; read normalization supplies a missing end as start plus one day.
The shared contract already requires an exclusive all-day end.
The coordinator and client must supply it correctly, and invalid zero-length bounds should be rejected rather than silently adjusted.
This is a boundary-validation concern, not evidence that a correctly supplied exclusive end is mishandled.

### L3: unnecessary empty query values in AccessRoleOf

Location: `client.go:234-235`.
An empty `url.Values` is passed to a helper that correctly omits an empty query string.
This is a clarity nit, not a functional defect.

### Additional observations

- A timed event with an empty end produces a parse error; impact was not independently probed, and normal Google timed events include an end.
- Climate Apply performs one service write and context-bound readback; `TestClimateApplyDoesNotRepeatAfterTimeout` passed, so this is confirmed correct behavior, not a finding.
- Degenerate reported climate limits of both zero or a zero step bypass the corresponding validation; the reviewer did not prove live impact, so missing-attribute handling requires a targeted test rather than an asserted production defect.

## Verified rubric coverage

Calendar requests propagate contexts, bound bodies to 4 MiB and limit pagination to 40 pages.
URLs escape calendar/event IDs and errors omit credential-bearing response bodies.
Calendar roles are sourced from API access-role metadata; readers are not writable.
Today queries expand recurring instances, preserve all-day exclusive ends and account for 23/25-hour local DST days.
CRUD restricts mutable fields, uses ETags, maps conflicts and preserves unrelated fields through PATCH.
There are no series, ACL or invitation operations.
Focus Log uses deterministic Google-compatible IDs and verifies correlation on ambiguous retries rather than overwriting collisions.
Concurrent retry tests passed under the race detector.
Climate validation rejects unsupported modes, malformed shapes, non-finite values and unsupported bounds/steps before service writes.
Heat/cool use single targets, heat_cool requires ordered paired targets and off is mode-only.
Readback bypasses cached state; pending or unreadable results do not claim confirmed success.
Existing HA cache/auth behavior remains covered by baseline tests.

## Unresolved release gates

No OAuth consent, client credentials or token file exist.
M1 must be repaired before account-verified provisioning can work, and M2 before claiming verified grants.
Runtime still requires a token-source-backed HTTP client and coordinator API/outbox adapters.
The HA token was not read or transferred and no real thermostat changes occurred.
No live Focus Log writes or physical Kindle tests ran.
There is no Git remote, so this is local WIP without a push, PR or issue.
The reviewer performed no source edit, commit, merge, lease return or live provider action.
