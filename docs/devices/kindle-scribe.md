# Kindle Scribe

The repository includes an interactive native client for jailbroken Kindle Scribe devices.

## Supported target

- Kindle Scribe grayscale display: 1860x2480, 16 grayscale levels.
- Firmware 5.16.3 or newer.
- `kindlehf` toolchain and Kindle SDK.
- GTK 2 runtime libraries from the Kindle SDK.
- `curl` available in `PATH`.

The app uses GTK touch events. It does not modify the stock Kindle UI or install a boot hook. The interactive dashboard can optionally suspend the device and schedule wake alarms (see below).

## Server configuration

Add a Scribe device:

```yaml
devices:
  - id: study-scribe
    mac: "AA:BB:CC:DD:EE:03"
    profile: scribe
    api_key: choose-a-long-key
    refresh: 900
    playlist: [home, energy]
```

The device ID and API key are entered in the app's Settings screen. The API URL must include `/api`, for example `http://192.168.1.10:8080/api`.

## Build and install

Read [`kindle/edisplay-kindle/README.md`](../../kindle/edisplay-kindle/README.md). SDK source lives at `~/kindle-sdk`; generated `kindlehf` SDK lives at `~/x-tools/arm-kindlehf-linux-gnueabihf`.

On macOS, run Meson inside Docker because the cross-compiler is Linux x86-64. Then copy the app directory and target binary to `/mnt/us/extensions/edisplay-kindle/`.

Launch `bin/edisplay-kindle` from a Kindle scriptlet or KUAL Next action. Copy `config.ini.example` to `config.ini` if you prefer file configuration; the app can also create it from Settings.

## Deploying the dashboard

`ops/scribe-beta/deploy.py` builds and installs everything from your `.env`: the beta server on the server host, the Kindle client, the KUAL entries and the home-screen tile.
See [`ops/scribe-beta/README.md`](../../ops/scribe-beta/README.md) for the steps.

## Interaction

- `Refresh` and `Next` fetch the next playlist item.
- `Back` shows one of the last ten downloaded images.
- `Settings` edits server URL, device ID, and API key.
- `Home` returns to the dashboard.

## Dashboard sleep (minute-wake)

The interactive dashboard can suspend the Scribe between touches so the battery lasts.
It is off unless `config.dashboard.ini` has `sleep_after_seconds`.
`bin/sleeper.sh` is started by `launch.sh` and does the work.

- After `sleep_after_seconds` without a touch the sleeper enters quiet mode.
  The dashboard redraws with minutes only, Wi-Fi goes off and the Scribe suspends to RAM.
  The e-ink image stays on screen without power.
- While a focus timer runs, the Scribe wakes once a minute on the timer's minute boundary and redraws the minutes with Wi-Fi still off.
  Every `full_refresh_every`-th update (default 10) also flashes the whole panel to clear ghosting.
  The timer's seconds are shown only while the Scribe is awake.
- Every `wake_every_seconds` (default 900), and just after `wake_at` (for example `20:00`, for the daily check-in), it wakes, turns Wi-Fi on and fetches fresh state.
- The power button wakes it. Touch does not wake this device.
  A touch during a minute wake returns it to the awake state.
- It never goes quiet while charging or while `data/stay-awake` exists (a developer switch).

Dashboard and sleeper talk through files in `data/`: `quiet` (quiet mode is on), `redraw` (the sleeper asks for a redraw, or `sync` for fetch then redraw) and `redraw-done` (the dashboard answers once the screen is current, so the Scribe never suspends mid-update).

Tests: `sh kindle/tests/sleeper_test.sh` runs the sleeper against a simulated device.

## Low power mode (Level 3)

`bin/lowpower.sh start` (KUAL entry "Dashboard (low power)") hands the Scribe over to the dashboard.
It stops the Kindle UI (`lab126_gui`) and the background services the way KOReader does, runs the dashboard under a supervisor and keeps the sleeper in low power mode.
"Exit to Kindle" in the dashboard brings the Kindle UI back.
A running focus timer keeps running on the server.

In this mode:

- The Scribe sleeps after 60 s idle even without `sleep_after_seconds`.
- It syncs every 30 minutes (`lowpower_sync_seconds`) and just after `wake_at`.
- Tailscale is off between syncs and the dev SSH server is off except for 10 minutes after a power-button wake.

Safety:

- Nothing survives a reboot. State lives in `/tmp` and no boot script is touched, so holding the power button for 7 s always ends in the normal Kindle UI.
- The dashboard is restarted up to 3 times if it crashes, then the Kindle UI is restored.
- At 5% battery (not charging) the Kindle UI is restored. Starting is refused at 10% or below.
- Only services that were running are stopped, and only those are started again.
- From SSH: `sh bin/lowpower.sh restore` or `sh bin/stop.sh` give the Kindle UI back; `sh bin/lowpower.sh status` prints `active` or `inactive`.

Tests: `sh kindle/tests/lowpower_test.sh` runs the supervisor against fake upstart commands, a fake dashboard and a fake battery.
Home-screen tile: copy `kindle/edisplay-kindle/documents/edisplay-focus.sh` to `/mnt/us/documents/` on the Scribe.
It appears on the home screen as "Focus & Family" and starts low power mode.

Verified on a real Scribe (2026-10-08): the dashboard draws and takes touch with the Kindle UI stopped, "Exit to Kindle" restores the Kindle UI and all services, two alarm wakes in low power mode with Tailscale and SSH off, and the on-device failsafe restore (which also restarts the dev SSH server).
Not yet verified: waking with the power button in low power mode, and launching low power mode from the home-screen tile by touch.

## Not included

Wake scheduling is not part of the image client; only the interactive dashboard has it. Kindle power and wake interfaces differ across jailbreak stacks and firmware versions. Add it only after validating the exact device's power event interface.
