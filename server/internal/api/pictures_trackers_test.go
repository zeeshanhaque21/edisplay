package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
	"edisplay/internal/render"
)

const picTrackerYAML = `
homeassistant: {demo: true}
data_dir: %s
admin_token: admin-secret-token
interactive:
  enabled: true
  devices: [scribe]
  timezone: America/Los_Angeles
  tracker_check_ins: true
  tracker_prompt_time: "20:00"
  trackers:
    - {id: alpha, name: Alpha, initial_days: 2}
    - {id: bravo, name: Bravo, initial_days: 2}
    - {id: charlie, name: Charlie, initial_days: 2}
devices:
  - id: scribe
    mac: "AA:BB:CC:DD:EE:10"
    api_key: scribe-key-123456
    profile: scribe
    playlist: [home]
screens:
  home: {root: {type: text, text: hi}}
`

func setupPicTracker(t *testing.T, clk *fakeClock) *ienv {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte(fmt.Sprintf(picTrackerYAML, dir)))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := device.Open(filepath.Join(dir, "state.json"), cfg.Devices, device.Options{
		DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist, DefaultRefresh: cfg.DefaultRefresh,
		ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatal(err)
	}
	a := New(cfg, reg, hass.Demo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.async = func(f func()) { f() }
	a.now = clk.now
	a.dash.clock = clk.now
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return &ienv{srv: srv, api: a, dataDir: dir}
}

func jpegBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.RGBA{uint8(x / 3), uint8(y / 2), 120, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// call performs a request with arbitrary headers and returns status and body.
func (e *ienv) call(t *testing.T, method, path string, hdr map[string]string, ctype string, body []byte) (int, []byte) {
	t.Helper()
	r, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func multipartFile(name string, data []byte) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

var (
	admin   = map[string]string{"Authorization": "Bearer admin-secret-token"}
	device1 = map[string]string{"Access-Token": "scribe-key-123456"}
)

func TestPictureUploadListServeAndRemove(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)}
	e := setupPicTracker(t, clk)

	// Nothing uploaded: the dashboard says so honestly.
	_, b := e.call(t, "GET", "/api/dashboard", device1, "", nil)
	var d map[string]any
	_ = json.Unmarshal(b, &d)
	if pic := d["picture"].(map[string]any); pic["status"] != "unavailable" {
		t.Fatalf("empty collection: %v", pic)
	}

	// The admin API needs the admin token.
	ct, body := multipartFile("beach.jpg", jpegBytes())
	if code, _ := e.call(t, "POST", "/api/pictures", nil, ct, body); code != http.StatusUnauthorized {
		t.Fatalf("upload without token = %d, want 401", code)
	}
	if code, _ := e.call(t, "POST", "/api/pictures", device1, ct, body); code != http.StatusUnauthorized {
		t.Fatalf("a device key must not upload, got %d", code)
	}

	code, b := e.call(t, "POST", "/api/pictures?fit=cover", admin, ct, body)
	if code != http.StatusOK {
		t.Fatalf("upload = %d %s", code, b)
	}
	var item struct{ ID, Name string }
	_ = json.Unmarshal(b, &item)
	if item.Name != "beach.jpg" || len(item.ID) != 16 {
		t.Fatalf("item: %+v", item)
	}

	// Not an image.
	ct2, bad := multipartFile("x.jpg", []byte("hello"))
	if code, _ := e.call(t, "POST", "/api/pictures", admin, ct2, bad); code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-image = %d, want 415", code)
	}

	_, b = e.call(t, "GET", "/api/pictures", admin, "", nil)
	var list struct {
		Items   []struct{ ID string }
		Current string
		Width   int
		Height  int
	}
	_ = json.Unmarshal(b, &list)
	if len(list.Items) != 1 || list.Current != item.ID || list.Width != 620 || list.Height != 210 {
		t.Fatalf("list: %s", b)
	}

	// The dashboard now points the device at today's picture.
	_, b = e.call(t, "GET", "/api/dashboard", device1, "", nil)
	_ = json.Unmarshal(b, &d)
	pic := d["picture"].(map[string]any)
	if pic["status"] != "ok" || pic["id"] != item.ID || pic["path"] != "/dashboard/picture/"+item.ID {
		t.Fatalf("dashboard picture: %v", pic)
	}

	// The device downloads it with its own key; strangers cannot.
	if code, _ := e.call(t, "GET", "/api/dashboard/picture/"+item.ID, nil, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("anonymous download = %d, want 401", code)
	}
	code, img := e.call(t, "GET", "/api/dashboard/picture/"+item.ID, device1, "", nil)
	if code != http.StatusOK {
		t.Fatalf("device download = %d", code)
	}
	decoded, err := png.Decode(bytes.NewReader(img))
	if err != nil || decoded.Bounds().Dx() != 620 || decoded.Bounds().Dy() != 210 {
		t.Fatalf("served image: %v %v", err, decoded)
	}
	if code, _ := e.call(t, "GET", "/api/dashboard/picture/"+"0123456789abcdef", device1, "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown picture = %d, want 404", code)
	}
	if code, _ := e.call(t, "GET", "/api/dashboard/picture/..%2Findex.json", device1, "", nil); code == http.StatusOK {
		t.Fatal("path traversal served a file")
	}

	// Remove: gone from the list, the dashboard and disk.
	if code, _ := e.call(t, "DELETE", "/api/pictures/"+item.ID, device1, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("a device key must not delete, got %d", code)
	}
	if code, _ := e.call(t, "DELETE", "/api/pictures/"+item.ID, admin, "", nil); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := e.call(t, "DELETE", "/api/pictures/"+item.ID, admin, "", nil); code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", code)
	}
	if code, _ := e.call(t, "GET", "/api/dashboard/picture/"+item.ID, device1, "", nil); code != http.StatusNotFound {
		t.Fatalf("removed picture still served: %d", code)
	}
	_, b = e.call(t, "GET", "/api/dashboard", device1, "", nil)
	_ = json.Unmarshal(b, &d)
	if d["picture"].(map[string]any)["status"] != "unavailable" {
		t.Fatalf("dashboard still shows the removed picture: %v", d["picture"])
	}
}

func TestRawBodyUploadWorks(t *testing.T) {
	e := setupPicTracker(t, &fakeClock{t: time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)})
	code, b := e.call(t, "POST", "/api/pictures?name=raw.jpg&fit=contain", admin, "image/jpeg", jpegBytes())
	if code != http.StatusOK || !strings.Contains(string(b), "raw.jpg") {
		t.Fatalf("raw upload = %d %s", code, b)
	}
}

func trackerItems(t *testing.T, b []byte) (map[string]map[string]any, map[string]any, float64) {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	tr := d["trackers"].(map[string]any)
	items := map[string]map[string]any{}
	for _, it := range tr["items"].([]any) {
		m := it.(map[string]any)
		items[m["id"].(string)] = m
	}
	return items, tr, d["revision"].(float64)
}

func TestTrackersOverHTTP(t *testing.T) {
	loc, _ := time.LoadLocation("America/Los_Angeles")
	clk := &fakeClock{t: time.Date(2026, 10, 7, 18, 0, 0, 0, loc)}
	e := setupPicTracker(t, clk)

	_, b := e.call(t, "GET", "/api/dashboard", device1, "", nil)
	items, tr, rev := trackerItems(t, b)
	if tr["configured"] != true || tr["today"] != "2026-10-07" || tr["prompt_time"] != "20:00" {
		t.Fatalf("trackers: %v", tr)
	}
	for id, it := range items {
		if it["days"] != float64(2) || it["check_in_due"] != false {
			t.Fatalf("%s at 18:00: %v", id, it)
		}
	}

	// Tap a tracker to reset it.
	post := func(path, body string) (int, []byte) {
		return e.call(t, "POST", path, device1, "application/json", []byte(body))
	}
	code, b := post("/api/dashboard/trackers/reset", fmt.Sprintf(`{"request_id":"r1","revision":%d,"tracker_id":"bravo"}`, int(rev)))
	if code != http.StatusOK {
		t.Fatalf("reset = %d %s", code, b)
	}
	items, _, rev = trackerItems(t, b)
	if items["bravo"]["days"] != float64(1) || items["alpha"]["days"] != float64(2) {
		t.Fatalf("after reset: %v", items)
	}
	if code, _ = post("/api/dashboard/trackers/reset", `{"request_id":"r2","revision":0,"tracker_id":"bravo"}`); code != http.StatusConflict {
		t.Fatalf("stale revision = %d, want 409", code)
	}
	if code, _ = post("/api/dashboard/trackers/reset", fmt.Sprintf(`{"request_id":"r3","revision":%d,"tracker_id":"ghost"}`, int(rev))); code != http.StatusBadRequest {
		t.Fatalf("unknown tracker = %d, want 400", code)
	}
	if code, _ = e.call(t, "POST", "/api/dashboard/trackers/reset", nil, "application/json", []byte(`{}`)); code != http.StatusUnauthorized {
		t.Fatalf("no key = %d, want 401", code)
	}

	// 8 PM: the two untouched trackers are due; the reset one already answered.
	clk.t = time.Date(2026, 10, 7, 20, 0, 0, 0, loc)
	_, b = e.call(t, "GET", "/api/dashboard", device1, "", nil)
	items, _, rev = trackerItems(t, b)
	if items["alpha"]["check_in_due"] != true || items["charlie"]["check_in_due"] != true || items["bravo"]["check_in_due"] != false {
		t.Fatalf("at 20:00: %v", items)
	}

	// On track keeps the count; slipped restarts it.
	code, b = post("/api/dashboard/trackers/check-in", fmt.Sprintf(`{"request_id":"c1","revision":%d,"tracker_id":"alpha","date":"2026-10-07","on_track":true}`, int(rev)))
	if code != http.StatusOK {
		t.Fatalf("check-in = %d %s", code, b)
	}
	items, _, rev = trackerItems(t, b)
	if items["alpha"]["days"] != float64(2) || items["alpha"]["check_in_due"] != false {
		t.Fatalf("on track: %v", items["alpha"])
	}
	code, b = post("/api/dashboard/trackers/check-in", fmt.Sprintf(`{"request_id":"c2","revision":%d,"tracker_id":"charlie","date":"2026-10-07","on_track":false}`, int(rev)))
	if code != http.StatusOK {
		t.Fatalf("slip = %d %s", code, b)
	}
	items, _, _ = trackerItems(t, b)
	if items["charlie"]["days"] != float64(1) {
		t.Fatalf("slipped: %v", items["charlie"])
	}
}

func sampleHEIC(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "render", "testdata", "sample.heic"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A HEIC photo uploaded on the Pictures page is converted, stored and served like any other.
func TestHEICUploadOverHTTP(t *testing.T) {
	if !render.HEIFAvailable() {
		t.Skip("no ImageMagick with HEIC support on this machine")
	}
	e := setupPicTracker(t, &fakeClock{t: time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)})
	ct, body := multipartFile("IMG_0001.HEIC", sampleHEIC(t))
	code, b := e.call(t, "POST", "/api/pictures?fit=cover", admin, ct, body)
	if code != http.StatusOK || !strings.Contains(string(b), "IMG_0001.HEIC") {
		t.Fatalf("HEIC upload = %d %s", code, b)
	}
	var item struct{ ID string }
	_ = json.Unmarshal(b, &item)
	code, img := e.call(t, "GET", "/api/dashboard/picture/"+item.ID, device1, "", nil)
	decoded, err := png.Decode(bytes.NewReader(img))
	if code != http.StatusOK || err != nil || decoded.Bounds().Dx() != 620 || decoded.Bounds().Dy() != 210 {
		t.Fatalf("served HEIC picture: %d %v", code, err)
	}
	// The raw body works too (what a script or the web page sends for a file without a MIME type).
	if code, b := e.call(t, "POST", "/api/pictures?name=raw.heic", admin, "application/octet-stream", sampleHEIC(t)); code != http.StatusOK {
		t.Fatalf("raw HEIC upload = %d %s", code, b)
	}
}

func TestHEICUploadWithoutConverterIsAClear415(t *testing.T) {
	t.Setenv("EDISPLAY_HEIC_CONVERTER", "/nonexistent/magick")
	e := setupPicTracker(t, &fakeClock{t: time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)})
	ct, body := multipartFile("IMG_0002.HEIC", sampleHEIC(t))
	code, b := e.call(t, "POST", "/api/pictures", admin, ct, body)
	if code != http.StatusUnsupportedMediaType || !strings.Contains(string(b), "HEIC") {
		t.Fatalf("no converter = %d %s", code, b)
	}
	if _, list := e.call(t, "GET", "/api/pictures", admin, "", nil); !strings.Contains(string(list), `"items":[]`) && !strings.Contains(string(list), `"items":null`) {
		t.Fatalf("a refused upload must leave nothing behind: %s", list)
	}
}
