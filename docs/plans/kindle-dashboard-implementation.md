# Interactive Scribe implementation plan

Status: implementation authorized on October 6 by "merge the design and then spin up wbuddy subagents to build it out".
Visual design: approved by the user on October 6, with the final raised-button styling request and user-resized weather widget preserved.
Requirements source: [kindle-dashboard-requirements.md](kindle-dashboard-requirements.md).
Verified contracts and limitations: [interactive-scribe-integration.md](../research/interactive-scribe-integration.md).
The change is large: it adds privileged device APIs, two external integrations, durable time accounting and a new native UX.
The native Sonnet planning worker was rate-limited, so this draft has not received independent review.

## Architecture decisions

Keep edisplayd as the single server and retain all existing image/TRMNL endpoints unchanged.
The Kindle uses native GTK controls for interactive content rather than attempting to make a rendered image writable.
Use the locally running Inker designer for dashboard layout review instead of inventing another drag-and-drop design tool.
Treat its layout as the visual specification for the interactive client, not as a replacement for authenticated device actions.
The current Inker sample renders natively at 2480 by 1860 landscape with 16 gray levels and no Floyd-Steinberg dithering, after a local size-limit adaptation.
Show actual Focus Log sessions left and scheduled calendar events right of a shared vertical time scale, with start dots and duration markers.
The scale covers 6 AM to midnight; include a live top-bar time and a small analog clock marker at the current time.
Device touch-target mapping, orientation and on-Scribe display quality remain implementation acceptance gates.
The server supplies typed dashboard state, accepts narrow authenticated actions and owns timer state.
Reuse the existing Home Assistant HTTP client and the existing device authentication seam.
Use the Google Calendar REST API through Go's HTTP client and a maintained OAuth2 token-source package rather than a broad Google client SDK or a shell CLI at runtime.
Runtime OAuth credentials and the HA token stay on moonscape.
Atomic state files are sufficient for this one-device dashboard, provided memory transitions roll back when persistence fails and concurrent mutations are serialized.

## Task list

### 1. Device-scoped interactive API and authentication

Add an opt-in interactive configuration block with allowed device IDs, one climate entity and selected calendar IDs.
Add a typed dashboard-state endpoint and narrow timer, thermostat and calendar action endpoints.
Resolve each action's device identity from its authenticated token, not a caller-supplied target device.
Do not accept generic HA domain/service names, arbitrary entities or unconfigured calendar IDs.
Prevent the existing `/api/setup` route from returning privileged interactive-device keys while preserving existing non-interactive setup.
Keep privileged device credentials out of logs, ordinary responses and public onboarding routes.
Apply bounded request bodies, input validation, rate limiting and mutation conflict/idempotency handling.

Acceptance: unauthorized keys, normal auto-registered devices, spoofed target IDs and forbidden calendars/entities cannot mutate anything.
Existing server tests remain green, and ESP/NOOK setup and display contracts remain unchanged.

### 2. Durable Pomodoro, LRU suggestions and actual-time ledger

Implement a clock-injected timer state machine with Start, Pause, Resume, stop/reset and configurable next-session focus/break durations.
Persist session state, absolute expiry, actual running intervals, a mutation revision and the 10 most recently used unique session names.
Update name recency when a focus session is started, not merely when text is typed or a suggestion is viewed.
Reconcile expired timers independently of Kindle polling, including recovery after a server restart.
Closing the dashboard or sleeping the Kindle does not pause a running timer.
Pauses stop accumulation, and expiry stops at the stored deadline.
Stop/reset preserves elapsed focus activity as an early-stopped session rather than deleting the tracking record.
Finish and wait for an explicit next Start instead of automatically recording subsequent sessions.
Durations changed during a session apply to the next session.

Acceptance: fake-clock tests cover expiry, pauses, resume, early stop, duplicate requests, stale revisions, restart recovery, disk failures and LRU eviction/reordering.
An end-to-end test authenticates as the Scribe, starts a timer, closes/reopens the client session and verifies preserved state and focused duration.

### 3. Read-only Google agenda followed by safe editing

Provision Calendar-only OAuth access for the expected account with an explicit human consent step if needed.
Do not transfer the Mac's broader authenticated Google token store.
Allowlist the primary calendar, `layla.ghaznavi@gmail.com` and `akkasuddin@gmail.com`.
Fetch today's events with pagination and recurring instances, normalizing display into `America/Los_Angeles` while preserving source date/time semantics.
Display all-day entries and events spanning midnight correctly.
Provide descriptions as plain text on the event detail page.
Add create, edit and delete on the selected owned calendars, with server-side access-role checks.
Restrict recurring edits/deletes to the displayed occurrence.
Use ETags to reject stale edits and preserve unrelated event fields.
Do not add invitation, attendee, ACL or entire-series editing features.
Failures keep the user's draft visible and do not silently queue ordinary edits.

Acceptance: mock Google tests cover account/permission checks, page traversal, DST/all-day/midnight boundaries, recurring instances, malformed input and HTTP 412 conflicts.
The full create/read/edit/delete path is exercised on an isolated test calendar before any explicitly approved live smoke action.

### 4. Focus Log synchronization

Find or create one dedicated Focus Log calendar without duplicating it on repeated setup.
Persist completed or early-stopped focus intervals into an outbox before any Google request.
Use deterministic event IDs and internal correlation metadata for retries after ambiguous network failures.
After a duplicate response, verify the corresponding remote record rather than overwriting it blindly.
Represent paused sessions with their actual active segments, avoiding calendar blocks that imply work during pauses.
Retry provider outages with bounded backoff and show pending synchronization on the dashboard.
Distinguish planned agenda events from tracked Focus Log entries.

Acceptance: outage, timeout-after-success, duplicate response and server-restart tests produce no missing or duplicate focus intervals.
Calendar accounting matches the durable ledger's focused duration.

### 5. Nest control with fresh readback

Use the verified entity `climate.thermostat`.
Show indoor temperature, current mode, target state and data age.
Validate the reported 50 to 90 degree Fahrenheit limits and the entity's actual step size and supported mode/setpoint features.
Provide single-target controls for heat/cool and paired low/high controls for heat/cool mode.
Support the entity's reported `heat`, `cool`, `heat_cool` and `off` modes.
Require Apply in the UI, send only allowlisted climate service actions and invalidate cached state after submission.
Perform bounded fresh state confirmation, visibly reporting pending or failed readback rather than claiming immediate physical-device success.
Do not automatically repeat a potentially applied service action after an ambiguous timeout.

Acceptance: fake HA tests prove correct service payloads, bounds, low/high ordering, unsupported-mode rejection, cache invalidation and pending/failure states.
The live Nest is not changed solely for testing without a specifically approved target/mode smoke action.

### 5a. Durable daily trackers

Add device-scoped tracker state for SPAA, Edge and Lying to the existing durable dashboard store.
Represent check-ins by tracker ID and local calendar date, not elapsed 24-hour windows.
Keep separate due, pending and answered states for each tracker.
Persist each explicit answer before acknowledging it to the Kindle; retries must not count the same tracker/date twice.
Never infer success or reset a counter from a missing response.
Proposed streak behaviour is +1 on track and reset to zero off track, pending user confirmation and initial values.
The exact evening prompt time remains to be confirmed in `America/Los_Angeles`.
Queue unanswered local-date prompts for the next dashboard opening rather than adding a daemon that interrupts reading.
Keep tracker data out of Google calendars and avoid logging answer content.
The current preview cards are visual placeholders only, not evidence of implemented persistence or reminders.

Acceptance: one full tracker check-in persists through close/reopen and server restart before testing all three trackers.
Tests cover separate answers, duplicate requests, pending missed check-ins, local midnight/DST boundaries and one tracker resetting without affecting the others.

### 6. Clickable UX review and native client implementation

Use the running Inker designer and the `live-ux-review` feedback overlay for the first high-contrast layout review.
The current home-screen sample lives at <http://127.0.0.1:8097/screens/designer/4> and uses synthetic events with live clocks.
Use one chronological scale for both columns; plan collision handling for overlapping entries, all-day entries and active focus intervals before native implementation.
Its visual button placeholders select design widgets; they do not yet simulate timer, thermostat or calendar actions.
Build and review the missing interactive flows before committing to the native layout.
Include agenda, event description/edit/delete flow, thermostat controls, timer controls and LRU suggestions.
Include three individually answerable daily check-in prompts and private day counters.
Keep the weather and picture areas visually subordinate to the timer and calendar, as in the current Inker sample.
Place them alongside the daily trackers in a dedicated row above the timeline, never over empty evening event slots.
Keep the timer strip present across dashboard and detail/editor pages.
Use the main area for today's agenda and a compact bottom-right thermostat tile.
Include loading, stale data, provider outage, conflict, confirmation and unsynchronized-log states.
After user review, implement those flows using the existing GTK2 client and SDK.
Keep network requests off the GTK UI thread, retain last-known data on failures and refresh the visible countdown only at minute granularity or after an action.
Verify a practical on-device keyboard/input path before accepting writable-event forms.
Add an explicit exit path back to reading and notes without boot hooks or forced system-service changes.

Acceptance: user approval of the clickable mockup, native package build and one full validated client-to-server sample.
The representative sample must produce a real displayed dashboard and exercised controls, not just component smoke tests.

### 7. Server provisioning, on-device UX and release gates

Verify the existing live config and protect backups before updating it.
Transfer the verified HA credential through an opaque protected channel without printing or returning its value.
Add the Scribe device and interactive allowlist without replacing the existing Wemos device or its screens.
Store only Calendar-scoped OAuth credentials on the server, verify the expected account and confirm required scopes.
Validate the config locally and run build, vet, race tests, API compatibility tests and independent code/security review.
Deploy a tested image with a rollback route, preserving existing data and credentials.
Validate health and read-only integration state before allowing real mutations.
Test large touch targets, keyboard entry, agenda scrolling, timer continuity, e-ink ghosting and reading/notes return on the actual Scribe.
Conduct live calendar or thermostat writes only using specifically approved test records/targets and verify the resulting state.
Report blockers honestly instead of declaring the on-device UX complete from a desktop mockup.

## External prerequisites and gates

The Home Assistant token has been successfully used for read-only authentication through the user's corrected Bitwarden `hass` lookup.
The user instructed that its actual value must never be read into the conversation or displayed.
It has not yet been written into the edisplay server environment.
Google's existing Mac account authentication works, but server-side Calendar-only OAuth provisioning and Focus Log setup remain pending.
The installed Kindle version, transfer path and physical-device UX validation need confirmation during the native-client phase.
No git remote is configured, so the required GitHub tracking issue cannot be filed until its repository is identified.
Native independent planning/review remains pending because the Sonnet worker is rate-limited.

Gate 1: satisfied by the user's explicit instruction to build out the approved design.
Gate 2: the user authorized committing/merging the design and starting implementation branches; publishing still requires an identified Git remote.
Live write gate: user approves the particular live thermostat/calendar smoke operation, rather than treating broad integration approval as permission to modify unrelated real data.

## Draft self-check

| Axis | Score | Evidence and remaining gap |
|---|---:|---|
| Accuracy | 4/5 | Live HA reads and vendor contracts are verified; Scribe runtime and OAuth provisioning are not yet verified. |
| Completeness | 3/5 | The agreed features have acceptance checks, but this is a gated plan rather than an implemented server/client. |
| Clarity | 4/5 | Seven ordered slices separate permissions, integrations, tracking and UX; the architecture still needs independent review. |
| Actionability | 4/5 | Implementation paths and verification gates are explicit; OAuth consent, device access and GitHub repository identification remain prerequisites. |
| Conciseness | 3/5 | The separate requirements, research and plan documents retain some repetition for handoff reliability. |

Overall: 3.6/5 for the current draft deliverable, not a rating of an implemented feature.
Highest-impact next steps are independent review, approval and one complete end-to-end implementation sample.
The user should reasonably agree that planning and read-only discovery are complete, while server setup and on-device UX are not.
