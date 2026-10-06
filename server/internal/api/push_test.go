package api

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

func testPNG(w, h int) []byte {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g.SetGray(x, y, color.Gray{uint8(x * 255 / w)})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, g)
	return b.Bytes()
}

func (e *env) kitchenHdr(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	for _, d := range e.api.reg.List() {
		if d.ID == "kitchen" {
			h := map[string]string{"ID": "aa:bb:cc:dd:ee:01", "Access-Token": d.Key}
			for k, v := range extra {
				h[k] = v
			}
			return h
		}
	}
	t.Fatal("no kitchen device")
	return nil
}

func (e *env) filename(t *testing.T, hdr map[string]string) map[string]any {
	t.Helper()
	code, body, _ := e.do(t, "GET", "/api/display", hdr, "")
	if code != 200 {
		t.Fatalf("display: %d %s", code, body)
	}
	return decode(t, body)
}

func TestPushedImageReplacesPlaylistUntilCleared(t *testing.T) {
	e := setup(t, "tok")
	auth := map[string]string{"Authorization": "Bearer tok"}
	hdr := e.kitchenHdr(t, nil)

	code, body, _ := e.do(t, "POST", "/api/devices/kitchen/image?name=cat.png&dither=atkinson", auth, string(testPNG(64, 48)))
	if code != 200 {
		t.Fatalf("push: %d %s", code, body)
	}
	a, b := e.filename(t, hdr), e.filename(t, hdr)
	if a["filename"] != b["filename"] {
		t.Fatal("a pushed image must pin the device: the playlist should not advance")
	}
	_, devs, _ := e.do(t, "GET", "/api/devices", auth, "")
	if !strings.Contains(string(devs), `"pushed":{"name":"cat.png"`) {
		t.Fatalf("devices must report the pushed image: %s", devs)
	}
	_, frame, h := e.do(t, "GET", "/api/devices/kitchen/frame", auth, "")
	if cfg, err := png.DecodeConfig(bytes.NewReader(frame)); err != nil || cfg.Width != 296 || h.Get("X-Frame-Screen") != "image: cat.png" {
		t.Fatalf("emulator frame: %v %+v %q", err, cfg, h.Get("X-Frame-Screen"))
	}

	if code, _, _ := e.do(t, "DELETE", "/api/devices/kitchen/image", auth, ""); code != 200 {
		t.Fatalf("clear: %d", code)
	}
	if c := e.filename(t, hdr); c["filename"] == a["filename"] {
		t.Fatal("after clearing, the playlist must resume")
	}
}

func TestPushedImageSurvivesRestartAndExpires(t *testing.T) {
	e := setup(t, "")
	hdr := e.kitchenHdr(t, nil)
	e.do(t, "POST", "/api/devices/kitchen/image?seconds=60", nil, string(testPNG(32, 32)))
	pinned := e.filename(t, hdr)["filename"]

	// A new server over the same data dir (a restart) still has it.
	again := New(e.api.cfg, e.api.reg, e.api.data, nil, e.api.log)
	if _, ok := again.push.active("kitchen", time.Now()); !ok {
		t.Fatal("pushed image lost across a restart")
	}
	e.api.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if e.filename(t, hdr)["filename"] == pinned {
		t.Fatal("an expired image must stop showing")
	}
	if _, ok := e.api.push.active("kitchen", time.Now().Add(2*time.Minute)); ok {
		t.Fatal("expired image must be dropped")
	}
}

func TestPushValidation(t *testing.T) {
	e := setup(t, "tok")
	auth := map[string]string{"Authorization": "Bearer tok"}
	good := string(testPNG(10, 10))
	cases := []struct {
		name, path, body string
		hdr              map[string]string
		want             int
	}{
		{"no token", "/api/devices/kitchen/image", good, nil, 401},
		{"unknown device", "/api/devices/ghost/image", good, auth, 404},
		{"not an image", "/api/devices/kitchen/image", "plain text", auth, 415},
		{"bad fit", "/api/devices/kitchen/image?fit=zoom", good, auth, 400},
		{"bad dither", "/api/devices/kitchen/image?dither=glitter", good, auth, 400},
		{"bad seconds", "/api/devices/kitchen/image?seconds=-5", good, auth, 400},
		{"preview garbage", "/api/image/preview", "nope", auth, 415},
		{"preview bad profile", "/api/image/preview?profile=zzz", good, auth, 400},
	}
	for _, c := range cases {
		if code, body, _ := e.do(t, "POST", c.path, c.hdr, c.body); code != c.want {
			t.Errorf("%s: HTTP %d (%s), want %d", c.name, code, body, c.want)
		}
	}
	if _, ok := e.api.push.active("kitchen", time.Now()); ok {
		t.Fatal("a rejected push must not be stored")
	}
}

func TestMultipartUploadAndPreview(t *testing.T) {
	e := setup(t, "")
	img := testPNG(40, 40)
	body := "--B\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\nhi\r\n--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"up.png\"\r\nContent-Type: image/png\r\n\r\n" + string(img) + "\r\n--B--\r\n"
	code, out, _ := e.do(t, "POST", "/api/devices/kitchen/image", map[string]string{"Content-Type": "multipart/form-data; boundary=B"}, body)
	if code != 200 || !strings.Contains(string(out), "up.png") {
		t.Fatalf("multipart push: %d %s", code, out)
	}
	code, pv, h := e.do(t, "POST", "/api/image/preview?profile=nook&dither=none", nil, string(img))
	cfg, err := png.DecodeConfig(bytes.NewReader(pv))
	if code != 200 || err != nil || cfg.Width != 600 || cfg.Height != 800 || h.Get("Content-Type") != "image/png" {
		t.Fatalf("preview: %d %v %+v", code, err, cfg)
	}
}

func TestRenderYAMLAndLayoutRoundTrip(t *testing.T) {
	e := setup(t, "")
	_, layout, _ := e.do(t, "GET", "/api/screens/home/layout?profile=nook", nil, "")
	if !strings.Contains(string(layout), "type: rows") || strings.Contains(string(layout), "flex: 0\n") {
		t.Fatalf("layout yaml: %s", layout)
	}
	// The editor starts from this YAML, so it must render as-is.
	code, pv, _ := e.do(t, "POST", "/api/render?profile=nook", nil, string(layout))
	if cfg, err := png.DecodeConfig(bytes.NewReader(pv)); code != 200 || err != nil || cfg.Height != 800 {
		t.Fatalf("render: %d %v", code, err)
	}
	for name, body := range map[string]string{"typo": "type: text\ntexxt: hi", "bad type": "type: pie", "not yaml": ":::"} {
		if code, _, _ := e.do(t, "POST", "/api/render", nil, body); code != 400 {
			t.Errorf("%s: HTTP %d, want 400", name, code)
		}
	}
}

func fakeFirmware(n int) string { b := make([]byte, n); b[0] = 0xE9; return string(b) }

func TestFirmwareOTAOffers(t *testing.T) {
	e := setup(t, "tok")
	auth := map[string]string{"Authorization": "Bearer tok"}
	img := fakeFirmware(4096)

	if code, _, _ := e.do(t, "POST", "/api/firmware/esp8266/0.2.0", nil, img); code != 401 {
		t.Fatalf("upload must need the admin token, got %d", code)
	}
	for name, c := range map[string]struct{ path, body string }{
		"bad version": {"/api/firmware/esp8266/latest", img}, "bad board": {"/api/firmware/ESP%208266/0.2.0", img},
		"not firmware": {"/api/firmware/esp8266/0.2.0", "<html>" + strings.Repeat("x", 2000)}, "tiny": {"/api/firmware/esp8266/0.2.0", "\xe9abc"},
	} {
		if code, _, _ := e.do(t, "POST", c.path, auth, c.body); code < 400 {
			t.Errorf("%s accepted (HTTP %d)", name, code)
		}
	}
	code, body, _ := e.do(t, "POST", "/api/firmware/esp8266/0.2.0", auth, img)
	sum := md5.Sum([]byte(img))
	if code != 200 || decode(t, body)["md5"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("upload: %d %s", code, body)
	}

	old := e.kitchenHdr(t, map[string]string{"Board": "esp8266", "FW-Version": "0.1.0"})
	d := e.filename(t, old)
	url, _ := d["firmware_url"].(string)
	if d["update_firmware"] != true || !strings.HasSuffix(url, "/firmware/esp8266/0.2.0.bin") {
		t.Fatalf("an older device must be offered 0.2.0: %v", d)
	}
	for name, h := range map[string]map[string]string{
		"same version":  e.kitchenHdr(t, map[string]string{"Board": "esp8266", "FW-Version": "0.2.0"}),
		"newer version": e.kitchenHdr(t, map[string]string{"Board": "esp8266", "FW-Version": "0.10.0"}),
		"other board":   e.kitchenHdr(t, map[string]string{"Board": "esp32s3", "FW-Version": "0.1.0"}),
		"no board":      e.kitchenHdr(t, map[string]string{"FW-Version": "0.1.0"}),
		"unparsable fw": e.kitchenHdr(t, map[string]string{"Board": "esp8266", "FW-Version": "dev"}),
		"no fw version": e.kitchenHdr(t, map[string]string{"Board": "esp8266"}),
	} {
		if r := e.filename(t, h); r["update_firmware"] != false || r["firmware_url"] != nil {
			t.Errorf("%s: must not be offered an update: %v", name, r)
		}
	}

	e.do(t, "POST", "/api/firmware/esp8266/0.10.0", auth, img)
	if r := e.filename(t, e.kitchenHdr(t, map[string]string{"Board": "esp8266", "FW-Version": "0.2.0"})); r["update_firmware"] != true {
		t.Fatal("0.10.0 must outrank 0.2.0 (numeric, not text, ordering)")
	}

	// The download is public (the bootloader has no credentials) and carries the MD5 the updater verifies.
	code, bin, h := e.do(t, "GET", "/firmware/esp8266/0.2.0.bin", nil, "")
	if code != 200 || string(bin) != img || h.Get("x-MD5") != hex.EncodeToString(sum[:]) {
		t.Fatalf("download: %d md5=%q", code, h.Get("x-MD5"))
	}
	if code, _, _ := e.do(t, "GET", "/firmware/esp8266/9.9.9.bin", nil, ""); code != 404 {
		t.Fatal("missing image must 404")
	}
	if code, _, _ := e.do(t, "GET", "/firmware/..%2f..%2fstate/0.2.0.bin", nil, ""); code != 404 {
		t.Fatalf("path traversal: %d", code)
	}
	_, list, _ := e.do(t, "GET", "/api/firmware", auth, "")
	if !strings.Contains(string(list), "0.10.0") || !strings.Contains(string(list), "0.2.0") {
		t.Fatalf("list: %s", list)
	}
	if code, _, _ := e.do(t, "DELETE", "/api/firmware/esp8266/0.10.0", auth, ""); code != 200 {
		t.Fatal("delete failed")
	}
	if code, _, _ := e.do(t, "GET", "/firmware/esp8266/0.10.0.bin", nil, ""); code != 404 {
		t.Fatal("deleted image still served")
	}
}

func TestWebUIIsServedWithoutToken(t *testing.T) {
	e := setup(t, "tok")
	if code, body, h := e.do(t, "GET", "/ui/", nil, ""); code != 200 || !strings.Contains(string(body), "<title>edisplay</title>") || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("ui index: %d", code)
	}
	for _, f := range []string{"app.js", "style.css"} {
		if code, _, _ := e.do(t, "GET", "/ui/"+f, nil, ""); code != 200 {
			t.Errorf("/ui/%s: %d", f, code)
		}
	}
	// The page is static; the data it shows is not.
	if code, _, _ := e.do(t, "GET", "/api/devices", nil, ""); code != 401 {
		t.Fatalf("api behind admin token: %d", code)
	}
}
