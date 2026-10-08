// Lifetime regression: exit the app while an action is in flight against a
// deliberately slow server, then verify (under ASan) that no worker or GLib
// source touches the destroyed app.
//
// This is the regression for BLOCKING-C2 (stack-use-after-scope at
// ScribeApp::actionThread when the stack ScribeApp was destroyed mid-request).
// The original detached + shared-slot design produced an ASan report here; the
// repaired owned-worker design must exit clean.
//
// Built and run by run_scribe_smoke.sh step 6. It includes the real client
// translation unit so it exercises the shipped code, not a reimplementation.
#define main edisplay_kindle_main_avoided
#include "../edisplay-kindle/src/scribe_client.cpp"
#undef main

#include <cstdio>
#include <cstdlib>
#include <ctime>
#include <string>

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
  if (argc < 2) {
    g_printerr("usage: lifetime_probe <root-dir>\n");
    return 2;
  }
  const std::string root = argv[1];

  gtk_init(&argc, &argv);
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);

  {
    ScribeApp app(root, window);
    app.start();
    gtk_widget_show_all(window);
    pump(40);  // let the initial dashboard load complete

    // The logical page lives in the offscreen tree (the toplevel holds only the
    // presenter image), so the button is located through the app's overlay.
    GtkWidget* start = findButton(app.debugOverlay(), "Start focus");
    if (!start) start = findButton(app.debugOverlay(), "Start");
    if (!start) start = findButton(app.debugOverlay(), "Pause");  // slow server reports a running timer
    if (!start) {
      g_printerr("PROBE: dashboard not loaded; cannot exercise the action path\n");
      return 1;
    }
    g_print("PROBE: clicked Start against the slow server\n");
    g_signal_emit_by_name(start, "clicked");
    pump(4);  // the worker is now inside curl's 4s delay
    g_print("PROBE: exiting app scope with the request still in flight\n");
  }  // ~ScribeApp must cancel and join the worker here, with no app deref after.

  // Give any stray callback a chance to fire against freed memory. ASan would
  // report it here; a clean run reaches the final line.
  pump(20);
  g_print("PROBE: survived wait after app destruction (no ASan report)\n");
  return 0;
}
