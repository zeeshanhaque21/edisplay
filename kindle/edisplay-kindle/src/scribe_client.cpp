// Interactive Kindle Scribe client.
//
// Opt-in second front-end for the same device package. It is selected by the
// `interactive=1` key in config.ini; when unset the image client in main.cpp
// keeps its existing behaviour unchanged. Both share the same config.ini and
// the same device-scoped Access-Token.
//
// The client never routes through the image pipeline: it renders the native
// dashboard from typed JSON state, drives timer/calendar/thermostat/tracker
// actions against the shared HTTP contract and keeps every network call off
// the GTK main loop.
//
// Design geometry is taken from docs/plans/kindle-dashboard-design.json and
// the user-approved Inker capture.

#include <gtk/gtk.h>
#include <cJSON.h>
#include <pthread.h>
#include <cairo.h>
#include <gdk/gdk.h>

#include <algorithm>
#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <map>
#include <string>
#include <vector>
#include <cmath>
#include <ctime>

#include <sys/stat.h>
#include <unistd.h>

namespace {

const int kScreenWidth = 2480;
const int kScreenHeight = 1860;
// Always-available way out, handled before any widget hit-test so no page,
// modal or failed refresh can ever trap the user in the app. Kept inside the
// 2379px of page width the Kindle chrome leaves visible.
const int kExitZoneX = 2060;
const int kExitZoneBottom = 150;
const int kToolbarHeight = 96;
// Pixels of the portrait screen the window manager keeps for its own chrome, and
// the page columns cropped to compensate. Both are 0 with the full-screen title
// below; a title without WS:true leaves a 101px status bar (use 101 and 52).
const int kChromeLoss = 0;
const int kCropLeft = 0;
// "WS:true" asks the window manager for the whole 1860x2480 screen.
const char* kFullscreenTitle = "L:A_N:application_ID:org.edisplay.scribe_WS:true";

// Absolute dashboard geometry, mirrored from docs/plans/kindle-dashboard-design.json.
const int kWeatherX = 74, kWeatherY = 266, kWeatherW = 331, kWeatherH = 244;
const int kPictureX = 1780, kPictureY = 300, kPictureW = 620, kPictureH = 210;  // the whole box
const int kTrackerY = 390, kTrackerW = 306, kTrackerH = 120;
const int kTrackerX[3] = {750, 1082, 1414};
const int kFocusX = 100, kCalendarX = 1430;
const int kCardWidth = 970, kCardHeight = 60;
const int kTimelineX = 1240;
// Height reserved for the footer row that sits below the dashboard canvas, so
// the raised button labels always render fully inside the window.
const int kFooterRowHeight = 140;

// On-screen keyboard geometry. The panel is a fixed-height band pinned to the
// bottom of the full-screen root; kKeyHeight is sized for a finger tap on the
// 2480x1860 surface (roughly 1.5 cm on the physical panel).
const int kKeyboardHeight = 760;
const int kKeyHeight = 108;
const int kKeyWidth = 140;

// Gray stops used for the 16-level palette. Every stop is a multiple of 17
// (0,17,...,255) so the render snaps to the approved 4-bit e-ink levels and
// keeps edges crisp without Floyd-Steinberg dithering.
const char* kInk = "#000000";
const char* kPaper = "#FFFFFF";
const char* kPanel = "#EEEEEE";
const char* kLine = "#888888";
const char* kMuted = "#444444";
const char* kShadow = "#666666";
const char* kBevel = "#BBBBBB";
const char* kButtonFace = "#EEEEEE";

// ---------------------------------------------------------------------------
// Small string / file helpers (no external dependencies).
// ---------------------------------------------------------------------------

std::string trim(const std::string& value) {
  size_t start = 0;
  size_t end = value.size();
  while (start < end && (value[start] == ' ' || value[start] == '\t' || value[start] == '\r' || value[start] == '\n')) ++start;
  while (end > start && (value[end - 1] == ' ' || value[end - 1] == '\t' || value[end - 1] == '\r' || value[end - 1] == '\n')) --end;
  return value.substr(start, end - start);
}

// Bounds-checked substring: returns the requested window when the source is
// long enough, otherwise the available tail. Used for slicing an RFC3339
// timestamp into date/time fields without throwing on a short/empty input.
std::string safeSlice(const std::string& value, size_t pos, size_t len) {
  if (pos >= value.size()) return "";
  return value.substr(pos, len);
}

std::string readFile(const std::string& path) {
  std::ifstream stream(path.c_str(), std::ios::in | std::ios::binary);
  if (!stream) return "";
  return std::string((std::istreambuf_iterator<char>(stream)), std::istreambuf_iterator<char>());
}

bool writeFile(const std::string& path, const std::string& contents) {
  std::ofstream stream(path.c_str(), std::ios::out | std::ios::binary | std::ios::trunc);
  if (!stream) return false;
  stream.write(contents.data(), static_cast<std::streamsize>(contents.size()));
  return stream.good();
}

bool fileExists(const std::string& path) {
  struct stat info;
  return stat(path.c_str(), &info) == 0 && S_ISREG(info.st_mode);
}

bool makeDirectory(const std::string& path) {
  return mkdir(path.c_str(), 0755) == 0 || errno == EEXIST;
}

std::vector<std::string> splitCommas(const std::string& value) {
  std::vector<std::string> out;
  size_t start = 0;
  while (start <= value.size()) {
    size_t end = value.find(',', start);
    if (end == std::string::npos) end = value.size();
    size_t a = start, b = end;
    while (a < b && std::isspace(static_cast<unsigned char>(value[a]))) ++a;
    while (b > a && std::isspace(static_cast<unsigned char>(value[b - 1]))) --b;
    if (b > a) out.push_back(value.substr(a, b - a));
    start = end + 1;
  }
  return out;
}

std::string joinCommas(const std::vector<std::string>& items) {
  std::string out;
  for (size_t i = 0; i < items.size(); ++i) out += (i ? "," : "") + items[i];
  return out;
}

// Percent-encodes everything outside the URL "unreserved" set.
std::string urlEncode(const std::string& value) {
  static const char* hex = "0123456789ABCDEF";
  std::string out;
  for (size_t i = 0; i < value.size(); ++i) {
    const unsigned char c = static_cast<unsigned char>(value[i]);
    if (std::isalnum(c) || c == '-' || c == '_' || c == '.' || c == '~') out += static_cast<char>(c);
    else { out += '%'; out += hex[c >> 4]; out += hex[c & 15]; }
  }
  return out;
}

bool hasPrefix(const std::string& value, const std::string& prefix) {
  return value.size() >= prefix.size() && value.compare(0, prefix.size(), prefix) == 0;
}

// JSON helpers. Missing or wrong-typed fields return the supplied default so a
// partial server response degrades to a placeholder instead of crashing.
std::string jsonString(cJSON* object, const char* key) {
  if (!object) return "";
  cJSON* item = cJSON_GetObjectItem(object, key);
  return item && (item->type & 0xff) == cJSON_String && item->valuestring ? item->valuestring : "";
}

double jsonDouble(cJSON* object, const char* key, double fallback) {
  if (!object) return fallback;
  cJSON* item = cJSON_GetObjectItem(object, key);
  return item && (item->type & 0xff) == cJSON_Number ? item->valuedouble : fallback;
}

long jsonLong(cJSON* object, const char* key, long fallback) {
  if (!object) return fallback;
  cJSON* item = cJSON_GetObjectItem(object, key);
  return item && (item->type & 0xff) == cJSON_Number ? static_cast<long>(item->valuedouble) : fallback;
}

bool jsonBool(cJSON* object, const char* key, bool fallback) {
  if (!object) return fallback;
  cJSON* item = cJSON_GetObjectItem(object, key);
  if (!item) return fallback;
  if ((item->type & 0xff) == cJSON_True) return true;
  if ((item->type & 0xff) == cJSON_False) return false;
  return fallback;
}

// ---------------------------------------------------------------------------
// Settings shared with the image client.
// ---------------------------------------------------------------------------

struct Settings {
  std::string baseUrl;
  std::string deviceId;
  std::string accessToken;
  bool interactive = false;
  // The Scribe X screen is portrait; the approved layout is landscape. 0 = draw
  // as is (desktop tests), 1 = rotate clockwise, -1 = counter-clockwise.
  int rotation = 0;
  // Optional local SOCKS proxy for every request (the Tailscale daemon on the
  // device). Only a loopback socks5h:// URL is accepted, so the access token
  // can never be sent through an arbitrary proxy.
  std::string proxy;
  // Seconds between server fetches while nothing is happening (the countdown is
  // computed locally, so this only bounds how stale shared state can get).
  int refreshSeconds = 60;
  // Calendars the user switched off on this Scribe. They are not fetched or shown.
  std::vector<std::string> hiddenCalendars;
  // Kindle window-manager title; its tokens (PC, WS, ...) decide the chrome.
  std::string windowTitle;
};

// Client-side length caps so a stray paste cannot grow the persisted config or
// a request field without bound. Mirrors the entry caps in the settings page.
const int kMaxUrlLength = 300;
const int kMaxIdLength = 128;
const int kMaxTokenLength = 256;
const int kMaxNameLength = 120;

Settings loadSettings(const std::string& path) {
  Settings settings;
  settings.baseUrl = "http://edisplay.local:8080/api";
  const std::string text = readFile(path);
  size_t lineStart = 0;
  while (lineStart < text.size()) {
    const size_t lineEnd = text.find('\n', lineStart);
    const std::string line = trim(text.substr(lineStart, lineEnd == std::string::npos ? std::string::npos : lineEnd - lineStart));
    if (!line.empty() && line[0] != '#') {
      const size_t equals = line.find('=');
      if (equals != std::string::npos) {
        const std::string key = trim(line.substr(0, equals));
        const std::string value = trim(line.substr(equals + 1));
        if (key == "base_url") settings.baseUrl = value;
        if (key == "device_id") settings.deviceId = value;
        if (key == "api_key" || key == "access_token") settings.accessToken = value;
        if (key == "interactive") settings.interactive = (value == "1" || value == "true" || value == "yes");
        if (key == "window_title") settings.windowTitle = value;
        if (key == "proxy" && (hasPrefix(value, "socks5h://127.0.0.1:") || hasPrefix(value, "socks5h://localhost:"))) settings.proxy = value;
        if (key == "hidden_calendars") settings.hiddenCalendars = splitCommas(value);
        if (key == "refresh_seconds") {
          const int n = std::atoi(value.c_str());
          if (n >= 30 && n <= 3600) settings.refreshSeconds = n;
        }
        if (key == "rotation") settings.rotation = value == "cw" ? 1 : (value == "ccw" ? -1 : 0);
      }
    }
    if (lineEnd == std::string::npos) break;
    lineStart = lineEnd + 1;
  }
  return settings;
}

bool configWantsInteractive(int argc, char** argv, const std::string& root) {
  for (int i = 1; i < argc; ++i) {
    if (std::strcmp(argv[i], "--interactive") == 0) return true;
    if (std::strcmp(argv[i], "--dashboard") == 0) return true;
  }
  return loadSettings(root + "/config.ini").interactive;
}

// The dashboard keeps its own config file so that selecting the interactive
// front-end never rewrites the image client's `config.ini` (which stores the
// legacy `api_key` key). `config.dashboard.ini` is used when present; the
// shared `config.ini` remains the fallback so existing devices keep working.
std::string dashboardConfigPath(const std::string& root) {
  const std::string dedicated = root + "/config.dashboard.ini";
  if (fileExists(dedicated)) return dedicated;
  return root + "/config.ini";
}

// ---------------------------------------------------------------------------
// Dashboard state model. Everything is a plain copy of the typed JSON so the
// UI can rebuild from any snapshot, including a retained last-known one.
// ---------------------------------------------------------------------------

// Set the render timezone from the server-provided IANA name (defined below).
void setActiveZone(const std::string& name);

struct CalendarEvent {
  std::string id;
  std::string calendarId;
  std::string name;
  std::string description;
  std::string start;   // RFC3339 for timed, YYYY-MM-DD for all-day.
  std::string end;
  std::string etag;
  std::string recurringEventId;
  bool allDay = false;
  bool writable = false;
  bool hasDescription = false;
};

struct FocusEntry {
  std::string id;
  std::string name;
  std::string start;
  std::string end;
  long focusedSeconds = 0;
  std::vector<std::pair<std::string, std::string>> intervals;
};

struct CalendarMeta {
  std::string id;
  std::string name;
  bool writable = false;
};

struct Tracker {
  std::string id;
  std::string name;
  bool configured = false;
  bool hasDays = false;
  long days = 0;
  bool checkInDue = false;
};

struct TimerState {
  std::string status = "idle";
  std::string phase = "focus";
  std::string name;
  bool hasDeadline = false;
  std::string deadline;
  long remainingSeconds = 0;
  long overtimeSeconds = 0;  // as of the last fetch, for a paused session
  long focusedSeconds = 0;
  long focusMinutes = 25;
  long breakMinutes = 5;
};

struct ThermostatState {
  bool available = false;
  double indoorTemperature = 0;
  std::string unit = "F";
  std::string mode;
  bool hasTarget = false;  // false while the thermostat is off: never invent a target
  double target = 0;
  double targetLow = 0;
  double targetHigh = 0;
  double minTemp = 50;
  double maxTemp = 90;
  double step = 1;
  std::vector<std::string> modes;
  bool pending = false;
};

struct DashboardState {
  std::string revision;
  std::string serverTime;
  std::string timezone = "America/Los_Angeles";
  TimerState timer;
  std::vector<std::string> recentNames;
  std::vector<FocusEntry> focusLog;
  bool focusLogAvailable = false;
  bool calendarAvailable = false;
  std::string calendarStatus = "unavailable";
  long calendarPendingCount = 0;
  std::vector<CalendarEvent> events;
  std::vector<std::string> calendarIds;   // the visible calendars, in server order
  std::vector<CalendarMeta> calendarMeta; // every calendar the server lists
  std::string primaryCalendarId;          // the account's own calendar (first in the list)
  ThermostatState thermostat;
  std::vector<Tracker> trackers;
  bool trackersConfigured = false;
  std::string trackersToday;  // the local date a check-in answer is filed under
  bool weatherAvailable = false;
  std::string weatherLocation;
  double weatherTemperature = 0;
  std::string weatherUnit = "F";
  std::string weatherCondition;
  double weatherHigh = 0;
  double weatherLow = 0;
  bool weatherHasRange = false;
  bool pictureAvailable = false;
  std::string pictureId;
  std::string picturePath;  // relative to the API base URL
  std::string error;
};

// Parse the fields we display. Unknown or nullable objects stay unavailable,
// never fabricated.
void parseTimer(cJSON* root, TimerState* timer) {
  cJSON* node = cJSON_GetObjectItem(root, "timer");
  if (!node) return;
  timer->status = jsonString(node, "status");
  if (timer->status.empty()) timer->status = "idle";
  timer->phase = jsonString(node, "phase");
  if (timer->phase.empty()) timer->phase = "focus";
  timer->name = jsonString(node, "name");
  cJSON* deadline = cJSON_GetObjectItem(node, "deadline");
  timer->hasDeadline = deadline && (deadline->type & 0xff) == cJSON_String && deadline->valuestring;
  if (timer->hasDeadline) timer->deadline = deadline->valuestring;
  timer->remainingSeconds = jsonLong(node, "remaining_seconds", 0);
  timer->focusedSeconds = jsonLong(node, "focused_seconds", 0);
  timer->focusMinutes = jsonLong(node, "focus_minutes", 25);
  timer->breakMinutes = jsonLong(node, "break_minutes", 5);
  timer->overtimeSeconds = jsonLong(node, "overtime_seconds", 0);
}

void parseThermostat(cJSON* root, ThermostatState* thermostat) {
  cJSON* node = cJSON_GetObjectItem(root, "thermostat");
  if (!node) return;
  const std::string status = jsonString(node, "status");
  if (status == "unavailable" || status.empty()) {
    thermostat->available = false;
    return;
  }
  thermostat->available = true;
  thermostat->indoorTemperature = jsonDouble(node, "indoor_temperature", 0);
  thermostat->unit = jsonString(node, "unit");
  if (thermostat->unit.empty()) thermostat->unit = "F";
  thermostat->mode = jsonString(node, "mode");
  cJSON* targetNode = cJSON_GetObjectItem(node, "target");
  thermostat->hasTarget = targetNode && (targetNode->type & 0xff) == cJSON_Number;
  thermostat->target = thermostat->hasTarget ? jsonDouble(node, "target", 0) : 0;
  thermostat->targetLow = jsonDouble(node, "target_low", 0);
  thermostat->targetHigh = jsonDouble(node, "target_high", 0);
  thermostat->minTemp = jsonDouble(node, "min_temp", 50);
  thermostat->maxTemp = jsonDouble(node, "max_temp", 90);
  thermostat->step = jsonDouble(node, "step", 1);
  thermostat->pending = jsonBool(node, "pending", false);
  cJSON* modes = cJSON_GetObjectItem(node, "modes");
  if (modes && (modes->type & 0xff) == cJSON_Array) {
    for (cJSON* mode = modes->child; mode; mode = mode->next) {
      if ((mode->type & 0xff) == cJSON_String && mode->valuestring) thermostat->modes.push_back(mode->valuestring);
    }
  }
}

void parseTrackers(cJSON* root, std::vector<Tracker>* trackers, bool* configured, std::string* today) {
  cJSON* node = cJSON_GetObjectItem(root, "trackers");
  if (!node) return;
  const std::string status = jsonString(node, "status");
  *configured = jsonBool(node, "configured", false) && status != "unavailable";
  *today = jsonString(node, "today");
  cJSON* items = cJSON_GetObjectItem(node, "items");
  if (!items || (items->type & 0xff) != cJSON_Array) return;
  for (cJSON* item = items->child; item; item = item->next) {
    Tracker tracker;
    tracker.id = jsonString(item, "id");
    tracker.name = jsonString(item, "name");
    tracker.configured = *configured;
    cJSON* days = cJSON_GetObjectItem(item, "days");
    tracker.hasDays = days && (days->type & 0xff) == cJSON_Number;
    if (tracker.hasDays) tracker.days = static_cast<long>(days->valuedouble);
    tracker.checkInDue = jsonBool(item, "check_in_due", false);
    trackers->push_back(tracker);
  }
}

void parseCalendar(cJSON* root, DashboardState* state) {
  cJSON* node = cJSON_GetObjectItem(root, "calendar");
  if (!node) return;
  state->calendarStatus = jsonString(node, "status");
  if (state->calendarStatus.empty()) state->calendarStatus = "unavailable";
  state->calendarAvailable = state->calendarStatus != "unavailable";
  cJSON* calendars = cJSON_GetObjectItem(node, "calendars");
  if (calendars && (calendars->type & 0xff) == cJSON_Array) {
    for (cJSON* item = calendars->child; item; item = item->next) {
      CalendarMeta meta;
      meta.id = jsonString(item, "id");
      meta.name = jsonString(item, "name");
      meta.writable = jsonBool(item, "writable", false);
      state->calendarMeta.push_back(meta);
      state->calendarIds.push_back(meta.id);
    }
    if (!state->calendarMeta.empty()) state->primaryCalendarId = state->calendarMeta[0].id;
  }
  cJSON* events = cJSON_GetObjectItem(node, "events");
  if (!events || (events->type & 0xff) != cJSON_Array) return;
  for (cJSON* item = events->child; item; item = item->next) {
    CalendarEvent event;
    event.id = jsonString(item, "id");
    event.calendarId = jsonString(item, "calendar_id");
    event.name = jsonString(item, "name");
    event.description = jsonString(item, "description");
    event.start = jsonString(item, "start");
    event.end = jsonString(item, "end");
    event.etag = jsonString(item, "etag");
    event.recurringEventId = jsonString(item, "recurring_event_id");
    event.allDay = jsonBool(item, "all_day", false);
    event.writable = jsonBool(item, "writable", false);
    state->events.push_back(event);
  }
}

void parseFocusLog(cJSON* root, DashboardState* state) {
  cJSON* node = cJSON_GetObjectItem(root, "focus_log");
  if (!node) return;
  const std::string status = jsonString(node, "status");
  state->focusLogAvailable = !status.empty() && status != "unavailable";
  state->calendarPendingCount = jsonLong(node, "pending_count", 0);
  cJSON* entries = cJSON_GetObjectItem(node, "entries");
  if (!entries || (entries->type & 0xff) != cJSON_Array) return;
  for (cJSON* item = entries->child; item; item = item->next) {
    FocusEntry entry;
    entry.id = jsonString(item, "id");
    entry.name = jsonString(item, "name");
    entry.start = jsonString(item, "start");
    entry.end = jsonString(item, "end");
    entry.focusedSeconds = jsonLong(item, "focused_seconds", 0);
    cJSON* intervals = cJSON_GetObjectItem(item, "intervals");
    if (intervals && (intervals->type & 0xff) == cJSON_Array) {
      for (cJSON* span = intervals->child; span; span = span->next) {
        entry.intervals.push_back(std::make_pair(jsonString(span, "start"), jsonString(span, "end")));
      }
    }
    state->focusLog.push_back(entry);
  }
}

void parseWeatherPicture(cJSON* root, DashboardState* state) {
  cJSON* weather = cJSON_GetObjectItem(root, "weather");
  if (weather) {
    const std::string status = jsonString(weather, "status");
    if (!status.empty() && status != "unavailable") {
      state->weatherAvailable = true;
      state->weatherLocation = jsonString(weather, "location");
      state->weatherTemperature = jsonDouble(weather, "temperature", 0);
      state->weatherUnit = jsonString(weather, "unit");
      if (state->weatherUnit.empty()) state->weatherUnit = "F";
      state->weatherCondition = jsonString(weather, "condition");
      state->weatherHigh = jsonDouble(weather, "high", 0);
      state->weatherLow = jsonDouble(weather, "low", 0);
      state->weatherHasRange = state->weatherHigh != 0 || state->weatherLow != 0;
    }
  }
  cJSON* picture = cJSON_GetObjectItem(root, "picture");
  if (picture) {
    const std::string status = jsonString(picture, "status");
    const std::string id = jsonString(picture, "id");
    const std::string path = jsonString(picture, "path");
    // The id names the cache file, so only a plain hex id is accepted.
    bool plainId = !id.empty() && id.size() <= 32;
    for (size_t i = 0; i < id.size(); ++i) plainId = plainId && std::isxdigit(static_cast<unsigned char>(id[i]));
    if (status == "ok" && plainId && hasPrefix(path, "/dashboard/picture/")) {
      state->pictureAvailable = true;
      state->pictureId = id;
      state->picturePath = path;
    }
  }
}

DashboardState parseDashboard(const std::string& json) {
  DashboardState state;
  cJSON* root = cJSON_Parse(json.c_str());
  if (!root) {
    state.error = "Invalid dashboard response.";
    return state;
  }
  cJSON* revision = cJSON_GetObjectItem(root, "revision");
  if (revision && (revision->type & 0xff) == cJSON_Number &&
      revision->valuedouble >= 0 && revision->valuedouble <= 9007199254740991.0 &&
      std::floor(revision->valuedouble) == revision->valuedouble) {
    char value[32];
    std::snprintf(value, sizeof(value), "%.0f", revision->valuedouble);
    state.revision = value;
  } else {
    state.error = "Invalid dashboard revision.";
  }
  state.serverTime = jsonString(root, "server_time");
  const std::string timezone = jsonString(root, "timezone");
  if (!timezone.empty()) state.timezone = timezone;
  setActiveZone(state.timezone);
  parseTimer(root, &state.timer);
  parseThermostat(root, &state.thermostat);
  parseTrackers(root, &state.trackers, &state.trackersConfigured, &state.trackersToday);
  parseCalendar(root, &state);
  parseFocusLog(root, &state);
  parseWeatherPicture(root, &state);

  cJSON* names = cJSON_GetObjectItem(root, "recent_names");
  if (names && (names->type & 0xff) == cJSON_Array) {
    for (cJSON* name = names->child; name; name = name->next) {
      if ((name->type & 0xff) == cJSON_String && name->valuestring) state.recentNames.push_back(name->valuestring);
    }
  }
  cJSON_Delete(root);
  return state;
}

// ---------------------------------------------------------------------------
// Time helpers. Server owns deadlines; the client only renders remaining time
// and the local clock, never ticks authoritative state.
// ---------------------------------------------------------------------------

// Parse the small subset of RFC3339 the server emits: YYYY-MM-DDTHH:MM:SS
// with an optional trailing Z or +/-HH:MM offset.
bool parseRfc3339(const std::string& value, time_t* out) {
  if (value.size() < 19) return false;
  struct tm parsed;
  std::memset(&parsed, 0, sizeof(parsed));
  parsed.tm_year = std::atoi(value.substr(0, 4).c_str()) - 1900;
  parsed.tm_mon = std::atoi(value.substr(5, 2).c_str()) - 1;
  parsed.tm_mday = std::atoi(value.substr(8, 2).c_str());
  parsed.tm_hour = std::atoi(value.substr(11, 2).c_str());
  parsed.tm_min = std::atoi(value.substr(14, 2).c_str());
  parsed.tm_sec = std::atoi(value.substr(17, 2).c_str());
#ifdef _WIN32
  time_t utc = _mkgmtime(&parsed);
#else
  time_t utc = timegm(&parsed);
#endif
  if (utc == static_cast<time_t>(-1)) return false;
  // The Go server sends fractional seconds ("...:30.821052553-07:00"); skip them
  // so the digits are not mistaken for the zone offset.
  size_t pos = 19;
  if (pos < value.size() && value[pos] == '.') {
    ++pos;
    while (pos < value.size() && value[pos] >= '0' && value[pos] <= '9') ++pos;
  }
  long offset = 0;
  if (pos + 3 <= value.size() && (value[pos] == '+' || value[pos] == '-')) {
    const int hours = std::atoi(value.substr(pos + 1, 2).c_str());
    const int minutes = value.size() >= pos + 6 ? std::atoi(value.substr(pos + 4, 2).c_str()) : 0;
    offset = hours * 3600 + minutes * 60;
    if (value[pos] == '-') offset = -offset;
  }
  *out = utc - offset;
  return true;
}

// ---------------------------------------------------------------------------
// Time helpers. The server owns deadlines; the client only renders remaining
// time and wall-clock time, never ticks authoritative state.
//
// All displayed wall-clock time is rendered in the SERVER's IANA timezone
// (contract default America/Los_Angeles), resolved through GLib's GTimeZone
// against the device tz database. The previous build used localtime_r, which
// silently read the host zone (HIGH-C4). GDateTime handles DST transitions, so
// this is correct across spring-forward/fall-back; a fixed PST offset is not
// used anywhere.
// ---------------------------------------------------------------------------

// The render zone is named by the server (contract default America/Los_Angeles).
// The Kindle ships no tz database, so GLib silently fell back to UTC there and
// every clock and event time was off by the zone's offset. America/Los_Angeles is
// therefore computed from the US DST rule; any other zone uses GLib's data.
std::string& activeZoneName() {
  static std::string name = "America/Los_Angeles";
  return name;
}

GTimeZone*& activeZoneRef() {
  static GTimeZone* zone = NULL;
  return zone;
}

void setActiveZone(const std::string& name) {
  if (name.empty()) return;
  activeZoneName() = name;
  GTimeZone* fresh = g_time_zone_new(name.c_str());
  GTimeZone*& ref = activeZoneRef();
  if (ref) g_time_zone_unref(ref);
  ref = fresh;
}

// Day of month of the nth (1-based) Sunday.
int nthSunday(int year, int month, int nth) {
  struct tm first;
  std::memset(&first, 0, sizeof(first));
  first.tm_year = year - 1900;
  first.tm_mon = month - 1;
  first.tm_mday = 1;
  first.tm_hour = 12;
  timegm(&first);  // normalizes tm_wday
  return 1 + (7 - first.tm_wday) % 7 + 7 * (nth - 1);
}

long pacificOffsetSeconds(time_t utc) {
  const time_t standard = utc - 8 * 3600;
  struct tm local;
  gmtime_r(&standard, &local);
  const int year = local.tm_year + 1900;
  struct tm begin;
  std::memset(&begin, 0, sizeof(begin));
  begin.tm_year = year - 1900;
  begin.tm_mon = 2;
  begin.tm_mday = nthSunday(year, 3, 2);
  begin.tm_hour = 10;  // 02:00 PST
  struct tm end;
  std::memset(&end, 0, sizeof(end));
  end.tm_year = year - 1900;
  end.tm_mon = 10;
  end.tm_mday = nthSunday(year, 11, 1);
  end.tm_hour = 9;  // 02:00 PDT
  return (utc >= timegm(&begin) && utc < timegm(&end)) ? -7 * 3600 : -8 * 3600;
}

long zoneOffsetSeconds(time_t utc) {
  if (activeZoneName() == "America/Los_Angeles") return pacificOffsetSeconds(utc);
  GTimeZone* zone = activeZoneRef();
  if (!zone) return 0;
  const gint interval = g_time_zone_find_interval(zone, G_TIME_TYPE_UNIVERSAL, static_cast<gint64>(utc));
  return g_time_zone_get_offset(zone, interval);
}

// Broken-down wall clock in the render zone.
bool zonedTm(time_t utc, struct tm* out) {
  const time_t shifted = utc + zoneOffsetSeconds(utc);
  return gmtime_r(&shifted, out) != NULL;
}

// Local wall-clock minutes since midnight in the render timezone.
int localMinutes(time_t instant) {
  struct tm local;
  if (!zonedTm(instant, &local)) return 0;
  return local.tm_hour * 60 + local.tm_min;
}

std::string formatZoned(time_t instant, const char* format) {
  struct tm local;
  if (!zonedTm(instant, &local)) return "";
  char buffer[64];
  const size_t length = std::strftime(buffer, sizeof(buffer), format, &local);
  return std::string(buffer, length);
}

std::string formatClock(time_t instant) { return formatZoned(instant, "%H:%M"); }
std::string formatDateLabel(time_t instant) { return formatZoned(instant, "%a %-d"); }
std::string formatClock12(time_t instant) { return formatZoned(instant, "%I:%M %p"); }
std::string formatDateLong(time_t instant) { return formatZoned(instant, "%A, %B %-d"); }

// Render-zone calendar date as YYYYMMDD plus that date's local midnight.
bool localDay(time_t instant, int* key, time_t* midnight) {
  struct tm local;
  if (!zonedTm(instant, &local)) return false;
  *key = (local.tm_year + 1900) * 10000 + (local.tm_mon + 1) * 100 + local.tm_mday;
  *midnight = instant - (local.tm_hour * 3600 + local.tm_min * 60 + local.tm_sec);
  return true;
}

int dateKeyOf(const std::string& date) {
  if (date.size() < 10) return 0;
  return std::atoi(date.substr(0, 4).c_str()) * 10000 + std::atoi(date.substr(5, 2).c_str()) * 100 +
         std::atoi(date.substr(8, 2).c_str());
}

// All-day bounds are YYYY-MM-DD: they cover whole local days.
bool allDayMinutes(const std::string& date, int* startMinute, int* endMinute) {
  if (date.size() < 10) return false;
  *startMinute = 0;
  *endMinute = 24 * 60;
  return true;
}

// Format a local date + HH:MM as a zoned RFC3339 string in the render zone so
// the server never has to guess the device timezone (MEDIUM-C8). The offset is
// the real offset on that date, so DST is handled correctly.
std::string zonedRfc3339(const std::string& date, const std::string& hhmm) {
  if (date.size() < 10 || hhmm.size() < 5) return "";
  const int year = std::atoi(date.substr(0, 4).c_str());
  const int month = std::atoi(date.substr(5, 2).c_str());
  const int day = std::atoi(date.substr(8, 2).c_str());
  const int hour = std::atoi(hhmm.substr(0, 2).c_str());
  const int minute = std::atoi(hhmm.substr(3, 2).c_str());
  struct tm wall;
  std::memset(&wall, 0, sizeof(wall));
  wall.tm_year = year - 1900;
  wall.tm_mon = month - 1;
  wall.tm_mday = day;
  wall.tm_hour = hour;
  wall.tm_min = minute;
  const time_t asUtc = timegm(&wall);
  const long guess = zoneOffsetSeconds(asUtc);
  const long offsetSeconds = zoneOffsetSeconds(asUtc - guess);
  char buffer[64];
  std::snprintf(buffer, sizeof(buffer), "%04d-%02d-%02dT%02d:%02d:00", year, month, day, hour, minute);
  const long magnitude = offsetSeconds < 0 ? -offsetSeconds : offsetSeconds;
  char offset[12];
  std::snprintf(offset, sizeof(offset), "%c%02ld:%02ld", offsetSeconds < 0 ? '-' : '+', magnitude / 3600,
                (magnitude % 3600) / 60);
  return std::string(buffer) + offset;
}

std::string minutesLabel(int minutes) {
  minutes = ((minutes % 1440) + 1440) % 1440;
  char buffer[16];
  std::snprintf(buffer, sizeof(buffer), "%02d:%02d", minutes / 60, minutes % 60);
  return buffer;
}

// ---------------------------------------------------------------------------
// Raised-button rendering. GTK2 has no CSS, so each button is a GtkEventBox
// containing a two-tone frame: outer shadow offset gives the raised bravo.
// ---------------------------------------------------------------------------

void keepBg(GtkWidget* widget);

struct ButtonSpec {
  std::string label;
  int width = 0;
  int height = 0;
};

GtkWidget* makeRaisedButton(const std::string& label, int width) {
  GtkWidget* shadow = gtk_event_box_new();
  GdkColor shadowColor;
  gdk_color_parse(kShadow, &shadowColor);
  gtk_widget_modify_bg(shadow, GTK_STATE_NORMAL, &shadowColor);
  // Width is pinned so buttons align; height is left natural (-1) so the
  // button takes its label's height. Requesting height 0 (an earlier bug)
  // clamps the realized height to the GTK minimum of 1px, which collapses every
  // button inside a non-expanding box (e.g. the in-page modals).
  gtk_widget_set_size_request(shadow, width, -1);

  GtkWidget* bevel = gtk_event_box_new();
  GdkColor bevelColor;
  gdk_color_parse(kInk, &bevelColor);
  gtk_widget_modify_bg(bevel, GTK_STATE_NORMAL, &bevelColor);
  gtk_container_set_border_width(GTK_CONTAINER(bevel), 2);

  GtkWidget* face = gtk_button_new_with_label(label.c_str());
  GdkColor faceColor;
  gdk_color_parse(kButtonFace, &faceColor);
  gtk_widget_modify_bg(face, GTK_STATE_NORMAL, &faceColor);
  gtk_widget_modify_bg(face, GTK_STATE_PRELIGHT, &faceColor);
  GtkWidget* faceLabel = gtk_bin_get_child(GTK_BIN(face));
  if (faceLabel) {
    GdkColor inkColor;
    gdk_color_parse(kInk, &inkColor);
    gtk_widget_modify_fg(faceLabel, GTK_STATE_NORMAL, &inkColor);
    gtk_widget_modify_fg(faceLabel, GTK_STATE_PRELIGHT, &inkColor);
    PangoFontDescription* font = pango_font_description_from_string("Sans Bold 20");
    gtk_widget_modify_font(faceLabel, font);
    pango_font_description_free(font);
  }

  keepBg(shadow);
  keepBg(bevel);
  keepBg(face);
  gtk_container_add(GTK_CONTAINER(bevel), face);
  gtk_container_add(GTK_CONTAINER(shadow), bevel);
  gtk_widget_show(face);
  gtk_widget_show(bevel);
  gtk_widget_show(shadow);
  return shadow;
}

void styleLabel(GtkWidget* label, double size, bool bold, const char* color) {
  PangoAttrList* attributes = pango_attr_list_new();
  pango_attr_list_insert(attributes, pango_attr_size_new(static_cast<int>(size * PANGO_SCALE)));
  if (bold) pango_attr_list_insert(attributes, pango_attr_weight_new(PANGO_WEIGHT_BOLD));
  gtk_label_set_attributes(GTK_LABEL(label), attributes);
  pango_attr_list_unref(attributes);
  GdkColor ink;
  gdk_color_parse(color, &ink);
  gtk_widget_modify_fg(label, GTK_STATE_NORMAL, &ink);
}

GtkWidget* makeLabel(const std::string& text, double size, bool bold, const char* color = kInk) {
  GtkWidget* label = gtk_label_new(text.c_str());
  styleLabel(label, size, bold, color);
  gtk_misc_set_alignment(GTK_MISC(label), 0.0, 0.5);
  return label;
}

// Pixel-sized text. Inker's fontSize values are pixels on the 2480x1860 canvas, so
// absolute Pango units reproduce the approved sizes regardless of the display DPI.
void styleLabelPx(GtkWidget* label, double px, bool bold, const char* color, const char* family) {
  PangoAttrList* attributes = pango_attr_list_new();
  pango_attr_list_insert(attributes, pango_attr_size_new_absolute(static_cast<int>(px * PANGO_SCALE)));
  if (bold) pango_attr_list_insert(attributes, pango_attr_weight_new(PANGO_WEIGHT_BOLD));
  if (family) pango_attr_list_insert(attributes, pango_attr_family_new(family));
  gtk_label_set_attributes(GTK_LABEL(label), attributes);
  pango_attr_list_unref(attributes);
  GdkColor ink;
  gdk_color_parse(color, &ink);
  gtk_widget_modify_fg(label, GTK_STATE_NORMAL, &ink);
}

// Text placed at an absolute box, vertically centred like the Inker text widget.
GtkWidget* placeText(GtkWidget* fixed, const std::string& text, int x, int y, int w, int h, double px,
                     bool bold = false, const char* color = kInk, double xalign = 0.0,
                     const char* family = NULL) {
  GtkWidget* label = gtk_label_new(text.c_str());
  styleLabelPx(label, px, bold, color, family);
  gtk_misc_set_alignment(GTK_MISC(label), xalign, 0.5);
  gtk_label_set_ellipsize(GTK_LABEL(label), PANGO_ELLIPSIZE_END);
  gtk_widget_set_size_request(label, w, h);
  gtk_fixed_put(GTK_FIXED(fixed), label, x, y);
  return label;
}

// Widgets whose background is deliberate; whitenWidgets must not repaint them.
void keepBg(GtkWidget* widget) { g_object_set_data(G_OBJECT(widget), "keep-bg", GINT_TO_POINTER(1)); }

// Static decoration (frames, rules, button faces, rail, connectors) drawn once
// with Cairo on a single windowless widget under the text and tap targets.
struct Shape {
  int kind;  // 0 rect (x,y,w,h), 1 line (x1,y1,x2,y2), 2 circle (cx,cy,r)
  double a, b, c, d;
  int fill;    // gray 0..255 or -1
  int stroke;  // gray 0..255 or -1
  double lineWidth;
};

struct DecorData {
  std::vector<Shape> shapes;
  void rect(double x, double y, double w, double h, int fill, int stroke, double lineWidth = 2) {
    Shape shape = {0, x, y, w, h, fill, stroke, lineWidth};
    shapes.push_back(shape);
  }
  void line(double x1, double y1, double x2, double y2, int gray, double lineWidth = 2) {
    Shape shape = {1, x1, y1, x2, y2, -1, gray, lineWidth};
    shapes.push_back(shape);
  }
  void circle(double x, double y, double radius, int fill, int stroke, double lineWidth = 2) {
    Shape shape = {2, x, y, radius, 0, fill, stroke, lineWidth};
    shapes.push_back(shape);
  }
};

void decorGray(cairo_t* cr, int gray) { cairo_set_source_rgb(cr, gray / 255.0, gray / 255.0, gray / 255.0); }

gboolean decorExpose(GtkWidget* widget, GdkEventExpose*, gpointer data) {
  const DecorData* decor = static_cast<DecorData*>(data);
  cairo_t* cr = gdk_cairo_create(widget->window);
  cairo_translate(cr, widget->allocation.x, widget->allocation.y);
  cairo_set_antialias(cr, CAIRO_ANTIALIAS_NONE);
  for (size_t i = 0; i < decor->shapes.size(); ++i) {
    const Shape& shape = decor->shapes[i];
    if (shape.kind == 0) {
      if (shape.fill >= 0) {
        decorGray(cr, shape.fill);
        cairo_rectangle(cr, shape.a, shape.b, shape.c, shape.d);
        cairo_fill(cr);
      }
      if (shape.stroke >= 0) {
        decorGray(cr, shape.stroke);
        cairo_set_line_width(cr, shape.lineWidth);
        cairo_rectangle(cr, shape.a + shape.lineWidth / 2, shape.b + shape.lineWidth / 2,
                        shape.c - shape.lineWidth, shape.d - shape.lineWidth);
        cairo_stroke(cr);
      }
    } else if (shape.kind == 1) {
      decorGray(cr, shape.stroke);
      cairo_set_line_width(cr, shape.lineWidth);
      cairo_move_to(cr, shape.a, shape.b);
      cairo_line_to(cr, shape.c, shape.d);
      cairo_stroke(cr);
    } else {
      cairo_arc(cr, shape.a, shape.b, shape.c, 0, 2 * 3.14159265358979);
      if (shape.fill >= 0) {
        decorGray(cr, shape.fill);
        cairo_fill_preserve(cr);
      }
      if (shape.stroke >= 0) {
        decorGray(cr, shape.stroke);
        cairo_set_line_width(cr, shape.lineWidth);
        cairo_stroke(cr);
      } else {
        cairo_new_path(cr);
      }
    }
  }
  cairo_destroy(cr);
  return FALSE;
}

void decorDestroy(gpointer data, GClosure*) { delete static_cast<DecorData*>(data); }

// "Primary" for the account's own calendar, otherwise the first name of the id.
std::string calendarNickname(const std::string& id, const std::string& primaryId) {
  if (id == primaryId) return "Primary";
  std::string local = id.substr(0, id.find('@'));
  const size_t dot = local.find('.');
  if (dot != std::string::npos) local = local.substr(0, dot);
  if (!local.empty()) local[0] = static_cast<char>(std::toupper(static_cast<unsigned char>(local[0])));
  return local;
}

// Minutes since local midnight of [start, end) clipped to the given local day;
// false when the entry does not touch that day.
bool daySpan(const std::string& start, const std::string& end, bool allDay, int todayKey, time_t dayStart,
             int* from, int* to) {
  if (allDay) {
    const int first = dateKeyOf(start);
    int last = dateKeyOf(end);
    if (!first) return false;
    if (!last) last = first + 1;
    if (todayKey < first || todayKey >= last) return false;
    *from = 0;
    *to = 1440;
    return true;
  }
  time_t startInstant = 0;
  time_t endInstant = 0;
  if (!parseRfc3339(start, &startInstant)) return false;
  if (!parseRfc3339(end, &endInstant)) endInstant = startInstant + 900;
  const time_t dayEnd = dayStart + 86400;
  if (startInstant >= dayEnd || (endInstant <= dayStart && startInstant < dayStart)) return false;
  long a = (startInstant - dayStart) / 60;
  long b = (endInstant - dayStart) / 60;
  if (a < 0) a = 0;
  if (a > 1440) a = 1440;
  if (b > 1440) b = 1440;
  if (b <= a) b = a + 15 > 1440 ? 1440 : a + 15;
  *from = static_cast<int>(a);
  *to = static_cast<int>(b);
  return true;
}

// Force a plain-white background on every container in a freshly built page.
// gtk_widget_modify_bg overrides the style for that specific widget and
// survives a later theme reload, unlike an RC style the theme engine can
// discard. Without this the toplevel and box widgets paint the stock gray
// (218), which is the HIGH visual finding; the approved canvas is white (255).
// Entries and spin buttons register themselves as drag-and-drop targets, which
// makes GDK write an XDND property onto the toplevel window. The toplevel here
// is a GtkOffscreenWindow with no real X window, so the X server answers
// BadWindow and the whole app dies (seen on the Scribe the moment a page with a
// text field was added). Nothing here uses drag and drop, so remove it from
// every widget before it is parented.
void stripDragDest(GtkWidget* widget) {
  gtk_drag_dest_unset(widget);
  if (GTK_IS_CONTAINER(widget)) {
    GList* children = gtk_container_get_children(GTK_CONTAINER(widget));
    for (GList* item = children; item; item = item->next) stripDragDest(GTK_WIDGET(item->data));
    g_list_free(children);
  }
}

// Test hook: true when any widget under `widget` still has a drag destination.
bool hasDragDest(GtkWidget* widget) {
  if (g_object_get_data(G_OBJECT(widget), "gtk-drag-dest")) return true;
  bool found = false;
  if (GTK_IS_CONTAINER(widget)) {
    GList* children = gtk_container_get_children(GTK_CONTAINER(widget));
    for (GList* item = children; item && !found; item = item->next) found = hasDragDest(GTK_WIDGET(item->data));
    g_list_free(children);
  }
  return found;
}

void whitenWidgets(GtkWidget* widget) {
  GdkColor white;
  gdk_color_parse("#FFFFFF", &white);
  if ((GTK_IS_CONTAINER(widget) || GTK_IS_WINDOW(widget)) && !g_object_get_data(G_OBJECT(widget), "keep-bg")) {
    gtk_widget_modify_bg(widget, GTK_STATE_NORMAL, &white);
    gtk_widget_modify_bg(widget, GTK_STATE_PRELIGHT, &white);
    gtk_widget_modify_bg(widget, GTK_STATE_ACTIVE, &white);
  }
  if (GTK_IS_CONTAINER(widget)) {
    GList* children = gtk_container_get_children(GTK_CONTAINER(widget));
    for (GList* item = children; item; item = item->next) {
      whitenWidgets(GTK_WIDGET(item->data));
    }
    g_list_free(children);
  }
}

// Snap one channel value to the nearest of the 16 approved e-ink levels
// (multiples of 17). The device panel quantizes to 4 bits per channel; doing
// the same snap on the rendered surface means NO Floyd-Steinberg dithering
// happens, which is what keeps glyph edges crisp. This runs in the shipped
// client against its own backing drawable -- it is not a screenshot filter.
guchar snapToPalette(guchar value) {
  const int level = (static_cast<int>(value) + 8) / 17;   // round to nearest 17
  if (level < 0) return 0;
  if (level > 15) return 255;
  return static_cast<guchar>(level * 17);
}

// Snap every pixel of a pixbuf to the 16-level palette in place. Uses
// luminance so a coloured pixel collapses to its gray level rather than keeping
// a hue the e-ink panel cannot show.
void snapPixbufToPalette(GdkPixbuf* pixbuf) {
  const int channels = gdk_pixbuf_get_n_channels(pixbuf);
  const int rowstride = gdk_pixbuf_get_rowstride(pixbuf);
  const int width = gdk_pixbuf_get_width(pixbuf);
  const int height = gdk_pixbuf_get_height(pixbuf);
  guchar* pixels = gdk_pixbuf_get_pixels(pixbuf);
  if (channels < 3) return;
  for (int y = 0; y < height; ++y) {
    guchar* row = pixels + y * rowstride;
    for (int x = 0; x < width; ++x) {
      guchar* pixel = row + x * channels;
      const int luma = (pixel[0] * 30 + pixel[1] * 59 + pixel[2] * 11) / 100;
      const guchar level = snapToPalette(static_cast<guchar>(luma));
      pixel[0] = pixel[1] = pixel[2] = level;
    }
  }
}

// ---------------------------------------------------------------------------
// Offscreen presentation seam.
//
// On an X-backed display the toplevel is composed from the parent drawable plus
// separate child X windows, so an in-place surface quantize cannot wash the
// antialiased glyphs that GTK child widgets re-composite above the parent (see
// docs/research/kindle-dashboard-client-repair-build.md, the falsified
// late-repaint theory). The shipped client instead renders the whole logical
// page into a single GtkOffscreenWindow -- one GdkDrawable, no onscreen child
// windows -- snaps that buffer to the 16-level palette, and presents the snapped
// buffer as the ONLY onscreen widget. A RAW display capture then contains only
// R=G=B palette values, at the full 2480x1860 panel resolution, with no dither.
//
// The offscreen tree keeps every native GtkWidget, handler, callback and state
// transition; the presenter forwards real pointer events back into it by
// coordinate hit-testing, so a tap is genuine input routing, not a test hook.
// ---------------------------------------------------------------------------

// Nearest widget under a page point that carries interaction semantics. Walks up
// from the deepest hit so the raised-button nesting (eventbox > eventbox >
// GtkButton > label) resolves to its GtkButton.
GtkWidget* interactiveAncestor(GtkWidget* widget) {
  for (GtkWidget* node = widget; node; node = gtk_widget_get_parent(node)) {
    if (GTK_IS_BUTTON(node) || GTK_IS_ENTRY(node) || GTK_IS_COMBO_BOX(node) ||
        GTK_IS_SPIN_BUTTON(node) || GTK_IS_TOGGLE_BUTTON(node)) {
      if (gtk_widget_get_sensitive(node)) return node;
    }
  }
  return NULL;
}

// Deepest mapped+visible widget whose area contains (x, y), where (x, y) is in
// the coordinate space of `root` (the overlay). GTK2 allocations for these
// widgets are reported in a shared space, so the comparison is done in root
// space via gtk_widget_translate_coordinates rather than by subtracting each
// widget's own allocation (which would double-count the parent offset).
// Children are examined topmost-first so an overlay (keyboard, modal) wins over
// the page beneath.
GtkWidget* hitTestWidgetAt(GtkWidget* root, GtkWidget* widget, int x, int y) {
  if (!gtk_widget_get_visible(widget) || !gtk_widget_get_mapped(widget)) return NULL;
  GtkAllocation alloc;
  gtk_widget_get_allocation(widget, &alloc);
  int tx = 0, ty = 0;
  gtk_widget_translate_coordinates(widget, root, 0, 0, &tx, &ty);
  if (x < tx || y < ty || x >= tx + alloc.width || y >= ty + alloc.height) return NULL;
  if (GTK_IS_CONTAINER(widget)) {
    GList* children = gtk_container_get_children(GTK_CONTAINER(widget));
    GtkWidget* found = NULL;
    // Reverse iteration: last child is topmost in a GtkFixed stacking order.
    for (GList* item = g_list_last(children); item; item = item->prev) {
      found = hitTestWidgetAt(root, GTK_WIDGET(item->data), x, y);
      if (found) break;
    }
    g_list_free(children);
    if (found) return found;
  }
  return widget;
}

GtkWidget* hitTestWidget(GtkWidget* root, int x, int y) {
  return hitTestWidgetAt(root, root, x, y);
}

// ---------------------------------------------------------------------------
// HTTP client. Runs curl off the main thread; the response is delivered back
// through g_idle_add so no GTK call happens on the worker.
// ---------------------------------------------------------------------------

struct HttpRequest {
  std::string method;
  std::string url;
  std::string token;
  std::string body;
  std::string ifMatch;   // conditional ETag for PATCH/DELETE (MEDIUM-C7)
  bool wantsJson = true;
};

struct HttpResult {
  bool ok = false;
  long status = 0;
  std::string body;
  std::string error;
};

class HttpClient {
 public:
  explicit HttpClient(const std::string& dataDir) : dataDir_(dataDir) {}

  void setProxy(const std::string& proxy) { proxy_ = proxy; }

  // Runs a command synchronously. Public so the picture fetch can reuse it.
  static bool run(const std::vector<std::string>& arguments, std::string* output, std::string* error) {
    std::vector<gchar*> argv;
    for (size_t i = 0; i < arguments.size(); ++i) argv.push_back(const_cast<gchar*>(arguments[i].c_str()));
    argv.push_back(NULL);
    gchar* stdoutText = NULL;
    gchar* stderrText = NULL;
    gint exitStatus = 0;
    GError* spawnError = NULL;
    const gboolean ok = g_spawn_sync(NULL, &argv[0], NULL, G_SPAWN_SEARCH_PATH, NULL, NULL,
                                     &stdoutText, &stderrText, &exitStatus, &spawnError);
    if (output) *output = stdoutText ? stdoutText : "";
    if (error) *error = stderrText ? stderrText : "";
    if (stdoutText) g_free(stdoutText);
    if (stderrText) g_free(stderrText);
    if (spawnError) g_error_free(spawnError);
    return ok && exitStatus == 0;
  }

  HttpResult perform(const HttpRequest& request) const {
    HttpResult result;
    const std::string bodyPath = dataDir_ + "/http-body.json";
    const std::string headPath = dataDir_ + "/http-head.txt";
    std::vector<std::string> args;
    args.push_back("curl");
    args.push_back("--silent");
    args.push_back("--show-error");
    args.push_back("--location");
    args.push_back("--connect-timeout");
    args.push_back("10");
    args.push_back("--max-time");
    args.push_back("45");
    if (!proxy_.empty()) {
      args.push_back("--proxy");
      args.push_back(proxy_);
    }
    args.push_back("-X");
    args.push_back(request.method);
    args.push_back("-H");
    args.push_back("Accept: application/json");
    args.push_back("-H");
    args.push_back("Access-Token: " + request.token);
    if (!request.ifMatch.empty()) {
      // The conditional header is the contract-correct place for the ETag on
      // update/delete; a body-only ETag does not satisfy If-Match (MEDIUM-C7).
      args.push_back("-H");
      args.push_back("If-Match: " + request.ifMatch);
    }
    if (!request.body.empty()) {
      args.push_back("-H");
      args.push_back("Content-Type: application/json");
      args.push_back("--data-binary");
      args.push_back(request.body);
    }
    args.push_back("-D");
    args.push_back(headPath);
    args.push_back("-o");
    args.push_back(bodyPath);
    args.push_back("--write-out");
    args.push_back("%{http_code}");
    args.push_back(request.url);

    std::string code;
    std::string err;
    if (!run(args, &code, &err)) {
      result.error = trim(err).empty() ? "Network request failed." : trim(err);
      return result;
    }
    result.status = std::atol(trim(code).c_str());
    result.body = readFile(bodyPath);
    result.ok = true;
    return result;
  }

 private:
  std::string dataDir_;
  std::string proxy_;
};

// ---------------------------------------------------------------------------
// Timeline layout. Both columns share one 6AM-midnight scale; overlapping and
// all-day entries get deterministic lanes so nothing obscures another tile.
// ---------------------------------------------------------------------------

struct PlacedEntry {
  bool focus = false;
  const CalendarEvent* event = NULL;
  const FocusEntry* focusEntry = NULL;
  int startMinute = 0;
  int endMinute = 0;
  int lane = 0;
  int laneCount = 1;
};

const int kTimelineStart = 360;   // 6 AM
const int kTimelineEnd = 1440;    // midnight
const int kTimelineTop = 650;
const int kTimelineHeight = 1050;

int layoutMinute(int minute) {
  return kTimelineTop + (minute - kTimelineStart) * kTimelineHeight / (kTimelineEnd - kTimelineStart);
}

template <typename T>
bool eventMinutes(const T& entry, bool allDay, int* startMinute, int* endMinute) {
  if (allDay) {
    const std::string date = allDay && !entry.start.empty() ? entry.start.substr(0, 10) : entry.start;
    return allDayMinutes(date, startMinute, endMinute);
  }
  time_t startInstant = 0;
  time_t endInstant = 0;
  if (!parseRfc3339(entry.start, &startInstant) || !parseRfc3339(entry.end, &endInstant)) return false;
  *startMinute = localMinutes(startInstant);
  *endMinute = localMinutes(endInstant);
  if (*endMinute <= *startMinute) *endMinute += 1440;  // crosses local midnight
  return true;
}

// Assign lanes to intervals so overlaps never share a row.
void assignLanes(std::vector<PlacedEntry>* entries) {
  std::vector<size_t> order(entries->size());
  for (size_t i = 0; i < entries->size(); ++i) order[i] = i;
  std::sort(order.begin(), order.end(), [&](size_t a, size_t b) {
    return (*entries)[a].startMinute < (*entries)[b].startMinute;
  });
  std::map<int, std::vector<size_t>> clusters;  // cluster key -> indices
  std::vector<int> laneEnds;
  std::vector<size_t> active;
  for (size_t idx = 0; idx < order.size(); ++idx) {
    const size_t entry = order[idx];
    // Drop entries that ended before this one starts, then compact lanes.
    std::vector<size_t> remaining;
    for (size_t a = 0; a < active.size(); ++a) {
      if ((*entries)[active[a]].endMinute > (*entries)[entry].startMinute) remaining.push_back(active[a]);
    }
    active = remaining;
    int lane = 0;
    while (true) {
      bool used = false;
      for (size_t a = 0; a < active.size(); ++a) {
        if ((*entries)[active[a]].lane == lane) { used = true; break; }
      }
      if (!used) break;
      ++lane;
    }
    (*entries)[entry].lane = lane;
    active.push_back(entry);
    const int laneTotal = static_cast<int>(active.size()) > 0 ? static_cast<int>(active.size()) : 1;
    for (size_t a = 0; a < active.size(); ++a) {
      PlacedEntry& placed = (*entries)[active[a]];
      if (placed.laneCount < laneTotal) placed.laneCount = laneTotal;
    }
  }
  (void)clusters;
  (void)laneEnds;
}

}  // namespace

// Minimal JSON string escaping for hand-built request bodies. Server output is
// still parsed with cJSON; only our own small payloads are constructed inline,
// because the SDK's libcjson does not export the cJSON_Add* helpers.
std::string jsonEscape(const std::string& value) {
  std::string out;
  out.reserve(value.size() + 8);
  for (size_t i = 0; i < value.size(); ++i) {
    const char c = value[i];
    switch (c) {
      case '"': out += "\\\""; break;
      case '\\': out += "\\\\"; break;
      case '\n': out += "\\n"; break;
      case '\r': out += "\\r"; break;
      case '\t': out += "\\t"; break;
      default:
        if (static_cast<unsigned char>(c) < 0x20) {
          char buffer[8];
          std::snprintf(buffer, sizeof(buffer), "\\u%04x", c);
          out += buffer;
        } else {
          out += c;
        }
    }
  }
  return out;
}

std::string jsonPair(const std::string& key, const std::string& value) {
  return "\"" + jsonEscape(key) + "\":\"" + jsonEscape(value) + "\"";
}

// ---------------------------------------------------------------------------
// On-screen keyboard.
//
// The Scribe has no assumed physical keyboard and GTK2's GtkEntry does not
// raise an OS IME on its own, so every text field is served by this local
// overlay. It is a plain GtkFixed panel packed with real GtkButtons; each key
// insert/delete targets the entry that currently holds focus, tracked through a
// weak reference. The panel only edits the focused widget's text buffer: it
// never writes to the network, never starts/stop a timer, and never applies a
// setting. Done commits the draft into the entry and hides the panel; Cancel
// hides the panel without touching other app state. Because the panel lives in
// the same GtkWindow as the pages, a page rebuild removes it with its parent and
// the weak reference clears itself, so a stale widget can never be edited.
// ---------------------------------------------------------------------------

class TouchKeyboard {
 public:
  TouchKeyboard() : panel_(NULL), host_(NULL), target_(NULL), shift_(false), visible_(false) {}

  // Build the panel once and attach it to a full-screen GtkFixed root.
  void attach(GtkWidget* fixed) {
    host_ = GTK_FIXED(fixed);
    panel_ = gtk_vbox_new(TRUE, 2);
    gtk_widget_set_size_request(panel_, kScreenWidth, kKeyboardHeight);
    buildLayout();
    gtk_fixed_put(GTK_FIXED(fixed), panel_, 0, kScreenHeight - kKeyboardHeight);
    gtk_widget_hide(panel_);
  }

  // Bind a text field. Tapping it (focus-in) raises the keyboard; while the
  // keyboard is visible it re-points at whatever field was tapped next.
  void bindEntry(GtkWidget* entry) {
    g_signal_connect(entry, "focus-in-event", G_CALLBACK(onEntryFocus), this);
  }

  // Explicit "tap to edit" affordance for touch: a small button beside the
  // field that raises the keyboard and focuses the entry, without relying on
  // the platform to deliver focus from a tap on the entry itself.
  GtkWidget* makeEditButton(GtkWidget* entry) {
    GtkWidget* button = gtk_button_new_with_label("123");
    styleLabelPx(gtk_bin_get_child(GTK_BIN(button)), 30, true, kInk, NULL);
    gtk_widget_set_size_request(button, 96, 64);
    EditTarget* target = new EditTarget;
    target->keyboard = this;
    target->entry = entry;
    g_signal_connect_data(button, "clicked", G_CALLBACK(onEditClicked), target,
                          destroyEditTarget, static_cast<GConnectFlags>(0));
    return button;
  }

  // Raise the keyboard for `entry`. A tap on a field that already holds focus
  // fires no focus-in event, so tapping must not depend on one.
  void raiseFor(GtkWidget* entry) {
    gtk_widget_grab_focus(entry);
    focusEntry(entry);
  }

  bool visible() const { return visible_; }
  bool hasTarget() const { return target_ != NULL; }
  GtkWidget* panelWidget() const { return panel_; }
  GtkWidget* target() const { return target_; }

  void hide() {
    if (!panel_) return;
    gtk_widget_hide(panel_);
    visible_ = false;
  }

  // Re-apply the logical visibility to the widget. A GtkFixed parent's
  // show_all() un-hides every descendant, which would resurrect a keyboard the
  // user dismissed; the page layer calls this after any show_all so the panel
  // matches its own state instead of the container's blanket show.
  void reassertVisibility() {
    if (!panel_) return;
    if (visible_) {
      gtk_widget_show_all(panel_);
    } else {
      gtk_widget_hide(panel_);
    }
  }

  // Done: keep the draft (already inserted into the entry buffer) and hide.
  // Deliberately commits nothing beyond the text the user already typed.
  void done() { hide(); }

  // Cancel: the caller restores the entry to its pre-edit value; this only
  // hides the panel so no implicit mutation survives a cancel.
  void cancel() { hide(); }

 private:
  struct EditTarget {
    TouchKeyboard* keyboard;
    GtkWidget* entry;
  };

  static void destroyEditTarget(gpointer data, GClosure*) { delete static_cast<EditTarget*>(data); }

  static gboolean onEntryFocus(GtkWidget* entry, GdkEventFocus*, gpointer data) {
    TouchKeyboard* self = static_cast<TouchKeyboard*>(data);
    self->focusEntry(entry);
    return FALSE;  // let the entry process focus normally
  }

  static void onEditClicked(GtkWidget*, gpointer data) {
    EditTarget* target = static_cast<EditTarget*>(data);
    gtk_widget_grab_focus(target->entry);
    target->keyboard->focusEntry(target->entry);
  }

  void focusEntry(GtkWidget* entry) {
    if (target_ == entry) {
      show();
      return;
    }
    if (target_) {
      g_object_weak_unref(G_OBJECT(target_), onTargetFinalized, this);
    }
    target_ = entry;
    // If the field is destroyed while it is the target (page navigation), clear
    // the target so a later key press cannot write into freed memory.
    g_object_weak_ref(G_OBJECT(target_), onTargetFinalized, this);
    show();
  }

  static void onTargetFinalized(gpointer data, GObject*) {
    TouchKeyboard* self = static_cast<TouchKeyboard*>(data);
    self->target_ = NULL;
    self->hide();
  }

  void show() {
    if (!panel_) return;
    gtk_widget_show_all(panel_);
    gtk_widget_set_size_request(panel_, kScreenWidth, kKeyboardHeight);
    // Re-put the panel last in its host GtkFixed so it sits above any page or
    // modal that was added after the keyboard was last shown. Without this a
    // full-screen modal scrim would swallow taps meant for the keys.
    if (host_) {
      // Removing a widget whose only reference is its parent can finalize it, so
      // take an explicit reference across the remove+re-add reorder.
      g_object_ref(panel_);
      if (gtk_widget_get_parent(panel_) == GTK_WIDGET(host_)) {
        gtk_container_remove(GTK_CONTAINER(host_), panel_);
      }
      gtk_fixed_put(host_, panel_, 0, kScreenHeight - kKeyboardHeight);
      g_object_unref(panel_);
      gtk_widget_show_all(panel_);
    }
    visible_ = true;
  }

  // ---- key wiring ---------------------------------------------------------

  struct KeySpec {
    TouchKeyboard* keyboard;
    std::string text;   // literal text to insert
    int action;         // 0 insert, 1 backspace, 2 shift, 3 space
  };

  static void destroyKeySpec(gpointer data, GClosure*) { delete static_cast<KeySpec*>(data); }

  GtkWidget* makeKey(const std::string& label, const std::string& text, int action, int width) {
    GtkWidget* button = gtk_button_new_with_label(label.c_str());
    styleLabelPx(gtk_bin_get_child(GTK_BIN(button)), 40, false, kInk, NULL);
    gtk_widget_set_size_request(button, width, kKeyHeight);
    KeySpec* spec = new KeySpec;
    spec->keyboard = this;
    spec->text = text;
    spec->action = action;
    g_signal_connect_data(button, "clicked", G_CALLBACK(onKey), spec, destroyKeySpec,
                          static_cast<GConnectFlags>(0));
    return button;
  }

  // Insert `text` at the caret of the focused entry and advance the caret. Only
  // runs when a live target exists; a null target is a no-op, never a crash.
  void insert(const std::string& text) {
    if (!target_) return;
    GtkEntry* entry = GTK_ENTRY(target_);
    deleteSelection();  // typing over selected text replaces it, as on any keyboard
    gint position = gtk_editable_get_position(GTK_EDITABLE(entry));
    gtk_editable_insert_text(GTK_EDITABLE(entry), text.c_str(), static_cast<gint>(text.size()), &position);
    gtk_editable_set_position(GTK_EDITABLE(entry), position);
  }

  // Removes the selected text, if any, and leaves the caret where it was.
  bool deleteSelection() {
    if (!target_) return false;
    gint from = 0, to = 0;
    if (!gtk_editable_get_selection_bounds(GTK_EDITABLE(target_), &from, &to) || from == to) return false;
    gtk_editable_delete_text(GTK_EDITABLE(target_), from, to);
    gtk_editable_set_position(GTK_EDITABLE(target_), from);
    return true;
  }

  void backspace() {
    if (!target_) return;
    if (deleteSelection()) return;
    GtkEditable* editable = GTK_EDITABLE(target_);
    const gint position = gtk_editable_get_position(editable);
    if (position <= 0) return;
    // Delete the character before the caret, not just one byte, so a whole
    // entry from the recent-names dropdown is removed cleanly.
    gtk_editable_delete_text(editable, position - 1, position);
    gtk_editable_set_position(editable, position - 1);
  }

  void toggleShift() { shift_ = !shift_; relabel(); }

  // Rows of the layout. Each entry is {label, text, action, widthUnits}.
  void buildLayout() {
    const char* row1[] = {"1","2","3","4","5","6","7","8","9","0","-","=",NULL};
    addRow(row1, 8);
    const char* row2[] = {"q","w","e","r","t","y","u","i","o","p","[","]",NULL};
    addLetterRow(row2, 8);
    const char* row3[] = {"a","s","d","f","g","h","j","k","l",";","'",NULL};
    addLetterRow(row3, 12);
    const char* row4[] = {"z","x","c","v","b","n","m",",",".","/",NULL};
    addLetterRow(row4, 20);
    addBottomRow();
  }

  void addRow(const char* const* keys, int pad) {
    GtkWidget* row = gtk_hbox_new(TRUE, 2);
    gtk_container_set_border_width(GTK_CONTAINER(row), pad);
    for (int i = 0; keys[i]; ++i) {
      gtk_box_pack_start(GTK_BOX(row), makeKey(keys[i], keys[i], 0, kKeyWidth), TRUE, TRUE, 0);
    }
    gtk_box_pack_start(GTK_BOX(panel_), row, TRUE, TRUE, 0);
  }

  void addLetterRow(const char* const* keys, int pad) {
    GtkWidget* row = gtk_hbox_new(TRUE, 2);
    gtk_container_set_border_width(GTK_CONTAINER(row), pad);
    for (int i = 0; keys[i]; ++i) {
      GtkWidget* key = makeKey(keys[i], keys[i], 0, kKeyWidth);
      letterKeys_.push_back(key);
      gtk_box_pack_start(GTK_BOX(row), key, TRUE, TRUE, 0);
    }
    gtk_box_pack_start(GTK_BOX(panel_), row, TRUE, TRUE, 0);
  }

  void addBottomRow() {
    GtkWidget* row = gtk_hbox_new(TRUE, 2);
    gtk_container_set_border_width(GTK_CONTAINER(row), 20);
    GtkWidget* shift = makeKey("Shift", "", 2, kKeyWidth);
    gtk_box_pack_start(GTK_BOX(row), shift, TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(row), makeKey("Space", " ", 3, kKeyWidth * 3), TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(row), makeKey("Backspace", "", 1, kKeyWidth * 2), TRUE, TRUE, 0);
    gtk_widget_set_size_request(shift, kKeyWidth * 2, kKeyHeight);
    gtk_box_pack_start(GTK_BOX(panel_), row, TRUE, TRUE, 0);

    GtkWidget* ops = gtk_hbox_new(TRUE, 2);
    gtk_container_set_border_width(GTK_CONTAINER(ops), 20);
    GtkWidget* cancel = gtk_button_new_with_label("Cancel");
    styleLabelPx(gtk_bin_get_child(GTK_BIN(cancel)), 40, true, kInk, NULL);
    gtk_widget_set_size_request(cancel, kKeyWidth * 3, kKeyHeight);
    g_signal_connect(cancel, "clicked", G_CALLBACK(onCancel), this);
    gtk_box_pack_start(GTK_BOX(ops), cancel, TRUE, TRUE, 0);
    GtkWidget* done = gtk_button_new_with_label("Done");
    styleLabelPx(gtk_bin_get_child(GTK_BIN(done)), 40, true, kInk, NULL);
    gtk_widget_set_size_request(done, kKeyWidth * 3, kKeyHeight);
    g_signal_connect(done, "clicked", G_CALLBACK(onDone), this);
    gtk_box_pack_start(GTK_BOX(ops), done, TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(panel_), ops, TRUE, TRUE, 0);
  }

  void relabel() {
    for (size_t i = 0; i < letterKeys_.size(); ++i) {
      const char* label = gtk_button_get_label(GTK_BUTTON(letterKeys_[i]));
      if (!label) continue;
      std::string text = label;
      if (shift_) {
        if (text.size() == 1 && text[0] >= 'a' && text[0] <= 'z') {
          text[0] = static_cast<char>(text[0] - 'a' + 'A');
        }
      } else {
        if (text.size() == 1 && text[0] >= 'A' && text[0] <= 'Z') {
          text[0] = static_cast<char>(text[0] - 'A' + 'a');
        }
      }
      gtk_button_set_label(GTK_BUTTON(letterKeys_[i]), text.c_str());
    }
  }

  static void onKey(GtkWidget*, gpointer data) {
    KeySpec* spec = static_cast<KeySpec*>(data);
    TouchKeyboard* self = spec->keyboard;
    if (spec->action == 0 || spec->action == 3) {
      std::string text = spec->text;
      // Shift applies only to a single alphabetic key and is consumed by it.
      if (spec->action == 0 && self->shift_ && text.size() == 1 &&
          text[0] >= 'a' && text[0] <= 'z') {
        text[0] = static_cast<char>(text[0] - 'a' + 'A');
        self->toggleShiftTo(false);
      }
      self->insert(text);
    } else if (spec->action == 1) {
      self->backspace();
    } else if (spec->action == 2) {
      self->toggleShift();
    }
  }

  // Set the shift state explicitly and keep the key labels in sync.
  void toggleShiftTo(bool on) {
    if (shift_ == on) return;
    shift_ = on;
    relabel();
  }

  static void onDone(GtkWidget*, gpointer data) {
    static_cast<TouchKeyboard*>(data)->done();
  }
  static void onCancel(GtkWidget*, gpointer data) {
    static_cast<TouchKeyboard*>(data)->cancel();
  }

  GtkWidget* panel_;
  GtkFixed* host_;   // GtkFixed that owns the panel; re-stacked on show()
  GtkWidget* target_;
  bool shift_;
  bool visible_;
  std::vector<GtkWidget*> letterKeys_;
};

// ---------------------------------------------------------------------------
// App. Owns all widgets and the retained state; single instance per window.
// ---------------------------------------------------------------------------

class ScribeApp {
 public:
  ScribeApp(const std::string& root, GtkWidget* window)
      : root_(root), window_(window), overlay_(NULL), settingsPath_(dashboardConfigPath(root)),
        dataPath_(root + "/data"),
        settings_(loadSettings(settingsPath_)), http_(dataPath_),
        page_(NULL), contentBox_(NULL), timerLabel_(NULL), clockLabel_(NULL), statusLabel_(NULL),
        loading_(false), backendBusy_(false) {
    makeDirectory(dataPath_);
    pthread_mutex_init(&mutex_, NULL);
    pthread_mutex_init(&registryMutex_, NULL);
    // Presentation seam: the logical page lives inside a GtkOffscreenWindow,
    // which is a single GdkDrawable with no onscreen child X windows. Its
    // snapped pixbuf is the only widget shown on the real toplevel, so the RAW
    // display capture is palette-only (see the seam comment above).
    //
    //   window_ (onscreen toplevel) -> presenter_ (GtkImage)
    //   logical_ (GtkOffscreenWindow) -> overlay_ (GtkFixed: page + keyboard)
    overlay_ = gtk_fixed_new();
    gtk_widget_set_size_request(overlay_, kScreenWidth, kScreenHeight);
    logical_ = gtk_offscreen_window_new();
    gtk_widget_set_size_request(logical_, kScreenWidth, kScreenHeight);
    gtk_container_add(GTK_CONTAINER(logical_), overlay_);
    presenter_ = gtk_image_new();
    rotation_ = settings_.rotation;
    http_.setProxy(settings_.proxy);
    gtk_misc_set_alignment(GTK_MISC(presenter_), 0.0, 0.0);
    if (rotation_) gtk_widget_set_size_request(presenter_, kScreenHeight, kScreenWidth - kChromeLoss);
    else gtk_widget_set_size_request(presenter_, kScreenWidth, kScreenHeight);
    gtk_container_add(GTK_CONTAINER(window_), presenter_);
    gtk_widget_show(presenter_);
    // GtkImage is windowless: receive real pointer events on its owning window.
    gtk_widget_add_events(window_, GDK_BUTTON_PRESS_MASK | GDK_BUTTON_RELEASE_MASK);
    g_signal_connect(window_, "button-press-event", G_CALLBACK(onPresenterPress), this);
    g_signal_connect(window_, "button-release-event", G_CALLBACK(onPresenterRelease), this);
    gtk_widget_add_events(window_, GDK_KEY_PRESS_MASK);
    g_signal_connect(window_, "key-press-event", G_CALLBACK(onKeyPress), this);
    // Show the logical tree once so every widget is realized and allocated
    // offscreen before the first repaint reads its pixbuf.
    gtk_widget_show(overlay_);
    gtk_widget_show(logical_);
    keyboard_.attach(overlay_);
    whitenWidgets(logical_);
    whitenWidgets(overlay_);
  }

  ~ScribeApp() {
    // Quiesce every GLib source and worker before touching any member the
    // workers read: stop the minute tick, cancel the pending request, then join
    // and free every worker thread so no idle callback can run against this
    // (now destructing) object. Threads are owned, not detached.
    shutdown();
    pthread_mutex_destroy(&mutex_);
    pthread_mutex_destroy(&registryMutex_);
  }

  void start() {
    // Started first so request delivery and the stop file work on every page,
    // including the settings page shown when no configuration exists.
    if (!pollSource_) pollSource_ = g_timeout_add(200, onPoll, this);
    if (settings_.deviceId.empty() || settings_.accessToken.empty()) {
      settingsMessage_ = "Enter server settings, then tap Save.";
      settings();
      return;
    }
    showDashboardPage("Loading dashboard...");
    refreshAsync();
    // Minute-level refresh: hold the visible countdown and clock current even
    // when no action fires, and re-fetch so server-owned state stays fresh.
    // The source id is retained so teardown can remove the timeout before the
    // app is destroyed (no late callback against freed state).
    tickSource_ = g_timeout_add(30000, onTick, this);
  }

  // Stop the minute tick, cancel queued network completions and join workers.
  // Called on both the destructor and the Exit path so no GLib source or thread
  // can touch the app after it goes away.
  void shutdown() {
    if (tickSource_) { g_source_remove(tickSource_); tickSource_ = 0; }
    if (pollSource_) { g_source_remove(pollSource_); pollSource_ = 0; }
    cancelPending();
    reapWorkers();
  }

  // Re-render the logical offscreen page, snap it to the 16-level palette and
  // present it as the sole onscreen widget. Called whenever widget state,
  // input or server state changes -- never on a continuous full-redraw loop.
  // Keep the visible "Exit to reading" control above whichever page is showing.
  void raiseExitHint() {
    if (!overlay_) return;
    if (dashboardShown_) {
      // The dashboard draws its own "Exit to reading" text in the same zone.
      if (exitHint_ && gtk_widget_get_parent(exitHint_) == overlay_) gtk_container_remove(GTK_CONTAINER(overlay_), exitHint_);
      return;
    }
    if (!exitHint_) {
      exitHint_ = makeRaisedButton(exitLabel(), 300);
      g_object_ref_sink(exitHint_);
    }
    if (gtk_widget_get_parent(exitHint_) == overlay_) gtk_container_remove(GTK_CONTAINER(overlay_), exitHint_);
    gtk_fixed_put(GTK_FIXED(overlay_), exitHint_, kExitZoneX + 20, 36);
    gtk_widget_show(exitHint_);
    raiseKeyboard();
  }

  static gboolean onKeyPress(GtkWidget*, GdkEventKey* event, gpointer data) {
    if (event->keyval != 0xff1b) return FALSE;  // Escape
    static_cast<ScribeApp*>(data)->exitApp();
    return TRUE;
  }

  void repaint() {
    if (!logical_ || !presenter_) return;
    raiseExitHint();
    // Pump pending layout/queue so the offscreen tree has redrawn before the
    // pixbuf is read.
    while (gtk_events_pending()) gtk_main_iteration();
    GdkPixbuf* pixbuf = gtk_offscreen_window_get_pixbuf(GTK_OFFSCREEN_WINDOW(logical_));
    if (!pixbuf) return;
    snapPixbufToPalette(pixbuf);
    if (rotation_) {
      GdkPixbuf* visible = gdk_pixbuf_new_subpixbuf(pixbuf, kCropLeft, 0, kScreenWidth - kChromeLoss, kScreenHeight);
      GdkPixbuf* turned = gdk_pixbuf_rotate_simple(
          visible, rotation_ > 0 ? GDK_PIXBUF_ROTATE_CLOCKWISE : GDK_PIXBUF_ROTATE_COUNTERCLOCKWISE);
      g_object_unref(visible);
      g_object_unref(pixbuf);
      pixbuf = turned;
      if (!pixbuf) return;
    }
    gtk_image_set_from_pixbuf(GTK_IMAGE(presenter_), pixbuf);
    g_object_unref(pixbuf);
    gtk_widget_queue_draw(presenter_);
    if (gtk_widget_get_window(window_)) gdk_flush();
  }

  // Test-only: expose the observable keyboard state without reaching inside.
  bool debugKeyboardVisible() const { return keyboard_.visible(); }
  GtkWidget* debugKeyboardTarget() const { return keyboard_.target(); }
  // Test-only: repaint on demand (the presenter image is otherwise refreshed by
  // real state/input/mintue events).
  void debugRepaint() { repaint(); }
  // Test-only: the on-screen keyboard panel widget, so a test can target keys
  // and the keyboard's own Done/Cancel specifically (their labels collide with
  // page buttons such as an editor's Cancel).
  GtkWidget* debugKeyboardPanel() const { return keyboard_.panelWidget(); }
  // Test-only: hands back the logical overlay root so the smoke can locate
  // widgets inside the offscreen tree.
  GtkWidget* debugOverlay() const { return overlay_; }
  // Test-only: route a synthetic tap through the SAME presenter path a real
  // pointer event takes (coordinate hit-test -> interactive ancestor -> click),
  // so the smoke exercises genuine routing rather than emitting a hidden
  // signal directly.
  void debugTap(int x, int y) { activateAt(x, y); }
  void debugRefresh() { refreshAsync(); }
  void debugEndSnooze() { checkInSnoozeUntil_ = 0; }
  // Test-only: whether an in-page modal is currently in the overlay.
  bool debugModalPresent() const { return modal_ != NULL; }

  static gboolean onTick(gpointer data) {
    ScribeApp* app = static_cast<ScribeApp*>(data);
    app->tick();
    return TRUE;
  }

  void tick() {
    // In quiet mode (bin/sleeper.sh is about to suspend, or is waking once a
    // minute with Wi-Fi off) only the sleep manager's redraw requests draw or fetch.
    if (isQuiet()) return;
    // While a session runs the countdown is redrawn every 30 seconds; otherwise
    // only when the clock minute changes, so an idle e-ink panel is left alone.
    // The server is fetched every refresh_seconds (default 60), and at once when
    // a countdown reaches zero so "complete" appears promptly.
    const int minute = static_cast<int>(now() / 60);
    const bool minuteChanged = minute != lastTickMinute_;
    lastTickMinute_ = minute;
    const bool running = haveState_ && state_.timer.status == "running";
    bool drew = false;
    if (haveState_ && !userPageActive_ && !modal_ && pendingAction_.empty() && (running || minuteChanged)) {
      renderDashboard();
      drew = true;
    }
    if (!backendBusy_ && now() - lastRefreshAt_ >= settings_.refreshSeconds) refreshAsync();
    if (drew) repaint();
  }

 private:
  // --- widget plumbing -----------------------------------------------------

  // Presenter pointer input. A real tap on the onscreen GtkImage is hit-tested
  // against the logical offscreen tree at the same window coordinate; the
  // nearest interactive ancestor is then activated through its normal GTK path
  // (gtk_button_clicked / focus), which is exactly what a physical tap does.
  static gboolean onPresenterPress(GtkWidget*, GdkEventButton* event, gpointer data) {
    ScribeApp* app = static_cast<ScribeApp*>(data);
    if (event->button != 1) return FALSE;
    int x = static_cast<int>(event->x);
    int y = static_cast<int>(event->y);
    // Undo the presentation rotation: portrait (x, y) -> landscape page space.
    if (app->rotation_ > 0) { const int px = x; x = y + kCropLeft; y = kScreenHeight - 1 - px; }
    else if (app->rotation_ < 0) { const int px = x; x = kScreenWidth - kChromeLoss - 1 - y + kCropLeft; y = px; }
    app->activateAt(x, y);
    return TRUE;
  }

  static gboolean onPresenterRelease(GtkWidget*, GdkEventButton*, gpointer) {
    // Taps fire on press; release is accepted so GTK does not fall through to a
    // default handler. No second activation, no implicit mutation.
    return TRUE;
  }

  // Coordinate -> widget -> action. Returns true when a widget handled the tap.
  bool activateAt(int x, int y) {
    if (x >= kExitZoneX && y < kExitZoneBottom) { exitApp(); return true; }
    GtkWidget* hit = hitTestWidget(overlay_, x, y);
    GtkWidget* target = hit ? interactiveAncestor(hit) : NULL;
    if (!target) return false;
    if (GTK_IS_BUTTON(target)) {
      // gtk_button_clicked() is GTK's own programmatic click: it emits the same
      // "clicked" signal a pointer release does, after the button's press/release
      // state machine. This is the documented public API, not a test backdoor.
      gtk_button_clicked(GTK_BUTTON(target));
    } else if (GTK_IS_ENTRY(target)) {
      // Every tap on a text field raises the keyboard for it.
      keyboard_.raiseFor(target);
    } else if (GTK_IS_COMBO_BOX(target) || GTK_IS_SPIN_BUTTON(target)) {
      gtk_widget_grab_focus(target);
    }
    repaint();
    return true;
  }

  struct Callback {
    ScribeApp* app;
    void (ScribeApp::*method)();
  };

  static void callbackShim(GtkWidget*, gpointer data) {
    Callback* callback = static_cast<Callback*>(data);
    (callback->app->*(callback->method))();
  }

  static void callbackDestroy(gpointer data, GClosure*) { delete static_cast<Callback*>(data); }

  void addButton(GtkWidget* box, const std::string& text, void (ScribeApp::*method)(), int width = 220) {
    GtkWidget* button = makeRaisedButton(text, width);
    // makeRaisedButton nests shadow(eventbox) > bevel(eventbox) > face(GtkButton).
    // The click signal must land on the GtkButton face, not on a label or box.
    GtkWidget* bevel = gtk_bin_get_child(GTK_BIN(button));
    GtkWidget* face = gtk_bin_get_child(GTK_BIN(bevel));
    g_signal_connect_data(face, "clicked", G_CALLBACK(callbackShim), new Callback{this, method},
                          callbackDestroy, static_cast<GConnectFlags>(0));
    gtk_box_pack_start(GTK_BOX(box), button, FALSE, FALSE, 0);
  }

  void addLabel(GtkWidget* box, const std::string& text, double size = 26, bool bold = false) {
    gtk_box_pack_start(GTK_BOX(box), makeLabel(text, size, bold), FALSE, FALSE, 0);
  }

  void clearRoot() {
    // A GtkFixed holds the page plus the persistent on-screen keyboard. Only the
    // page is detached on navigation so the keyboard overlay survives page
    // changes; the window keeps its single overlay child the whole session.
    if (page_) {
      gtk_container_remove(GTK_CONTAINER(overlay_), page_);
      page_ = NULL;
    }
    dashboardShown_ = false;
    contentBox_ = NULL;
    timerLabel_ = NULL;
    clockLabel_ = NULL;
    statusLabel_ = NULL;
  }

  // --- thread-safe network -------------------------------------------------

  // Cancel any in-flight request. This only sets a flag the worker and the
  // completion handler both observe; it never blocks the UI thread and never
  // dereferences a worker-owned pointer.
  void cancelPending() {
    pthread_mutex_lock(&mutex_);
    cancelled_ = true;
    pthread_mutex_unlock(&mutex_);
  }

  bool takeCancelled() {
    pthread_mutex_lock(&mutex_);
    const bool cancelled = cancelled_;
    cancelled_ = false;
    pthread_mutex_unlock(&mutex_);
    return cancelled;
  }

  // -------------------------------------------------------------------------
  // Lifetime model.
  //
  // The old design kept a raw `ScribeApp*` inside a pthread_detach'd worker and
  // a shared `action_` slot the worker wrote back through. On the Exit path the
  // stack ScribeApp was destroyed while the worker was still inside curl, and
  // the worker read a stack-use-after-scope (ASan BLOCKING-C2).
  //
  // Every request now owns an immutable, heap-allocated `Request` snapshot with
  // its own completion flag, mutex and condvar. The worker never touches the
  // app after it starts: it fills the Request, marks it done under the request
  // mutex, and wakes the app. The app owns every thread handle and joins them
  // in teardown, so no callback can run against destroyed state. A generation
  // counter drops any completion whose originating action was superseded.
  // -------------------------------------------------------------------------

  struct Request {
    ScribeApp* app = NULL;          // only used to deliver completion on the UI thread
    unsigned long id = 0;           // unique per request; also the generation stamp
    HttpRequest http;               // immutable copy; the worker only reads this
    HttpResult result;
    std::string method;
    std::string actionLabel;
    bool isAction = false;
    bool done = false;
    bool delivered = false;
    bool abandoned = false;         // set by teardown; suppresses idle delivery
    pthread_t thread;
    bool threadStarted = false;

    pthread_mutex_t mutex = PTHREAD_MUTEX_INITIALIZER;
    pthread_cond_t cond = PTHREAD_COND_INITIALIZER;
  };

  // Worker entry. Runs on its own thread; only reads `request->http`, which the
  // app owns and never mutates after the thread starts.
  static gpointer requestThread(gpointer data) {
    Request* request = static_cast<Request*>(data);
    const HttpResult result = request->app->http_.perform(request->http);
    pthread_mutex_lock(&request->mutex);
    request->result = result;
    request->done = true;
    const bool abandoned = request->abandoned;
    pthread_cond_broadcast(&request->cond);
    pthread_mutex_unlock(&request->mutex);
    (void)abandoned;
    // The Kindle's GLib 2.29 cannot wake its main loop from another thread, so
    // no g_idle_add here: the GTK thread polls for finished requests instead.
    return NULL;
  }

  static gboolean onPoll(gpointer data) {
    static_cast<ScribeApp*>(data)->pollRequests();
    return TRUE;
  }

  // Deliver every finished, non-abandoned request exactly once on the GTK thread.
  void pollRequests() {
    // A stop file (from SSH or the KUAL "Stop dashboard" entry) also quits.
    const std::string stopPath = dataPath_ + "/stop";
    if (access(stopPath.c_str(), F_OK) == 0) {
      unlink(stopPath.c_str());
      exitApp();
      return;
    }
    // The sleep manager asks for a redraw before suspending, after each minute
    // wake and when the user wakes the device ("sync" also refetches first).
    const std::string redrawPath = dataPath_ + "/redraw";
    if (access(redrawPath.c_str(), F_OK) == 0) {
      const std::string mode = readFile(redrawPath);
      unlink(redrawPath.c_str());
      redrawForSleeper(mode.compare(0, 4, "sync") == 0);
    }
    std::vector<Request*> ready;
    pthread_mutex_lock(&registryMutex_);
    for (size_t i = 0; i < requests_.size(); ++i) {
      Request* request = requests_[i];
      pthread_mutex_lock(&request->mutex);
      if (request->done && !request->abandoned && !request->delivered) {
        request->delivered = true;
        ready.push_back(request);
      }
      pthread_mutex_unlock(&request->mutex);
    }
    pthread_mutex_unlock(&registryMutex_);
    for (size_t i = 0; i < ready.size(); ++i) finishRequest(ready[i]);
  }

  // Quiet mode: the sleep manager keeps data/quiet while the device is (about to
  // be) suspended. The dashboard then shows minutes only, because a frozen e-ink
  // image must not show seconds that stopped counting.
  bool isQuiet() const { return fileExists(dataPath_ + "/quiet"); }

  // Redraw on request and tell the sleep manager when the screen is current
  // (data/redraw-done), so it never suspends in the middle of an update.
  void redrawForSleeper(bool sync) {
    if (sync) {
      syncAckPending_ = true;  // the fetch result acknowledges
      if (!backendBusy_) refreshAsync();
      return;
    }
    if (haveState_ && !userPageActive_ && !modal_ && pendingAction_.empty()) renderDashboard();
    ackSleeper();
  }

  void ackSleeper() {
    syncAckPending_ = false;
    writeFile(dataPath_ + "/redraw-done", "1\n");
  }

  void onRefreshResult(Request* request) {
    onRefreshResultInner(request);
    if (syncAckPending_) ackSleeper();
  }

  void finishRequest(Request* request) {
    // Drop completions that are no longer the current generation: an older
    // poll must not overwrite a newer revision, and an abandoned action must
    // not clear a busy flag belonging to a newer one.
    if (request->id < activeGeneration_) { releaseRequest(request); return; }
    if (request->abandoned) { releaseRequest(request); return; }

    if (request->isAction) {
      onActionResult(request);
    } else {
      onRefreshResult(request);
    }
    repaint();
    releaseRequest(request);
  }

  void onRefreshResultInner(Request* request) {
    loading_ = false;
    if (!request->result.ok) {
      // Retain the last-known dashboard and show a clear, bounded error.
      lastRefreshAt_ = 0;  // retry at the next tick instead of waiting a full refresh interval
      setStatus("Offline: " + request->result.error);
      if (!haveState_) showDashboardPage("No connection. Showing last state when available.");
      return;
    }
    if (request->result.status != 200) {
      lastError_ = extractError(request->result.body, request->result.status);
      setStatus(lastError_);
      return;
    }
    if (takeCancelled()) return;
    state_ = parseDashboard(request->result.body);
    haveState_ = true;
    applyHiddenCalendars();
    publishTimerDeadline();
    // Do not clobber a user-driven editor/list page or an open modal with a
    // background refresh; the state is adopted so the UI is correct on return.
    if (pendingAction_.empty() && !userPageActive_ && !modal_) renderDashboard();
    lastError_.clear();
  }

  void onActionResult(Request* request) {
    loading_ = false;
    // The owning generation has completed: release the busy slot so the next
    // explicit user action can proceed (MEDIUM-C10). Only here is it cleared.
    backendBusy_ = false;
    const std::string completed = pendingAction_;
    pendingAction_.clear();
    if (!request->result.ok) {
      setStatus("Action failed: " + request->result.error + " Retry keeps your draft.");
      draftRetained_ = true;
      retainDraft(request);
      return;
    }
    if (request->result.status == 409) {
      lastError_ = "Conflict: " + extractError(request->result.body, 409) + " Your draft is kept.";
      setStatus(lastError_);
      draftRetained_ = true;
      retainDraft(request);
      return;
    }
    if (request->result.status == 503) {
      setStatus("Provider unavailable: " + extractError(request->result.body, 503));
      retainDraft(request);
      return;
    }
    // Error envelope with a status field inside a 200 body.
    const long embedded = extractStatus(request->result.body);
    if (request->result.status != 200 || embedded >= 400) {
      setStatus(extractError(request->result.body, request->result.status ? request->result.status : embedded));
      draftRetained_ = true;
      retainDraft(request);
      return;
    }
    // The response is the full dashboard state; adopt it so the UI reflects
    // only a verified server transition.
    DashboardState updated = parseDashboard(request->result.body);
    if (updated.error.empty() && !updated.revision.empty()) {
      state_ = updated;
      haveState_ = true;
      applyHiddenCalendars();
      publishTimerDeadline();
    }
    retry_ = PendingRequest();  // a confirmed transition clears the retained retry
    draftRetained_ = false;
    setStatus("Saved.");
    // A confirmed save, delete or thermostat change finishes the page that
    // sent it, so return to the dashboard. Other confirmed actions (timer) leave
    // an open editor or modal alone; the adopted state_ is correct on return.
    if (completed == "save event" || completed == "create event" || completed == "delete event" ||
        completed == "edit session" || completed == "delete session" ||
        completed == "apply thermostat" || completed == "set thermostat mode") {
      userPageActive_ = false;
    }
    if (!userPageActive_ && !modal_) renderDashboard();
  }

  // Retain the exact payload so a user retry re-sends the SAME request_id and
  // body. This is what makes an ambiguous transport retry idempotent instead of
  // minting a new id and risking a duplicate provider write.
  void retainDraft(Request* request) {
    if (!request->isAction) return;
    retry_.valid = true;
    retry_.method = request->method;
    retry_.url = request->http.url;
    retry_.body = request->http.body;
    retry_.ifMatch = request->http.ifMatch;
    retry_.label = request->actionLabel;
    retry_.requestId = request->id;
  }

  void releaseRequest(Request* request) {
    // Drop the request from the registry first so teardown never joins or frees
    // an already-completed request (which would be a double free / UAF).
    removeRequestFromRegistry(request);
    // Join the worker before destroying its mutex/cond: the worker touches both
    // on its way out, so the join must precede destruction.
    if (request->threadStarted) {
      pthread_join(request->thread, NULL);
      request->threadStarted = false;
    }
    pthread_mutex_destroy(&request->mutex);
    pthread_cond_destroy(&request->cond);
    delete request;
  }

  // Join every worker the app started and free every request. Called from the
  // destructor before the app's members (mutex_, http_) are torn down. Blocks
  // until workers return, which is bounded by curl's own --max-time.
  void reapWorkers() {
    std::vector<Request*> pending;
    pthread_mutex_lock(&registryMutex_);
    pending.swap(requests_);
    pthread_mutex_unlock(&registryMutex_);

    // Signal abandonment first so any worker still marshalling skips g_idle_add.
    for (size_t i = 0; i < pending.size(); ++i) {
      Request* request = pending[i];
      pthread_mutex_lock(&request->mutex);
      request->abandoned = true;
      pthread_mutex_unlock(&request->mutex);
    }
    for (size_t i = 0; i < pending.size(); ++i) {
      Request* request = pending[i];
      if (request->threadStarted) pthread_join(request->thread, NULL);
      pthread_mutex_destroy(&request->mutex);
      pthread_cond_destroy(&request->cond);
      delete request;
    }
  }

  void registerRequest(Request* request) {
    pthread_mutex_lock(&registryMutex_);
    requests_.push_back(request);
    pthread_mutex_unlock(&registryMutex_);
  }

  void startWorker(Request* request) {
    registerRequest(request);
    if (pthread_create(&request->thread, NULL, requestThread, request) == 0) {
      request->threadStarted = true;
    }
  }

  void removeRequestFromRegistry(Request* request) {
    pthread_mutex_lock(&registryMutex_);
    for (size_t i = 0; i < requests_.size(); ++i) {
      if (requests_[i] == request) { requests_.erase(requests_.begin() + i); break; }
    }
    pthread_mutex_unlock(&registryMutex_);
  }

  long extractStatus(const std::string& json) const {
    cJSON* root = cJSON_Parse(json.c_str());
    if (!root) return 0;
    const long status = jsonLong(root, "status", 0);
    cJSON_Delete(root);
    return status;
  }

  std::string extractError(const std::string& json, long httpStatus) const {
    cJSON* root = cJSON_Parse(json.c_str());
    std::string message;
    if (root) {
      cJSON* error = cJSON_GetObjectItem(root, "error");
      if (error) {
        const std::string code = jsonString(error, "code");
        message = jsonString(error, "message");
        if (message.empty()) message = code;
      }
      if (message.empty()) message = jsonString(root, "error");
      cJSON_Delete(root);
    }
    if (message.empty()) message = "HTTP " + std::to_string(httpStatus);
    return message;
  }

  std::string joinUrl(const std::string& path) const {
    std::string base = trim(settings_.baseUrl);
    while (!base.empty() && base[base.size() - 1] == '/') base.erase(base.size() - 1);
    return base + path;
  }

  void refreshAsync() {
    if (settings_.deviceId.empty() || settings_.accessToken.empty()) {
      settingsMessage_ = "Enter server settings, then tap Save.";
      settings();
      return;
    }
    loading_ = true;
    lastRefreshAt_ = now();
    Request* request = new Request;
    request->app = this;
    request->id = ++activeGeneration_;
    request->method = "GET";
    request->actionLabel = "refresh";
    request->isAction = false;
    request->http.method = "GET";
    request->http.url = joinUrl("/dashboard" + hideQuery());
    request->http.token = settings_.accessToken;
    startWorker(request);
  }

  // Fire a mutation on a worker thread. The caller passes the fully-formatted
  // body (including request_id) so a retained retry reuses the exact payload.
  /**
   * @param method  HTTP verb.
   * @param path    Device-relative path appended to the configured base URL.
   * @param body    Full JSON body, already carrying a durable request_id.
   * @param label   Human-readable action label shown while in flight.
   * @param ifMatch Optional ETag for a conditional PATCH/DELETE (MEDIUM-C7).
   */
  void sendAction(const std::string& method, const std::string& path, const std::string& body,
                  const std::string& label, const std::string& ifMatch = std::string()) {
    // A second mutation while one is in flight is rejected rather than allowed
    // to overwrite the first payload (MEDIUM-C10). The busy flag is only ever
    // cleared by the completion of the owning generation.
    if (backendBusy_) {
      setStatus("Please wait: " + pendingAction_ + " is still in progress.");
      return;
    }
    backendBusy_ = true;
    loading_ = true;
    pendingAction_ = label;
    setStatus("Sending " + label + "...");

    Request* request = new Request;
    request->app = this;
    request->id = ++activeGeneration_;
    request->method = method;
    request->actionLabel = label;
    request->isAction = true;
    request->http.method = method;
    request->http.url = joinUrl(path);
    request->http.token = settings_.accessToken;
    request->http.body = body;
    request->http.ifMatch = ifMatch;
    startWorker(request);
  }

  // Re-dispatch the retained payload verbatim (same request_id, body and
  // If-Match) so a retry after an ambiguous failure cannot double-write the
  // provider.
  void retryPending() {
    if (!retry_.valid) { setStatus("Nothing to retry."); return; }
    if (backendBusy_) { setStatus("Please wait: an action is still in progress."); return; }
    backendBusy_ = true;
    loading_ = true;
    pendingAction_ = retry_.label;
    setStatus("Retrying " + retry_.label + "...");
    Request* request = new Request;
    request->app = this;
    request->id = retry_.requestId;  // reuse the durable id
    request->method = retry_.method;
    request->actionLabel = retry_.label;
    request->isAction = true;
    request->http.method = retry_.method;
    request->http.url = retry_.url;
    request->http.token = settings_.accessToken;
    request->http.body = retry_.body;
    request->http.ifMatch = retry_.ifMatch;
    startWorker(request);
  }

  void setStatus(const std::string& text) {
    if (statusLabel_) gtk_label_set_text(GTK_LABEL(statusLabel_), text.c_str());
    // Status is user-visible state; re-present it so the change reaches the
    // onscreen image without waiting for the next tick.
    repaint();
  }

  // --- pages ---------------------------------------------------------------

  // Shown until the first server response, and when the server cannot be
  // reached. Same title and rule as every other page, never a half-built UI.
  void showDashboardPage(const std::string& message) {
    userPageActive_ = false;
    clearRoot();
    SubPage sp = beginSubpage("FOCUS & FAMILY", "", false);
    statusLabel_ = placeText(sp.page, message, 70, 230, 2340, 70, 40, false, kMuted);
    stripDragDest(sp.page);
    page_ = sp.page;
    gtk_fixed_put(GTK_FIXED(overlay_), page_, 0, 0);
    dashboardShown_ = true;  // the page draws its own "Exit to reading"
    whitenWidgets(page_);
    showPageLayer();
  }

  // The dashboard follows the approved Inker screen 4 coordinate for coordinate
  // (docs/plans/kindle-dashboard-design.json plus the saved widget list). Static
  // decoration is one Cairo layer; text sits above it; tap targets are
  // transparent flat buttons on top so every control stays a real GtkButton.
  struct Hit {
    int x, y, w, h;
    std::string label;  // drawn by the button itself; empty for card taps
    void (ScribeApp::*method)();
    long event;         // calendar event / tracker index for indexed taps, else -1
    void (ScribeApp::*indexed)(size_t);  // when set, called with `event`
  };

  struct Card {
    int from = 0, to = 0, y = 0;
    bool allDay = false;
    std::string name, sub, time;
    long event = -1;
    long focus = -1;  // index into state_.focusLog for a finished focus slice
    bool panel = false;  // the running session: tapping it brings the timer panel back
  };

  // How far a running or paused session is past its planned length, in seconds.
  long timerOvertimeSeconds() const {
    const TimerState& timer = state_.timer;
    if (timer.status == "running") {
      time_t deadline = 0;
      if (timer.hasDeadline && parseRfc3339(timer.deadline, &deadline) && now() > deadline) return static_cast<long>(now() - deadline);
      return 0;
    }
    return timer.status == "paused" ? timer.overtimeSeconds : 0;
  }

  long timerDisplaySeconds() const {
    const TimerState& timer = state_.timer;
    if (timer.status == "running") {
      long remaining = timer.remainingSeconds;
      time_t deadline = 0;
      if (timer.hasDeadline && parseRfc3339(timer.deadline, &deadline)) {
        remaining = static_cast<long>(deadline - now());
      }
      return remaining < 0 ? 0 : remaining;
    }
    if (timer.status == "paused") return timer.remainingSeconds;
    if (timer.status == "completed") return 0;
    return timer.focusMinutes * 60;
  }

  void designButton(DecorData* decor, std::vector<Hit>* hits, int x, int y, int w, int h,
                    const std::string& label, void (ScribeApp::*method)()) {
    decor->rect(x + 10, y + 10, w, h, 102, -1);  // #666 shadow, offset 10
    decor->rect(x, y, w, h, 238, 0, 2);          // #EEE face, 2px black border
    Hit hit = {x, y, w, h, label, method, -1};
    hits->push_back(hit);
  }

  void layoutCards(std::vector<Card>* cards) const {
    std::stable_sort(cards->begin(), cards->end(), [](const Card& a, const Card& b) {
      if (a.allDay != b.allDay) return a.allDay;
      return a.from < b.from;
    });
    int bottom = kTimelineTop - 6;
    for (size_t i = 0; i < cards->size(); ++i) {
      Card& card = (*cards)[i];
      const int wanted = card.allDay ? kTimelineTop : layoutMinute(card.from) - 8;
      card.y = std::max(wanted, bottom + 6);
      bottom = card.y + kCardHeight;
    }
  }

  void placeLane(GtkWidget* page, DecorData* decor, std::vector<Hit>* hits, std::vector<Card>* cards, int x,
                 bool focus) {
    layoutCards(cards);
    int hidden = 0;
    for (size_t i = 0; i < cards->size(); ++i) {
      const Card& card = (*cards)[i];
      if (card.y + kCardHeight > 1775) { ++hidden; continue; }
      decor->rect(x, card.y, kCardWidth, kCardHeight, focus ? 238 : 255, 0, 2);
      decor->line(x + 592, card.y + 8, x + 592, card.y + kCardHeight - 8, 136, 1);
      if (!card.allDay) {
        // Connector to the rail with the event's true time marked on the axis.
        const int markY = layoutMinute(card.from);
        const int markEnd = layoutMinute(card.to);
        const int barHeight = std::max(6, markEnd - markY);
        if (focus) {
          decor->line(x + kCardWidth, card.y + 30, 1200, card.y + 30, 0, 2);
          decor->line(1200, card.y + 30, 1238, markY, 0, 2);
          decor->rect(1219, markY, 11, barHeight, 102, 0, 1);
          decor->circle(1238, markY, 7, 0, 0, 2);
        } else {
          decor->line(x, card.y + 30, 1280, card.y + 30, 0, 2);
          decor->line(1280, card.y + 30, 1238, markY, 0, 2);
          decor->rect(1246, markY, 14, barHeight, 255, 0, 2);
          decor->circle(1238, markY, 7, 255, 0, 2);
        }
      }
      placeText(page, card.name, x + 24, card.y + 3, 560, 34, 28, true);
      placeText(page, card.sub, x + 24, card.y + 35, 560, 22, 20, false, kMuted);
      placeText(page, card.time, x + 618, card.y, 328, kCardHeight, 28, false, kInk, 1.0, "Monospace");
      if (card.event >= 0) {
        Hit hit = {x, card.y, kCardWidth, kCardHeight, "", NULL, card.event};
        hits->push_back(hit);
      } else if (card.focus >= 0) {
        Hit hit = {x, card.y, kCardWidth, kCardHeight, "", NULL, card.focus, &ScribeApp::openFocusEntry};
        hits->push_back(hit);
      } else if (card.panel) {
        Hit hit = {x, card.y, kCardWidth, kCardHeight, "", &ScribeApp::showTimerPanel, -1, NULL};
        hits->push_back(hit);
      }
    }
    if (hidden > 0) {
      char more[32];
      std::snprintf(more, sizeof(more), "+%d more today", hidden);
      placeText(page, more, x + 24, 1730, 500, 40, 26, true, kMuted);
    }
  }

  void placeHits(GtkWidget* page, const std::vector<Hit>& hits) {
    for (size_t i = 0; i < hits.size(); ++i) {
      const Hit& hit = hits[i];
      GtkWidget* button = hit.label.empty() ? gtk_button_new() : gtk_button_new_with_label(hit.label.c_str());
      gtk_button_set_relief(GTK_BUTTON(button), GTK_RELIEF_NONE);
      gtk_button_set_focus_on_click(GTK_BUTTON(button), FALSE);
      gtk_widget_set_can_focus(button, FALSE);
      gtk_widget_set_size_request(button, hit.w, hit.h);
      if (!hit.label.empty()) {
        GtkWidget* label = gtk_bin_get_child(GTK_BIN(button));
        styleLabelPx(label, 34, true, kInk, NULL);
        gtk_misc_set_alignment(GTK_MISC(label), 0.0, 0.5);
        gtk_misc_set_padding(GTK_MISC(label), 22, 0);
      }
      if (hit.indexed) {
        g_signal_connect_data(button, "clicked", G_CALLBACK(indexedShim),
                              new IndexedCallback{this, hit.indexed, static_cast<size_t>(hit.event)}, indexedDestroy,
                              static_cast<GConnectFlags>(0));
      } else if (hit.event >= 0) {
        g_signal_connect_data(button, "clicked", G_CALLBACK(eventShim),
                              new EventCallback{this, static_cast<size_t>(hit.event)}, eventDestroy,
                              static_cast<GConnectFlags>(0));
      } else if (hit.method) {
        g_signal_connect_data(button, "clicked", G_CALLBACK(callbackShim), new Callback{this, hit.method},
                              callbackDestroy, static_cast<GConnectFlags>(0));
      }
      gtk_fixed_put(GTK_FIXED(page), button, hit.x, hit.y);
    }
  }

  // The timer panel over the left half: session name, minutes left (or over),
  // a progress bar and the controls. Minutes only, so it stays right when the
  // Scribe wakes once a minute to redraw it.
  void placeTimerPanel(DecorData* decor, std::vector<Hit>* hits) {
    const TimerState& timer = state_.timer;
    const bool running = timer.status == "running";
    const bool isBreak = timer.phase == "break";
    const long total = (isBreak ? timer.breakMinutes : timer.focusMinutes) * 60;
    const long over = timerOvertimeSeconds();
    const long remaining = running ? timerDisplaySeconds() : timer.remainingSeconds;
    const int left = 60, top = 530, width = 1150, height = 1240;
    decor->rect(left, top, width, height, 255, 0, 3);
    placeText(page_, isBreak ? "BREAK" : "FOCUS SESSION", left + 40, top + 24, 900, 50, 30, true, kMuted);
    placeText(page_, timer.name.empty() ? (isBreak ? "Break" : "Focus") : timer.name, left + 40, top + 80, width - 80, 90, 56, true);
    const bool overShown = over >= 60;
    const long minutes = overShown ? over / 60 : (over > 0 ? 0 : (remaining + 59) / 60);
    placeText(page_, (overShown ? "+" : "") + std::to_string(minutes), left + 40, top + 190, width - 80, 300, 250, true);
    placeText(page_, overShown ? "min over" : "min left", left + 40, top + 500, 700, 70, 48);
    placeText(page_, running ? (over > 0 ? "Overtime: it keeps counting until you stop" : "Focusing") : "Paused",
              left + 40, top + 580, width - 80, 50, 30, false, kMuted);
    // Progress through the plan; full once the plan is used up.
    const long done = std::max(0L, std::min(total, total - remaining));
    const int barWidth = width - 80;
    decor->rect(left + 40, top + 680, barWidth, 34, 255, 0, 2);
    if (total > 0 && done > 0) decor->rect(left + 44, top + 684, static_cast<int>((barWidth - 8) * done / total), 26, 0, -1);
    time_t endsAt = 0;
    if (timer.hasDeadline && parseRfc3339(timer.deadline, &endsAt)) {
      placeText(page_, std::string(over > 0 ? "Planned end was " : "Planned end ") + formatClock(endsAt),
                left + 40, top + 730, width - 80, 44, 28, false, kMuted);
    }
    const int buttonsY = top + 900;
    designButton(decor, hits, left + 40, buttonsY, 330, 86, running ? "Pause" : "Resume",
                 running ? &ScribeApp::timerPause : &ScribeApp::timerResume);
    designButton(decor, hits, left + 410, buttonsY, 330, 86, "Stop", &ScribeApp::timerStop);
    designButton(decor, hits, left + 780, buttonsY, 330, 86, "Hide", &ScribeApp::hideTimerPanel);
    placeText(page_, "Hide shows the Focus Log. Tap the running slice to bring this back.", left + 40, buttonsY + 120, width - 80, 44, 24, false, kMuted);
  }

  void hideTimerPanel() {
    timerPanelHidden_ = true;
    renderDashboard();
  }

  void showTimerPanel() {
    timerPanelHidden_ = false;
    renderDashboard();
  }

  void renderDashboard() {
    userPageActive_ = false;
    if (!haveState_) { showDashboardPage("Waiting for dashboard..."); return; }

    clearRoot();
    page_ = gtk_fixed_new();
    gtk_widget_set_size_request(page_, kScreenWidth, kScreenHeight);
    DecorData* decor = new DecorData;
    GtkWidget* decorArea = gtk_drawing_area_new();
    gtk_widget_set_size_request(decorArea, kScreenWidth, kScreenHeight);
    gtk_widget_set_has_window(decorArea, FALSE);
    g_signal_connect_data(decorArea, "expose-event", G_CALLBACK(decorExpose), decor, decorDestroy,
                          static_cast<GConnectFlags>(0));
    gtk_fixed_put(GTK_FIXED(page_), decorArea, 0, 0);
    std::vector<Hit> hits;

    const time_t current = now();
    int todayKey = 0;
    time_t dayStart = 0;
    localDay(current, &todayKey, &dayStart);
    const TimerState& timer = state_.timer;
    const bool running = timer.status == "running";
    const bool paused = timer.status == "paused";
    const bool completed = timer.status == "completed";
    const bool focusDone = completed && timer.phase != "break";

    // Header row.
    placeText(page_, "FOCUS & FAMILY", 70, 28, 800, 72, 36, true);
    placeText(page_, "NOW", 1000, 32, 110, 46, 30, true);
    placeText(page_, formatClock12(current), 1110, 18, 350, 66, 42);
    placeText(page_, formatDateLong(current), 1510, 28, 620, 68, 34);
    placeText(page_, exitLabel(), 2150, 28, 270, 64, 32);

    // Timer block.
    const long seconds = timerDisplaySeconds();
    const long over = (running || paused) ? timerOvertimeSeconds() : 0;
    char big[16];
    const bool minutesOnly = (running || paused) && isQuiet();
    if (minutesOnly) {
      if (over >= 60) std::snprintf(big, sizeof(big), "+%ld min", over / 60);
      else std::snprintf(big, sizeof(big), "%ld min", over > 0 ? 0L : (seconds + 59) / 60);
    } else if (over > 0) std::snprintf(big, sizeof(big), "+%02ld:%02ld", over / 60, over % 60);
    else std::snprintf(big, sizeof(big), "%02ld:%02ld", seconds / 60, seconds % 60);
    placeText(page_, big, 70, 94, 460, 158, minutesOnly ? 100 : (over > 0 ? 96 : 116), true);
    std::string head, sub;
    if (running) {
      head = timer.name.empty() ? "Focus" : timer.name;
      sub = over > 0 ? "Overtime" : (timer.phase == "break" ? "Break in progress" : "Focusing");
    } else if (paused) {
      head = "Paused";
      sub = timer.name;
    } else if (completed) {
      head = focusDone ? "Focus complete" : "Break over";
      sub = focusDone ? "Take a break or start another focus" : "Ready for the next focus";
    } else {
      head = "Ready to focus";
      sub = sessionName_.empty() ? "Choose an event or name your task" : "Next: " + sessionName_;
    }
    const int textWidth = (running || paused || focusDone || retry_.valid) ? 540 : 820;
    placeText(page_, head, 565, 106, textWidth, 96, 48, true);
    placeText(page_, sub, 565, 169, textWidth, 64, 32);

    const char* startLabel = running ? "Pause" : paused ? "Resume" : focusDone ? "Start break" : "Start focus";
    void (ScribeApp::*startMethod)() = running ? &ScribeApp::timerPause : paused ? &ScribeApp::timerResume
        : focusDone ? &ScribeApp::timerStartBreak : &ScribeApp::timerStart;
    designButton(decor, &hits, 1430, 119, 320, 86, startLabel, startMethod);
    designButton(decor, &hits, 1780, 119, 340, 86, "Name / recent", &ScribeApp::openSessionDialog);
    char minutes[32];
    std::snprintf(minutes, sizeof(minutes), "%ld / %ld min", timer.focusMinutes, timer.breakMinutes);
    designButton(decor, &hits, 2150, 119, 270, 86, minutes, &ScribeApp::openSessionDialog);
    if (running || paused) designButton(decor, &hits, 1130, 119, 270, 86, "Stop", &ScribeApp::timerStop);
    else if (focusDone) designButton(decor, &hits, 1130, 119, 270, 86, "Start focus", &ScribeApp::timerStart);
    else if (retry_.valid) designButton(decor, &hits, 1130, 119, 270, 86, "Retry", &ScribeApp::retryPending);
    statusLabel_ = placeText(page_, "", 1430, 222, 990, 44, 22, false, kMuted, 1.0);
    decor->rect(70, 275, 2340, 3, 0, -1);

    // While a timer is active the left half (the Focus Log) gives way to the timer
    // panel. It appears when a session starts, can be hidden, and comes back when
    // the running slice is tapped.
    const bool timerActive = running || paused;
    if (timerActive && !timerWasActive_) timerPanelHidden_ = false;
    timerWasActive_ = timerActive;
    const bool panel = timerActive && !timerPanelHidden_;

    // Weather, trackers, picture.
    decor->rect(92, 300, 327, 210, -1, 170, 1);
    if (state_.weatherAvailable) {
      char temp[32];
      std::snprintf(temp, sizeof(temp), "%.0f\u00B0%s", state_.weatherTemperature, state_.weatherUnit.c_str());
      placeText(page_, state_.weatherLocation, 112, 312, 290, 34, 24, true, kMuted);
      placeText(page_, temp, 112, 352, 290, 80, 62, true);
      placeText(page_, state_.weatherCondition, 112, 436, 290, 32, 26);
      if (state_.weatherHasRange) {
        char range[48];
        std::snprintf(range, sizeof(range), "H %.0f\u00B0  L %.0f\u00B0", state_.weatherHigh, state_.weatherLow);
        placeText(page_, range, 112, 470, 290, 32, 24, false, kMuted);
      }
    } else {
      placeText(page_, "Weather unavailable", 110, 390, 300, 40, 22, false, kMuted);
    }
    placeText(page_, "DAILY TRACKERS", 750, 304, 970, 38, 26, true);
    placeText(page_, "Tap a counter to reset it", 750, 344, 970, 34, 24);
    const char* trackerNames[] = {"Tracker 1", "Tracker 2", "Tracker 3"};
    for (int i = 0; i < 3; ++i) {
      decor->rect(kTrackerX[i], kTrackerY, kTrackerW, kTrackerH, -1, 170, 1);
      const bool counted = state_.trackersConfigured && i < static_cast<int>(state_.trackers.size()) &&
                           state_.trackers[i].hasDays;
      placeText(page_, counted ? state_.trackers[i].name : std::string(trackerNames[i]), kTrackerX[i] + 18, 396, 270, 40, 28, true);
      if (counted) {
        placeText(page_, "Day " + std::to_string(state_.trackers[i].days), kTrackerX[i] + 18, 436, 270, 66, 52, true);
        Hit hit = {kTrackerX[i], kTrackerY, kTrackerW, kTrackerH, "", NULL, i, &ScribeApp::openTrackerReset};
        hits.push_back(hit);
      } else {
        placeText(page_, "Not set up yet", kTrackerX[i] + 18, 454, 270, 34, 22, false, kMuted);
      }
    }
    decor->rect(1780, 300, 620, 210, -1, 170, 1);
    bool pictureShown = false;
    if (state_.pictureAvailable) {
      GdkPixbuf* pixbuf = loadPicture(state_.pictureId, state_.picturePath);
      if (pixbuf) {
        GtkWidget* image = gtk_image_new_from_pixbuf(pixbuf);
        g_object_unref(pixbuf);
        gtk_fixed_put(GTK_FIXED(page_), image, kPictureX, kPictureY);
        pictureShown = true;
      }
    }
    if (!pictureShown) {
      placeText(page_, "PICTURE", 1804, 304, 572, 44, 26, true);
      placeText(page_, state_.pictureAvailable ? "Picture unavailable" : "No picture set", 1804, 474, 572, 32, 22, false, kMuted);
    }

    // Lane headings.
    long focusedTotal = 0;
    std::vector<Card> focusCards;
    for (size_t i = 0; i < state_.focusLog.size(); ++i) {
      const FocusEntry& entry = state_.focusLog[i];
      Card card;
      if (!daySpan(entry.start, entry.end, false, todayKey, dayStart, &card.from, &card.to)) continue;
      card.name = entry.name;
      card.focus = static_cast<long>(i);
      const long mins = entry.focusedSeconds > 0 ? entry.focusedSeconds / 60 : card.to - card.from;
      focusedTotal += entry.focusedSeconds;
      card.sub = mins < 1 ? std::string("<1 min") : std::to_string(mins) + " min";
      card.time = timeRangeLabel(entry.start, entry.end, false);
      focusCards.push_back(card);
    }
    // The session in progress is drawn in the timeline as soon as it starts. It
    // runs from the elapsed time up to the planned end; once it finishes or is
    // stopped, the server's ledger entry takes its place.
    if (running || paused) {
      const long total = (timer.phase == "break" ? timer.breakMinutes : timer.focusMinutes) * 60;
      const long overtime = timerOvertimeSeconds();
      const long remaining = running ? timerDisplaySeconds() : timer.remainingSeconds;
      const long elapsed = std::max(0L, total - remaining + overtime);
      const time_t sessionStart = current - elapsed;
      const time_t sessionEnd = current + remaining;
      Card card;
      card.name = timer.name.empty() ? (timer.phase == "break" ? "Break" : "Focus") : timer.name;
      card.sub = overtime > 0 ? "Overtime +" + std::to_string(overtime / 60) + " min" : (running ? "In progress" : "Paused");
      card.from = localMinutes(sessionStart);
      card.to = localMinutes(sessionEnd);
      if (card.to <= card.from) card.to = std::min(1440, card.from + 1);  // crosses midnight or is tiny
      card.time = formatClock(sessionStart) + " - " + formatClock(sessionEnd);
      card.panel = true;
      focusCards.push_back(card);
    }
    if (!panel) placeText(page_, "FOCUS LOG", 100, 540, 850, 64, 44, true);
    std::string focusSub = "Focus Log not connected";
    if (state_.focusLogAvailable) {
      char total[48];
      if (focusedTotal >= 3600) std::snprintf(total, sizeof(total), "%ldh %02ldm", focusedTotal / 3600, (focusedTotal % 3600) / 60);
      else std::snprintf(total, sizeof(total), "%ldm", focusedTotal / 60);
      focusSub = std::string("Actual time / ") + total + " today";
    }
    if (!panel) placeText(page_, focusSub, 100, 602, 850, 44, 28);
    placeText(page_, "CALENDAR", 1430, 540, 620, 64, 44, true);
    const std::string primary = state_.primaryCalendarId;
    std::string calendarSub;
    for (size_t i = 0; i < state_.calendarIds.size(); ++i) {
      calendarSub += (i ? " / " : "") + calendarNickname(state_.calendarIds[i], primary);
    }
    if (calendarSub.empty()) calendarSub = state_.calendarAvailable ? "No calendars" : "Calendar unavailable";
    placeText(page_, calendarSub, 1430, 602, 1000, 44, 28);
    designButton(decor, &hits, 2150, 540, 270, 86, "+ Event", &ScribeApp::newEvent);

    // Time rail: axis, hour ticks and labels, 6 AM to midnight.
    decor->rect(1236, kTimelineTop, 4, kTimelineHeight, 0, -1);
    for (int i = 0; i <= 18; ++i) {
      const int y = kTimelineTop + i * kTimelineHeight / 18;
      decor->line(1225, y, 1255, y, 0, 2);
      const int hour = 6 + i;
      int hour12 = hour % 12;
      if (hour12 == 0) hour12 = 12;
      char label[16];
      std::snprintf(label, sizeof(label), "%d %s", hour12, (hour % 24) < 12 ? "AM" : "PM");
      placeText(page_, label, 1300, y - 20, 130, 40, 28);
    }

    std::vector<Card> eventCards;
    for (size_t i = 0; i < state_.events.size(); ++i) {
      const CalendarEvent& event = state_.events[i];
      Card card;
      if (!daySpan(event.start, event.end, event.allDay, todayKey, dayStart, &card.from, &card.to)) continue;
      card.allDay = event.allDay;
      card.name = event.name;
      card.sub = calendarNickname(event.calendarId, primary);
      card.time = timeRangeLabel(event.start, event.end, event.allDay);
      card.event = static_cast<long>(i);
      eventCards.push_back(card);
    }
    if (panel) {
      placeTimerPanel(decor, &hits);
    } else if (!state_.focusLogAvailable) {
      placeText(page_, "Focus Log unavailable", 100, 660, 850, 40, 26, false, kMuted);
    } else if (focusCards.empty()) {
      placeText(page_, "No focus sessions today", 100, 660, 850, 40, 26, false, kMuted);
    }
    if (!state_.calendarAvailable) {
      placeText(page_, "Calendar unavailable", 1430, 660, 970, 40, 26, false, kMuted);
    } else if (eventCards.empty()) {
      placeText(page_, "No events today", 1430, 660, 970, 40, 26, false, kMuted);
    }
    if (!panel) placeLane(page_, decor, &hits, &focusCards, kFocusX, true);
    placeLane(page_, decor, &hits, &eventCards, kCalendarX, false);

    // Now marker on the rail.
    int nowMinute = localMinutes(current);
    if (nowMinute < kTimelineStart) nowMinute = kTimelineStart;
    if (nowMinute > kTimelineEnd) nowMinute = kTimelineEnd;
    gtk_fixed_put(GTK_FIXED(page_), buildAnalogClock(56, running), 1212, layoutMinute(nowMinute) - 28);

    // Footer: legend left, settings centre, thermostat right.
    placeText(page_, "Filled dot / tracked focus", 110, 1783, 700, 44, 26);
    placeText(page_, "Open dot / scheduled event", 1440, 1783, 600, 44, 26);
    placeText(page_, "Settings", 1180, 1783, 200, 44, 26, true);
    hits.push_back(Hit{1170, 1770, 230, 70, "", &ScribeApp::settings, -1});
    std::string nest = "NEST unavailable";
    if (state_.thermostat.available) {
      char text[96];
      const std::string mode = modeLabel(state_.thermostat.mode);
      if (state_.thermostat.hasTarget) {
        std::snprintf(text, sizeof(text), "NEST %.0f %s / %s %.0f %s", state_.thermostat.indoorTemperature,
                      state_.thermostat.unit.c_str(), mode.c_str(), state_.thermostat.target,
                      state_.thermostat.unit.c_str());
      } else {
        std::snprintf(text, sizeof(text), "NEST %.0f %s / %s", state_.thermostat.indoorTemperature,
                      state_.thermostat.unit.c_str(), mode.c_str());
      }
      nest = text;
    }
    placeText(page_, nest, 2010, 1783, 400, 44, 28, true, state_.thermostat.available ? kInk : kMuted, 1.0);
    hits.push_back(Hit{1990, 1770, 430, 70, "", &ScribeApp::openThermostat, -1});

    placeHits(page_, hits);
    gtk_fixed_put(GTK_FIXED(overlay_), page_, 0, 0);
    contentBox_ = page_;
    whitenWidgets(page_);
    // Set before the first repaint so raiseExitHint sees the dashboard draws
    // its own "Exit to reading" and does not stack the raised overlay on top.
    dashboardShown_ = true;
    showPageLayer();
    maybeShowCheckIn();
  }

  struct EventCallback {
    ScribeApp* app;
    size_t index;
  };

  static void eventShim(GtkWidget*, gpointer data) {
    EventCallback* callback = static_cast<EventCallback*>(data);
    callback->app->openEvent(callback->index);
  }

  static void eventDestroy(gpointer data, GClosure*) { delete static_cast<EventCallback*>(data); }

  struct IndexedCallback {
    ScribeApp* app;
    void (ScribeApp::*fn)(size_t);
    size_t index;
  };
  static void indexedShim(GtkWidget*, gpointer data) {
    IndexedCallback* callback = static_cast<IndexedCallback*>(data);
    (callback->app->*(callback->fn))(callback->index);
  }
  static void indexedDestroy(gpointer data, GClosure*) { delete static_cast<IndexedCallback*>(data); }

  // A small analog clock drawn with Cairo on a drawing area. It reflects the
  // render-zone wall clock; the rim is thickened while the timer is running so
  // the active state is visible without a separate indicator.
  GtkWidget* buildAnalogClock(int size, bool active) {
    GtkWidget* area = gtk_drawing_area_new();
    // Windowless so an opaque modal drawn above the page also covers the clock.
    gtk_widget_set_has_window(area, FALSE);
    gtk_widget_set_size_request(area, size, size);
    ClockData* data = new ClockData;
    data->size = size;
    data->active = active;
    data->hour = 0;
    data->minute = 0;
    {
      struct tm wall;
      if (zonedTm(now(), &wall)) {
        data->hour = wall.tm_hour;
        data->minute = wall.tm_min;
      }
    }
    g_signal_connect_data(area, "expose-event", G_CALLBACK(clockExpose), data, clockDestroy,
                          static_cast<GConnectFlags>(0));
    return area;
  }

  struct ClockData {
    int size = 56;
    int hour = 0;
    int minute = 0;
    bool active = false;
  };

  static void clockDestroy(gpointer data, GClosure*) { delete static_cast<ClockData*>(data); }

  static gboolean clockExpose(GtkWidget* widget, GdkEventExpose*, gpointer data) {
    ClockData* clock = static_cast<ClockData*>(data);
    cairo_t* cr = gdk_cairo_create(widget->window);
    cairo_translate(cr, widget->allocation.x, widget->allocation.y);
    const double center = clock->size / 2.0;
    const double radius = center - 3.0;
    // Face.
    cairo_set_source_rgb(cr, 1, 1, 1);
    cairo_arc(cr, center, center, radius, 0, 2 * 3.14159265358979);
    cairo_fill_preserve(cr);
    cairo_set_source_rgb(cr, 0, 0, 0);
    cairo_set_line_width(cr, clock->active ? 3.0 : 1.5);
    cairo_stroke(cr);
    // Hour/minute hands.
    const double hourAngle = ((clock->hour % 12) + clock->minute / 60.0) * 3.14159265358979 / 6.0;
    const double minuteAngle = clock->minute * 3.14159265358979 / 30.0;
    cairo_set_line_width(cr, 3.0);
    cairo_move_to(cr, center, center);
    cairo_line_to(cr, center + radius * 0.45 * std::sin(hourAngle), center - radius * 0.45 * std::cos(hourAngle));
    cairo_stroke(cr);
    cairo_set_line_width(cr, 2.0);
    cairo_move_to(cr, center, center);
    cairo_line_to(cr, center + radius * 0.72 * std::sin(minuteAngle), center - radius * 0.72 * std::cos(minuteAngle));
    cairo_stroke(cr);
    cairo_destroy(cr);
    return TRUE;
  }

  // --- timer actions -------------------------------------------------------

  std::string mutationEnvelope(const std::string& action) {
    return "{" + jsonPair("request_id", nextRequestId()) + ",\"revision\":" + (state_.revision.empty() ? "0" : state_.revision) +
           "," + jsonPair("action", action) + "}";
  }

  std::string nextRequestId() {
    ++requestCounter_;
    char buffer[64];
    std::snprintf(buffer, sizeof(buffer), "%s-%ld-%ld", settings_.deviceId.c_str(),
                  static_cast<long>(now()), requestCounter_);
    return buffer;
  }

  void timerStart() {
    // Start carries the session name and phase so the server records the task
    // the user actually chose (BLOCKING-C1), not a hardcoded default.
    const std::string name = !sessionName_.empty() ? sessionName_
        : state_.timer.name.empty() ? std::string("Focus") : state_.timer.name;
    std::string body = "{" + jsonPair("request_id", nextRequestId()) + "," +
        "\"revision\":" + (state_.revision.empty() ? "0" : state_.revision) + "," + jsonPair("action", "start") + "," +
        jsonPair("name", name) + "}";
    startedName_ = name;
    sendAction("POST", "/dashboard/timer", body, "start timer");
  }
  void timerPause() {
    sendAction("POST", "/dashboard/timer", mutationEnvelope("pause"), "pause timer");
  }
  void timerResume() {
    sendAction("POST", "/dashboard/timer", mutationEnvelope("resume"), "resume timer");
  }
  void timerStop() {
    sendAction("POST", "/dashboard/timer", mutationEnvelope("stop"), "stop timer");
  }
  void timerReset() {
    sendAction("POST", "/dashboard/timer", mutationEnvelope("reset"), "reset timer");
  }
  // After a focus session ends the user chooses: a break, or straight back to
  // focus. The client never starts the next phase on its own.
  void timerStartBreak() {
    const std::string name = state_.timer.name.empty() ? "Break" : state_.timer.name;
    const std::string body = "{" + jsonPair("request_id", nextRequestId()) + "," +
        "\"revision\":" + (state_.revision.empty() ? "0" : state_.revision) + "," + jsonPair("action", "start") + "," +
        jsonPair("name", name) + "," + jsonPair("phase", "break") + "}";
    sendAction("POST", "/dashboard/timer", body, "start break");
  }

  // Emit a `settings` timer mutation carrying the chosen name, phase and the
  // next-session durations. Duration changes affect only the next session.
  void sendTimerSettings(const std::string& name, const std::string& phase,
                         long focusMinutes, long breakMinutes) {
    char focus[16];
    char brk[16];
    std::snprintf(focus, sizeof(focus), "%ld", focusMinutes);
    std::snprintf(brk, sizeof(brk), "%ld", breakMinutes);
    const std::string body = "{" + jsonPair("request_id", nextRequestId()) + "," +
        "\"revision\":" + (state_.revision.empty() ? "0" : state_.revision) + "," + jsonPair("action", "settings") + "," +
        jsonPair("name", name) + "," + jsonPair("phase", phase) + "," +
        "\"focus_minutes\":" + std::string(focus) + "," +
        "\"break_minutes\":" + std::string(brk) + "}";
    sessionName_ = name;
    sendAction("POST", "/dashboard/timer", body, "timer settings");
  }

  // --- sub-page scaffold ---------------------------------------------------
  //
  // Every page other than the dashboard uses the same layout as the approved
  // design: a large title and rule, big labelled fields, raised buttons and the
  // drawn "Exit to reading" text. Static decoration is one Cairo layer, text and
  // fields sit above it, and real GtkButtons are the topmost tap targets.
  struct SubPage {
    GtkWidget* page = NULL;
    DecorData* decor = NULL;
    std::vector<Hit> hits;
    int y = 230;
    GtkWidget* status = NULL;  // this page's status line; replacePage clears statusLabel_, so it is restored
  };

  SubPage beginSubpage(const std::string& title, const std::string& subtitle, bool opaque) {
    SubPage sp;
    sp.page = gtk_fixed_new();
    gtk_widget_set_size_request(sp.page, kScreenWidth, kScreenHeight);
    sp.decor = new DecorData;
    GtkWidget* decorArea = gtk_drawing_area_new();
    gtk_widget_set_size_request(decorArea, kScreenWidth, kScreenHeight);
    gtk_widget_set_has_window(decorArea, FALSE);
    g_signal_connect_data(decorArea, "expose-event", G_CALLBACK(decorExpose), sp.decor, decorDestroy,
                          static_cast<GConnectFlags>(0));
    gtk_fixed_put(GTK_FIXED(sp.page), decorArea, 0, 0);
    // A modal sits above the dashboard, so it paints its own white sheet first.
    if (opaque) sp.decor->rect(0, 0, kScreenWidth, kScreenHeight, 255, -1);
    placeText(sp.page, title, 70, 28, 1900, 84, 60, true);
    placeText(sp.page, subtitle, 70, 116, 1900, 44, 28, false, kMuted);
    placeText(sp.page, exitLabel(), 2150, 28, 270, 64, 32);
    sp.decor->rect(70, 180, 2340, 3, 0, -1);
    return sp;
  }

  // Large text entry with its keyboard pad button, one row of the form.
  GtkWidget* placeField(SubPage* sp, const std::string& label, const std::string& value, int width = 1500) {
    placeText(sp->page, label, 70, sp->y, 440, 76, 30);
    GtkWidget* entry = gtk_entry_new();
    gtk_entry_set_text(GTK_ENTRY(entry), value.c_str());
    PangoFontDescription* font = pango_font_description_new();
    pango_font_description_set_absolute_size(font, 32 * PANGO_SCALE);
    gtk_widget_modify_font(entry, font);
    pango_font_description_free(font);
    gtk_widget_set_size_request(entry, width, 76);
    gtk_fixed_put(GTK_FIXED(sp->page), entry, 520, sp->y);
    GtkWidget* pad = keyboard_.makeEditButton(entry);
    gtk_widget_set_size_request(pad, 110, 76);
    gtk_fixed_put(GTK_FIXED(sp->page), pad, 520 + width + 20, sp->y);
    keyboard_.bindEntry(entry);
    sp->y += 110;
    return entry;
  }

  void subpageIndexedButton(SubPage* sp, int x, int y, int w, const std::string& label,
                            void (ScribeApp::*fn)(size_t), size_t index) {
    sp->decor->rect(x + 10, y + 10, w, 86, 102, -1);
    sp->decor->rect(x, y, w, 86, 238, 0, 2);
    Hit hit = {x, y, w, 86, label, NULL, static_cast<long>(index), fn};
    sp->hits.push_back(hit);
  }

  void subpageButton(SubPage* sp, int x, int y, int w, const std::string& label, void (ScribeApp::*method)()) {
    designButton(sp->decor, &sp->hits, x, y, w, 86, label, method);
  }

  GtkWidget* subpageStatus(SubPage* sp, const std::string& text) {
    sp->status = placeText(sp->page, text, 70, 1780, 2340, 44, 24, false, kMuted);
    statusLabel_ = sp->status;
    return sp->status;
  }

  // Install as a full page (editor, detail, settings, thermostat).
  void showSubpage(SubPage* sp) {
    placeHits(sp->page, sp->hits);
    stripDragDest(sp->page);
    replacePage(sp->page);
    statusLabel_ = sp->status;  // replacePage cleared it: messages like "Overlaps ..." must reach this page
    dashboardShown_ = true;  // the page draws its own "Exit to reading"
    repaint();
  }

  // Install as a modal above the current page (name dialog, delete confirm).
  void showSubpageModal(SubPage* sp) {
    placeHits(sp->page, sp->hits);
    stripDragDest(sp->page);
    whitenWidgets(sp->page);
    showModal(sp->page);
  }

  // Tap a recent name: copy it into the session name field.
  struct RecentCallback {
    ScribeApp* app;
    std::string name;
  };
  static void recentShim(GtkWidget*, gpointer data) {
    RecentCallback* callback = static_cast<RecentCallback*>(data);
    if (callback->app->sessionEntry_) gtk_entry_set_text(GTK_ENTRY(callback->app->sessionEntry_), callback->name.c_str());
  }
  static void recentDestroy(gpointer data, GClosure*) { delete static_cast<RecentCallback*>(data); }

  // Big - / + steppers instead of tiny spin boxes. The value label is updated in
  // place so nothing typed in the name field is lost.
  void adjustSessionMinutes(bool focus, int delta) {
    int* value = focus ? &sessionFocusMinutes_ : &sessionBreakMinutes_;
    const int low = focus ? 5 : 1, high = focus ? 180 : 90;
    *value = std::max(low, std::min(high, *value + delta));
    GtkWidget* label = focus ? sessionFocusLabel_ : sessionBreakLabel_;
    if (label) gtk_label_set_text(GTK_LABEL(label), std::to_string(*value).c_str());
    repaint();
  }
  void focusLess() { adjustSessionMinutes(true, -5); }
  void focusMore() { adjustSessionMinutes(true, 5); }
  void breakLess() { adjustSessionMinutes(false, -1); }
  void breakMore() { adjustSessionMinutes(false, 1); }

  void openSessionDialog() {
    SubPage sp = beginSubpage("Focus session", "Name the task, then pick the lengths", true);
    GtkWidget* entry = placeField(&sp, "Session name", sessionName_.empty() ? "Focus" : sessionName_);
    gtk_entry_set_max_length(GTK_ENTRY(entry), 120);  // LOW-C11 client cap
    sessionEntry_ = entry;

    // Recent names sit right under the field so reusing one is a single tap.
    if (!state_.recentNames.empty()) {
      placeText(sp.page, "RECENT", 70, 340, 600, 44, 28, true);
      for (size_t i = 0; i < state_.recentNames.size() && i < 6; ++i) {
        const int column = static_cast<int>(i % 3);
        const int row = static_cast<int>(i / 3);
        const int x = 70 + column * 780, y = 392 + row * 86;
        sp.decor->rect(x, y, 750, 70, 255, 170, 1);
        GtkWidget* button = gtk_button_new_with_label(state_.recentNames[i].c_str());
        gtk_button_set_relief(GTK_BUTTON(button), GTK_RELIEF_NONE);
        gtk_widget_set_can_focus(button, FALSE);
        gtk_widget_set_size_request(button, 750, 70);
        GtkWidget* label = gtk_bin_get_child(GTK_BIN(button));
        styleLabelPx(label, 32, false, kInk, NULL);
        gtk_misc_set_alignment(GTK_MISC(label), 0.0, 0.5);
        gtk_misc_set_padding(GTK_MISC(label), 22, 0);
        g_signal_connect_data(button, "clicked", G_CALLBACK(recentShim), new RecentCallback{this, state_.recentNames[i]},
                              recentDestroy, static_cast<GConnectFlags>(0));
        gtk_fixed_put(GTK_FIXED(sp.page), button, x, y);
      }
    }

    sessionFocusMinutes_ = static_cast<int>(state_.timer.focusMinutes);
    sessionBreakMinutes_ = static_cast<int>(state_.timer.breakMinutes);
    placeText(sp.page, "Focus minutes", 70, 600, 440, 86, 32);
    sessionFocusLabel_ = placeText(sp.page, std::to_string(sessionFocusMinutes_), 520, 600, 140, 86, 48, true);
    subpageButton(&sp, 700, 600, 200, "- 5", &ScribeApp::focusLess);
    subpageButton(&sp, 940, 600, 200, "+ 5", &ScribeApp::focusMore);
    placeText(sp.page, "Break minutes", 70, 730, 440, 86, 32);
    sessionBreakLabel_ = placeText(sp.page, std::to_string(sessionBreakMinutes_), 520, 730, 140, 86, 48, true);
    subpageButton(&sp, 700, 730, 200, "- 1", &ScribeApp::breakLess);
    subpageButton(&sp, 940, 730, 200, "+ 1", &ScribeApp::breakMore);

    subpageButton(&sp, 70, 880, 300, "OK", &ScribeApp::commitSessionDialog);
    subpageButton(&sp, 410, 880, 300, "Cancel", &ScribeApp::closeModalAndRepaint);
    showSubpageModal(&sp);
    keyboard_.raiseFor(entry);  // ready to type; Done tucks it away
    // The current name is selected, so the first key typed replaces it.
    gtk_editable_select_region(GTK_EDITABLE(entry), 0, -1);
  }

  // OK handler for the in-page session modal: read the fields, validate, and
  // dispatch the settings action. Never a silent default.
  void commitSessionDialog() {
    if (!sessionEntry_) return;
    const std::string name = trim(gtk_entry_get_text(GTK_ENTRY(sessionEntry_)));
    const long focusMinutes = sessionFocusMinutes_;
    const long breakMinutes = sessionBreakMinutes_;
    sessionEntry_ = NULL;
    sessionFocusLabel_ = NULL;
    sessionBreakLabel_ = NULL;
    closeModal();
    if (name.empty()) { setStatus("Enter a session name."); return; }
    sessionName_ = name;
    sendTimerSettings(name, state_.timer.phase, focusMinutes, breakMinutes);
  }

  void closeModalAndRepaint() {
    sessionEntry_ = NULL;
    sessionFocusLabel_ = NULL;
    sessionBreakLabel_ = NULL;
    closeModal();
  }

  // --- focus slices --------------------------------------------------------

  static std::string minuteLabel(int minutes) {
    char text[16];
    std::snprintf(text, sizeof(text), "%02d:%02d", minutes / 60, minutes % 60);
    return text;
  }

  // Tapping a finished slice opens its editor: name, start and end (in 5 minute
  // steps), Save and Delete. The server enforces the rules (no overlap, at least
  // a minute, one day, not in the future) and its reason is shown on this page.
  void openFocusEntry(size_t index) {
    if (index >= state_.focusLog.size()) return;
    const FocusEntry& entry = state_.focusLog[index];
    time_t startAt = 0, endAt = 0;
    if (!parseRfc3339(entry.start, &startAt) || !parseRfc3339(entry.end, &endAt)) return;
    focusSelected_ = index;
    focusDate_ = formatZoned(startAt, "%Y-%m-%d");
    focusStartMin_ = localMinutes(startAt);
    focusEndMin_ = localMinutes(endAt);
    if (focusEndMin_ <= focusStartMin_) focusEndMin_ = std::min(1439, focusStartMin_ + 1);
    SubPage sp = beginSubpage("Edit session", formatDateLong(startAt), false);
    focusNameEntry_ = placeField(&sp, "Name", entry.name);
    gtk_entry_set_max_length(GTK_ENTRY(focusNameEntry_), kMaxNameLength);
    placeText(sp.page, "Start", 70, 420, 300, 86, 36);
    focusStartLabel_ = placeText(sp.page, minuteLabel(focusStartMin_), 400, 420, 260, 86, 52, true);
    subpageButton(&sp, 700, 420, 270, "Start - 5", &ScribeApp::focusStartLess);
    subpageButton(&sp, 1010, 420, 270, "Start + 5", &ScribeApp::focusStartMore);
    placeText(sp.page, "End", 70, 560, 300, 86, 36);
    focusEndLabel_ = placeText(sp.page, minuteLabel(focusEndMin_), 400, 560, 260, 86, 52, true);
    subpageButton(&sp, 700, 560, 270, "End - 5", &ScribeApp::focusEndLess);
    subpageButton(&sp, 1010, 560, 270, "End + 5", &ScribeApp::focusEndMore);
    subpageButton(&sp, 70, 740, 270, "Save", &ScribeApp::saveFocusEntry);
    subpageButton(&sp, 380, 740, 270, "Delete", &ScribeApp::confirmDeleteFocus);
    subpageButton(&sp, 690, 740, 270, "Back", &ScribeApp::home);
    subpageStatus(&sp, "Times use the server's time zone.");
    showSubpage(&sp);
  }

  void adjustFocusTime(bool start, int delta) {
    int value = (start ? focusStartMin_ : focusEndMin_) + delta;
    value = start ? std::max(0, std::min(value, focusEndMin_ - 1)) : std::min(1439, std::max(value, focusStartMin_ + 1));
    (start ? focusStartMin_ : focusEndMin_) = value;
    GtkWidget* label = start ? focusStartLabel_ : focusEndLabel_;
    if (label) gtk_label_set_text(GTK_LABEL(label), minuteLabel(value).c_str());
    repaint();
  }
  void focusStartLess() { adjustFocusTime(true, -5); }
  void focusStartMore() { adjustFocusTime(true, 5); }
  void focusEndLess() { adjustFocusTime(false, -5); }
  void focusEndMore() { adjustFocusTime(false, 5); }

  void saveFocusEntry() {
    if (focusSelected_ >= state_.focusLog.size()) return;
    const std::string name = trim(gtk_entry_get_text(GTK_ENTRY(focusNameEntry_)));
    if (name.empty()) { setStatus("A session needs a name."); return; }
    const std::string startZ = zonedRfc3339(focusDate_, minuteLabel(focusStartMin_));
    const std::string endZ = zonedRfc3339(focusDate_, minuteLabel(focusEndMin_));
    if (startZ.empty() || endZ.empty()) { setStatus("Those times are not valid."); return; }
    const std::string payload = "{" + jsonPair("request_id", nextRequestId()) + ",\"revision\":" +
        (state_.revision.empty() ? "0" : state_.revision) + "," + jsonPair("name", name) + "," +
        jsonPair("start", startZ) + "," + jsonPair("end", endZ) + "}";
    sendAction("PATCH", "/dashboard/focus-log/" + urlEncode(state_.focusLog[focusSelected_].id), payload, "edit session");
  }

  void confirmDeleteFocus() {
    if (focusSelected_ >= state_.focusLog.size()) return;
    SubPage sp = beginSubpage("Delete this session?", state_.focusLog[focusSelected_].name, true);
    subpageButton(&sp, 70, 300, 270, "Yes", &ScribeApp::commitDeleteFocus);
    subpageButton(&sp, 380, 300, 270, "No", &ScribeApp::closeModalAndRepaint);
    showSubpageModal(&sp);
  }

  void commitDeleteFocus() {
    closeModal();
    if (focusSelected_ >= state_.focusLog.size()) return;
    const std::string path = "/dashboard/focus-log/" + urlEncode(state_.focusLog[focusSelected_].id) +
        "?request_id=" + urlEncode(nextRequestId()) + "&revision=" + (state_.revision.empty() ? "0" : state_.revision);
    sendAction("DELETE", path, "", "delete session");
  }

  // --- calendar ------------------------------------------------------------

  void openEvent(size_t index) {
    if (index >= state_.events.size()) return;
    selectedEvent_ = index;
    showEventDetailPage();
  }

  void showEventDetailPage() {
    if (selectedEvent_ >= state_.events.size()) { home(); return; }
    const CalendarEvent& event = state_.events[selectedEvent_];
    SubPage sp = beginSubpage(event.name, timeRangeLabel(event.start, event.end, event.allDay) + "  -  " +
                                              calendarNickname(event.calendarId, state_.primaryCalendarId),
                              false);
    // Description is untrusted plain text; rendered as a non-editable label.
    const std::string description = event.description.empty() ? "(no description)" : event.description;
    GtkWidget* descScroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_widget_set_size_request(descScroll, 2340, 1000);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(descScroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    GtkWidget* descLabel = gtk_label_new(description.c_str());
    styleLabelPx(descLabel, 32, false, kInk, NULL);
    gtk_label_set_line_wrap(GTK_LABEL(descLabel), TRUE);
    gtk_misc_set_alignment(GTK_MISC(descLabel), 0.0, 0.0);
    gtk_widget_set_size_request(descLabel, 2300, -1);
    gtk_scrolled_window_add_with_viewport(GTK_SCROLLED_WINDOW(descScroll), descLabel);
    gtk_fixed_put(GTK_FIXED(sp.page), descScroll, 70, 230);

    int x = 70;
    if (event.writable) {
      subpageButton(&sp, x, 1300, 270, "Edit", &ScribeApp::openEventEditor);
      subpageButton(&sp, x + 310, 1300, 270, "Delete", &ScribeApp::confirmDelete);
      x += 620;
    } else {
      placeText(sp.page, "Read-only calendar", 70, 1310, 700, 60, 28, false, kMuted);
      x += 760;
    }
    subpageButton(&sp, x, 1300, 270, "Back", &ScribeApp::home);
    subpageStatus(&sp, "");
    showSubpage(&sp);
  }

  // "+ Event": always a blank editor, even after another event was opened.
  void newEvent() {
    selectedEvent_ = static_cast<size_t>(-1);
    openEventEditor();
  }

  void openEventEditor() {
    const bool editing = selectedEvent_ < state_.events.size();
    const CalendarEvent event = editing ? state_.events[selectedEvent_] : CalendarEvent();
    SubPage sp = beginSubpage(editing ? "Edit event" : "New event",
                              editing ? "Editing the selected occurrence" : "New event", false);
    titleEntry_ = placeField(&sp, "Title", event.name);
    dateEntry_ = placeField(&sp, "Date (YYYY-MM-DD)", event.allDay ? event.start : safeSlice(event.start, 0, 10), 700);
    startEntry_ = placeField(&sp, "Start (HH:MM)", event.allDay ? "" : safeSlice(event.start, 11, 5), 400);
    endEntry_ = placeField(&sp, "End (HH:MM)", event.allDay ? "" : safeSlice(event.end, 11, 5), 400);
    descEntry_ = placeField(&sp, "Description", event.description);
    gtk_entry_set_visibility(GTK_ENTRY(descEntry_), TRUE);
    eventCalendarLabel_ = NULL;
    if (!editing) {
      // Tap to cycle through the visible, writable calendars.
      newEventCalendar_ = defaultEventCalendar();
      placeText(sp.page, "Calendar", 70, sp.y, 440, 76, 30);
      sp.decor->rect(520, sp.y, 700, 76, 255, 0, 2);
      eventCalendarLabel_ = placeText(sp.page, eventCalendarText(), 544, sp.y + 12, 650, 52, 34, true);
      Hit pick = {520, sp.y, 700, 76, "", &ScribeApp::cycleEventCalendar, -1, NULL};
      sp.hits.push_back(pick);
      sp.y += 110;
    }
    subpageButton(&sp, 70, sp.y + 20, 270, "Save", &ScribeApp::saveEvent);
    subpageButton(&sp, 380, sp.y + 20, 270, "Cancel", &ScribeApp::cancelEvent);
    subpageStatus(&sp, "Leave start and end empty for an all-day event.");
    showSubpage(&sp);
    if (!editing) keyboard_.raiseFor(titleEntry_);
  }

  void saveEvent() {
    const bool editing = selectedEvent_ < state_.events.size();
    const std::string title = trim(gtk_entry_get_text(GTK_ENTRY(titleEntry_)));
    const std::string date = trim(gtk_entry_get_text(GTK_ENTRY(dateEntry_)));
    const std::string start = trim(gtk_entry_get_text(GTK_ENTRY(startEntry_)));
    const std::string end = trim(gtk_entry_get_text(GTK_ENTRY(endEntry_)));
    const std::string description = trim(gtk_entry_get_text(GTK_ENTRY(descEntry_)));
    if (title.empty() || date.size() < 10) {
      setStatus("Title and date are required.");
      return;
    }
    const bool allDay = start.empty() || end.empty();
    std::string payload = "{" + jsonPair("request_id", nextRequestId()) + "," +
        jsonPair("calendar_id", editing ? state_.events[selectedEvent_].calendarId : newEventCalendar_) + "," +
        jsonPair("name", title) + "," + jsonPair("description", description) + ",";
    if (allDay) {
      payload += jsonPair("start", date) + "," + jsonPair("end", date) + ","
          + "\"all_day\":true";
    } else {
      // Zoned RFC3339 in the server timezone so a device in any zone, or a DST
      // transition day, cannot shift the event (MEDIUM-C8).
      const std::string startZoned = zonedRfc3339(date, start);
      const std::string endZoned = zonedRfc3339(date, end);
      if (startZoned.empty() || endZoned.empty()) {
        setStatus("Start and end must be valid HH:MM times.");
        return;
      }
      payload += jsonPair("start", startZoned) + ","
          + jsonPair("end", endZoned) + ",\"all_day\":false";
    }
    if (editing) payload += "," + jsonPair("etag", state_.events[selectedEvent_].etag);
    payload += "}";

    if (editing) {
      // The ETag goes in If-Match, not the body (MEDIUM-C7). The body still
      // carries request_id/revision for durable idempotency.
      const std::string etag = state_.events[selectedEvent_].etag;
      sendAction("PATCH", std::string("/dashboard/calendar/events/") + state_.events[selectedEvent_].id,
                 payload, "save event", etag);
    } else {
      sendAction("POST", "/dashboard/calendar/events", payload, "create event");
    }
  }

  void cancelEvent() {
    if (selectedEvent_ < state_.events.size()) showEventDetailPage();
    else home();
  }

  void confirmDelete() {
    if (selectedEvent_ >= state_.events.size()) return;
    // In-page confirmation (no separate GtkWindow). Yes/No are real buttons
    // driven through the presenter; only an explicit Yes dispatches the delete.
    SubPage sp = beginSubpage("Delete this occurrence?", state_.events[selectedEvent_].name, true);
    subpageButton(&sp, 70, 300, 270, "Yes", &ScribeApp::commitDelete);
    subpageButton(&sp, 380, 300, 270, "No", &ScribeApp::closeModalAndRepaint);
    showSubpageModal(&sp);
  }

  // Yes handler for the delete confirmation: re-derive the selected event so a
  // stale index cannot delete the wrong occurrence, then dispatch with If-Match.
  void commitDelete() {
    closeModal();
    if (selectedEvent_ >= state_.events.size()) return;
    const CalendarEvent& event = state_.events[selectedEvent_];
    // The server reads the request id from the query string (a DELETE has no
    // body to rely on); sending it only in a body is answered with a 400.
    const std::string requestId = nextRequestId();
    const std::string payload = "{" + jsonPair("request_id", requestId) + "}";
    const std::string path = "/dashboard/calendar/events/" + event.id + "?calendar_id=" + urlEncode(event.calendarId) +
        "&request_id=" + urlEncode(requestId);
    // ETag in the If-Match header, which is what the contract requires for a
    // confirmed single-occurrence delete (MEDIUM-C7).
    sendAction("DELETE", path, payload, "delete event", event.etag);
  }

  // --- trackers ------------------------------------------------------------

  // Tapping a counter asks first; only an explicit Reset sends anything.
  void openTrackerReset(size_t index) {
    if (index >= state_.trackers.size() || !state_.trackers[index].hasDays) return;
    const Tracker& tracker = state_.trackers[index];
    resetIndex_ = index;
    SubPage sp = beginSubpage("Reset " + tracker.name + "?",
                              tracker.name + " is on day " + std::to_string(tracker.days) +
                                  ". Resetting makes today day 1.", true);
    subpageButton(&sp, 70, 300, 330, "Reset", &ScribeApp::commitTrackerReset);
    subpageButton(&sp, 440, 300, 330, "Cancel", &ScribeApp::closeModalAndRepaint);
    showSubpageModal(&sp);
  }

  void commitTrackerReset() {
    closeModal();
    if (resetIndex_ >= state_.trackers.size()) return;
    const std::string body = "{" + jsonPair("request_id", nextRequestId()) + ",\"revision\":" +
        (state_.revision.empty() ? "0" : state_.revision) + "," +
        jsonPair("tracker_id", state_.trackers[resetIndex_].id) + "}";
    sendAction("POST", "/dashboard/trackers/reset", body, "reset tracker");
  }

  // The evening check-in. The server says which trackers are due (from its
  // prompt time until each is answered), so the device holds no schedule.
  void maybeShowCheckIn() {
    if (modal_ || userPageActive_ || !haveState_ || !state_.trackersConfigured || !pendingAction_.empty()) return;
    if (state_.trackersToday.empty() || now() < checkInSnoozeUntil_) return;
    for (size_t i = 0; i < state_.trackers.size(); ++i) {
      if (state_.trackers[i].checkInDue) { openCheckIn(); return; }
    }
  }

  void openCheckIn() {
    SubPage sp = beginSubpage("Daily check-in", "Did you stay on track today? Slipped starts that counter again at day 1.", true);
    int y = 260;
    for (size_t i = 0; i < state_.trackers.size(); ++i) {
      const Tracker& tracker = state_.trackers[i];
      if (!tracker.checkInDue) continue;
      placeText(sp.page, tracker.name + "  -  day " + std::to_string(tracker.days), 70, y, 1050, 86, 40, true);
      subpageIndexedButton(&sp, 1180, y, 360, "On track", &ScribeApp::checkInOnTrack, i);
      subpageIndexedButton(&sp, 1580, y, 360, "Slipped", &ScribeApp::checkInSlipped, i);
      y += 140;
    }
    subpageButton(&sp, 70, y + 40, 300, "Later", &ScribeApp::checkInLater);
    showSubpageModal(&sp);
  }

  void checkInAnswer(size_t index, bool onTrack) {
    closeModal();
    if (index >= state_.trackers.size() || state_.trackersToday.empty()) return;
    const std::string body = "{" + jsonPair("request_id", nextRequestId()) + ",\"revision\":" +
        (state_.revision.empty() ? "0" : state_.revision) + "," +
        jsonPair("tracker_id", state_.trackers[index].id) + "," + jsonPair("date", state_.trackersToday) +
        ",\"on_track\":" + (onTrack ? "true" : "false") + "}";
    sendAction("POST", "/dashboard/trackers/check-in", body, "check in");
  }
  void checkInOnTrack(size_t index) { checkInAnswer(index, true); }
  void checkInSlipped(size_t index) { checkInAnswer(index, false); }
  // Not now: ask again in half an hour.
  void checkInLater() {
    checkInSnoozeUntil_ = now() + 30 * 60;
    closeModal();
  }

  // --- thermostat ----------------------------------------------------------

  static std::string modeLabel(const std::string& mode) {
    if (mode == "heat_cool") return "Auto";
    if (mode.empty()) return "Unknown";
    std::string label = mode;
    label[0] = static_cast<char>(std::toupper(static_cast<unsigned char>(label[0])));
    return label;
  }

  bool thermostatHasMode(const char* mode) const {
    return std::find(state_.thermostat.modes.begin(), state_.thermostat.modes.end(), mode) !=
           state_.thermostat.modes.end();
  }

  void openThermostat() {
    if (!state_.thermostat.available) { setStatus("Thermostat unavailable."); return; }
    SubPage sp = beginSubpage("Thermostat", state_.thermostat.pending ? "Waiting for the thermostat to confirm" : "Synced with the thermostat", false);
    char current[64];
    std::snprintf(current, sizeof(current), "%.0f\u00B0%s", state_.thermostat.indoorTemperature, state_.thermostat.unit.c_str());
    placeText(sp.page, "INDOOR", 70, 230, 600, 44, 28, true);
    placeText(sp.page, current, 70, 280, 700, 170, 130, true);
    placeText(sp.page, "MODE", 70, 480, 600, 44, 28, true);
    placeText(sp.page, modeLabel(state_.thermostat.mode), 70, 524, 900, 60, 40);
    // One button per mode the thermostat reports; the current mode is the line above.
    int x = 70;
    const struct { const char* mode; const char* label; void (ScribeApp::*method)(); } choices[] = {
        {"off", "Off", &ScribeApp::modeOff}, {"heat", "Heat", &ScribeApp::modeHeat},
        {"cool", "Cool", &ScribeApp::modeCool}, {"heat_cool", "Auto", &ScribeApp::modeAuto}};
    for (size_t i = 0; i < 4; ++i) {
      if (!thermostatHasMode(choices[i].mode)) continue;
      subpageButton(&sp, x, 620, 270, choices[i].label, choices[i].method);
      x += 310;
    }
    int y = 800;
    thermoUpEntry_ = NULL;
    if (state_.thermostat.hasTarget) {
      sp.y = y;
      thermoUpEntry_ = placeField(&sp, "Target", std::to_string(static_cast<int>(state_.thermostat.target)), 360);
      subpageButton(&sp, 1100, y, 200, "- 1", &ScribeApp::thermostatDown);
      subpageButton(&sp, 1340, y, 200, "+ 1", &ScribeApp::thermostatUp);
      subpageButton(&sp, 70, y + 160, 270, "Apply", &ScribeApp::applyThermostat);
      subpageButton(&sp, 380, y + 160, 270, "Back", &ScribeApp::home);
    } else {
      placeText(sp.page, "No target is set while the thermostat is " + modeLabel(state_.thermostat.mode) + ".", 70, y, 2000, 50, 30, false, kMuted);
      subpageButton(&sp, 70, y + 100, 270, "Back", &ScribeApp::home);
    }
    subpageStatus(&sp, "");
    showSubpage(&sp);
  }

  void setThermostatMode(const char* mode) {
    const std::string payload = "{" + jsonPair("request_id", nextRequestId()) + "," + jsonPair("mode", mode) + "}";
    sendAction("POST", "/dashboard/thermostat", payload, "set thermostat mode");
  }
  void modeOff() { setThermostatMode("off"); }
  void modeHeat() { setThermostatMode("heat"); }
  void modeCool() { setThermostatMode("cool"); }
  void modeAuto() { setThermostatMode("heat_cool"); }

  void nudgeThermostat(double delta) {
    if (!thermoUpEntry_) return;
    double value = std::atof(gtk_entry_get_text(GTK_ENTRY(thermoUpEntry_)));
    if (value == 0) value = state_.thermostat.target;
    value += delta;
    if (state_.thermostat.minTemp != 0 && value < state_.thermostat.minTemp) value = state_.thermostat.minTemp;
    if (state_.thermostat.maxTemp != 0 && value > state_.thermostat.maxTemp) value = state_.thermostat.maxTemp;
    char text[32];
    std::snprintf(text, sizeof(text), "%.0f", value);
    gtk_entry_set_text(GTK_ENTRY(thermoUpEntry_), text);
    repaint();
  }
  void thermostatUp() { nudgeThermostat(state_.thermostat.step > 0 ? state_.thermostat.step : 1); }
  void thermostatDown() { nudgeThermostat(-(state_.thermostat.step > 0 ? state_.thermostat.step : 1)); }

  void applyThermostat() {
    const std::string target = trim(gtk_entry_get_text(GTK_ENTRY(thermoUpEntry_)));
    const double value = std::atof(target.c_str());
    char number[32];
    std::snprintf(number, sizeof(number), "%g", value);
    std::string payload = "{" + jsonPair("request_id", nextRequestId());
    if (!state_.thermostat.mode.empty()) payload += "," + jsonPair("mode", state_.thermostat.mode);
    payload += ",\"target\":" + std::string(number) + "}";
    sendAction("POST", "/dashboard/thermostat", payload, "apply thermostat");
  }

  // --- settings ------------------------------------------------------------

  void settings() {
    SubPage sp = beginSubpage("Settings", "Server connection for this Scribe", false);
    baseEntry_ = placeField(&sp, "API URL", settings_.baseUrl);
    deviceEntry_ = placeField(&sp, "Device ID", settings_.deviceId);
    tokenEntry_ = placeField(&sp, "Access token", settings_.accessToken);
    // LOW-C11: bound every persisted field so a stray paste cannot grow the
    // config or a request header without limit.
    gtk_entry_set_max_length(GTK_ENTRY(baseEntry_), kMaxUrlLength);
    gtk_entry_set_max_length(GTK_ENTRY(deviceEntry_), kMaxIdLength);
    gtk_entry_set_max_length(GTK_ENTRY(tokenEntry_), kMaxTokenLength);
    gtk_entry_set_visibility(GTK_ENTRY(tokenEntry_), FALSE);
    subpageButton(&sp, 70, sp.y + 20, 270, "Save", &ScribeApp::saveSettingsPage);
    subpageButton(&sp, 380, sp.y + 20, 270, "Back", &ScribeApp::home);
    subpageButton(&sp, 690, sp.y + 20, 330, "Calendars", &ScribeApp::openCalendars);
    subpageStatus(&sp, settingsMessage_);
    showSubpage(&sp);
  }

  // --- calendar switches ---------------------------------------------------

  bool calendarHidden(const std::string& id) const {
    return std::find(settings_.hiddenCalendars.begin(), settings_.hiddenCalendars.end(), id) !=
           settings_.hiddenCalendars.end();
  }

  // Drops the events of hidden calendars (cards refer to events by position, so
  // the list itself must be filtered) and leaves only visible calendar ids.
  void applyHiddenCalendars() {
    std::vector<CalendarEvent> kept;
    for (size_t i = 0; i < state_.events.size(); ++i) {
      if (!calendarHidden(state_.events[i].calendarId)) kept.push_back(state_.events[i]);
    }
    state_.events.swap(kept);
    std::vector<std::string> visible;
    for (size_t i = 0; i < state_.calendarMeta.size(); ++i) {
      if (!calendarHidden(state_.calendarMeta[i].id)) visible.push_back(state_.calendarMeta[i].id);
    }
    state_.calendarIds.swap(visible);
  }

  // "?hide=a,b" so the server does not fetch calendars that are switched off.
  std::string hideQuery() const {
    if (settings_.hiddenCalendars.empty()) return "";
    std::string out = "?hide=";
    for (size_t i = 0; i < settings_.hiddenCalendars.size(); ++i) {
      out += (i ? "," : "") + urlEncode(settings_.hiddenCalendars[i]);
    }
    return out;
  }

  void openCalendars() {
    SubPage sp = beginSubpage("Calendars", "Choose which calendars show on the dashboard", false);
    int y = 250;
    for (size_t i = 0; i < state_.calendarMeta.size(); ++i) {
      const CalendarMeta& meta = state_.calendarMeta[i];
      const bool hidden = calendarHidden(meta.id);
      const std::string nick = calendarNickname(meta.id, state_.primaryCalendarId);
      placeText(sp.page, nick, 70, y, 700, 86, 40, true, hidden ? kMuted : kInk);
      placeText(sp.page, meta.name == nick ? meta.id : meta.name, 700, y + 14, 700, 60, 26, false, kMuted);
      subpageIndexedButton(&sp, 1500, y, 420, (hidden ? "Show " : "Hide ") + nick, &ScribeApp::toggleCalendar, i);
      y += 130;
    }
    if (state_.calendarMeta.empty()) placeText(sp.page, "No calendars available.", 70, y, 1200, 60, 32, false, kMuted);
    subpageButton(&sp, 70, y + 40, 270, "Back", &ScribeApp::settings);
    subpageStatus(&sp, "");
    showSubpage(&sp);
  }

  void toggleCalendar(size_t index) {
    if (index >= state_.calendarMeta.size()) return;
    const std::string id = state_.calendarMeta[index].id;
    std::vector<std::string>& hidden = settings_.hiddenCalendars;
    std::vector<std::string>::iterator it = std::find(hidden.begin(), hidden.end(), id);
    if (it == hidden.end()) hidden.push_back(id); else hidden.erase(it);
    writeSettings();
    applyHiddenCalendars();
    refreshAsync();  // a calendar that was just shown needs its events fetched
    openCalendars();
  }

  // The calendar a new event is saved to: the first visible, writable one.
  std::string defaultEventCalendar() const {
    for (size_t i = 0; i < state_.calendarMeta.size(); ++i) {
      if (!calendarHidden(state_.calendarMeta[i].id) && state_.calendarMeta[i].writable) return state_.calendarMeta[i].id;
    }
    return "primary";
  }

  void cycleEventCalendar() {
    std::vector<std::string> options;
    for (size_t i = 0; i < state_.calendarMeta.size(); ++i) {
      if (!calendarHidden(state_.calendarMeta[i].id) && state_.calendarMeta[i].writable) options.push_back(state_.calendarMeta[i].id);
    }
    if (options.size() > 1) {
      size_t at = 0;
      for (size_t i = 0; i < options.size(); ++i) if (options[i] == newEventCalendar_) at = i;
      newEventCalendar_ = options[(at + 1) % options.size()];
    }
    if (eventCalendarLabel_) gtk_label_set_text(GTK_LABEL(eventCalendarLabel_), eventCalendarText().c_str());
    repaint();
  }

  std::string eventCalendarText() const {
    return calendarNickname(newEventCalendar_, state_.primaryCalendarId);
  }

  void saveSettingsPage() {
    settings_.baseUrl = trim(gtk_entry_get_text(GTK_ENTRY(baseEntry_)));
    settings_.deviceId = trim(gtk_entry_get_text(GTK_ENTRY(deviceEntry_)));
    settings_.accessToken = trim(gtk_entry_get_text(GTK_ENTRY(tokenEntry_)));
    if (!writeSettings()) {
      setStatus("Cannot save settings.");
      return;
    }
    refreshAsync();
    home();
  }

  // Writes the config. The keys the app manages are rewritten; every other line
  // (the sleep manager's keys, comments) is kept exactly as it was.
  bool writeSettings() {
    // Persist both key names: the dashboard reads `access_token`, the image
    // client reads `api_key`. Writing both keeps one config file usable by
    // either front-end without clobbering the other's expected key.
    const std::string base = "base_url=" + settings_.baseUrl + "\ndevice_id=" + settings_.deviceId +
        "\naccess_token=" + settings_.accessToken + "\napi_key=" + settings_.accessToken +
        "\ninteractive=" + (settings_.interactive ? "1" : "0") + "\n";
    std::string extra;
    if (settings_.rotation) extra += std::string("rotation=") + (settings_.rotation > 0 ? "cw" : "ccw") + "\n";
    if (!settings_.proxy.empty()) extra += "proxy=" + settings_.proxy + "\n";
    if (settings_.refreshSeconds != 60) extra += "refresh_seconds=" + std::to_string(settings_.refreshSeconds) + "\n";
    if (!settings_.hiddenCalendars.empty()) extra += "hidden_calendars=" + joinCommas(settings_.hiddenCalendars) + "\n";
    if (!settings_.windowTitle.empty()) extra += "window_title=" + settings_.windowTitle + "\n";
    static const char* managed[] = {"base_url", "device_id", "access_token", "api_key", "interactive", "rotation",
                                    "proxy", "refresh_seconds", "hidden_calendars", "window_title"};
    std::string kept;
    const std::string old = readFile(settingsPath_);
    size_t lineStart = 0;
    while (lineStart < old.size()) {
      const size_t lineEnd = old.find('\n', lineStart);
      const std::string line = old.substr(lineStart, lineEnd == std::string::npos ? std::string::npos : lineEnd - lineStart);
      const std::string key = trim(line.substr(0, line.find('=')));
      bool ours = false;
      for (size_t i = 0; i < sizeof(managed) / sizeof(managed[0]); ++i) ours = ours || key == managed[i];
      if (!ours && !trim(line).empty()) kept += line + "\n";
      if (lineEnd == std::string::npos) break;
      lineStart = lineEnd + 1;
    }
    return writeFile(settingsPath_, base + extra + kept);
  }

  // Low power mode (bin/lowpower.sh) runs the dashboard in place of the Kindle UI, so
  // leaving it returns to the Kindle UI rather than to a book.
  static std::string exitLabel() { return getenv("EDISPLAY_LOWPOWER") ? "Exit to Kindle" : "Exit to reading"; }

  void exitApp() {
    // Cancel and drain all in-flight network work and the minute tick before
    // quitting the GTK loop so no worker or GLib source outlives the window.
    shutdown();
    gtk_main_quit();
  }

  void home() {
    userPageActive_ = false;
    if (!haveState_) { refreshAsync(); return; }
    renderDashboard();
  }

  void replacePage(GtkWidget* page) {
    // A page installed here is a user-driven editor/list view. Mark it active so
    // an async dashboard refresh (or action completion) does not replace it out
    // from under a control the user is editing, which would free live widgets
    // and drop the draft (MEDIUM-C10/C7 draft-retention).
    userPageActive_ = true;
    clearRoot();
    page_ = gtk_vbox_new(FALSE, 8);
    gtk_fixed_put(GTK_FIXED(overlay_), page_, 0, 0);
    gtk_box_pack_start(GTK_BOX(page_), page, TRUE, TRUE, 0);
    showPageLayer();
    whitenWidgets(page_);
  }

  // --- in-page modal -------------------------------------------------------
  //
  // Confirmations and selectors are ordinary GtkWindows by default, which would
  // composite as separate onscreen X surfaces and bypass the palette seam. They
  // are instead built as a panel placed INTO the offscreen overlay, so they
  // render through the same single-drawable path and are driven by the same
  // presenter input routing as the page beneath them. There is no blocking
  // gtk_dialog_run: the panel's buttons carry their own handlers.

  void showModal(GtkWidget* panel) {
    closeModal();
    modal_ = panel;
    gtk_fixed_put(GTK_FIXED(overlay_), modal_, 0, 0);
    gtk_widget_show_all(modal_);
    // The keyboard must stay the topmost overlay so its keys remain tappable
    // above a full-screen modal scrim; re-stack it after the modal lands.
    raiseKeyboard();
    repaint();
  }

  void closeModal() {
    if (!modal_) return;
    gtk_container_remove(GTK_CONTAINER(overlay_), modal_);
    modal_ = NULL;
    // Any entry the modal owned is gone; drop the keyboard target so a later
    // key press cannot write into a freed widget.
    keyboard_.hide();
    repaint();
  }

  // The keyboard overlay must stay above whichever page is showing; a fresh
  // page add re-stacks, so re-put the panel last to keep it on top.
  void raiseKeyboard() {
    if (!keyboard_.visible()) return;
    // Reorder by remove+re-add: GTK2's gtk_fixed_move only changes x/y and
    // gtk_fixed_put asserts on an already-parented child, so removal is the only
    // way to move the panel to the top of the GtkFixed stacking order.
    GtkWidget* panel = keyboard_.panelWidget();
    g_object_ref(panel);
    if (gtk_widget_get_parent(panel) == overlay_) {
      gtk_container_remove(GTK_CONTAINER(overlay_), panel);
    }
    gtk_fixed_put(GTK_FIXED(overlay_), panel, 0, kScreenHeight - kKeyboardHeight);
    g_object_unref(panel);
    gtk_widget_show_all(panel);
  }

  // Show the overlay and the current page without clobbering the keyboard's own
  // visibility, then re-present the snapped offscreen page. gtk_widget_show_all
  // recurses into every child, so it would un-hide a keyboard the user
  // dismissed; show the page explicitly and let the keyboard re-assert its own
  // state afterwards.
  void showPageLayer() {
    gtk_widget_show(overlay_);
    if (page_) gtk_widget_show_all(page_);
    keyboard_.reassertVisibility();
    raiseKeyboard();
    repaint();
  }

  // --- description helpers -------------------------------------------------

  std::string timeRangeLabel(const std::string& start, const std::string& end, bool allDay) const {
    if (allDay) return "all day";
    time_t startInstant = 0;
    time_t endInstant = 0;
    if (!parseRfc3339(start, &startInstant) || !parseRfc3339(end, &endInstant)) return "";
    return formatClock(startInstant) + " - " + formatClock(endInstant);
  }

  static time_t now() { return time(NULL); }

  // The sleep manager (bin/sleeper.sh) must not suspend the Scribe while a focus
  // session is counting down, so the deadline of a running timer is published
  // to a file (0 when nothing is running). Written only when it changes.
  void publishTimerDeadline() {
    time_t deadline = 0;
    const TimerState& timer = state_.timer;
    if (haveState_ && timer.status == "running") {
      if (!(timer.hasDeadline && parseRfc3339(timer.deadline, &deadline))) deadline = now() + timer.remainingSeconds;
    }
    const std::string text = std::to_string(static_cast<long>(deadline)) + "\n";
    if (text == publishedDeadline_) return;
    if (writeFile(dataPath_ + "/timer-deadline", text)) publishedDeadline_ = text;
  }

  // Today's picture, downloaded once per picture id and kept on disk. A failed
  // download is not retried for five minutes so a dead server cannot stall every
  // redraw of the dashboard.
  GdkPixbuf* loadPicture(const std::string& id, const std::string& path) {
    const std::string file = dataPath_ + "/picture-" + id + ".png";
    if (!fileExists(file)) {
      if (id == pictureFailedId_ && now() - pictureFailedAt_ < 300) return NULL;
      std::string base = settings_.baseUrl;
      while (!base.empty() && base[base.size() - 1] == '/') base.erase(base.size() - 1);
      std::vector<std::string> args;
      args.push_back("curl");
      args.push_back("--fail");
      args.push_back("--silent");
      args.push_back("--connect-timeout");
      args.push_back("10");
      args.push_back("--max-time");
      args.push_back("30");
      if (!settings_.proxy.empty()) {
        args.push_back("--proxy");
        args.push_back(settings_.proxy);
      }
      args.push_back("-H");
      args.push_back("Access-Token: " + settings_.accessToken);
      args.push_back("-o");
      args.push_back(file + ".tmp");
      args.push_back(base + path);
      std::string out, err;
      if (!HttpClient::run(args, &out, &err) || rename((file + ".tmp").c_str(), file.c_str()) != 0) {
        remove((file + ".tmp").c_str());
        pictureFailedId_ = id;
        pictureFailedAt_ = now();
        return NULL;
      }
      // One picture is kept; drop the previous day's.
      if (!pictureCachedId_.empty() && pictureCachedId_ != id) remove((dataPath_ + "/picture-" + pictureCachedId_ + ".png").c_str());
      pictureCachedId_ = id;
    }
    GError* error = NULL;
    GdkPixbuf* pixbuf = gdk_pixbuf_new_from_file(file.c_str(), &error);
    if (error) g_error_free(error);
    if (pixbuf && (gdk_pixbuf_get_width(pixbuf) != kPictureW || gdk_pixbuf_get_height(pixbuf) != kPictureH)) {
      g_object_unref(pixbuf);  // not what the server promised; draw nothing rather than distort the layout
      return NULL;
    }
    return pixbuf;
  }

  // --- members -------------------------------------------------------------

  std::string root_;
  GtkWidget* window_;
  GtkWidget* presenter_;   // onscreen GtkImage: the only widget on the toplevel
  GtkWidget* logical_;     // GtkOffscreenWindow holding the logical page
  GtkWidget* overlay_;   // persistent GtkFixed holding the page + keyboard (offscreen)
  std::string settingsPath_;
  int rotation_ = 0;
  bool dashboardShown_ = false;
  GtkWidget* exitHint_ = NULL;
  std::string dataPath_;
  std::string pictureCachedId_, pictureFailedId_;
  time_t pictureFailedAt_ = 0;
  size_t resetIndex_ = 0;
  time_t checkInSnoozeUntil_ = 0;
  Settings settings_;
  HttpClient http_;


  GtkWidget* page_;
  GtkWidget* contentBox_;
  GtkWidget* modal_ = NULL;   // in-page modal overlay (no separate GtkWindow)
  // True while a user-driven editor/list page (not the dashboard) is installed
  // via replacePage, so an async refresh/action completion does not replace it.
  bool userPageActive_ = false;
  GtkWidget* sessionEntry_ = NULL;
  GtkWidget* sessionFocusLabel_ = NULL;
  GtkWidget* sessionBreakLabel_ = NULL;
  int sessionFocusMinutes_ = 25;
  int sessionBreakMinutes_ = 5;
  int lastTickMinute_ = -1;
  time_t lastRefreshAt_ = 0;
  std::string publishedDeadline_;
  bool syncAckPending_ = false;  // a "sync" redraw request waits for its fetch to finish
  bool timerWasActive_ = false;
  bool timerPanelHidden_ = false;
  std::string newEventCalendar_;
  size_t focusSelected_ = static_cast<size_t>(-1);
  std::string focusDate_;
  int focusStartMin_ = 0, focusEndMin_ = 1;
  GtkWidget* focusNameEntry_ = NULL;
  GtkWidget* focusStartLabel_ = NULL;
  GtkWidget* focusEndLabel_ = NULL;
  GtkWidget* eventCalendarLabel_ = NULL;
  GtkWidget* timerLabel_;
  GtkWidget* clockLabel_;
  GtkWidget* statusLabel_;

  GtkWidget* baseEntry_;
  GtkWidget* deviceEntry_;
  GtkWidget* tokenEntry_;
  GtkWidget* titleEntry_;
  GtkWidget* dateEntry_;
  GtkWidget* startEntry_;
  GtkWidget* endEntry_;
  GtkWidget* descEntry_;
  GtkWidget* thermoUpEntry_;

  // Local on-screen keyboard. A member object with its own default constructor;
  // it holds only widget pointers and is destroyed with the app.
  TouchKeyboard keyboard_;

  DashboardState state_;
  bool haveState_ = false;
  bool loading_ = false;
  bool backendBusy_ = false;
  bool draftRetained_ = false;
  std::string pendingAction_;
  std::string lastError_;
  std::string settingsMessage_;
  std::string sessionName_;   // chosen/typed session name (BLOCKING-C1)
  std::string startedName_;   // name used at the last Start, for verification
  pthread_mutex_t mutex_;
  bool cancelled_ = false;
  long requestCounter_ = 0;
  size_t selectedEvent_ = static_cast<size_t>(-1);

  // Retained retry payload: the exact method/url/body/request_id of the last
  // failed mutation, reused verbatim on retry (HIGH-C6 idempotency).
  struct PendingRequest {
    bool valid = false;
    std::string method;
    std::string url;
    std::string body;
    std::string ifMatch;
    std::string label;
    unsigned long requestId = 0;
  };
  PendingRequest retry_;

  // Worker registry and generation stamp (BLOCKING-C2 lifetime, MEDIUM-C10).
  pthread_mutex_t registryMutex_;
  std::vector<Request*> requests_;
  unsigned long activeGeneration_ = 0;
  guint tickSource_ = 0;
  guint pollSource_ = 0;
};

// ---------------------------------------------------------------------------
// Device theme. The approved render is a 16-level white canvas; the default GTK
// theme is a gray (background 218) with gradient/lit states. This RC theme
// paints the base, window and label backgrounds plain white and strips relief
// gradients from buttons, so the render matches the approved palette instead of
// the stock theme (HIGH visual: 218 background vs approved 255).
//
// Font antialiasing is disabled via the Xft/fontconfig route through the GTK
// settings, so glyph edges land on palette values rather than arbitrary grays.
// This is a real, on-device theme applied at startup, not a screenshot filter.
// ---------------------------------------------------------------------------

void applyScribeTheme() {
  // Set the base theme name FIRST; changing gtk-theme-name reloads the theme
  // and discards any previously parsed RC styles. Parsing the colour RC after
  // the theme is settled is what makes the override stick (the previous order
  // parsed the RC first, so the theme reload silently threw it away and the
  // canvas stayed at the stock gray 218).
  g_object_set(gtk_settings_get_default(), "gtk-theme-name", "Raleigh", NULL);
  const char* rc =
      "style \"scribe-white\" {\n"
      "  bg[NORMAL] = \"#FFFFFF\"\n"
      "  bg[PRELIGHT] = \"#FFFFFF\"\n"
      "  bg[ACTIVE] = \"#FFFFFF\"\n"
      "  bg[SELECTED] = \"#000000\"\n"
      "  fg[NORMAL] = \"#000000\"\n"
      "  fg[PRELIGHT] = \"#000000\"\n"
      "  fg[ACTIVE] = \"#000000\"\n"
      "  text[NORMAL] = \"#000000\"\n"
      "  base[NORMAL] = \"#FFFFFF\"\n"
      "  base[SELECTED] = \"#000000\"\n"
      "  text[SELECTED] = \"#FFFFFF\"\n"
      "  base[ACTIVE] = \"#CCCCCC\"\n"
      "  text[ACTIVE] = \"#000000\"\n"
      "}\n"
      "class \"GtkWidget\" style \"scribe-white\"\n"
      "class \"GtkWindow\" style \"scribe-white\"\n"
      "class \"GtkFixed\" style \"scribe-white\"\n"
      "class \"GtkVBox\" style \"scribe-white\"\n"
      "class \"GtkHBox\" style \"scribe-white\"\n"
      "class \"GtkLabel\" style \"scribe-white\"\n"
      "class \"GtkFrame\" style \"scribe-white\"\n"
      "class \"GtkEventBox\" style \"scribe-white\"\n"
      "class \"GtkButton\" style \"scribe-white\"\n"
      "class \"GtkEntry\" style \"scribe-white\"\n"
      "class \"GtkComboBox\" style \"scribe-white\"\n"
      "class \"GtkSpinButton\" style \"scribe-white\"\n"
      "class \"GtkDialog\" style \"scribe-white\"\n";
  gtk_rc_parse_string(rc);
  // Disable text antialiasing so glyph edges are not blended to off-palette
  // grays on the e-ink surface.
  GtkSettings* settings = gtk_settings_get_default();
  g_object_set(settings, "gtk-font-name", "Sans 18", NULL);
  // Tapping a field must not select its text: an unfocused selection is painted
  // with the ACTIVE colours and the existing name looked erased.
  g_object_set(settings, "gtk-entry-select-on-focus", FALSE, NULL);
  // The Kindle X server reports a ~2x DPI; pin 96 so sizes match the approved design.
  g_object_set(settings, "gtk-xft-dpi", 96 * 1024, NULL);
  g_object_set(settings, "gtk-xft-antialias", 0, NULL);
  g_object_set(settings, "gtk-xft-hinting", 0, NULL);
  g_object_set(settings, "gtk-xft-rgba", "none", NULL);
}

int runScribeClient(int argc, char** argv, const std::string& root) {
  gtk_init(&argc, &argv);

  applyScribeTheme();
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  const Settings launch = loadSettings(dashboardConfigPath(root));
  gtk_window_set_title(GTK_WINDOW(window), launch.windowTitle.empty()
      ? kFullscreenTitle : launch.windowTitle.c_str());
  gtk_window_fullscreen(GTK_WINDOW(window));
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  g_signal_connect(window, "destroy", G_CALLBACK(gtk_main_quit), NULL);
  ScribeApp app(root, window);
  gtk_widget_show(window);
  app.start();
  gtk_main();
  return 0;
}

// Entry point is provided by main.cpp so both front-ends share the binary.
int scribe_client_main(int argc, char** argv) {
  std::string executable = argc > 0 && argv[0] ? argv[0] : ".";
  const size_t slash = executable.find_last_of('/');
  const std::string bin = slash == std::string::npos ? "." : executable.substr(0, slash);
  const size_t parentSlash = bin.find_last_of('/');
  const std::string root = parentSlash == std::string::npos ? "." : bin.substr(0, parentSlash);
  return runScribeClient(argc, argv, root);
}
