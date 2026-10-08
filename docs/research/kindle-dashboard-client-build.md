# Kindle dashboard client build report

Scope: the native GTK2 interactive Scribe client for the Kindle dashboard.
Owner: client worktree `feat/scribe-client`, base `b5a0e60`.
Status: implementation complete and verified by a fixture-backed end-to-end smoke test that renders a real 2480x1860 artifact and exercises a live control callback.

## Summary

The client adds an opt-in interactive front-end next to the existing image client.
The image client is untouched and still runs by default.
Setting `interactive=1` in `config.ini` or passing `--interactive` selects the new dashboard front-end.
The dashboard parses the shared HTTP contract, renders the approved absolute layout, and fires timer, calendar, and thermostat mutations on a worker thread while the GTK UI stays responsive.

## Deliverables

All paths are relative to the client worktree `kindle/` tree.

- `edisplay-kindle/src/scribe_client.cpp` - new interactive client (dashboard parse, persistent timer strip, absolute dashboard canvas, timeline with lanes, thermostat, trackers, calendar, worker threads, raised buttons).
- `edisplay-kindle/src/main.cpp` - opt-in dispatch to `scribe_client_main`; the image-client path is unchanged.
- `edisplay-kindle/meson.build` - adds `scribe_client.cpp` and switches the thread dependency to `threads` because the Kindle SDK ships an old GLib without the modern GThread API.
- `tests/fixture_api.py` - fixture implementing the shared HTTP contract with device-token auth and a per-mutation request log.
- `tests/scribe_smoke.cpp` - Xvfb UI smoke test that drives the real client translation unit.
- `tests/run_scribe_smoke.sh` - cross-compile, fixture, render, and assertion harness.

## Commits

- `74c4045` feat(kindle): interactive Scribe client with fixture smoke test.
- `00e97a0` feat(kindle): absolute-position Scribe dashboard to approved geometry.
- `84be880` feat(kindle): minute-level timer strip refresh in Scribe client.

All three commits are on `feat/scribe-client`, contain no agent co-author, and are not merged.

## Target build result

Cross-compiled for the device with the Kindle toolchain through the `edisplay-kindle-build:local` container.

- Toolchain: `/root/x-tools/arm-kindlehf-linux-gnueabihf` with `meson-crosscompile.txt`.
- Artifact: `edisplay-kindle/build-kindlehf/edisplay-kindle`, 2420036 bytes.
- Header: `Class: ELF32`, `Type: EXEC`, `Machine: ARM`.

Command:

```
docker run --rm \
  -v /Users/zeeshanhaque/x-tools:/root/x-tools \
  -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro \
  -v <worktree>/kindle:/kindle \
  edisplay-kindle-build:local \
  bash -lc 'cd /kindle/edisplay-kindle && meson setup --reconfigure \
    --cross-file /root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt build-kindlehf && \
    meson compile -C build-kindlehf'
```

## End-to-end smoke result

One representative native UI fixture render plus an HTTP control-callback roundtrip, as required before broader tests.
The harness cross-compiles the ARM target, starts the fixture, builds the smoke test for x86 from the same sources, runs it under Xvfb `:99`, writes the artifact, and asserts the timer mutation reached the fixture.

Command:

```
docker run --rm \
  -v /Users/zeeshanhaque/x-tools:/root/x-tools \
  -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro \
  -v <worktree>/kindle:/kindle \
  edisplay-kindle-build:local \
  bash -lc 'cd /kindle/edisplay-kindle && bash /kindle/tests/run_scribe_smoke.sh /kindle/edisplay-kindle'
```

Observed output:

```
== 1. cross-compile ARM target ==
== 2. start fixture API on :18811 ==
== 3. build x86 UI smoke test ==
== 4. run under Xvfb ==
PASS: dashboard rendered and timer callback dispatched
ARTIFACT: /kindle/build-test/scribe-dashboard.png
scribe-dashboard.png PNG 2480x1860 8-bit sRGB
== 5. assert fixture saw the timer callback ==
PASS: fixture recorded timer action start
SMOKE PASS
```

The run produces no `Gtk-CRITICAL`, `GLib-GObject-WARNING`, `invalid`, or `assertion` lines.

### Artifact

- Path: `kindle/build-test/scribe-dashboard.png`.
- Size: 2480x1860.
- Rendered content: persistent timer strip with Start, Pause, Resume, Stop, Reset and the top-right clock; weather placeholder at the designed position; tracker placeholders; picture frame; Focus Log and Agenda columns with the now rail; time-positioned focus and calendar cards; thermostat status; footer buttons.

### Functional callback proof

The fixture log records the roundtrip performed by the real client:

```
{"count": 2,
 "timer_actions": [{"request_id": "scribe-test-1791321809-1", "revision": "1", "action": "start"}],
 "event_writes": [],
 "thermostat_applies": []}
```

This proves the Start button reaches the server contract with a device token, a stable `request_id`, and the last-seen revision.

## Geometry verification

Absolute coordinates were measured from the rendered artifact and match `docs/plans/kindle-dashboard-design.json` after the persistent timer strip offset (about +88 px on screen).

- Weather text: x92, y354, matching surface (74, 266).
- Trackers: x769 to x1694 on one row, matching surface x750/1082/1414, y390.
- Picture frame: top-right near surface (1796, 348), 588x122.
- Focus Log header: x118, matching surface kFocusX 100.
- Agenda header: x1448, matching surface kCalendarX 1430.
- All-day Holiday card pinned to the top of the Agenda column.
- Timed cards placed through `layoutMinute` on the 6 AM to midnight scale (surface top 650, height 1050).

## Design decisions

- Kept `main.cpp` image-client behavior intact and added `scribe_client.cpp` as an opt-in second front-end.
- The SDK `libcjson` does not export `cJSON_Add*` or `cJSON_CreateObject`, so request bodies are hand-built with a `jsonEscape`/`jsonPair` helper; responses are still parsed with cJSON.
- Used POSIX `pthread` and glib `g_idle_add` for the network worker and result marshalling because the SDK GLib predates `g_thread_new` and `g_mutex_init`.
- Button click signals are connected to the inner `GtkButton` face; a deeper `gtk_bin_get_child` chain lands on an inner `GtkBox`, which has no `clicked` signal and silently dropped taps.
- Each page swap removes the previous window child before adding the next, because a `GtkWindow` holds exactly one child.
- All-day calendar entries are excluded from the timed lane pass and pinned to the column top, so they never inflate lanes for timed events.

## Security

- Authentication uses the device-scoped `Access-Token` header only; no admin key is read or sent.
- No hardcoded secrets, no password or private-key material.
- No copy to Kindle, no SSH, no live provider writes, no Home Assistant token or Bitwarden reads, no preview changes, no remote operations.

## Self-review

- Types and imports: the ARM target and the x86 smoke test both compile and link with no errors.
- Anti-pattern scan: no `console.log`, no `TODO`/`FIXME`, no hardcoded secrets, no em dashes.
- Acceptance criteria: interactive mode is opt-in; the image-client mode and settings/back/current-display contracts are preserved; the dashboard matches the approved geometry; network work is off the GTK thread; the top timer strip persists across views.
- Live docs: no external library was newly introduced; GTK2 and cJSON usage follows the SDK headers already in the sysroot.

## Known gaps and blockers

- Physical device input and e-ink quality cannot be verified without device access; this is an unresolved blocker.
- The ARM binary cannot run on the macOS host, so UI proof is the x86 Xvfb render only.
- The Xvfb artifact is antialiased (256 gray levels) because the X server renders fonts with subpixel smoothing; the 16-level, no-dither quantization is applied by the on-device framebuffer stage and is not observable in the host render.
- The pre-existing image-client smoke (`tests/run_smoke.py`) depends on the core server binary from another workstream and was not run here; `tests/test_package.py` passes.
- The e-ink refresh cadence is implemented as a 60-second `g_timeout` that updates the countdown and clock in place and re-fetches state when idle, plus immediate actions. Only the immediate-action case is exercised by the smoke test; the minute tick was verified to compile and run without warnings but not asserted on its interval.
