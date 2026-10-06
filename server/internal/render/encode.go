package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

// Frame is one encoded screen, ready to serve.
type Frame struct {
	Image       []byte // body for image_url
	ContentType string
	Ext         string // bmp | png
	Raw         []byte // packed 1-bit (see packBits); nil unless the profile asks for it
	Preview     []byte // PNG of exactly what the panel shows, in logical orientation, for emulators
	Hash        string // content hash, used as the TRMNL "filename" cache key
}

// Encode quantizes g for profile p and encodes it.
func Encode(p Profile, g *image.Gray) (*Frame, error) {
	if g.Rect.Dx() != p.Width || g.Rect.Dy() != p.Height {
		return nil, fmt.Errorf("canvas %dx%d does not match profile %q %dx%d", g.Rect.Dx(), g.Rect.Dy(), p.Name, p.Width, p.Height)
	}
	sum := sha256.New()
	f := &Frame{Ext: p.Format}

	if p.Levels == 2 {
		bits := packBits(g, uint8(p.Threshold))
		sum.Write(bits)
		if p.Raw {
			f.Raw = packBits(rotate(g, p.Rotate), uint8(p.Threshold))
			fmt.Fprintf(sum, "rot%d", p.Rotate)
		}
		switch p.Format {
		case "bmp":
			f.Image, f.ContentType = bmp1(bits, p.Width, p.Height), "image/bmp"
			pv, err := png1(bits, p.Width, p.Height)
			if err != nil {
				return nil, err
			}
			f.Preview = pv
		default:
			b, err := png1(bits, p.Width, p.Height)
			if err != nil {
				return nil, err
			}
			f.Image, f.ContentType, f.Preview = b, "image/png", b
		}
	} else {
		q := quantize(g, p.Levels)
		sum.Write(q.Pix)
		var buf bytes.Buffer
		if err := png.Encode(&buf, q); err != nil {
			return nil, err
		}
		f.Image, f.ContentType, f.Preview = buf.Bytes(), "image/png", buf.Bytes()
	}
	fmt.Fprintf(sum, "%s%d%d", p.Format, p.Width, p.Height)
	f.Hash = hex.EncodeToString(sum.Sum(nil))[:12]
	return f, nil
}

// packBits packs g row-major, MSB first, 1 = white, stride ceil(w/8), zero padding bits.
// This is the layout the firmware streams straight into the e-paper controller.
func packBits(g *image.Gray, threshold uint8) []byte {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	stride := (w + 7) / 8
	out := make([]byte, stride*h)
	for y := 0; y < h; y++ {
		row := g.Pix[y*g.Stride : y*g.Stride+w]
		for x, v := range row {
			if v >= threshold {
				out[y*stride+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	return out
}

// rotate returns g turned clockwise by deg (0, 90, 180, 270). 90 and 270 swap width and height.
func rotate(g *image.Gray, deg int) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	if deg == 0 {
		return g
	}
	var out *image.Gray
	if deg == 180 {
		out = image.NewGray(image.Rect(0, 0, w, h))
	} else {
		out = image.NewGray(image.Rect(0, 0, h, w))
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := g.Pix[y*g.Stride+x]
			switch deg {
			case 90:
				out.Pix[x*out.Stride+(h-1-y)] = v
			case 180:
				out.Pix[(h-1-y)*out.Stride+(w-1-x)] = v
			case 270:
				out.Pix[(w-1-x)*out.Stride+y] = v
			}
		}
	}
	return out
}

func bitAt(bits []byte, stride, x, y int) bool {
	return bits[y*stride+x/8]&(0x80>>uint(x%8)) != 0
}

// bmp1 writes a 1-bit BMP (BMP3: 40 byte BITMAPINFOHEADER, 2 entry palette,
// bottom-up rows padded to 4 bytes). Palette index 1 is white so packed bits map straight through.
func bmp1(bits []byte, w, h int) []byte {
	stride := (w + 7) / 8
	rowSize := (stride + 3) &^ 3
	const dataOff = 14 + 40 + 8
	out := make([]byte, dataOff+rowSize*h)
	le := binary.LittleEndian
	out[0], out[1] = 'B', 'M'
	le.PutUint32(out[2:], uint32(len(out)))
	le.PutUint32(out[10:], dataOff)
	le.PutUint32(out[14:], 40)
	le.PutUint32(out[18:], uint32(w))
	le.PutUint32(out[22:], uint32(h))
	le.PutUint16(out[26:], 1)
	le.PutUint16(out[28:], 1)
	le.PutUint32(out[34:], uint32(rowSize*h))
	le.PutUint32(out[38:], 2835)
	le.PutUint32(out[42:], 2835)
	le.PutUint32(out[46:], 2)
	le.PutUint32(out[50:], 2)
	// palette: [0] black, [1] white (BGRA)
	out[58], out[59], out[60] = 0xFF, 0xFF, 0xFF
	for y := 0; y < h; y++ {
		copy(out[dataOff+y*rowSize:], bits[(h-1-y)*stride:(h-y)*stride])
	}
	return out
}

func png1(bits []byte, w, h int) ([]byte, error) {
	img := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	stride := (w + 7) / 8
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if bitAt(bits, stride, x, y) {
				img.Pix[y*img.Stride+x] = 1
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// quantize snaps g to `levels` evenly spaced gray values (0, 17, ..., 255 for 16).
// Evenly spaced values survive any 8-bit to 4-bit mapping the e-ink controller uses.
func quantize(g *image.Gray, levels int) *image.Gray {
	var lut [256]uint8
	for v := range lut {
		l := (v*(levels-1) + 127) / 255
		lut[v] = uint8(l * 255 / (levels - 1))
	}
	out := image.NewGray(g.Rect)
	for y := 0; y < g.Rect.Dy(); y++ {
		src := g.Pix[y*g.Stride : y*g.Stride+g.Rect.Dx()]
		dst := out.Pix[y*out.Stride : y*out.Stride+g.Rect.Dx()]
		for x, v := range src {
			dst[x] = lut[v]
		}
	}
	return out
}
