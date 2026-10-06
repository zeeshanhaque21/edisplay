// edisplay firmware: wake, join Wi-Fi, ask the server what to show, redraw only if it changed, sleep.
// Speaks the TRMNL BYOS protocol (/api/setup, /api/display) plus one extension: `raw_url`, a packed
// 1-bit frame already in the panel's native orientation, so this chip never decodes an image.
#include <Arduino.h>
#include <ArduinoJson.h>
#include <memory>
#include <GxEPD2_BW.h>
#include <LittleFS.h>
#include <WiFiManager.h>

#include "config.h"

#if defined(ESP8266)
#include <ESP8266HTTPClient.h>
#include <ESP8266httpUpdate.h>
#include <WiFiClientSecure.h>
#else
#include <HTTPClient.h>
#include <HTTPUpdate.h>
#include <WiFiClientSecure.h>
#include <driver/rtc_io.h>
#include <esp_mac.h>
#include <esp_sleep.h>
#endif

using Panel = GxEPD2_290_BS;
constexpr size_t kFrameBytes = (Panel::WIDTH / 8) * Panel::HEIGHT;  // 128x296 native = 4736

GxEPD2_BW<Panel, Panel::HEIGHT> display(Panel(EPD_CS, EPD_DC, EPD_RST, EPD_BUSY));
static bool displayReady = false;

// ------------------------------------------------------------------ persistent config

struct Config {
  String server;  // http://192.168.1.10:8080 (no trailing slash)
  String token;   // access token from /api/setup
};

static bool loadConfig(Config& c) {
  File f = LittleFS.open("/cfg.json", "r");
  if (!f) return false;
  JsonDocument doc;
  if (deserializeJson(doc, f)) return false;
  c.server = doc["server"] | "";
  c.token = doc["token"] | "";
  return true;
}

static void saveConfig(const Config& c) {
  File f = LittleFS.open("/cfg.json", "w");
  if (!f) return;
  JsonDocument doc;
  doc["server"] = c.server;
  doc["token"] = c.token;
  serializeJson(doc, f);
}

static void wipeConfig() { LittleFS.remove("/cfg.json"); }

// ------------------------------------------------------------------ state that survives deep sleep

#if defined(ESP8266)
constexpr uint32_t kRtcBlock = 32;  // blocks 0-31 belong to the bootloader (OTA)
#endif

struct RtcState {
  uint32_t magic;
  uint32_t crc;
  char filename[16];       // cache key of the frame on the panel
  uint32_t sleepRemaining;  // ESP8266 only: seconds still to sleep after a maximum-length nap
  uint32_t otaTried;        // checksum of the firmware URL last attempted, so a bad image cannot loop
};
// The layout is part of the magic: after an OTA the new firmware must not misread the old one's struct.
constexpr uint32_t kMagic = 0xED15B1A7 ^ (uint32_t)sizeof(RtcState);

static uint32_t crc32(const uint8_t* p, size_t n) {
  uint32_t c = 0xFFFFFFFF;
  while (n--) {
    c ^= *p++;
    for (int i = 0; i < 8; i++) c = (c >> 1) ^ (0xEDB88320 & -(c & 1));
  }
  return ~c;
}

#if !defined(ESP8266)
RTC_DATA_ATTR static RtcState g_rtc;
#endif

static uint32_t rtcCrc(const RtcState& s) {
  return crc32(reinterpret_cast<const uint8_t*>(&s) + 8, sizeof(RtcState) - 8);
}

static void rtcLoad(RtcState& s) {
#if defined(ESP8266)
  ESP.rtcUserMemoryRead(kRtcBlock, reinterpret_cast<uint32_t*>(&s), sizeof(s));
  if (s.magic != kMagic || s.crc != rtcCrc(s)) {
    memset(&s, 0, sizeof(s));
    s.magic = kMagic;
  }
#else
  if (g_rtc.magic != kMagic) {
    memset(&g_rtc, 0, sizeof(g_rtc));
    g_rtc.magic = kMagic;
  }
  s = g_rtc;
#endif
}

static void rtcSave(RtcState& s) {
  s.magic = kMagic;
  s.crc = rtcCrc(s);
#if defined(ESP8266)
  ESP.rtcUserMemoryWrite(kRtcBlock, reinterpret_cast<uint32_t*>(&s), sizeof(s));
#else
  g_rtc = s;
#endif
}

[[noreturn]] static void sleepFor(uint32_t seconds, RtcState& rs) {
  seconds = constrain(seconds, 1u, (uint32_t)MAX_REFRESH_S);
  Serial.printf("sleeping %us\n", (unsigned)seconds);
#if defined(ESP8266)
  // One deep sleep is capped (about 3.5 h); chain naps with the radio off until the time is up.
  uint32_t cap = (uint32_t)(ESP.deepSleepMax() / 1000000ULL) - 60;
  uint32_t nap = seconds > cap ? cap : seconds;
  rs.sleepRemaining = seconds - nap;
  rtcSave(rs);
  ESP.deepSleep((uint64_t)nap * 1000000ULL, rs.sleepRemaining ? WAKE_RF_DISABLED : WAKE_RF_DEFAULT);
  for (;;) delay(1000);
#else
  rtcSave(rs);
  esp_sleep_enable_timer_wakeup((uint64_t)seconds * 1000000ULL);
  // The button wakes the chip too, so a press works at any time, not only in the few seconds we are awake.
  rtc_gpio_init((gpio_num_t)PIN_FORGET);
  rtc_gpio_set_direction((gpio_num_t)PIN_FORGET, RTC_GPIO_MODE_INPUT_ONLY);
  rtc_gpio_pullup_en((gpio_num_t)PIN_FORGET);
  rtc_gpio_pulldown_dis((gpio_num_t)PIN_FORGET);
  esp_sleep_enable_ext0_wakeup((gpio_num_t)PIN_FORGET, 0);
  esp_deep_sleep_start();
#endif
}

// ------------------------------------------------------------------ display

static void initDisplay() {
  if (displayReady) return;
#if !defined(ESP8266)
  SPI.begin(EPD_SCK, -1, EPD_MOSI, EPD_CS);
#endif
  // initial=true: the controller loses its RAM when hibernated, so every wake starts clean and the
  // first refresh is a full one. 50 ms reset pulse as in WeAct's own examples.
  display.init(0, true, 50, false);
  displayReady = true;
}

static void showMessage(const char* a, const char* b = "", const char* c = "") {
  initDisplay();
  display.setRotation(EPD_GFX_ROTATION);
  display.setFullWindow();
  display.setTextColor(GxEPD_BLACK);
  display.setTextSize(2);
  display.firstPage();
  do {
    display.fillScreen(GxEPD_WHITE);
    display.setCursor(4, 6);
    display.print(a);
    display.setCursor(4, 38);
    display.print(b);
    display.setCursor(4, 70);
    display.print(c);
  } while (display.nextPage());
  display.hibernate();
  displayReady = false;
}

// Writes a native-orientation frame with a full refresh (no ghosting; the server only changes
// the frame when the content changes, so the panel is refreshed rarely).
static void drawFrame(const uint8_t* frame) {
  initDisplay();
  display.epd2.writeImageForFullRefresh(frame, 0, 0, Panel::WIDTH, Panel::HEIGHT);
  display.epd2.refresh(false);
  display.hibernate();
  displayReady = false;
}

// ------------------------------------------------------------------ network

// Read from the chip, not from WiFi: WiFi.macAddress() is unreliable before the radio has started.
static String chipMac() {
  uint8_t m[6];
#if defined(ESP8266)
  WiFi.macAddress(m);
#else
  esp_read_mac(m, ESP_MAC_WIFI_STA);
#endif
  char b[18];
  snprintf(b, sizeof(b), "%02X:%02X:%02X:%02X:%02X:%02X", m[0], m[1], m[2], m[3], m[4], m[5]);
  return String(b);
}

static String deviceId() { return chipMac(); }

static float batteryVolts() {
#if BATTERY_ADC_PIN < 0
  return 0;
#else
#if defined(ESP8266)
  float v = analogRead(A0) / 1023.0f * BATTERY_FULLSCALE_V;
#else
  float v = analogReadMilliVolts(BATTERY_ADC_PIN) / 1000.0f * BATTERY_DIVIDER;
#endif
  return v < 2.0f ? 0 : v;  // a LiPo is never below 2.5 V: lower means nothing is wired to the pin
#endif
}

struct Http {
  WiFiClient plain;
  std::unique_ptr<WiFiClientSecure> tls;  // only built for https:// (a BearSSL context is heavy on an ESP8266)
  HTTPClient http;

  // Returns the HTTP status, or <= 0 on a transport error.
  int get(const String& url, const Config* cfg, uint32_t refresh = 0) {
    bool https = url.startsWith("https://");
    if (https) {
      tls.reset(new WiFiClientSecure());
      tls->setInsecure();  // LAN server, no CA store on the chip; use plain http on a trusted LAN
#if defined(ESP8266)
      tls->setBufferSizes(1024, 512);
#endif
    }
    http.setTimeout(HTTP_TIMEOUT_MS);
    http.setReuse(false);
    if (!(https ? http.begin(*tls, url) : http.begin(plain, url))) return -1;
    http.addHeader("ID", deviceId());
    http.addHeader("FW-Version", FW_VERSION);
    http.addHeader("Model", DEVICE_MODEL);
    http.addHeader("Board", BOARD_NAME);
    http.addHeader("Width", String(EPD_LOGICAL_W));
    http.addHeader("Height", String(EPD_LOGICAL_H));
    http.addHeader("RSSI", String(WiFi.RSSI()));
    if (cfg && cfg->token.length()) http.addHeader("Access-Token", cfg->token);
    if (refresh) http.addHeader("Refresh-Rate", String(refresh));
    float v = batteryVolts();
    if (v > 0) http.addHeader("Battery-Voltage", String(v, 2));
    return http.GET();
  }
};

static String trimmed(String s) {
  s.trim();
  while (s.endsWith("/")) s.remove(s.length() - 1);
  return s;
}

// Trades our MAC address for an access token. Returns true when cfg.token is set.
static bool registerDevice(Config& cfg) {
  Http h;
  int code = h.get(cfg.server + "/api/setup", nullptr);
  if (code != 200) {
    Serial.printf("setup failed: HTTP %d\n", code);
    return false;
  }
  String body = h.http.getString();
  h.http.end();
  JsonDocument doc;
  if (deserializeJson(doc, body)) return false;
  String key = doc["api_key"] | "";
  if (doc["status"].as<int>() != 200 || key.isEmpty()) return false;
  cfg.token = key;
  saveConfig(cfg);
  Serial.printf("registered, friendly id %s\n", doc["friendly_id"] | "?");
  return true;
}

static bool downloadFrame(const String& url, const Config& cfg, uint8_t* buf) {
  Http h;
  int code = h.get(url, &cfg);
  if (code != 200) {
    Serial.printf("frame HTTP %d\n", code);
    return false;
  }
  int size = h.http.getSize();  // -1 when a proxy re-chunked the body; the exact-read check below still guards it
  if (size >= 0 && size != (int)kFrameBytes) {
    Serial.printf("frame is %d bytes, want %u: does this device's server profile have raw: true and the right rotate?\n", size, (unsigned)kFrameBytes);
    return false;
  }
  WiFiClient* s = h.http.getStreamPtr();
  s->setTimeout(8000);
  return s->readBytes(buf, kFrameBytes) == kFrameBytes;
}

// ------------------------------------------------------------------ OTA

// Pulls a firmware image the server offered. The updater verifies the x-MD5 header before it commits,
// and reboots into the new image on success. Each URL is attempted once (until power is lost), so a
// broken or mislabelled image cannot put the device in an update loop.
static void maybeUpdate(const JsonDocument& doc, RtcState& rs) {
  if (!(doc["update_firmware"] | false)) return;
  String url = doc["firmware_url"] | "";
  if (!url.startsWith("http://")) {  // an update must come from the configured plain-http LAN server
    Serial.println("update offered with an unusable url, ignoring");
    return;
  }
  uint32_t id = crc32(reinterpret_cast<const uint8_t*>(url.c_str()), url.length());
  if (id == rs.otaTried) {
    Serial.println("update already attempted for this image, skipping");
    return;
  }
  float v = batteryVolts();
  if (v > 0 && v < OTA_MIN_VOLTS) {
    Serial.printf("battery %.2f V is too low to update safely\n", v);
    return;
  }
  rs.otaTried = id;
  rtcSave(rs);
  Serial.printf("updating from %s\n", url.c_str());
  WiFiClient client;
#if defined(ESP8266)
  ESPhttpUpdate.setLedPin(-1);
  t_httpUpdate_return r = ESPhttpUpdate.update(client, url);
  if (r != HTTP_UPDATE_OK) Serial.printf("update failed (%d): %s\n", (int)r, ESPhttpUpdate.getLastErrorString().c_str());
#else
  httpUpdate.rebootOnUpdate(true);
  t_httpUpdate_return r = httpUpdate.update(client, url);
  if (r != HTTP_UPDATE_OK) Serial.printf("update failed (%d): %s\n", (int)r, httpUpdate.getLastErrorString().c_str());
#endif
}

// ------------------------------------------------------------------ one wake

// Returns how long to sleep.
static uint32_t runCycle(Config& cfg, RtcState& rs) {
  if (cfg.token.isEmpty() && !registerDevice(cfg)) return ERROR_RETRY_S;

  Http h;
  int code = h.get(cfg.server + "/api/display", &cfg, FALLBACK_REFRESH_S);
  if (code == 404) {  // the server does not know this token any more (state wiped, key changed)
    Serial.println("server forgot this device, re-registering on the next wake");
    cfg.token = "";
    saveConfig(cfg);
    return 30;
  }
  if (code != 200) {
    Serial.printf("display HTTP %d\n", code);
    return ERROR_RETRY_S;
  }

  String body = h.http.getString();
  h.http.end();  // release the socket before the frame download opens another
  JsonDocument doc;
  if (deserializeJson(doc, body)) {
    Serial.println("display response is not JSON");
    return ERROR_RETRY_S;
  }
  if (doc["reset_firmware"] | false) {
    Serial.println("server asked for a reset: forgetting Wi-Fi and server");
    wipeConfig();
    WiFiManager().resetSettings();
    ESP.restart();
  }
  maybeUpdate(doc, rs);  // reboots on success; falls through on failure
  uint32_t refresh = doc["refresh_rate"].as<uint32_t>();  // number, or a numeric string from older servers
  refresh = refresh ? constrain(refresh, (uint32_t)MIN_REFRESH_S, (uint32_t)MAX_REFRESH_S) : FALLBACK_REFRESH_S;
  if (doc["status"].as<int>() == 202) return 60;  // not registered to a user yet

  String name = doc["filename"] | "";
  String rawUrl = doc["raw_url"] | "";
  if (rawUrl.isEmpty()) {
    Serial.println("no raw_url: set `raw: true` on this device's profile in the server config");
    return refresh;
  }
  if (name.length() && name == rs.filename) {
    Serial.println("frame unchanged, panel left alone");
    return refresh;
  }

  uint8_t* buf = (uint8_t*)malloc(kFrameBytes);
  if (!buf) return ERROR_RETRY_S;
  bool ok = downloadFrame(rawUrl, cfg, buf);
  if (ok) {
    drawFrame(buf);
    strlcpy(rs.filename, name.c_str(), sizeof(rs.filename));
  }
  free(buf);
  return ok ? refresh : ERROR_RETRY_S;
}

// ------------------------------------------------------------------ setup

static bool buttonHeld(uint8_t pin, uint32_t ms) {
#if !defined(ESP8266)
  rtc_gpio_deinit((gpio_num_t)pin);  // hand the pin back from the RTC domain after a button wake
#endif
  pinMode(pin, INPUT_PULLUP);
  uint32_t start = millis();
  while (digitalRead(pin) == LOW) {
    if (millis() - start >= ms) return true;
    delay(20);
  }
  return false;
}

static String apName() {
  String m = chipMac();
  m.replace(":", "");
  return "edisplay-" + m.substring(8);
}

static void onPortalStart(WiFiManager*) {
  showMessage("Wi-Fi setup", apName().c_str(), "then 192.168.4.1");
}

// Connects with saved credentials, or opens the setup portal. Returns true when online.
static bool connect(Config& cfg, bool forcePortal) {
#if defined(ESP8266) && defined(SEED_WIFI_SSID)
  // Development builds only (see platformio_local.ini): save these credentials so a freshly flashed
  // board joins without the phone portal. Never put them in a build that is published for OTA.
  if (WiFi.SSID() != SEED_WIFI_SSID) {
    WiFi.persistent(true);
    WiFi.mode(WIFI_STA);
    WiFi.begin(SEED_WIFI_SSID, SEED_WIFI_PASS);
    WiFi.waitForConnectResult(15000);
  }
#endif
  // Do not call WiFi.mode()/begin()/disconnect() around WiFiManager: on Arduino-ESP32 3.1+ that
  // panics in startConfigPortal() (tzapu/WiFiManager#1797). WiFiManager sets the mode itself.
  WiFiManager wm;
  wm.setDebugOutput(false);
  wm.setConnectTimeout(WIFI_CONNECT_S);
  wm.setConfigPortalTimeout(PORTAL_TIMEOUT_S);
  wm.setAPCallback(onPortalStart);
  WiFiManagerParameter pServer("server", "Server URL, e.g. http://192.168.1.10:8080", (cfg.server.length() ? cfg.server : String(DEFAULT_SERVER_URL)).c_str(), 96);
  wm.addParameter(&pServer);
  String ap = apName();
  bool ok = forcePortal ? wm.startConfigPortal(ap.c_str()) : wm.autoConnect(ap.c_str());
  String s = trimmed(pServer.getValue());
  if (ok && s.length() && s != cfg.server) {
    cfg.server = s;
    cfg.token = "";  // a different server needs its own registration
    saveConfig(cfg);
  }
  return ok;
}

void setup() {
  Serial.begin(115200);
  Serial.printf("\nedisplay %s  id %s  model %s\n", FW_VERSION, chipMac().c_str(), DEVICE_MODEL);
  RtcState rs;
  rtcLoad(rs);
#if defined(ESP8266)
  if (rs.sleepRemaining) sleepFor(rs.sleepRemaining, rs);  // finish a chained nap before touching the radio
#endif

  bool forget = buttonHeld(PIN_FORGET, FORGET_HOLD_MS);
  if (!LittleFS.begin()) {
    LittleFS.format();
    LittleFS.begin();
  }
  Config cfg;
  loadConfig(cfg);
  if (forget) {
    wipeConfig();
    cfg = Config();
    rs.filename[0] = 0;
    WiFiManager().resetSettings();
  }

  bool online = connect(cfg, forget);
  if (online && cfg.server.isEmpty()) online = connect(cfg, true);  // first boot: the portal needs the server URL
  if (!online || cfg.server.isEmpty()) {
    Serial.println("not online or no server configured");
    sleepFor(ERROR_RETRY_S, rs);
  }

  uint32_t next = runCycle(cfg, rs);
  sleepFor(next, rs);
}

void loop() {}
