# Hardening build: two Low notes from the repair review

Status: both Low hardening notes are repaired and locally committed for the standalone provider layer.
Fresh focused verification follows; this is not permission to provision, wire the coordinator, or deploy.
No live OAuth consent, no real Google or Home Assistant call, no token, Bitwarden, or hass read, and no SSH, device, or preview action was performed.

Branch: `feat/scribe-integrations` in worktree `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/3/edisplay`.
Baseline: `70cfbce` (independently PASS).
Hardening commit: `73921ea` "harden(integrations): paginate AccountIdentity, O_EXCL credential write".
Source review: `docs/research/kindle-dashboard-integrations-repair-review.md` (unchanged), Low notes "AccountIdentity does not paginate the calendarList" and "writeToken relies on the caller's overwrite guard for mode enforcement".

## Scope

Two changes only, both inside owned existing paths: `server/internal/calendar/client.go` and `server/cmd/calendar-auth/main.go`, plus their tests.
No provider adapter, core, or Kindle edits.
No new dependency.
The earlier accepted fixes (exact Focus Log marker, exclusive-end validation, climate bounds fail-closed, M1 Calendar identity seam, M2 scope fail-closed) are untouched and still pass.

## Low 1: AccountIdentity did not paginate the calendarList - REPAIRED

Original defect: `AccountIdentity` issued a single `calendarList` request with `maxResults=250` and no `nextPageToken` loop, so a primary entry beyond page 1 produced a false "no primary calendar" error.

Red evidence against `70cfbce`, run with the new tests:
- `TestAccountIdentityFindsPrimaryOnLaterPage` fails with "expected identity from page 2, got error: account identity: no primary calendar in calendar list".
- `TestAccountIdentityRejectsAmbiguityAcrossPages` fails with "expected ambiguity error across pages".

Repair:
- `AccountIdentity` now walks the same bounded `maxPages` pagination `ListCalendars` already uses, carrying the `primary` flag across every page and collecting trimmed non-empty primary ids.
- A primary beyond page 1 resolves; two primaries spread across pages are still rejected as ambiguous; any later-page read error propagates rather than being masked into a false no-primary success.
- Pagination is bounded: reaching `maxPages` while a `nextPageToken` is still present is returned as a page-limit error, never a silent truncation that could hide a later primary or a second one.
- Identity semantics are unchanged: it selects the source `primary` entry's real `id`, never the request-time alias, and never infers from the first writable shared calendar. Calendar-only OAuth scopes are unchanged.

Green evidence: `TestAccountIdentityFindsPrimaryOnLaterPage`, `TestAccountIdentityRejectsAmbiguityAcrossPages`, `TestAccountIdentityPropagatesLaterPageFailure`, `TestAccountIdentityPageLimitIsBounded`, plus the original `TestAccountIdentityUsesPrimaryCalendarID`, `TestAccountIdentityFailsClosedWithoutPrimary`, `TestAccountIdentityFailsClosedOnAmbiguousPrimary`, `TestAccountIdentityPropagatesReadError`.

## Low 2: writeToken relied on the caller's overwrite guard - REPAIRED

Original defect: `writeToken` used `os.WriteFile(path, b, 0o600)`, which applies the mode only on creation and truncates an existing path; safety depended entirely on the caller's earlier `os.Stat`.

Red evidence against `70cfbce`, run with the new tests:
- `TestWriteTokenRefusesExistingFile` fails with "expected refusal to overwrite an existing token file".
- `TestWriteTokenRefusesSymlink` fails with "expected refusal to write through a symlink".

Repair:
- `writeToken` now opens the path with `os.O_CREATE|os.O_EXCL|os.O_WRONLY` and mode `0600`, so the write itself refuses an existing file or symlink instead of truncating or re-chmodding it. The mode is set by `O_CREATE` on creation, so no `chmod` is needed and a pre-existing file's mode is never altered.
- On a write error, cleanup removes only the file this call actually created, verified with `os.SameFile` against the just-opened handle, so a pre-existing user file is never deleted and the original write error is returned unmasked.

Green evidence: `TestWriteTokenRefusesExistingFile` (contents `SENTINEL-EXISTING-CREDENTIAL` and mode `0644` verified unchanged), `TestWriteTokenRefusesSymlink` (target contents verified unchanged), `TestWriteTokenCreatesNewFile0600` (fresh file at `0600` with the expected credential).

## Verification commands and results

Run from the worktree's `server` directory:

- `go build ./...` -> exit 0.
- `go vet ./...` -> exit 0, no output.
- `gofmt -l internal/calendar cmd/calendar-auth` -> no output.
- `go test -count=1 ./...` -> all packages ok: `cmd/calendar-auth`, `internal/api`, `internal/calendar`, `internal/config`, `internal/device`, `internal/hass`, `internal/render`.
- `go test -race -count=1 ./internal/calendar/... ./internal/hass/... ./cmd/calendar-auth/...` -> all ok.
- Per-package passing test counts after hardening: `internal/calendar` 38, `internal/hass` 21, `cmd/calendar-auth` 12.
- Representative CRUD, Focus Log, and climate tests still pass first, including the end-to-end mock and `TestClimateApplyDoesNotRepeatAfterTimeout`.

## Preserved behavior

- Exact Focus Log marker protocol, exclusive all-day end validation, and climate fail-closed bounds are unchanged and still green.
- M1 Calendar identity seam and M2 scope fail-closed behavior are unchanged; no identity, email, openid, or userinfo scope was added.
- Public seams unchanged: `AccountIdentity` keeps its signature; `writeToken` is still an unexported command-local helper.
- Shared contract, ownership table, and coordinator mapping gates are untouched.

## Unproven or unchanged

- `staticcheck` is not installed; only `go vet` and `gofmt` were used.
- No live Google or Home Assistant call was made, so live pagination and live credential-write behavior remain unproven beyond the fake servers.
- The graph project for this branch (`edisplay-scribe-integrations-review`) was noted by the coordinator; `codebase-memory-mcp` index/search/trace were not reachable in this session, so exploration used `grep` and the go toolchain, matching the stated fallback.

## Live blockers (unchanged)

- No OAuth consent run and no credentials JSON or token file on the server; live calendar use remains blocked.
- The Home Assistant token was deliberately not read; live thermostat control remains blocked.
- Providers are not wired to the core API or durable outbox; that remains coordinator work.
- No git remote in this worktree, so no push, PR, or issue is possible from here.

## Claim boundary

This hardening pass does not claim the account is authorized, that anything was provisioned or deployed, or that any live provider call succeeds.
It claims only that the two Low review notes are reproduced red and repaired green under offline, mocked tests, with the full provider suite remaining green and all prior fixes intact.
