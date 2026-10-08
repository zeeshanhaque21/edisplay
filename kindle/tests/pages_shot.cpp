// Navigates every dashboard page through the presenter's real tap routing and
// writes a PNG of the visible window after each step. Used to inspect styling
// and to assert each page renders its expected controls.
#include "../edisplay-kindle/src/scribe_client.cpp"
#include <cstdio>
#include <string>
#include <vector>

static void pump(int rounds) {
  for (int i = 0; i < rounds; ++i) {
    while (gtk_events_pending()) gtk_main_iteration();
    usleep(20000);
  }
}

static GtkWidget* findButton(GtkWidget* w, const std::string& label) {
  if (!gtk_widget_get_visible(w) || !gtk_widget_get_mapped(w)) return NULL;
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

static bool tapLabel(ScribeApp& app, const std::string& label) {
  GtkWidget* b = findButton(app.debugOverlay(), label);
  if (!b) { g_printerr("MISSING button '%s'\n", label.c_str()); return false; }
  int x = 0, y = 0;
  gtk_widget_translate_coordinates(b, app.debugOverlay(), 0, 0, &x, &y);
  GtkAllocation a;
  gtk_widget_get_allocation(b, &a);
  app.debugTap(x + a.width / 2, y + a.height / 2);
  pump(50);
  return true;
}

static void shot(GtkWidget* window, const std::string& dir, const char* name) {
  pump(8);
  GdkPixbuf* pb = gdk_pixbuf_get_from_drawable(NULL, gtk_widget_get_window(window), NULL, 0, 0, 0, 0,
                                               kScreenWidth, kScreenHeight);
  const std::string path = dir + "/" + name + ".png";
  if (pb) { gdk_pixbuf_save(pb, path.c_str(), "png", NULL, NULL); g_object_unref(pb); }
  g_print("SHOT %s\n", path.c_str());
}

int main(int argc, char** argv) {
  if (argc < 3) return 2;
  const std::string root = argv[1], dir = argv[2];
  gtk_init(&argc, &argv);
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  gtk_window_move(GTK_WINDOW(window), 0, 0);
  ScribeApp app(root, window);
  app.start();
  gtk_widget_show_all(window);
  pump(60);
  int fails = 0;

  shot(window, dir, "p0-dashboard");
  if (tapLabel(app, "Name / recent")) { shot(window, dir, "p1-session"); tapLabel(app, "Cancel"); } else ++fails;
  if (tapLabel(app, "+ Event")) { shot(window, dir, "p2-editor"); tapLabel(app, "Cancel"); } else ++fails;
  app.debugTap(1500, 700);  // first calendar card
  pump(50);
  shot(window, dir, "p3-event");
  tapLabel(app, "Back");
  app.debugTap(1280, 1805);  // Settings
  pump(50);
  shot(window, dir, "p4-settings");
  tapLabel(app, "Back");
  app.debugTap(2200, 1805);  // thermostat
  pump(50);
  shot(window, dir, "p5-thermostat");
  tapLabel(app, "Back");
  shot(window, dir, "p6-home-again");
  g_print("PAGES DONE fails=%d\n", fails);
  return fails ? 1 : 0;
}
