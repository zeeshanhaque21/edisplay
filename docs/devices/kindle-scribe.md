# Kindle Scribe

The repository includes an interactive native client for jailbroken Kindle Scribe devices.

## Supported target

- Kindle Scribe grayscale display: 1860x2480, 16 grayscale levels.
- Firmware 5.16.3 or newer.
- `kindlehf` toolchain and Kindle SDK.
- GTK 2 runtime libraries from the Kindle SDK.
- `curl` available in `PATH`.

The app uses GTK touch events. It does not modify the stock Kindle UI, install a boot hook, or schedule wake alarms.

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

## Interaction

- `Refresh` and `Next` fetch the next playlist item.
- `Back` shows one of the last ten downloaded images.
- `Settings` edits server URL, device ID, and API key.
- `Home` returns to the dashboard.

## Not included

Automatic wake scheduling is intentionally not included. Kindle power and wake interfaces differ across jailbreak stacks and firmware versions. Add it only after validating the exact device's power event interface.
