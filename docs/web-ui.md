# Web UI and publisher

The server hosts a web app at `/ui/` (the root address redirects there).
It has no build step: the files in `server/internal/ui/static/` are embedded in the binary and served as written.

The page itself is public, but every call it makes needs the admin token.
It asks for the token once and keeps it in that browser only (the `key` button changes it).

## Devices

One card per device, each an emulator of the real panel.

- The picture is the exact frame the server last sent that device, after quantizing to its panel, so what you see is what the panel shows.
- "On device" shows the last frame the device fetched. "Render now" renders what it would be given if it woke this second, without advancing its playlist.
- The paper tint, ink colour and the black and white flash on refresh imitate e-paper. The `refresh flash` switch turns the flash off.
- Each card shows when the device was last seen, its battery and signal, its firmware version and whether a newer one is available.
- **Pin screen** shows one screen on the device until it expires, **Unpin** returns it to the playlist.
- **Push image** (or drop a picture on the card) shows a picture instead of the playlist. See below.
- **Reset device** makes it forget its Wi-Fi and server on its next wake.

Nothing reaches a sleeping device immediately.
Everything takes effect on its next wake, which is at most one `refresh` interval away.

## Studio

A live editor for screen layouts.

- Choose any profile, including ones you have no hardware for, and edit the YAML on the left.
- The panel on the right updates as you type, with live Home Assistant data.
- "load a screen" starts from an existing screen's layout for the chosen profile.
- Errors from the config validator appear under the panel, so a typo is caught here and not on a sleeping device.
- Nothing is saved to the server. Copy the YAML into `screens.<name>.root` (or `variants`) in your config.

## Image

Shows how a picture will look on a panel before it goes there.

- Drop, choose or paste an image (PNG, JPEG, GIF, BMP, TIFF or WebP, up to 12 MB).
- **Fit**: `contain` letterboxes, `cover` crops to fill, `stretch` distorts.
- **Dither**: `floyd_steinberg` is the best general choice, `atkinson` keeps highlights cleaner and loses some shadow detail, `bayer` gives a regular pattern, `none` is a plain threshold.
- **Auto contrast** stretches a flat photo to the full range. **Invert** swaps black and white.
- **Send to device** pushes it. It replaces the playlist for the chosen time, or until removed.

A pushed image is converted again for the device's own profile, so the same upload works on any panel.
It is stored under `data_dir/pushed/` and survives a server restart.

## Firmware

Upload and list over-the-air images.
See [the ESP firmware guide](devices/esp-firmware.md#over-the-air-updates).

## Publisher: `edisp`

A command line tool for sending pictures from this computer.
`make install` links it into `~/.local/bin`.

```sh
edisp devices                          # what the server knows
edisp push photo.jpg                   # one device: no need to name it
edisp push -d kitchen -t 1h chart.png  # show for an hour, then back to the playlist
edisp push -d kitchen https://example.com/cover.jpg
edisp push -d kitchen -dither atkinson -fit cover photo.jpg
edisp push -screen                     # a screenshot (macOS, needs Screen Recording permission)
cat out.png | edisp push -d kitchen -  # from stdin
edisp watch -d kitchen dashboard.png   # push again whenever the file changes
edisp clear -d kitchen                 # back to the playlist
edisp firmware esp8266 0.1.2 firmware.bin
```

It finds the server and token in this order: the `-server` and `-token` flags, the `EDISPLAY_URL` and `EDISPLAY_TOKEN` environment variables, then the file `~/.config/edisplay/env`:

```
EDISPLAY_URL=http://192.168.68.119:8096
EDISPLAY_TOKEN=...
```

Keep that file private (`chmod 600`).

`watch` makes the Mac a publisher in the full sense: render something to a file with any tool, and the panel follows.

## HTTP API

Everything the UI and `edisp` do is plain HTTP with `Authorization: Bearer <admin_token>`.

| Call | Does |
|---|---|
| `GET /api/devices` | Devices with display, last frame, pushed image, firmware. |
| `GET /api/devices/{id}/frame[?fresh=1]` | PNG of the last frame sent, or a fresh render. |
| `POST /api/devices/{id}/override` | `{"screen":"alert","seconds":600}` pins a screen. `DELETE` unpins. |
| `POST /api/devices/{id}/image?fit=&dither=&invert=&auto_level=&seconds=&name=` | Body is the image (raw, or multipart field `file`). `DELETE` removes it. |
| `POST /api/devices/{id}/reset` | One-shot Wi-Fi and server reset. |
| `POST /api/image/preview?profile=&...` | Converts an image for a profile and returns the PNG. Stores nothing. |
| `POST /api/render?profile=` | Body is a layout as YAML. Returns the PNG. Stores nothing. |
| `GET /api/profiles`, `GET /api/screens`, `GET /api/screens/{name}/layout?profile=` | Reference data. |
| `GET /api/firmware`, `POST` and `DELETE /api/firmware/{board}/{version}` | OTA images. |
