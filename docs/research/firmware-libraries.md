# Firmware libraries and platform APIs

Gathered 2026-10-05.

Every claim below is quoted from source I read. Paths are given as `repo:file:line` or as an absolute path under the local PlatformIO install.
Anything I could not confirm from source is tagged `UNVERIFIED`.

Versions actually inspected:

- GxEPD2 `1.6.9` (registry latest, released 2026-04-19; repo HEAD `5b5114c` era, `ZinggJM/GxEPD2` master).
- WeAct module driver `WeActStudio/WeActStudio.EpaperModule` HEAD `a7bf2574b413938a0cf1de163961a0d6ee824754` (2026-05-19).
- Arduino-ESP32 core `3.3.9` (pinned by pioarduino platform `55.03.39`), read from `espressif/arduino-esp32` tag `3.3.9`, commit `5b5114c832dfe309f3e73879d2ac8922c8276559`.
- ESP-IDF `5.5.4` under `~/.platformio/packages/framework-espidf` (`package.json` version `3.50504`).
- Arduino-ESP8266 core `3.1.2` (`~/.platformio/packages/framework-arduinoespressif8266/package.json` version `3.30102.0`).
- WiFiManager `2.0.17` (registry), master HEAD `4131fe617d01d746677e8b909379597162c2ca58` (2026-02-24).
- ArduinoJson `7.4.2` (tag `733bc4e`).
- `usetrmnl/trmnl-firmware` HEAD `11b4e5ef4c4d2a82e8344373f7513dc9ab0b35b0` (2026-10-05).

---

## 1. GxEPD2 driver class for the WeAct 2.9 inch b/w panel

### 1.1 Which class

WeAct's own Arduino examples list the 2.9 inch module with `GxEPD2_290_BS` and describe it as `DEPG0290BS 128x296, SSD1680`.

Evidence:

- `Example/EpaperModuleTest_Arduino_ESP32/EpaperModuleTest_Arduino_ESP32.ino:26`: `//GxEPD2_BW<GxEPD2_290_BS, GxEPD2_290_BS::HEIGHT> display(GxEPD2_290_BS(/*CS=5*/ CS_PIN, ...)); // DEPG0290BS 128x296, SSD1680`
- The same line appears in the ESP32S3, ESP32C3 and ESP8266 examples (ESP32S3 ino line 25, ESP8266 ino line 25, ESP32C3 ino line 25).
- `src/epd/GxEPD2_290_BS.h:5-7` names the panel and controller: `Panel: DEPG0290BS`, `Controller : SSD1680`, `Display: LILYGO T5 V2.4.1 2.9" b/w`.
- `src/epd/GxEPD2_290_BS.h:24-34` geometry and timings:

```
24:    static const uint16_t WIDTH = 128;
25:    static const uint16_t WIDTH_VISIBLE = WIDTH;
26:    static const uint16_t HEIGHT = 296;
27:    static const GxEPD2::Panel panel = GxEPD2::DEPG0290BS;
28:    static const bool hasColor = false;
29:    static const bool hasPartialUpdate = true;
30:    static const bool hasFastPartialUpdate = true;
31:    static const uint16_t power_on_time = 100; // ms, e.g. 95000us
32:    static const uint16_t power_off_time = 150; // ms, e.g. 141000us
33:    static const uint16_t full_refresh_time = 4000; // ms, e.g. 3839000us
34:    static const uint16_t partial_refresh_time = 750; // ms, e.g. 735000us
```

`GxEPD2_290_T94` is a different part number (`GDEM029T94`), not this module. `src/epd/GxEPD2_290_T94.h:5-7` says `Panel : GDEM029T94`, `Display: (FPC-7519 rev.b)`. The panel list in `README.md:110` maps `DEPG0290BS` to `128x296, SSD1680`. Use `GxEPD2_290_BS`. Keep `GxEPD2_290_T94` and `GxEPD2_290_T94_V2` as fallbacks only.

### 1.2 WeAct's own frame layout matches our 4736 byte frame

The WeAct reference driver for this panel is `Doc/2.9 Inch Black&Write/YRD0290BBS800F6HP-M7.h:16-25`:

```
16: #define	 MAX_LINE_BYTES   16
17: #define  MAX_COLUMN_BYTES 296	
18: #define  ALLSCREEN_BYTES  4736
```

4736 bytes is exactly 296 x 128 x 1 bpp, and 16 bytes per line is exactly the GxEPD2 panel width of 128 pixels divided by 8. Our server frame size is not a coincidence, it is the panel's native RAM size.

### 1.3 Bit polarity and byte order, confirmed from the SSD1680 datasheet

WeAct ships `Doc/SSD1680_Datasheet.pdf`. The register table for command `24` (`Write RAM (Black White) / RAM 0x24`) reads:

```
For Write pixel:
Content of Write RAM(BW) = 1
For Black pixel:
Content of Write RAM(BW) = 0
```

So on this controller `1` = white and `0` = black, which is exactly the convention our server already uses. GxEPD2 does not invert by default. `src/epd/GxEPD2_290_BS.cpp:120` applies `if (invert) data = ~data;` and only then. GxEPD2's own buffer agrees: `src/GxEPD2.h:19-20` define `GxEPD_BLACK 0x0000` and `GxEPD_WHITE 0xFFFF`, and `src/GxEPD2_BW.h:351` fills white as `0xFF`. Therefore `invert = false` is correct for our frames.

WeAct's own driver confirms the same polarity from the other direction: `Doc/2.9 Inch Black&Write/YRD0290BBS800F6HP-M7.c:220-232` `Epaper_Load_White()` writes `0xff` for white, and `Epaper_Load_Black()` at lines 234-246 writes `0x00`.

Byte order is row major, most significant bit leftmost, no transposition. `src/epd/GxEPD2_290_BS.cpp:81-126` is the whole implementation:

```
84:  int16_t wb = (w + 7) / 8; // width bytes, bitmaps are padded
85:  x -= x % 8; // byte boundary
86:  w = wb * 8; // byte boundary
...
101:  for (int16_t i = 0; i < h1; i++)
102:  {
103:    for (int16_t j = 0; j < w1 / 8; j++)
104:    {
...
107:      int16_t idx = mirror_y ? j + dx / 8 + ((h - 1 - (i + dy))) * wb : j + dx / 8 + (i + dy) * wb;
...
120:      if (invert) data = ~data;
121:      _transfer(data);
```

`i` is the row, `j` is the byte within the row, and `idx` steps by `wb` per row. Combined with `src/GxEPD2_BW.h:302-306` where a pixel sets `1 << (7 - x % 8)`, the leftmost pixel of a row is bit 7 of byte 0.

The RAM entry mode is `src/epd/GxEPD2_290_BS.cpp:314-315`: command `0x11` with data `0x03`, which the SSD1680 datasheet lists as `11 - Y increment, X increment`. No mirroring or flipping in hardware.

### 1.4 The three booleans

From `src/GxEPD2_BW.h:727` and `src/GxEPD2_290_BS.cpp:226-231`:

```
727:    void drawImage(const uint8_t bitmap[], int16_t x, int16_t y, int16_t w, int16_t h, bool invert = false, bool mirror_y = false, bool pgm = false)
...
226: void GxEPD2_290_BS::drawImage(const uint8_t bitmap[], int16_t x, int16_t y, int16_t w, int16_t h, bool invert, bool mirror_y, bool pgm)
227: {
228:   writeImage(bitmap, x, y, w, h, invert, mirror_y, pgm);
229:   refresh(x, y, w, h);
230:   writeImageAgain(bitmap, x, y, w, h, invert, mirror_y, pgm);
231: }
```

- `invert` complements every byte before sending. Use `false`.
- `mirror_y` flips the row order inside the source bitmap (`src/epd/GxEPD2_290_BS.cpp:107`). Use `false`, flip server side if needed.
- `pgm` switches source reads to `pgm_read_byte`. `src/epd/GxEPD2_290_BS.cpp:108-115` shows that on `ESP8266` and `ESP32` the code uses `pgm_read_byte(&bitmap[idx])` only when `pgm` is true, otherwise `bitmap[idx]`. Our frame lives in RAM, so use `false`.

### 1.5 `setRotation(1)` does NOT affect `drawImage`

This is the trap. `src/GxEPD2_BW.h:727-730` forwards `x, y, w, h` to the driver with no rotation applied:

```
727:    void drawImage(const uint8_t bitmap[], int16_t x, int16_t y, int16_t w, int16_t h, bool invert = false, bool mirror_y = false, bool pgm = false)
728:    {
729:      epd2.drawImage(bitmap, x, y, w, h, invert, mirror_y, pgm);
730:    }
```

Rotation is only applied inside the Adafruit_GFX drawing primitives, for example `src/GxEPD2_BW.h:277-291` in `drawPixel`. And even if rotation were applied, `_writeImage` would clip the width: `src/epd/GxEPD2_290_BS.cpp:89` computes `int16_t w1 = x + w < int16_t(WIDTH) ? w : int16_t(WIDTH) - x;` with `WIDTH == 128`. Passing `w = 296` yields `w1 = 128`, so a 296 wide landscape frame would be silently truncated.

Two correct options:

- **Recommended.** Keep `setRotation(1)` so GFX text and shapes lay out in 296x128 landscape coordinates, and have the server emit the frame in panel order (128 wide by 296 tall, 16 bytes per row). The panel physically mounted in the module is portrait, and the visual orientation is then a matter of how the ribbon is folded, which we fix once with a `mirror_y` or server-side flip.
- **Alternative.** Have the server send 296x128 landscape and transpose into panel order on device, 4736 bytes of extra work and a second 4736 byte buffer unless done in place.

Do not rely on `setRotation(1)` to transpose the frame for us.

### 1.6 Paged loop versus `display()`, and the RAM cost

The full-screen buffer form is `src/GxEPD2_BW.h:815`:

```
815:    uint8_t _buffer[(GxEPD2_Type::WIDTH / 8) * page_height];
```

With `page_height = GxEPD2_290_BS::HEIGHT = 296` that is `(128/8) * 296` = 4736 bytes. On ESP8266 that is affordable, and GxEPD2's own ESP8266 budget explicitly allows full height: `examples/GxEPD2_Example/GxEPD2_display_selection_new_style.h:253` sets `MAX_DISPLAY_BUFFER_SIZE (81920ul-34000ul-5000ul)` which is 42920, and line 255 computes `MAX_HEIGHT(EPD)` as `MAX_DISPLAY_BUFFER_SIZE / (EPD::WIDTH / 8)` = 42920 / 16 = 2682 lines, well above 296. So the paged loop buys us nothing here.

Use the single-call path:

```
359:    void display(bool partial_update_mode = false)
360:    {
361:      if (partial_update_mode) epd2.writeImage(_buffer, 0, 0, GxEPD2_Type::WIDTH, _page_height);
362:      else epd2.writeImageForFullRefresh(_buffer, 0, 0, GxEPD2_Type::WIDTH, _page_height);
363:      epd2.refresh(partial_update_mode);
364:      if (epd2.hasFastPartialUpdate)
365:      {
366:        epd2.writeImageAgain(_buffer, 0, 0, GxEPD2_Type::WIDTH, _page_height);
367:      }
368:      if (!partial_update_mode) epd2.powerOff();
369:    }
```

Three things to note:

- `display(false)` writes both RAMs via `writeImageForFullRefresh`, `src/epd/GxEPD2_290_BS.cpp:63-67`, which issues `0x26` (previous) and `0x24` (current) with the same data. That is precisely what WeAct asks for before any partial update.
- `display()` uses `_page_height`, not `HEIGHT`, in the width and height arguments at lines 361, 362 and 366. With a page height smaller than `HEIGHT` this only writes part of the screen and you must use `firstPage()` / `nextPage()` instead.
- Line 366 fires because `hasFastPartialUpdate == true` for this panel, so a full refresh costs an extra write of both RAMs after the refresh, about 9472 bytes of SPI traffic. Harmless, just not free.

`firstPage()` / `nextPage()` in `src/GxEPD2_BW.h:422-521` is a two phase loop for this panel. Lines 496-519 show that when `hasFastPartialUpdate` is true, `nextPage()` does `epd2.refresh(false)` on the first pass, sets `_second_phase = true`, returns `true`, and then on the second pass calls `epd2.writeImageAgain(...)` and `epd2.powerOff()`. So a "full refresh" via the paged loop is two full SPI passes plus one refresh, more expensive than `display(false)` for no benefit at our frame size.

### 1.7 Power down, hibernate, and what the panel does between refreshes

`src/GxEPD2_BW.h:769-777`:

```
769:    void powerOff()
770:    {
771:      epd2.powerOff();
772:    }
773:    // turns powerOff() and sets controller to deep sleep for minimum power use, ONLY if wakeable by RST (rst >= 0)
774:    void hibernate()
775:    {
776:      epd2.hibernate();
777:    }
```

`src/epd/GxEPD2_290_BS.cpp:300-310`:

```
300: void GxEPD2_290_BS::hibernate()
301: {
302:   _PowerOff();
303:   if (_rst >= 0)
304:   {
305:     _writeCommand(0x10); // deep sleep mode
306:     _writeData(0x1);     // enter deep sleep
307:     _hibernating = true;
308:     _init_display_done = false;
309:   }
310: }
```

`0x10` with data `0x1` is Deep Sleep Mode 1 per the SSD1680 datasheet command table, and the datasheet is explicit: "After this command initiated, the chip will enter Deep Sleep Mode, BUSY pad will keep output high. Remark: To Exit Deep Sleep mode, User required to send HWRESET to the driver."

Two consequences:

- Because the panel keeps its image in the panel itself, not in RAM we hold, `hibernate()` is safe and is what we want between refreshes.
- Because the controller loses state, the next wake must send HWRESET and do a full refresh. `src/epd/GxEPD2_290_BS.cpp:356-378` `_InitDisplay()` starts with `if (_hibernating) _reset();`. We must pass `initial = true` to `init()` after a deep sleep wake.

WeAct does exactly this: every one of their update helpers ends with `0x10 0x01`. `Doc/2.9 Inch Black&Write/YRD0290BBS800F6HP-M7.c:194-205`:

```
194: void Epaper_Update_and_Deepsleep_full_update(void)
195: {
196: 	
197:    Epaper_Write_Command(0x22);
198:    Epaper_Write_Data(0xF7);
199:    Epaper_Write_Command(0x20);
200:    Epaper_READBUSY();
201: 
202:    Epaper_Write_Command(0x10);
203:    Epaper_Write_Data(0x01);
204:    delay_ms(100);
205: }
```

and `Display_image_new()` at lines 320-325 chains `Epaper_Initial()`, `Epaper_load_image_new()`, `Epaper_Update_and_Deepsleep_full_update()`. Same for the partial variant at lines 327-332.

### 1.8 What WeAct says about refresh sequencing and storing the panel

The authoritative statement is in their `main()`, `Doc/2.9 Inch Black&Write/YRD0290BBS800F6HP-M7.c:337-344`:

```
337: 	Display_black( );
338: 	Display_white( );
339: 	Display_image_new((u8*)dancika_image1);//The full-update before partial haves to send 24ram and 26 ram the same data
340: 	// if you won't execute partial update after full-update you just send the image to 24 will be OK 
341: 	Display_image_new_partial_update((u8*)dancika_image2);//just send to 24 will be ok
```

And `Epaper_load_image_new()` at lines 248-282 writes `0x24` then `0x26` with identical data, while `Epaper_load_image_new_patial()` at lines 284-304 writes only `0x24`. So: after a full refresh both RAMs must be seeded identically; after that, partial updates may write only `0x24`.

WeAct ships no explicit refresh-interval limit or lifetime guidance for this panel. `UNVERIFIED`. What is verifiable is that their driver always hibernates the panel after every single update, including partials, which is the storage advice we can act on.

The closest transferable policy is TRMNL's, from `usetrmnl/trmnl-firmware/src/display.cpp:1855-1866`:

```
1855:    if ((iUpdateCount & 7) == 0 || apiDisplayResult.response.maximum_compatibility == true) {
1856:        Log_info("%s [%d]: Forcing full refresh; desired refresh mode was: %d\r\n", __FILE__, __LINE__, iRefreshMode);
1857:        iRefreshMode = REFRESH_FULL; // force full refresh every 8 partials
1858:    }
1859:    int refresh_seconds = refreshInterval.seconds();
1860:    if (refresh_seconds >= 30*60 && iRefreshMode == REFRESH_PARTIAL) {
1861:        // For users who set updates 30 minutes or longer, use the "fast" update to prevent ghosting
1862:        Log_info("%s [%d]: Forcing fast refresh (not partial) since the TRMNL refresh_rate is set to > 30 min\n", __FILE__, __LINE__, iRefreshMode);
1863:        iRefreshMode = REFRESH_FAST;
1864:    }
```

Two rules, both empirically derived on shipping hardware: force a full refresh every 8 partial updates, and stop using partial refresh when the interval is 30 minutes or longer. GxEPD2's own README is blunter, `README.md:510`: `note that all differential refresh waveforms are a compromise (ghosting, big font use)`.

For a dashboard that updates every 15 minutes or more, our recommendation is full refresh every time. At `full_refresh_time = 4000` ms plus 100 ms power on and 150 ms power off, a full refresh costs about 4.25 s of panel time once per cycle. Partial refresh at 750 ms saves 3.3 s per cycle and buys ghosting. The saving is irrelevant next to a 15 minute sleep, so we take the clean image.

### 1.9 `init()` on ESP8266 versus ESP32

The signature is identical on both cores, `src/GxEPD2_BW.h:317-341`:

```
317:    // init method with additional parameters:
318:    // initial false for re-init after processor deep sleep wake up, if display power supply was kept
319:    // this can be used to avoid the repeated initial full refresh on displays with fast partial update
320:    // NOTE: garbage will result on fast partial update displays, if initial full update is omitted after power loss
321:    // reset_duration = 10 is default; a value of 2 may help with "clever" reset circuit of newer boards from Waveshare
322:    // pulldown_rst_mode true for alternate RST handling to avoid feeding 5V through RST pin
323:    void init(uint32_t serial_diag_bitrate, bool initial, uint16_t reset_duration = 10, bool pulldown_rst_mode = false)
...
334:    void init(uint32_t serial_diag_bitrate, bool initial, uint16_t reset_duration, bool pulldown_rst_mode, SPIClass& spi, SPISettings spi_settings)
```

What the four arguments mean, from `src/GxEPD2_EPD.cpp:44-89`:

- `serial_diag_bitrate` calls `Serial.begin()` when non zero (`src/GxEPD2_EPD.cpp:54-58`) and turns on timing printfs at lines 162-169. Pass `0` on battery. WeAct passes `115200` on all four examples, for example `EpaperModuleTest_Arduino_ESP32S3.ino:38`: `display.init(115200,true,50,false);`.
- `initial` sets both `_initial_write` and `_initial_refresh` (`src/GxEPD2_EPD.cpp:46-47`). Because we hibernate the panel we must pass `true`, otherwise `src/epd/GxEPD2_290_BS.cpp:278` `if (_initial_refresh) return refresh(false);` never fires and the first refresh would be a differential one against an empty RAM, producing garbage.
- `reset_duration` is the low pulse width on RST, in ms, used at `src/GxEPD2_EPD.cpp:130-133`. WeAct uses `50`. The default is `10`. The panel datasheet lists a 10 ms SWRESET delay at `src/epd/GxEPD2_290_BS.cpp:359` and `:361`. Use `50` to match WeAct.
- `pulldown_rst_mode` switches to the alternate RST handling at `src/GxEPD2_EPD.cpp:115-123` for boards that feed 5V through the RST pin. WeAct does not use it, and neither should we.

There is no `init()` difference between ESP8266 and ESP32. The difference is entirely in what `SPI.begin()` does on each core, because `src/GxEPD2_EPD.cpp:66` calls `_pSPIx->begin();` with no arguments.

On ESP8266, `~/.platformio/packages/framework-arduinoespressif8266/libraries/SPI/SPI.cpp:74-79` hardcodes the HSPI pins:

```
74:    case SPI_PINS_HSPI:
75:    default:
76:        pinMode(SCK, SPECIAL);  ///< GPIO14
77:        pinMode(MISO, SPECIAL); ///< GPIO12
78:        pinMode(MOSI, SPECIAL); ///< GPIO13
79:        break;
```

On ESP32-S3, `espressif/arduino-esp32 tag 3.3.9, libraries/SPI/src/SPI.cpp:100-104`:

```
100: #elif CONFIG_IDF_TARGET_ESP32S2 || CONFIG_IDF_TARGET_ESP32S3
101:     _sck = (_spi_num == FSPI) ? SCK : -1;
102:     _miso = (_spi_num == FSPI) ? MISO : -1;
103:     _mosi = (_spi_num == FSPI) ? MOSI : -1;
104:     _ss = (_spi_num == FSPI) ? SS : -1;
```

with the constants from `variants/esp32s3/pins_arduino.h:28-31`:

```
28: static const uint8_t SS = 10;
29: static const uint8_t MOSI = 11;
30: static const uint8_t MISO = 13;
31: static const uint8_t SCK = 12;
```

So on ESP32-S3 the default FSPI pins are exactly the ones already chosen for this project (SCK 12, MOSI 11, CS 10). On ESP8266 the fixed pins are SCK 14 and MOSI 13, which are D5 and D7 on a D1 mini, and CS is free because `SPIClass::begin()` does not attach a hardware SS in the HSPI case. This matches GxEPD2's own ESP8266 wiring at `examples/GxEPD2_Example/GxEPD2_display_selection_new_style.h:262`:

```
262: GxEPD2_DISPLAY_CLASS<GxEPD2_DRIVER_CLASS, MAX_HEIGHT(GxEPD2_DRIVER_CLASS)> display(GxEPD2_DRIVER_CLASS(/*CS=D8*/ EPD_CS, /*DC=D3*/ 0, /*RST=D4*/ 2, /*BUSY=D2*/ 4));
```

Do not use WeAct's ESP8266 pin map. `Example/EpaperModuleTest_Arduino_ESP8266/EpaperModuleTest_Arduino_ESP8266.ino:10-14` puts BUSY on GPIO16:

```
10: // ESP8266 CS(SS)=15,SCL(SCK)=14,SDA(MOSI)=13,BUSY=16,RES(RST)=5,DC=4
11: #define CS_PIN (15)
12: #define BUSY_PIN (16)
13: #define RES_PIN (5)
14: #define DC_PIN (4)
```

GPIO16 is the only pin we need free for the deep-sleep wake wiring, so we use GxEPD2's map instead: CS D8 (GPIO15), DC D3 (GPIO0), RST D4 (GPIO2), BUSY D2 (GPIO4).

One hardware note for that map: DC lands on GPIO0, which is an ESP8266 boot-mode strapping pin, and CS lands on GPIO15, which GxEPD2 says needs a pull-down. `README.md:16`: `use 3k3 pull-down on SS for ESP8266 for boards with level converters`.

### 1.10 Recommended panel code for both cores

```cpp
#include <GxEPD2_BW.h>

static GxEPD2_BW<GxEPD2_290_BS, GxEPD2_290_BS::HEIGHT> display(
    GxEPD2_290_BS(/*CS=*/ CS_PIN, /*DC=*/ DC_PIN, /*RES=*/ RST_PIN, /*BUSY=*/ BUSY_PIN));

// panel order frame: 128 px wide, 296 rows, 16 bytes per row, 1 = white
static uint8_t frame[GxEPD2_290_BS::WIDTH / 8 * GxEPD2_290_BS::HEIGHT]; // 4736 bytes

void panel_draw()
{
  display.init(0, /*initial=*/ true, /*reset_duration=*/ 50, /*pulldown_rst_mode=*/ false);
  memcpy(frame, rx_buffer, sizeof(frame));
  display.drawImage(frame, 0, 0, GxEPD2_290_BS::WIDTH, GxEPD2_290_BS::HEIGHT,
                    /*invert=*/ false, /*mirror_y=*/ false, /*pgm=*/ false);
  display.hibernate();
}
```

---

## 2. WiFiManager (tzapu)

### 2.1 Source level compatibility with both cores

WiFiManager master is version `2.0.17` and declares both platforms, `WiFiManager.h` and `library.json`:

```
"platforms": 
[
    "espressif8266",
    "espressif32"
]
```

Core 3.x support is explicit, `WiFiManager.h:733-765`:

```
733:    #ifdef ESP32
734: 
735:    // check for arduino or system event system, handle esp32 arduino v2 and IDF
736:    #if defined(ESP_ARDUINO_VERSION) && defined(ESP_ARDUINO_VERSION_VAL)
737: 
738:        #define WM_ARDUINOVERCHECK ESP_ARDUINO_VERSION >= ESP_ARDUINO_VERSION_VAL(2, 0, 0)
739:        #define WM_ARDUINOVERCHECK_204 ESP_ARDUINO_VERSION <= ESP_ARDUINO_VERSION_VAL(2, 0, 5)
740: 
741:        #ifdef WM_ARDUINOVERCHECK
742:            #define WM_ARDUINOEVENTS
743:        #else
744:            #define WM_NOSOFTAPSSID
745:            #define WM_NOCOUNTRY
746:        #endif
```

Core `3.3.9` satisfies `>= 2.0.0` (verified: `cores/esp32/esp_arduino_version.h` defines `ESP_ARDUINO_VERSION_MAJOR 3`, `MINOR 3`, `PATCH 9`), so `WM_ARDUINOEVENTS` is defined and the code takes the `arduino_event_info_t` callback path at `WiFiManager.h:762`. The legacy `system_event_info_t` branch is not compiled. Note the consequence of `WM_ARDUINOVERCHECK_204`: on 3.3.9 it is false, so `WM_DISCONWORKAROUND` is not defined.

On ESP8266, `WiFiManager.h:19-21` includes `core_version.h`, and the calls it makes are all present in core 3.1.2. `WiFi.persistent(bool)` is `ESP8266WiFiGeneric.h:130`, `WiFi.hostname()` resolves, `WiFi.softAP(...)` at `WiFiManager.cpp:510-523`, `WiFi.disconnect(true,true)` at `:3769` matches `ESP8266WiFiSTA.h:53`, and `WiFi.setAutoReconnect` at `:3895` matches `ESP8266WiFiSTA.h:60`.

Independent confirmation that `2.0.17` runs on ESP8266 core 3.1.2, from issue tzapu/WiFiManager#1718, maintainer reply dated 2024-03-10:

```
*wm:[2] v2.0.17  D:4
*wm:[2] [SYS] getCoreVersion():          3.1.2
*wm:[2] [SYS] getFreeHeap():             47520
```

### 2.2 The one real core 3 hazard

Issue tzapu/WiFiManager#1797, "updating ESP32 arduino core to 3.1.0 seems to break wm.startConfigPortal()", reported 2025-02-01 and still open. Reporter used an ESP32-S3-WROOM-1-N8:

```
If I call wm.startConfigPortal(ssid, pass) with arduino-esp32 3.0.7 or earlier it creates the portal.
If I call it with arduino-esp32 3.1.0 or later installed it causes a "Guru Meditation Error: Core 1 panic'ed."
```

Resolved in-thread on 2025-02-09 by removing `WiFi.mode(WIFI_STA)` before `startConfigPortal()`:

```
Seems that with core 3.1.0 and higher this line shouldn't be called.
...
Ah good point, could be a race condition
```

The mode-switch race is visible in WiFiManager's own source: `WiFiManager.cpp:291-298` disables STA before doing anything else, and on core 3.x the `esp_wifi_stop` plus mode set path is where the race bites. The rule for us: let WiFiManager own the WiFi mode entirely and never call `WiFi.mode()`, `WiFi.begin()` or `WiFi.disconnect()` around `autoConnect()` or `startConfigPortal()`.

### 2.3 Memory footprint on ESP8266

The one hard datapoint I found is the maintainer's `getFreeHeap(): 47520` in issue #1718 above, with WiFiManager loaded on core 3.1.2. A second report in the same issue shows `Free heap 42448 bytes available` on an ESP8266 with a 344032 byte sketch, which is the realistic floor for a minimal sketch.

Against that budget our own needs are:

- 4736 bytes for the panel frame buffer.
- The HTTP response body, if we stream it, is the same 4736 bytes read straight into the frame buffer, so it costs nothing extra.
- The JSON response is small. Our JSON lives on the stack and dies after parsing.

WiFiManager itself is the item to watch, because `WiFiManager.cpp` is 4054 lines and renders a full HTML portal with an SSID scan result list. `WiFiManager.h:200-202` has `WIFI_MANAGER_MAX_PARAMS` defaulting to 5, and `WiFiManager.h:665-668` shows `NO_EXTRA_4K_HEAP` gates WPS:

```
665: #ifdef NO_EXTRA_4K_HEAP
666:     boolean       _tryWPS                 = false; // try WPS on save failure, unsupported
667:     void          startWPS();
668: #endif
```

If the heap gets tight, define `NO_EXTRA_4K_HEAP`.

Related ESP8266 memory issues in the tracker: #1718 (Exception 3 opening the portal page on 2.0.17, not reproducible by the maintainer), #1663 (`autoConnect` consuming cumulative memory), #701 (crash loading the portal page), #1787 (13 custom fields renders 4 out of 10 times).

### 2.4 Working `lib_deps`

Registry pinned versions, both platforms identical:

```ini
lib_deps =
    ZinggJM/GxEPD2@1.6.9
    adafruit/Adafruit GFX Library@1.12.6
    bblanchon/ArduinoJson@7.4.2
    tzapu/WiFiManager@2.0.17
```

GxEPD2 pulls in Adafruit GFX automatically per the registry `top_dependencies` (`{"name": "Adafruit GFX Library"}`), but listing it explicitly pins the version, which is worth doing since we depend on its behaviour too.

If we want a WiFiManager build newer than the registry release, master HEAD is `4131fe617d01d746677e8b909379597162c2ca58` and the library can be pinned as `https://github.com/tzapu/WiFiManager.git#4131fe617d01d746677e8b909379597162c2ca58`. The README offers both forms at `README.md:176-187`. Prefer the registry release unless we hit a specific bug.

### 2.5 Minimal captive portal alternative

If WiFiManager turns out to be a problem on ESP8266, we do not need it. Both cores ship the two libraries a captive portal needs, in core, with no `lib_deps` entry:

- `~/.platformio/packages/framework-arduinoespressif8266/libraries/DNSServer/src/DNSServer.h` (454 line `.cpp`) with `bool start(const uint16_t &port, const String &domainName, const IPAddress &resolvedIP, const IPAddress &dns = (uint32_t)0);` at line 101, `void processNextRequest();` at line 94, `void setTTL(const uint32_t &ttl);` at line 99.
- `~/.platformio/packages/framework-arduinoespressif8266/libraries/ESP8266WebServer/src/ESP8266WebServer.h` with `void begin();` at line 107 and `void on(const Uri &uri, THandlerFunction handler);` at line 120.
- On ESP32-S3 the same two exist as `libraries/DNSServer/` and `libraries/WebServer/` in the core, and `WiFiManager.h:92-100` shows that on ESP32 the WebServer type is aliased to `ESP8266WebServer` so the same handler code compiles on both cores.

A portal that scans, shows a form, saves SSID and password, and reboots is roughly 130 to 180 lines: softAP start, `DNSServer::start` and a `processNextRequest()` loop, one `WebServer` GET handler emitting a small HTML form, one POST handler reading `server.arg("ssid")` and `server.arg("pass")`, a `WiFi.begin()` retry loop, then save to `LittleFS` or `Preferences` and `ESP.restart()`. Skipping the scan UI and taking credentials from a QR code or serial menu cuts that to about 60 lines.

My preference is still WiFiManager for the ESP32-S3 and the hand-rolled portal for ESP8266 if the heap proves tight, since the ESP8266 heap is the only place this becomes a real constraint.

---

## 3. ESP8266 deep sleep

### 3.1 GPIO16 to RST wiring

Standard ESP8266 deep-sleep wiring: pull GPIO16 (D0 on a D1 mini, `variants/d1_mini/pins_arduino.h:38` `static const uint8_t D0 = 16;`) up to 3V3 and connect it to the RST pin. On wake from deep sleep the chip pulls GPIO16 low, which resets the chip and restarts `setup()` from the top.

`UNVERIFIED` from source. I could not find this documented in the core source I have. `ESP.h` and `ESP.cpp` describe the sleep API but not the wiring. The Espressif Arduino documentation site no longer serves the 3.1.2 API pages, `https://docs.espressif.com/projects/arduino-esp8266/en/latest/api/sleep.html` returns 404, and the ESP8266EX datasheet PDF is behind a redirect that serves HTML. I am confident in this wiring from general knowledge but I did not verify it in a source document, so treat it as such.

The practical consequence for pin choice is the one already noted: we cannot use GPIO16 for BUSY, which rules out WeAct's ESP8266 example pinout.

### 3.2 `ESP.deepSleep` signature, maximum duration, and RF modes

`~/.platformio/packages/framework-arduinoespressif8266/cores/esp8266/ESP.h:53-68`:

```
53: enum RFMode {
54:     RF_DEFAULT = 0, // RF_CAL or not after deep-sleep wake up, depends on init data byte 108.
55:     RF_CAL = 1,      // RF_CAL after deep-sleep wake up, there will be large current.
56:     RF_NO_CAL = 2,   // no RF_CAL after deep-sleep wake up, there will only be small current.
57:     RF_DISABLED = 4 // disable RF after deep-sleep wake up, just like modem sleep, there will be the smallest current.
58: };
...
65: #define WAKE_RF_DEFAULT  RF_DEFAULT
66: #define WAKE_RFCAL       RF_CAL
67: #define WAKE_NO_RFCAL    RF_NO_CAL
68: #define WAKE_RF_DISABLED RF_DISABLED
```

`ESP.h:97-99`:

```
97:        static void deepSleep(uint64_t time_us, RFMode mode = RF_DEFAULT);
98:        static void deepSleepInstant(uint64_t time_us, RFMode mode = RF_DEFAULT);
99:        static uint64_t deepSleepMax();
```

`ESP.cpp:118-139`:

```
118: void EspClass::deepSleep(uint64_t time_us, WakeMode mode)
119: {
120:     system_deep_sleep_set_option(static_cast<int>(mode));
121:     system_deep_sleep(time_us);
122:     esp_suspend();
123: }
...
132: //this calculation was taken verbatim from the SDK api reference for SDK 2.1.0.
133: //Note: system_rtc_clock_cali_proc() returns a uint32_t, even though system_deep_sleep() takes a uint64_t.
134: uint64_t EspClass::deepSleepMax()
135: {
136:   //cali*(2^31-1)/(2^12)
137:   return (uint64_t)system_rtc_clock_cali_proc()*(0x80000000-1)/(0x1000);
138: 
139: }
```

The formula is verified from source. The commonly reported result is about 4.29e9 microseconds, roughly 71.6 minutes, which corresponds to a `system_rtc_clock_cali_proc()` value near 8192. `UNVERIFIED` numerically, because I cannot read `system_rtc_clock_cali_proc()` without hardware. The important practical point: our interval is 15 minutes or more, so a single `ESP.deepSleep()` covers it comfortably and we do not need chained wakes. The "about 3.5 hours" figure in `docs/research/mcu-hardware.md` is wrong and should be corrected to roughly 71 minutes.

Use `WAKE_RF_DISABLED` as the mode, and read `ESP.deepSleepMax()` at runtime and clamp, rather than hardcoding a literal.

### 3.3 RTC user memory

`ESP.h:101-102`:

```
101:        static bool rtcUserMemoryRead(uint32_t offset, uint32_t *data, size_t size);
102:        static bool rtcUserMemoryWrite(uint32_t offset, uint32_t *data, size_t size);
```

The layout is documented in full at `ESP.cpp:141-191`:

```
141: /*
142: Layout of RTC Memory is as follows:
143: Ref: Espressif doc 2C-ESP8266_Non_OS_SDK_API_Reference, section 3.3.23 (system_rtc_mem_write)
144: 
145: |<------system data (256 bytes)------->|<-----------------user data (512 bytes)--------------->|
...
154: The system data section can't be used by the user, so:
155: des_addr must be >=64 (i.e.: 256/4) and <192 (i.e.: 768/4)
...
159: For the method interface:
160: offset is the user block number (block size is 4 bytes) must be >= 0 and <128
161: data is a pointer to data, 4-byte aligned
162: size is number of bytes in the block pointed to by data
...
166: Note: If the Updater class is in play, e.g.: the application uses OTA, the eboot
167: command will be stored into the first 128 bytes of user data, then it will be
168: retrieved by eboot on boot. That means that user data present there will be lost.
```

And the implementation, `ESP.cpp:175-191`:

```
175: bool EspClass::rtcUserMemoryRead(uint32_t offset, uint32_t *data, size_t size)
176: {
177:     if (offset * 4 + size > 512 || size == 0) {
178:         return false;
179:     } else {
180:         return system_rtc_mem_read(64 + offset, data, size);
181:     }
182: }
183: 
184: bool EspClass::rtcUserMemoryWrite(uint32_t offset, uint32_t *data, size_t size)
185: {
186:     if (offset * 4 + size > 512 || size == 0) {
187:         return false;
188:     } else {
189:         return system_rtc_mem_write(64 + offset, data, size);
190:     }
191: }
```

So the semantics are:

- `offset` is a 4-byte block index, valid range 0 to 127, and the wrapper adds the SDK base of 64 for us.
- `data` must be 4-byte aligned, so declare it as `uint32_t`.
- 512 bytes total of user space.
- There is no CRC. `system_rtc_mem_read` and `system_rtc_mem_write` do raw memory copies with no integrity check, and the Arduino wrapper adds none. We must supply our own validity marker, for example a magic word plus a version field plus a CRC32 of the payload.
- **Do not use blocks 0 to 31 if we ever add OTA.** Line 166-172 says the eboot command lives in the first 128 bytes of user data, which is blocks 0 through 31. Start at block 32.

Recommended layout, well inside budget and clear of the eboot region:

```cpp
// blocks 32..35, 16 bytes. Skips 0..31 because OTA eboot owns the first 128 bytes.
struct RtcState {
  uint32_t magic;      // 'EDSP' so we can tell a cold boot from a sleep wake
  uint32_t hash;       // CRC32 of the frame we last drew
  uint32_t lastFetch;  // RTC slow-clock ticks at last successful fetch
  uint32_t fails;      // consecutive fetch failures, for backoff
};
static RtcState rtc;   // must be 4-byte aligned, which a uint32_t struct is
```

`UNVERIFIED` beyond this point: whether `magic` survives a power cycle on the D1 mini. RTC memory is retained across resets but there are reports of it being cleared by certain flashing flows. Treat a missing magic as "draw unconditionally", which is the safe branch anyway.

### 3.4 Fastest WiFi reconnect

Three verified levers.

**Pass channel and BSSID.** `ESP8266WiFiSTA.h:40`:

```
40:    wl_status_t begin(const char* ssid, const char *passphrase = NULL, int32_t channel = 0, const uint8_t* bssid = NULL, bool connect = true);
```

`ESP8266WiFiSTA.cpp:173-181` stores them in the station config:

```
173:    conf.channel = channel;
174:    conf.all_channel_scan = true;
...
177:    if(bssid) {
178:        conf.bssid_set = 1;
179:        memcpy((void *) &conf.bssid[0], (void *) bssid, 6);
180:    } else {
181:        conf.bssid_set = 0;
182:    }
```

and `ESP8266WiFiSTA.cpp:213-215` hops to the channel immediately:

```
213:    if(channel > 0 && channel <= 13) {
214:        wifi_set_channel(channel);
215:    }
```

**Caveat, and it is a real one.** Line 174 sets `conf.all_channel_scan = true` unconditionally. The SDK will still scan all channels even when we pin the channel, because WiFiManager-free code paths rely on that. So pinning the channel saves the post-association re-tune but does not eliminate the scan. The BSSID pin does eliminate the ambiguity of picking between two APs with the same SSID, which on a dense 2.4 GHz network is often the bigger win.

**Avoid flash writes on every connect.** With `WiFi.persistent(false)`, `ESP8266WiFiSTA.cpp:185-201` uses the "current" setter, which touches RAM only:

```
185:    struct station_config conf_compare;
186:    if(WiFi._persistent){
187:        wifi_station_get_config_default(&conf_compare);
188:    }
189:    else {
190:        wifi_station_get_config(&conf_compare);
191:    }
192: 
193:    if(sta_config_equal(conf_compare, conf)) {
194:        DEBUGV("sta config unchanged");
195:    }
196:    else {
197:        ETS_UART_INTR_DISABLE();
198: 
199:        if(WiFi._persistent) {
200:            wifi_station_set_config(&conf);
201:        } else {
202:            wifi_station_set_config_current(&conf);
203:        }
204: 
205:        ETS_UART_INTR_ENABLE();
206:    }
```

and if the config is unchanged, no write happens at all. `WiFi.persistent` is declared at `ESP8266WiFiGeneric.h:130`: `static void persistent(bool persistent);`. It does not survive a reset, so set it before `WiFi.begin()` on every boot. Note that WiFiManager also touches this: `WiFiManager.cpp:1112-1114` deliberately toggles persistence around its own `WiFi.begin()`.

**Disable modem sleep during the burst.** `ESP8266WiFiGeneric.h:92-102`:

```
92:        bool setSleep(bool enable)
93:        {
94:            if (enable)
95:            {
96:                return setSleepMode(WIFI_MODEM_SLEEP);
97:            }
98:            else
99:            {
100:                return setSleepMode(WIFI_NONE_SLEEP);
101:            }
102:        }
```

Call `WiFi.setSleep(false)` before `begin()` and `WiFi.setSleep(true)` right before deep sleep, so the radio is asleep for the whole sleep period and maximally awake during the fetch. The available levels are `ESP8266WiFiType.h:46-48`: `WIFI_NONE_SLEEP = 0`, `WIFI_LIGHT_SLEEP = 1`, `WIFI_MODEM_SLEEP = 2`.

**Static IP.** `ESP8266WiFiSTA.h:45-48`:

```
45:    //The argument order for ESP is not the same as for Arduino. However, there is compatibility code under the hood
46:    //to detect Arduino arg order, and handle it correctly. Be aware that the Arduino default value handling doesn't
47:    //work here (see Arduino docs for gway/subnet defaults). In other words: at least 3 args must always be given.
48:    bool config(IPAddress local_ip, IPAddress gateway, IPAddress subnet, IPAddress dns1 = (uint32_t)0x00000000, IPAddress dns2 = (uint32_t)0x00000000);
```

Static IP saves a DHCP round trip, typically a few hundred milliseconds. Given the core's own warning about argument order, pass all five arguments explicitly, and only bother if our router's DHCP reservation works.

### 3.5 Awake time and current

`UNVERIFIED`. I have no hardware and no ESP8266EX datasheet text, so I will not quote a current figure.

The components I can bound from verified source are the panel, from `src/epd/GxEPD2_290_BS.h:31-34`: 100 ms power on, 4000 ms full refresh, 150 ms power off, so about 4.25 s of panel time per cycle. WiFi association plus one HTTP GET on a LAN is on the order of 1 to 2 s from experience, also unverified. That puts a cycle at roughly 6 to 7 s awake for our target interval of 15 minutes, which is a 0.7% duty cycle. Measure it: print `millis()` at wake and again just before `ESP.deepSleep()`, and read the actual value off the device.

---

## 4. ESP32-S3

### 4.1 Deep sleep with timer wake, and `RTC_DATA_ATTR`

`espressif/arduino-esp32 tag 3.3.9, cores/esp32/Esp.h:89` declares `void deepSleep(uint64_t time_us);` and `cores/esp32/Esp.cpp:152-154` is:

```
152: void EspClass::deepSleep(uint64_t time_us) {
153:   esp_deep_sleep(time_us);
154: }
```

There is no RF mode parameter on ESP32. `esp_deep_sleep` is `void esp_deep_sleep(uint64_t time_in_us) __attribute__((__noreturn__));` at `framework-espidf/components/esp_hw_support/include/esp_sleep.h:674`, and the header documents at lines 666-667 that it is "equivalent to a call to `esp_sleep_enable_timer_wakeup` followed by a call to `esp_deep_sleep_start`". `esp_sleep_enable_timer_wakeup(uint64_t time_in_us)` is at line 192 and `esp_deep_sleep_start(void)` at line 622.

Because `esp_deep_sleep` is noreturn, code after `ESP.deepSleep(us)` is dead and the compiler will not warn. Fine.

`RTC_DATA_ATTR` comes from `framework-espidf/components/esp_common/include/esp_attr.h:93`:

```
93: #define RTC_DATA_ATTR _SECTION_ATTR_IMPL(".rtc.data", __COUNTER__)
```

and line 118 shows it expands to nothing when RTC retention is disabled in the build. It is a linker section attribute, so it survives deep sleep and chip reset but not power loss. TRMNL uses it exactly this way, `usetrmnl/trmnl-firmware/include/globals.h`:

```
extern RTC_DATA_ATTR bool bCanDoPartial; // RTC
```

So the ESP32-S3 counterpart to the ESP8266 RTC user memory is a plain `static RTC_DATA_ATTR struct`, with no block arithmetic and no 512 byte ceiling to reason about. Same advice about a magic word applies.

Unlike ESP8266 there is no 71 minute ceiling. `esp_sleep_enable_timer_wakeup` at `esp_sleep.h:184-186` says the valid range depends on the timer bit width and slow clock, and rejects out-of-range values with `ESP_ERR_INVALID_ARG`. Check the return value. 24 hours in microseconds is 8.64e13, which fits in `uint64_t` and is in range for a 64-bit RTC timer.

### 4.2 What core 3.x breaks in old examples

The official migration guide is `docs/en/migration_guides/2.x_to_3.0.rst` in the core, and line 10 is the blunt version:

```
10: All the examples on the version 3.0.0 were updated to be compatible with the new API. The old examples from the versions below 3.0.0 will be not compatible with the version 3.0.0 or newer releases.
```

Items that matter for us, all from that file:

- Line 19: version 3.0 is based on ESP-IDF 5.1. Our platform pins IDF 5.5.4 (`platform.json` `framework-espidf` package URL `pioarduino/esp-idf ... v5.5.4`).
- Lines 35-37: `analogSetClockDiv`, `adcAttachPin` and `analogSetVRefPin` were removed. We do not use them.
- Line 24, build flags: "If your project uses extra flags in the compilation process, it will now overwrite some required default flags ... make sure to have the `-MMD -c` flags in your C and C++ extra flags." Relevant if we add `build_flags`.
- Lines 206-214: default UART pins changed for some SoCs, and specifically "ESP32-S2's UART1 RX and TX pins are now GPIO4 and GPIO5". ESP32-S3 is not listed. Separately, `variants/esp32s3/pins_arduino.h:22-23` sets `TX 43` and `RX 44`.
- Lines 226-228, WiFi behavioural changes: `WiFiClient` and `WiFiUDP` `flush()` no longer clears the receive buffer, and a new `clear()` does; `WiFiServer::available()` is deprecated in favour of `accept()`; `WiFiServer` write methods and `stopAll()` were removed. We do not use any of these.
- Line 206 to 214 also note `setPins()` and `begin(baud, rx, tx)` semantics changed. We use `Serial.begin(115200)` only.

The migration guide does not mention `analogReadMilliVolts`, `esp_deep_sleep`, `RTC_DATA_ATTR` or `gpio_hold_en` changing, and I verified all four are present and unchanged in the 3.3.9 tree. Our sleep and ADC plan is safe on core 3.

### 4.3 GPIO hold during deep sleep

From `framework-espidf/components/esp_driver_gpio/include/driver/gpio.h:388-411`:

```
388:  * This function works in both input and output modes, and only applicable to output-capable GPIOs.
...
397:  * 1. USB pads cannot hold at low level after waking up from Deep-sleep. The USB related registers are reset, so the USB pull-up is back.
...
401:  * 3. For ESP32/S2/C3/S3/C2, this function cannot be used to hold the state of a digital GPIO during Deep-sleep.
402:  * Even if this function is enabled, the digital GPIO will be reset to its default state when the chip wakes up from
403:  * Deep-sleep. If you want to hold the state of a digital GPIO during Deep-sleep, please call `gpio_deep_sleep_hold_en`.
...
411: esp_err_t gpio_hold_en(gpio_num_t gpio_num);
```

That is the decisive line. On ESP32-S3, `gpio_hold_en()` alone does **not** hold a pin through deep sleep. We need `gpio_deep_sleep_hold_en()`, declared at `gpio.h:450` inside `#if !SOC_GPIO_SUPPORT_HOLD_SINGLE_IO_IN_DSLP`:

```
450: void gpio_deep_sleep_hold_en(void);
```

`SOC_GPIO_SUPPORT_HOLD_SINGLE_IO_IN_DSLP` is defined only for esp32c5 and esp32h21 (`components/soc/esp32c5/include/soc/soc_caps.h:240`, `components/soc/esp32h21/include/soc/soc_caps.h:223`), so on ESP32-S3 the macro is undefined and `gpio_deep_sleep_hold_en()` is available. The disable counterpart is `gpio_deep_sleep_hold_dis()` at line 455.

Do we actually need it? The panel is in its own deep sleep after `display.hibernate()`, driven by `0x10 0x01`, and its own `BUSY` is high. Its RST, DC and CS lines are driven by the MCU and float during MCU sleep, which could in principle let the controller misinterpret a line as a clock edge. The cheap and sufficient fix is to drive CS high and RST high before sleeping, which we already do at the end of `GxEPD2_EPD::init()` (`src/GxEPD2_EPD.cpp:67-72`) and which `powerOff()` leaves alone. `gpio_deep_sleep_hold_en()` is the belt-and-braces version. I would hold CS high and RST high across sleep, skip holding DC and BUSY (BUSY is an input), and keep the code path simple.

### 4.4 Battery ADC

`espressif/arduino-esp32 tag 3.3.9, cores/esp32/esp32-hal-adc.h:47`:

```
47: uint32_t analogReadMilliVolts(uint8_t pin);
```

Implementation at `cores/esp32/esp32-hal-adc.c:320-372`. It maps the pin through `adc_oneshot_io_to_channel` at line 326, creates a calibration handle on first use at lines 340-364, and returns `adc_oneshot_get_calibrated_result` at line 366. Attenuation defaults are set elsewhere; the enum at `esp32-hal-adc.h:31-37` runs `ADC_0db` to `ADC_11db` with `ADC_ATTENDB_MAX` last. Use `analogSetPinAttenuation(pin, ADC_ATTENDB_MAX)` for a battery divider.

Two core 3 traps. First, the C++ wrapper `analogReadMilliVolts(pin)` shadows the C symbol of the same name, `cores/esp32/io_pin_remap.h:31`: `#define analogReadMilliVolts(pin) analogReadMilliVolts(digitalPinToGPIONumber(pin))`. That is harmless but do not be surprised by the macro. Second and important, pin choice matters: GPIO1 to GPIO10 are ADC1 channels and GPIO11 to GPIO20 are ADC2 (`variants/esp32s3/pins_arduino.h:33-52`, `A0 = 1` through `A19 = 20`). ADC2 is unavailable while WiFi is running. Since we read the battery after the WiFi fetch and before sleep, it is technically fine either way, but ADC1 is the correct choice. Use a divider on GPIO1 to GPIO10, never GPIO11 to GPIO20.

If the board is USB powered, skip the measurement entirely.

### 4.5 Default FSPI pins and reserved pins on ESP32-S3

**The proposed default SPI pins are valid.** Verified against the ESP32-S3 Series Datasheet v2.2, section "2.3.4 Restrictions for GPIOs" and Table 7-1 Consolidated Pin Overview (I downloaded the datasheet PDF and extracted the text; the pin table begins at character offset 136081 of the extracted text).

| Our pin | Function | Datasheet verdict |
| --- | --- | --- |
| SCK 12 | FSPI FSPICLK via SPI2 | Default FSPI pin, `spi_pins.h` `SPI2_IOMUX_PIN_NUM_CLK 12`. Available. |
| MOSI 11 | FSPID | Default FSPI pin, `SPI2_IOMUX_PIN_NUM_MOSI 11`. Available. |
| CS 10 | FSPICS0 | Default FSPI CS, `SPI2_IOMUX_PIN_NUM_CS 10`. Available. |
| DC 9 | plain IO | `pins_arduino.h:37` aliases `SCL = 9`, but that is only a software name. Not strapping. Available. |
| RST 8 | plain IO | `pins_arduino.h:36` aliases `SDA = 8`. Not strapping. Available. |
| BUSY 7 | ADC1_CH5, plain IO | Not strapping. Available. |

The default FSPI routing for ESP32-S3, `framework-espidf/components/soc/esp32s3/include/soc/spi_pins.h:28-33`:

```
28: #define SPI2_FUNC_NUM               4
29: #define SPI2_IOMUX_PIN_NUM_HD       9
30: #define SPI2_IOMUX_PIN_NUM_CS       10
31: #define SPI2_IOMUX_PIN_NUM_MOSI     11
32: #define SPI2_IOMUX_PIN_NUM_CLK      12
33: #define SPI2_IOMUX_PIN_NUM_MISO     13
34: #define SPI2_IOMUX_PIN_NUM_WP       14
```

This exactly matches `variants/esp32s3/pins_arduino.h:28-31`, which is what `SPI.begin()` will use. Since GxEPD2 calls `SPI.begin()` with no arguments (`src/GxEPD2_EPD.cpp:66`), we get the right pins for free and do not need the `SPIClass&` overload at `src/GxEPD2_BW.h:334`.

**Strapping pins.** ESP32-S3 datasheet v2.2, Table 3-1 "Default Configuration of Strapping Pins", verified verbatim from the extracted text:

```
Strapping Pin | Default Configuration | Bit Value
GPIO0         | Weak pull-up          | 1
GPIO3         | Floating              | -
GPIO45        | Weak pull-down        | 0
GPIO46        | Weak pull-down        | 0
```

And section 3: "Chip boot mode - Strapping pin: GPIO0 and GPIO46", "VDD_SPI voltage - Strapping pin: GPIO45", "JTAG signal source - Strapping pin: GPIO3". None of 7, 8, 9, 10, 11, 12 is a strapping pin.

**Reserved pins to avoid.**

- GPIO19 and GPIO20 are the USB pads. Datasheet Table 2-8, verified: `25 | RTC_GPIO19 | USB_D- | ADC2_CH8` and `26 | RTC_GPIO20 | USB_D+ | ADC2_CH9`. Matches `framework-espidf/components/soc/esp32s3/include/soc/usb_pins.h:24-25`: `USBPHY_DP_NUM 20` and `USBPHY_DM_NUM 19`. Note also `gpio.h:397`: "USB pads cannot hold at low level after waking up from Deep-sleep."
- GPIO33 to GPIO37 are consumed by octal flash and octal PSRAM. Datasheet section "2-14 Pin Mapping Between Chip or PSRAM", verified verbatim: rows `38 GPIO33 DQ4`, `39 GPIO34 DQ5`, `40 GPIO35 DQ6`, `41 GPIO36 DQ7`, `42 GPIO37 DQS/DM`, and the accompanying table note `1 CS0 is for in-package flash` and `2 CS1 is for in-package PSRAM`. So on an N8R8 module (octal PSRAM), GPIO33, 34, 35, 36 and 37 are all spoken for. GPIO35, 36 and 37 specifically, which is the set named in the brief.
- GPIO26 to GPIO32 are not general GPIOs on ESP32-S3 at all. Table 7-1 lists pins 22 to 32 as `SPICS1`, `VDD_SPI`, `SPIHD`, `SPIWP`, `SPICS0`, `SPICLK`, `SPIQ`, `SPID`, `SPICLK_N`, `SPICLK_P`, not `GPIO26` through `GPIO32`. The MSPI block in `spi_pins.h:13-23` confirms: `MSPI_IOMUX_PIN_NUM_CS1 26` up to `MSPI_IOMUX_PIN_NUM_DQS 37`.
- GPIO48 is the addressable RGB LED on the generic S3 variant, `variants/esp32s3/pins_arduino.h:14`: `#define PIN_RGB_LED 48`. Harmless if unused, but do not wire the panel there.
- GPIO43 and GPIO44 are the default UART0 TX and RX (`pins_arduino.h:22-23`). We keep serial debug on them, so leave them alone.

**Board choice caveat.** The register table we verified is chip level. The specific module we have is `UNVERIFIED`. On an N8R8 board GPIO33 to GPIO37 are unusable; on an N8R2 or N4 board they may be fine. Declare panel pins in one header guarded by a per-board `#define` so swapping boards does not mean editing draw code.

---

## 5. HTTP client and JSON

### 5.1 Streaming a 4736 byte body on both cores

The API is the same shape on both. ESP8266, `~/.platformio/packages/framework-arduinoespressif8266/libraries/ESP8266HTTPClient/src/ESP8266HTTPClient.h`:

```
152: class HTTPClient
161: bool begin(WiFiClient &client, const String& url);
162: bool begin(WiFiClient &client, const String& host, uint16_t port, const String& uri = "/", bool https = false);
165: bool begin(String url)  __attribute__ ((error("obsolete API, use ::begin(WiFiClient, url)")));
175: void setReuse(bool reuse); /// keep-alive
205: void collectHeaders(const char* headerKeys[], const size_t headerKeysCount);
216: WiFiClient& getStream(void);
217: WiFiClient* getStreamPtr(void);
```

ESP32-S3, `espressif/arduino-esp32 tag 3.3.9, libraries/HTTPClient/src/HTTPClient.h`:

```
173: class HTTPClient {
182: bool begin(NetworkClient &client, String url);
183: bool begin(NetworkClient &client, String host, uint16_t port, String uri = "/", bool https = false);
210: void setReuse(bool reuse);  /// keep-alive
242: void collectHeaders(const char *headerKeys[], const size_t headerKeysCount);
252: NetworkClient &getStream(void);
253: NetworkClient *getStreamPtr(void);
```

Both `getStream()` implementations return a reference to a static empty object when not connected, so a failed `GET()` cannot dereference null. ESP8266 `ESP8266HTTPClient.cpp:605-614`, ESP32-S3 `HTTPClient.cpp:836-844`. Both are safe, both will silently give you nothing useful, so check `httpCode > 0` first.

The important core 3 difference: the client type differs. ESP8266 needs `WiFiClient`, ESP32 needs `NetworkClient`. A `#if defined(ESP32)` typedef in our code handles it, and WiFiManager does the same trick by aliasing the web server at `WiFiManager.h:520-524`.

The reference streaming pattern, from the ESP8266 core's own example `libraries/ESP8266HTTPClient/examples/StreamHttpClient/StreamHttpClient.ino`:

```cpp
WiFiClient client;
HTTPClient http;  // must be declared after WiFiClient for correct destruction order,
                  // because used by http.begin(client,...)
http.begin(client, "http://192.168.1.10/api/display");
int httpCode = http.GET();
if (httpCode == HTTP_CODE_OK) {
  int len = http.getSize();
  uint8_t buff[128] = { 0 };
  WiFiClient* stream = &client;
  while (http.connected() && (len > 0 || len == -1)) {
    int c = stream->readBytes(buff, std::min((size_t)len, sizeof(buff)));
    if (!c) { /* read timeout */ }
    if (len > 0) { len -= c; }
  }
}
http.end();
```

Two things to lift from that. The declaration order comment matters, `HTTPClient` must be constructed after the client so it is destroyed first. And `len == -1` means the server sent no `Content-Length`, so the loop must not assume a length. Our server should always send `Content-Length: 4736`, but the loop should handle `-1` anyway.

We should stream directly into the panel frame buffer rather than into an intermediate `buff`, which removes the copy and the 128 byte scratch:

```cpp
uint32_t got = 0;
while (http.connected() && got < sizeof(frame)) {
  int c = stream->readBytes(frame + got, sizeof(frame) - got);
  if (c <= 0) break;
  got += c;
}
if (got != sizeof(frame)) { /* abort, do not draw a partial frame */ }
```

Note `writeToStreamDataBlock` on ESP32 mallocs a buffer (`HTTPClient.cpp:1303-1314`), and `ESP8266HTTPClient.cpp:635` delegates to `writeToPrint`. For a 4736 byte body both are fine, but hand-rolled streaming into our own buffer is leaner and works identically on both cores.

### 5.2 Header collection

`collectHeaders(const char* headerKeys[], const size_t headerKeysCount)` is present on both cores, quoted above. ESP32 has an extra `collectAllHeaders(bool)` at `HTTPClient.cpp:1018-1032` that suppresses `collectHeaders` if set, and we should not set it. Retrieval is `String HTTPClient::header(const char* name)` (`ESP8266HTTPClient.cpp:834`, `HTTPClient.cpp:1034`).

What we want from the server, and nothing more:

- `Content-Length` to validate the 4736 byte body, available via `http.getSize()` without `collectHeaders`.
- `X-Image-Hash`, our CRC32 of the frame, so the device can skip a redraw when the dashboard is unchanged.
- `X-Interval-Seconds`, so the device can sleep for whatever the server decides instead of a compiled-in constant.

### 5.3 Plain HTTP on a LAN

Both cores' `HTTPClient::begin(..., bool https = false)` and the single-argument `begin(client, url)` accept a plain `http://` URL, and `ESP8266HTTPClient.h:165-169` make the legacy `begin(String url)` overloads hard compile errors pointing at the client-taking forms. Use `WiFiClient` and `NetworkClient`, never `WiFiClientSecure`. This is the single biggest simplification available on the ESP8266: no TLS stack, no `bearssl` in the binary, and no certificate RAM.

Our server should still be reachable by IP. Keep a hostname in the config, resolved once at boot, with the IP as a fallback. DNS resolution is one extra round trip on a 15 minute cycle, which is affordable, but avoiding it is free.

### 5.4 ArduinoJson v7

`StaticJsonDocument` is gone. `ArduinoJson tag v7.4.2, CHANGELOG.md:152` and `:185`:

```
185: > In ArduinoJson 6, you could allocate the memory pool on the stack (with `StaticJsonDocument`) or in the heap (with `DynamicJsonDocument`).  
186: > In ArduinoJson 7, the memory pool is always allocated in the heap, so `StaticJsonDocument` and `DynamicJsonDocument` have been merged into `JsonDocument`.
```

A deprecated shim still exists at `src/ArduinoJson/compatibility.hpp:63`:

```
63: template <size_t N>
64: class ARDUINOJSON_DEPRECATED("use JsonDocument instead") StaticJsonDocument
65:     : public JsonDocument {
```

so old code compiles with a warning, but the capacity argument is now ignored and `capacity()` lies, returning `N` unconditionally (line 67-69). Do not use the shim. Use `JsonDocument doc;`.

The filter API is `DeserializationOption::Filter`, `src/ArduinoJson/Deserialization/Filter.hpp:15-43`:

```
15: class Filter {
16:  public:
...
22:   bool allow() const {
23:     return variant_;
24:   }
...
38:   template <typename TKey>
39:   Filter operator[](const TKey& key) const {
40:     if (variant_ == true)  // "true" means "allow recursively"
41:       return *this;
42:     JsonVariantConst member = variant_[key];
43:     return Filter(member.isNull() ? variant_["*"] : member);
44:   }
```

The idiom is a nested subscript expression that yields a filter, and the wildcard `"*"` means allow recursively. So a v7 filter for our response is:

```cpp
JsonDocument doc;
DeserializationError err = deserializeJson(doc, payload,
    DeserializationOption::Filter(doc["image_url"]["hash"] | ... ));
```

More practically, the shape TRMNL uses, `lib/trmnl/src/parse_response_api_display.cpp:9-10`:

```cpp
JsonDocument doc;
DeserializationError error = deserializeJson(doc, payload);
```

is a plain `deserializeJson` with no filter. For a response of a few hundred bytes on ESP32-S3 the filter is not worth the complexity. On ESP8266 it is worth using if our server ever returns a large plugin-config payload, and the same `DeserializationOption::Filter` mechanism is what `deserializeJson` receives via `DeserializationOptions.hpp:14` `TFilter filter;`.

Memory. `JsonDocument::memoryUsage()` exists at `src/ArduinoJson/Document/JsonDocument.hpp:389` and `shrinkToFit()` at line 69. `ARDUINOJSON_AUTO_SHRINK` (`Deserialization/deserialize.hpp:36-41`) means `deserializeJson` already calls `shrinkToFit` on the document when it is enabled, which is the default. So the pool is heap allocated, grows as needed, and is released when `doc` goes out of scope. Budget a few hundred bytes for a typical BYOS response, and measure with `doc.memoryUsage()` rather than guessing.

TRMNL pins `bblanchon/ArduinoJson@7.4.2` (`platformio.ini` `[deps_common]`), which is the version we examined and a good pin.

### 5.5 OTA, mentioned only

ESP8266: `ESP8266HTTPUpdate` at `libraries/ESP8266httpUpdate/src/ESP8266HTTPUpdate.h:70`, with `t_http_update_return update(HTTPClient& httpClient, const String& currentVersion = "");` at line 123. It wraps the core `Updater`, `cores/esp8266/Updater.h:53` `class UpdaterClass`, with `bool begin(size_t size, int command = U_FLASH, int ledPin = -1, uint8_t ledOn = LOW);` at line 69, `bool end(bool evenIfRemaining = false);` at line 101, `String getErrorString() const;` at line 106 and `bool hasError()` at line 163.

ESP32-S3: `libraries/Update/src/Update.h:56` `class UpdateClass` with `bool begin(size_t size = UPDATE_SIZE_UNKNOWN, int command = U_FLASH, int ledPin = -1, uint8_t ledOn = LOW, const char *label = NULL);` at line 87, `bool end(bool evenIfRemaining = false);` at line 137, `bool hasError()` at line 250. The `label` parameter is new in core 3 and absent on ESP8266.

Not implemented in this firmware cycle. Recorded here because the ESP8266 RTC memory layout has a hard interaction with OTA: as quoted at `ESP.cpp:166-172`, using OTA means eboot claims the first 128 bytes of RTC user data, so our `RtcState` must start at block 32 as planned above. Decide that now even if OTA ships later.

---

## 6. Does `usetrmnl/trmnl-firmware` support a custom 296x128 panel on ESP32-S3

Short answer: no, not as shipped, and porting it is a moderate amount of work that lands in the wrong place architecturally. The firmware is fully panel-driven by `bitbank2/bb_epaper`, not by GxEPD2, and its panel table has no 128x296 entry. The concrete blocker is in `src/display.cpp:45-77`, where the non-parallel `device_list` maps every supported `DEVICE_MODEL` string to a `panel_set` enum, and `src/display.cpp:79-91` maps each `panel_set` to a fixed triple of 800x480-class panel types:

```
45: const TRMNL_DEVICE device_list[] = 
46: {
47: // name            sck   mosi   cs   rst   dc   busy  sda   scl   intr   batt  batt_en, batt_type, panel
48:   "og",            7,    8,     6,   10,   5,   4,    21,   20,   2,     3,    0xff,    BATT_ADC,  EPD_75,
...
77: };
78: 
79: // TRMNL SPI ePaper panel types list. The list order is fixed and based on enumerated values
80: // N.B. ALWAYS ADD NEW PANELS TO THE END OF THE LIST
81: const DISPLAY_PROFILE dpList[12][3] = { // 1-bit and 2-bit display types for each profile
82:     {{EP75_800x480, EP75_800x480_4GRAY}, {EP75_800x480_GEN2, EP75_800x480_4GRAY_GEN2}, {EP75_800x480, EP75_800x480_4GRAY_V2}},
```

and `include/config.h:174-187` fixes the panel_set enum at twelve values, `EPD_75` through `EPD_368`, all of them large panels. A `dpList` slot for a 128x296 panel does not exist, and the comment on line 80 tells contributors to append rather than insert. Adding one means editing three places in lockstep plus a new bb_epaper entry. Encouragingly, bb_epaper already has the right panel: `src/bb_epaper.h:253-255` declares `EP29Z_128x296, // SSD1680 (CrowPanel 2.9")`, `EP29Z_128x296_4GRAY`, and `EP213Z_122x250, // SSD1680 (CrowPanel 2.13")`, and `src/bb_ep.inl:4373` maps a 128x296 SSD1680 entry `{128, 296, 0, epd293_init_sequence_full, epd293_init_sequence_fast, epd296_init_sequence_part, BBEP_PARTIAL2, BBEP_CHIP_SSD16xx, u8Colors_2clr}`. So the panel itself is supported by the display library TRMNL uses. That is the good news.

The structural problem is everything around the panel. `src/display.cpp:699-703` derives the reported geometry from bb_epaper, not from a constant we control:

```
699: uint16_t display_width()
700: {
701:     return bbep.width();
702: }
```

which then feeds the API request headers at `lib/trmnl/src/api-client/request_headers.cpp:40` (`headers.push_back({"Width", String(inputs.displayWidth)});`). The server would render at 296x128, and the server-side markdown-to-bitmap pipeline is built around 800x480, so the rendering side has to change too, and that is outside this repository. Worse for us, `src/display.cpp:1735-1745` shows the image path is PNG or JPEG or BMP or Group5:

```
1736:     bool isPNG = data_size >= 4 && MOTOLONG(image_buffer) == (int32_t)0x89504e47;
...
1776:     else if (MOTOSHORT(image_buffer) == 0xffd8) {
1777:         Log_info("Drawing JPEG");
...
1780:     else // uncompressed BMP or Group5 compressed image
```

There is no raw 1-bit path, and the decoder needs far more RAM than 4736 bytes. `include/config.h:50-54`:

```
50: #if defined(BOARD_HAS_PSRAM)
51: #define MAX_IMAGE_SIZE 750000 // Use PSRAM on the ESP32-S3/C5 (all X-class boards have PSRAM)
52: #else
53: #define MAX_IMAGE_SIZE 90000 // largest compressed image we can receive in static RAM
54: #endif
```

and `include/config.h:46`: `#define DISPLAY_BMP_IMAGE_SIZE 48062 // in bytes - 62 bytes - header; 48000 bytes - bitmap (480*800 1bpp) / 8`. The firmware is architected to receive a rendered PNG over the air. That is exactly the work our server-side rendering plan exists to avoid.

Finally, ESP8266 is not a target at all. Every environment in `platformio.ini` is `esp32-c3-devkitc-02`, `esp32dev`, `esp32s3_n16r8`, `esp32c5_n16r8` or `esp32s3_n16r8`, and the library stack includes `bb_scd41` CO2 sensors and `ESP32Async/ESPAsyncWebServer`, neither of which exists for ESP8266.

So porting trmnl-firmware to our panel means writing a raw 1-bit receive path, adding a `dpList` slot, adding a `device_list` row, threading our pin map through, and either finding or writing a server-side renderer for 296x128. That is days of work to end up with something less good than the thing we are already building, since we control the server and can emit a pre-packed frame that needs no decoder on the device. Recommendation: do not port. Use GxEPD2 with `GxEPD2_290_BS`, which is what WeAct ships examples for, and keep the pre-rendered 1-bit protocol.

Worth stealing from TRMNL regardless: the refresh policy at `src/display.cpp:1855-1866` in section 1.8 above, and the image cache idea from `include/config.h:36` `#define MAX_CACHED_IMAGES 30`, which is the general version of the image-hash skip we get for free with an `X-Image-Hash` header.

---

## Decisions for our implementation

- Use `GxEPD2_290_BS` only. It is what WeAct's own ESP32, ESP32S3, ESP32C3 and ESP8266 examples name for this module, and it is `DEPG0290BS 128x296 SSD1680`. Keep `GxEPD2_290_T94` and `GxEPD2_290_T94_V2` as flash-time fallbacks only.
- Instantiate as `GxEPD2_BW<GxEPD2_290_BS, GxEPD2_290_BS::HEIGHT>`, giving a single 4736 byte buffer, and draw with `display.drawImage(frame, 0, 0, 128, 296, false, false, false)` in one call. Skip `firstPage()`/`nextPage()`; at 4736 bytes the paged loop costs a second SPI pass for nothing.
- The server must emit the frame in panel order: 128 px wide by 296 tall, 16 bytes per row, MSB leftmost, `1` = white, `0` = black. Do not rely on `setRotation(1)` to transpose; it does not apply to `drawImage` and `_writeImage` would clip a 296 wide draw to 128.
- Call `display.init(0, true, 50, false)`. `0` for the serial bitrate because we run on battery, `initial = true` because we hibernate the panel and the controller loses RAM, `50` ms reset per WeAct's examples, no pulldown mode.
- After the draw call `display.hibernate()`, which sends `0x10 0x01` and puts the controller in Deep Sleep Mode 1. The panel keeps the image; the controller must be HWRESET and fully refreshed on the next wake.
- Do full refresh every cycle. Partial saves 3.3 s per 15 minute cycle and costs ghosting, and GxEPD2 documents its differential waveforms as a compromise. Adopt TRMNL's rules as the guard rails: force full every 8 partials, and never use partial at intervals of 30 minutes or more.
- Pin WiFiManager at `tzapu/WiFiManager@2.0.17`, and never call `WiFi.mode()`, `WiFi.begin()` or `WiFi.disconnect()` around `autoConnect()` or `startConfigPortal()`. That specific ordering is a documented core 3.1+ panic, issue tzapu/WiFiManager#1797. Expect roughly 42 to 48 KB of free heap on ESP8266 with it loaded and define `NO_EXTRA_4K_HEAP` if that gets tight.
- On ESP8266 use GxEPD2's ESP8266 wiring, not WeAct's: CS D8 (GPIO15, with the 3k3 pull-down GxEPD2 recommends), DC D3 (GPIO0), RST D4 (GPIO2), BUSY D2 (GPIO4). Do not use GPIO16 for anything except the deep-sleep wake wire to RST. WeAct's example puts BUSY on GPIO16.
- Store the frame hash and wake counters in a 4-byte aligned `RTC_DATA_ATTR` struct on ESP32-S3, and in `ESP.rtcUserMemoryWrite` at block offset 32 or higher on ESP8266, so the OTA eboot region at blocks 0 to 31 stays free. Include a magic word because the memory survives reset but not power loss. Store a CRC32, not just a length, since there is no integrity check in `system_rtc_mem_write`.
- On ESP8266, sleep with `ESP.deepSleep(us, WAKE_RF_DISABLED)` and clamp `us` to `ESP.deepSleepMax()`. That maximum is about 71 minutes, not 3.5 hours, so fix the figure in `docs/research/mcu-hardware.md`. Accelerate reconnection with `WiFi.persistent(false)` before `begin()`, a saved channel and BSSID, and `WiFi.setSleep(false)` during the burst, re-enabling it before sleep.
- The ESP32-S3 default SPI pins in the brief are all valid. Nothing from 7, 8, 9, 10, 11, 12 is a strapping pin. Strapping pins are GPIO0, GPIO3, GPIO45, GPIO46. Avoid GPIO19 and GPIO20 (USB D- and D+), GPIO33 to GPIO37 (octal flash and PSRAM DQ4 to DQS), GPIO26 to GPIO32 (not GPIO on this chip at all), and GPIO48 (onboard RGB LED). Hold CS and RST high across sleep with `gpio_deep_sleep_hold_en()`, because `gpio_hold_en()` alone does not hold a pin through deep sleep on S3.
- Stream the 4736 byte body straight into the frame buffer via `http.getStream()`, declare the `HTTPClient` after the `WiFiClient` or `NetworkClient`, tolerate `getSize() == -1`, and abort rather than draw a short frame. Use plain HTTP on the LAN with the non-secure client. In ArduinoJson use `JsonDocument doc;` and never `StaticJsonDocument`, which is a lying deprecated shim in v7.

## Pinned lib_deps

ESP32-S3 environment, platform `pioarduino/platform-espressif32@55.03.39`, Arduino core 3.3.9:

```ini
[env:esp32-s3]
platform = https://github.com/pioarduino/platform-espressif32/releases/download/55.03.39/platform-espressif32.zip
board = esp32-s3-devkitc-1
framework = arduino
monitor_speed = 115200
lib_ldf_mode = deep
lib_deps =
    ZinggJM/GxEPD2@1.6.9
    adafruit/Adafruit GFX Library@1.12.6
    bblanchon/ArduinoJson@7.4.2
    tzapu/WiFiManager@2.0.17
```

ESP8266 environment, platform `espressif8266@4.2.1`, Arduino core 3.1.2:

```ini
[env:esp8266]
platform = espressif8266@4.2.1
board = d1_mini
framework = arduino
monitor_speed = 115200
lib_ldf_mode = deep
lib_deps =
    ZinggJM/GxEPD2@1.6.9
    adafruit/Adafruit GFX Library@1.12.6
    bblanchon/ArduinoJson@7.4.2
    tzapu/WiFiManager@2.0.17
```

If the ESP8266 heap turns out to be short, add this to the ESP8266 environment. Do not add it by default, since it costs us WPS:

```ini
build_flags =
    -D NO_EXTRA_4K_HEAP
```

`DNSServer`, `WebServer`, `LittleFS`, `Update` and `ESP8266HTTPUpdate` come from the cores and need no `lib_deps` entry on either target.

Verified registry versions at time of writing: GxEPD2 `1.6.9` released 2026-04-19, Adafruit GFX Library `1.12.6` released 2026-04-09, ArduinoJson `7.4.2` (tag `733bc4e`), WiFiManager `2.0.17`.