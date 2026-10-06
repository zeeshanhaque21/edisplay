package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"edisplay/internal/config"
	"edisplay/internal/device"
	"edisplay/internal/hass"
)

type recorder struct {
	mu   sync.Mutex
	puts map[string]map[string]any
}

func (r *recorder) PublishState(_ context.Context, entity, state string, attrs map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.puts == nil {
		r.puts = map[string]map[string]any{}
	}
	a := map[string]any{"state": state}
	for k, v := range attrs {
		a[k] = v
	}
	r.puts[entity] = a
	return nil
}

type env struct {
	srv *httptest.Server
	rec *recorder
	api *Server
}

func setup(t *testing.T, adminToken string) *env {
	t.Helper()
	cfg, err := config.Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AdminToken = adminToken
	cfg.DataDir = t.TempDir()
	reg, err := device.Open(filepath.Join(t.TempDir(), "state.json"), cfg.Devices, device.Options{
		Auto: cfg.AutoRegister, DefaultProfile: cfg.DefaultProfile, DefaultPlaylist: cfg.DefaultPlaylist,
		DefaultRefresh: cfg.DefaultRefresh, ProfileOK: func(n string) bool { _, ok := cfg.AllProfiles[n]; return ok },
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	a := New(cfg, reg, hass.Demo{}, rec, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.async = func(f func()) { f() }
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return &env{srv, rec, a}
}

func (e *env) do(t *testing.T, method, path string, hdr map[string]string, body string) (int, []byte, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %s", b)
	}
	return m
}

var kitchen = map[string]string{"ID": "aa:bb:cc:dd:ee:01"}

func TestSetupThenDisplayAndFetchBothFormats(t *testing.T) {
	e := setup(t, "")
	code, body, _ := e.do(t, "GET", "/api/setup", map[string]string{"ID": "DE:AD:BE:EF:10:01", "Model": "weact29"}, "")
	setup := decode(t, body)
	if code != 200 || setup["status"] != float64(200) || setup["api_key"] == "" || setup["friendly_id"] == "" {
		t.Fatalf("setup: %d %s", code, body)
	}
	hdr := map[string]string{"ID": "DE:AD:BE:EF:10:01", "Access-Token": setup["api_key"].(string), "Battery-Voltage": "3.9", "RSSI": "-58"}
	code, body, _ = e.do(t, "GET", "/api/display", hdr, "")
	disp := decode(t, body)
	if code != 200 || disp["status"] != float64(0) || disp["reset_firmware"] != false || disp["update_firmware"] != false {
		t.Fatalf("display: %d %s", code, body)
	}
	for _, k := range []string{"image_url", "filename", "refresh_rate", "firmware_url", "special_function"} {
		if _, ok := disp[k]; !ok {
			t.Errorf("display response lacks %q the firmware reads", k)
		}
	}
	if _, isInt := disp["refresh_rate"].(float64); !isInt {
		t.Errorf("refresh_rate must be a number, got %T", disp["refresh_rate"])
	}

	// Strip scheme+host so the test server address is used.
	path := func(u string) string { return u[strings.Index(u[8:], "/")+8:] }
	code, raw, h := e.do(t, "GET", path(disp["raw_url"].(string)), nil, "")
	if code != 200 || len(raw) != 16*296 || h.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("raw: %d len=%d %s", code, len(raw), h.Get("Content-Type"))
	}
	code, bmp, h := e.do(t, "GET", path(disp["image_url"].(string)), nil, "")
	if code != 200 || len(bmp) != 62+40*128 || string(bmp[:2]) != "BM" || h.Get("Content-Type") != "image/bmp" {
		t.Fatalf("bmp: %d len=%d", code, len(bmp))
	}
	if !strings.Contains(path(disp["image_url"].(string)), disp["filename"].(string)) {
		t.Error("filename must be the cache key embedded in the image url")
	}
}

func TestNookChosenKeyPortraitPNG(t *testing.T) {
	e := setup(t, "")
	hdr := map[string]string{"ID": "aa-bb-cc-dd-ee-02", "access-token": "change-me-please", "Percent-Charged": "88", "rssi": "-70"}
	code, body, _ := e.do(t, "GET", "/api/display", hdr, "")
	disp := decode(t, body)
	if code != 200 {
		t.Fatalf("display: %d %s", code, body)
	}
	if _, has := disp["raw_url"]; has {
		t.Error("the Nook profile has no raw frame")
	}
	u := disp["image_url"].(string)
	_, img, h := e.do(t, "GET", u[strings.Index(u[8:], "/")+8:], nil, "")
	cfg, err := png.DecodeConfig(bytes.NewReader(img))
	if err != nil || cfg.Width != 600 || cfg.Height != 800 || h.Get("Content-Type") != "image/png" {
		t.Fatalf("nook image: %v %+v %s", err, cfg, h.Get("Content-Type"))
	}
	if st, _ := e.api.reg.ByMAC("aa:bb:cc:dd:ee:02"); st.Percent == nil || *st.Percent != 88 {
		t.Fatal("Percent-Charged header was not recorded")
	}
}

func TestUnknownCredentialsNeverTriggerFirmwareReset(t *testing.T) {
	e := setup(t, "")
	cases := []map[string]string{
		{"Access-Token": "nope"},
		{},
		{"ID": "99:99:99:99:99:99", "Access-Token": "change-me-please"}, // right key, wrong MAC
	}
	for _, hdr := range cases {
		code, body, _ := e.do(t, "GET", "/api/display", hdr, "")
		m := decode(t, body)
		if code != 404 {
			t.Errorf("%v: HTTP %d, want 404", hdr, code)
		}
		if _, has := m["reset_firmware"]; has {
			t.Errorf("%v: response must not mention reset_firmware (official firmware wipes Wi-Fi on it): %s", hdr, body)
		}
	}
}

func TestSetupValidationAndAutoRegisterOff(t *testing.T) {
	e := setup(t, "")
	if code, _, _ := e.do(t, "GET", "/api/setup", nil, ""); code != 422 {
		t.Errorf("missing ID: HTTP %d, want 422", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/setup", map[string]string{"ID": "not-a-mac"}, ""); code != 422 {
		t.Errorf("bad ID: HTTP %d, want 422", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/setup", map[string]string{"ID": "de:ad:be:ef:20:02"}, ""); code != 200 {
		t.Errorf("POST setup should work like GET, got %d", code)
	}
	e.api.cfg.AutoRegister = false
	reg, _ := device.Open("", nil, device.Options{Auto: false, DefaultProfile: "og", DefaultPlaylist: []string{"home"}})
	e.api.reg = reg
	code, body, _ := e.do(t, "GET", "/api/setup", map[string]string{"ID": "de:ad:be:ef:20:03"}, "")
	if code != 404 || decode(t, body)["api_key"] != nil {
		t.Errorf("unknown device with auto_register off: %d %s", code, body)
	}
}

func TestPlaylistAdvancesOnDisplayNotOnCurrent(t *testing.T) {
	e := setup(t, "")
	key := func() map[string]string {
		for _, d := range e.api.reg.List() {
			if d.ID == "kitchen" {
				return map[string]string{"ID": kitchen["ID"], "Access-Token": d.Key}
			}
		}
		t.Fatal("no kitchen")
		return nil
	}()
	name := func(path string) string {
		_, body, _ := e.do(t, "GET", path, key, "")
		return decode(t, body)["filename"].(string)
	}
	a, b, c := name("/api/display"), name("/api/display"), name("/api/display")
	if a == b || a != c {
		t.Fatalf("playlist [home,energy] should alternate: %s %s %s", a, b, c)
	}
	for i := 0; i < 3; i++ {
		if got := name("/api/display/current"); got != a {
			t.Fatalf("/current must not advance the playlist: %s vs %s", got, a)
		}
	}
	if name("/api/current_screen") != a {
		t.Fatal("legacy /api/current_screen must behave like /api/display/current")
	}
}

func TestSameContentSameFilename(t *testing.T) {
	e := setup(t, "")
	hdr := map[string]string{"ID": "aa:bb:cc:dd:ee:02", "Access-Token": "change-me-please"}
	e.api.reg.SetOverride("study-nook", "home", time.Hour, time.Now())
	_, b1, _ := e.do(t, "GET", "/api/display", hdr, "")
	_, b2, _ := e.do(t, "GET", "/api/display", hdr, "")
	if decode(t, b1)["filename"] != decode(t, b2)["filename"] {
		t.Fatal("unchanged content must keep its filename, or the device redraws (and wears the panel) for nothing")
	}
}

func TestTelemetryPublishedToHomeAssistant(t *testing.T) {
	e := setup(t, "")
	hdr := map[string]string{"ID": "aa:bb:cc:dd:ee:02", "Access-Token": "change-me-please", "Battery-Voltage": "3.75", "RSSI": "-61", "FW-Version": "0.1.0"}
	e.do(t, "GET", "/api/display", hdr, "")
	p := e.rec.puts
	if p["sensor.edisplay_study_nook_battery"]["state"] != "50" || p["sensor.edisplay_study_nook_battery"]["device_class"] != "battery" {
		t.Errorf("battery sensor wrong: %v", p["sensor.edisplay_study_nook_battery"])
	}
	if p["sensor.edisplay_study_nook_rssi"]["state"] != "-61" || p["sensor.edisplay_study_nook_rssi"]["unit_of_measurement"] != "dBm" {
		t.Errorf("rssi sensor wrong: %v", p["sensor.edisplay_study_nook_rssi"])
	}
	for _, suffix := range []string{"battery", "battery_voltage", "rssi", "last_seen", "screen"} {
		a := p["sensor.edisplay_study_nook_"+suffix]
		if a == nil || a["friendly_name"] == "" {
			t.Errorf("%s: missing or lacks friendly_name (POST /api/states replaces attributes): %v", suffix, a)
		}
	}
	if ls := p["sensor.edisplay_study_nook_last_seen"]["state"].(string); !strings.HasSuffix(ls, "Z") {
		t.Errorf("last_seen must be an RFC3339 UTC timestamp, got %q", ls)
	}
}

func TestAdminOverrideResetAndAuth(t *testing.T) {
	e := setup(t, "s3cret")
	authed := map[string]string{"Authorization": "Bearer s3cret"}
	if code, _, _ := e.do(t, "GET", "/api/devices", nil, ""); code != 401 {
		t.Errorf("no token: HTTP %d, want 401", code)
	}
	if code, _, _ := e.do(t, "GET", "/api/devices", map[string]string{"Authorization": "Bearer wrong"}, ""); code != 401 {
		t.Errorf("wrong token: HTTP %d, want 401", code)
	}
	if code, _, _ := e.do(t, "GET", "/api/devices?token=s3cret", nil, ""); code != 200 {
		t.Errorf("token query param (for browsers): HTTP %d", code)
	}
	code, body, _ := e.do(t, "GET", "/api/devices", authed, "")
	if code != 200 || strings.Contains(string(body), "change-me-please") {
		t.Fatalf("devices: %d (api key must not be listed) %s", code, body)
	}

	// Device endpoints are unaffected by the admin token.
	dev := map[string]string{"ID": "aa:bb:cc:dd:ee:02", "Access-Token": "change-me-please"}
	if code, _, _ := e.do(t, "GET", "/api/display", dev, ""); code != 200 {
		t.Fatalf("device endpoint behind admin token: %d", code)
	}

	if code, _, _ := e.do(t, "POST", "/api/devices/study-nook/override", authed, `{"screen":"ghost"}`); code != 400 {
		t.Errorf("unknown screen: %d, want 400", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/devices/ghost/override", authed, `{"screen":"energy"}`); code != 404 {
		t.Errorf("unknown device: %d, want 404", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/devices/study-nook/override", authed, `not json`); code != 400 {
		t.Errorf("bad body: %d, want 400", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/devices/study-nook/override", authed, `{"screen":"energy","seconds":600}`); code != 200 {
		t.Fatalf("override failed: %d", code)
	}
	_, b1, _ := e.do(t, "GET", "/api/display", dev, "")
	_, b2, _ := e.do(t, "GET", "/api/display", dev, "")
	if decode(t, b1)["filename"] != decode(t, b2)["filename"] {
		t.Error("an override must pin the screen")
	}
	e.do(t, "DELETE", "/api/devices/study-nook/override", authed, "")

	e.do(t, "POST", "/api/devices/study-nook/reset", authed, "")
	_, b, _ := e.do(t, "GET", "/api/display", dev, "")
	if decode(t, b)["reset_firmware"] != true {
		t.Error("reset must be delivered on the next wake")
	}
	_, b, _ = e.do(t, "GET", "/api/display", dev, "")
	if decode(t, b)["reset_firmware"] != false {
		t.Error("reset must be one-shot or the device wipes itself every wake")
	}
}

func TestPreview(t *testing.T) {
	e := setup(t, "")
	code, body, h := e.do(t, "GET", "/preview/home.png?profile=weact29", nil, "")
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if code != 200 || err != nil || cfg.Width != 296 || h.Get("Content-Type") != "image/png" {
		t.Fatalf("preview: %d %v", code, err)
	}
	if code, _, _ := e.do(t, "GET", "/preview/ghost.png", nil, ""); code != 404 {
		t.Errorf("unknown screen: %d", code)
	}
	if code, _, _ := e.do(t, "GET", "/preview/home.png?profile=zzz", nil, ""); code != 400 {
		t.Errorf("unknown profile: %d", code)
	}
	code, body, _ = e.do(t, "GET", "/preview", nil, "")
	if code != 200 || !strings.Contains(string(body), "/preview/home.png?profile=nook") {
		t.Errorf("index: %d", code)
	}
}

func TestLogAndImageEdgeCases(t *testing.T) {
	e := setup(t, "")
	if code, _, _ := e.do(t, "POST", "/api/log", nil, `{"logs":[{"message":"boom"}]}`); code != 204 {
		t.Errorf("log: %d, want 204", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/log", nil, "garbage \x00 not json"); code != 204 {
		t.Errorf("log must tolerate any payload, got %d", code)
	}
	for _, p := range []string{"/images/kitchen/nothing.bmp", "/images/kitchen/noext", "/images/../etc/passwd"} {
		if code, _, _ := e.do(t, "GET", p, nil, ""); code != 404 && code != 301 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestBaseURL(t *testing.T) {
	e := setup(t, "")
	hdr := map[string]string{"ID": "aa:bb:cc:dd:ee:02", "Access-Token": "change-me-please", "X-Forwarded-Proto": "https"}
	_, b, _ := e.do(t, "GET", "/api/display", hdr, "")
	if u := decode(t, b)["image_url"].(string); !strings.HasPrefix(u, "https://") {
		t.Errorf("X-Forwarded-Proto ignored: %s", u)
	}
	e.api.cfg.BaseURL = "http://192.168.1.10:8080"
	_, b, _ = e.do(t, "GET", "/api/display", hdr, "")
	if u := decode(t, b)["image_url"].(string); !strings.HasPrefix(u, "http://192.168.1.10:8080/images/") {
		t.Errorf("base_url ignored: %s", u)
	}
}
