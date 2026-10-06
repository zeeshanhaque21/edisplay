#pragma once
// Everything you may need to change for your wiring lives here. Every value can also be
// overridden with -D flags in platformio.ini (build_flags = -DEPD_CS=5 ...).

// Name of the profile on the server (config.yaml `profiles:` or a built-in). The server uses it
// to size the image and rotate the raw frame. weact29 = panel mounted landscape, rotation 1;
// use weact29_flip if the picture comes out upside down.
#ifndef DEVICE_MODEL
#define DEVICE_MODEL "weact29"
#endif

// Logical (landscape) size, reported to the server in the Width/Height headers.
#ifndef EPD_LOGICAL_W
#define EPD_LOGICAL_W 296
#endif
#ifndef EPD_LOGICAL_H
#define EPD_LOGICAL_H 128
#endif

// Adafruit_GFX rotation for the on-device status text only (1 matches weact29, 3 matches weact29_flip).
#ifndef EPD_GFX_ROTATION
#define EPD_GFX_ROTATION 1
#endif

// ---------------------------------------------------------------- pins
#if defined(ESP8266)
// Wemos D1 mini, GxEPD2's documented wiring. CLK = D5 (GPIO14), DIN = D7 (GPIO13).
// D0 (GPIO16) must be wired to RST for deep sleep to wake.
#ifndef EPD_BUSY
#define EPD_BUSY 4  // D2
#endif
#ifndef EPD_RST
#define EPD_RST 2  // D4
#endif
#ifndef EPD_DC
#define EPD_DC 0  // D3
#endif
#ifndef EPD_CS
#define EPD_CS 15  // D8
#endif
// Battery sensing as drawn in docs/hardware/wiring.md: BAT+ through 130 kOhm into A0. With the board's own
// 220 k / 100 k divider that puts 4.5 V at the top of the ADC range. With nothing wired the reading is
// near 0 V and is ignored (see batteryVolts).
#ifndef BATTERY_ADC_PIN
#define BATTERY_ADC_PIN 0
#endif
#ifndef BATTERY_FULLSCALE_V
#define BATTERY_FULLSCALE_V 4.5f
#endif
#ifndef PIN_FORGET
#define PIN_FORGET 5  // D1: button to GND. Hold it, tap RST, keep holding 3 s: forgets Wi-Fi and the server
#endif
#else
// ESP32-S3 default FSPI pins on esp32-s3-devkitc-1. Avoid GPIO 26-37 on boards with octal PSRAM.
#ifndef EPD_SCK
#define EPD_SCK 12
#endif
#ifndef EPD_MOSI
#define EPD_MOSI 11
#endif
#ifndef EPD_CS
#define EPD_CS 10
#endif
#ifndef EPD_DC
#define EPD_DC 9
#endif
#ifndef EPD_RST
#define EPD_RST 8
#endif
#ifndef EPD_BUSY
#define EPD_BUSY 7
#endif
// Button to GND. A press wakes the chip from deep sleep; holding it for FORGET_HOLD_MS forgets Wi-Fi and
// the server and reopens the setup portal. Must be an RTC-capable pin (GPIO 0-21) and NOT a strapping
// pin: GPIO0 held low at reset enters the ROM download mode instead of running the firmware.
#ifndef PIN_FORGET
#define PIN_FORGET 4
#endif
#endif

// ---------------------------------------------------------------- battery (optional)
// Set BATTERY_ADC_PIN to a pin wired to the cell through a divider to report Battery-Voltage.
// ESP32: BATTERY_DIVIDER is (R1+R2)/R2. ESP8266: BATTERY_FULLSCALE_V is the battery voltage that reads 1023 on A0.
#ifndef BATTERY_ADC_PIN
#define BATTERY_ADC_PIN -1
#endif
#ifndef BATTERY_DIVIDER
#define BATTERY_DIVIDER 2.0f
#endif
#ifndef BATTERY_FULLSCALE_V
#define BATTERY_FULLSCALE_V 4.2f
#endif

// ---------------------------------------------------------------- OTA and provisioning
// Sent as the Board header: the server offers firmware only to a matching board.
#ifndef BOARD_NAME
#if defined(ESP8266)
#define BOARD_NAME "esp8266"
#else
#define BOARD_NAME "esp32s3"
#endif
#endif
// Pre-fills the Server URL field in the Wi-Fi portal, e.g. -DDEFAULT_SERVER_URL=\"http://192.168.1.10:8080\".
#ifndef DEFAULT_SERVER_URL
#define DEFAULT_SERVER_URL ""
#endif
#define OTA_MIN_VOLTS 3.5f  // skip an update below this battery voltage (only when a battery is wired)

// ---------------------------------------------------------------- timing
#define FALLBACK_REFRESH_S 900  // when the server gives no usable refresh_rate
#define ERROR_RETRY_S 300       // after Wi-Fi/server trouble, try again in this long
#define MIN_REFRESH_S 30
#define MAX_REFRESH_S 86400
#define WIFI_CONNECT_S 20
#define PORTAL_TIMEOUT_S 180
#define HTTP_TIMEOUT_MS 10000
#define FORGET_HOLD_MS 3000
