# Independent repair review: interactive Kindle integrations provider layer

Verdict: PASS for the standalone provider layer at `70cfbce`, with findings.
This is not permission to provision, wire the coordinator, or deploy, and it does not prove any physical Kindle.
This reviewer is a fresh independent critic, not the builder, and ran the tests itself on the assigned worktree.
No live Google or Home Assistant call, no OAuth consent, no token, Bitwarden or hass read, no SSH, device, preview, container, remote, push, or issue action was performed.

## Reviewed artifacts

Worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/3/edisplay`.
Branch: `feat/scribe-integrations`.
Repair commit: `70cfbce` "fix(integrations): repair review findings M1/M2/L1/L2/L3 and climate bounds".
Baseline assessed by the original review: `03f7304` "feat(integrations): calendar and hass climate provider layer".
Scoped diff `03f7304..70cfbce`: 11 files, 629 insertions, 98 deletions, limited to `server/cmd/calendar-auth`, `server/internal/calendar`, `server/internal/hass`.
Read from the canonical MAIN checkout: original review, repair build report, original build report, `docs/plans/kindle-dashboard-build-contract.md`.
No file in the tracked implementation was altered by this review.

## Graph indexing disclosure

No `edisplay-scribe-integrations` project existed in the codebase-memory server.
An absent branch graph is not itself a blocker, so this review indexed the assigned tree under a separate name that does not interfere with other worktrees:
`index_repository(repo_path=<assigned tree>, name="edisplay-scribe-integrations-review", mode="fast")` -> status indexed, 1023 nodes, 4159 edges.
Graph navigation and targeted `rtk rg`/`rtk read` were both used; every claim below is anchored to a file and line verified by source read or an executed command.

## Independently observed commands and results

Run from the assigned worktree's `server/` directory, all foreground and bounded.

- `rtk proxy go test ./internal/calendar/ -run TestRepresentativeEndToEndMock -count=1 -v` -> `--- PASS: TestRepresentativeEndToEndMock (0.40s)`, `ok edisplay/internal/calendar`.
- `rtk proxy go vet ./...` -> exit 0, no output.
- `rtk proxy go build ./...` -> exit 0.
- `rtk proxy gofmt -l <11 changed files>` -> no output (all formatted).
- `rtk proxy go test -count=1 ./...` -> all packages ok: `cmd/calendar-auth`, `internal/api`, `internal/calendar`, `internal/config`, `internal/device`, `internal/hass`, `internal/render`; `cmd/edisp`, `cmd/edisplayd`, `internal/ui` have no test files.
- `rtk proxy go test -race -count=1 ./internal/calendar/... ./internal/hass/... ./cmd/calendar-auth/...` -> all ok, no data races.
- Observed passing test counts (`-v`, `^--- PASS`): `internal/calendar` 34, `internal/hass` 21, `cmd/calendar-auth` 9.
- Every named repair test is present and passes: `TestAccountIdentityUsesPrimaryCalendarID`, `TestAccountIdentityFailsClosedWithoutPrimary`, `TestAccountIdentityFailsClosedOnAmbiguousPrimary`, `TestAccountIdentityPropagatesReadError`, `TestProvisionWritesVerifiedCalendarOnlyCredential`, `TestProvisionFailsClosedWhenIdentityUnavailable`, `TestProvisionRejectsWrongAccount`, `TestProvisionRejectsMissingGrantedScopes`, `TestProvisionRejectsInsufficientScopes`, `TestProvisionRejectsMalformedScopes`, `TestProvisionRejectsMissingRefreshToken`, `TestHelperHasNoUserinfoEndpoint`, `TestRequiredScopesAreCalendarOnly`, `TestNormalizeAllDayRejectsZeroLength`, `TestNormalizeAllDayRejectsInverted`, `TestNormalizeAllDayRejectsMalformedBounds`, `TestNormalizeAllDayExclusiveEndUnchanged`, `TestClimateRejectsUnknownBoundsFailClosed`, `TestClimateRejectsInvertedLimits`, `TestClimateMissingStepStillValidatesBounds`, `TestClimateParseMissingLimitsIsUnknown`, `TestFocusLogEnsureNeverAdoptsSubstringMarker`.
- Baseline red evidence verified independently by source read of `03f7304` (not merely the builder's grep count):
  - `git show 03f7304:server/cmd/calendar-auth/main.go:243` -> `func splitScopes(tok *oauth2.Token, fallback []string) []string`, and `:121` passed `requiredScopes` as the fallback, and `:252` hit `https://www.googleapis.com/oauth2/v3/userinfo`. Both M1 and M2 defects are real in the base source.
  - `git show 03f7304:server/internal/calendar/client.go:126` -> `if strings.Contains(e.Description, focusLogDiscoveryKey)`. L1 defect is real in the base source.
- Counts above are observed, not guessed; they match the builder's claims exactly.

## Finding dispositions

### M1: account verification cannot succeed with Calendar-only scopes - REPAIRED

`server/internal/calendar/client.go:265-292` adds `func (c *Client) AccountIdentity(ctx context.Context) (string, error)`, reading `/users/me/calendarList` and returning the trimmed `id` of the single entry whose wire `primary` flag is true.
The wire entry parses the flag: `client.go:198` field `Primary bool json:"primary"` inside `wireCalendarListEntry`.
It fails closed: read error returned with no fallback (`client.go:266-269`), zero primary entries error (`client.go:285`), more than one primary error (`client.go:287`), and empty trimmed ids are skipped so they cannot masquerade as identity.
It does not use the request-time `"primary"` keyword alias, nor `userinfo`.
`server/cmd/calendar-auth/main.go` now drives identity through the injected `verifySeam.Identity` (`main.go:78-86`, `:104-107`), and `prodSeam.Identity` builds a Calendar client from the exchanged token and calls `AccountIdentity` (`main.go` prodSeam block).
Requested scopes stay Calendar-only (`main.go:61-65`): `calendar.events.owned`, `calendar.calendarlist.readonly`, `calendar.app.created`.
Green proof is executable and passed. Red proof for M1 is source-search only (base `main.go` had no `AccountIdentity` and called `userinfo`); the builder disclosed this and no executable red test for M1 exists. This is an honest limitation, not a false claim.

### M2: missing granted scopes are treated as fully verified - REPAIRED

`server/cmd/calendar-auth/main.go:354-361` `splitScopes(tok *oauth2.Token) ([]string, error)` no longer takes a fallback: an absent, non-string, or whitespace-only `scope` extra returns a hard error.
`provision` runs `splitScopes` then `verifyScopes` before identity and before any write (`main.go:98-113`).
`verifyScopes` (`main.go:317-332`) requires every `requiredScopes` entry to be present in the actual grant.
No requested-scope fallback remains in the helper, and the token response is the only source of `granted`.
Green proof is executable: `TestProvisionRejectsMissingGrantedScopes` asserts the identity seam was not consulted (`seam.idCalled == false`) and no file exists; `TestProvisionRejectsMalformedScopes` and `TestProvisionRejectsInsufficientScopes` also pass.
The full fake-token flow runs exchange then identity then a real 0600 file write through `writeToken` (`main_test.go` `TestProvisionWritesVerifiedCalendarOnlyCredential` asserts mode `0o600`), so this is executable evidence, not lexical absence.

### L1: Focus Log discovery adopts substring marker matches - REPAIRED

`server/internal/calendar/focuslog.go:27` defines `const focusLogMarkerLine = "Marker: " + focusLogDiscoveryKey`.
`CreateCalendar` writes `"Private focus-session log written by edisplay. " + focusLogMarkerLine` (`focuslog.go` CreateCalendar body).
`server/internal/calendar/client.go:113-137` `ReadCalendarTag` now splits on newlines and returns the key only when a trimmed line equals `focusLogMarkerLine`; the substring `strings.Contains` is gone.
`Ensure` (`focuslog.go`) still requires `c.Writable` before adopting a tagged or exact-name calendar, so a read-only "Focus Log" is never adopted.
Deterministic IDs and remote-collision reconciliation are unchanged and tested (`TestFocusLogEnsureNeverAdoptsSubstringMarker` passes).

### L2: all-day exclusive end is a contract boundary - REPAIRED, with a disclosed semantic nuance

Important independent nuance the builder report implies but does not state plainly: `Normalize` (`server/internal/calendar/normalize.go:35-72`) is the READ/display path, not the create path.
The create/PATCH write path is `inputToWire` (`server/internal/calendar/client.go:418-436`), which already independently validated bounds and is unchanged by this repair: it rejects `!in.End.After(in.Start)` and formats all-day bounds with `in.End.Format("2006-01-02")` without ever adding a day, so the write path was and remains safe against zero-length and inverted all-day ranges.
The repair's added rejection is in `Normalize`: it now parses start, rejects a malformed start or end, and returns an error when `!en.After(st)` (zero-length or inverted), and returns the caller-supplied exclusive end unchanged.
An absent end still defaults to `start + 1 day` (`normalize.go:52-58`), preserving the display contract.
Zero-length and inverted ranges are rejected before any HTTP write because a `Normalize` error is returned to the caller and no persist occurs.
Date semantics align: `time.ParseInLocation("2006-01-02", ..., loc)` parses date-only strings, so a same-date start/end is correctly a zero-length range regardless of timezone formatting.
Green proof: `TestNormalizeAllDayRejectsZeroLength`, `TestNormalizeAllDayRejectsInverted`, `TestNormalizeAllDayRejectsMalformedBounds`, `TestNormalizeAllDayExclusiveEndUnchanged` all pass.
No silent inclusive-to-exclusive conversion occurs in either path.

### L3: unnecessary empty query values in AccessRoleOf - REPAIRED (no behavior change)

`server/internal/calendar/client.go:241-244` passes `nil` instead of `url.Values{}` to `/users/me/calendarList/<id>`; the built request is identical. Existing role tests pass unchanged.

### Additional observation: degenerate climate attributes - RESOLVED

`server/internal/hass/climate.go:71-74` adds `func (s ClimateState) BoundsKnown() bool { return s.MinTemp != 0 || s.MaxTemp != 0 }`.
`checkBounds` (`climate.go:325-345`) returns a fail-closed error when `!st.BoundsKnown()` (both limits 0/absent) and when `lo > hi` (inverted), before any setpoint is sent.
A missing step is not fatal: the step-multiple check is skipped when `st.Step <= 0`, while bounds are still validated.
Real reported bounds and features remain the source of truth; nothing is hardcoded.
Off remains mode-only: `Apply` uses `set_hvac_mode` with `hvac_mode: off` and no setpoint (`climate.go:381-390`), validated so `off` carries no target fields.
No blind repeat: `TestClimateApplyDoesNotRepeatAfterTimeout` still passes, so exactly one service write occurs with no retry after an ambiguous failure.
Green proof: `TestClimateRejectsUnknownBoundsFailClosed`, `TestClimateRejectsInvertedLimits`, `TestClimateMissingStepStillValidatesBounds`, `TestClimateParseMissingLimitsIsUnknown` all pass.

## Public seam additions observed

- `func (c *Client) AccountIdentity(ctx context.Context) (string, error)` in `server/internal/calendar/client.go`.
- `func (s ClimateState) BoundsKnown() bool` in `server/internal/hass/climate.go`.
- `splitScopes` is now unexported-usage with an error return and no fallback.
- `verifySeam` and `prodSeam` are command-local in `server/cmd/calendar-auth/main.go`.
No dashboard or core package is imported and no adapter API is speculated.

## Coordinator mapping gates rechecked (from the original review)

- `Event.Writable` remains unset by the provider (`server/internal/calendar/types.go:37`), and permission truth stays `AccessRoleOf(...).CanWrite()` (`client.go:241-250`, `types.go:41-52`); readers are not writable.
- Ordinary-event `request_id` idempotency stays core-owned (`types.go:56-57` says the caller carries `request_id` and provider methods are idempotent on their own deterministic identifiers).
- `Calendar`/`AccessRole` mapping and the shared JSON contract in `docs/plans/kindle-dashboard-build-contract.md` are untouched.
- Calendar CRUD preserves ETag/`If-Match` conflict flow (`client.go:55-98`, `:380-403`) and bounded body/pagination (`maxBody = 4 << 20` at `client.go:20`, `maxPages = 40` at `:22`).
- Fresh permission checks and live wiring remain coordinator work on a later branch; their absence is not an implementation regression here, and no live tokens exist.

## Findings

No Critical and no High findings.
The two original OAuth Medium findings (M1, M2) are evidence-backed repaired and independently re-tested.
L1 and L2 are repaired and re-tested.

### Low: `AccountIdentity` does not paginate the calendarList

Location: `server/internal/calendar/client.go:271` uses `url.Values{"maxResults": {"250"}}` with a single request and no `nextPageToken` loop, unlike `ListCalendars` (`client.go:209`) which loops up to `maxPages`.
Impact: an account whose primary calendar appears only beyond the first 250 entries would yield a false `no primary calendar` error.
Because it fails closed, this is a spurious provisioning failure, never a wrong-account acceptance, so severity is Low.
Reproduction shape: serve a `calendarList` whose first page has 250 non-primary entries and a `nextPageToken`; `AccountIdentity` returns the no-primary error without reading page 2.
Not exercised against live Google because maxResults 250 is the API maximum and real accounts rarely exceed it.

### Low: `writeToken` relies on the caller's overwrite guard for mode enforcement

Location: `server/cmd/calendar-auth/main.go:320-327` uses `os.WriteFile(path, b, 0o600)`.
Go applies the perm only on file creation; if the path already exists the mode is not re-tightened.
The production path is safe because `run()` refuses to proceed when `os.Stat(*fileOut)` finds an existing file (`main.go:169-171`), so no second write to an existing path occurs.
Residual risk is only if a future caller invokes `writeToken` directly on an existing path, which the current code does not.
No test covers the pre-existing-file mode case; this is a hardening note, not a defect in the shipped path.

### Informational: M1 has green-only executable proof

The M1 repair is proven by new passing tests; the red proof is source search of base `main.go` (no `AccountIdentity`, `userinfo` present at `:252`).
No executable red test reproduces the original M1 failure in isolation.
The builder disclosed this. It does not weaken the repair, which is verified green and by base-source inspection, but the reviewer is recording it so no later reader treats M1 red evidence as executable.

## Unresolved live acceptance (not implementation regressions)

- Google OAuth consent has not been run; no client credentials JSON or token file exists, so live calendar use is blocked.
- The Home Assistant token was deliberately not read, so live thermostat control is blocked.
- The providers are not wired to the core API or the durable outbox; that is coordinator work on a later branch.
- No live Google or Home Assistant round trip, no real calendar or thermostat write, no physical Kindle render was exercised by this review.

## Commit and report

- Reviewed commit: `70cfbce`; baseline `03f7304`; branch `feat/scribe-integrations`.
- This review made no tracked implementation change.
- Report path: `docs/research/kindle-dashboard-integrations-repair-review.md` in the MAIN checkout.

## Verdict

PASS for the standalone provider layer: M1, M2, L1, L2, L3 and the climate bounds observation are repaired and independently re-verified green (`go test ./...`, `go vet`, `go test -race`, `go build`, `gofmt -l` all clean; calendar 34 / hass 21 / calendar-auth 9 passing; representative end-to-end mock passes first).
No Critical, High, or Medium findings remain; two Low hardening notes and one informational disclosure above.
Merge, provisioning, coordinator wiring, and any live or physical-device claim remain out of scope and unproven.
