// palette_spike.cpp - falsifiable minimal GTK2 spike for the raw-palette defect.
// Real topology: toplevel -> GtkFixed -> child vbox with label/button/entry,
// plus a hidden "keyboard" panel toggled like the app. We capture the RAW
// toplevel at defined points and log native RGB distinct counts + off-palette
// samples at each boundary, so we can name WHERE off-palette colors reappear.
// Constraints (restated literals, not imported from the app):
//   palette = multiples of 17 in 0..255 (16 levels)
//   raw capture = gdk_pixbuf_get_from_drawable, NO snapping, NO colorspace conv
//   colorspace conversion (colorspace=Gray) is BANNED for the gate.
#include <gtk/gtk.h>
#include <cstdio>
#include <set>
#include <map>
#include <string>

static const int W = 1240, H = 930;

struct Stats { int distinct=0; int off=0; int colorT=0; long total=0; };
static Stats rawStats(GdkPixbuf* p) {
  Stats s; std::set<int> seen; seen.clear();
  const int ch=gdk_pixbuf_get_n_channels(p), rs=gdk_pixbuf_get_rowstride(p);
  const int w=gdk_pixbuf_get_width(p), h=gdk_pixbuf_get_height(p);
  guchar* px=gdk_pixbuf_get_pixels(p);
  for (int y=0;y<h;y++){ guchar* row=px+y*rs;
    for(int x=0;x<w;x++){ guchar* q=row+x*ch;
      int r=q[0],g=q[1],b=q[2]; s.total++;
      if(r!=g||g!=b) s.colorT++;
      if(r%17||g%17||b%17) s.off++;   // off-palette in native RGB
      seen.insert((r<<16)|(g<<8)|b);
    } }
  s.distinct=seen.size(); return s;
}
static GdkPixbuf* rawShot(GtkWidget* w){
  GdkWindow* gw=gtk_widget_get_window(w); if(!gw) return NULL;
  gint ww=0,hh=0,dd=0; gdk_window_get_geometry(gw,NULL,NULL,&ww,&hh,&dd);
  return gdk_pixbuf_get_from_drawable(NULL,gw,NULL,0,0,0,0,ww,hh);
}
static void pump(int n){ for(int i=0;i<n;i++){ while(gtk_events_pending()) gtk_main_iteration(); g_usleep(80000);} }
static void logStats(const char* tag, GtkWidget* w){
  pump(4);
  GdkPixbuf* p=rawShot(w);
  if(!p){ printf("SPIKE %s: NO CAPTURE\n",tag); return; }
  Stats s=rawStats(p);
  printf("SPIKE %s: distinct=%d offpalette=%d colorpix=%ld total=%ld\n",tag,s.distinct,s.off,s.colorT,s.total);
  g_object_unref(p);
}
static void on_click(GtkButton*, gpointer d){ int* f=(int*)d; *f=1; }
int main(int argc,char** argv){
  gtk_init(&argc,&argv);
  gtk_rc_parse_string("style \"plain\" { bg[NORMAL]=\"#FFFFFF\" fg[NORMAL]=\"#000000\" } class \"GtkWidget\" style \"plain\"");
  GtkWidget* win=gtk_window_new(GTK_WINDOW_TOPLEVEL);
  gtk_window_set_default_size(GTK_WINDOW(win),W,H);
  GdkColor white; white.red=white.green=white.blue=0xFFFF; white.pixel=0;
  gtk_widget_modify_bg(win,GTK_STATE_NORMAL,&white);
  GtkWidget* fixed=gtk_fixed_new(); gtk_container_add(GTK_CONTAINER(win),fixed);
  GtkWidget* page=gtk_vbox_new(FALSE,6);
  gtk_fixed_put(GTK_FIXED(fixed),page,0,0);
  GtkWidget* lbl=gtk_label_new(NULL);
  gtk_label_set_markup(GTK_LABEL(lbl),"<span size='40000' weight='bold'>Deep work 21:00 22:45</span>");
  gtk_box_pack_start(GTK_BOX(page),lbl,FALSE,FALSE,0);
  GtkWidget* entry=gtk_entry_new();
  gtk_entry_set_text(GTK_ENTRY(entry),"hiA");     // AA text in entry
  gtk_box_pack_start(GTK_BOX(page),entry,FALSE,FALSE,0);
  static int clicked=0;
  GtkWidget* btn=gtk_button_new_with_label("Done");
  g_signal_connect(btn,"clicked",G_CALLBACK(on_click),&clicked);
  gtk_box_pack_start(GTK_BOX(page),btn,FALSE,FALSE,0);
  // hidden keyboard panel: own child in the SAME GtkFixed (app topology).
  GtkWidget* kb=gtk_vbox_new(TRUE,2);
  gtk_widget_set_size_request(kb,W,300);
  gtk_fixed_put(GTK_FIXED(fixed),kb,0,H-300);
  for(int i=0;i<3;i++){
    GtkWidget* r=gtk_hbox_new(TRUE,2);
    for(int j=0;j<8;j++){
      char b[4]; snprintf(b,4,"%d",(i*8+j)%10);
      gtk_box_pack_start(GTK_BOX(r),gtk_button_new_with_label(b),TRUE,TRUE,0);
    }
    gtk_box_pack_start(GTK_BOX(kb),r,TRUE,TRUE,0);
  }
  gtk_widget_hide(kb);
  gtk_widget_show_all(win);
  gtk_widget_hide(kb);   // hide AFTER show_all, like a dismissed keyboard
  gtk_widget_show(win);
  logStats("A_raw_initial",win);
  // App-equivalent in-place quantize: read window, snap drawable, write back.
  {
    GdkWindow* gw=gtk_widget_get_window(win);
    gint ww=0,hh=0,dd=0; gdk_window_get_geometry(gw,NULL,NULL,&ww,&hh,&dd);
    GdkPixbuf* pb=gdk_pixbuf_get_from_drawable(NULL,gw,NULL,0,0,0,0,ww,hh);
    if(pb){ int ch=gdk_pixbuf_get_n_channels(pb),rs=gdk_pixbuf_get_rowstride(pb);
      guchar* px=gdk_pixbuf_get_pixels(pb);
      for(int y=0;y<hh;y++){guchar* row=px+y*rs; for(int x=0;x<ww;x++){guchar* q=row+x*ch;
        int l=(q[0]*30+q[1]*59+q[2]*11)/100; int lv=((l+8)/17)*17; if(lv>255)lv=255;
        q[0]=q[1]=q[2]=(guchar)lv;}}
      gdk_draw_pixbuf(gw,NULL,pb,0,0,0,0,ww,hh,GDK_RGB_DITHER_NONE,0,0);
      gdk_flush(); g_object_unref(pb);}    
  }
  logStats("C_raw_after_inplace_quantize",win);
  pump(6);
  logStats("D_raw_after_quantize_pump6",win);
  // show the whole overlay subtree like the app's show_all(overlay) does:
  gtk_widget_show_all(fixed);   // this re-shows the hidden kb
  gtk_widget_hide(kb);          // app then hides again via reassertVisibility
  logStats("B_after_showall_rehide",win);
  printf("SPIKE clicked=%d kbvisible=%d\n",clicked,gtk_widget_get_visible(kb));
  return 0;
}
