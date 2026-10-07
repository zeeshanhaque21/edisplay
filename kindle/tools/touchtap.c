/* On-device tap injector for verification, via the X server's XTEST extension.
 *   touchtap tap X Y     press and release button 1 at screen pixel X,Y
 * X and Y are in the portrait screen space (1860x2480). The X server routes the
 * event to whichever window is under it, exactly as a finger would.
 */
#include <X11/Xlib.h>
#include <X11/extensions/XTest.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

int main(int argc, char** argv) {
  if (argc < 4 || strcmp(argv[1], "tap") != 0) {
    fprintf(stderr, "usage: touchtap tap X Y\n");
    return 2;
  }
  Display* display = XOpenDisplay(NULL);
  if (!display) { fprintf(stderr, "no display\n"); return 1; }
  int event, error, major, minor;
  if (!XTestQueryExtension(display, &event, &error, &major, &minor)) {
    fprintf(stderr, "XTEST unavailable\n");
    return 1;
  }
  XTestFakeMotionEvent(display, -1, atoi(argv[2]), atoi(argv[3]), 0);
  XFlush(display);
  usleep(80000);
  XTestFakeButtonEvent(display, 1, True, 0);
  XFlush(display);
  usleep(120000);
  XTestFakeButtonEvent(display, 1, False, 0);
  XFlush(display);
  usleep(50000);
  XCloseDisplay(display);
  return 0;
}
