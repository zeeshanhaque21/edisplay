# Architecture

## Components

- **edisplayd** is the only server. It owns rendering, device state and the Home Assistant connection.
- **Clients** are dumb on purpose. They fetch a finished image and show it.
- **Home Assistant** is both the data source and a consumer of device telemetry.

All device traffic is plain HTTP on the LAN.
Devices poll, the server never pushes, which is what lets them deep sleep.

## The protocol

edisplayd implements the TRMNL BYOS device protocol.
The evidence for each detail is in [research/trmnl-byos-protocol.md](research/trmnl-byos-protocol.md) and [research/existing-byos-servers.md](research/existing-byos-servers.md).

| Endpoint | Purpose |
|---|---|
| `GET` or `POST /api/setup` | Trades a MAC address (`ID` header) for an access token. |
| `GET /api/display` | Returns the next screen for this device and advances its playlist. |
| `GET /api/display/current`, `GET /api/current_screen` | Returns the screen on show without advancing. |
| `POST /api/log` | Accepts firmware diagnostics. Always answers 204 and tolerates any payload. |
| `GET /images/{device}/{hash}.{bmp,png,bin}` | Serves a rendered frame. |
| `GET /firmware/{board}/{version}.bin` | Serves an OTA image with its `x-MD5` header. Public, because a bootloader has no credentials. |

### The display response

```json
{
  "status": 0,
  "image_url": "http://host:8080/images/kitchen/90564bda831b.bmp",
  "filename": "90564bda831b",
  "refresh_rate": 900,
  "update_firmware": false,
  "firmware_url": null,
  "reset_firmware": false,
  "special_function": "none",
  "raw_url": "http://host:8080/images/kitchen/90564bda831b.bin"
}
```

- `filename` is a hash of the quantized pixels, so identical content always has the same name. Clients use it as a cache key.
- `refresh_rate` is always a number of seconds between 30 and 86400.
- `raw_url` is the one extension. Official firmware ignores unknown fields. Our own firmware uses it.

### Deliberate protocol decisions

- **An unknown token answers a plain 404 and never mentions `reset_firmware`.** Official TRMNL firmware reads `reset_firmware: true` as "erase Wi-Fi credentials and the API key", so sending it on an error would brick a device's configuration. `reset_firmware` is `true` only after an admin explicitly calls `POST /api/devices/{id}/reset`, and then exactly once.
- **A valid token with a mismatched `ID` header is rejected.** If both the device record and the request carry a MAC, they must agree.
- **Clients that cannot call `/api/setup` are supported.** The NOOK app makes you type a device ID and key. Put `api_key` in the config and type the same value.
- **Unknown `Model` headers fall back to the default profile** instead of erroring, because custom firmware sends names the server has never seen.

## Rendering pipeline

```
screen layout (YAML)  +  live data (Home Assistant)
        |
        v
  painter: layout tree -> image.Gray at the profile's size
        |
        v
  quantize: threshold to 1-bit, or snap to 16 evenly spaced grays
        |
        +--> image_url   BMP (1-bit) or PNG, in the logical orientation
        |
        +--> raw_url     packed 1-bit frame, rotated to the panel's native orientation
```

### Layout

- A screen is a tree of nodes. `rows` and `cols` split their box by `flex`. Everything else is a widget.
- Layouts are resolution independent. Text sizes itself to fit its box, so one layout works on 296x128 and 800x480.
- A screen may define `variants` per profile when portrait and landscape need different arrangements.
- Widgets: `text`, `clock`, `value`, `bar`, `spark`, `list`, `rule`, `spacer`. See [configuration](configuration.md).
- Any text may contain a Home Assistant Jinja template (`{{ ... }}`). The server sends it to Home Assistant's `/api/template`, so you get the full template language without embedding one.

### Text on 1-bit panels

Measured in [research/epaper-rendering.md](research/epaper-rendering.md):

- Text is drawn anti-aliased and then thresholded at 128.
- Supersampling and font hinting gave no measurable benefit with this font stack, so neither is used.
- Text at 12 px or smaller is automatically bold on 1-bit profiles, because thin strokes vanish when thresholded.

### Quantization

- 1-bit profiles threshold at `threshold` (default 128).
- 16-level profiles snap to the values 0, 17, 34 ... 255. Evenly spaced values survive any 8-bit to 4-bit mapping the e-ink controller applies. A gamma-shaped palette was considered and rejected: several of its levels collide when a controller maps by `value >> 4`, and no hardware was available to confirm the mapping.
- Dithering is not implemented. Nothing in the current widget set draws photographs. The research note has measured data for adding it when an image widget exists.

### The raw frame

The ESP firmware never decodes an image. The server hands it exactly what the display controller wants:

- Row-major, most significant bit first, `1` means white, no row padding.
- Rotated by the profile's `rotate` (degrees clockwise) into the panel's **native** orientation.
- For the WeAct 2.9" panel that is 128 wide by 296 tall, 16 bytes per row, 4736 bytes in total.

`rotate: 90` reproduces GxEPD2's `setRotation(1)` and `rotate: 270` reproduces `setRotation(3)`.
This was checked against the library's `drawPixel` source, and a unit test asserts the mapping pixel for pixel.

## Images pushed from outside

An admin can put any picture on a device instead of its playlist (`POST /api/devices/{id}/image`).

- The original is stored under `data_dir/pushed/` and converted for the device's profile on demand: scaled, flattened onto white, auto-contrasted, then dithered to the panel's levels.
- The converted frame is cached per profile and gets a content hash like any other frame, so an unchanged picture does not make the panel redraw.
- A push is encoded when it is received, so an unusable image is rejected to the caller and never reaches a sleeping device.
- It lasts until it expires or is removed. If it later fails to decode, the device falls back to its playlist.
- Decoding refuses images over 50 megapixels before allocating pixel memory.

## Over-the-air firmware

On every `/api/display` the server compares the device's `Board` and `FW-Version` headers with the newest stored image for that board.
When the image is newer it sets `update_firmware` and `firmware_url`, which official TRMNL firmware also understands.
The rules and safeguards are in [the ESP firmware guide](devices/esp-firmware.md#over-the-air-updates).

## Device registry

- Devices come from `devices:` in the config, plus any that call `/api/setup` while `auto_register` is on.
- Generated API keys are stored in `data_dir/state.json` (mode 0600) so they survive restarts.
- Keys you choose in the config are used as given and never written to disk.
- Each device has a playlist. `/api/display` walks it in order. An admin override pins one screen until it expires.
- API keys never appear in any API response or log line.

## Home Assistant

Details and the reasoning are in [home-assistant.md](home-assistant.md) and [research/home-assistant-integration.md](research/home-assistant-integration.md).

- **Reads** use one `GET /api/states/<entity>` per entity with a 15 second cache. The full state dump is never fetched.
- **History** for sparklines uses `filter_entity_id`, `minimal_response`, `no_attributes` and `significant_changes_only=0`. Samples are resampled onto one bucket per pixel. Unavailable periods become gaps, not stale flat lines.
- **Writes** are device telemetry sensors, posted with their full attribute set every time because `POST /api/states` replaces rather than merges.
- **A rejected token is never retried for five minutes.** Home Assistant counts every 401 toward its IP ban threshold.

## Failure behaviour

- If Home Assistant is down, widgets show `--` and the screen still renders. The device always gets an image.
- If a layout names an unknown screen, the device gets an error screen rather than an HTTP error.
- If the server is down, the device keeps showing its last frame and retries after `ERROR_RETRY_S` (300 s).
- Rendering has an 8 second budget per request.

## Security model

The device endpoints assume a trusted LAN.

- Anyone who can reach the server and knows a configured MAC address can call `/api/setup` and receive that device's key. Do not expose the port to the internet. If you must, put it behind a reverse proxy with authentication of your own.
- `admin_token` protects `/api/devices`, `/preview` and the override and reset calls. With it empty they are open to the whole network, and the server logs a warning at startup.
- The admin token can be passed as `?token=` so a browser can open `/preview`. That puts it in URLs and logs, so use a header for anything automated.
- Firmware talks to `https://` servers with certificate verification disabled, because a microcontroller has no CA store. Use plain `http://` on a trusted LAN and treat `https://` as encryption without authentication.

## What was deliberately left out

- **Image widget and dithering.** No current widget needs them. Add both together.
- **WebSocket subscriptions.** A device that wakes every 15 minutes gains nothing from live state changes.
- **MQTT discovery.** It needs a broker. REST write-back is enough for battery and signal sensors.
- **A Home Assistant add-on.** The server auto-detects `SUPERVISOR_TOKEN`, so packaging it as an add-on is mostly a manifest, but it is untested and not included.
