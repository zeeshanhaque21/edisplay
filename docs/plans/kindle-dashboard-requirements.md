# Interactive Kindle Scribe dashboard

## Approval and scope

The user confirmed these requirements with "looks good" after the design interview.
This confirms product requirements, not permission to commit code or bypass the implementation-plan gate.
On October 6, the user explicitly approved the revised support-row design with "perfect. I approve the design."
Their final styling request adds a subtle raised effect to the buttons while retaining their smaller weather widget.
The user subsequently authorized merging the design and starting the WorkBuddy implementation on October 6.
The server is LAN-only, and the dashboard runs only when opened on the Kindle.
Normal Kindle reading and note-taking must remain available.
Existing ESP, NOOK, image-rendering and TRMNL clients must continue working.

## Thermostat

- Show indoor temperature from the user's Nest thermostat in a compact bottom-right tile.
- Tapping the tile opens target-temperature and HVAC-mode controls.
- Offer only the modes, units, bounds and setpoint shapes supported by the actual Home Assistant climate entity.
- Changes require an explicit Apply action.
- Show confirmed Home Assistant readback rather than treating submission as confirmed thermostat state.
- Leave schedules and advanced Nest settings out of the first version.

## Calendar

- Use the Google account `zhaque.mail@gmail.com`.
- Show today's primary-calendar events plus the Layla and Akkasuddin secondary calendars.
- Show titles, event times and all-day entries on the agenda.
- Tapping an entry opens its description and an event detail view.
- Allow creating, editing and deleting events on calendars the user owns.
- Require explicit Save and delete confirmation.
- Shared read-only calendars remain view-only.
- Recurring-event edits and deletions affect the selected occurrence by default.
- Treat descriptions as untrusted text, never executable HTML.
- Respect calendar timezones, all-day dates and events crossing local midnight.

## Pomodoro and actual-time tracking

- Keep the timer strip available at the top of the dashboard and its detail/edit views.
- Default to 25 minutes of focus and 5 minutes of break.
- Allow changing these durations on the Kindle.
- Duration changes affect the next session, not an already-running session.
- Provide Start, Pause, Resume and stop/reset actions.
- Choose a task from an agenda event or enter a session name before starting focus.
- Suggest the 10 most recently used unique session names, most recent first.
- Persist this LRU list across app closures and server restarts.
- A running timer continues when the dashboard closes or the Kindle sleeps.
- At expiry, finish the current session and wait for the user to start the break or next focus session.
- Do not automatically log unattended subsequent sessions.
- Record completed and early-stopped focus sessions in a dedicated Focus Log calendar.
- Preserve actual focused duration and timestamps, excluding paused intervals.
- Keep a durable server-side session record before attempting Google synchronization.
- Retain failed synchronization for retry without duplicate calendar entries.
- Timer records describe user-started timer activity, not a claim that physical work was observed.
- Update the visible countdown at minute granularity, with immediate feedback for user actions.

## Daily trackers

- Show three separate counters labelled `SPAA: X days`, `Edge: X days`, and `Lying: X days`.
- Ask whether each tracker remained on track at the end of the local day, with separate answers rather than one shared confirmation.
- Persist answers and counters through closing the dashboard, Kindle sleep and server restarts.
- Do not interpret an unanswered prompt as success or failure.
- Keep unanswered check-ins available next time the dashboard opens, without interrupting reading or notes.
- Store tracker records privately on the LAN server, not in the shared family calendars or Focus Log calendar.

Proposed counting rule, not yet confirmed: an explicit on-track answer adds one day; an off-track answer resets only that tracker to zero.
Apply each tracker/date answer at most once, including retries and reopening the client.
Confirm the preferred evening prompt time and the initial counter values before implementing live counters.
The Inker preview uses `X` placeholders and does not record check-in answers yet.

## Weather and picture

- Preserve the user's Chatsworth weather location, Fahrenheit units and selected weather fields.
- Use a dedicated support row above the focus/calendar headings for weather, picture and daily trackers.
- Keep the full 6 AM to midnight event lanes free of unrelated tiles, including hours with no current sample events.
- Preserve the chosen picture URL and fit mode when styling the widget.
- An empty picture widget remains an upload space; do not choose personal imagery for the user.

## UX and security

- First review a clickable layout, then validate the actual Scribe package on the device.
- Use a persistent top timer strip, a large agenda area and a compact thermostat tile.
- Use the panel's full 1860 by 2480 resolution, oriented as 2480 by 1860 landscape, with 16 gray levels and no black-and-white dithering.
- Show the current local time in the top bar, separate from the Pomodoro countdown.
- Give the four rectangular action buttons a restrained 3D appearance using crisp grayscale shadows and bevels, without dithering or blurred shadows.
- Represent the current time with a small analog clock positioned on the central timeline.
- Run the shared timeline from 6 AM through midnight, with both clocks using `America/Los_Angeles`.
- Place actual Focus Log sessions left of a shared central timeline and scheduled calendar events right of it.
- Align both sides to the same time scale, mark event starts with dots on the central line, and show event periods beside that line.
- Split each focus/calendar event card into a left name/metadata area and a right-aligned time-range area, separated by a subtle vertical line.
- Make raised-button styling visibly apparent in the scaled live editor as well as the native rendered image.
- Review touch-target sizes, text legibility, keyboard entry, scrolling, confirmations, e-ink refresh and ghosting.
- Provide a touch-operated on-screen keyboard when an editable field needs input, without requiring a connected hardware keyboard.
- Cover session names, event titles and descriptions, and appropriate numeric/date/time inputs with the correct focused-field behavior.
- Keep the active field and persistent timer strip visible while entering text, with usable landscape touch targets and clear Done and Cancel actions.
- Done accepts the field input and closes the keyboard; it must not implicitly Save an event, Apply thermostat changes or Start a timer.
- Cancel and navigation/exit must dismiss the keyboard cleanly without changing real records or interfering with normal Kindle reading and notes.
- Verify actual on-screen key taps insert, correct and submit draft text in representative timer and event forms; desktop text injection alone is not keyboard proof.
- Use the existing device keyboard only if its activation, focus and dismissal are verified; otherwise implement a local native fallback without boot hooks or shared-service changes.
- Verify exiting the app and returning to normal reading and notes.
- Keep Google OAuth credentials and the Home Assistant token on moonscape only.
- The Kindle receives only its own device-scoped credential.
- Never put the server's shared admin credential on the Kindle.
- Allowlist accessible calendars and the selected climate entity on the server.
- Reject unauthorized, malformed, duplicate and stale mutations.
- Never test by modifying unrelated real appointments or changing the real thermostat without a specifically approved smoke action.

## Verified setup facts

The primary checkout is `/Users/zeeshanhaque/Projects/homeassistant/edisplay`.
The user supplied Kindle SSH access as `ssh root@192.168.68.133 -p 2222`.
Initial key-only BatchMode access failed, but an explicit empty-password SSH login succeeded after the user's clarification.
Read-only inspection verified firmware 5.18.3, ARMv7 Linux, an active 1860 by 2480 8-bit framebuffer, and the existing client binary under `/mnt/us/extensions/edisplay-kindle/bin/`.
The framebuffer's 1872 by 4960 virtual allocation is stride and double-buffer metadata, not the physical panel resolution.
The installed GTK2 `libinput.so` advertises the Kindle Input Method and `com.lab126.keyboard`; automatic keyboard activation, field focus, insertion and dismissal still need live validation.
The server health endpoint at `http://192.168.68.119:8096/healthz` responds successfully.
The live moonscape container is healthy and reports version `66a50a2`.
The server's current configuration enables demo mode and has no configured Scribe device.
The server `.env` has no populated `HA_TOKEN` field.
An authenticated read-only probe to Home Assistant at `http://192.168.68.112:8123` now succeeds.
The token was obtained through the user's corrected Bitwarden Secrets Manager `hass` lookup and used opaquely inside a child process.
Its value was never printed, returned as tool output or written into these documents.
No token has yet been persisted to edisplay's server environment.
The actual entity is `climate.thermostat`, named Thermostat.
Home Assistant reports Fahrenheit units, timezone `America/Los_Angeles`, modes `heat`, `cool`, `heat_cool` and `off`, and setpoint bounds of 50 to 90 degrees Fahrenheit.
At the time of the probe, the thermostat was in cool mode, with indoor temperature 79 degrees Fahrenheit and target temperature 77 degrees Fahrenheit.
These readings are a timestamped discovery sample, not permanently current values.
The account `zhaque.mail@gmail.com` is authenticated through the Mac's `gws-axi` installation.
Listing its calendar metadata succeeds.
The available secondary calendars are Layla, Akkasuddin, TripIt, Muslim Holidays and Holidays in United States.
The first two have owner access, and the remaining three have reader access.
The user selected Layla and Akkasuddin.
The TripIt and holiday calendars are excluded from this version.
Working Mac Google access is not evidence of server-side OAuth provisioning or appropriate production scopes.
No Google credentials have been copied to moonscape.
No calendar events or thermostat settings have been changed.

## Remaining setup prerequisites

1. Securely provision the verified Home Assistant credential on moonscape without exposing its value.
2. Handle the verified entity's heat/cool dual-setpoint mode as well as its single-setpoint modes.
3. Provision server-side Google Calendar access with the minimum scopes required by the approved functions.
4. Locate or create the dedicated Focus Log calendar after checking for an existing one.
5. Confirm the Scribe model/firmware, installed client version and the practical path for transferring and testing an updated package.
6. Implementation authorization is satisfied by the October 6 instruction to build out the approved design.
7. Design commits and merge are authorized; remote publishing, live mutation and release gates remain separate.

## Repository hygiene

Git status was clean after the existing `c178143 feat(kindle): add Scribe client` commit.
No git remote is currently configured, so filing the required GitHub tracking issue is blocked until the repository is identified.
Canonical planning and review documents belong in this primary checkout's `docs/` directory.
