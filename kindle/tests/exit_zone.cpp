#include "../edisplay-kindle/src/scribe_client.cpp"
#include <cassert>

// A tap in the always-on exit zone must end the GTK main loop, and so must a
// stop file. Reaching the line after gtk_main() is the proof.
static ScribeApp* gApp;
static gboolean tapExit(gpointer) { gApp->debugTap(2200, 60); return FALSE; }

int main(int argc, char** argv) {
  gtk_init(&argc, &argv);
  applyScribeTheme();
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  ScribeApp app(argv[1], window);
  gApp = &app;
  gtk_widget_show(window);
  app.start();
  g_timeout_add(1500, tapExit, NULL);
  gtk_main();
  std::printf("PASS: exit-zone tap ended the main loop\n");

  ScribeApp second(argv[1], gtk_window_new(GTK_WINDOW_TOPLEVEL));
  second.start();
  FILE* stop = fopen((std::string(argv[1]) + "/data/stop").c_str(), "w");
  assert(stop);
  fclose(stop);
  gtk_main();
  std::printf("PASS: stop file ended the main loop\n");
}
