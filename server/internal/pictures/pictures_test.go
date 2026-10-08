package pictures

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"edisplay/internal/render"
)

// gradient is a photo-like source in a colour and size that needs real work.
func gradient(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 90, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func TestAddProducesBoxSizedSixteenLevelPNG(t *testing.T) {
	for _, fit := range []string{"cover", "contain"} {
		s, err := Open(filepath.Join(t.TempDir(), "p"))
		if err != nil {
			t.Fatal(err)
		}
		item, err := s.Add("../../etc/My Photo.jpg", gradient(900, 600), fit)
		if err != nil {
			t.Fatalf("%s: %v", fit, err)
		}
		if item.Name != "My Photo.jpg" {
			t.Fatalf("name not cleaned: %q", item.Name)
		}
		raw, err := s.PNG(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != BoxW || b.Dy() != BoxH {
			t.Fatalf("%s: size %v, want %dx%d", fit, b, BoxW, BoxH)
		}
		levels := map[uint8]bool{}
		for y := 0; y < BoxH; y++ {
			for x := 0; x < BoxW; x++ {
				v := color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y
				if v%17 != 0 {
					t.Fatalf("%s: pixel %d is off the 16-level palette", fit, v)
				}
				levels[v] = true
			}
		}
		if len(levels) < 4 {
			t.Fatalf("%s: only %d gray levels, the picture was flattened", fit, len(levels))
		}
	}
}

func TestAddRejectsGarbageAndBadFit(t *testing.T) {
	s, _ := Open(t.TempDir())
	if _, err := s.Add("x", []byte("not an image"), "cover"); err == nil || !strings.Contains(err.Error(), "not a supported image") {
		t.Fatalf("garbage: %v", err)
	}
	if _, err := s.Add("x", gradient(50, 50), "stretchy"); err == nil {
		t.Fatal("bad fit accepted")
	}
	if _, err := s.Add("x", nil, "cover"); err == nil {
		t.Fatal("empty upload accepted")
	}
	if len(s.List()) != 0 {
		t.Fatal("a rejected upload must leave nothing behind")
	}
}

func TestRemoveDeletesFileAndSurvivesRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	s, _ := Open(dir)
	a, _ := s.Add("a.jpg", gradient(100, 100), "cover")
	b, _ := s.Add("b.jpg", gradient(100, 100), "cover")

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.List(); len(got) != 2 || got[0].ID != a.ID || got[1].ID != b.ID {
		t.Fatalf("reload: %+v", got)
	}
	if err := s2.Remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.ID+".png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file still on disk after remove")
	}
	if _, err := s2.PNG(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed picture still served: %v", err)
	}
	if err := s2.Remove(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
	if err := s2.Remove("../index"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("path-like id must be rejected: %v", err)
	}
	s3, _ := Open(dir)
	if len(s3.List()) != 1 {
		t.Fatal("removal was not persisted")
	}
}

func TestPickRotatesOncePerDay(t *testing.T) {
	s, _ := Open(t.TempDir())
	if _, ok := s.Pick(time.Now()); ok {
		t.Fatal("nothing to pick from an empty collection")
	}
	var ids []string
	for i := 0; i < 3; i++ {
		it, err := s.Add("p.jpg", gradient(60, 60), "cover")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
	}
	day := time.Date(2026, 10, 7, 6, 0, 0, 0, time.UTC)
	first, _ := s.Pick(day)
	same, _ := s.Pick(day.Add(15 * time.Hour))
	if first.ID != same.ID {
		t.Fatal("the picture must not change within a day")
	}
	seen := map[string]bool{}
	for d := 0; d < 3; d++ {
		it, _ := s.Pick(day.AddDate(0, 0, d))
		seen[it.ID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("three consecutive days should show three different pictures, saw %d", len(seen))
	}
	next, _ := s.Pick(day.AddDate(0, 0, 1))
	if next.ID == first.ID {
		t.Fatal("the picture should change the next day")
	}
}

func TestCollectionIsBounded(t *testing.T) {
	s, _ := Open(t.TempDir())
	src := gradient(20, 20)
	for i := 0; i < MaxPictures; i++ {
		if _, err := s.Add("p", src, "cover"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add("p", src, "cover"); !errors.Is(err, ErrFull) {
		t.Fatalf("over the limit: %v", err)
	}
}

// HEIC uploads are converted and end up exactly like any other picture.
func TestAddAcceptsHEIC(t *testing.T) {
	if !render.HEIFAvailable() {
		t.Skip("no ImageMagick with HEIC support on this machine")
	}
	data, err := os.ReadFile(filepath.Join("..", "render", "testdata", "sample.heic"))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := Open(t.TempDir())
	item, err := s.Add("IMG_0042.HEIC", data, "cover")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.PNG(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Dx() != BoxW || img.Bounds().Dy() != BoxH {
		t.Fatalf("stored picture: %v %v", err, img)
	}
	if item.Name != "IMG_0042.HEIC" {
		t.Fatalf("name %q", item.Name)
	}
}
