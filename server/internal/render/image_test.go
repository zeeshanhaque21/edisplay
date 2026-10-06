package render

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
	"time"
)

func gradient(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g.SetGray(x, y, color.Gray{uint8(x * 255 / (w - 1))})
		}
	}
	return g
}

func mean(g *image.Gray) float64 {
	var s float64
	for _, v := range g.Pix {
		s += float64(v)
	}
	return s / float64(len(g.Pix))
}

func prof(t *testing.T, name string) Profile { return profile(t, name) }

func TestDecodeFormatsAndErrors(t *testing.T) {
	src := gradient(40, 30)
	var pb, jb bytes.Buffer
	_ = png.Encode(&pb, src)
	_ = jpeg.Encode(&jb, src, nil)
	for name, b := range map[string][]byte{"png": pb.Bytes(), "jpeg": jb.Bytes()} {
		img, err := DecodeImage(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != 40 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := DecodeImage(bytes.NewReader([]byte("definitely not an image"))); err == nil {
		t.Error("garbage must be rejected")
	}
	// A header claiming 20000x20000 must be refused before any pixel memory is allocated.
	var big bytes.Buffer
	_ = png.Encode(&big, image.NewGray(image.Rect(0, 0, 1, 1)))
	b := big.Bytes()
	copy(b[16:], []byte{0, 0, 0x4E, 0x20, 0, 0, 0x4E, 0x20}) // IHDR width, height = 20000
	if _, err := DecodeImage(bytes.NewReader(b)); err == nil {
		t.Error("oversized image must be rejected")
	}
}

func TestFitModes(t *testing.T) {
	p := prof(t, "weact29") // 296x128
	wide := image.NewGray(image.Rect(0, 0, 100, 100))
	for i := range wide.Pix {
		wide.Pix[i] = 0 // black square
	}
	no := false
	// contain: a square in a landscape panel is letterboxed with white margins, black in the middle.
	g, err := FromImage(p, wide, ImageOptions{Fit: "contain", Dither: "none", AutoLevel: &no})
	if err != nil {
		t.Fatal(err)
	}
	if g.GrayAt(5, 64).Y != 255 || g.GrayAt(148, 64).Y != 0 || g.GrayAt(290, 64).Y != 255 {
		t.Errorf("contain should letterbox: %d %d %d", g.GrayAt(5, 64).Y, g.GrayAt(148, 64).Y, g.GrayAt(290, 64).Y)
	}
	// cover: fills the whole panel.
	g, _ = FromImage(p, wide, ImageOptions{Fit: "cover", Dither: "none", AutoLevel: &no})
	if g.GrayAt(2, 2).Y != 0 || g.GrayAt(293, 125).Y != 0 {
		t.Error("cover must fill every pixel")
	}
	g, _ = FromImage(p, wide, ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &no})
	if g.GrayAt(0, 0).Y != 0 || g.GrayAt(295, 127).Y != 0 {
		t.Error("stretch must fill every pixel")
	}
	if g.Rect.Dx() != 296 || g.Rect.Dy() != 128 {
		t.Fatalf("output size %v", g.Rect)
	}
}

func TestDithersAreBinaryAndPreserveBrightness(t *testing.T) {
	p := prof(t, "weact29")
	src := gradient(296, 128)
	no := false
	want := mean(src)
	for _, mode := range []string{"floyd_steinberg", "atkinson", "bayer"} {
		g, err := FromImage(p, src, ImageOptions{Fit: "stretch", Dither: mode, AutoLevel: &no})
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range g.Pix {
			if v != 0 && v != 255 {
				t.Fatalf("%s produced %d on a 1-bit panel", mode, v)
			}
		}
		// Error diffusion must preserve average brightness. Atkinson deliberately drops a quarter of
		// the error (so it clips highlights and shadows); allow it more.
		tol := 6.0
		if mode == "atkinson" {
			tol = 20
		}
		if got := mean(g); math.Abs(got-want) > tol {
			t.Errorf("%s mean %.1f drifted from %.1f", mode, got, want)
		}
	}
}

func TestPlainThresholdLosesTheGradient(t *testing.T) {
	// The reason dithering exists: a threshold turns a smooth ramp into two flat halves.
	p := prof(t, "weact29")
	no := false
	g, _ := FromImage(p, gradient(296, 128), ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &no})
	f, _ := Encode(p, g)
	d, _ := FromImage(p, gradient(296, 128), ImageOptions{Fit: "stretch", Dither: "floyd_steinberg", AutoLevel: &no})
	fd, _ := Encode(p, d)
	if f.Hash == fd.Hash {
		t.Fatal("dithering changed nothing")
	}
}

func TestSixteenLevelDitherUsesOnlyPanelLevels(t *testing.T) {
	p := prof(t, "nook")
	no := false
	g, _ := FromImage(p, gradient(200, 200), ImageOptions{Fit: "contain", Dither: "floyd_steinberg", AutoLevel: &no})
	seen := map[uint8]bool{}
	for _, v := range g.Pix {
		if v%17 != 0 {
			t.Fatalf("level %d is not one of the 16 panel levels", v)
		}
		seen[v] = true
	}
	if len(seen) < 12 {
		t.Errorf("only %d distinct levels on a full gradient", len(seen))
	}
}

func TestAlphaFlattensOntoWhiteAndInvert(t *testing.T) {
	p := prof(t, "weact29")
	no := false
	src := image.NewNRGBA(image.Rect(0, 0, 10, 10)) // fully transparent
	g, _ := FromImage(p, src, ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &no})
	if g.GrayAt(5, 5).Y != 255 {
		t.Error("transparent pixels must become white")
	}
	g, _ = FromImage(p, src, ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &no, Invert: true})
	if g.GrayAt(5, 5).Y != 0 {
		t.Error("invert must flip it")
	}
}

func TestAutoLevelStretchesAFlatPhoto(t *testing.T) {
	p := prof(t, "weact29")
	flat := image.NewGray(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			flat.SetGray(x, y, color.Gray{uint8(100 + x/2)}) // 100..149: muddy mid-grays
		}
	}
	yes, no := true, false
	on, _ := FromImage(p, flat, ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &yes})
	off, _ := FromImage(p, flat, ImageOptions{Fit: "stretch", Dither: "none", AutoLevel: &no})
	if on.GrayAt(5, 5).Y > 30 || on.GrayAt(290, 5).Y < 225 {
		t.Errorf("auto level should reach black and white, got %d..%d", on.GrayAt(5, 5).Y, on.GrayAt(290, 5).Y)
	}
	if off.GrayAt(5, 5).Y < 90 || off.GrayAt(290, 5).Y > 160 {
		t.Error("with auto level off the muddy range must stay muddy")
	}
}

func TestOptionsValidation(t *testing.T) {
	for _, o := range []ImageOptions{{Fit: "zoom"}, {Dither: "sparkle"}} {
		if err := o.Normalize(); err == nil {
			t.Errorf("%+v should be rejected", o)
		}
	}
	var o ImageOptions
	if err := o.Normalize(); err != nil || o.Fit != "contain" || o.Dither != "floyd_steinberg" || !*o.AutoLevel {
		t.Errorf("defaults: %+v %v", o, err)
	}
}

func TestLargePhotoIsFast(t *testing.T) {
	p := prof(t, "nook")
	big := image.NewRGBA(image.Rect(0, 0, 4000, 3000)) // 12 megapixels
	for i := 0; i < len(big.Pix); i += 4 {
		big.Pix[i], big.Pix[i+1], big.Pix[i+2], big.Pix[i+3] = uint8(i), uint8(i>>8), uint8(i>>16), 255
	}
	start := time.Now()
	if _, err := FromImage(p, big, ImageOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 4*time.Second*timingScale {
		t.Fatalf("12 MP photo took %v; a push must not stall the server", d)
	} else {
		t.Logf("12 MP -> 600x800 16-level in %v", d)
	}
}
