// Package api implements the TRMNL BYOS device protocol plus a small admin surface.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/pictures"
	"edisplay/internal/render"
	"edisplay/internal/ui"
)

// Publisher writes sensors back into Home Assistant. May be nil.
type Publisher interface {
	PublishState(ctx context.Context, entity, state string, attrs map[string]any) error
}

type Server struct {
	cfg  *config.Config
	reg  *device.Registry
	data render.Data
	pub  Publisher
	log  *slog.Logger
	imgs *imageStore
	push *pushStore
	fw   *firmwareStore
	last *lastStore

	picsOnce sync.Once
	pics     *pictures.Store
	picsErr  error

	dash *dashStores
	prov *dashProvider
	// provMu guards the provider pointers. The lifecycle contract is that
	// SetProviders runs during startup, BEFORE the server begins serving, so
	// reads usually see a stable value; the lock makes an accidental concurrent
	// injection safe rather than a data race, without changing the init-only
	// design.
	provMu       sync.RWMutex
	timerLimiter *rateLimiter
	// readLimiter bounds GET /dashboard load per device so a runaway poller
	// cannot monopolize the server. It is deliberately generous and separate
	// from the mutation bucket so polling never starves user mutations, and
	// mutations never consume the read budget.
	readLimiter *rateLimiter

	now   func() time.Time
	async func(func()) // runs background work; tests make it synchronous
}

func New(cfg *config.Config, reg *device.Registry, data render.Data, pub Publisher, log *slog.Logger) *Server {
	s := &Server{
		cfg: cfg, reg: reg, data: data, pub: pub, log: log,
		imgs: newImageStore(64), now: time.Now, async: func(f func()) { go f() },
		push: newPushStore(filepath.Join(cfg.DataDir, "pushed")),
		fw:   &firmwareStore{dir: filepath.Join(cfg.DataDir, "firmware")},
		last: &lastStore{m: map[string]lastFrame{}},
	}
	s.timerLimiter = newRateLimiter(60, time.Minute, s.now)
	// 600/min = 10/s per device, far above a Kindle's polling cadence while
	// still bounding a pathological client.
	s.readLimiter = newRateLimiter(600, time.Minute, s.now)
	s.initDashboard()
	return s
}

const (
	renderTimeout    = 8 * time.Second
	maxBody          = 64 << 10
	maxDashboardBody = 32 << 10
)

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })

	// TRMNL device protocol.
	mux.HandleFunc("GET /api/setup", s.setup)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("GET /api/display", s.display)
	mux.HandleFunc("GET /api/display/current", s.current)
	mux.HandleFunc("GET /api/current_screen", s.current)
	mux.HandleFunc("POST /api/log", s.logs)
	mux.HandleFunc("GET /images/{device}/{name}", s.image)
	mux.HandleFunc("GET /firmware/{board}/{file}", s.serveFirmware)

	// Interactive Scribe dashboard (opt-in; device-key + allowlist required).
	mux.HandleFunc("GET /api/dashboard", s.dashboardState)
	mux.HandleFunc("GET /api/dashboard/picture/{id}", s.devicePicture)
	mux.HandleFunc("POST /api/dashboard/timer", s.timer)
	mux.HandleFunc("POST /api/dashboard/trackers/check-in", s.trackersCheckIn)
	mux.HandleFunc("POST /api/dashboard/trackers/reset", s.trackersReset)
	mux.HandleFunc("PATCH /api/dashboard/focus-log/{id}", s.focusEdit)
	mux.HandleFunc("DELETE /api/dashboard/focus-log/{id}", s.focusDelete)
	mux.HandleFunc("GET /api/dashboard/calendar/events/{id}", s.calendarEvent)
	mux.HandleFunc("POST /api/dashboard/calendar/events", s.calendarCreate)
	mux.HandleFunc("PATCH /api/dashboard/calendar/events/{id}", s.calendarUpdate)
	mux.HandleFunc("DELETE /api/dashboard/calendar/events/{id}", s.calendarDelete)
	mux.HandleFunc("POST /api/dashboard/thermostat", s.thermostatApply)

	// Web UI (static; every call it makes is an authenticated admin call).
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ui/", http.StatusFound) })
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", ui.Handler()))

	// Admin.
	mux.HandleFunc("GET /api/devices", s.admin(s.listDevices))
	mux.HandleFunc("POST /api/devices/{id}/override", s.admin(s.setOverride))
	mux.HandleFunc("DELETE /api/devices/{id}/override", s.admin(s.clearOverride))
	mux.HandleFunc("POST /api/devices/{id}/reset", s.admin(s.resetDevice))
	mux.HandleFunc("GET /api/profiles", s.admin(s.listProfiles))
	mux.HandleFunc("GET /api/screens", s.admin(s.listScreens))
	mux.HandleFunc("GET /api/screens/{name}/layout", s.admin(s.screenLayout))
	mux.HandleFunc("POST /api/render", s.admin(s.renderYAML))
	mux.HandleFunc("POST /api/image/preview", s.admin(s.previewConversion))
	mux.HandleFunc("POST /api/devices/{id}/image", s.admin(s.pushImage))
	mux.HandleFunc("DELETE /api/devices/{id}/image", s.admin(s.clearImage))
	mux.HandleFunc("GET /api/devices/{id}/frame", s.admin(s.deviceFrame))
	mux.HandleFunc("GET /api/pictures", s.admin(s.listPictures))
	mux.HandleFunc("POST /api/pictures", s.admin(s.uploadPicture))
	mux.HandleFunc("DELETE /api/pictures/{id}", s.admin(s.deletePicture))
	mux.HandleFunc("GET /api/pictures/{id}/image", s.admin(s.adminPicture))
	mux.HandleFunc("GET /api/firmware", s.admin(s.listFirmware))
	mux.HandleFunc("POST /api/firmware/{board}/{version}", s.admin(s.uploadFirmware))
	mux.HandleFunc("DELETE /api/firmware/{board}/{version}", s.admin(s.deleteFirmware))
	mux.HandleFunc("GET /preview", s.admin(s.previewIndex))
	mux.HandleFunc("GET /preview/{file}", s.admin(s.previewImage))
	return s.accessLog(mux)
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		if r.URL.Path != "/healthz" {
			s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.code, "ms", time.Since(start).Milliseconds())
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fail answers with a plain error. It deliberately never sets reset_firmware: official
// firmware reads that as "wipe Wi-Fi credentials and API key".
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"status": status, "error": msg})
}

func (s *Server) baseURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// deviceFor authenticates by Access-Token. If both the device and the request carry a MAC they must agree.
func (s *Server) deviceFor(r *http.Request) (device.Device, bool) {
	d, ok := s.reg.ByKey(r.Header.Get("Access-Token"))
	if !ok {
		return device.Device{}, false
	}
	if d.MAC != "" {
		if mac, ok := device.NormalizeMAC(r.Header.Get("ID")); ok && mac != d.MAC {
			return device.Device{}, false
		}
	}
	return d, true
}

func parseTelemetry(r *http.Request) device.Telemetry {
	var t device.Telemetry
	h := r.Header
	if v, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Battery-Voltage")), 64); err == nil && v > 0 && v < 20 {
		t.Volts = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Percent-Charged")), 64); err == nil && v >= 0 && v <= 100 {
		t.Percent = &v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(h.Get("RSSI"))); err == nil && v < 0 && v > -200 {
		t.RSSI = &v
	}
	if fw := strings.TrimSpace(h.Get("FW-Version")); len(fw) <= 32 {
		t.FW = fw
	}
	if b := strings.TrimSpace(h.Get("Board")); boardRe.MatchString(b) {
		t.Board = b
	}
	return t
}

func errorNode(msg string) *render.Node {
	return &render.Node{Type: "text", Text: msg, Wrap: true, Bold: true, Align: "center", Pad: 4}
}

// draw renders one screen for one device and registers the result for download.
func (s *Server) draw(ctx context.Context, d device.Device, screen string) (*render.Frame, int) {
	p := s.cfg.AllProfiles[d.Profile]
	root, scrRefresh, ok := s.cfg.Layout(screen, d.Profile)
	if !ok {
		root = errorNode("Unknown screen: " + screen)
	}
	ctx, cancel := context.WithTimeout(ctx, renderTimeout)
	defer cancel()
	res := render.Render(ctx, p, root, s.data, s.now().In(s.cfg.Loc))
	for _, w := range res.Warnings {
		s.log.Warn("render", "device", d.ID, "screen", screen, "problem", w)
	}
	f, err := render.Encode(p, res.Image)
	if err != nil { // size mismatch is a programming error, but never leave a device without an image
		s.log.Error("encode", "device", d.ID, "err", err)
		f, _ = render.Encode(p, render.Render(ctx, p, errorNode("Render error"), s.data, s.now()).Image)
	}
	s.imgs.put(d.ID, f)
	refresh := d.Refresh
	if scrRefresh > 0 {
		refresh = scrRefresh
	}
	return f, refresh
}

type displayResponse struct {
	Status          int     `json:"status"`
	ImageURL        string  `json:"image_url"`
	Filename        string  `json:"filename"`
	RefreshRate     int     `json:"refresh_rate"`
	UpdateFirmware  bool    `json:"update_firmware"`
	FirmwareURL     *string `json:"firmware_url"`
	ResetFirmware   bool    `json:"reset_firmware"`
	SpecialFunction string  `json:"special_function"`
	RawURL          string  `json:"raw_url,omitempty"` // extension: packed 1-bit frame for MCU firmware
}

func (s *Server) response(r *http.Request, d device.Device, f *render.Frame, refresh, status int) displayResponse {
	base := s.baseURL(r) + "/images/" + d.ID + "/" + f.Hash
	resp := displayResponse{
		Status: status, ImageURL: base + "." + f.Ext, Filename: f.Hash,
		RefreshRate: refresh, SpecialFunction: "none",
	}
	if f.Raw != nil {
		resp.RawURL = base + ".bin"
	}
	return resp
}

// pick chooses what a device shows now: a pushed image if one is live, otherwise the next
// playlist screen. advance consumes a playlist step; Peek-style callers pass false.
func (s *Server) pick(ctx context.Context, d device.Device, now time.Time, advance bool) (f *render.Frame, refresh int, label string, ok bool) {
	if p, live := s.push.active(d.ID, now); live {
		pf, err := s.push.frameFor(p, s.cfg.AllProfiles[d.Profile])
		if err == nil {
			s.imgs.put(d.ID, pf)
			return pf, d.Refresh, "image: " + p.Name, true
		}
		s.log.Warn("pushed image unusable, using the playlist", "device", d.ID, "err", err)
	}
	var screen string
	if advance {
		screen, ok = s.reg.Next(d.ID, now)
	} else {
		screen, ok = s.reg.Peek(d.ID, now)
	}
	if !ok {
		return nil, 0, "", false
	}
	f, refresh = s.draw(ctx, d, screen)
	return f, refresh, screen, true
}

func (s *Server) display(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceFor(r)
	if !ok {
		fail(w, http.StatusNotFound, "device not found")
		return
	}
	now := s.now()
	tel := parseTelemetry(r)
	d, _ = s.reg.Touch(d.ID, tel, now)
	f, refresh, label, ok := s.pick(r.Context(), d, now, true)
	if !ok {
		fail(w, http.StatusInternalServerError, "device has an empty playlist")
		return
	}
	s.last.set(d.ID, f, label, now)
	s.publish(d, label)
	resp := s.response(r, d, f, refresh, 0)
	resp.ResetFirmware = s.reg.TakeReset(d.ID)
	// Judged on what this wake reported, never on a remembered version: no board or version, no offer.
	if img, offer := s.fw.offer(tel.Board, tel.FW); offer {
		url := s.baseURL(r) + "/firmware/" + img.Board + "/" + img.Version + ".bin"
		resp.UpdateFirmware, resp.FirmwareURL = true, &url
		s.log.Info("offering firmware update", "device", d.ID, "board", img.Board, "from", d.FW, "to", img.Version)
	}
	writeJSON(w, http.StatusOK, resp)
}

// current returns what is on show without advancing the playlist or counting as a wake.
func (s *Server) current(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceFor(r)
	if !ok {
		fail(w, http.StatusNotFound, "device not found")
		return
	}
	f, refresh, _, ok := s.pick(r.Context(), d, s.now(), false)
	if !ok {
		fail(w, http.StatusNotFound, "No screen currently being displayed")
		return
	}
	writeJSON(w, http.StatusOK, s.response(r, d, f, refresh, 200))
}

// lastFrame is the most recent frame served to a device, for the emulator.
type lastFrame struct {
	frame *render.Frame
	label string
	at    time.Time
}

type lastStore struct {
	mu sync.Mutex
	m  map[string]lastFrame
}

func (l *lastStore) set(id string, f *render.Frame, label string, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.m[id] = lastFrame{f, label, at}
}

func (l *lastStore) get(id string) (lastFrame, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.m[id]
	return v, ok
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if _, ok := device.NormalizeMAC(r.Header.Get("ID")); !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"status": 422, "error": "missing or invalid ID header (MAC address)"})
		return
	}
	d, err := s.reg.Register(r.Header.Get("ID"), strings.TrimSpace(r.Header.Get("Model")))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"status": 404, "api_key": nil, "friendly_id": nil, "image_url": nil, "filename": nil, "message": err.Error(),
		})
		return
	}
	// Never hand out a privileged interactive-device key over the public setup
	// route: such a device must be provisioned deliberately, not auto-joined.
	if s.cfg.IsInteractiveDevice(d.ID) {
		s.log.Warn("setup blocked for an interactive-allowlisted device", "device", d.ID)
		writeJSON(w, http.StatusForbidden, map[string]any{
			"status": 403, "api_key": nil, "friendly_id": nil, "image_url": nil, "filename": nil,
			"message": "this device must be provisioned explicitly",
		})
		return
	}
	s.log.Info("setup", "device", d.ID, "profile", d.Profile, "friendly_id", d.Friendly)
	p := s.cfg.AllProfiles[d.Profile]
	msg := fmt.Sprintf("edisplay ready\nID %s", d.Friendly)
	res := render.Render(r.Context(), p, errorNode(msg), s.data, s.now())
	f, err := render.Encode(p, res.Image)
	if err != nil {
		fail(w, http.StatusInternalServerError, "could not render setup screen")
		return
	}
	s.imgs.put(d.ID, f)
	resp := s.response(r, d, f, d.Refresh, 200)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": 200, "api_key": d.Key, "friendly_id": d.Friendly,
		"image_url": resp.ImageURL, "filename": "setup-" + f.Hash,
		"message": "Registered as " + d.ID,
	})
}

// logs accepts firmware diagnostics. It is lenient on purpose: firmware versions differ in payload shape.
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	id := "unknown"
	if d, ok := s.reg.ByKey(r.Header.Get("Access-Token")); ok {
		id = d.ID
	}
	msg := strings.Join(strings.Fields(string(body)), " ")
	if len(msg) > 500 {
		msg = msg[:500] + "..."
	}
	s.log.Warn("device log", "device", id, "payload", msg)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		http.NotFound(w, r)
		return
	}
	hash, ext := name[:dot], name[dot+1:]
	f, ok := s.imgs.get(r.PathValue("device"), hash)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var body []byte
	var ctype string
	switch {
	case ext == f.Ext:
		body, ctype = f.Image, f.ContentType
	case ext == "bin" && f.Raw != nil:
		body, ctype = f.Raw, "application/octet-stream"
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(body)
}

// publish mirrors device telemetry into Home Assistant as sensor.edisplay_<id>_*.
// POST /api/states replaces rather than merges, so every call sends the full attribute set.
func (s *Server) publish(d device.Device, screen string) {
	if s.pub == nil || !s.cfg.HA.PublishTelemetry {
		return
	}
	s.async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		base := "sensor.edisplay_" + strings.ReplaceAll(d.ID, "-", "_")
		name := "edisplay " + d.ID
		push := func(suffix, label, state string, attrs map[string]any) {
			attrs["friendly_name"] = name + " " + label
			if err := s.pub.PublishState(ctx, base+"_"+suffix, state, attrs); err != nil {
				s.log.Warn("publish to home assistant", "entity", base+"_"+suffix, "err", err)
			}
		}
		if d.Percent != nil {
			push("battery", "battery", strconv.FormatFloat(*d.Percent, 'f', 0, 64), map[string]any{
				"unit_of_measurement": "%", "device_class": "battery", "state_class": "measurement"})
		}
		if d.Volts != nil {
			push("battery_voltage", "battery voltage", strconv.FormatFloat(*d.Volts, 'f', 2, 64), map[string]any{
				"unit_of_measurement": "V", "device_class": "voltage", "state_class": "measurement"})
		}
		if d.RSSI != nil {
			push("rssi", "signal", strconv.Itoa(*d.RSSI), map[string]any{
				"unit_of_measurement": "dBm", "device_class": "signal_strength", "state_class": "measurement"})
		}
		push("last_seen", "last seen", d.LastSeen.UTC().Format(time.RFC3339), map[string]any{"device_class": "timestamp"})
		push("screen", "screen", screen, map[string]any{})
	})
}

// imageStore keeps the most recent frames so devices can fetch what /api/display announced.
type imageStore struct {
	mu    sync.Mutex
	max   int
	m     map[string]*render.Frame
	order []string
}

func newImageStore(max int) *imageStore { return &imageStore{max: max, m: map[string]*render.Frame{}} }

func (s *imageStore) put(device string, f *render.Frame) {
	key := device + "/" + f.Hash
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[key]; !ok {
		s.order = append(s.order, key)
		if len(s.order) > s.max {
			delete(s.m, s.order[0])
			s.order = s.order[1:]
		}
	}
	s.m[key] = f
}

func (s *imageStore) get(device, hash string) (*render.Frame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.m[device+"/"+hash]
	return f, ok
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if want := s.cfg.AdminToken; want != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if got == "" {
				got = r.URL.Query().Get("token") // for browsers opening /preview
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				fail(w, http.StatusUnauthorized, "admin token required")
				return
			}
		}
		h(w, r)
	}
}
