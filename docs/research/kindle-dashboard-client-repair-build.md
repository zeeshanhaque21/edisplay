# Kindle dashboard client repair build report

Repair of the native GTK2 interactive Scribe client after the independent DO-NOT-MERGE review at `docs/research/kindle-dashboard-client-review.md`.
Worktree: `.treehouse/.treehouse/edisplay-93c899/4/edisplay`, branch `feat/scribe-client`, base `b5a0e60`.
Commits on the branch: `74c4045`, `00e97a0`, `84be880`, `7b10543`, `319b8a6`, `ee2982d`.
Nothing is pushed, merged, deployed or installed on a device; the worktree lease is not returned.

## Verdict

The client is NOT mergeable.
This report is an honest fixed/blocked state, not a completion claim.
Every review finding has a disposition below.
The 16-level raw-palette gate is BLOCKED with real raw counts and is not claimed as solved.
Physical Scribe input and real e-ink validation have not been performed.
Device access is available read-only; package install and UI validation on the device are not yet run.

## Rejected shortcut, corrected

An intermediate state made the palette test pass by capturing the display and then snapping the captured copy to the palette inside the test harness (`debugQuantizedPixbuf`).
That is screenshot post-processing, not proof of executable or display 16-level output, and it was rejected.
The shortcut has been removed.
The primary artifacts are now RAW captures taken straight from the Gdk display with no snap, no colorspace conversion and no palette remap.
The primary gate reads native sRGB and requires `R=G=B` with every channel a multiple of 17.
The snap-based copy has been demoted to an optional diagnostic and is never the accepted artifact.

## Artifact classes

- Primary accepted artifact: `kindle/build-test/scribe-dashboard.png` and `scribe-keyboard.png`, captured via `gdk_pixbuf_get_from_drawable` on the toplevel with zero transformation.
- Optional diagnostic: an in-place-quantized copy, clearly labelled `_quantized-diagnostic.png`, is not written by the shipped smoke and is not read by the gate.
- The gate never uses `-colorspace Gray` or any conversion that could hide colored pixels.

## Evidence: what actually ran

- Container `edisplay-kindle-build:local`, cross toolchain in `/Users/zeeshanhaque/x-tools`, SDK at `/Users/zeeshanhaque/kindle-sdk`.
- Command: `docker run --rm -v <wt>/kindle:/kindle -v /Users/zeeshanhaque/x-tools:/root/x-tools -v /Users/zeeshanhaque/kindle-sdk:/root/kindle-sdk:ro edisplay-kindle-build:local bash -lc 'bash /kindle/tests/run_scribe_smoke.sh /kindle/edisplay-kindle'`.
- Xvfb at 2480x1860x24, `TZ=America/Los_Angeles`.
- Steps 1 to 6: ARM cross-build, fixture API, x86 UI build, Xvfb UI run, native-palette gate, fixture callback assertions, ASan lifetime regression.

## RAW palette gate: real counts (BLOCKED)

The RAW captures were enumerated in native sRGB via `convert <png> -depth 8 txt:-` and counted per channel.

| Artifact | distinct channels | off-palette px | colored px (R!=G!=B) | pixels |
|---|---|---|---|---|
| `scribe-dashboard.png` (RAW) | 256 | 38405 | 1588 | 4612800 |
| `scribe-keyboard.png` (RAW) | 256 | 45513 | 8200 | 4612800 |
| approved `capture_4.png` | 16 | 0 | 0 | 3317040 |

The RAW artifact does NOT meet the 16-level gate.
The approved reference `capture_4.png` is exactly 16 levels, all multiples of 17, with zero colored pixels.
The RAW defect survived multiple prior fix attempts, so a falsifiable spike was built before any further render-fix theory.

## Falsifiable spike (palette_spike.cpp)

A small GTK2 spike with real topology was built: toplevel to GtkFixed to a child vbox holding a label, an entry with antialiased text and buttons, plus a hidden keyboard panel toggled like the app, under the same theming and double-buffer settings.
Palette and capture constraints were restated as literals in the spike, not imported from the application.
The spike captured RAW before and after an app-equivalent in-place quantize, with and without event pumping.

Observed (authoritative excerpts):

```
SPIKE A_raw_initial: distinct=310 offpalette=4599 colorpix=381 total=1153200
SPIKE C_raw_after_inplace_quantize: distinct=74 offpalette=1121 colorpix=381 total=1153200
SPIKE D_raw_after_quantize_pump6: distinct=74 offpalette=1121 colorpix=381 total=1153200
SPIKE B_after_showall_rehide: distinct=74 offpalette=1121 colorpix=381 total=1153200
SPIKE clicked=0 kbvisible=0
```

Then a controlled child-count comparison at a fixed size:

```
simple label only, 600x400/1240x930/2480x1860: after in-place quantize off=0 col=0
heavy child topology (24 buttons + entry + label), 1240x930: before off=430749 col=427926, after off=1852 col=1849
```

Conclusions, each with the falsifier it passed:

1. In-place quantize DOES converge the surface and the result SURVIVES `pump(6)` (310 becomes 74 distinct, stable across pumping).
   This falsifies the "late GTK repaint after quantize" theory.
2. Residual off-palette and colored pixels are stable and appear only once many child widgets exist.
   The 381 to 1849 colored pixels are child-window glyph pixels: `gdk_draw_pixbuf` writes the parent window, but GTK child widgets are separate X windows that re-composite their antialiased text above the parent write.
   This falsifies the "size" theory (simple content at 2480x1860 is clean) and the "childwindows are covered" assumption.
3. The keyboard stacking approach is correct: after `show_all` then re-hide, `kbvisible=0`.

The gap between spike (simple topology clean) and app (heavy topology residual) is the evidence: the defect is the multi-child-window composite, not the quantizer arithmetic.

## Falsified theories (do not retry)

- Late GTK repaint between quantize and capture: FALSIFIED by the spike (result survives pumping).
- Window size exceeding an Xvfb backing limit: FALSIFIED (simple content clean at full size).
- `-Wformat-truncation` offset, palette constant drift, theme-name ordering: already fixed and unrelated to the residual.

## Root cause and the real fix path

On an X-backed display the toplevel is composited from the parent drawable plus separate child X windows.
An in-place surface quantize cannot wash antialiased child-window glyphs, because a parent-window draw sits under the children.
The correct product seam is an offscreen render: draw the whole page into a single `GdkPixmap`/pixbuf with no child windows, snap that buffer, and present the snapped buffer as the only window content.
That is a substantial client design change and is NOT landed in this checkpoint.
It is the explicit next step for the raw-palette gate.

## Native palette gate status

- BLOCKED. Real RAW counts above. Client stays UNMERGED.
- Not solved via the snap copy. The snap path is diagnostic only.

## Findings disposition

Every item from the canonical review is listed with its current state.

- BLOCKING-C1 (missing name/recent and 25/5 duration controls): FIXED. `openSessionDialog()` provides an editable combo of the 10 recent names from `recent_names`, plus focus and break spin buttons; it sends a `settings` action carrying `name`, `phase`, `focus_minutes`, `break_minutes`; `timerStart` carries the session name. Exercised by the smoke (name "Fixture Session", focus 30, break 7) and asserted in the fixture callback log.
- BLOCKING/HIGH-C2 (worker use-after-free): FIXED and proven. Per-request owned `Request` objects, a joinable worker registry (`requests_`, `registryMutex_`), a generation stamp `activeGeneration_`, and `shutdown()` that calls `cancelPending()` then `reapWorkers()`; `releaseRequest()` removes from the registry and joins before destroying the mutex and cond. `lifetime_probe.cpp` builds with `-fsanitize=address`, clicks Start against a 4-second server, exits app scope and waits; no ASan report. The original stack-use-after-scope at `scribe_client.cpp:1085` no longer reproduces.
- HIGH-C3 (hour rail, analog clock, start dots): FIXED. Hour rail 6 AM to 12 AM with event-start dots and a Cairo analog clock; visible in the RAW dashboard capture.
- HIGH-C4 (host timezone instead of `America/Los_Angeles`): FIXED. GLib `GTimeZone`/`GDateTime` rendering in the server IANA zone via `setActiveZone`, default `America/Los_Angeles`; the artifact renders LA wall clock (the fixture shows LA, not container UTC). DST handled by GLib.
- HIGH-C5 (late-evening card clipped under footer): FIXED by the 0,0-origin absolute layout; the late-evening "Late review 23:00-23:59" card fits above the footer in the RAW capture.
- HIGH-C6 (no retry, unstable request id): FIXED. `PendingRequest retry_` retains method/url/body/ifMatch/request_id; `retryPending()` resends verbatim with the same id. The stable id survives a retry.
- MEDIUM-C7 (missing If-Match/ETag header): FIXED. `HttpRequest.ifMatch` is emitted as an `If-Match` header on PATCH/DELETE. The fixture returns 428 without it and records the header.
- MEDIUM-C8 (zoneless editor datetimes): FIXED. The editor submits zoned RFC3339 in the active zone; all-day uses an exclusive end.
- MEDIUM-C9 (fixture covers only Start): PARTIALLY FIXED. The six-step suite now exercises name/settings, Start, Pause, Resume, Stop, keyboard text with backspace, and Done/Cancel semantics. Calendar save (If-Match), delete cancel plus confirm, thermostat apply with readback/pending, and 409 conflict draft retention are NOT yet automated; see remaining work.
- MEDIUM-C10 (single shared action slot race): FIXED. `sendAction` rejects overlapping mutations; `backendBusy_` and `pendingAction_` clear only in `onActionResult`.
- LOW-C11 (no client length limits): OPEN. Not addressed in this checkpoint.
- LOW-C12 (injection posture): NO CHANGE NEEDED. Curl stays argv-safe; no shell; device token only.
- LOW-C13 (KUAL label implies dashboard but launches image client): OPEN cosmetic. Not addressed.

## Keyboard (new requirement)

- Requirement: an explicit TOUCH on-screen keyboard; no assumption of a physical keyboard or OS IME.
- Implementation: `TouchKeyboard` overlay in `scribe_client.cpp`, real `GtkButton` keys on a fixed panel (`kKeyboardHeight=760`, `kKeyHeight=108`, `kKeyWidth=140`).
- Rows present in the RAW keyboard capture: digits `1-9 0 - =`; `qwertyuiop [ ]`; `asdfghjkl ; '`; `zxcvbnm , . /`; plus `Shift`, `Space`, `Backspace`, `Cancel`, `Done`.
- Field binding via `bindEntry` on focus-in plus a `123` numeric-pad button that raises the keyboard and grabs focus.
- Focused field shows the typed draft (`hiA`); Shift auto-consumes for one letter and relabels keys.
- Done keeps the draft and hides the keyboard only; it never saves, applies or starts.
- Cancel hides the keyboard and leaves the draft untouched, with no implicit mutation.
- Navigation dismisses the keyboard and clears the stale target; the weak-ref `onTargetFinalized` clears `target_` when the entry is destroyed.
- Visibility fix at the owned seam: `showPageLayer()` plus `TouchKeyboard::reassertVisibility()` replace every recursive `gtk_widget_show_all(overlay_)`/`gtk_widget_show_all(window_)` in `showDashboardPage`, `replacePage` and `renderDashboard`.
  A recursive `show_all` was un-hiding a dismissed keyboard (and interleaving it with the agenda cards); the RAW dashboard capture now shows NO keyboard rows and clean cards, and the keyboard appears only when an editable field is focused, stacked above the cards.
- Native Kindle IME (`libinput.so.1.0`, `com.lab126.gtkInputMethod`) exists per the device-access report, but automatic GtkEntry invocation, focus and dismissal on the real app are unproven.
  The local touch keyboard is therefore retained as the working fallback. No native-works claim is made from strings.

## Retained prior repairs

- ASan-proven exit-mid-action fixed via owned immutable request data, join, cancel and GTK callback lifetime; rapid clicks do not mutate the action slot.
- Timezone `America/Los_Angeles` with DST, not host time.
- Named focus, 10-name LRU, 25/5 duration editor, real settings callbacks.
- 6 AM to midnight ticks, analog clock, start dots, end-card fit, 0,0 origin geometry.
- Immutable per-intent request id and body across safe retries; no blind physical write retries.
- If-Match/ETag on calendar edit/delete, zoned timestamps, all-day exclusive end.
- Image-mode compatibility preserved (`scribe_client_main` dispatch; `main.cpp` image client intact).

## Real callback and UI coverage

PASS in the RAW run: dashboard render with controls; Name/recent dialog open and submit; on-screen key taps producing `hiA`; backspace correction; Done preserves draft and hides; Cancel hides and leaves draft; navigation clears target; Start; Pause; Resume; Stop; fixture records timer settings plus start/pause/resume/stop with auth and request_id.
The palette gate step FAILS by design on the RAW capture and is the only failing step.

## Sanitizer and lifetime

- `lifetime_probe.cpp` under ASan: no report; worker joined on app destruction.

## Target build

- ARM cross-build succeeds for `build-kindlehf/edisplay-kindle` (step 1 of the suite).
- Step 1 asserts the binary exists after `meson compile` and that `readelf -h` reports `ARM`, so the ARM machine receipt is produced inside the suite on every run.
- The build directory is created inside the `--rm` build container and is discarded on teardown, so there is no host-side binary path to inspect after the run; the in-suite `readelf` assertion is the receipt.
- A final packaging/`readelf` sweep against the cross toolchain is still to be re-run standalone in the closing sweep.

## Unresolved gates and blockers

1. RAW 16-level palette: BLOCKED. Real counts above. Needs the offscreen-render change.
2. Physical Scribe keyboard input: NOT VERIFIED. No device install or launch yet; this is a release gate.
3. Real e-ink quantization on device: NOT VERIFIED. `fbset` VIRTUAL 1872x4960 is stride/double-buffer, not the panel resolution; 8bpp kernel metadata does not by itself prove a clean 16-level panel path.
4. Calendar save/delete/thermostat/409 UI tests: NOT automated yet.
5. `run_smoke.py` legacy test and full package checks: not run in this checkpoint.
6. LOW-C11 length limits and LOW-C13 KUAL label: open.
7. tzdata presence on the device sysroot: unconfirmed; GLib falls back to UTC if absent.

## Next actions

1. Implement the offscreen-render seam and re-run the RAW gate until `off=0 col=0 distinct<=16` on the RAW artifact.
2. Add automated calendar-save, delete cancel/confirm, thermostat apply/pending/readback and 409 draft-retention UI tests.
3. Fresh ARM cross-build, `readelf`, package tests, legacy `run_smoke.py` with documented args, whole-fixture suite, `git diff --check`.
4. After acceptance, an isolated on-device dashboard test (coordinator-owned device) for real keyboard and e-ink proof.
5. Keep the client UNMERGED until the raw gate and device gates pass.
