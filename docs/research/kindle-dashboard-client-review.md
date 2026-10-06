# Kindle dashboard client review (independent critic)

Reviewer: fresh independent critic subagent, native GTK2 Scribe client lane.
Date: 2026-10-06.
Reviewed artifact: worktree `/Users/zeeshanhaque/Projects/homeassistant/edisplay/.treehouse/.treehouse/edisplay-93c899/4/edisplay`, branch `feat/scribe-client`, HEAD `84be880` (on top of `74c4045`, `00e97a0`), base `b5a0e60`.
Report path: `/Users/zeeshanhaque/Projects/homeassistant/edisplay/docs/research/kindle-dashboard-client-review.md`.
Lease: assigned treehouse slot 4. No commit, merge, push, lease return, deploy, or tracked source edit was performed.
Other lanes read only for contract compatibility: core repair build (slot 2, `522b9e5`), integrations (slot 3, `70cfbce`). No source or report of theirs was edited.

## Verdict

DO-NOT-MERGE.

The client builds for the real ARM target, renders a 2480x1860 landscape screenshot, and completes a real timer-callback roundtrip against the fixture. But three accepted behaviors are unimplemented, one is a reproducibility-honesty gap, and one is a memory-safety defect proven under AddressSanitizer. The approved native reference also differs materially from the rendered artifact in required elements.

Severity counts: 1 blocking, 5 high, 4 medium, 3 low plus 1 gate.

## Evidence and reproduction (what actually ran)

All commands ran on this host (macOS 26), Docker `29.4.0` via OrbStack, image `edisplay-kindle-build:local` (linux/amd64). Toolchain: `/Users/zeeshanhaque/x-tools/arm-kindlehf-linux-gnueabihf`, SDK `/Users/zeeshanhaque/kindle-sdk` read-only.

Full smoke, run against the assigned worktree exactly as `kindle/tests/run_scribe_smoke.sh` documents:

```
docker run --rm \
  -v /Users/zeeshanhaque/x-tools:/root/x-tools \
  -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro \
  -v <worktree>/kindle:/kindle \
  edisplay-kindle-build:local \
  bash -lc 'cd /kindle/edisplay-kindle && bash /kindle/tests/run_scribe_smoke.sh /kindle/edisplay-kindle'
```

Observed (fresh, this review):

```
== 4. run under Xvfb ==
PASS: dashboard rendered and timer callback dispatched
ARTIFACT: /kindle/build-test/scribe-dashboard.png
scribe-dashboard.png PNG 2480x1860 2480x1860+0+0 8-bit sRGB 73619B
== 5. assert fixture saw the timer callback ==
PASS: fixture recorded timer action start
SMOKE PASS
```

Fixture log after the run:

```json
{"count": 2, "timer_actions": [{"request_id": "scribe-test-1791323409-1", "revision": "1", "action": "start"}], "event_writes": [], "thermostat_applies": []}
```

ARM target identity (fresh build, not a stale ELF):

```
ELF 32-bit LSB executable, ARM, EABI5 version 1 (GNU/Linux),
dynamically linked, interpreter /lib/ld-linux-armhf.so.3,
for GNU/Linux 4.1.0, with debug_info, not stripped
Machine: ARM  Flags: 0x5000400, Version5 EABI, hard-float ABI
sha256 6d5dca1ab4c5139aa8be5d02649ead21ce71a1bdb89c627170fed136bcf9038f
```

Target build ran inside the container under the documented cross file `/root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt`; `readelf -h | grep -q ARM` gates step 4, which was reached, so the ARM build genuinely succeeded. The ARM binary cannot run on this host; the rendered artifact is the x86 Xvfb build from the same translation unit (this is a host-only render, not a Kindle render).

Rendered artifact (inspected visually in this review, not inferred from source): `.../edisplay-93c899/4/edisplay/kindle/build-test/scribe-dashboard.png`, sha256 `6fe6084edb753578b3c5b3094549ca4f55df96bea0822eea1967a5f8c5da65cb`.

Approved reference (inspected): `/Users/zeeshanhaque/Projects/homeassistant/edisplay/kindle/reference/inker-preview-data/captures/capture_4.png`, 2480x1860 RGB.

## Visual comparison: rendered artifact vs approved reference

Rendered artifact content, as actually seen:

- Top strip: `Timer: idle` with Start, Pause, Resume, Stop, Reset buttons; top-right `Tue 6 21:42`.
- `Focus Log` and `Agenda` headers; `now` plus a filled dot between columns.
- `Weather unavailable` frame (left), three tracker frames reading `SPAA: disabled`, `Edge: disabled`, `Lying: disabled`, and an empty picture frame (right).
- Two cards near the bottom: `Deep work 21:42 - 21:42` (left) and `Standup 21:42 - 22:42` (right); `Holiday / all day` pinned to the Agenda column top.
- Footer: `71F -> target 70 synced` plus Calendar, Thermostat, Settings, Exit.

Approved reference content, as actually seen:

- `FOCUS & FAMILY`, `NOW 01:38 PM`, date, `Exit to reading`.
- Large `25:00`, `Ready to focus`, and explicit `Start focus`, `Name / recent`, `25 / 5 min` controls.
- Weather tile with a real temperature, humidity and location; trackers with `X days` and check-in text; a PICTURE tile with an upload prompt.
- `FOCUS LOG / Actual time / 1h 45m today`, a center rail with `6 AM`..`12 AM` hour labels, a small analog clock on the rail, event start dots on the rail, and multiple filled focus cards on the left and calendar cards on the right, each with a name-left / time-right divider.
- Footer legend lines and `NEST 79 F / Cool 77 F`.

Measured geometry of rendered frames (pixel bounding boxes of visible borders):

| Region | Design JSON | Rendered artifact | Delta |
|---|---|---|---|
| Weather frame | x74 y266 331x244 | x88..417 (w329), y346..588 (h242) | +14 x, +80 y |
| Tracker 1 frame | x750 y390 306x120 | x764..1068 (w304), y470..588 (h118) | +14 x, +80 y |
| Picture frame | x1796 y348 588x122 | x1810..2396 (w586), y428..548 (h120) | +14 x, +80 y |
| Agenda card top row | y ~column top | border rows y150..223 | offset consistent |

The sizes match the design to within a couple of pixels, but every element is shifted by roughly +80 px vertically because the persistent timer strip is stacked above the fixed canvas rather than reserving or overlaying its height. The builder report (`docs/research/kindle-dashboard-client-build.md`, "Geometry verification") states the weather text matches surface `(74, 266)`; that is not true of the rendered artifact, where the weather frame sits at y346. This is a report-vs-evidence discrepancy.

Findings from this comparison:

- BLOCKING-C1 (below) covers the missing required controls; the missing hour rail and analog clock are filed as H1.

## Findings

### BLOCKING-C1: Required in-view timer controls are absent (name/recent and 25-5 durations)

Requirement (approved `docs/plans/kindle-dashboard-requirements.md`, Pomodoro section): "Allow changing these durations on the Kindle. Duration changes affect the next session... Choose a task from an agenda event or enter a session name before starting focus. Suggest the 10 most recently used unique session names, most recent first."
Contract (`docs/plans/kindle-dashboard-build-contract.md`): timer actions include `settings` with `name`, `phase`, `focus_minutes` and `break_minutes`.

Source `kindle/edisplay-kindle/src/scribe_client.cpp`:

- `buildTimerStrip()` (lines 1114-1130) renders only the countdown label plus Start, Pause, Resume, Stop, Reset. There is no name or recent-name selector, and no 25/5 duration editor.
- `parseDashboard` reads `recent_names` (lines 419-420) and `focus_minutes`/`break_minutes` (lines 276-277) into state, but nothing renders them and no `settings` action is ever sent. `timerStart` (line 1437) hardcodes `action":"start"` with no name or phase.

The approved reference shows `Name / recent` and `25 / 5 min` buttons; the rendered artifact has neither. This is unimplemented scope, not a later live-integration limitation. The `settings` action, phase selection and the 10-name LRU surface are client-side requirements and cannot be satisfied by the server.

### BLOCKING/HIGH-C2: Action worker dereferences the app after it is destroyed (use-after-free), proven under ASan

Source `kindle/edisplay-kindle/src/scribe_client.cpp`:

- `runScribeClient` (line 1774) holds `ScribeApp app` as a **stack object**; window `destroy` is wired to `gtk_main_quit` (line 1773), so closing the window or tapping Exit returns from `gtk_main()`, destroys `app`, and runs `~ScribeApp` (lines 793-796: `cancelPending()` then `pthread_mutex_destroy(&mutex_)`).
- `sendAction` (lines 1056-1078) attaches the worker with `pthread_detach`; it cannot be joined. `actionThread` (lines 1080-1091) reads `app->action_` at line 1085 **after** `http_.perform` returns, then dereferences `app` again at line 1088.
- If the app is destroyed while the worker is still inside curl, line 1085 reads a destroyed stack object; the destructor also destroys a mutex a detached worker may still touch.

Repro (critic probe, untracked, under the assigned tree only): `kindle/build-test/lifetime_probe2.cpp`. It includes the real translation unit, clicks Start against a server that delays 4 seconds, exits the app scope, and waits. Built with `-fsanitize=address` inside the build container and run under Xvfb.

Observed (authoritative excerpt):

```
PROBE2: scope exited
==24==ERROR: AddressSanitizer: stack-use-after-scope ... at ScribeApp::actionThread
    #0 ScribeApp::actionThread(void*) .../scribe_client.cpp:1085
Address ... is located in stack of thread T0 ... frame main lifetime_probe2.cpp:28
  [256, 1504) 'app' (line 35) <== Memory access at offset 1496 is inside this variable
Thread T15 created by T0 here: ScribeApp::sendAction ... scribe_client.cpp:1076
```

A second probe (`kindle/build-test/lifetime_probe.cpp`, refresh-only) exited cleanly, which confirms the defect is specifically the action path (`actionThread`), not the refresh path. The refresh path still stores `out->app = task->app` after freeing but does not dereference it after `g_idle_add`, so it did not fault in this probe.

Impact: the "safe page/App lifetime under in-flight callback and 60s tick, no use-after-free/detached-thread exit deadlock" acceptance clause is violated. The trigger is the ordinary Exit / window-close path while any dashboard action is in flight (a slow or stalled network makes it likely on device).

### HIGH-C3: Timeline hour rail, analog clock and start-dot markers are missing

Requirement: "Represent the current time with a small analog clock positioned on the central timeline. Run the shared timeline from 6 AM through midnight... mark event starts with dots on the central line."
Design JSON: `timeline.analogClockSize: 56`, `timeline.x: 1240, top: 650, height: 1050`.

Source: `buildClockMarker()` (lines 1390-1398) renders only a `now` label and a single Unicode bullet. No hour labels (`6 AM`..`12 AM`) and no analog clock are drawn anywhere; the word `analog` does not appear in the source. The rendered artifact shows a lone `now` plus one dot at approximately x1228-1278, y140-169, and no rail axis.

The approved reference shows a full vertical rail with hour labels and a circular analog clock. This is a visible fidelity gap against the approved design, not a fixture artifact: the rail and clock are static chrome independent of fixture data.

### HIGH-C4: Clock and timeline use the host timezone, not `America/Los_Angeles`

Requirement: "both clocks using `America/Los_Angeles`" and "Respect calendar timezones, all-day dates and events crossing local midnight."

Source: `formatClock` (lines 470-476), `formatDateLabel` (lines 478-485) and `localMinutes` (lines 464-468) all call `localtime_r` on the process timezone. There is no `setenv("TZ", ...)` or `tzset()` anywhere, and the `timezone` field parsed from the server (line ~262) is never applied. `parseDashboard` reads it but no consumer forces LA.

Observed in the render: the fixture `server_time` is `2026-10-06T21:42:38Z` and the artifact shows `Tue 6 21:42`, i.e. the container's UTC time, not LA (which would be 14:42). On a US-configured device the host TZ happens to equal LA, but the client itself does not honor the contract timezone. Any other device TZ renders wrong wall-clock time and wrong timeline placement, including DST boundaries.

### HIGH-C5: Late-evening cards can be clipped under the footer

Source: `renderDashboard` (line 1161) sizes the canvas `kScreenHeight - kFooterRowHeight` (1860 - 140 = 1720) and `layoutMinute` (line 688) maps midnight to `kTimelineTop + kTimelineHeight` = 650 + 1050 = 1700, before the ~80 px timer-strip offset. A card at, for example, 11 PM lands near y1658 plus the strip offset, with a 60 px card height, pushing its bottom past 1720 into the footer band.

Observed in the fixture render: the bottom cards sit at approximately y1704-1764, overlapping the top of the 140 px footer band. With this fixture the labels remain legible, but a later event or the real strip offset clips card content. The approved geometry assumed no stacked strip.

### HIGH-C6: No retry path and request_id is not stable across a user retry

Contract: "Changes use durable request IDs for retry safety" and timer mutations carry `request_id`; the requirement says "Retain failed synchronization for retry without duplicate calendar entries" and "single-operation retries don't cause duplicate provider writes."

Source: the comment at line 1054 states "request_id stays stable across retries," but every payload builder calls `nextRequestId()` freshly (`timerStart` line 1438, `saveEvent` line 1559, `confirmDelete` line 1593, `applyThermostat` line 1629). `nextRequestId` (lines 1429-1435) increments a counter each call. `sendAction` guards re-entry with `backendBusy_` (line 1057) but implements no retry, and a user re-tapping after a failure generates a new `request_id`, so the server sees a different request and can double-write.

The smoke test asserts the first action carries a `request_id` but never exercises a resend with the same id, so this path is untested.

### MEDIUM-C7: Delete/PATCH do not send the ETag in a condition header

Contract: "`PATCH /dashboard/calendar/events/{id}` Update selected occurrence with the saved ETag" and "`DELETE ...` Delete selected occurrence after confirmation with `If-Match`."

Source: `HttpRequest` (line 580) carries only `token`; the curl builder (lines 623-639) emits only `Access-Token` and `Content-Type`. `saveEvent` (line 1569) and `confirmDelete` (line 1593) put `etag` in the JSON body, never in an `If-Match` header.

The repaired core interface `DeleteEvent(ctx, calendarID, eventID, etag string)` and `CalendarWrite.ETag` (`server/internal/api/dashboard.go` lines 38, 52, 59) suggest the core may accept body-sourced ETags, but at this commit the calendar routes are still `providerUnavailable("calendar")` returning 503 (`server/internal/api/api.go` lines 93-96), so body-vs-header compatibility is unverifiable. Treat as a contract deviation to resolve before integration, not a confirmed break.

### MEDIUM-C8: Editor emits zoneless datetimes

Source: `saveEvent` (lines 1566-1567) builds `start`/`end` as `date + "T" + HH:MM + ":00"` with no timezone offset, from `event.start.substr(11, 5)` (line 1533). The server interprets these in the contract timezone, so a device in a different zone, or a DST-transition day, can shift an event. Combined with C4 this is a local-date correctness gap.

### MEDIUM-C9: Expanded fixture covers only the Start path

`kindle/tests/scribe_smoke.cpp` loads the dashboard and emits exactly one button (`Start`) and asserts one timer action. `fixture_api.py` implements POST timer, POST thermostat, POST calendar create, PATCH and DELETE calendar, and returns 503 for tracker check-in, but the smoke never exercises Save, Edit, Delete confirm, Nest Apply, tracker check-in, or a 409 conflict draft-retention roundtrip. The builder report's "real callbacks" claim rests on this single Start path. The flows exist in source (detail view with plain-text description, create/edit with explicit Save and single-occurrence ETag, delete confirm dialog, Nest Apply with readback, draft-retained messaging at lines 966-987) but remain unproven by any automated check.

### MEDIUM-C10: `action_` is a single shared slot with no guard against overlap

Source: `sendAction` (line 1068) sets `action_` on the UI thread; `actionThread` (lines 1080-1088) reads and clears it. `backendBusy_` blocks a second `sendAction` from the UI thread while one is pending, but there is no atomicity between "worker finished and queued `g_idle_add`" and "worker cleared `action_`," nor protection if the idle handler for a prior action runs after a new action started. This is a latent correctness risk on top of C2; the smoke test does not exercise concurrent or rapid actions.

### LOW-C11: No client-side length limits on user text

Requirement: "input name/descriptions support escaping, limits, plain text, correctly UTF-8." `addEntry` (lines 860-871) never calls `gtk_entry_set_max_length`, so name and description have no client limit. `jsonEscape` (lines 750-772) escapes `"`, `\`, `\n`, `\r`, `\t` and control bytes, and passes UTF-8 bytes through unchanged, which is valid JSON, but there is no explicit byte cap.

### LOW-C12: Rust-prompt hazard not the case here; curl is argv-safe

Security posture is mostly good and reviewed explicitly: curl is invoked through `HttpClient::run(args, ...)` with an argv vector and no shell (lines 600-653), so user text and the picture URL cannot inject shell metacharacters; only the device `Access-Token` is used, never an admin credential; the settings page saves `base_url`, `device_id`, `access_token` only. The picture loader (lines 1698-1724) is restricted to `http(s)` and never treats local paths as remote. No injection found. Recorded as low/informational.

### LOW-C13: KUAL menu label implies the dashboard but launches the image client

`kindle/edisplay-kindle/menu.json` names the entry "edisplay dashboard" and runs `bin/launch.sh`, which starts the binary with no `--interactive` flag. Opt-in is honored (dashboard requires `interactive=1` or `--interactive`, `main.cpp` lines 436-459), and no boot hooks exist, but a fresh install shows a dashboard-labelled entry that opens the image client. Cosmetic/UX confusion only.

## Acceptance checklist

| Clause | Result |
|---|---|
| Opt-in native landscape, image client preserved | PASS (main.cpp lines 436-459; launch.sh passes no flag) |
| No boot hooks | PASS (menu.json action is opt-in KUAL; no autostart/init hook found) |
| Exact weather/tracker/picture/timeline geometry | PARTIAL (sizes match; every element shifted ~+80 y; rail/clock absent) |
| 16 gray levels, no B&W dithering | NOT PROVEN in any renderable path (see gate) |
| Persistent timer strip across views, local time vs countdown | PASS (strip on dashboard/detail/editor/Nest/settings; left countdown, right date+time) |
| Adjustable next 25/5, phase, name/recent, 10 LRU names | FAIL (BLOCKING-C1) |
| Duplicate request-id retry, revision freshness | FAIL (HIGH-C6) |
| Network off GTK UI thread | PASS (pthread worker + g_idle marshal, lines 920-1091) |
| Safe App lifetime under in-flight callback | FAIL (BLOCKING-C2, ASan-proven) |
| Stale states preserved, errors honest | PASS (last-known retained; 409/503/embedded-error handled, lines 938-1003) |
| Auth via device Access-Token, never admin | PASS (only `Access-Token` sent) |
| No shell injection / UTF-8 / escaping | PARTIAL (argv-safe and escaped; no length limits, LOW-C11) |
| JSON shape matches real core contract | PASS on shape (fixture response matches contract keys); ETag-in-header deviation MEDIUM-C7; core calendar routes still 503 |
| Fixture validates auth and realistic schema | PASS (`_authorized` returns 401 on bad token; `dashboard_state` uses contract fields, not invented ones) |
| Timed/all-day/cross-midnight/DST transform | PARTIAL (cross-midnight handled line 702; TZ not forced, HIGH-C4; zoneless editor, MEDIUM-C8) |
| No invented photos/weather/thermostat data | PASS (empty picture stays empty; unavailable weather labelled) |
| Countdowns/top clock refresh while visible | PARTIAL (60s tick code present; interval not asserted by any test) |
| Event detail / calendar create-edit-delete / Nest flows | PARTIAL in source, UNTESTED (MEDIUM-C9); delete confirm + draft retention present |
| OS keyboard / physical e-ink proof | GATE, unresolved (no device access) |

## Physical-device and input blockers (gate, not waived)

Not verifiable without an actual Scribe: real e-ink level quantization, ghosting, touch-target sizing, on-screen keyboard entry, and OS-level exit back to reading and notes. The existing ARM ELF build is genuine, but a target ELF is not proof of device rendering or input. This gate remains open and is not waived by the ARM build or the x86 render.

## 16-level question: display quantization vs screenshot quantization

Independent measurement of raw pixels, not source reading:

- Rendered artifact: 256 distinct gray values; dominant background gray 218 (GTK theme), with 255 and 238 present.
- Approved reference: exactly 16 distinct gray values; dominant background 255 (white).

The render is antialiased and theme-gray; the reference is 16-level white paper. The client does not quantize to 16 levels in any path this reviewer could observe; the builder report attributes quantization to "the on-device framebuffer stage," which cannot be verified here. Therefore the 16-level / no-dither claim is unproven in every path this review can execute, and the rendered artifact additionally does not match the approved reference's white background. Do not represent the host render as evidence of physical e-ink levels.

## Environment and scope notes

- Unavailable: no actual Scribe/USB/SSH; no live Google/Home Assistant/OAuth/token reads; no global package or SDK writes; no remote/publish. No real Home Assistant token was read.
- Core calendar/thermostat routes remain `providerUnavailable` 503 at the reviewed core commit, so end-to-end client-to-core mutation compatibility is not provable yet.
- Critic probes and the regenerated PNG live only under the assigned worktree `kindle/build-test/`; no tracked file was modified, and no report other than this one was written.

## Exact runnable checks

Full smoke (from the worktree root):

```
docker run --rm \
  -v /Users/zeeshanhaque/x-tools:/root/x-tools \
  -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro \
  -v <worktree>/kindle:/kindle \
  edisplay-kindle-build:local \
  bash -lc 'cd /kindle/edisplay-kindle && bash /kindle/tests/run_scribe_smoke.sh /kindle/edisplay-kindle'
```

Lifetime repro (ASan, proves BLOCKING-C2):

```
docker run --rm -v <worktree>/kindle:/kindle -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro \
  edisplay-kindle-build:local bash -lc '
    cd /kindle/edisplay-kindle
    FLAGS=$(pkg-config --cflags --libs gtk+-2.0 libcjson)
    g++ -std=c++11 -g -fsanitize=address -I src \
      /kindle/build-test/lifetime_probe2.cpp -o /kindle/build-test/lifetime_probe2 $FLAGS -pthread
    python3 /kindle/build-test/slow_server.py & DISPLAY=:96 Xvfb :96 -screen 0 2480x1860x24 -ac & sleep 1
    ASAN_OPTIONS=detect_leaks=0 /kindle/build-test/lifetime_probe2 /kindle/build-test/root'
```

Target vs host result: ARM (target) cross build succeeds and links; the ARM binary is a valid 32-bit ARM EABI5 hard-float ELF and cannot execute on this host. x86 (host) smoke under Xvfb passes and writes the 2480x1860 PNG. The screenshots under review are host renders only.

## Recommendation

Do not merge. Close BLOCKING-C1 (missing name/recent and 25-5 controls) and BLOCKING-C2 (action-thread use-after-free on the exit path) first, then HIGH-C3..C6 (missing rail/clock, host timezone, late-card clipping, no stable-id retry), then MEDIUM-C7..C10 (If-Match, zoneless editor, expanded callback coverage, single action slot). Keep the physical-device and input gate open. The ARM build, the render, and the single Start roundtrip are real partial evidence, but none of them is proof the interactive dashboard is device-ready.

## Self-review

- Independence: no builder source or report was edited; only reads for contract compatibility.
- Evidence discipline: the use-after-free is reproduced under ASan with a quoted stack trace, not inferred from reading; the geometry is measured from real pixels; the gray-level split is measured, not assumed.
- Honesty: the 16-level claim is explicitly marked unproven in every executable path; host-only renders are not claimed as device renders; the ETag deviation is flagged unverifiable rather than asserted as a break.
- Limitation: only the Start callback path is exercised by the shipped smoke; the remaining flows are judged from source, which is weaker evidence and is labelled as such.
