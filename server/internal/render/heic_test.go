package render

import (
	"bytes"
	"context"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleHEIC(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "sample.heic"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func needConverter(t *testing.T) {
	t.Helper()
	if !HEIFAvailable() {
		t.Skip("no ImageMagick with HEIC support on this machine")
	}
}

func ftyp(brand string) []byte {
	return append([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}, []byte(brand+"\x00\x00\x00\x00mif1heic")...)
}

func TestIsHEIF(t *testing.T) {
	for _, brand := range []string{"heic", "heix", "mif1", "msf1", "hevc", "avif"} {
		if !IsHEIF(ftyp(brand)) {
			t.Errorf("%s should be recognised", brand)
		}
	}
	if !IsHEIF(sampleHEIC(t)) {
		t.Error("the sample file should be recognised")
	}
	for name, b := range map[string][]byte{
		"empty":   nil,
		"short":   []byte("ftyp"),
		"jpeg":    {0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0, 1},
		"mp4":     ftyp("isom"),
		"quicktm": ftyp("qt  "),
	} {
		if IsHEIF(b) {
			t.Errorf("%s must not be taken for HEIC", name)
		}
	}
}

// A real HEIC file becomes a picture with its content intact.
func TestDecodeImageReadsHEIC(t *testing.T) {
	needConverter(t)
	img, err := DecodeImage(bytes.NewReader(sampleHEIC(t)))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 800 || b.Dy() != 500 {
		t.Fatalf("size %v, want 800x500", b)
	}
	lum := func(x, y int) uint8 { return color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y }
	if lum(200, 150) < 240 {
		t.Fatalf("the white rectangle came out grey (%d)", lum(200, 150))
	}
	if lum(600, 250) > 20 {
		t.Fatalf("the black circle came out light (%d)", lum(600, 250))
	}
}

// And it flows through the same fitting and 16-gray reduction as any other picture.
func TestHEICFeedsThePanelPipeline(t *testing.T) {
	needConverter(t)
	img, err := DecodeImage(bytes.NewReader(sampleHEIC(t)))
	if err != nil {
		t.Fatal(err)
	}
	g, err := FromImage(Profile{Width: 620, Height: 210, Levels: 16}, img, ImageOptions{Fit: "cover"})
	if err != nil {
		t.Fatal(err)
	}
	if g.Rect.Dx() != 620 || g.Rect.Dy() != 210 {
		t.Fatalf("size %v", g.Rect)
	}
	for _, v := range g.Pix {
		if v%17 != 0 {
			t.Fatalf("pixel %d is off the 16-level palette", v)
		}
	}
}

func TestHEICWithoutConverterSaysSo(t *testing.T) {
	t.Setenv("EDISPLAY_HEIC_CONVERTER", "")
	t.Setenv("PATH", t.TempDir()) // nothing to find
	if HEIFAvailable() {
		t.Fatal("no converter should be found")
	}
	_, err := DecodeImage(bytes.NewReader(sampleHEIC(t)))
	if err == nil || !strings.Contains(err.Error(), "not a supported image") || !strings.Contains(err.Error(), "HEIC") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("EDISPLAY_HEIC_CONVERTER", "/nonexistent/magick")
	if _, err = DecodeImage(bytes.NewReader(sampleHEIC(t))); err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Fatalf("a broken converter path: %v", err)
	}
}

func TestHEICGarbageIsRefused(t *testing.T) {
	needConverter(t)
	data := append(ftyp("heic"), bytes.Repeat([]byte{0xAB}, 4096)...)
	_, err := DecodeImage(bytes.NewReader(data))
	if err == nil || !strings.Contains(err.Error(), "not a supported image") {
		t.Fatalf("garbage with a HEIC header: %v", err)
	}
}

// A converter that hangs is cut off rather than pinning the upload forever.
func TestHEICConversionTimesOut(t *testing.T) {
	slow := filepath.Join(t.TempDir(), "slow")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDISPLAY_HEIC_CONVERTER", slow)
	old := heifTimeout
	heifTimeout = 300 * time.Millisecond
	defer func() { heifTimeout = old }()
	start := time.Now()
	_, err := HEIFToPNG(context.Background(), sampleHEIC(t))
	if err == nil || !strings.Contains(err.Error(), "took too long") {
		t.Fatalf("error = %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("the hung converter was not stopped promptly (%v)", time.Since(start))
	}
}
