# Interactive Scribe integration research

Research date: 2026-10-06.
This is a local draft because the requested native Sonnet research/planning worker returned `rate_limit_error`.
No independent architecture review has run.
There have been no live calendar writes or thermostat changes.

## Existing repository seams

`server/internal/config/config.go` owns server configuration and resolved timezone.
`server/internal/api/api.go` owns both TRMNL device authentication and the admin API.
`server/internal/hass/client.go` owns HTTP access to Home Assistant, state caching and rejected-token backoff.
Its existing `PublishState` method is for telemetry and must not be reused to control the thermostat.
`server/internal/device/device.go` provides an existing example of atomic state-file persistence.
`kindle/edisplay-kindle/src/main.cpp` provides the GTK2 window, buttons, settings and PNG display path.
The existing image-only protocol has no calendar mutations, climate-service actions, persistent timers or tap regions.
New interaction must be opt-in and must not change the behaviour of existing ESP and NOOK clients.

## Home Assistant

The actual authenticated entity is `climate.thermostat`.
The live read-only probe verified modes `heat`, `cool`, `heat_cool` and `off`, Fahrenheit units, a 50 to 90 degree range and timezone `America/Los_Angeles`.
The dual-setpoint attributes are currently null because the device is in cool mode.
The user-facing UI must not infer a single setpoint for heat/cool mode.
Mode-specific setpoint and step handling need verification against the live entity when that mode is used, without changing the thermostat merely to inspect it.

The authoritative REST documentation distinguishes state writes from physical-device actions.
`POST /api/states/<entity>` updates Home Assistant's representation and does not communicate with the device.
Control must use `POST /api/services/<domain>/<service>`.
The climate documentation lists `climate.set_temperature` and `climate.set_hvac_mode`.
These actions must be restricted to the configured entity, with supported modes and setpoint limits validated before calling HA.
Submission success is not confirmation that the physical Nest has adopted the requested state.
Invalidate the local state cache and perform bounded fresh readback, reporting pending or failed confirmation honestly.

Sources verified with Obscura:

- <https://developers.home-assistant.io/docs/api/rest/>
- <https://www.home-assistant.io/integrations/climate/>

## Google Calendar

The requested account's calendar metadata can be listed successfully through the Mac's existing `gws-axi` authentication.
The primary, Layla and Akkasuddin calendars all report owner access.
That does not prove a correctly scoped OAuth credential is provisioned on moonscape.
Do not copy the existing broad Google token store to the server.

`events.list` with `singleEvents=true` returns individual recurring instances rather than their parent series.
Edits and deletions in this version should use the displayed instance ID.
The API's recurrence guide warns that instance edits are not a substitute for changing an entire series.
That broader operation is outside the approved first-version scope.

Use `If-Match` with the previously retrieved event ETag when updating or deleting an event.
Google returns HTTP 412 when the event changed elsewhere, which must become an explicit reload/conflict flow rather than silent overwrite.

Google permits caller-provided event IDs using lowercase base32hex characters, with lengths from 5 to 1024 characters.
The permitted characters are lowercase `a` through `v` and digits `0` through `9`.
A deterministic hexadecimal identifier derived from an internal focus-segment UUID fits that alphabet.
That permits safe retries of Focus Log inserts after ambiguous network failures.
A duplicate/conflict response must be reconciled by reading and validating the existing event's internal segment identifier, not assumed to mean success.

The scope `calendar.events.owned` permits seeing, creating, changing and deleting events on owned calendars.
The scope `calendar.calendarlist.readonly` permits discovery of subscribed calendars and their access roles.
The scope `calendar.app.created` permits creation of secondary calendars and access to events on calendars created by that app.
These provide a narrower candidate permission set than full Calendar access for the selected owned calendars and a new Focus Log calendar.
Confirm the resulting token's scopes during provisioning, and fail closed if required scopes are absent.
No Gmail, Drive, attendee-management or ACL-management scope is required by the approved features.

Sources verified with Obscura:

- <https://developers.google.com/workspace/calendar/api/auth>
- <https://developers.google.com/workspace/calendar/api/v3/reference/events/insert>
- <https://developers.google.com/workspace/calendar/api/guides/version-resources>
- <https://developers.google.com/workspace/calendar/api/guides/recurringevents>

## Authentication boundary

The existing device protocol may return a device key from `/api/setup` based on a known MAC address.
That LAN trust model is inadequate for a device key that can mutate calendars or the thermostat.
Do not allow `/api/setup` to retrieve interactive devices' privileged keys.
Keep existing non-interactive device setup working.
Use an explicit server-side interactive-device allowlist, with no permissions granted merely from a Model header or auto-registration.
All action handlers must derive the device identity from its authenticated key and resolve accessible integrations from server-side configuration.
Never expose arbitrary HA service calls or arbitrary Google calendar IDs.

## Time-accounting and offline behaviour

Server time is authoritative, and durable UTC timestamps must survive Kindle sleep and server restarts.
Focus expiry ends at the stored deadline, not at the next Kindle poll.
Paused time is not focus time.
Represent actual running intervals as distinct focus segments so calendar blocks do not misrepresent paused periods as work.
Store transitions, actual intervals, session-label recency and pending synchronization before reporting successful timer commands.
Use a durable outbox for Focus Log writes only.
Ordinary calendar edits should fail visibly and retain an editable draft when offline, rather than surprising the user with a delayed write.
Auto-starting subsequent sessions is deliberately excluded.

## Verification limitations

Only account/calendar metadata and Home Assistant climate/configuration reads have been exercised against live services.
No updated interactive Kindle package has been built or tested.
No on-device keyboard, touch, e-ink or reading-return check has run.
The provided SDK and existing GTK package are reuse candidates, not proof that the new interaction UX works on the installed Scribe.

## Inker design-tool evaluation

At the user's request, cloned <https://github.com/usetrmnl/inker> into `kindle/reference/inker`.
Verified the origin and checkout commit `83c72b0c590cca40df9da1c646c3d5693e0028df`.
The clone and disposable preview data are excluded by the existing `kindle/reference/` gitignore rule.
Inker is an independent TypeScript/React/Prisma BYOS server with a drag-and-drop screen designer, custom widgets and PNG rendering.
It is licensed under AGPL-3.0; no upstream source has been copied into edisplay.
License obligations require review if we later modify, incorporate or distribute it, rather than merely using its isolated designer.

Started an isolated local preview using a pinned runtime image, subsequently extending it with the locally built backend in `kindle/preview/Dockerfile.inker`.
The UI reports version 0.6.0, but the published image's exact source revision has not been established.
Port 8097 is bound to loopback only, and no Home Assistant, Google or production server credentials are mounted.
The sample PIN `1111` is only for this disposable local preview and must not be reused in deployment.

The native 1860 by 2480 screen request returned HTTP 400 because the height exceeds Inker's 2000-pixel validation limit.
Created one same-aspect-ratio 930 by 1240 sample with 38 editable widgets.
The original seed validated widget bounds and the saved screen, exercised the real `/render` endpoint and checked the PNG signature and exact 930 by 1240 output dimensions.
The current seed now creates the revised 2480 by 1860 landscape sample instead.
Rerunning this seed preserves existing user layout edits rather than replacing them.
The smaller `/preview` endpoint is a thumbnail, not the full-sized render; do not test its dimensions against `/render` dimensions.
Visually inspected the live designer, including the timer strip, sample agenda, Focus Log and bottom-right thermostat tile.
Verified clicking a timer widget opens its position/size properties.
Found a mismatch in upstream rectangle defaults: `fillColor` is advertised, but both front-end and back-end renderers consume `backgroundColor`.
The seed uses `backgroundColor` so outlined white controls remain legible.

The built-in calendar renders a month grid, and the countdown renders a target-date display.
These are not writable Google events, durable Pomodoro sessions or physical thermostat controls.
Use Inker to design the layout, retaining the proposed narrow device API and durable ledger for actual interaction.
The initial sample's button labels are explicitly non-functional design placeholders.
The remaining event-edit, Nest-control and timer-state screens still need interactive previews and actual Scribe validation.

To restart the local preview, run `docker compose -p edisplay-inker-review -f kindle/preview/inker.compose.yaml up -d --build`, then the seed command above.
Open <http://127.0.0.1:8097/screens/designer/4> and sign in with the disposable preview PIN if prompted.
Use the `live-ux-review` skill's generator against that URL to attach runtime feedback, without changing the application source.

## Landscape feedback and full-resolution sample

Retrieved one project-scoped feedback note from the live review, without clearing it.
The user requested native resolution and dithering, landscape orientation, Focus Log and calendar columns on opposite sides of a central vertical line, start dots, and duration marks on the line.
These preferences are now part of the requirements and implementation plan.
The original portrait design remains intact as screen 1, while the revised landscape design is screen 2.
Backed up the preview SQLite database before replacing the local container.
No production edisplay service or integration credentials were changed.

The source delta is retained in `kindle/preview/inker-scribe.patch` for the inspected upstream commit.
It raises screen and widget dimension limits to 2480.
The first adaptation bypassed the 90 KB cap for large images; the current version restores the original cap and instead selects Inker's existing full-resolution 16-level grayscale path for exact Scribe dimensions.
That path does not apply black-and-white dithering or downscaling.
The first source build reproduced six TS2307 errors from orphaned Redis-worker source files.
The active JobsModule only registers the in-process LogCleanupService, and no imports of those worker files were found.
Excluded the two orphaned processors and their unused model-poller service from this local build rather than add Redis dependencies.
The subsequent Nest/webpack build succeeded.

For a fresh reference clone, check out the documented upstream commit and apply the saved source delta with `git apply --unidiff-zero ../../preview/inker-scribe.patch` from `kindle/reference/inker` before building.
For an already adapted clone, `git apply --reverse --check --unidiff-zero ../../preview/inker-scribe.patch` verifies that the changes are present without reverting them.
The UI's new-screen dimension inputs still have their original 2000-pixel limit.
The existing full-resolution screen loads and edits in that UI; the seed creates its dimensions through the adapted API.
This is a local design-tool adaptation, not a shipped Inker fork or a completed Scribe client.

The new sample has 102 editable widgets, with synthetic calendar events on the right and synthetic focus segments on the left.
The central scale runs from 08:00 to 18:00, with filled focus start dots, open calendar start dots, adjacent duration bars and end ticks.
The focus samples total exactly 105 minutes, matching the displayed 1h 45m summary.
After moving hour labels above connector lines to avoid strike-through, the real renderer produced a 2480 by 1860 PNG of 40,208 bytes.
Pixel inspection confirmed a white background, black/white output, dithering in a gray duration bar, and all eight correctly placed filled/open start dots.
Run `python3 kindle/preview/seed-inker.py --check-pixels` for the repeatable pixel checks using the installed Pillow package.
The optional `--publish-sample` flag publishes the rendered PNG through Inker's capture API, checking the screen's capture metadata and local mounted capture file first rather than overwriting a user's saved capture.
The sandbox returned HTTP 500 for a missing capture URL, so HTTP status alone was not used as proof that no capture existed.
That initial preview used 1-bit Floyd-Steinberg dithering.
The current preview supersedes it with native-resolution 16-level grayscale at the user's request.
The normal editor canvas is a scaled design view; the rendered PNG is native resolution.
Actual on-Scribe rendering, orientation and touch mapping remain untested.

## Current-time and grayscale revision

The user subsequently requested the current time in the top bar, a small analog clock marker on the timeline, and a 6 AM to midnight timeline range.
They then replaced their dithering preference with per-pixel gray levels.
Screen 4 is the current review location; earlier screens and captures are retained rather than deleting prior user review state.
The top time uses Inker's existing clock widget with a fixed `America/Los_Angeles` timezone and no displayed seconds.
The timeline analog clock reuses that widget's time update and a shared pure geometry/SVG helper consumed by both the React canvas and server renderer.
The 56-pixel clock moves along the same 18-hour linear scale as the event start dots and duration bars.
Its hands show the same local hour/minute as the top clock.
Before 6 AM the timeline marker is hidden instead of incorrectly clamping "now" to 6 AM, while the top clock remains visible.
Midnight is the end of the displayed day; after midnight the current-day marker is outside this range until 6 AM.

The density increase required compact event cards and smaller start dots so ten-minute-separated starts remain distinct.
Hourly labels align with their ticks and use white backplates so event connectors cannot strike through their text.
Initial screen-3 pixel tests reproduced overlapping start-dot image frames; that draft is not the accepted review sample.
Screen 4 uses the corrected small-dot geometry and the reduced analog clock size.
An attempted image-widget size update also exposed Inker's template-specific minimum dimensions on updates, despite the batch screen-create path accepting smaller widgets.
Existing user designs were not bypassed or overwritten to work around that policy; the revised sample was created separately.
That upstream edit-policy inconsistency remains a limitation of editing these small image widgets in the designer.

The exact-Scribe `/render` path now uses Inker's existing `bitDepth=4` quantizer, which emits 16 gray levels in an ordinary grayscale PNG.
The PNG container is 8-bit grayscale with values constrained to multiples of 17, not an assertion that the client has validated a packed 4-bit PNG.
Non-Scribe dimensions retain the prior render mode and bit-depth behaviour.
The local Docker build now compiles both the backend and frontend, preserving the pinned runtime's dependencies and fonts.
Frontend TypeScript/Vite and backend Nest/webpack builds passed.
`bun run kindle/preview/test-clocks.ts` first failed before the shared helper existed, then passed boundary, timezone, hand-angle and timeline-position checks.
`python3 kindle/preview/seed-inker.py --check-pixels` checks native dimensions, all-gray-level constraints, white background and unobscured start dots.
The output inspection confirmed all 16 gray values, rather than a black-and-white dither approximation.
The published PNG is a timestamped sample; the designer clocks update live, and server renders recompute the current time per request.
The date label and calendar/focus events remain synthetic fixture data.
The final screen-4 fixture contains 140 widgets, including the time-label backplates.
Browser verification temporarily advanced the page's clock to 3:30 PM and confirmed both the digital time and analog marker updated automatically, with the expected 628.056-pixel offset.
The real browser clock was restored immediately afterward.
Inspected the final grayscale PNG, including clock hands, hour-label placement, event connectors and duration bars.
Repeated geometry, rendered-pixel and saved-source-patch checks passed.
The latest verification render was 71,377 bytes; size varies slightly as the live clock changes.

## Weather, picture and daily tracker styling

The user added Weather and Static Image widgets to screen 4 and requested aesthetic integration.
The weather selection was Chatsworth, United States, coordinates 34.25723/-118.6012, Fahrenheit, icon/temperature/condition/humidity enabled.
The picture URL was empty and its fit mode was contain; no user image has yet been selected or validated.
The user's additions were unsaved because the designer assigned z-index 140 and 141 while `CreateWidgetDto` rejected anything over 100.
Reproduced this through the real designer Save flow and captured the exact validation response and added-widget configuration.
The layer cap now matches the CSS signed 32-bit integer range in both the backend DTO and the layer settings UI, retaining integer/nonnegative validation.
This fixes the shared create/update validation boundary rather than just clamping one save request.
Frontend and backend Docker builds passed.

The preview restart invalidated Inker's disposable JWT and its next Save redirected the browser to login.
The two unsaved additions were reconstructed from the pre-restart inspection, with all saved timeline/header widgets compared against the SQLite backup.
For subsequent preview restarts, persist or export any unsaved design before restarting; a successful container rebuild does not preserve browser draft state.
Backed up the original persisted screen database as `kindle/reference/inker-preview-data/before-weather-trackers.sqlite` before changing the preview.

`kindle/preview/style-dashboard.py` applies the inspected layout once and refuses to overwrite an already styled design.
It preserves all timeline/header geometry, the picture URL/fit mode and weather content selections; only weather typography and placement change.
Weather occupies a quiet inset below the left-side focus entries; the picture occupies a matching-width framed area below the right-side events.
Three separate cards show `SPAA: X days`, `Edge: X days` and `Lying: X days`, with pending individual end-of-day check-ins.
Counts remain placeholders rather than invented personal data.
The real reminder/persistence implementation is still behind the implementation-plan approval gate.
The user has not confirmed check-in time, initial counts or reset behaviour.

`python3 kindle/preview/test-preview.py` compares the full styled widget payload against the original SQLite snapshot and expected targeted changes.
Its isolated API regression design proves create/update accept layers 140/141 while rejecting negative, fractional and overflowing layer values without changing saved data.
The test verifies ownership before deleting only its temporary design.
Both checks passed.
`python3 kindle/preview/seed-inker.py --check-pixels --publish-sample` validated and published the 158-widget design as a native 2480 by 1860 PNG using all 16 gray levels.
The inspected sample was 86,179 bytes; live weather and clock changes may change output size.
The picture area is still empty, so this does not validate a real photo's grayscale conversion or framing.
Inker's existing image upload/conversion path still advertises 1-bit dithering; evaluate that separately when an image is provided rather than claiming the whole photo pipeline is already grayscale-safe.

### Delivery self-check

The styled design is saved and usable for review, but reminders, live counters and physical Scribe rendering remain unimplemented or unverified.

| Axis | Score | Evidence and improvement |
| --- | --- | --- |
| Accuracy | 4/5 | Native grayscale and widget-preservation checks pass; verify a real photo and physical Scribe next. |
| Completeness | 3/5 | All requested elements are present visually; production check-in prompts remain behind plan approval. |
| Clarity | 4/5 | Preview-only controls and placeholder counts are labelled; select the real picture to replace the empty upload area. |
| Actionability | 4/5 | Screen 4 is saved and ready for live review; confirm evening time and counter rules before implementation. |
| Conciseness | 4/5 | No new runtime dependencies; the styling and regression scripts exist to reproduce and verify the changes. |

Overall: 3.8/5.
Highest-impact next steps are approving the tracker behaviour, selecting a picture, and validating the real device.
The user may reasonably rate completeness lower until the check-ins are functional; do not present the mockup as a finished tracker feature.

## Support-row placement correction

The user rejected placing weather and picture tiles over evening calendar slots, despite those slots being empty in the synthetic fixture.
The blank portions of a timeline are reserved for future events, not available space for unrelated content.
Moved weather, all three trackers and the picture into a dedicated row between the Pomodoro strip and the focus/calendar headings.
All support cards now end at pixel 510; the column headings occupy 540 through 646 and the timeline starts at 650.
The timeline still covers the complete 6 AM to midnight range, ending at 1700 with a 1050-pixel span.
Narrowed fixture event cards to 60 pixels high to preserve separation on the slightly denser scale.
The analog clock accepts `timelineHeight` so its position matches the rescaled ticks, start dots and duration marks in both the editor and server renders.
Earlier preview designs retain the default 1190-pixel clock scale.
Weather settings and the empty picture URL/contain fit mode were preserved.

`kindle/preview/relocate-support.py` performs targeted geometry changes, checks the expected source layout and refuses to overwrite an already moved design.
The source persisted layout was backed up as `kindle/reference/inker-preview-data/before-support-row.sqlite`; its published PNG was retained as `old-support-tiles.png`.
The browser had no unsaved edits before the preview restart, avoiding the previous JWT/draft-loss trap.
Frontend/backend builds, full layout/layer regression tests, clock geometry tests, native grayscale pixel checks and reverse application of the reusable source patch all passed.
The first inspected revised PNG was 82,916 bytes at 2480 by 1860, with all 16 gray values.
The saved editor readback showed the live clock at 1:27 PM with the expected 434.583-pixel offset on the new scale.
Visually inspected the support row, column headings, complete evening timeline and separated event cards before reopening live review.
Self-check remains accuracy 4/5, completeness 3/5, clarity 4/5, actionability 4/5 and conciseness 4/5: this corrects layout placement, not the still-pending production integrations or real picture/device validation.

## Approved design and raised buttons

The user approved the support-row design, requested a final 3D button effect, and reported making the weather widget smaller.
The browser contained unsaved changes, so saved those through the normal designer Save flow before making any API edits.
The saved design had 157 widgets, with weather geometry x=74, y=266, width=331, height=244 and its existing weather configuration unchanged.
The weather title had also been removed by the user; it was not recreated.
Backed up this approved persisted state as `kindle/reference/inker-preview-data/before-raised-buttons.sqlite` and retained its rendered capture as `before-raised-buttons.png`.

`kindle/preview/raise-buttons.py` adds six-pixel bottom/right shadows and three-pixel bottom/right bevels to Start focus, Name / recent, 25 / 5 min and + Event.
It reuses editable Rectangle widgets rather than adding dependencies or changing the Inker rendering source.
The face remains white with a black outline; shadow and bevel values are exact members of the 16-level grayscale palette.
Exit to reading remains the approved text link, not an invented fifth button.
All 157 existing widgets are preserved byte-for-byte in their editable fields, including the resized weather geometry and removed title.
The resulting 173-widget sample remains a design mockup; the effects do not add working timer/calendar actions or pressed-state interactions.

The regression check compares every widget against the approved backup plus only the expected button decoration additions.
Pixel checks verify all four native-rendered shadows at gray 136 and bevels at gray 221, with the native PNG still containing only the 16 allowed gray levels.
Layout preservation, shared layer validation, native grayscale/shadow checks, source-patch verification and whitespace checks passed.
Visually inspected the 81,237-byte full-resolution PNG before handing the live review back.
Self-check for this styling request: accuracy 4/5 because physical Scribe viewing remains unverified; completeness 5/5 for all four requested button faces and preserved weather; clarity 4/5 because operational controls are still labelled preview-only; actionability 4/5 because the saved editor is reviewable but not the final Kindle app; conciseness 4/5 because the replay script avoids any renderer or dependency changes.
Design approval does not replace the separate implementation or commit approvals.

## Split event cards and visible button refresh

The user requested event names on the left and time ranges on the right of each event card.
All eight fixture cards now use a name/metadata column and a right-aligned monospace time column, separated by a subtle gray divider.
Focus duration and source-calendar labels remain beneath their respective names, rather than being discarded during the split.
The shared timeline, actual-duration bars, weather resize, picture and trackers are unchanged.
`kindle/preview/split-events.py` checks the expected existing card geometry before applying these targeted changes.

The user also reported seeing no button changes.
The live editor still displayed the 157-widget draft while the server-rendered image contained 173 widgets with the initial button decoration.
The review generator reuses an already-open page and did not itself refresh the saved design into the editor.
Explicitly reload the editor after out-of-band API edits and confirm the saved widget count before injecting/handoff; a correct PNG alone does not prove the user sees the change.
Also strengthened the four buttons to ten-pixel dark shadows, four-pixel bevels, pale-gray faces and white top/left highlights.
Native pixel checks confirm shadow 102, bevel 187, face 238 and highlight 255 without dithering.

### Preview SQLite backup trap and persistence verification

Opening the live Docker-mounted SQLite database with the host's `sqlite3` backup command orphaned the backend's open WAL/SHM files.
The mounted database and host backup reported 157 widgets while the backend's active connections returned the latest 197-widget design.
Inspecting the backend's file descriptors as its own UID 996 showed `inker.db-wal (deleted)` and `inker.db-shm (deleted)`.
This was an observed persistence hazard, not merely a stale-render hypothesis.
The complete latest editable widget payload was compared against the saved user baseline plus the replay transformations before any restart.
That comparison passed, including the exact user weather changes.
Gracefully stopped and restarted only the disposable Inker preview; the resulting database and API both retained the 197-widget layout.
`kindle/preview/recover-preview.py` verified the reconstructed payload but reported that recovery was unnecessary after the graceful checkpoint.
No forced process kill or restoration of an older user design occurred.

Do not open the live mounted database with host SQLite clients.
Create a frozen snapshot inside the container under the backend UID instead, and inspect only that frozen file on the host.
The tested snapshot recipe was:

```sh
rtk proxy docker exec -u 996 edisplay-inker-review bun -e 'import {Database} from "bun:sqlite";import fs from "node:fs";const db=new Database("/app/uploads/inker.db",{readonly:true});fs.writeFileSync("/app/uploads/verified-event-columns.sqlite",db.serialize(),{flag:"wx"});db.close();'
```

The frozen `verified-event-columns.sqlite` snapshot contains 197 widgets and passes SQLite integrity checking.
Repeated the full layout/layer checks and native grayscale/button pixel checks after restart; all passed.
The final verification render was 82,627 bytes at 2480 by 1860; live clock/weather data can vary the file size.
After explicit reload and reauthentication, the real editor displayed 197 saved widgets, eight standalone time ranges and loaded Chatsworth weather.
Inspected both the native image and the live editor screenshot before handoff.
Self-check: accuracy 4/5 because physical Scribe rendering remains untested; completeness 5/5 for the requested event split and visible button correction; clarity 4/5 because live controls remain mockups; actionability 4/5 because the refreshed saved editor is ready for review; conciseness 4/5 because no renderer/dependency changes were needed for this styling.
