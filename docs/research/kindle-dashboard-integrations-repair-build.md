# Repair build: review findings for the interactive Kindle integrations provider layer

Status: repairs complete and locally committed for the standalone provider layer.
Fresh independent review required before provisioning or coordinator wiring.
Nothing is merged, pushed, provisioned, or deployed.
No live OAuth consent, no real calendar or thermostat write, no Google or Home Assistant network call was made.

Branch: `feat/scribe-integrations` in worktree `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/3/edisplay`.
Baseline: `03f7304` (original provider build), which the independent review assessed.
Repair commit: `70cfbce` "fix(integrations): repair review findings M1/M2/L1/L2/L3 and climate bounds".
Original review preserved at `docs/research/kindle-dashboard-integrations-review.md`.

## Method

Each finding was reproduced red first against the original source, then repaired, then re-run green.
Red receipts restore the exact pre-repair function body and run only the new test that encodes the finding.
All commands ran from the worktree's `server` directory.
The graph tools (`codebase-memory-mcp` index/search/trace) were not reachable for this isolated tree, so exploration used `grep`/`sed` and the go toolchain, matching the coordinator's stated fallback.
`ctx_fetch_and_index` remains broken (`Cannot find module './HTMLParser'`), so Google documentation verification used a plain `curl` of the Calendar v3 discovery document.

## Finding dispositions

### M1: account verification cannot succeed with the declared Calendar-only scopes - REPAIRED

Original defect: the helper verified the account by calling `https://www.googleapis.com/oauth2/v3/userinfo`, which requires an identity/email authorization the three declared Calendar scopes do not grant.
Red evidence (original source, `03f7304`):
- `grep -c userinfo /tmp/base_main.go` returned `3`.
- no `AccountIdentity` existed in the original `main.go`; identity came only from `userEmail(...)` hitting the userinfo endpoint.

Repair:
- Account identity now comes from a Calendar-authorized principal seam: the CalendarList entry whose read-only `primary` flag is true, whose `id` is the account's own primary calendar identifier (Google sets it to the account email).
- This needs only `calendar.calendarlist.readonly`, which the helper already requests. No identity, email, openid, or userinfo scope was added.
- Verified against the current Calendar v3 discovery document: `CalendarListEntry.primary` is "Whether the calendar is the primary calendar of the authenticated user" and `CalendarListEntry.id` is "Identifier of the calendar"; the `"primary"` request keyword is an alias, not an identity.
- New public seam `func (c *Client) AccountIdentity(ctx context.Context) (string, error)` in `internal/calendar/client.go`: reads `/users/me/calendarList`, requires exactly one non-deleted entry flagged primary, trims and returns its id. Fails closed on read error (no fallback identity), on zero primary entries, and on more than one primary entry.
- The provisioning flow is now driven through an injected `verifySeam { Exchange; Identity }`, so the complete mocked consent-to-credential path runs without consent or tokens.

Green evidence: `TestAccountIdentityUsesPrimaryCalendarID`, `TestAccountIdentityFailsClosedWithoutPrimary`, `TestAccountIdentityFailsClosedOnAmbiguousPrimary`, `TestAccountIdentityPropagatesReadError`, `TestProvisionFailsClosedWhenIdentityUnavailable`, `TestProvisionRejectsWrongAccount`, `TestHelperHasNoUserinfoEndpoint`, and `TestRequiredScopesAreCalendarOnly` all pass.

### M2: missing granted scopes are treated as fully verified - REPAIRED

Original defect: `splitScopes(tok, requiredScopes)` substituted the requested scopes when the token response omitted `scope`, making `verifyScopes` vacuous.
Red evidence: restoring the fallback makes `TestProvisionRejectsMissingGrantedScopes` fail with "expected failure when granted scopes are absent" and `TestProvisionRejectsMalformedScopes` fail with "expected malformed-scope rejection".

Repair:
- `splitScopes(tok *oauth2.Token) ([]string, error)` no longer takes a fallback. An absent, empty, non-string, or whitespace-only `scope` extra is a hard error, so `verifyScopes` cannot be satisfied by inference from the request.
- The permission check runs before the identity check, so an unverifiable grant never reaches account resolution and never writes a file.

Green evidence: `TestProvisionWritesVerifiedCalendarOnlyCredential`, `TestProvisionRejectsMissingGrantedScopes`, `TestProvisionRejectsInsufficientScopes`, `TestProvisionRejectsMalformedScopes`, `TestProvisionRejectsMissingRefreshToken`.

### L1: Focus Log discovery adopts substring marker matches - REPAIRED

Original defect: `ReadCalendarTag` used `strings.Contains(description, "edisplayFocusLog")`, so any writable calendar whose description merely mentioned the marker could be adopted as the Focus Log.
Red evidence: with the substring matcher restored, `TestFocusLogEnsureNeverAdoptsSubstringMarker` fails with "adopted a calendar by marker substring instead of the exact line".

Repair:
- Provisioning writes the exact line `Marker: edisplayFocusLog` (constant `focusLogMarkerLine`), and `ReadCalendarTag` now requires a line whose `TrimSpace` equals that exact line.
- Writable ownership, no-duplicate re-provisioning, deterministic active-interval event IDs, and verified remote collision reconciliation are unchanged and still passing.

Green evidence: `TestFocusLogEnsureNeverAdoptsSubstringMarker`, `TestFocusLogEnsureFindsExistingTagged`, `TestFocusLogEnsureCreatesWhenMissing`, `TestFocusLogEnsureNeverAdoptsReadOnlyByName`, `TestFocusLogUpsertReconcilesAfterAmbiguousTimeout`, `TestFocusLogUpsertRejectsNonFocusCollision`.

### L2: all-day end is an exclusive contract boundary - REPAIRED

Original defect: a zero-length all-day range (`end == start`) or an inverted range was accepted unchanged, and only a missing end was defaulted.
Red evidence: against the original `Normalize`, `TestNormalizeAllDayRejectsZeroLength` fails with "expected rejection of zero-length all-day range (end == start)" and `TestNormalizeAllDayRejectsInverted` fails with "expected rejection of inverted all-day range (end before start)".

Repair:
- `Normalize` now rejects a malformed start or end date, a zero-length range, and an inverted range before returning, so no caller can persist a degenerate all-day bound.
- A caller-supplied correct exclusive end is returned unchanged; the code never adds a day to an already-correct exclusive end.
- An absent end still defaults to a single day (start + 1), preserving the display contract.

Green evidence: `TestNormalizeAllDayRejectsZeroLength`, `TestNormalizeAllDayRejectsInverted`, `TestNormalizeAllDayRejectsMalformedBounds`, `TestNormalizeAllDayExclusiveEndUnchanged`, `TestNormalizeAllDayKeepsExclusiveEnd`, `TestNormalizeAllDaySingleDayGetsExclusiveEnd`.

### L3: unnecessary empty query values in AccessRoleOf - REPAIRED (no behavior change)

`AccessRoleOf` now passes `nil` for the query instead of an empty `url.Values{}`; the request is identical. Existing role tests pass unchanged.

## Additional observation: degenerate climate attributes - RESOLVED with tests

The reviewer could not write probe tests, so this was unproven. It is now tested and fail-closed control is decided.
Repair:
- New `func (s ClimateState) BoundsKnown() bool` reports whether usable min/max limits were supplied.
- `checkBounds` fails closed when limits are unknown (both min and max are 0, as Home Assistant reports when it cannot supply them) or inverted (min greater than max), refusing to send an unvalidatable setpoint.
- A missing step is not fatal: it skips only the step-multiple check (a rounding convenience), not bounds validation.
- Real reported bounds and features remain the source of truth; nothing is hardcoded.

Red evidence: with the original `checkBounds` restored, `TestClimateRejectsUnknownBoundsFailClosed` fails with "expected fail-closed rejection when limits are unknown" and `TestClimateParseMissingLimitsIsUnknown` fails with "expected fail-closed rejection after parsing missing limits".
Green evidence: `TestClimateRejectsUnknownBoundsFailClosed`, `TestClimateRejectsInvertedLimits`, `TestClimateMissingStepStillValidatesBounds`, `TestClimateParseMissingLimitsIsUnknown`, plus all original climate tests.
Behavior confirmed unchanged where it matters: `TestClimateApplyDoesNotRepeatAfterTimeout` still passes, so Apply still performs exactly one service write with no blind retry, and no schedules or advanced settings are added.

## Contracts kept stable

- The shared JSON contract and ownership table in `docs/plans/kindle-dashboard-build-contract.md` are untouched.
- `Event.Writable` remains unset by the provider; server permission truth stays `AccessRoleOf(...).CanWrite()`, exposed via `AccessRole` and `AccessRole.CanWrite()`.
- Ordinary event request-id durability remains core-owned; provider idempotency stays on its own deterministic identifiers.
- No dashboard/core package is imported and no adapter API is speculated.
- New and changed public seams: `func (c *Client) AccountIdentity(ctx context.Context) (string, error)`; `func (s ClimateState) BoundsKnown() bool`; `splitScopes` is now unexported and returns an error; the calendar-auth helper's `verifySeam` and `provision` are command-local.

## Exact verification commands and results

Run from the worktree's `server` directory:

- `go build ./...` -> exit 0.
- `go vet ./...` -> exit 0, no output.
- `gofmt -l` over all changed files -> no output.
- `go test ./...` -> all packages ok: `cmd/calendar-auth`, `internal/api`, `internal/calendar`, `internal/config`, `internal/device`, `internal/hass`, `internal/render`.
- `go test -race ./internal/calendar/... ./internal/hass/... ./cmd/calendar-auth/...` -> all ok.
- Per-package passing test counts after repair: `internal/calendar` 34, `internal/hass` 21, `cmd/calendar-auth` 9.
- The baseline hass API tests (5) are preserved; every previously passing test still passes.

## Unproven or unchanged concerns

- `staticcheck` is not installed; only `go vet` and `gofmt` were used.
- Google documentation behavior was verified from the public Calendar v3 discovery document; no live API call was made.
- The timed-event empty-end parse error noted by the reviewer was not independently reprobed here; it is outside the repair scope and normal Google timed events include an end.

## Live blockers (unchanged)

- Google OAuth consent has not been run; no client credentials JSON or token file exists on the server, so live calendar use is blocked.
- The Home Assistant token was deliberately not read, so live thermostat control is blocked.
- The providers are not wired to the core API or the durable outbox; that is coordinator work on a later branch.
- No git remote exists in this worktree, so no push, PR, or issue is possible from here.

## Claim boundary

This repair does not claim that the account is authorized, that anything was provisioned or deployed, or that any live provider call succeeds.
It claims only that the M1, M2, L1, L2, L3, and degenerate-climate findings are reproduced and repaired under mocked, offline tests, with the full suite green.
