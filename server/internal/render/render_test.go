package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"
)

type fakeData struct {
	states map[string]State
	tpl    string
	hist   []float64
}

func (f fakeData) State(_ context.Context, e string) (State, error) {
	if s, ok := f.states[e]; ok {
		return s, nil
	}
	return State{}, errors.New("not found")
}
func (f fakeData) Template(context.Context, string) (string, error) { return f.tpl, nil }
func (f fakeData) History(_ context.Context, _ string, _, n int) ([]float64, error) {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.Sin(float64(i) / 10)
	}
	if f.hist != nil {
		return f.hist, nil
	}
	return out, nil
}

var testData = fakeData{
	states: map[string]State{
		"sensor.temp":  {State: "21.54", Attrs: map[string]any{"unit_of_measurement": "°C"}},
		"sensor.power": {State: "1234.5", Attrs: map[string]any{"unit_of_measurement": "W"}},
		"sensor.batt":  {State: "63", Attrs: map[string]any{"unit_of_measurement": "%"}},
		"sensor.gone":  {State: "unavailable"},
	},
	tpl: "rendered",
}

func ink(g *image.Gray, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if g.GrayAt(x, y).Y < 128 {
				n++
			}
		}
	}
	return n
}

func profile(t *testing.T, name string) Profile {
	t.Helper()
	p := Builtin[name]
	p.Name = name
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPackBitsLayout(t *testing.T) {
	g := image.NewGray(image.Rect(0, 0, 10, 2))
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	g.SetGray(0, 0, color.Gray{0}) // top-left black
	g.SetGray(9, 1, color.Gray{0}) // bottom-right black
	got := packBits(g, 128)
	want := []byte{0x7F, 0xC0, 0xFF, 0x80} // stride 2, padding bits stay 0
	if !bytes.Equal(got, want) {
		t.Fatalf("packBits = %08b, want %08b", got, want)
	}
}

func TestBMPMatchesTRMNLReferenceSize(t *testing.T) {
	// The TRMNL 800x480 reference image is 48062 bytes: 14 + 40 header + 8 palette + 48000 data.
	p := profile(t, "og")
	g := image.NewGray(image.Rect(0, 0, p.Width, p.Height))
	f, err := Encode(p, g)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Image) != 48062 {
		t.Fatalf("bmp size = %d, want 48062", len(f.Image))
	}
	if string(f.Image[:2]) != "BM" || binary.LittleEndian.Uint32(f.Image[14:]) != 40 {
		t.Fatal("bad BMP header")
	}
}

func TestBMPRowsAreBottomUp(t *testing.T) {
	p := Profile{Name: "t", Width: 8, Height: 2, Levels: 2, Format: "bmp", Raw: true}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	g := image.NewGray(image.Rect(0, 0, 8, 2))
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	g.SetGray(0, 0, color.Gray{0}) // top row, first pixel black
	f, _ := Encode(p, g)
	data := f.Image[62:]
	if data[0] != 0xFF || data[4] != 0x7F { // bottom scanline first, then top
		t.Fatalf("rows not bottom-up: % x", data)
	}
}

func TestPNG1BitRoundTrip(t *testing.T) {
	p := Profile{Name: "t", Width: 296, Height: 128, Levels: 2, Format: "png", Raw: true}
	_ = p.Normalize()
	res := Render(context.Background(), p, &Node{Type: "text", Text: "Hi", Size: 40}, testData, time.Now())
	f, err := Encode(p, res.Image)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(f.Image))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Raw) != 37*128 {
		t.Fatalf("raw len = %d", len(f.Raw))
	}
	mism := 0
	for y := 0; y < 128; y++ {
		for x := 0; x < 296; x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			white := r > 0x7FFF
			if white != bitAt(f.Raw, 37, x, y) {
				mism++
			}
		}
	}
	if mism != 0 {
		t.Fatalf("%d pixels differ between png and raw", mism)
	}
}

// GxEPD2_BW::drawPixel maps logical (x, y) to native as: rotation 1 -> (WIDTH-1-y, x),
// rotation 3 -> (y, HEIGHT-1-x), with WIDTH=128 and HEIGHT=296 for the 2.9" panel.
// Rotating the frame on the server must reproduce those mappings so firmware can write it untouched.
func TestRotateMatchesGxEPD2Rotations(t *testing.T) {
	const W, H = 296, 128
	g := image.NewGray(image.Rect(0, 0, W, H))
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			g.SetGray(x, y, color.Gray{uint8((x*7 + y*13) % 251)})
		}
	}
	r1, r3, r2 := rotate(g, 90), rotate(g, 270), rotate(g, 180)
	if r1.Rect.Dx() != 128 || r1.Rect.Dy() != 296 || r3.Rect.Dx() != 128 || r2.Rect.Dx() != W {
		t.Fatalf("dims: %v %v %v", r1.Rect, r3.Rect, r2.Rect)
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			v := g.GrayAt(x, y).Y
			if got := r1.GrayAt(127-y, x).Y; got != v {
				t.Fatalf("rotation 1: logical (%d,%d) should land at native (%d,%d)", x, y, 127-y, x)
			}
			if got := r3.GrayAt(y, 295-x).Y; got != v {
				t.Fatalf("rotation 3: logical (%d,%d) should land at native (%d,%d)", x, y, y, 295-x)
			}
			if got := r2.GrayAt(W-1-x, H-1-y).Y; got != v {
				t.Fatalf("180: (%d,%d)", x, y)
			}
		}
	}
}

func TestRawFrameIsNativeSize(t *testing.T) {
	for _, name := range []string{"weact29", "weact29_flip"} {
		p := profile(t, name)
		f, err := Encode(p, image.NewGray(image.Rect(0, 0, p.Width, p.Height)))
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Raw) != 16*296 {
			t.Fatalf("%s raw = %d bytes, want 128x296/8 = 4736", name, len(f.Raw))
		}
	}
	a, b := profile(t, "weact29"), profile(t, "weact29_flip")
	g := Render(context.Background(), a, &Node{Type: "text", Text: "Up", Size: 60}, testData, time.Now()).Image
	fa, _ := Encode(a, g)
	fb, _ := Encode(b, g)
	if fa.Hash == fb.Hash || bytes.Equal(fa.Raw, fb.Raw) {
		t.Fatal("the two mountings must produce different raw frames")
	}
}

func TestScribeProfile(t *testing.T) {
	p := profile(t, "scribe")
	if p.Width != 1860 || p.Height != 2480 || p.Levels != 16 || p.Format != "png" {
		t.Fatalf("scribe profile = %+v", p)
	}
	f, err := Encode(p, image.NewGray(image.Rect(0, 0, p.Width, p.Height)))
	if err != nil {
		t.Fatal(err)
	}
	if f.Ext != "png" || f.ContentType != "image/png" {
		t.Fatalf("scribe encoding = %s/%s", f.Ext, f.ContentType)
	}
}

func TestQuantize16(t *testing.T) {
	g := image.NewGray(image.Rect(0, 0, 256, 1))
	for x := 0; x < 256; x++ {
		g.Pix[x] = uint8(x)
	}
	q := quantize(g, 16)
	seen := map[uint8]bool{}
	for _, v := range q.Pix {
		if v%17 != 0 {
			t.Fatalf("level %d is not a multiple of 17", v)
		}
		seen[v] = true
	}
	if len(seen) != 16 {
		t.Fatalf("levels = %d, want 16", len(seen))
	}
}

func TestEncodeHashStable(t *testing.T) {
	p := profile(t, "weact29")
	root := &Node{Type: "value", Entity: "sensor.temp", Label: "Living"}
	a, _ := Encode(p, Render(context.Background(), p, root, testData, time.Now()).Image)
	b, _ := Encode(p, Render(context.Background(), p, root, testData, time.Now()).Image)
	if a.Hash != b.Hash {
		t.Fatal("same input produced different hashes")
	}
	other := &Node{Type: "value", Entity: "sensor.power"}
	c, _ := Encode(p, Render(context.Background(), p, other, testData, time.Now()).Image)
	if a.Hash == c.Hash {
		t.Fatal("different input produced the same hash")
	}
}

func TestSplitFlex(t *testing.T) {
	p := profile(t, "weact29")
	root := &Node{Type: "cols", Gap: 4, Children: []Node{
		{Type: "text", Text: "AAA", Invert: true, Flex: 1},
		{Type: "text", Text: "BBB", Invert: true, Flex: 3},
	}}
	g := Render(context.Background(), p, root, testData, time.Now()).Image
	// span = 296-4 = 292; first child gets 73 px, gap 4, second starts at 77.
	if g.GrayAt(72, 5).Y != 0 || g.GrayAt(73, 5).Y != 255 || g.GrayAt(77, 5).Y != 0 {
		t.Fatalf("split boundaries wrong: %d %d %d", g.GrayAt(72, 5).Y, g.GrayAt(73, 5).Y, g.GrayAt(77, 5).Y)
	}
}

func TestWidgetsDrawAndDegrade(t *testing.T) {
	p := profile(t, "nook")
	root := &Node{Type: "rows", Gap: 6, Children: []Node{
		{Type: "value", Entity: "sensor.temp", Label: "Living room", Flex: 2},
		{Type: "bar", Entity: "sensor.batt", Label: "Battery"},
		{Type: "spark", Entity: "sensor.temp", Label: "Temp 24h", Flex: 2},
		{Type: "list", Flex: 2, Items: []Item{
			{Label: "Power", Entity: "sensor.power"},
			{Label: "Gone", Entity: "sensor.gone"},
			{Label: "Missing", Entity: "sensor.nope"},
			{Label: "Note", Text: "{{ x }}"},
		}},
		{Type: "clock", Time: "15:04", Size: 30},
		{Type: "rule"},
	}}
	res := Render(context.Background(), p, root, testData, time.Date(2026, 10, 5, 14, 30, 0, 0, time.UTC))
	if ink(res.Image, res.Image.Bounds()) < 2000 {
		t.Fatal("expected a populated screen")
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "sensor.nope") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
}

func TestValueFormatting(t *testing.T) {
	cases := []struct{ raw, format, want string }{
		{"21.54", "", "21.5"}, {"22.0", "", "22"}, {"1234.5", "", "1235"},
		{"21.54", "%.2f", "21.54"}, {"on", "", "on"}, {"7", "%.0f%%", "7%"},
	}
	for _, c := range cases {
		if got := formatValue(c.raw, c.format); got != c.want {
			t.Errorf("formatValue(%q,%q) = %q, want %q", c.raw, c.format, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	bad := map[string]Node{
		"unknown type":    {Type: "pie"},
		"empty rows":      {Type: "rows"},
		"value no entity": {Type: "value"},
		"bad format":      {Type: "text", Text: "x", Format: "%d"},
		"bad align":       {Type: "text", Text: "x", Align: "middle"},
		"negative gap":    {Type: "rows", Gap: -1, Children: []Node{{Type: "spacer"}}},
		"empty list":      {Type: "list"},
		"bar range":       {Type: "bar", Entity: "a", Min: 5, Max: 2},
	}
	for name, n := range bad {
		n := n
		if err := n.Validate("root"); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	good := Node{Type: "rows", Children: []Node{{Type: "text", Text: "hi", Format: "%.1f"}, {Type: "spacer"}}}
	if err := good.Validate("root"); err != nil {
		t.Fatal(err)
	}
}

func TestProfileNormalize(t *testing.T) {
	bad := []Profile{
		{Name: "a", Width: 0, Height: 10},
		{Name: "b", Width: 10, Height: 10, Levels: 4},
		{Name: "c", Width: 10, Height: 10, Levels: 16, Format: "bmp"},
		{Name: "d", Width: 10, Height: 10, Levels: 16, Raw: true},
		{Name: "e", Width: 10, Height: 10, Format: "gif"},
		{Name: "f", Width: 10, Height: 10, Rotate: 45, Raw: true},
		{Name: "g", Width: 10, Height: 10, Rotate: 90},
	}
	for _, p := range bad {
		if err := p.Normalize(); err == nil {
			t.Errorf("profile %s: expected an error", p.Name)
		}
	}
}
