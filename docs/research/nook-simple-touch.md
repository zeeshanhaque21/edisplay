# NOOK Simple Touch (BNRV300) research

Gathered 2026-10-05.
Source: https://github.com/usetrmnl/trmnl-nook-simple-touch (read at HEAD; source cloned and grepped).

## Summary

- A working TRMNL client already exists for this device. We do not write Nook firmware.
- It is an Android 2.1 (API 7) app. The device must be rooted with the Phoenix Project first.
- Our job on the Nook side is a server that satisfies its protocol, plus a setup guide.

## Prerequisites (from the client README)

- Root with the Phoenix Project, "phase 4" (minimal rooted install). Phases 1 to 3 are separate backups and not required.
- Tested against firmware 1.2.2 (`NST_Phase4_122.zip`). Firmware 1.1.5 may behave differently because the e-ink controller code differs.
- Nook Mod Manager (included in phase 4) is required for the screensaver and Home button settings.
- Easy setup web tool: https://nooks.bpmct.net/manage/ (Chrome or Edge, WebUSB). It installs the APK and writes settings, including a BYOS URL under advanced options.

## Request contract observed in source

Files: `DisplayActivity.java`, `ApiPrefs.java`, `TrmnlApiResponseParser.java`, `BouncyCastleHttpClient.java`.

- API base URL default is `https://usetrmnl.com/api`. The user-entered base includes `/api`; the client strips a duplicated `/api/api`.
- Headers sent to the API: `ID`, `access-token`, `Percent-Charged` (battery percent), `rssi`, `User-Agent: TRMNL-Nook/1.0 (Android 2.1)`, `Accept: application/json`.
- It does NOT send `Width`, `Height`, `Model`, `Battery-Voltage` or `FW-Version`.
- It does NOT call `/api/setup` in the paths we read. The user types the device ID (MAC) and API key into the app. Our server must therefore support operator-chosen `api_key` values in config.
- Image fetch uses `Accept: image/*`.
- Plain HTTP is supported only when "allowHttp" is enabled in the app settings. `BouncyCastleHttpClient` branches on an `http://` prefix. Default is HTTPS with a bundled CA bundle and BouncyCastle TLS 1.2.
- Response parsing: `status` may be absent, `0` or `200`. Anything else is shown as raw text.
- It reads `image_url` and `refresh_rate`. `filename` is not required.
- It decodes with `BitmapFactory.decodeByteArray`, so PNG, BMP and JPEG all work on Android 2.1.

## Image geometry

- Native panel is 600x800 portrait (6 inch, 800x600 landscape class).
- Client accepts 600x800 directly.
- If the decoded bitmap is exactly 800x600 it rotates it 90 degrees to portrait.
- Our decision: profile `nook` renders 600x800 portrait natively, no rotation tricks.
- Unverified on hardware: exact panel grayscale depth. The e-ink controller supports 16 gray levels; we emit 8-bit grayscale PNG quantized to 16 levels.

## Power behavior

- Without deep sleep: roughly 60 hours of battery.
- With "Sleep between updates" and a 30 minute refresh: 30+ days, per the README.
- Deep sleep writes each image to the Nook screensaver, turns WiFi off, and sets an RTC alarm for the next refresh.
- Screensaver must be set to "TRMNL" with a 2 minute timeout and the banner hidden.
- Implication for our server: `refresh_rate` is the main battery lever. Nook devices should default to 900 to 1800 seconds.

## Open questions to verify on the real device

- Whether the client honors a refresh_rate below 5 minutes while in deep sleep.
- Whether "allowHttp" is exposed in the on-device UI or only via the web tool or prefs XML (`tools/prefs-xml.py` suggests prefs XML is editable via adb).
- Whether TLS to a self-signed or LAN CA works (bundled `ca_bundle.pem` implies only public CAs). Plain HTTP on the LAN is the pragmatic path.
