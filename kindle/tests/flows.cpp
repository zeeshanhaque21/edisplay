// Functional flows through the presenter's real tap routing. Each step asserts
// the UI reaction; run_flows.sh then asserts what reached the fixture server.
#include "../edisplay-kindle/src/scribe_client.cpp"
#include <cstdio>
#include <ctime>
#include <string>
#include <vector>

static int failures = 0;
#define CHECK(cond, msg)                                   \
  do {                                                     \
    if (!(cond)) { g_printerr("FAIL: %s\n", msg); ++failures; } \
    else g_print("PASS: %s\n", msg);                       \
  } while (0)

static void pump(int rounds) {
  for (int i = 0; i < rounds; ++i) {
    while (gtk_events_pending()) gtk_main_iteration();
    usleep(20000);
  }
}

static bool hasLabelText(GtkWidget* w, const std::string& text) {
  if (!gtk_widget_get_visible(w) || !gtk_widget_get_mapped(w)) return false;
  if (GTK_IS_LABEL(w) && text == gtk_label_get_text(GTK_LABEL(w))) return true;
  if (GTK_IS_CONTAINER(w)) {
    GList* kids = gtk_container_get_children(GTK_CONTAINER(w));
    for (GList* it = kids; it; it = it->next) {
      if (hasLabelText(GTK_WIDGET(it->data), text)) { g_list_free(kids); return true; }
    }
    g_list_free(kids);
  }
  return false;
}

// A mapped image whose pixbuf is exactly the picture box.
static bool hasPictureBox(GtkWidget* w) {
  if (!gtk_widget_get_visible(w) || !gtk_widget_get_mapped(w)) return false;
  if (GTK_IS_IMAGE(w)) {
    GdkPixbuf* pb = gtk_image_get_pixbuf(GTK_IMAGE(w));
    if (pb && gdk_pixbuf_get_width(pb) == kPictureW && gdk_pixbuf_get_height(pb) == kPictureH) return true;
  }
  if (GTK_IS_CONTAINER(w)) {
    GList* kids = gtk_container_get_children(GTK_CONTAINER(w));
    for (GList* it = kids; it; it = it->next) {
      if (hasPictureBox(GTK_WIDGET(it->data))) { g_list_free(kids); return true; }
    }
    g_list_free(kids);
  }
  return false;
}

static bool live(GtkWidget* w) { return gtk_widget_get_visible(w) && gtk_widget_get_mapped(w); }

static GtkWidget* findButton(GtkWidget* w, const std::string& label) {
  if (!live(w)) return NULL;
  if (GTK_IS_BUTTON(w)) {
    const char* t = gtk_button_get_label(GTK_BUTTON(w));
    if (t && label == t) return w;
  }
  if (GTK_IS_CONTAINER(w)) {
    GList* c = gtk_container_get_children(GTK_CONTAINER(w));
    for (GList* it = c; it; it = it->next) {
      GtkWidget* m = findButton(GTK_WIDGET(it->data), label);
      if (m) { g_list_free(c); return m; }
    }
    g_list_free(c);
  }
  return NULL;
}

static void collectEntries(GtkWidget* w, std::vector<GtkWidget*>* out) {
  if (!live(w)) return;
  if (GTK_IS_ENTRY(w) && !GTK_IS_SPIN_BUTTON(w)) out->push_back(w);
  if (GTK_IS_CONTAINER(w)) {
    GList* c = gtk_container_get_children(GTK_CONTAINER(w));
    for (GList* it = c; it; it = it->next) collectEntries(GTK_WIDGET(it->data), out);
    g_list_free(c);
  }
}

static std::vector<GtkWidget*> entries(ScribeApp& app) {
  std::vector<GtkWidget*> out;
  collectEntries(app.debugOverlay(), &out);
  return out;
}

// A drag destination on any widget makes GDK write XDND onto the offscreen
// toplevel, which kills the app on a real X server (BadWindow on the Scribe).
static void checkNoDragDest(ScribeApp& app, const char* where) {
  std::string msg = std::string("no drag destinations on ") + where;
  CHECK(!hasDragDest(app.debugOverlay()), msg.c_str());
}

static void tapWidget(ScribeApp& app, GtkWidget* w) {
  int x = 0, y = 0;
  gtk_widget_translate_coordinates(w, app.debugOverlay(), 0, 0, &x, &y);
  GtkAllocation a;
  gtk_widget_get_allocation(w, &a);
  app.debugTap(x + a.width / 2, y + a.height / 2);
  pump(60);
}

static bool tapLabel(ScribeApp& app, const std::string& label) {
  GtkWidget* b = findButton(app.debugOverlay(), label);
  if (!b) { g_printerr("MISSING button '%s'\n", label.c_str()); return false; }
  int x = 0, y = 0;
  gtk_widget_translate_coordinates(b, app.debugOverlay(), 0, 0, &x, &y);
  GtkAllocation a;
  gtk_widget_get_allocation(b, &a);
  app.debugTap(x + a.width / 2, y + a.height / 2);
  pump(60);
  return true;
}

static void tapAt(ScribeApp& app, int x, int y) {
  app.debugTap(x, y);
  pump(60);
}

static std::string today() {
  time_t now = time(NULL);
  struct tm local;
  localtime_r(&now, &local);
  char buffer[16];
  strftime(buffer, sizeof(buffer), "%Y-%m-%d", &local);
  return buffer;
}

static void checkTimestamps() {
  time_t zulu = 0, fractional = 0, plus = 0, plain = 0;
  CHECK(parseRfc3339("2026-10-07T05:20:30Z", &zulu), "parse a Z timestamp");
  CHECK(parseRfc3339("2026-10-06T22:20:30.821052553-07:00", &fractional), "parse the server's fractional timestamp");
  CHECK(fractional == zulu, "fractional seconds do not shift the instant");
  CHECK(parseRfc3339("2026-10-06T22:20:30-07:00", &plain) && plain == zulu, "parse an offset without fractions");
  CHECK(parseRfc3339("2026-10-07T10:50:30+05:30", &plus) && plus == zulu, "parse a half-hour positive offset");
}

int main(int argc, char** argv) {
  if (argc < 2) return 2;
  checkTimestamps();
  gtk_init(&argc, &argv);
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  gtk_window_move(GTK_WINDOW(window), 0, 0);
  ScribeApp app(argv[1], window);
  app.start();
  gtk_widget_show_all(window);
  pump(60);

  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "dashboard shows Start focus");
  const int standupY = layoutMinute(14 * 60 + 42) - 8 + kCardHeight / 2;

  // 1. Pick a recent name, commit, see it sent.
  CHECK(tapLabel(app, "Name / recent"), "name dialog opens");
  CHECK(app.debugKeyboardVisible(), "the keyboard is up as soon as the name dialog opens");
  CHECK(tapLabel(app, "w"), "type a key over the selected default name");
  {
    std::vector<GtkWidget*> f = entries(app);
    CHECK(!f.empty() && std::string(gtk_entry_get_text(GTK_ENTRY(f[0]))) == "w", "typing replaced the selected name");
  }
  CHECK(tapLabel(app, "Backspace"), "backspace");
  CHECK(tapLabel(app, "Done"), "Done tucks the keyboard away");
  CHECK(!app.debugKeyboardVisible(), "keyboard hidden after Done");
  {
    std::vector<GtkWidget*> f = entries(app);
    if (!f.empty()) tapWidget(app, f[0]);  // the name field already has focus: no focus-in event
    CHECK(app.debugKeyboardVisible(), "tapping the name field brings the keyboard back");
  }
  CHECK(tapLabel(app, "+ 5"), "focus + 5 minutes");
  checkNoDragDest(app, "the name dialog");
  CHECK(findButton(app.debugOverlay(), "Writing") != NULL, "recent names are listed");
  CHECK(tapLabel(app, "Writing"), "tap a recent name");
  std::vector<GtkWidget*> fields = entries(app);
  CHECK(!fields.empty() && std::string(gtk_entry_get_text(GTK_ENTRY(fields[0]))) == "Writing",
        "recent name fills the session field");
  CHECK(tapLabel(app, "OK"), "commit the session dialog");
  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "dialog closed back to the dashboard");

  // 1b. A finished session offers clear next steps instead of a dead end.
  CHECK(tapLabel(app, "Name / recent"), "name dialog opens again");
  {
    std::vector<GtkWidget*> f = entries(app);
    if (!f.empty()) gtk_entry_set_text(GTK_ENTRY(f[0]), "Quick");
  }
  CHECK(tapLabel(app, "OK"), "commit the Quick name");
  CHECK(tapLabel(app, "Start focus"), "start the session");
  CHECK(findButton(app.debugOverlay(), "Start break") != NULL, "a finished focus offers Start break");
  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "a finished focus offers Start focus");
  CHECK(tapLabel(app, "Start break"), "start the break");
  CHECK(std::atol(readFile(std::string(argv[1]) + "/data/timer-deadline").c_str()) > static_cast<long>(time(NULL)),
        "a running timer publishes its deadline for the sleep manager");
  CHECK(findButton(app.debugOverlay(), "Pause") != NULL && findButton(app.debugOverlay(), "Stop") != NULL,
        "a running break can be paused or stopped");
  CHECK(tapLabel(app, "Stop"), "stop the break");
  CHECK(std::atol(readFile(std::string(argv[1]) + "/data/timer-deadline").c_str()) == 0,
        "stopping clears the published deadline");
  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "stopping returns to a ready timer");

  // 1c. A running session takes over the left half with a timer panel, and shows in
  // the timeline once the panel is hidden.
  CHECK(tapLabel(app, "Name / recent"), "name dialog opens for a real session");
  {
    std::vector<GtkWidget*> f = entries(app);
    if (!f.empty()) gtk_entry_set_text(GTK_ENTRY(f[0]), "Deep work");
  }
  CHECK(tapLabel(app, "OK"), "commit the Deep work name");
  CHECK(!hasLabelText(app.debugOverlay(), "FOCUS SESSION"), "no timer panel before a session starts");
  CHECK(tapLabel(app, "Start focus"), "start the focus session");
  CHECK(hasLabelText(app.debugOverlay(), "FOCUS SESSION") && hasLabelText(app.debugOverlay(), "min left"),
        "the timer panel appears as soon as the session starts");
  CHECK(!hasLabelText(app.debugOverlay(), "FOCUS LOG"), "the panel replaces the Focus Log");
  CHECK(findButton(app.debugOverlay(), "Hide") != NULL && findButton(app.debugOverlay(), "Pause") != NULL, "the panel has its controls");
  {
    // The sleep manager's handshake: data/quiet turns seconds into minutes, and a
    // request in data/redraw is redrawn, consumed and answered in data/redraw-done.
    const std::string data = std::string(argv[1]) + "/data";
    CHECK(!hasLabelText(app.debugOverlay(), "25 min"), "awake: the header counts in seconds");
    writeFile(data + "/quiet", "1\n");
    writeFile(data + "/redraw", "redraw\n");
    pump(40);
    CHECK(hasLabelText(app.debugOverlay(), "25 min"), "quiet mode: the header shows minutes only");
    CHECK(fileExists(data + "/redraw-done") && !fileExists(data + "/redraw"), "a redraw request is consumed and answered");
    unlink((data + "/redraw-done").c_str());
    unlink((data + "/quiet").c_str());
    writeFile(data + "/redraw", "sync\n");
    pump(60);
    CHECK(fileExists(data + "/redraw-done"), "a sync request refetches and then answers");
    unlink((data + "/redraw-done").c_str());
    CHECK(!hasLabelText(app.debugOverlay(), "25 min"), "awake again: seconds return");
  }
  {
    // Low power mode runs the dashboard instead of the Kindle UI, so it says where Exit goes.
    const std::string data = std::string(argv[1]) + "/data";
    CHECK(hasLabelText(app.debugOverlay(), "Exit to reading"), "normal mode: Exit to reading");
    setenv("EDISPLAY_LOWPOWER", "1", 1);
    writeFile(data + "/redraw", "redraw\n");
    pump(40);
    CHECK(hasLabelText(app.debugOverlay(), "Exit to Kindle") && !hasLabelText(app.debugOverlay(), "Exit to reading"),
          "low power mode: Exit to Kindle");
    unsetenv("EDISPLAY_LOWPOWER");
    writeFile(data + "/redraw", "redraw\n");
    pump(40);
    unlink((data + "/redraw-done").c_str());
    CHECK(hasLabelText(app.debugOverlay(), "Exit to reading"), "back to normal mode: Exit to reading");
  }
  CHECK(tapLabel(app, "Hide"), "hide the panel");
  CHECK(!hasLabelText(app.debugOverlay(), "FOCUS SESSION") && hasLabelText(app.debugOverlay(), "FOCUS LOG"), "hiding brings the Focus Log back");
  CHECK(hasLabelText(app.debugOverlay(), "In progress"), "the running session is a slice in the timeline");
  {
    // Tapping that slice brings the panel back (skipped when the clock puts the slice off the 6 AM-11 PM rail).
    time_t t = time(NULL);
    struct tm lt;
    localtime_r(&t, &lt);
    const int nowMinute = lt.tm_hour * 60 + lt.tm_min;
    if (nowMinute > 6 * 60 + 5 && nowMinute < 22 * 60 + 30) {
      tapAt(app, kFocusX + 300, layoutMinute(nowMinute) - 8 + kCardHeight / 2);
      CHECK(hasLabelText(app.debugOverlay(), "FOCUS SESSION"), "tapping the running slice brings the panel back");
    } else {
      g_print("SKIP: tapping the running slice (outside the 6 AM - 10:30 PM rail)\n");
    }
  }
  CHECK(tapLabel(app, "Stop"), "stop the session");
  CHECK(!hasLabelText(app.debugOverlay(), "FOCUS SESSION") && !hasLabelText(app.debugOverlay(), "In progress"),
        "stopping clears the panel and the running slice");

  // 1d. Past its plan the timer counts up instead of stopping.
  CHECK(tapLabel(app, "Name / recent"), "name dialog opens for an overtime session");
  {
    std::vector<GtkWidget*> f = entries(app);
    if (!f.empty()) gtk_entry_set_text(GTK_ENTRY(f[0]), "Over time");
  }
  CHECK(tapLabel(app, "OK"), "commit the Over time name");
  CHECK(tapLabel(app, "Start focus"), "start a session that is already past its plan");
  CHECK(hasLabelText(app.debugOverlay(), "+5") && hasLabelText(app.debugOverlay(), "min over"), "the panel counts overtime up");
  CHECK(hasLabelText(app.debugOverlay(), "Overtime"), "the header says it is overtime");
  CHECK(findButton(app.debugOverlay(), "Stop") != NULL, "an overtime session is stopped by hand");
  CHECK(tapLabel(app, "Stop"), "stop the overtime session");

  // 2. Create an event.
  CHECK(tapLabel(app, "+ Event"), "+ Event opens the editor");
  CHECK(app.debugKeyboardVisible(), "the keyboard is up for a new event's title");
  fields = entries(app);
  checkNoDragDest(app, "the event editor");
  CHECK(fields.size() == 5, "editor has five fields");
  if (fields.size() == 5) {
    gtk_entry_set_text(GTK_ENTRY(fields[0]), "Flow test");
    gtk_entry_set_text(GTK_ENTRY(fields[1]), today().c_str());
    gtk_entry_set_text(GTK_ENTRY(fields[2]), "10:00");
    gtk_entry_set_text(GTK_ENTRY(fields[3]), "11:00");
    gtk_entry_set_text(GTK_ENTRY(fields[4]), "made by the flow test");
  }
  CHECK(tapLabel(app, "Save"), "save the new event");
  CHECK(findButton(app.debugOverlay(), "+ Event") != NULL, "saving returns to the dashboard");

  // 3. Open an event, cancel a delete, then edit it.
  tapAt(app, 1900, standupY);
  CHECK(findButton(app.debugOverlay(), "Delete") != NULL, "tapping a calendar card opens its detail page");
  CHECK(tapLabel(app, "Delete"), "Delete asks for confirmation");
  CHECK(findButton(app.debugOverlay(), "Yes") != NULL, "confirmation offers Yes");
  CHECK(tapLabel(app, "No"), "No cancels the delete");
  CHECK(findButton(app.debugOverlay(), "Edit") != NULL, "still on the detail page after No");
  CHECK(tapLabel(app, "Edit"), "Edit opens the editor");
  fields = entries(app);
  CHECK(!fields.empty() && std::string(gtk_entry_get_text(GTK_ENTRY(fields[0]))) == "Standup", "editor is prefilled");
  if (!fields.empty()) gtk_entry_set_text(GTK_ENTRY(fields[0]), "Standup renamed");
  CHECK(tapLabel(app, "Save"), "save the edit");

  // 4. Delete for real.
  tapAt(app, 1900, standupY);
  CHECK(tapLabel(app, "Delete"), "Delete again");
  CHECK(tapLabel(app, "Yes"), "confirm the delete");

  // 5. Thermostat.
  tapAt(app, 2200, 1805);
  checkNoDragDest(app, "the thermostat page");
  CHECK(findButton(app.debugOverlay(), "Apply") != NULL, "NEST opens the thermostat page");
  CHECK(tapLabel(app, "+ 1"), "+ 1 raises the target");
  fields = entries(app);
  CHECK(!fields.empty() && std::string(gtk_entry_get_text(GTK_ENTRY(fields[0]))) == "71", "target entry shows 71");
  CHECK(tapLabel(app, "Apply"), "apply the thermostat target");

  // 5b. Switch the thermostat off: no target is shown or invented.
  tapAt(app, 2200, 1805);
  CHECK(findButton(app.debugOverlay(), "Off") != NULL && findButton(app.debugOverlay(), "Heat") != NULL &&
            findButton(app.debugOverlay(), "Auto") != NULL, "thermostat page offers the reported modes");
  CHECK(tapLabel(app, "Off"), "switch the thermostat off");
  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "mode change returns to the dashboard");
  tapAt(app, 2200, 1805);
  CHECK(findButton(app.debugOverlay(), "+ 1") == NULL && findButton(app.debugOverlay(), "Apply") == NULL,
        "an off thermostat shows no target controls");
  CHECK(tapLabel(app, "Back"), "leave the thermostat page");

  // 5c. Trackers count days and the picture box shows today's picture.
  CHECK(hasLabelText(app.debugOverlay(), "Day 2"), "trackers show day 2");
  CHECK(hasPictureBox(app.debugOverlay()), "the picture box shows the uploaded picture");
  CHECK(fileExists(std::string(argv[1]) + "/data/picture-0123456789abcdef.png"), "the picture is cached under its id");
  tapAt(app, 900, 450);  // Alpha
  CHECK(findButton(app.debugOverlay(), "Reset") != NULL && hasLabelText(app.debugOverlay(), "Alpha is on day 2. Resetting makes today day 1."),
        "tapping a tracker asks before resetting");
  CHECK(tapLabel(app, "Cancel"), "Cancel keeps the counter");
  CHECK(hasLabelText(app.debugOverlay(), "Day 2"), "still day 2 after Cancel");
  tapAt(app, 900, 450);
  CHECK(tapLabel(app, "Reset"), "confirm the reset");
  CHECK(hasLabelText(app.debugOverlay(), "Day 1"), "Alpha is back to day 1");

  // 5d. The evening check-in appears when due, can wait, and files each answer.
  CHECK(findButton(app.debugOverlay(), "On track") == NULL, "no check-in before it is due");
  if (argc > 2) {
    const std::string cmd = std::string("curl -s -X POST http://127.0.0.1:") + argv[2] + "/__due > /dev/null";
    if (system(cmd.c_str()) != 0) g_printerr("could not mark the check-in due\n");
  }
  app.debugRefresh();
  pump(120);
  CHECK(findButton(app.debugOverlay(), "On track") != NULL && findButton(app.debugOverlay(), "Slipped") != NULL,
        "the check-in appears once it is due");
  CHECK(!hasLabelText(app.debugOverlay(), "Alpha  -  day 1"), "an already-reset tracker is not asked again");
  CHECK(tapLabel(app, "Later"), "Later closes the check-in");
  app.debugRefresh();
  pump(120);
  CHECK(findButton(app.debugOverlay(), "On track") == NULL, "a postponed check-in does not nag");
  app.debugEndSnooze();
  app.debugRefresh();
  pump(120);
  CHECK(findButton(app.debugOverlay(), "Slipped") != NULL, "it returns after the wait");
  CHECK(tapLabel(app, "Slipped"), "Bravo slipped");
  CHECK(findButton(app.debugOverlay(), "On track") != NULL, "the next tracker is asked");
  CHECK(tapLabel(app, "On track"), "Charlie on track");
  CHECK(findButton(app.debugOverlay(), "On track") == NULL && !app.debugModalPresent(), "all answered: back to the dashboard");

  // 6. Settings save persists to disk.
  tapAt(app, 1280, 1805);
  fields = entries(app);
  checkNoDragDest(app, "the settings page");
  CHECK(fields.size() == 3, "settings has three fields");
  if (fields.size() == 3) gtk_entry_set_text(GTK_ENTRY(fields[1]), "scribe-test");
  CHECK(tapLabel(app, "Save"), "save settings");
  const std::string saved = readFile(std::string(argv[1]) + "/config.ini");
  CHECK(saved.find("device_id=scribe-test") != std::string::npos, "settings were written to config.ini");
  CHECK(saved.find("proxy=socks5h://127.0.0.1:") != std::string::npos, "saving settings keeps the proxy setting");
  CHECK(findButton(app.debugOverlay(), "Start focus") != NULL, "settings returns to the dashboard");

  // 7. Calendar switches.
  CHECK(hasLabelText(app.debugOverlay(), "Partner dinner"), "events of every calendar show by default");
  tapAt(app, 1280, 1805);
  CHECK(tapLabel(app, "Calendars"), "settings has a Calendars page");
  CHECK(findButton(app.debugOverlay(), "Hide Primary") != NULL && findButton(app.debugOverlay(), "Hide Partner") != NULL,
        "every calendar gets a switch");
  CHECK(tapLabel(app, "Hide Partner"), "hide Partner");
  CHECK(findButton(app.debugOverlay(), "Show Partner") != NULL, "the switch flips");
  {
    const std::string cfg = readFile(std::string(argv[1]) + "/config.ini");
    CHECK(cfg.find("hidden_calendars=partner") != std::string::npos, "the choice is saved on the Scribe");
    CHECK(cfg.find("sleep_after_seconds=60") != std::string::npos && cfg.find("wake_at=20:00") != std::string::npos,
          "config lines the app does not manage survive a save");
  }
  CHECK(tapLabel(app, "Back"), "back to settings");
  CHECK(tapLabel(app, "Back"), "back to the dashboard");
  pump(150);
  CHECK(!hasLabelText(app.debugOverlay(), "Partner dinner"), "a hidden calendar's events are not shown");
  CHECK(hasLabelText(app.debugOverlay(), "Late review"), "the other calendar's events still are");
  tapAt(app, 1280, 1805);
  CHECK(tapLabel(app, "Calendars"), "reopen Calendars");
  CHECK(tapLabel(app, "Show Partner"), "show Partner again");
  CHECK(readFile(std::string(argv[1]) + "/config.ini").find("hidden_calendars") == std::string::npos,
        "showing it again clears the setting");
  CHECK(tapLabel(app, "Back"), "back to settings after showing");
  CHECK(tapLabel(app, "Back"), "back to the dashboard after showing");
  pump(150);
  CHECK(hasLabelText(app.debugOverlay(), "Partner dinner"), "its events return");

  // 8. A new event goes to the calendar you pick.
  CHECK(tapLabel(app, "+ Event"), "+ Event opens the editor again");
  CHECK(hasLabelText(app.debugOverlay(), "New event"), "+ Event opens a blank editor even after an event was opened before");
  CHECK(hasLabelText(app.debugOverlay(), "Primary"), "a new event defaults to the first visible calendar");
  tapAt(app, 900, 818);
  CHECK(hasLabelText(app.debugOverlay(), "Partner"), "tapping the calendar row cycles to the next calendar");
  fields = entries(app);
  if (!fields.empty()) gtk_entry_set_text(GTK_ENTRY(fields[0]), "");
  CHECK(tapLabel(app, "Save"), "try to save without a title");
  CHECK(hasLabelText(app.debugOverlay(), "Title and date are required."), "an editor page shows its own validation message");
  fields = entries(app);
  if (fields.size() == 5) {
    gtk_entry_set_text(GTK_ENTRY(fields[0]), "Partner pick");
    gtk_entry_set_text(GTK_ENTRY(fields[1]), today().c_str());
    gtk_entry_set_text(GTK_ENTRY(fields[2]), "12:00");
    gtk_entry_set_text(GTK_ENTRY(fields[3]), "12:30");
  }
  CHECK(tapLabel(app, "Save"), "save the event on Partner's calendar");

  // 9. A finished focus slice opens an editor: rename, retime, delete.
  const int deepY = layoutMinute(21 * 60) - 8 + kCardHeight / 2;
  const int reviewY = layoutMinute(22 * 60 + 45) - 8 + kCardHeight / 2;
  pump(120);
  tapAt(app, kFocusX + 300, deepY);
  CHECK(hasLabelText(app.debugOverlay(), "Edit session"), "tapping a focus slice opens its editor");
  fields = entries(app);
  CHECK(!fields.empty() && std::string(gtk_entry_get_text(GTK_ENTRY(fields[0]))) == "Deep work",
        "the editor is prefilled with the slice name");
  CHECK(hasLabelText(app.debugOverlay(), "21:00") && hasLabelText(app.debugOverlay(), "22:45"), "start and end are shown");
  CHECK(tapLabel(app, "End + 5"), "extend the end by five minutes");
  CHECK(hasLabelText(app.debugOverlay(), "22:50"), "the end label follows");
  CHECK(tapLabel(app, "Save"), "save the longer slice");
  pump(150);
  CHECK(hasLabelText(app.debugOverlay(), "Overlaps Review, 22:45 - 23:15"), "an overlapping edit is refused with the reason");
  CHECK(hasLabelText(app.debugOverlay(), "Edit session"), "the editor stays open after a refusal");
  CHECK(tapLabel(app, "End - 5"), "back to 22:45");
  fields = entries(app);
  if (!fields.empty()) gtk_entry_set_text(GTK_ENTRY(fields[0]), "Deep work 2");
  CHECK(tapLabel(app, "Save"), "save the rename");
  pump(150);
  CHECK(hasLabelText(app.debugOverlay(), "Deep work 2"), "the renamed slice shows in the timeline");
  tapAt(app, kFocusX + 300, reviewY);
  CHECK(hasLabelText(app.debugOverlay(), "Edit session"), "the second slice opens too");
  CHECK(tapLabel(app, "Delete"), "Delete asks first");
  CHECK(findButton(app.debugOverlay(), "Yes") != NULL && findButton(app.debugOverlay(), "No") != NULL, "confirmation offers Yes and No");
  CHECK(tapLabel(app, "No"), "No keeps the slice");
  CHECK(hasLabelText(app.debugOverlay(), "Edit session"), "still in the editor after No");
  CHECK(tapLabel(app, "Delete"), "Delete again");
  CHECK(tapLabel(app, "Yes"), "confirm the delete");
  pump(150);
  CHECK(!hasLabelText(app.debugOverlay(), "Review"), "a deleted slice is gone from the timeline");

  g_print("FLOWS DONE failures=%d\n", failures);
  return failures ? 1 : 0;
}
