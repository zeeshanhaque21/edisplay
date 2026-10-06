# Independent hardening review: two Low notes from the repair review

Verdict: PASS for the standalone provider layer at `73921ea`.
Both Low hardening notes are repaired and independently re-verified green.
This is not permission to provision, wire the coordinator, or deploy, and it does not prove any physical Kindle.
This reviewer is a fresh independent critic and ran the tests itself on the stable assigned worktree.
No live Google or Home Assistant call, no OAuth consent, no token, Bitwarden or hass read, no SSH, device, preview, container, remote, push, or issue action was performed.

## Reviewed artifacts

Worktree: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/3/edisplay`.
Branch: `feat/scribe-integrations`.
Hardening commit: `73921ea` "harden(integrations): paginate AccountIdentity, O_EXCL credential write".
Baseline assessed by the prior independent review: `70cfbce`.
Scoped diff `70cfbce..73921ea`: 4 files, 259 insertions, 20 deletions, limited to `server/cmd/calendar-auth/main.go`, `server/cmd/calendar-auth/main_test.go`, `server/internal/calendar/client.go`, `server/internal/calendar/identity_paging_test.go`.
Source review this responds to: `docs/research/kindle-dashboard-integrations-repair-review.md`, which is unchanged at this commit (no docs diff in the hardening commit; same 15797 bytes).
Canonical hardening build read first: `docs/research/kindle-dashboard-integrations-hardening-build.md`.
No file in the tracked implementation was altered by this review.
The prior PASS remains valid at `70cfbce`; this review accepts `73921ea` independently and does not inherit that result.

## Graph and tool disclosure

The isolated index `edisplay-scribe-integrations-review` from the prior review was reused and, where stale, refreshed against the assigned tree; its scope is limited to calendar and calendar-auth consumers, which is where both changes live.
An absent or stale branch graph is not a blocker, so all claims below are anchored to a source read or an executed command via `rtk`, with `rtk rg` targeted fallback.
No shell command used system temporary or `$HOME` paths; test artifacts live only under the assigned tree's `t.TempDir()`.

## Independently observed commands and results

Run from the assigned worktree's `server/` directory, all foreground and bounded.

- Focused new identity tests `rtk proxy go test -count=1 -v ./internal/calendar/ -run TestAccountIdentity`: all PASS, then `ok edisplay/internal/calendar`.
  - `TestAccountIdentityFindsPrimaryOnLaterPage`, `TestAccountIdentityRejectsAmbiguityAcrossPages`, `TestAccountIdentityPropagatesLaterPageFailure`, `TestAccountIdentityPageLimitIsBounded`, plus the four original identity tests.
- Focused new write tests `rtk proxy go test -count=1 -v ./cmd/calendar-auth/ -run TestWriteToken`: `TestWriteTokenRefusesExistingFile`, `TestWriteTokenRefusesSymlink`, `TestWriteTokenCreatesNewFile0600` all PASS, then `ok`.
- Representative `rtk proxy go test ./internal/calendar/ -run TestRepresentativeEndToEndMock -count=1 -v`: `--- PASS: TestRepresentativeEndToEndMock (0.41s)`, `ok`.
- `rtk proxy go vet ./...`: exit 0, no output.
- `rtk proxy go build ./...`: exit 0.
- `rtk proxy gofmt -l` over the four changed files: no output.
- `rtk proxy go test -count=1 ./...`: all packages ok, no failures.
- `rtk proxy go test -race -count=1 ./internal/calendar/... ./internal/hass/... ./cmd/calendar-auth/...`: all ok, no data races.
- Observed passing counts (`-v`, `^--- PASS`), not copied from the builder: `internal/calendar` 38 (was 34, plus the four new paging tests), `internal/hass` 21 (unchanged), `cmd/calendar-auth` 12 (was 9, plus the three new write tests).
- Earlier repairs preserved and still green: `TestFocusLogEnsureNeverAdoptsSubstringMarker`, `TestNormalizeAllDayRejectsZeroLength`, `TestNormalizeAllDayRejectsInverted`, `TestNormalizeAllDayRejectsMalformedBounds`, `TestClimateRejectsUnknownBoundsFailClosed`, `TestClimateMissingStepStillValidatesBounds`, `TestRequiredScopesAreCalendarOnly`, `TestProvisionRejectsMissingGrantedScopes`.

## Low 1: AccountIdentity did not paginate the calendarList - REPAIRED

`server/internal/calendar/client.go` `AccountIdentity` now walks a bounded pagination loop mirroring `ListCalendars`.
Verified by source read of the diff and the current file:
- The loop runs `for page := 0; page < maxPages; page++`, sending `maxResults=250` and, after page one, `pageToken` from `r.NextPageToken`.
- It accumulates only entries with `!e.Deleted && e.Primary` and a non-empty trimmed `id`, so the wire `primary` flag and the real `id` are preserved exactly as before; the request-time alias and shared writable calendars are never used.
- A later-page read error returns immediately, so it cannot be masked into a false no-primary success.
- When `NextPageToken != ""` and the loop is on its final permitted page, it returns `account identity: calendar list pagination exceeded <maxPages> pages`, so a non-terminating server cannot loop forever and cannot hide a later primary or a second one.
- Ambiguity across pages is still rejected after the loop.

Independent test receipts: `TestAccountIdentityFindsPrimaryOnLaterPage` resolve a page-2 primary; `TestAccountIdentityRejectsAmbiguityAcrossPages` rejects two primaries split across pages; `TestAccountIdentityPropagatesLaterPageFailure` returns the page-2 error; `TestAccountIdentityPageLimitIsBounded` asserts an error and that server calls never exceed `maxPages`.
Confirmed by reading the tests: they use `httptest` servers with real `pageToken` routing and do not pre-seed the final answer, so acceptance depends on the loop, not on the fake returning everything at once.
The tests do not return the primary on page one when a later duplicate exists, so first-primary-wins is not accidentally accepted.
Calendar-only scopes and grant verification are unchanged (`requiredScopes` untouched; `TestRequiredScopesAreCalendarOnly` still passes).

## Low 2: writeToken relied on the caller's overwrite guard - REPAIRED

`server/cmd/calendar-auth/main.go` `writeToken` now opens with `os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)`.
Verified by source read of the diff and the current file:
- `O_EXCL` makes the write itself refuse an existing file or an existing symlink, so an existing credential is never truncated and its mode is never re-chmodded; the mode comes from `O_CREATE` on creation, so no `chmod` call exists.
- On a short or failed write, cleanup runs `f.Stat()` on the just-opened handle, closes it, then re-stats the path and removes it only when `os.SameFile(created, cur)` is true, so a raced pre-existing file is not deleted.
- The function always returns the original `werr` unmasked, so a caller never sees a cleanup error in place of the real write failure.
- The happy path returns `f.Close()`, so a close error on the success path is also surfaced.
- The write refuses a symlink at open time, so no post-create symlink substitution can redirect the write into and truncate a user file.

Independent test receipts: `TestWriteTokenRefusesExistingFile` writes a `SENTINEL-EXISTING-CREDENTIAL` file at `0644`, asserts refusal, and asserts both contents and mode remain `0644`; `TestWriteTokenRefusesSymlink` links to a `TARGET` file and asserts the target contents are unchanged; `TestWriteTokenCreatesNewFile0600` asserts a fresh file at `0600`.
Confirmed by reading the tests: assertions compare actual bytes and `info.Mode().Perm()`, so an accidental truncation or mode change would fail, not pass silently.
The tests use only `t.TempDir()` locals, no real credentials.

## Findings

No Critical, High, Medium, or new Low findings.
The two prior Low notes are closed with red-to-green evidence and independently re-run green.

### Informational: the page-limit error path is intentionally fail-closed over a found identity

If a primary is found on an early page but pagination would exceed `maxPages`, `AccountIdentity` returns the page-limit error rather than the found identity.
This is correct behavior, because uniqueness cannot be proven without reading all pages, so it is recorded as intent, not a defect.
No test asserts identity-wins-when-truncated, so no accidental acceptance exists.

### Informational: cleanup identity check is best-effort after a failed write

The cleanup path only removes the file when `os.SameFile` matches the just-opened handle; when the stat or re-stat fails it leaves the file, which is the safe direction (never delete an unverified file).
No test drives a forced partial write on a filesystem where re-stat fails, because that requires fault injection beyond the helper's seam; the code path is inspected and safe by construction.

## Preserved behavior spot-checked

- Focus Log exact marker line: `TestFocusLogEnsureNeverAdoptsSubstringMarker` still passes.
- All-day exclusive-end rejection: `TestNormalizeAllDayRejectsZeroLength`, `TestNormalizeAllDayRejectsInverted`, `TestNormalizeAllDayRejectsMalformedBounds` still pass.
- Climate fail-closed bounds: `TestClimateRejectsUnknownBoundsFailClosed`, `TestClimateMissingStepStillValidatesBounds` still pass.
- M1/M2 scope and identity behavior: `TestProvisionRejectsMissingGrantedScopes`, `TestRequiredScopesAreCalendarOnly`, all `TestAccountIdentity*` still pass.
- Public seams unchanged: `AccountIdentity` keeps its signature; `writeToken` remains an unexported command-local helper; `verifySeam` and `prodSeam` are command-local.

## Unresolved live acceptance (not implementation regressions)

- Google OAuth consent has not been run; no client credentials JSON or token file exists, so live calendar use is blocked.
- The Home Assistant token was deliberately not read, so live thermostat control is blocked.
- The providers are not wired to the core API or the durable outbox; that is coordinator work on a later branch.
- No live Google or Home Assistant round trip and no physical Kindle render was exercised by this review.

## Commit and report

- Reviewed commit: `73921ea`; baseline `70cfbce`; branch `feat/scribe-integrations`.
- This review made no tracked implementation change.
- Report path: `docs/research/kindle-dashboard-integrations-hardening-review.md` in the MAIN checkout.

## Verdict

PASS for the hardening commit `73921ea`: both Low notes are repaired with real red-to-green tests, independently re-run green (`go test ./...`, `go vet`, `go test -race`, `go build`, `gofmt -l` all clean; calendar 38 / hass 21 / calendar-auth 12 passing; representative end-to-end mock passes first; page-limit and symlink-existing refusals proven).
No Critical, High, Medium, or new Low findings remain; two informational notes above. Prior repairs and public seams are untouched.
Merge, provisioning, coordinator wiring, and any live or physical-device claim remain out of scope and unproven.
