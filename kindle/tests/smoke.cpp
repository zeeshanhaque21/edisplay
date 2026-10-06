// Exercise the actual GTK app's request, download and display path under Xvfb.
#define main edisplay_main
#include "../edisplay-kindle/src/main.cpp"
#undef main

int main(int argc, char** argv) {
  gtk_init(&argc, &argv);
  if (argc != 2) return 2;
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  App app(argv[1], window);
  app.start();
  gtk_widget_show_all(window);
  while (gtk_events_pending()) gtk_main_iteration();
  // A successful load adds the dashboard image, not just an error toolbar.
  GList* root = gtk_container_get_children(GTK_CONTAINER(window));
  GList* children = gtk_container_get_children(GTK_CONTAINER(root->data));
  const bool displayed = g_list_length(children) == 2 && GTK_IS_IMAGE(g_list_last(children)->data);
  if (!displayed) {
    g_printerr("FAIL: real /api/display response did not produce a dashboard image\n");
    return 1;
  }
  g_list_free(children);
  g_list_free(root);
  g_print("PASS: /api/display -> PNG -> GTK image\n");
  return 0;
}
