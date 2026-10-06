package api

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"edisplay/internal/device"
	"edisplay/internal/render"
)

type displayInfo struct {
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Levels int    `json:"levels"`
	Rotate int    `json:"rotate"`
	Format string `json:"format"`
	Raw    bool   `json:"raw"`
}

func displayOf(p render.Profile) displayInfo {
	return displayInfo{p.Name, p.Width, p.Height, p.Levels, p.Rotate, p.Format, p.Raw}
}

type frameInfo struct {
	Hash   string    `json:"hash"`
	Screen string    `json:"screen"`
	At     time.Time `json:"at"`
}

// deviceInfo is a device plus everything an emulator needs to draw it.
type deviceInfo struct {
	device.Device
	Display        displayInfo `json:"display"`
	Frame          *frameInfo  `json:"frame,omitempty"`
	Pushed         *pushInfo   `json:"pushed,omitempty"`
	FirmwareLatest string      `json:"firmware_latest,omitempty"`
}

func (s *Server) listDevices(w http.ResponseWriter, _ *http.Request) {
	now := s.now()
	out := []deviceInfo{}
	for _, d := range s.reg.List() {
		di := deviceInfo{Device: d, Display: displayOf(s.cfg.AllProfiles[d.Profile])}
		if lf, ok := s.last.get(d.ID); ok {
			di.Frame = &frameInfo{lf.frame.Hash, lf.label, lf.at}
		}
		if p, ok := s.push.active(d.ID, now); ok {
			di.Pushed = p.info()
		}
		if img, ok := s.fw.latest(d.Board); ok {
			di.FirmwareLatest = img.Version
		}
		out = append(out, di)
	}
	writeJSON(w, http.StatusOK, out)
}

// deviceFrame returns a PNG of what a device shows. By default that is the last frame it was served.
// With ?fresh=1 it renders what the device would be given if it woke now, without advancing anything.
func (s *Server) deviceFrame(w http.ResponseWriter, r *http.Request) {
	d, ok := s.reg.Get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	var f *render.Frame
	var label string
	var at time.Time
	if r.URL.Query().Get("fresh") == "1" {
		var ok bool
		if f, _, label, ok = s.pick(r.Context(), d, s.now(), false); !ok {
			fail(w, http.StatusNotFound, "device has no playlist")
			return
		}
		at = s.now()
	} else {
		lf, ok := s.last.get(d.ID)
		if !ok {
			fail(w, http.StatusNotFound, "this device has not fetched a frame since the server started; try ?fresh=1")
			return
		}
		f, label, at = lf.frame, lf.label, lf.at
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Hash", f.Hash)
	w.Header().Set("X-Frame-Screen", label)
	w.Header().Set("X-Frame-At", at.UTC().Format(time.RFC3339))
	_, _ = w.Write(f.Preview)
}

func (s *Server) listProfiles(w http.ResponseWriter, _ *http.Request) {
	names := make([]string, 0, len(s.cfg.AllProfiles))
	for n := range s.cfg.AllProfiles {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]displayInfo, 0, len(names))
	for _, n := range names {
		out = append(out, displayOf(s.cfg.AllProfiles[n]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listScreens(w http.ResponseWriter, _ *http.Request) {
	type screenInfo struct {
		Name     string   `json:"name"`
		Refresh  int      `json:"refresh,omitempty"`
		Variants []string `json:"variants"`
	}
	out := []screenInfo{}
	for n, sc := range s.cfg.Screens {
		si := screenInfo{Name: n, Refresh: sc.Refresh, Variants: []string{}}
		for v := range sc.Variants {
			si.Variants = append(si.Variants, v)
		}
		sort.Strings(si.Variants)
		out = append(out, si)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, out)
}

// screenLayout returns a screen's layout as YAML, the starting point for the live editor.
func (s *Server) screenLayout(w http.ResponseWriter, r *http.Request) {
	pn := r.URL.Query().Get("profile")
	if pn == "" {
		pn = s.cfg.DefaultProfile
	}
	root, _, ok := s.cfg.Layout(r.PathValue("name"), pn)
	if !ok {
		fail(w, http.StatusNotFound, "unknown screen")
		return
	}
	b, err := yaml.Marshal(root)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	_, _ = w.Write(b)
}

// renderYAML renders a layout posted as YAML (or JSON) with live data, so a UI can edit a screen
// and see the exact panel output. Nothing is saved.
func (s *Server) renderYAML(w http.ResponseWriter, r *http.Request) {
	pn := r.URL.Query().Get("profile")
	if pn == "" {
		pn = s.cfg.DefaultProfile
	}
	p, ok := s.cfg.AllProfiles[pn]
	if !ok {
		fail(w, http.StatusBadRequest, "unknown profile "+pn)
		return
	}
	var root render.Node
	dec := yaml.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.KnownFields(true)
	if err := dec.Decode(&root); err != nil {
		fail(w, http.StatusBadRequest, "layout: "+err.Error())
		return
	}
	if err := root.Validate("root"); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), renderTimeout)
	defer cancel()
	res := render.Render(ctx, p, &root, s.data, s.now().In(s.cfg.Loc))
	f, err := render.Encode(p, res.Image)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(res.Warnings) > 0 {
		w.Header().Set("X-Render-Warnings", strings.Join(res.Warnings, "; "))
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(f.Preview)
}

func (s *Server) setOverride(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Screen  string `json:"screen"`
		Seconds int    `json:"seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "body must be JSON like {\"screen\":\"alert\",\"seconds\":600}")
		return
	}
	if _, ok := s.cfg.Screens[in.Screen]; !ok {
		fail(w, http.StatusBadRequest, "unknown screen "+in.Screen)
		return
	}
	if in.Seconds == 0 {
		in.Seconds = 600
	}
	if in.Seconds < 1 || in.Seconds > 86400 {
		fail(w, http.StatusBadRequest, "seconds must be 1..86400")
		return
	}
	if !s.reg.SetOverride(r.PathValue("id"), in.Screen, time.Duration(in.Seconds)*time.Second, s.now()) {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": 200, "screen": in.Screen, "seconds": in.Seconds})
}

func (s *Server) clearOverride(w http.ResponseWriter, r *http.Request) {
	if !s.reg.ClearOverride(r.PathValue("id")) {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": 200})
}

// resetDevice makes the device wipe its Wi-Fi credentials and key on its next wake.
func (s *Server) resetDevice(w http.ResponseWriter, r *http.Request) {
	if !s.reg.SetReset(r.PathValue("id")) {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": 200, "message": "device will reset on its next wake"})
}

func (s *Server) previewIndex(w http.ResponseWriter, r *http.Request) {
	tokenQ := ""
	if t := r.URL.Query().Get("token"); t != "" {
		tokenQ = "&token=" + url.QueryEscape(t)
	}
	screens := make([]string, 0, len(s.cfg.Screens))
	for n := range s.cfg.Screens {
		screens = append(screens, n)
	}
	sort.Strings(screens)
	profiles := make([]string, 0, len(s.cfg.AllProfiles))
	for n := range s.cfg.AllProfiles {
		profiles = append(profiles, n)
	}
	sort.Strings(profiles)

	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset=utf-8><meta http-equiv=refresh content=30><title>edisplay preview</title>
<style>body{font:14px system-ui;margin:24px;background:#eee}h2{margin:24px 0 8px}
.row{display:flex;flex-wrap:wrap;gap:24px}figure{margin:0}figcaption{margin-top:4px;color:#555}
img{image-rendering:pixelated;border:1px solid #999;background:#fff}</style><h1>edisplay preview</h1>
<p>What each panel would receive, after quantization. Refreshes every 30 seconds.</p>`)
	for _, sc := range screens {
		fmt.Fprintf(&b, "<h2>%s</h2><div class=row>", html.EscapeString(sc))
		for _, pn := range profiles {
			p := s.cfg.AllProfiles[pn]
			scale := max(1, min(3, 600/p.Width))
			fmt.Fprintf(&b, `<figure><img src="/preview/%s.png?profile=%s%s" width=%d><figcaption>%s %dx%d, %d levels</figcaption></figure>`,
				url.PathEscape(sc), url.QueryEscape(pn), tokenQ, p.Width*scale, html.EscapeString(pn), p.Width, p.Height, p.Levels)
		}
		b.WriteString("</div>")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) previewImage(w http.ResponseWriter, r *http.Request) {
	screen := strings.TrimSuffix(r.PathValue("file"), ".png")
	pn := r.URL.Query().Get("profile")
	if pn == "" {
		pn = s.cfg.DefaultProfile
	}
	p, ok := s.cfg.AllProfiles[pn]
	if !ok {
		fail(w, http.StatusBadRequest, "unknown profile "+pn)
		return
	}
	root, _, ok := s.cfg.Layout(screen, pn)
	if !ok {
		fail(w, http.StatusNotFound, "unknown screen "+screen)
		return
	}
	res := render.Render(r.Context(), p, root, s.data, s.now().In(s.cfg.Loc))
	p.Format = "png" // always viewable in a browser, whatever the panel's wire format
	f, err := render.Encode(p, res.Image)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(res.Warnings) > 0 {
		w.Header().Set("X-Render-Warnings", strings.Join(res.Warnings, "; "))
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(f.Image)
}
