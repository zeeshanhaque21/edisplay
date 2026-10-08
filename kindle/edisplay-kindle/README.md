# edisplay Kindle app

Native client for a jailbroken Kindle Scribe running firmware 5.16.3 or newer.

The app ships two front-ends behind one binary and one KUAL install:

- The **Calendar + Pomodoro dashboard** (`--dashboard`): a native GTK 2
  interactive Home Assistant dashboard with the focus timer, calendar, climate
  and tracker columns. It renders through an offscreen presentation seam so the
  RAW display capture stays on the 16-level e-ink palette.
- The **image viewer** (no flag, the original behaviour): fetches the
  server-rendered PNG screen from `edisplayd`, keeps up to ten downloaded
  screens for Back navigation, and provides a settings form on the device.

KUAL shows both as separate, truthfully named entries.

## Build

SDK source is installed at `~/kindle-sdk`. `kindlehf` toolchain and generated SDK are installed at `~/x-tools/arm-kindlehf-linux-gnueabihf`.

The toolchain is Linux x86-64. On macOS, build inside Docker with the host paths mounted:

```sh
meson setup --cross-file ~/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt build-kindlehf
meson compile -C build-kindlehf
```

Run those commands in a Linux container with `~/x-tools` mounted at `/root/x-tools`; direct host execution cannot run the Linux compiler.

The build needs the SDK's `gtk+-2.0` dependency. Host compilation is optional; target build is the meaningful check.

## Install

Copy this directory to `/mnt/us/extensions/edisplay-kindle/`. Copy the
example config to its live name. Copy the target binary to
`bin/edisplay-kindle`.

- The image viewer reads `config.ini` (`base_url`, `device_id`, `api_key`).
- The dashboard reads `config.dashboard.ini` when present, otherwise falls back
  to `config.ini`, and reads the per-device key from `api_key` or
  `access_token`. The two front-ends therefore never clobber each other's key.

For a USB install on macOS, with the Kindle mounted as `/Volumes/Kindle` and the cross-built binary at `/tmp/edisplay-kindle-build/edisplay-kindle`:

```sh
PKG=/tmp/edisplay-kindle-install
rm -rf "$PKG"
mkdir -p "$PKG/bin"
cp config.xml menu.json config.ini.example config.dashboard.ini.example "$PKG/"
cp bin/launch.sh "$PKG/bin/"
cp /tmp/edisplay-kindle-build/edisplay-kindle "$PKG/bin/"
cp "$PKG/config.ini.example" "$PKG/config.ini"
cp "$PKG/config.dashboard.ini.example" "$PKG/config.dashboard.ini"
chmod 755 "$PKG/bin/launch.sh" "$PKG/bin/edisplay-kindle"
mkdir -p /Volumes/Kindle/extensions/edisplay-kindle/bin
cp "$PKG/config.xml" "$PKG/menu.json" "$PKG/config.ini" "$PKG/config.dashboard.ini" \
  /Volumes/Kindle/extensions/edisplay-kindle/
cp "$PKG/bin/"* /Volumes/Kindle/extensions/edisplay-kindle/bin/
```

Replace the values in the config files before copying, or enter them in the app's Settings screen. Eject the Kindle cleanly after copying.


The directory layout on the Kindle must be:

```text
/mnt/us/extensions/edisplay-kindle/
  config.xml
  menu.json
  config.ini
  config.dashboard.ini
  bin/launch.sh
  bin/edisplay-kindle
```

For SSH installation, copy the same files to `/mnt/us/extensions/edisplay-kindle/` instead of `/Volumes/Kindle/extensions/edisplay-kindle/`.


The device needs `curl` in `PATH`. The server may use HTTP on the LAN or HTTPS with a certificate trusted by the Kindle.

## Touch controls

Image viewer:

- `Refresh`: fetch the next server screen.
- `Next`: fetch the next server screen.
- `Back`: show a recently downloaded screen without contacting the server.
- `Settings`: edit API URL, device ID, and API key.
- `Home`: return from settings to the dashboard.

Calendar + Pomodoro dashboard: taps are routed through the presenter's real
`button-press-event`, so every control is reached by an on-screen coordinate
hit-test. The focus session editor, calendar navigation, event editor, climate
apply and tracker controls are all driven this way.

Neither front-end installs a boot hook or schedules wake alarms.
