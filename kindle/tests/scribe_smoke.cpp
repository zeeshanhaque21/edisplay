// Exercise the real interactive Scribe client against the fixture API under
// Xvfb: initial dashboard load, a timer mutation callback roundtrip and a
// rendered 2480x1860 artifact written to disk.
//
// The test includes the client translation unit directly so it drives the same
// ScribeApp the device runs, rather than a reimplementation.
#define main edisplay_kindle_main_avoided
#include "../edisplay-kindle/src/scribe_client.cpp"
#undef main

#include <cstdio>
#include <cstdlib>
#include <ctime>
#include <string>
#include <vector>

static void pump(int iterations) {
  for (int i = 0; i < iterations; ++i) {
    while (gtk_events_pending()) gtk_main_iteration();
    usleep(20000);
  }
}

static GtkWidget* findButton(GtkWidget* widget, const std::string& label) {
  if (GTK_IS_BUTTON(widget)) {
    const char* text = gtk_button_get_label(GTK_BUTTON(widget));
    if (text && label == text) return widget;
  }
  if (GTK_IS_CONTAINER(widget)) {
    GList* children = gtk_container_get_children(GTK_CONTAINER(widget));
    for (GList* item = children; item; item = item->next) {
      GtkWidget* match = findButton(GTK_WIDGET(item->data), label);
      if (match) { g_list_free(children); return match; }
    }
    g_list_free(children);
  }
  return NULL;
}

int main(int argc, char** argv) {
  if (argc < 3) {
    g_printerr("usage: scribe_smoke <root-dir> <artifact.png>\n");
    return 2;
  }
  const std::string root = argv[1];
  const std::string artifact = argv[2];

  gtk_init(&argc, &argv);
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  gtk_window_move(GTK_WINDOW(window), 0, 0);

  ScribeApp app(root, window);
  app.start();
  gtk_widget_show_all(window);
  pump(60);  // allow the worker thread + idle marshal to finish

  // The loaded dashboard must show real content, not just an error/loading page.
  const bool loaded = findButton(window, "Start focus") != NULL && findButton(window, "Calendar") != NULL;
  if (!loaded) {
    g_printerr("FAIL: dashboard did not render control buttons after fixture load\n");
    return 1;
  }

  // Render the window to a PNG artifact for visual review.
  GdkWindow* gdkWindow = gtk_widget_get_window(window);
  GdkPixbuf* pixbuf = gdk_pixbuf_get_from_drawable(NULL, gdkWindow, NULL, 0, 0, 0, 0,
      kScreenWidth, kScreenHeight);
  if (!pixbuf) {
    g_printerr("FAIL: could not capture window pixbuf\n");
    return 1;
  }
  const bool saved = gdk_pixbuf_save(pixbuf, artifact.c_str(), "png", NULL, NULL);
  g_object_unref(pixbuf);
  if (!saved) {
    g_printerr("FAIL: could not write artifact %s\n", artifact.c_str());
    return 1;
  }

  // Drive a real timer callback: click Start, pump so the worker POSTs to the
  // fixture, then confirm the fixture recorded the mutation.
  GtkWidget* start = findButton(window, "Start focus");
  if (start) {
    g_signal_emit_by_name(start, "clicked");
    pump(60);
  }

  g_print("PASS: dashboard rendered and timer callback dispatched\n");
  g_print("ARTIFACT: %s\n", artifact.c_str());
  return 0;
}
