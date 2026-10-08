# Reviewed server integration handoff

The approved design remains merged into local `dev`.
Implementation is being assembled on `feat/scribe-dashboard`, not merged into `dev` or deployed.
The coordinator leased Treehouse slot 1 from reviewed core commit `522b9e5` and merged reviewed provider commit `70cfbce` there.
Combined branch baseline is `b02346f`.
Independent core and provider repair reviews passed within their standalone scopes.
Coordinator reran `go test -count=1 ./...` and `go vet ./...` on the combined server baseline; both passed.
The subsequent combined review rejected `ad2d9be` despite passing tests, race, vet, build and formatting gates.
Proven composition defects are climate-only startup requiring a Calendar client, changed-body Calendar create replay returning false success, and an outer thermostat retry repeating an ambiguous write.
These are being repaired in slot 1 with runtime-factory and actual HTTP replay regressions.
Evidence is in `docs/research/kindle-dashboard-server-integration-review.md`.

## Assigned integration work

Connect Calendar and climate provider interfaces to authenticated, allowlisted dashboard routes.
Derive writable calendar permissions from server-side roles, not event or client flags.
Connect the durable Focus Log outbox to deterministic per-active-interval provider operations.
Acknowledge an outbox record only after every interval is verified remotely, and retry incomplete records safely after restart.
Keep all provider calls outside the durable-state lock.
Preserve draft/conflict semantics and prevent duplicate ordinary-event or thermostat actions after ambiguous failures.
Return an explicit persistence error rather than a successful, unpersisted expiry snapshot.
Wire runtime dependencies through protected configuration without acquiring, copying or exposing live credentials.
Unconfigured providers must remain visibly unavailable.

Prove a real authenticated API sample using local fake Google/HA servers, actual durable files and restarted server instances before running broad suites.
Test selected calendar occurrence CRUD, ETags, denied calendars, climate Apply/readback, natural timer expiry and paused focus segments through those real adapters.
Retain image/TRMNL compatibility and disabled unconfirmed trackers.

## Parallel work and boundaries

The provider worker completed pagination and exclusive token-file hardening at `73921ea` in slot 3; focused independent verification passed with no new findings.
Do not duplicate edits to `AccountIdentity` or `writeToken` in this integration pass.
The integration worker completed its server changes at `1310ca5` and released ownership of the stable tree for coordinator validation.
The coordinator merged accepted hardening `73921ea` into the feature branch after that checkpoint.
Acceptance evidence is recorded in `docs/research/kindle-dashboard-integrations-hardening-review.md`.
Independent review rejected the native client at `84be880` for an ASan-proven exit use-after-free, missing Pomodoro controls and visual/contract defects.
The client remains unaccepted and unmerged; repairs are assigned in slot 4.
Evidence is in `docs/research/kindle-dashboard-client-review.md`.
The client checkpoint at `ee2982d` fixed hidden-keyboard visibility and restored an honest unprocessed capture validator with a proven failing off-palette/color negative control.
The raw display gate still fails: dashboard has 256 levels, 38,405 off-palette pixels and 1,588 colored pixels; keyboard has 256 levels, 45,513 off-palette pixels and 8,200 colored pixels.
The committed GTK topology spike identifies child-window painting as the boundary that defeats parent-window in-place quantization.
A fresh client builder now owns slot 4 to implement offscreen palette conversion before actual presentation while preserving genuine native input routing.
Full Calendar/Nest/conflict UI automation, low-priority input/menu findings and persistent local ARM package verification remain open.
The client repair report is `docs/research/kindle-dashboard-client-repair-build.md`; the new presentation report will be `docs/research/kindle-dashboard-client-render-build.md`.
Do not alter the client during the server integration pass; report any shared-contract mismatch.
The original core tree in slot 2 is stable and remains separate from coordinator edits.

Canonical integration report: `docs/research/kindle-dashboard-server-integration-build.md` in the main checkout.
No remote is configured, so pushes, PRs and GitHub issues remain blocked.
OAuth consent, live HA credential transfer, physical Scribe input and e-ink verification remain separate release gates.
The user supplied Kindle SSH access as `root@192.168.68.133` on port `2222`.
An initial key-only BatchMode attempt failed, then an explicit empty-password login succeeded after the user clarified that the Kindle has no password.
Read-only inspection verified firmware 5.18.3, ARMv7, active 1860 by 2480 8-bit framebuffer geometry and the installed client binary.
The GTK2 input module advertises the Kindle Input Method and `com.lab126.keyboard`; actual keyboard focus/entry/dismissal remains a live acceptance gate.
No password was guessed or read, no credentials were provisioned and no device files, services or UI state were changed.

## Documentation commit correction

The client worker committed only its repair report directly on main-checkout `dev` at `e2fd0b6` rather than on its feature branch.
That documentation commit is preserved; no client implementation was merged into `dev`.
Subsequent workers are explicitly prohibited from Git state changes in the main checkout: write canonical documents there, mirror them to the leased feature tree for commits, and verify branch/path before staging or committing.
