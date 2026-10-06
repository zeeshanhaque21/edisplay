# edisplay Kindle app

Native interactive client for a jailbroken Kindle Scribe running firmware 5.16.3 or newer.

The app uses GTK 2 for the full-screen touch UI. It fetches the next screen from `edisplayd`, displays the server-rendered 1860x2480 PNG, keeps up to ten downloaded screens for Back navigation, and provides a settings form on the device.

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

Copy this directory to `/mnt/us/extensions/edisplay-kindle/`. Copy `config.ini.example` to `config.ini`. Copy the target binary to `bin/edisplay-kindle`.

For a USB install on macOS, with the Kindle mounted as `/Volumes/Kindle` and the cross-built binary at `/tmp/edisplay-kindle-build/edisplay-kindle`:

```sh
PKG=/tmp/edisplay-kindle-install
rm -rf "$PKG"
mkdir -p "$PKG/bin"
cp config.xml menu.json config.ini.example "$PKG/"
cp bin/launch.sh "$PKG/bin/"
cp /tmp/edisplay-kindle-build/edisplay-kindle "$PKG/bin/"
cp "$PKG/config.ini.example" "$PKG/config.ini"
chmod 755 "$PKG/bin/launch.sh" "$PKG/bin/edisplay-kindle"
mkdir -p /Volumes/Kindle/extensions/edisplay-kindle/bin
cp "$PKG/config.xml" "$PKG/menu.json" "$PKG/config.ini" \
  /Volumes/Kindle/extensions/edisplay-kindle/
cp "$PKG/bin/"* /Volumes/Kindle/extensions/edisplay-kindle/bin/
```

Replace the values in `config.ini` before copying, or enter them in the app's Settings screen. Eject the Kindle cleanly after copying.


The directory layout on the Kindle must be:

```text
/mnt/us/extensions/edisplay-kindle/
  config.xml
  menu.json
  config.ini
  bin/launch.sh
  bin/edisplay-kindle
```

For SSH installation, copy the same files to `/mnt/us/extensions/edisplay-kindle/` instead of `/Volumes/Kindle/extensions/edisplay-kindle/`.


The device needs `curl` in `PATH`. The server may use HTTP on the LAN or HTTPS with a certificate trusted by the Kindle.

## Touch controls

- `Refresh`: fetch the next server screen.
- `Next`: fetch the next server screen.
- `Back`: show a recently downloaded screen without contacting the server.
- `Settings`: edit API URL, device ID, and API key.
- `Home`: return from settings to the dashboard.

This first client is interactive while open. It does not install a boot hook or schedule wake alarms.
