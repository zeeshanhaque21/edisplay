# ESP32-S3 and ESP8266 firmware (WeAct 2.9" e-paper)

One PlatformIO project in `firmware/` builds for both chips.
The firmware is small on purpose: it never decodes an image.
The server sends a 4736 byte frame already in the panel's native orientation, and the chip streams it into the display controller.

The library research is in [../research/firmware-libraries.md](../research/firmware-libraries.md).

> **Status: both targets compile. The ESP8266 is flashed and boots, but was not tested with a panel attached.**
> The frame format and rotation were checked against the GxEPD2 source and against the real server output (see [architecture](../architecture.md)).
> Everything electrical is unverified: pin choices, power draw, awake time, and the ESP8266's memory margin under load.
> Expect to debug wiring on first power-up.

## Hardware

| | ESP32-S3 | ESP8266 |
|---|---|---|
| Board assumed | `esp32-s3-devkitc-1` | Wemos D1 mini |
| Environment | `esp32s3` | `esp8266` |
| Flash used | about 1.3 MB | about 0.5 MB |
| Static RAM used | 17 % | 45 % |

If your S3 board differs, change `board` in `platformio.ini` and check the pins below.

## Wiring

The panel runs on 3.3 V, including its data lines.

| Panel pin | ESP32-S3 | ESP8266 D1 mini |
|---|---|---|
| VCC | 3V3 | 3V3 |
| GND | GND | GND |
| SCL (clock) | GPIO 12 | D5 (GPIO14) |
| SDA (data in) | GPIO 11 | D7 (GPIO13) |
| CS | GPIO 10 | D8 (GPIO15) |
| D/C | GPIO 9 | D3 (GPIO0) |
| RES | GPIO 8 | D4 (GPIO2) |
| BUSY | GPIO 7 | D2 (GPIO4) |
| Forget button, other leg to GND | GPIO 4 | D1 (GPIO5) |
| Deep sleep wake | not needed | D0 (GPIO16) to RST |

Every pin can be changed in `firmware/include/config.h` or with `-D` flags in `platformio.ini`.

### ESP32-S3 pin notes

- 10, 11 and 12 are the default hardware SPI pins on this board family.
- Avoid GPIO 0, 3, 45 and 46 (boot strapping), GPIO 19 and 20 (USB), GPIO 33 to 37 (octal flash or PSRAM on N8R8 modules) and GPIO 48 (the onboard RGB LED on many boards).
- The forget button is on GPIO 4 rather than the BOOT button because GPIO 0 held low at reset starts the ROM download mode instead of your firmware.

### ESP8266 wiring notes

- This is the wiring documented by GxEPD2 for the D1 mini. GxEPD2 recommends a pull-down resistor of about 3.3 k on CS (D8 to GND), which D8 needs anyway to boot.
- WeAct's own example uses GPIO 16 for BUSY. Do not copy that: GPIO 16 has to stay free for the D0 to RST wire, or the chip never wakes from deep sleep.
- Forget button: hold it, tap RST, keep holding for 3 seconds. The ESP8266 cannot wake from a pin, only from the RST wire.

## Build and flash

```sh
cd firmware
pio run -e esp32s3 -t upload       # or: -e esp8266
pio device monitor                 # 115200 baud
```

`make fw-build` compiles both without flashing.

The first line on serial is your device ID, a MAC address like `AA:BB:CC:DD:EE:FF`.
You need it to pre-define the device in the server config.

## First boot

1. The panel shows `Wi-Fi setup`, the network name `edisplay-XXXX`, and `then 192.168.4.1`.
2. Join that network from a phone. The setup page should open by itself, otherwise browse to `192.168.4.1`.
3. Choose your Wi-Fi, enter its password, and fill in **Server URL**, for example `http://192.168.1.10:8080`.
   Use the server's IP address: `.local` names are not reliably resolved by these chips.
4. The device joins, registers with the server, fetches its first frame, draws it and goes to sleep.

If setup is not finished within 3 minutes the device sleeps for 5 minutes and tries again.

## Server side

By default `auto_register: true` is enough: the device sends `Model: weact29`, the server creates a device with that profile and the default playlist.
To control the playlist or refresh, define it by MAC:

```yaml
devices:
  - id: kitchen
    mac: "AA:BB:CC:DD:EE:FF"
    profile: weact29
    refresh: 900
    playlist: [home, energy]
```

## Orientation

The `weact29` profile assumes the panel mounted in landscape with GxEPD2 rotation 1.
If the picture is upside down:

1. Build with the flipped profile by adding to the environment in `platformio.ini`:

   ```ini
   build_flags = ${env.build_flags} -DDEVICE_MODEL=\"weact29_flip\" -DEPD_GFX_ROTATION=3
   ```

2. Reflash. The server needs no change: `weact29_flip` is built in.

For portrait or another orientation, define a profile with the `rotate` you need. See [configuration](../configuration.md#profiles).

## Using a different panel

1. In `src/main.cpp` change `using Panel = GxEPD2_290_BS;` to your panel's GxEPD2 class. The frame size is computed from it.
2. Update `EPD_LOGICAL_W` and `EPD_LOGICAL_H` and the pins in `include/config.h`.
3. Add a server profile with the matching logical size, `levels: 2`, `raw: true`, and the `rotate` that gives native orientation.
4. Set `DEVICE_MODEL` to that profile's name.

If the WeAct panel shows artifacts, GxEPD2 also has `GxEPD2_290_T94` and `GxEPD2_290_T94_V2` for similar SSD1680 modules. `GxEPD2_290_BS` is the class WeAct's own examples name for this panel.

## How a wake works

1. The chip wakes from its timer (or the button) and, on the ESP8266, finishes any remaining chained sleep without starting the radio.
2. It joins Wi-Fi and calls `GET /api/display` with its battery, signal strength, size and model.
3. If the server's `filename` equals the one remembered in RTC memory, it sleeps again. The panel is not touched.
4. Otherwise it downloads `raw_url`, requires exactly 4736 bytes, writes it to the controller, does a full refresh, and puts the controller into deep sleep. The image stays on the panel with no power.
5. It sleeps for `refresh_rate` seconds.

Design points:

- Full refresh every time, never partial. Partial refresh trades a couple of seconds for ghosting, and with the server skipping unchanged frames the panel refreshes rarely.
- The remembered `filename` survives deep sleep but not a power cut, so the panel redraws once after power returns.
- On the ESP8266 a single deep sleep is limited to about 71 minutes. Longer refresh intervals are chained automatically with the radio off.

## Recovery and failure behaviour

| Situation | What happens |
|---|---|
| Wi-Fi unavailable | Setup portal for 3 minutes, then sleep 5 minutes and retry. The panel keeps its last image. |
| Server unreachable | Sleep 5 minutes and retry. |
| Server answers 404 (forgot the device) | Clears the stored key and re-registers on the next wake, 30 seconds later. |
| Frame is not exactly 4736 bytes | Logs why and sleeps 5 minutes. Usually the profile lacks `raw: true` or the wrong `rotate`. |
| Server sets `reset_firmware` | Forgets Wi-Fi and server, restarts into the setup portal. Triggered by `rest_command.edisplay_reset`. |
| Forget button held 3 seconds | Same as above, on the device. |

Over-the-air updates are described [below](#over-the-air-updates).

## Battery

The ESP8266 build reads the battery on `A0` as wired in [the wiring guide](../hardware/wiring.md) (130 kΩ from the cell to `A0`). A reading under 2 V is treated as "no battery wired" and not reported. On the ESP32-S3, set `BATTERY_ADC_PIN` and `BATTERY_DIVIDER` in `config.h`.
The server estimates a percentage from 3.3 V (empty) to 4.2 V (full), adjustable per device with `battery_min_v` and `battery_max_v`.
A straight line is a rough estimate for a lithium cell, good enough to see a trend and to alert on low.

## Troubleshooting

| Symptom | Check |
|---|---|
| Blank panel, serial shows a good download | Wiring, especially BUSY and RES. Confirm the panel is 3.3 V. Try the other GxEPD2 class. |
| Panel crashes the S3 into a boot loop on first start | You should not see this: the firmware avoids the known `WiFi.mode()` panic. If you changed the Wi-Fi code, read `connect()` in `main.cpp` first. |
| `no raw_url` in the log | The device's profile needs `raw: true`. Built-in `weact29` has it. |
| `frame is N bytes, want 4736` | Profile `width`, `height` or `rotate` do not describe a 128x296 native frame. |
| Picture upside down or mirrored | See Orientation. |
| Never wakes (ESP8266) | D0 is not wired to RST. |
| Redraws on every wake | `filename` is changing. A clock widget changes the picture every minute, so use a longer `refresh` or drop the clock. |
| Setup portal appears every wake | The saved Wi-Fi no longer connects, or the server URL was left empty. |

## Over-the-air updates

A device that is asleep cannot be pushed to, so updates are pulled: on each wake the device tells the server which board it is and which version it runs, and the server answers with an image to fetch when a newer one exists.

To ship an update:

1. Raise `FW_VERSION` in `platformio.ini` (three numbers, such as `0.1.2`).
2. `make fw-esp8266` (or `fw-esp32s3`).
3. `make fw-publish ENV=esp8266`. This uploads `firmware.bin` to the server under that version. The Firmware tab in the web UI does the same by hand.

The device updates on its next wake and reboots into the new version.
The Devices tab shows its firmware version, so you can see it arrive.

Safeguards, so a bad image cannot lock a device up:

- Versions are compared as numbers, so `0.10.0` is newer than `0.2.0`. A device is never offered a downgrade or its own version.
- A device that does not report both its board and a version is never offered anything.
- The updater checks the image against the MD5 the server sends before it commits to it. A truncated download is discarded and the old firmware keeps running.
- Each update URL is attempted once. If a mislabelled image installs but still reports the old version, the device will not loop on it.
- With a battery wired and reading under 3.5 V it skips the update.
- Only `http://` URLs are followed, so a response cannot send the device to another scheme.
- The server refuses an upload that does not start with the ESP image marker, or is larger than 4 MB.

What the ESP8266 cannot do is roll back.
If an image boots but misbehaves, reflash over USB.
Wi-Fi and server settings are stored outside the application area and are expected to survive an update. That has not been confirmed on hardware yet.

An update needs flash space for a second copy of the application.
The D1 mini's default 4 MB layout has room for images up to about 1 MB, and this firmware is about 0.5 MB.

The first flash always has to be over USB, because the update path lives in the firmware.
