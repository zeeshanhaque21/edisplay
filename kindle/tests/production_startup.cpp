#include "../edisplay-kindle/src/scribe_client.cpp"
#include <cassert>

// Match production startup. A test must not show children on the app's behalf.
int main(int argc, char** argv) {
  gtk_init(&argc, &argv);
  applyScribeTheme();
  GtkWidget* window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(window), kScreenWidth, kScreenHeight);
  ScribeApp app(argv[1], window);
  gtk_widget_show(window);
  assert(gtk_widget_get_visible(gtk_bin_get_child(GTK_BIN(window))) && "production presenter is hidden");
  app.start();
  for (int i = 0; i < 30; ++i) {
    while (gtk_events_pending()) gtk_main_iteration();
    usleep(20000);
  }
  GdkPixbuf* frame = gdk_pixbuf_get_from_drawable(NULL, gtk_widget_get_window(window), NULL,
      0, 0, 0, 0, kScreenWidth, kScreenHeight);
  assert(frame);
  const int stride = gdk_pixbuf_get_rowstride(frame);
  const int channels = gdk_pixbuf_get_n_channels(frame);
  const guchar* pixels = gdk_pixbuf_get_pixels(frame);
  int dark = 0;
  for (int y = 0; y < kScreenHeight; ++y)
    for (int x = 0; x < kScreenWidth; ++x)
      if (pixels[y * stride + x * channels] < 128) ++dark;
  g_object_unref(frame);
  assert(dark > 1000 && "production startup rendered a blank screen");
  std::printf("PASS: production startup shows real settings pixels (%d dark pixels)\n", dark);
}
