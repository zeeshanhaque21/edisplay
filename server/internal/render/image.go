package render

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // register decoders for image.Decode
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// ImageOptions control how an arbitrary picture is fitted to a panel.
type ImageOptions struct {
	Fit       string `json:"fit"`        // contain (default, letterboxed), cover (cropped), stretch
	Dither    string `json:"dither"`     // floyd_steinberg (default), atkinson, bayer, none
	Invert    bool   `json:"invert"`     // swap black and white
	AutoLevel *bool  `json:"auto_level"` // stretch contrast to the full range (default true)
}

const maxSourcePixels = 50_000_000

// Normalize fills defaults and validates.
func (o *ImageOptions) Normalize() error {
	if o.Fit == "" {
		o.Fit = "contain"
	}
	switch o.Fit {
	case "contain", "cover", "stretch":
	default:
		return fmt.Errorf("fit must be contain, cover or stretch")
	}
	if o.Dither == "" {
		o.Dither = "floyd_steinberg"
	}
	switch o.Dither {
	case "floyd_steinberg", "atkinson", "bayer", "none":
	default:
		return fmt.Errorf("dither must be floyd_steinberg, atkinson, bayer or none")
	}
	if o.AutoLevel == nil {
		t := true
		o.AutoLevel = &t
	}
	return nil
}

// DecodeImage decodes PNG, JPEG, GIF (first frame), BMP, TIFF, WebP or HEIC/HEIF/AVIF (converted to PNG
// first, see heic.go), refusing absurd sizes before allocating.
func DecodeImage(r io.Reader) (image.Image, error) {
	buf, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if IsHEIF(buf) {
		if buf, err = HEIFToPNG(context.Background(), buf); err != nil {
			return nil, err
		}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("not a supported image (PNG, JPEG, GIF, BMP, TIFF, WebP, HEIC): %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxSourcePixels {
		return nil, fmt.Errorf("image is %dx%d, larger than the %d megapixel limit", cfg.Width, cfg.Height, maxSourcePixels/1_000_000)
	}
	img, _, err := image.Decode(bytes.NewReader(buf))
	return img, err
}

// FromImage turns any picture into a canvas sized for profile p, already reduced to the
// panel's levels, ready for Encode.
func FromImage(p Profile, src image.Image, o ImageOptions) (*image.Gray, error) {
	if err := o.Normalize(); err != nil {
		return nil, err
	}
	g := toGray(src)
	if *o.AutoLevel {
		autoLevel(g)
	}
	out := image.NewGray(image.Rect(0, 0, p.Width, p.Height))
	for i := range out.Pix {
		out.Pix[i] = 255
	}
	sw, sh := g.Rect.Dx(), g.Rect.Dy()
	dst, srcRect := out.Bounds(), g.Bounds()
	switch o.Fit {
	case "contain":
		s := math.Min(float64(p.Width)/float64(sw), float64(p.Height)/float64(sh))
		w, h := max(1, int(math.Round(float64(sw)*s))), max(1, int(math.Round(float64(sh)*s)))
		x, y := (p.Width-w)/2, (p.Height-h)/2
		dst = image.Rect(x, y, x+w, y+h)
	case "cover":
		s := math.Max(float64(p.Width)/float64(sw), float64(p.Height)/float64(sh))
		cw, ch := int(math.Round(float64(p.Width)/s)), int(math.Round(float64(p.Height)/s))
		cw, ch = min(cw, sw), min(ch, sh)
		x, y := (sw-cw)/2, (sh-ch)/2
		srcRect = image.Rect(x, y, x+cw, y+ch)
	}
	draw.CatmullRom.Scale(out, dst, g, srcRect, draw.Src, nil)
	if o.Invert {
		for i, v := range out.Pix {
			out.Pix[i] = 255 - v
		}
	}
	reduce(out, p.Levels, o.Dither)
	return out, nil
}

// toGray flattens alpha onto white and converts to luma.
func toGray(src image.Image) *image.Gray {
	b := src.Bounds()
	g := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	draw.Draw(g, g.Bounds(), src, b.Min, draw.Over)
	return g
}

// autoLevel stretches the 1st to 99th percentile to full range, so flat photos use the panel's contrast.
func autoLevel(g *image.Gray) {
	var hist [256]int
	for _, v := range g.Pix {
		hist[v]++
	}
	total, lo, hi, acc := len(g.Pix), 0, 255, 0
	for v := 0; v < 256; v++ {
		if acc += hist[v]; acc*100 >= total {
			lo = v
			break
		}
	}
	acc = 0
	for v := 255; v >= 0; v-- {
		if acc += hist[v]; acc*100 >= total {
			hi = v
			break
		}
	}
	if hi-lo < 16 { // a near-flat image: stretching would only amplify noise
		return
	}
	for i, v := range g.Pix {
		switch {
		case int(v) <= lo:
			g.Pix[i] = 0
		case int(v) >= hi:
			g.Pix[i] = 255
		default:
			g.Pix[i] = uint8((int(v) - lo) * 255 / (hi - lo))
		}
	}
}

func levelValue(v float32, levels int) uint8 {
	idx := int(math.Round(float64(v) * float64(levels-1) / 255))
	idx = max(0, min(levels-1, idx))
	return uint8(idx * 255 / (levels - 1))
}

// reduce snaps g to `levels` values with the chosen dither. "none" leaves 1-bit profiles to Encode's threshold.
func reduce(g *image.Gray, levels int, mode string) {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	switch mode {
	case "none":
		return
	case "bayer":
		bayer := [4][4]float32{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}
		step := 255 / float32(levels-1)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*g.Stride + x
				g.Pix[i] = levelValue(float32(g.Pix[i])+((bayer[y%4][x%4]+0.5)/16-0.5)*step, levels)
			}
		}
		return
	}
	// Error diffusion over a float working copy.
	work := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			work[y*w+x] = float32(g.Pix[y*g.Stride+x])
		}
	}
	type tap struct{ dx, dy int }
	var taps []tap
	var weights []float32
	if mode == "atkinson" {
		taps = []tap{{1, 0}, {2, 0}, {-1, 1}, {0, 1}, {1, 1}, {0, 2}}
		weights = []float32{.125, .125, .125, .125, .125, .125}
	} else {
		taps = []tap{{1, 0}, {-1, 1}, {0, 1}, {1, 1}}
		weights = []float32{7. / 16, 3. / 16, 5. / 16, 1. / 16}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			old := work[y*w+x]
			q := levelValue(old, levels)
			g.Pix[y*g.Stride+x] = q
			e := old - float32(q)
			for k, t := range taps {
				nx, ny := x+t.dx, y+t.dy
				if nx >= 0 && nx < w && ny < h {
					work[ny*w+nx] += e * weights[k]
				}
			}
		}
	}
}
