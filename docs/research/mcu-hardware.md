# MCU and e-paper hardware research

Gathered 2026-10-05.
Sources: GxEPD2 README (https://github.com/ZinggJM/GxEPD2), local PlatformIO install, TRMNL firmware README.

## Hardware inventory

- WeAct Studio 2.9 inch e-paper module, black and white.
- ESP32-S3 board (exact devkit unknown; assume `esp32-s3-devkitc-1` and make pins overridable).
- Wemos ESP8266 board (assume D1 mini).
- NOOK Simple Touch BNRV300 (see nook-simple-touch.md).

## WeAct 2.9 inch panel

- Resolution 128x296 native (portrait), SSD1680 controller.
- GxEPD2 lists `DEPG0290BS` ("2.9 b/w 128x296, SSD1680") and the matching driver class is `GxEPD2_290_BS`.
- The GxEPD2 README also lists `GDEY029T94` and `GDEM029T94`, also SSD1680. If `GxEPD2_290_BS` shows artifacts, try `GxEPD2_290_T94`.
- Unverified until flashed: which of these classes gives the best contrast for this specific WeAct batch.
- Pins on the module: BUSY, RES, D/C, CS, SCL, SDA, GND, VCC (3.3 V logic).

## Why the server owns rendering

- ESP8266 has roughly 40 KB free heap. Decoding PNG or BMP with zlib there is fragile.
- A 296x128 1-bit frame is 4736 bytes. Pre-packing it on the server lets the MCU stream bytes straight into the display buffer.
- Therefore our display response carries a `raw_url` pointing at a packed 1-bit bitmap.
- Bit convention to use: row-major, MSB first, `1` = white, `0` = black. This matches SSD1680 RAM convention and the GxEPD2 `drawImage` format.

## Toolchain present on this Mac

- PlatformIO is installed.
- Platforms already cached: `espressif32 @ 55.3.39` (pioarduino fork, Arduino core 3.x) and `espressif8266 @ 4.2.1`.
- So both firmware envs can be compile-checked locally without hardware.

## Power notes per MCU

- ESP32-S3: `esp_deep_sleep` with timer wake. RTC memory (`RTC_DATA_ATTR`) survives sleep, so the last `filename` can be remembered and redraw skipped.
- ESP8266: deep sleep needs GPIO16 (D0) wired to RST to wake. RTC user memory can hold the last filename hash across sleeps. Max single deep sleep is about 71 minutes (corrected, see review notes below), so long intervals need chained wakes.
- Battery voltage: ESP32-S3 via ADC and a divider (optional, off by default). ESP8266 A0 usually has a divider on D1 mini; optional too.

## Provisioning approach

- WiFiManager (tzapu) captive portal supports both ESP32 and ESP8266 and adds custom fields (server URL).
- Risk: WiFiManager compatibility with Arduino core 3.x. Fall back to a small custom portal if compilation fails.
- Config is stored in LittleFS as JSON on both chips.

## Wiring defaults chosen

ESP32-S3 (FSPI default pins):

- SCK 12, MOSI 11, CS 10, DC 9, RST 8, BUSY 7.

ESP8266 D1 mini (GxEPD2 documented mapping):

- BUSY D2 (GPIO4), RST D4 (GPIO2), DC D3 (GPIO0), CS D8 (GPIO15), SCK D5 (GPIO14), MOSI D7 (GPIO13).
- D0 (GPIO16) reserved for the deep sleep wake jumper to RST.

## Lead review notes (added after the other research landed)

These correct or settle points in this file. Evidence is in [firmware-libraries.md](firmware-libraries.md).

- The ESP8266 deep sleep cap is about 71 minutes, not 3.5 hours as written above. The firmware reads `ESP.deepSleepMax()` at runtime rather than hardcoding either figure.
- The WiFiManager risk is real but narrow: calling `WiFi.mode()` before `startConfigPortal()` panics on Arduino-ESP32 core 3.1+ (tzapu/WiFiManager#1797). The firmware does not call it. Version 2.0.17 compiles on both cores.
- The first firmware draft used the BOOT button (GPIO0) as the "forget Wi-Fi" button. That is wrong: GPIO0 held low at reset enters the ROM download mode. The button is GPIO4, an RTC pin that also wakes the chip from deep sleep.
- Verified in the GxEPD2 1.6.9 source: `GxEPD2_BW::drawImage` forwards to the controller-level `epd2.drawImage`, which ignores `setRotation` and expects native 128x296 data. So the server rotates the raw frame (`rotate: 90` equals `setRotation(1)`, `270` equals `3`) and the firmware writes it untouched.
- Verified in the same source: bitmap bytes reach controller RAM unmodified and `0xFF` is white, so the packed `1 = white` convention is correct. `refresh(false)` is a full update and `refresh(x, y, w, h)` is partial, so the firmware uses `writeImageForFullRefresh` plus `refresh(false)`.
- Not done, and worth revisiting with hardware: holding CS and RST high across ESP32-S3 deep sleep with `gpio_deep_sleep_hold_en()`. Doing it without a board to test risks the pins staying frozen after wake.
- Not done: faster Wi-Fi reconnect (saved BSSID and channel, static IP). It is an optimisation to make once real awake times are measured.
