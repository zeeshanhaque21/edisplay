# TRMNL BYOS protocol research

Gathered 2026-10-05 from docs.trmnl.com and the usetrmnl/trmnl-firmware README.
Goal: define the wire contract our server must honor so official firmware and third-party clients work unchanged.

## Sources

- https://docs.trmnl.com/go/diy/byos (BYOS overview, API summary)
- https://docs.trmnl.com/go/diy/byod-s (BYOD/S quickstart, image guidance)
- https://docs.trmnl.com/go/private-api/screens (Display API, rate limits)
- https://docs.trmnl.com/go/how-it-works (what the device sends and receives)
- https://github.com/usetrmnl/trmnl-firmware (README "Web Server Endpoints", src layout)

## Endpoints a BYOS server must implement

### GET /api/setup

Called once after WiFi setup.
The device trades its MAC address for an API key.

Request headers:

- `ID`: device MAC address
- `FW-Version`
- `Model` (for example `og`)

Success response:

```json
{
  "status": 200,
  "api_key": "<device_api_key>",
  "friendly_id": "ABC123",
  "image_url": "http://byos.local/images/setup-logo.bmp",
  "message": "Register at byos.local with Device ID 'ABC123'"
}
```

- The firmware reads `status`, `api_key`, `friendly_id`, `image_url`, `message`.
- Any `status` other than 200 counts as a failed setup.
- Older README shows a failure shape of `status: 404` with null fields.

### GET /api/display

Called on every wake.
Each call advances the device playlist to the next item (TRMNL semantics).

Request headers:

- `ID`: MAC address
- `Access-Token`: device API key
- `Refresh-Rate`: seconds, the rate the device currently uses
- `Battery-Voltage`: for example `4.1`
- `FW-Version`
- `RSSI`: for example `-69`
- `Width`, `Height`: screen details (the official docs list more headers; see the Screens page)

Response fields read by firmware:

- `status`: `0` draws `image_url`. `202` means not registered yet, poll again in a few seconds.
- `image_url` and `filename`: `filename` is a cache key. The device only downloads `image_url` when `filename` changes.
- `refresh_rate`: seconds to sleep before the next request. Sent as a string in older examples, an integer in newer ones.
- `reset_firmware`: `true` makes the device erase WiFi credentials and API key.
- `update_firmware` and `firmware_url`: `true` plus a `.bin` URL triggers OTA.
- `special_function`: what a button press does (`identify`, `sleep`, `rewind`).

Unknown token response:

```json
{"status": 500, "error": "Device not found", "reset_firmware": true}
```

- Official firmware reads this as "erase WiFi credentials and API key".
- Our server must therefore never return it by accident for a transient error.
- Hosted TRMNL rate limit is about 40 requests per 5 minutes per device. A BYOS server need not copy that.

### GET /api/current_screen

- Returns the current screen without advancing the playlist.
- Useful for mirroring and for our preview tooling.

### POST /api/log

- Body: `{"logs": [{"message": "..."}]}`
- Headers: `ID`, `Access-Token`.
- Sent by firmware when a download or image decode fails.

## Image format

- Hosted TRMNL produces PNG; firmware-compatible servers commonly emit 1-bit BMP (BMP3) for the OG device (800x480).
- The `byod-s` page points at an ImageMagick guide for firmware-compatible images.
- Unverified: the exact byte layout the official ESP32 firmware accepts for non-800x480 panels. We avoid the question by serving our own firmware a raw bitmap.

## Extra-field strategy

- Firmware ignores unknown JSON keys.
- We add `raw_url` to the display response for our own MCU firmware, so the same endpoint serves official and custom clients.

## Existing BYOS implementations

The BYOS page lists open source servers (Terminus in Ruby, others in Rust, Go, Python, PHP).
We are building our own because the goal is a tiny single-binary server with native Home Assistant data sources.
A Rust crate `trmnl` on crates.io also provides protocol types, which is a useful cross-check for field names.

## Power and refresh facts (official firmware)

- ESP32-C3 deep sleep with button wake GPIO armed: about 100 uA.
- A normal update cycle takes about 10.5 seconds, mostly WiFi active time.
- Takeaway for our firmware: minimize WiFi-on time, skip redraw when `filename` is unchanged.
