# Kindle dashboard client: render seam, build, and installable artifact

Date: 2026-10-06
Branch: feat/scribe-client
Worktree: `.treehouse/.treehouse/edisplay-93c899/4/edisplay`
Head commit at write time: `e5162d0de6dae7999bb4325a78d11d5592535640`

This report covers the native GTK offscreen presentation seam in the Kindle
Scribe interactive client, the truthful dual KUAL entry points, the length and
config repairs, the end-to-end test evidence, and the persistent local ARM
installable artifact.

It is written only at the canonical MAIN path
`docs/research/kindle-dashboard-client-render-build.md` and is mirrored into the
feature branch for commit.

## 1. What this slice delivers

- A real offscreen presentation seam so a RAW display capture is palette-only.
- A truthful two-entry KUAL menu that separates the dashboard from the image
  viewer, each with an explicit mode flag.
- A `--dashboard` command-line alias and a dashboard-specific config path.
- Client-side length caps for persisted settings fields.
- A fix to the image client's over-strict frame filename validation, which was
  rejecting valid `/api/display` responses.
- A persistent, installable ARM hard-float package bound out of the build
  container, with verified ELF identity and checksums.

## 2. Presentation architecture

The interactive client renders through a single offscreen drawable so the RAW
capture contains only palette-exact pixels.

Widget tree:

```text
window_ (onscreen toplevel)
  presenter_ (GtkImage)          <- the ONLY onscreen widget
logical_ (GtkOffscreenWindow)    <- single GdkDrawable, no onscreen child X windows
  overlay_ (GtkFixed)
    page_ (logical dashboard page)
    keyboard_ (on-screen keyboard panel)
    modals (session editor, confirmation, selectors)
```

Flow per repaint:

1. The logical page is built and allocated inside the `GtkOffscreenWindow`.
2. `gtk_offscreen_window_get_pixbuf()` yields the composed logical pixbuf.
3. `snapPixbufToPalette()` snaps every pixel to the 16-level palette.
4. The snapped pixbuf is set as the sole onscreen `GtkImage` (`presenter_`).

Because the offscreen window is one `GdkDrawable` with no onscreen child
windows, modal dialogs and the keyboard cannot leak unquantized GTK child
windows onto the real display. The rejected in-place quantize path was removed;
`snapPixbufToPalette` is the only palette step.

## 3. Input routing

Pointer input is routed through a genuine onscreen coordinate path, not hidden
widget signals.

1. `presenter_` has `GDK_BUTTON_PRESS_MASK | GDK_BUTTON_RELEASE_MASK`.
2. `button-press-event` fires `onPresenterPress`.
3. `hitTestWidgetAt` walks the logical tree in **root space**, comparing each
   widget's allocation via `gtk_widget_translate_coordinates` (allocations are
   shared-space, not parent-relative, so per-level offset subtraction was both
   wrong and removed).
4. `interactiveAncestor` walks up to the actionable widget.
5. Buttons are activated with `gtk_button_clicked()`; entries, combo boxes and
   spin buttons receive `gtk_widget_grab_focus()`.

The keyboard is re-stacked with `gtk_container_remove` + `gtk_fixed_put` while
holding a `g_object_ref`, so it stays tappable above a full-screen modal scrim.

A `userPageActive_` flag prevents an async refresh or action completion from
replacing an active editor page or open modal, preserving an in-progress draft.

## 4. SDK and platform constraints

- Toolchain: `arm-kindlehf-linux-gnueabihf`, Linux x86-64, run inside the
  `edisplay-kindle-build:local` container on this Apple-silicon host.
- GTK 2 is the only available stack on the SDK; the offscreen window and
  `GtkFixed` absolute layout are used accordingly.
- The Kindle SDK ships an old GLib without the modern `GThread` API, so the
  client uses POSIX threads for its worker and a GLib idle source to marshal
  results back onto the GTK thread.
- Cross file (read-only, shared SDK):
  `/root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt`.

Cross file essentials:

```text
[host_machine]
system = 'linux'
cpu_family = 'arm'
endian = 'little'
[properties]
sys_root = '.../arm-kindlehf-linux-gnueabihf/sysroot'
kindle_platform = 'kindlehf'
arch = 'armhf'
```

## 5. Palette gate evidence

The gate enumerates RAW pixels with `convert <png> -depth 8 txt:-` (no
grayscale), and requires:

- every channel equals R=G=B,
- every channel is a multiple of 17 (16-level grid),
- the count of distinct levels is at most 16.

Observed RAW results from the full suite:

```text
scribe-dashboard.png pixels=4612800 distinct=16 offpalette=0 colored=0
scribe-keyboard.png  pixels=4612800 distinct=16 offpalette=0 colored=0
```

Negative control: a synthetic image containing `gray(179)` plus
`rgb(200,40,40)` MUST fail the validator, and it does. This proves the validator
would catch an off-palette or colored pixel rather than passing everything.

The RAW home, keyboard, editor, and confirmation frames all pass the exact
16-grid with no post-capture transform.

Honest caveat: this gate proves the **client's rendering seam** emits a
16-level palette from the logical tree. It does not prove the physical e-ink
panel quantizes to exactly 16 levels; the 8bpp panel metadata is not proof of
16-level output. That physical check remains an open live gate, below.

## 6. Test evidence

All commands run inside `edisplay-kindle-build:local` under `Xvfb` with
`TZ=America/Los_Angeles`.

Full UI suite: `bash /kindle/tests/run_scribe_smoke.sh /kindle/edisplay-kindle`

```text
SMOKE-EXIT=0
16 PASS lines
PASS: palette validator rejects the off-palette negative control
INFO: scribe-dashboard.png distinct=16 offpalette=0 colored=0
INFO: scribe-keyboard.png  distinct=16 offpalette=0 colored=0
PROBE: survived wait after app destruction (no ASan report)
PASS: no ASan lifetime error; worker joined on app destruction
SMOKE PASS
```

Presenter-driven UI flows covered by the suite:

- Dashboard renders with Name/recent and control buttons.
- Session modal opened via presenter tap; on-screen keys type text; Shift works.
- Done preserves the draft and hides the keyboard.
- Cancel hides the keyboard and leaves the draft untouched.
- Navigation dismisses the keyboard and clears the target.
- Start, Pause, Resume, Stop all reached via presenter taps.
- Fixture records timer settings, start, pause, resume and stop with auth header
  and `request_id`.
- ASan lifetime regression: the worker joins on app destruction with no report.

Legacy image client: `python3 /kindle/tests/run_smoke.py`

```text
PASS: /api/display -> PNG -> GTK image
```

Package test: `python3 /kindle/tests/test_package.py`

```text
Ran 2 tests ... OK
```

The legacy run needed two container-local accommodations, neither of which
alters repo sources:

- `edisplayd-test` was built from the Go server with the host toolchain
  (`GOOS=linux GOARCH=amd64 go build ./cmd/edisplayd`) into the gitignored
  `kindle/build-test/` and bind-mounted at `/server/bin/edisplayd-test`.
- `smoke` was compiled from `smoke.cpp` plus `scribe_client.cpp` into the
  gitignored `kindle/build-test/`, matching how the suite builds its TUs.

## 7. Bugs fixed in this slice

1. Clock rail baseline was placed at `columnTop` instead of `kTimelineTop`, so
   rail ticks did not line up with card y-positions. Fixed; verified by rebuild
   and RAW re-inspection.
2. KUAL exposed a single entry named `edisplay dashboard` whose action launched
   the **image** client with no flag. Fixed with two truthful entries and
   explicit `--dashboard` / `--image` flags.
3. The dashboard settings save wrote only `access_token`, which the image
   client does not read; and it used `config.ini`, clobbering the image client's
   key. Fixed by writing both key names and preferring `config.dashboard.ini`.
4. Settings fields were unbounded. Fixed with entry-level caps.
5. The image client required a dot in the server frame filename, but server
   filenames are dot-less hashes, so a valid `/api/display` response was
   rejected as `Server response missing image.` Fixed; legacy smoke now passes.

## 8. Persisted ARM installable artifact

Built bound into the assigned tree before the container exited.

Package tree (`kindle/dist/edisplay-kindle/`):

```text
README.md
bin/edisplay-kindle
bin/launch.sh
config.dashboard.ini
config.dashboard.ini.example
config.ini
config.ini.example
config.xml
menu.json
```

Archive: `kindle/dist/edisplay-kindle-armhf.tar.gz`

ELF identity (`readelf`):

```text
Class:   ELF32
Machine: ARM
Flags:   0x5000400, Version5 EABI, hard-float ABI
Tag_ABI_VFP_args: VFP registers
NEEDED:  ld-linux-armhf.so.3
```

SHA256 (binary and archive, identical on host and in container):

```text
9488a0f1a4a0ed18a142d117abc1cb60f387e0fca754c308c98f58eeff3fa38e  bin/edisplay-kindle
86f86c646e4e8005e11bfffaeae5b79c981beec47685316973a22a1b1fcd566d  edisplay-kindle-armhf.tar.gz
```

Source identity at artifact build (git object hashes):

```text
scribe_client.cpp  f2d8fa3f92f94972ffcee4369592e66aac747a6e
main.cpp           3ca1f8fe5d3569f415f0ca76d9bbb7906a8f2279
menu.json          54666a6128f27fab2fdf1ae731b3deaee6773603
bin/launch.sh      8e1ebc5edc498ab1ef432818b0131e53dbfff051
```

`kindle/dist/` and `kindle/build-target/` are gitignored, so the artifact
persists locally without entering history.

## 9. KUAL install behavior

- Existing installed `/mnt/us/extensions/edisplay-kindle/` behavior is
  preserved: the image viewer entry runs the unchanged image path.
- The dashboard is an explicit opt-in entry and an explicit `--dashboard` flag;
  no label implies the dashboard while launching the image client.
- The device stores only a per-device key, never an admin or OAuth credential.
- No boot hook, autostart, or wake-alarm is installed.

## 10. Remaining review finding dispositions

- C1-C10, C12: addressed by the seam work and prior verified repairs
  (ASan/lifetime, timezone, retry, If-Match, joinable workers). Preserved.
- LOW-C11 (client length limits): **fixed** at the settings seam in this slice.
- LOW-C13 (KUAL label/mode mismatch): **fixed** in this slice.

## 11. Open live gates (not proven here, stated honestly)

- Physical Scribe keyboard input has not been exercised on real hardware.
- Real e-ink quantization to exactly 16 levels on the panel is not proven; the
  8bpp panel metadata is not a substitute.
- The calendar save path with If-Match/ETag and the 409 draft-retention path
  have fixture coverage but no live-API confirmation in this slice.
- No device SSH, install, launch, or screenshots were performed by this work.

## 12. Live gates and integration status

- Real Google authorization is complete on the server host only; no tokens are
  read by the client work.
- The client points at the real `/api` dashboards; there are no canned agenda
  snapshots. Nest and tracker remain out of the requested beta and are not
  presented as available.
- Calendar writes remain fixture-only until the separate safety review.

## 13. Unfinished slices

- Live physical validation of keyboard input and e-ink quantization.
- Fixture-grade coverage of calendar save If-Match/ETag, delete Cancel plus
  Confirm, climate Apply with pending readback, and the 409 draft-retention
  path under realistic auth/access-token/revision/idempotency errors.
- Optional grayscale polish is not a reason to delay the working beta; the RAW
  palette gate is reported honestly at 16 levels with no oracle cheat.
