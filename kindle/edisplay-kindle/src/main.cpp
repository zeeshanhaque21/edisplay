#include <gtk/gtk.h>
#include <cJSON.h>

#include <algorithm>
#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <map>
#include <string>
#include <vector>
#include <iterator>
#include <cmath>
#include <dirent.h>

#include <sys/stat.h>
#include <unistd.h>

namespace {

const int kScreenWidth = 1860;
const int kScreenHeight = 2480;
const int kToolbarHeight = 120;

std::string trim(const std::string& value) {
  const std::string whitespace = " \t\r\n";
  const size_t first = value.find_first_not_of(whitespace);
  if (first == std::string::npos) return "";
  const size_t last = value.find_last_not_of(whitespace);
  return value.substr(first, last - first + 1);
}

bool hasPrefix(const std::string& value, const std::string& prefix) {
  return value.compare(0, prefix.size(), prefix) == 0;
}

bool safeToken(const std::string& value) {
  if (value.empty() || value.size() > 128 || value == "." || value == "..") return false;
  for (size_t i = 0; i < value.size(); ++i) {
    const char c = value[i];
    if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
          (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-')) {
      return false;
    }
  }
  return true;
}

bool fileExists(const std::string& path) {
  return access(path.c_str(), F_OK) == 0;
}

bool makeDirectory(const std::string& path) {
  if (mkdir(path.c_str(), 0755) == 0 || errno == EEXIST) return true;
  return false;
}

std::string readFile(const std::string& path) {
  std::ifstream file(path.c_str(), std::ios::in | std::ios::binary);
  if (!file) return "";
  return std::string((std::istreambuf_iterator<char>(file)), std::istreambuf_iterator<char>());
}

bool writeFile(const std::string& path, const std::string& value) {
  const std::string temporary = path + ".tmp";
  std::ofstream file(temporary.c_str(), std::ios::out | std::ios::trunc);
  if (!file) return false;
  file << value;
  file.close();
  if (!file) return false;
  chmod(temporary.c_str(), 0600); // USB storage may be FAT, so permissions are best effort.
  return rename(temporary.c_str(), path.c_str()) == 0;
}

std::string jsonString(const std::string& json, const std::string& key) {
  cJSON* object = cJSON_Parse(json.c_str());
  cJSON* item = object ? cJSON_GetObjectItem(object, key.c_str()) : NULL;
  const std::string result = item && (item->type & 0xff) == cJSON_String && item->valuestring ? item->valuestring : "";
  cJSON_Delete(object);
  return result;
}

int jsonInt(const std::string& json, const std::string& key, int fallback) {
  cJSON* object = cJSON_Parse(json.c_str());
  cJSON* item = object ? cJSON_GetObjectItem(object, key.c_str()) : NULL;
  const double number = item && (item->type & 0xff) == cJSON_Number ? item->valuedouble : -1;
  const int result = std::isfinite(number) && number >= 0 && number <= 86400 && number == std::floor(number) ? static_cast<int>(number) : fallback;
  cJSON_Delete(object);
  return result;
}

bool safeField(const std::string& value) {
  return !value.empty() && value.size() <= 1024 && value.find_first_of("\r\n") == std::string::npos;
}

bool httpUrl(const std::string& value) {
  return safeField(value) && (hasPrefix(value, "http://") || hasPrefix(value, "https://")) &&
         value.find_first_of(" \t") == std::string::npos;
}

bool run(const std::vector<std::string>& arguments, std::string* output, std::string* error) {
  std::vector<gchar*> argv;
  for (size_t i = 0; i < arguments.size(); ++i) {
    argv.push_back(const_cast<gchar*>(arguments[i].c_str()));
  }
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

struct Settings {
  std::string baseUrl;
  std::string deviceId;
  std::string apiKey;
};

Settings loadSettings(const std::string& path) {
  Settings settings;
  settings.baseUrl = "http://192.168.1.10:8080/api";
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
        if (key == "api_key") settings.apiKey = value;
      }
    }
    if (lineEnd == std::string::npos) break;
    lineStart = lineEnd + 1;
  }
  return settings;
}

class App {
 public:
  App(const std::string& root, GtkWidget* window)
      : root_(root), window_(window), settingsPath_(root + "/config.ini"), dataPath_(root + "/data"),
        settings_(loadSettings(settingsPath_)), rootBox_(NULL), image_(NULL), status_(NULL),
        baseEntry_(NULL), deviceEntry_(NULL), keyEntry_(NULL), current_(0) {
    makeDirectory(dataPath_);
  }

  void start() {
    if (settings_.deviceId.empty() || settings_.apiKey.empty()) {
      showSettings("Enter server settings, then tap Save.");
      return;
    }
    showDashboard("Loading...");
    refresh();
  }

  void refresh() {
    if (!validSettings()) {
      showSettings("API URL must start with http:// or https://.");
      return;
    }

    const std::string responsePath = dataPath_ + "/response.json";
    std::vector<std::string> request;
    request.push_back("curl");
    request.push_back("--fail");
    request.push_back("--silent");
    request.push_back("--show-error");
    request.push_back("--location");
    request.push_back("--connect-timeout");
    request.push_back("10");
    request.push_back("--max-time");
    request.push_back("60");
    request.push_back("-H");
    request.push_back("ID: " + settings_.deviceId);
    request.push_back("-H");
    request.push_back("Access-Token: " + settings_.apiKey);
    request.push_back("-H");
    request.push_back("Accept: application/json");
    request.push_back("-o");
    request.push_back(responsePath);
    request.push_back(joinUrl("display"));

    std::string error;
    if (!run(request, NULL, &error)) {
      showDashboard(error.empty() ? "Refresh failed." : trim(error));
      return;
    }

    const std::string response = readFile(responsePath);
    const int status = jsonInt(response, "status", -1);
    if (status != 0 && status != 200) {
      const std::string message = jsonString(response, "error");
      showDashboard(message.empty() ? "Server rejected request." : message);
      return;
    }

    const std::string filename = jsonString(response, "filename");
    const std::string imageUrl = jsonString(response, "image_url");
    // The server's filename is the frame hash and carries no extension, so do
    // not require a dot. safeToken already bounds and constrains the charset,
    // and the local cache path appends its own .png suffix.
    if (!safeToken(filename) || filename == "." || filename == ".." ||
        imageUrl.empty() || !(hasPrefix(imageUrl, "http://") || hasPrefix(imageUrl, "https://"))) {
      showDashboard("Server response missing image.");
      return;
    }
    if (current_ < frames_.size() && frames_[current_].filename == filename) {
      showFrame();
      return;
    }

    const std::string imagePath = dataPath_ + "/frame-" + filename + ".png";
    if (!fileExists(imagePath)) {
      std::vector<std::string> imageRequest;
      imageRequest.push_back("curl");
      imageRequest.push_back("--fail");
      imageRequest.push_back("--silent");
      imageRequest.push_back("--show-error");
      imageRequest.push_back("--location");
      imageRequest.push_back("--connect-timeout");
      imageRequest.push_back("10");
      imageRequest.push_back("--max-time");
      imageRequest.push_back("60");
      imageRequest.push_back("-H");
      imageRequest.push_back("Accept: image/png");
      imageRequest.push_back("-o");
      imageRequest.push_back(imagePath + ".tmp");
      imageRequest.push_back(imageUrl);
      if (!run(imageRequest, NULL, &error) || rename((imagePath + ".tmp").c_str(), imagePath.c_str()) != 0) {
        showDashboard(error.empty() ? "Image download failed." : trim(error));
        return;
      }
    }

    if (current_ + 1 < frames_.size()) frames_.resize(current_ + 1);
    frames_.push_back(Frame{filename, imagePath});
    current_ = frames_.size() - 1;
    if (frames_.size() > 10) {
      frames_.erase(frames_.begin());
      --current_;
    }
    showFrame();
  }

  void previous() {
    if (current_ == 0 || frames_.empty()) return;
    --current_;
    showFrame();
  }

  void showSettings(const std::string& message) {
    clearRoot();
    GtkWidget* page = gtk_vbox_new(FALSE, 24);
    gtk_container_set_border_width(GTK_CONTAINER(page), 48);
    addButton(page, "Home", &App::home);
    addLabel(page, "edisplay Kindle settings", TRUE);
    if (!message.empty()) addLabel(page, message, FALSE);
    baseEntry_ = addEntry(page, "API URL", settings_.baseUrl);
    deviceEntry_ = addEntry(page, "Device ID", settings_.deviceId);
    keyEntry_ = addEntry(page, "API key", settings_.apiKey);
    gtk_entry_set_visibility(GTK_ENTRY(keyEntry_), FALSE);
    addButton(page, "Save and refresh", &App::save);
    gtk_box_pack_start(GTK_BOX(rootBox_), page, TRUE, TRUE, 0);
    gtk_widget_show_all(rootBox_);
  }

 private:
  struct Frame {
    std::string filename;
    std::string path;
  };

  std::string root_;
  GtkWidget* window_;
  std::string settingsPath_;
  std::string dataPath_;
  Settings settings_;
  GtkWidget* rootBox_;
  GtkWidget* image_;
  GtkWidget* status_;
  GtkWidget* baseEntry_;
  GtkWidget* deviceEntry_;
  GtkWidget* keyEntry_;
  std::vector<Frame> frames_;
  size_t current_;

  bool validSettings() const {
    return (hasPrefix(settings_.baseUrl, "http://") || hasPrefix(settings_.baseUrl, "https://")) &&
           !settings_.deviceId.empty() && !settings_.apiKey.empty();
  }

  std::string joinUrl(const std::string& endpoint) const {
    std::string base = settings_.baseUrl;
    while (!base.empty() && base[base.size() - 1] == '/') base.erase(base.size() - 1);
    return base + "/" + endpoint;
  }

  void clearRoot() {
    if (rootBox_) {
      GList* children = gtk_container_get_children(GTK_CONTAINER(rootBox_));
      for (GList* item = children; item; item = item->next) gtk_widget_destroy(GTK_WIDGET(item->data));
      g_list_free(children);
      return;
    }
    rootBox_ = gtk_vbox_new(FALSE, 0);
    gtk_container_add(GTK_CONTAINER(window_), rootBox_);
  }

  void showDashboard(const std::string& message) {
    clearRoot();
    GtkWidget* toolbar = gtk_hbox_new(FALSE, 16);
    gtk_container_set_border_width(GTK_CONTAINER(toolbar), 16);
    addButton(toolbar, "Refresh", &App::refresh);
    addButton(toolbar, "Back", &App::previous);
    addButton(toolbar, "Next", &App::refresh);
    addButton(toolbar, "Settings", &App::settings);
    status_ = gtk_label_new(message.c_str());
    gtk_misc_set_alignment(GTK_MISC(status_), 0.0, 0.5);
    gtk_box_pack_end(GTK_BOX(toolbar), status_, TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(rootBox_), toolbar, FALSE, FALSE, 0);
    gtk_widget_show_all(rootBox_);
  }

  void showFrame() {
    if (frames_.empty()) return;
    GError* error = NULL;
    GdkPixbuf* source = gdk_pixbuf_new_from_file(frames_[current_].path.c_str(), &error);
    if (!source) {
      showDashboard(error && error->message ? error->message : "Image decode failed.");
      if (error) g_error_free(error);
      return;
    }
    const int height = kScreenHeight - kToolbarHeight;
    GdkPixbuf* scaled = gdk_pixbuf_scale_simple(source, kScreenWidth, height, GDK_INTERP_BILINEAR);
    g_object_unref(source);
    clearRoot();
    GtkWidget* toolbar = gtk_hbox_new(FALSE, 16);
    gtk_container_set_border_width(GTK_CONTAINER(toolbar), 16);
    addButton(toolbar, "Refresh", &App::refresh);
    addButton(toolbar, "Back", &App::previous);
    addButton(toolbar, "Next", &App::refresh);
    addButton(toolbar, "Settings", &App::settings);
    status_ = gtk_label_new(frames_[current_].filename.c_str());
    gtk_misc_set_alignment(GTK_MISC(status_), 0.0, 0.5);
    gtk_box_pack_end(GTK_BOX(toolbar), status_, TRUE, TRUE, 0);
    image_ = gtk_image_new_from_pixbuf(scaled);
    g_object_unref(scaled);
    gtk_box_pack_start(GTK_BOX(rootBox_), toolbar, FALSE, FALSE, 0);
    gtk_box_pack_start(GTK_BOX(rootBox_), image_, TRUE, TRUE, 0);
    gtk_widget_show_all(rootBox_);
  }

  GtkWidget* addLabel(GtkWidget* box, const std::string& text, bool heading) {
    GtkWidget* label = gtk_label_new(text.c_str());
    gtk_misc_set_alignment(GTK_MISC(label), 0.0, 0.5);
    if (heading) gtk_widget_modify_font(label, pango_font_description_from_string("Sans Bold 34"));
    gtk_box_pack_start(GTK_BOX(box), label, FALSE, FALSE, 0);
    return label;
  }

  GtkWidget* addEntry(GtkWidget* box, const std::string& label, const std::string& value) {
    GtkWidget* row = gtk_hbox_new(FALSE, 16);
    addLabel(row, label, FALSE);
    GtkWidget* entry = gtk_entry_new();
    gtk_entry_set_text(GTK_ENTRY(entry), value.c_str());
    gtk_box_pack_start(GTK_BOX(row), entry, TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(box), row, FALSE, FALSE, 0);
    return entry;
  }

  struct Callback {
    App* app;
    void (App::*method)();
  };

  void addButton(GtkWidget* box, const std::string& text, void (App::*callback)()) {
    GtkWidget* button = gtk_button_new_with_label(text.c_str());
    g_signal_connect_data(button, "clicked", G_CALLBACK(callbackShim), new Callback{this, callback},
                          callbackDestroy, static_cast<GConnectFlags>(0));
    gtk_box_pack_start(GTK_BOX(box), button, FALSE, FALSE, 0);
  }

  static void callbackShim(GtkWidget*, gpointer data) {
    Callback* callback = static_cast<Callback*>(data);
    (callback->app->*(callback->method))();
  }

  static void callbackDestroy(gpointer data, GClosure*) {
    delete static_cast<Callback*>(data);
  }

  void save() {
    settings_.baseUrl = trim(gtk_entry_get_text(GTK_ENTRY(baseEntry_)));
    settings_.deviceId = trim(gtk_entry_get_text(GTK_ENTRY(deviceEntry_)));
    settings_.apiKey = trim(gtk_entry_get_text(GTK_ENTRY(keyEntry_)));
    const std::string contents = "base_url=" + settings_.baseUrl + "\ndevice_id=" + settings_.deviceId + "\napi_key=" + settings_.apiKey + "\n";
    if (!writeFile(settingsPath_, contents)) {
      showSettings("Cannot save settings.");
      return;
    }
    refresh();
  }

  void home() { showDashboard("Ready."); }
  void settings() { showSettings(""); }

};

}  // namespace

// Defined in scribe_client.cpp. Returns 0 when the interactive front-end ran.
int scribe_client_main(int argc, char** argv);

int main(int argc, char** argv) {
  // Opt-in dispatch: `--dashboard`/`--interactive` on the command line, or
  // `interactive=1` in config.ini, selects the native Calendar + Pomodoro
  // dashboard from scribe_client.cpp; otherwise the image client runs exactly
  // as before. The dashboard reads config.dashboard.ini when present so it
  // never rewrites the image client's config.ini.
  std::string executablePath = argc > 0 && argv[0] ? argv[0] : ".";
  size_t slashPos = executablePath.find_last_of('/');
  std::string binDir = slashPos == std::string::npos ? "." : executablePath.substr(0, slashPos);
  size_t parentSlashPos = binDir.find_last_of('/');
  std::string rootDir = parentSlashPos == std::string::npos ? "." : binDir.substr(0, parentSlashPos);

  bool interactive = false;
  for (int i = 1; i < argc; ++i) {
    if (std::string(argv[i]) == "--interactive" || std::string(argv[i]) == "--dashboard") interactive = true;
  }
  if (!interactive) {
    std::ifstream configStream((rootDir + "/config.ini").c_str());
    std::string line;
    while (std::getline(configStream, line)) {
      const size_t comment = line.find('#');
      if (comment != std::string::npos) line = line.substr(0, comment);
      const size_t equals = line.find('=');
      if (equals == std::string::npos) continue;
      std::string key = line.substr(0, equals);
      std::string value = line.substr(equals + 1);
      size_t begin = key.find_first_not_of(" \t\r\n");
      size_t end = key.find_last_not_of(" \t\r\n");
      key = begin == std::string::npos ? "" : key.substr(begin, end - begin + 1);
      begin = value.find_first_not_of(" \t\r\n");
      end = value.find_last_not_of(" \t\r\n");
      value = begin == std::string::npos ? "" : value.substr(begin, end - begin + 1);
      if (key == "interactive" && (value == "1" || value == "true" || value == "yes")) interactive = true;
    }
  }
  if (interactive) return scribe_client_main(argc, argv);

  gtk_init(&argc, &argv);
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_title(GTK_WINDOW(window), "L:A_N:application_ID:org.edisplay.kindle-PC:T");
  gtk_window_fullscreen(GTK_WINDOW(window));
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  g_signal_connect(window, "destroy", G_CALLBACK(gtk_main_quit), NULL);

  std::string executable = argv[0] ? argv[0] : ".";
  const size_t slash = executable.find_last_of('/');
  const std::string bin = slash == std::string::npos ? "." : executable.substr(0, slash);
  const size_t parentSlash = bin.find_last_of('/');
  const std::string root = parentSlash == std::string::npos ? "." : bin.substr(0, parentSlash);

  App app(root, window);
  app.start();
  gtk_widget_show(window);
  gtk_main();
  return 0;
}
