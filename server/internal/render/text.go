package render

import (
	"image"
	"image/color"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

type fontKind int

const (
	kindRegular fontKind = iota
	kindBold
	kindMono
)

const (
	minPx = 6
	maxPx = 400
)

var fonts = func() [3]*opentype.Font {
	var f [3]*opentype.Font
	for i, b := range [][]byte{goregular.TTF, gobold.TTF, gomono.TTF} {
		p, err := opentype.Parse(b)
		if err != nil {
			panic(err)
		}
		f[i] = p
	}
	return f
}()

type faceKey struct {
	kind fontKind
	px   int
}

// faceCache is per render: opentype faces are not safe for concurrent use.
type faceCache map[faceKey]font.Face

func (c faceCache) get(k fontKind, px int) font.Face {
	key := faceKey{k, px}
	if f, ok := c[key]; ok {
		return f
	}
	// Hinting is deliberately none: x/image does not run TrueType bytecode.
	f, err := opentype.NewFace(fonts[k], &opentype.FaceOptions{Size: float64(px), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	c[key] = f
	return f
}

func width(f font.Face, s string) int { return font.MeasureString(f, s).Ceil() }

func lineHeight(f font.Face) int {
	m := f.Metrics()
	return (m.Ascent + m.Descent).Ceil()
}

// kindFor picks the face for a size: 1-bit panels get bold at small sizes
// because thin strokes vanish when thresholded.
func (p *painter) kindFor(st textStyle, px int) fontKind {
	switch {
	case st.mono:
		return kindMono
	case st.bold || (p.levels == 2 && px <= 12):
		return kindBold
	}
	return kindRegular
}

type textStyle struct {
	bold, mono, wrap bool
	size             int // 0 = fit the box
	align            string
}

func styleOf(n *Node) textStyle {
	return textStyle{bold: n.Bold, mono: n.Mono, wrap: n.Wrap, size: n.Size, align: n.Align}
}

// fit returns the largest size at which s fits w x h (a single line, or wrapped lines).
func (p *painter) fit(st textStyle, s string, w, h int) int {
	if st.size > 0 {
		return st.size
	}
	lo, hi := minPx, h
	if hi > maxPx {
		hi = maxPx
	}
	best := minPx
	for lo <= hi {
		mid := (lo + hi) / 2
		if p.fits(st, s, mid, w, h) {
			best, lo = mid, mid+1
		} else {
			hi = mid - 1
		}
	}
	return best
}

func (p *painter) fits(st textStyle, s string, px, w, h int) bool {
	f := p.faces.get(p.kindFor(st, px), px)
	if st.wrap {
		return len(wrapLines(f, s, w))*lineHeight(f) <= h && longestWord(f, s) <= w
	}
	return lineHeight(f) <= h && width(f, s) <= w
}

func longestWord(f font.Face, s string) int {
	m := 0
	for _, w := range strings.Fields(s) {
		if x := width(f, w); x > m {
			m = x
		}
	}
	return m
}

func wrapLines(f font.Face, s string, w int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		cur := ""
		for _, word := range strings.Fields(para) {
			next := word
			if cur != "" {
				next = cur + " " + word
			}
			if cur != "" && width(f, next) > w {
				lines = append(lines, cur)
				cur = word
			} else {
				cur = next
			}
		}
		lines = append(lines, cur)
	}
	return lines
}

// ellipsize trims s until it fits w, for text that still overflows at the minimum size.
func ellipsize(f font.Face, s string, w int) string {
	if width(f, s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		if t := strings.TrimRight(string(r), " ") + "..."; width(f, t) <= w {
			return t
		}
	}
	return "..."
}

// drawText draws s inside r, centred vertically, and returns the size used.
func (p *painter) drawText(r image.Rectangle, s string, st textStyle) int {
	if s == "" || r.Dx() <= 0 || r.Dy() <= 0 {
		return 0
	}
	px := p.fit(st, s, r.Dx(), r.Dy())
	f := p.faces.get(p.kindFor(st, px), px)
	var lines []string
	if st.wrap {
		lines = wrapLines(f, s, r.Dx())
	} else {
		lines = []string{ellipsize(f, s, r.Dx())}
	}
	lh := lineHeight(f)
	y := r.Min.Y + (r.Dy()-lh*len(lines))/2 + f.Metrics().Ascent.Ceil()
	for _, line := range lines {
		p.drawLine(f, line, r, y, st.align)
		y += lh
	}
	return px
}

func (p *painter) drawLine(f font.Face, s string, r image.Rectangle, baseline int, align string) {
	x := r.Min.X
	switch align {
	case "center":
		x += (r.Dx() - width(f, s)) / 2
	case "right":
		x = r.Max.X - width(f, s)
	}
	p.drawAt(f, s, x, baseline)
}

func (p *painter) drawAt(f font.Face, s string, x, baseline int) {
	d := &font.Drawer{
		Dst:  p.img,
		Src:  image.NewUniform(color.Gray{p.ink}),
		Face: f,
		Dot:  fixed.P(x, baseline),
	}
	d.DrawString(s)
}
