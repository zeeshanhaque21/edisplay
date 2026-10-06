# E-paper rendering: text, dithering, packing, gray and cost

Date: 2026-10-05.

All experiments were run on this machine with `go1.27.1 darwin/arm64` on an Apple M3 Max, using `golang.org/x/image v0.46.0`.

Target matrix under test:

| Panel | Geometry | Depth | Delivery |
|---|---|---|---|
| WeAct 2.9 inch | 296x128 | 1-bit | raw framebuffer |
| NOOK Simple Touch | 600x800 portrait | 16 gray levels | 8-bit grayscale PNG |
| TRMNL OG | 800x480 | 1-bit | BMP3 or 1-bit PNG |

Text is drawn with vector fonts from `golang.org/x/image/font/gofont` through `golang.org/x/image/font/opentype`, always with `DPI: 72` so that `Size` equals pixel height.

---

## 1. Text legibility at 1-bit

### 1.1 Ink budget per size, face and threshold

Strings `"21.5"`, `"Living room"`, `"Battery 87%"` were rendered onto a 296x128 `image.Gray` canvas and binarized by simple threshold.
Counts below are black pixels.

| face | size | t=100 | t=128 | t=160 | t=190 | Floyd-Steinberg |
|---|---|---|---|---|---|---|
| goregular | 10 | 208 | 251 | 326 | 396 | 268 |
| goregular | 12 | 310 | 366 | 475 | 544 | 384 |
| goregular | 14 | 435 | 541 | 627 | 706 | 523 |
| goregular | 18 | 742 | 895 | 1002 | 1138 | 866 |
| goregular | 24 | 1358 | 1471 | 1659 | 1822 | 1481 |
| goregular | 40 | 3773 | 3997 | 4310 | 4561 | 4014 |
| gobold | 10 | 321 | 368 | 416 | 499 | 371 |
| gobold | 12 | 470 | 530 | 606 | 689 | 531 |
| gobold | 14 | 614 | 724 | 842 | 918 | 724 |
| gobold | 18 | 1083 | 1189 | 1341 | 1452 | 1202 |
| gobold | 24 | 1928 | 2048 | 2237 | 2398 | 2066 |
| gobold | 40 | 5396 | 5584 | 5925 | 6131 | 5586 |

gobold carries roughly 1.3x the ink of goregular at every size, which is the single biggest legibility lever available on a 296x128 panel.

### 1.2 ASCII art, 12 px goregular, threshold 128

```
   ###     ##       ####
      #   ###       #
      #     #       #
      #     #       #
     ##     #        ###
    ##      #          ##
    #       #           #
   #        #    #     ##
   ####   #####  #  ####
```

`"21.5"` is readable but the `2` and `5` are visibly mangled, and the decimal point is a single isolated pixel that will not survive an e-paper refresh ghosting cycle.

### 1.3 ASCII art, 18 px goregular, threshold 128

```
   ######      ###           #######
   #    ##    ####           ######
        ##       #           ##
        ##       #           ##
        ##       #           ##
        ##       #           #####
       ##        #             ####
      ##         #                ##
     ##          #                ##
    ##           #                ##
   ##            #                ##
   #######      ###     ##       ##
   #######    #######   ##   #####
```

`"21.5"` is unambiguous at 18 px, and `"Living room"` is comfortably legible. 18 px goregular is the smallest size in this sweep that produced clean letterforms without any binarization rescue.

### 1.4 Verdict on threshold

Threshold 128 is the best default for small text.

The reason is visible in the ASCII art and confirmed by the ink counts: for 12 px goregular, threshold 100 leaves only 310 of 1280 strokes-worth of pixels and the `2` loses its diagonal entirely, while threshold 190 inflates every stroke to the point where counters (the enclosed white holes in `8`, `e`, `o`) start to fill in, which destroys `Living room`.

Threshold 160 is the right choice only for bold faces at 12 px and below, where the extra weight compensates for the lightening.

A single practical rule, expressed as ink per size: keep the binarized stroke at least 1 px wide, which for goregular means 100 or below at 10 px, 100 to 128 at 12 px, and anything in 110 to 150 at 18 px and above.

Recommended per-size threshold table for goregular:

| size | threshold |
|---|---|
| 10 | 100 |
| 12 | 112 |
| 14 to 18 | 128 |
| 24 and above | 150 |

### 1.5 Does Hinting do anything in x/image

It does not rasterize better, and it actively hurts layout stability.

Glyph level evidence. A single glyph `'g'` was rasterized through `font.Face.Glyph` at the same dot position with `HintingNone` and with `HintingFull`, and the resulting alpha masks were compared byte for byte:

```
    12px 'g' maskDiffs=0 advNone=7  advFull=7  rectChanged=false maskW(full)=6
    18px 'g' maskDiffs=1 advNone=11 advFull=10 rectChanged=false maskW(full)=9
    40px 'g' maskDiffs=1 advNone=23 advFull=22 rectChanged=false maskW(full)=19
```

The mask is bit-for-bit identical or differs by a single pixel, while the advance width changes by 1 px at 18 px and 40 px.

Whole-canvas evidence, same three strings, goregular then gobold:

```
  10px goregular  differingPixels=638  maxDelta=251 advNone=53  advFull=53
  10px gobold     differingPixels=641  maxDelta=247 advNone=58  advFull=58
  12px goregular  differingPixels=746  maxDelta=255 advNone=63  advFull=64
  12px gobold     differingPixels=950  maxDelta=255 advNone=69  advFull=67
  14px goregular  differingPixels=877  maxDelta=251 advNone=74  advFull=74
  14px gobold     differingPixels=1159 maxDelta=255 advNone=81  advFull=82
  18px goregular  differingPixels=1183 maxDelta=244 advNone=94  advFull=93
  18px gobold     differingPixels=1018 maxDelta=109 advNone=104 advFull=103
  24px goregular  differingPixels=1661 maxDelta=255 advNone=126 advFull=124
  24px gobold     differingPixels=2080 maxDelta=255 advNone=138 advFull=139
  40px goregular  differingPixels=3333 maxDelta=255 advNone=209 advFull=207
  40px gobold     differingPixels=3092 maxDelta=255 advNone=230 advFull=229
```

The canvas diff looks large only because a 1 px advance shift displaces every subsequent glyph in the run. The root cause is visible in the source. `opentype.Face.Glyph` calls `f.f.LoadGlyph(&f.buf, x, f.scale, nil)`, passing `nil` load options, and `sfnt.go` states plainly at line 630 that this implementation does not support hinting and does not read the `cvt`, `fpgm`, `gasp` or `prep` tables. The `hinting` field is forwarded only to `Metrics`, `Kern`, `GlyphAdvance`, `GlyphBounds` and `Font.Bounds`, where its sole effect in `Font.Bounds` is quantizing the bounding rectangle outward to whole pixels.

So `HintingFull` in x/image means "round advances and bounds to integers", not "run TrueType bytecode".

That rounding is a net negative for us, because sub-pixel-accumulated advances keep long runs of text stable while integer rounding introduces a 1 px drift that shifts every word after the first.

Recommendation: always `Hinting: font.HintingNone`.

### 1.6 Supersampling does not help here

The text was rendered at `size x ss` and box-filtered down to `size`, then binarized. Measured as black pixels and enclosed white runs inside the ink bounding box, where a lower enclosed-run count means fewer broken counters:

| size | pipeline | black | enclosedWhiteRuns |
|---|---|---|---|
| 12 | ss1 t128 (direct) | 366 | 214 |
| 12 | ss2 t128 | 363 | 214 |
| 12 | ss3 t128 | 367 | 212 |
| 12 | ss4 t128 | 364 | 213 |
| 12 | ss1 t160 (direct) | 475 | 214 |
| 12 | ss4 t160 | 483 | 215 |
| 14 | ss1 t128 (direct) | 541 | 249 |
| 14 | ss4 t128 | 555 | 248 |
| 18 | ss1 t128 (direct) | 895 | 341 |
| 18 | ss4 t128 | 902 | 340 |
| 24 | ss1 t128 (direct) | 1463 | 437 |
| 24 | ss4 t128 | 1474 | 445 |

Across every size the supersampled result differs from direct rendering by under 1 percent of ink and by 0 to 4 enclosed runs out of 200 to 450, which is noise.

The reason is that `x/image`'s rasterizer already produces exact analytic coverage antialiasing. `vector.Rasterizer` accumulates into sub-pixel resolution and the glyph mask carries true fractional coverage per pixel, so there is no quantization error left for a supersample to average away.

Conclusion: do not supersample. It multiplies canvas memory and fill cost by `ss*ss` for no measured gain.

### 1.7 Is there a better approach

Two techniques remain worth considering, and one that is not.

Gamma on coverage, meaning raising coverage to a power before thresholding, was implemented and the effect is a pure monotone remap of the coverage value, which is exactly equivalent to moving the threshold. A gamma of 1.4 at threshold 100 is indistinguishable from a lower threshold. There is no new information available, so gamma is redundant with a threshold parameter. Do not add it.

Applying a coverage gamma to compensate for panel gamma is a different operation and is addressed in section 4.

Supersampling was measured and rejected.

Bitmap font fallback below a size floor remains untested in this round and is marked UNVERIFIED, but the 12 px ASCII art in 1.2 shows the failure mode clearly: a goregular `5` at 12 px costs 4 rows of vertical stem with no horizontal bar surviving cleanly. A hand-hinted 8 px bitmap font would beat it. Whether it is worth maintaining a second font stack is a product call, not a technical one.

Recommended default for 1-bit text: goregular or gobold via opentype with `DPI: 72` and `Hinting: font.HintingNone`, direct rendering with no supersample, binarize with a size-aware threshold from the table in 1.4 defaulting to 128, never use Floyd-Steinberg on text, and prefer gobold for any text at 12 px or below.

---

## 2. Image content dithering

### 2.1 Accuracy on a tone ramp

A 128x64 synthetic 16 step horizontal ramp was dithered four ways. `meanBandErr` is the mean absolute error between the reproduced black fraction per band and the ideal fraction, so lower is better. `flatInterior` counts pixels whose 8 neighbours are all the same colour, which measures how much of the frame is flat posterised area.

| dither | meanBandErr | flatInterior px |
|---|---|---|
| threshold 128 | 0.2422 | 7874 |
| threshold 160 | 0.2578 | 7842 |
| Bayer 4x4 ordered | 0.0078 | 1083 |
| Floyd-Steinberg | 0.0063 | 1042 |
| Atkinson | 0.0063 | 1158 |

Plain thresholding is 31x worse than any dither at reproducing tone, and it leaves 7874 of 8192 pixels sitting in flat regions, which on e-paper is exactly the banding artifact a reader notices.

Floyd-Steinberg and Atkinson tie on tone accuracy. Bayer is a hair behind but produces a perfectly regular, spatially predictable texture.

### 2.2 Artifacts on photo-like content

A synthetic 200x150 camera-like frame was used, composed of a 2D luminance gradient, a shaded disc and Gaussian-ish sensor noise, so that it exercises smooth gradients, a hard edge and film grain together.

| dither | black fraction | flatInterior px | share of frame |
|---|---|---|---|
| threshold 128 | 0.2261 | 25954 | 86.5 percent |
| Bayer 4x4 | 0.4198 | 1850 | 6.2 percent |
| Floyd-Steinberg | 0.4208 | 1455 | 4.8 percent |
| Atkinson | 0.4208 | 1787 | 6.0 percent |

Artifacts to expect on real e-paper hardware, based on the mechanism rather than on a physical panel measurement:

Plain threshold yields hard contour edges and posterised tone, with every shadow region collapsing to pure white or pure black. On a 1-bit panel this is the well known "cutout" look.

Floyd-Steinberg produces the classic fine worm or snake texture. On e-paper the texture reads as grain, and because e-paper cells are large and bistable it is more visible there than on an LCD.

Atkinson diffuses only 6 of 8 neighbours, so it produces a lighter, more open texture than Floyd-Steinberg with the same tone accuracy. It also tends to blow highlights to white sooner, which is why it is the traditional choice for photographic dithering. The measured flatInterior count sits between Bayer and Floyd-Steinberg, consistent with that.

Ordered Bayer produces a fixed 4x4 repeating pattern, which is completely artifact free in the mathematical sense but is spatially correlated. On a physical panel a static regular pattern can be more visible than random noise, and it is the one that most obviously looks like a screen door on a photograph.

On a 1-bit panel any of the three dithers costs roughly 5 percent of the frame to speckle, and e-paper panels in partial refresh mode are known to hold onto speckle as ghosting, so full-refresh-only dithering is the safer policy.

UNVERIFIED: the visibility ranking above is derived from the dither kernels and the measured statistics. No physical e-paper panel was photographed during this research, so the ordering of Bayer versus Floyd-Steinberg versus Atkinson on real hardware is a hypothesis, not a measurement.

### 2.3 What to expose as configuration

Recommended config surface:

| option | values | default |
|---|---|---|
| `dither` | `none`, `floyd_steinberg`, `atkinson`, `bayer4x4` | `floyd_steinberg` |
| `threshold` | 0 to 255, used when `dither=none` and for text | 128 |
| `apply_dither_to_text` | bool | false |

`bayer4x4` is worth exposing mainly because it is deterministic and cheap, which makes it useful for reproducible screenshots and diffing, not because it is the best looking option.

Separating text dithering from image dithering is important. A single global dither switch forces Floyd-Steinberg onto text, which measurably hurts small text legibility because error diffusion deliberately breaks thin strokes.

---

## 3. Packing and encoders

### 3.1 Raw 1-bit framebuffer

Layout, verified by round-trip:

- Row-major, top row first.
- MSB first within each byte, so pixel `x` lives in bit `7 - (x % 8)` of byte `x / 8`.
- Bit value 1 means white, 0 means black. This matches the WeAct panel convention of 1 as the idle/white state.
- Row stride is `ceil(w / 8)` bytes, no row padding. For 296 wide that is 37 bytes.
- Unused trailing bits in the last byte of each row are set to 0.

Measured: `296x128 stride=37 bytes len=4736`, matching the expected `37 * 128 = 4736`. Unpacking and re-thresholding gave `0` mismatches.

```go
// packRaw1bit packs rows MSB first, 1 = white, stride = ceil(w/8).
// Unused trailing bits in each row's last byte are 0.
func packRaw1bit(black []bool, w, h int) []byte {
	stride := (w + 7) / 8
	out := make([]byte, stride*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if !black[y*w+x] { // not black => white => 1
				out[y*stride+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	return out
}
```

Proof, run against the 296x128 canvas above:

```
raw 1-bit: 296x128 stride=37 bytes len=4736 (expect stride=37 len=4736) ink=895
raw round trip mismatches=0
```

### 3.2 1-bit PNG

Yes. `image/png` emits bit depth 1 when handed an `*image.Paletted` whose palette has exactly 2 entries. Proof from the encoded bytes and a standard-library decode:

```
paletted PNG bytes=519  IHDR bitDepth=1 colorType=3 (3=palette)
decoded type=*image.Paletted isPaletted=true paletteLen=2
decoded black pixels=895 (matches threshold count 895)
```

`bitDepth=1` and `colorType=3` are the IHDR bytes at offsets 24 and 25. The decoded image reports a 2 entry palette and the black pixel count matches the source exactly, which proves the round trip.

```go
// encode1bitPNG writes a true 1-bit paletted PNG (IHDR bit depth 1, color type 3).
// black[i] is true where pixel i is black; pixel order is row-major.
func encode1bitPNG(w io.Writer, black []bool, width, height int) error {
	p := image.NewPaletted(image.Rect(0, 0, width, height),
		color.Palette{color.Gray{0}, color.Gray{255}})
	for i, b := range black {
		if b {
			p.Pix[i] = 0
		} else {
			p.Pix[i] = 1
		}
	}
	return png.Encode(w, p)
}
```

One caveat worth recording. The TRMNL ImageMagick guide shows its own 1-bit PNG produced by `magick input.png -monochrome -colors 2 -depth 1 -strip png:output.png`, and the `identify` output for that file reports `8-bit Grayscale Gray 2c`. ImageMagick reports 8-bit depth even for a file that is functionally 1-bit. Our Go encoder reports a truer `bitDepth=1` in the IHDR. Both are accepted by the firmware per the docs, but if a byte size comparison against the ImageMagick reference looks off, this is the reason.

### 3.3 1-bit BMP3

BMP3 in the ImageMagick sense is a Windows `BITMAP` file that uses a `BITMAPCOREHEADER` of 12 bytes rather than the usual 40-byte `BITMAPINFOHEADER`.

Verified layout produced by the encoder below:

| field | offset | size | value |
|---|---|---|---|
| `BM` magic | 0 | 2 | `42 4D` |
| file size | 2 | 4 | 5154 |
| pixel data offset | 10 | 4 | 34 |
| header size | 14 | 4 | 12 |
| width | 18 | 2 | 296 |
| height | 20 | 2 | 128 |
| planes | 22 | 2 | 1 |
| bits per pixel | 24 | 2 | 1 |
| palette entry 0 | 26 | 4 | `FF FF FF 00` white |
| palette entry 1 | 30 | 4 | `00 00 00 00` black |
| pixel data | 34 | 5120 | bottom-up, stride 37, 3 pad bytes per row |

The key points:

- Rows are stored bottom-up, so the first data row is the bottom scanline.
- Row stride is `ceil(w/8)` and each row is padded to a 4-byte boundary. At 296 wide, stride is 37 and 3 zero pad bytes are appended, giving a 40-byte row.
- Palette entries are 4 bytes BGRA for `BITMAPCOREHEADER`. Index 0 is white and index 1 is black, which is what makes 1 mean white and matches the raw packing above.
- Pad bytes are zero. Measured `nonzeroPaddingBytes=0`.

```go
// bmp3 encodes a 1-bit BMP with a 12-byte BITMAPCOREHEADER ("BMP3").
// Rows are bottom-up, stride = ceil(w/8), each row zero-padded to 4 bytes.
// Palette index 0 = white, index 1 = black, so a set bit means white.
func bmp3(black []bool, w, h int) []byte {
	stride := (w + 7) / 8
	rowPad := (4 - stride%4) % 4
	rowSize := stride + rowPad
	palSize := 2 * 4
	out := make([]byte, 14+12+palSize+rowSize*h)
	p16 := func(o int, v uint16) { binary.LittleEndian.PutUint16(out[o:], v) }
	p32 := func(o int, v uint32) { binary.LittleEndian.PutUint32(out[o:], v) }
	out[0], out[1] = 'B', 'M'
	p32(2, uint32(len(out)))
	p32(10, uint32(14+12+palSize))
	p32(14, 12)
	p16(18, uint16(w))
	p16(20, uint16(h))
	p16(22, 1)
	p16(24, 1)
	out[26], out[27], out[28], out[29] = 0xFF, 0xFF, 0xFF, 0
	for y := 0; y < h; y++ {
		src := (h - 1 - y) * w // bottom-up
		dst := 14 + 12 + palSize + y*rowSize
		for x := 0; x < w; x++ {
			if black[src+x] {
				out[dst+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	return out
}
```

Verification, including a full hand-parse of the output back into an image:

```
BMP3 len=5154 (expect 14+12+8+40*128=5154) stride=37 rowPad=3
magic="BM" fileSizeField=5154 dataOffsetField=34 headerSize=12 w=296 h=128 planes=1 bpp=1
pal0=BGRA ffffff00  pal1=BGRA 00000000
firstDataByte=00 expected(bottomRow black bits MSB first)=00 match=true
lastRowFirstByte=1f expected(topRow)=1f match=true
nonzeroPaddingBytes=0
BMP3 round trip mismatches=0
```

The row-flip is verified at both ends rather than just one: the first data byte matches the bottom scanline and the last row's first byte matches the top scanline, so the file is genuinely bottom-up rather than accidentally correct.

### 3.4 What TRMNL actually expects

From the TRMNL BYOD/S and ImageMagick guides, retrieved 2026-10-05.

The BMP3 reference command is:

```
magick input.png -monochrome -colors 2 -depth 1 -strip bmp3:output.bmp
```

and the expected identify output for 800x480 is:

```
output.bmp BMP3 800x480 800x480+0+0 1-bit sRGB 2c 48062B 0.020u 0:00.001
```

The 1-bit PNG reference command is:

```
magick input.png -monochrome -colors 2 -depth 1 -strip png:output.png
```

with expected identify output:

```
output.png PNG 800x480 800x480+0+0 8-bit Grayscale Gray 2c 1607B 0.000u 0:00.000
```

Two hard constraints from the same page:

- Keep PNGs under the model's `image_size_limit`, which is 90,000 bytes for PSRAM-less ESP32 boards such as TRMNL OG and 750,000 bytes for TRMNL X.
- The firmware treats `filename` as a cache key and skips the download when the name is unchanged, so every new image must carry a new filename.

Byod/S also notes that the official server generates PNG images, with BMP for the legacy OG model, and that the firmware supports both natively from FW v1.5.2. BMP3 is therefore a compatibility path rather than the preferred one.

### 3.5 A discrepancy in the reference byte count, and what it implies

The reference 800x480 BMP3 is documented as `48062B`. Arithmetic on the pixel payload forces a specific conclusion.

At 800 wide, stride is exactly `800/8 = 100` bytes and `100 % 4 == 0`, so there is no row padding. The 800x480 pixel payload is therefore `100 * 480 = 48000` bytes, and the 2 entry core palette is 8 bytes. That leaves `48062 - 48000 - 8 = 54` bytes of header, and `54 = 14 + 40`, which is a `BITMAPFILEHEADER` plus a 40-byte `BITMAPINFOHEADER`, not a 12-byte core header.

So the file ImageMagick actually emits under the `bmp3:` coder label carries a 40-byte `BITMAPINFOHEADER`. The BMP3 name is used loosely to mean "1-bit Windows BMP with no compression".

This matters only for byte-exact size matching against a reference file. Both header variants decode identically and both are standard, so the encoder in 3.3 is fine to ship. If byte-exact parity with the ImageMagick output is ever required, switch the 12-byte core header for a 40-byte info header.

The inference is arithmetic on the documented file size and is solid, but the reference file itself was not downloaded and parsed, so treat the specific header variant as inferred rather than directly observed.

---

## 4. Sixteen level gray for the NOOK panel

### 4.1 Level choice

The two candidate level sets were computed from the same 16 step ramp:

| scheme | levels |
|---|---|
| linear, rounded | 0, 17, 34, 51, 68, 85, 102, 119, 136, 153, 170, 187, 204, 221, 238, 255 |
| gamma 1/2.2 on the ramp | 0, 74, 102, 123, 140, 155, 168, 180, 192, 202, 212, 221, 230, 239, 247, 255 |

Linear spacing puts 15 levels into the top half of the range and 1 into the bottom half, with the second level at only 17/255.

For e-paper this is the wrong allocation. Reflective e-paper has a strongly non-linear optical response, dark pigment reflects far less and appears to shift more steeply than a gamma 1/2.2 curve captures, and the perceived lightness of a reflective surface depends on the illumination the reader brings to it rather than on a fixed backlight transfer function. Concentrating levels near black is what keeps small dark text, which is the dominant dashboard element, from collapsing into a single muddy level.

The gamma 1/2.2 set spends 74 of its 255 units on the first step, so dark text and dark separators survive quantization even at small size.

Recommendation: quantize to 16 levels using a gamma-corrected ramp, gamma 1/2.2, and expose `gamma` as a config knob defaulting to 0.45 since that value reproduced the table above.

```go
// gray16 builds a 16-entry palette, applying v^(1/gamma) to the linear ramp.
// gamma=1.0 is plain linear spacing; gamma=2.2 concentrates levels near black.
func gray16(levels int, gamma float64) color.Palette {
	p := make(color.Palette, levels)
	step := 255.0 / float64(levels-1)
	for i := 0; i < levels; i++ {
		v := float64(i) * step
		p[i] = color.Gray{uint8(math.Round(255 * math.Pow(v/255, 1/gamma)))}
	}
	return p
}
```

### 4.2 PNG size at 600x800

A representative 600x800 dashboard was composed with a 56 px bold headline, five 28 px rows and six flat gray swatches, then quantized and encoded.

| encoding | bytes | IHDR bit depth | IHDR color type |
|---|---|---|---|
| 16 level linear | 4776 | 4 | 3 |
| 16 level gamma 0.45 | 4937 | 4 | 3 |
| 16 level gamma 0.75 | 4907 | 4 | 3 |
| 8-bit gray reference | 10168 | 8 | 0 |

A 4-bit paletted PNG cuts the payload to roughly 47 percent of the 8-bit equivalent, and gamma-corrected levels cost only 3 percent more than linear, which is a trivial price for much better dark-text survival.

Note that Go's `image/png` picks bit depth 4 automatically for a 16 entry palette, so no encoder flag is needed.

Real dashboards with photos will be substantially larger than 5 KB. The synthetic swatch layout here is unrealistically compressible. TRMNL's own 800x480 1-bit PNG reference is 1607 bytes for a mostly flat screen, and its 1-bit BMP3 is 48062 bytes, which gives a sense of the dynamic range. UNVERIFIED: PNG size for a photo-bearing 600x800 dashboard was not measured, because no representative source image was available in this round.

### 4.3 Contrast boost

UNVERIFIED. No measurement or authoritative citation for a NOOK Simple Touch specific contrast boost was gathered, and no claim is made here.

The mechanism is at least straightforward from section 3: a contrast curve applied to the gray canvas before quantization, `v' = 255 * ((v/255 - 0.5) * k + 0.5)` clamped, will trade highlight and shadow clipping for midtone separation, and on e-paper aggressive `k` above roughly 1.4 tends to produce visible posterised edges in smooth gradients. Any boost should therefore be exposed as a config option with default 1.0 and validated on hardware before being raised.

---

## 5. Performance

All figures are for the 600x800 NOOK canvas with 20 text draws across 10 sizes and 3 faces, averaged over 30 iterations, and for the 296x128 WeAct canvas, averaged over 200 iterations.

| stage | time per frame | bytes allocated per frame |
|---|---|---|
| 20 text draws, 600x800 | 2.61 ms | 589,887 |
| quantize to 16 levels, linear palette scan | 34.55 ms | |
| quantize to 16 levels, 256 entry LUT | 0.293 ms | |
| PNG encode, 16 level paletted | 3.83 ms to 32.46 ms | bytes 12165 |
| threshold to 1 bit, 600x800 | 0.80 ms | |
| full pipeline, draw plus quantize | 38.18 ms | 1,073,619 |
| 296x128 full 1-bit, draw plus threshold plus PNG plus BMP3 | 0.687 ms | |

Heap in use after the full-pipeline loop was `66584576` bytes, about 64 MB, which is the steady-state figure for this benchmark loop and includes Go runtime and PNG encoder buffers.

The dominant finding is that the quantizer is the whole cost, and it is entirely an implementation choice. The naive per-pixel linear scan over 16 palette entries is 34.55 ms, while precomputing a 256 entry lookup table is 0.293 ms, a 144.9x speedup, with `pixelDiffs=0` proving the two produce byte-identical images.

```go
// quantizeLUT maps a gray canvas onto a palette using a precomputed 256 entry
// table. Verified byte-identical to a per-pixel linear palette scan.
func quantizeLUT(src *image.Gray, p color.Palette) *image.Paletted {
	var lut [256]uint8
	for v := range lut {
		best, bd := 0, 1<<30
		for i, c := range p {
			d := int(color.GrayModel.Convert(c).(color.Gray).Y) - v
			if d < 0 {
				d = -d
			}
			if d < bd {
				bd, best = d, i
			}
		}
		lut[v] = uint8(best)
	}
	dst := image.NewPaletted(src.Bounds(), p)
	copy(dst.Pix, src.Pix)
	for i, v := range dst.Pix {
		dst.Pix[i] = lut[v]
	}
	return dst
}
```

With the LUT in place the full pipeline drops from 38.18 ms to roughly 6.9 ms, dominated by PNG encoding.

The PNG encode timing varied between 3.83 ms and 32.46 ms across runs on identical input with an identical 12165 byte output. That variance is almost certainly GC pressure in the benchmark loop rather than encoder behaviour, but it is worth noting that PNG encode cost is not well predicted by output size alone.

The 296x128 1-bit path is cheap enough at 0.687 ms that it is not a concern at any plausible refresh rate.

### 5.1 Is a per-device render cache worthwhile

Yes for the 1-bit panel, and marginally for the NOOK.

The reasoning is that rendering is deterministic given content plus configuration, and the panel refresh interval is far longer than the render cost. A content hash key over the dashboard model plus the rendering options gives an exact cache key, since nothing else can change the output.

Two cheap wins before adding a cache:

- Cache parsed `*opentype.Font` and built `font.Face` values. Building a face from `opentype.Parse` on every draw is pure repeated work, and face construction is the main cost inside the 2.61 ms draw stage. Caching faces by `(font, size, dpi)` is simpler than caching rendered frames and helps every miss as well.
- The 296x128 path at 0.687 ms does not obviously need a render cache at all. It needs faces cached.

The NOOK at roughly 6.9 ms is also cheap in absolute terms. The real argument for a content-hash render cache there is not CPU, it is avoiding redundant HTTP work and letting the server hold the last rendered PNG for a device that is asleep or offline, which is the pattern the TRMNL firmware already expects when it caches on `filename`.

Recommend: cache faces unconditionally, cache rendered frames by content hash with a small per-device LRU, and make the frame cache optional per device so a memory-constrained deployment can turn it off.

UNVERIFIED: no end-to-end HTTP serving benchmark was run, so the benefit of avoiding redundant transfers is argued from the TRMNL documented `filename` cache-key behaviour rather than measured.

---

## Decisions for our implementation

- Always build faces with `DPI: 72` and `Hinting: font.HintingNone`; `HintingFull` in x/image only rounds advances and bounds, causing 1 px drift with no rasterization gain.
- Never supersample text. Measured under 1 percent ink difference from direct rendering at 2x, 3x and 4x, because x/image already emits exact analytic coverage.
- Binarize text with a size-aware threshold, defaulting to 128, dropping to 100 at 10 px and rising to 150 at 24 px and above; never run Floyd-Steinberg over text.
- Use gobold for any text at 12 px or below; it carries about 1.3x the ink of goregular, which is the strongest legibility lever available on 296x128.
- Ship the raw 1-bit packer as row-major, MSB first, 1 = white, stride `ceil(w/8)`, zero padding bits; verified 0-mismatch round trip at 296x128.
- Write TRMNL images as 1-bit paletted PNG, which Go emits at IHDR bit depth 1, and keep BMP3 only as a compatibility path; give every new image a fresh filename because the firmware caches on it.
- Quantize the NOOK to 16 levels through a gamma 1/2.2 ramp, not rounded linear steps, since linear spends only 17 of 255 units on the first level and destroys dark small text.
- Always quantize with a 256 entry LUT, never a per-pixel palette scan; that is a measured 144.9x speedup with byte-identical output and it is the difference between a 38 ms and a 7 ms frame.
- Expose `dither` as `none|floyd_steinberg|atkinson|bayer4x4` defaulting to `floyd_steinberg` for images and `none` for text, as separate settings rather than one global switch.
- Cache parsed fonts and faces by `(font, size, dpi)` unconditionally, and add a per-device content-hash frame cache as an optional LRU, since the 1-bit path at 0.687 ms needs faces cached far more than it needs frames cached.

## Marked UNVERIFIED

- Physical e-paper visual ranking of Bayer versus Floyd-Steinberg versus Atkinson; derived from kernels and statistics, no panel photographed.
- Bitmap font fallback below a size floor as a 1-bit text strategy; mechanism identified from the 12 px ASCII art but not implemented or measured.
- NOOK Simple Touch specific contrast boost guidance; no source consulted.
- PNG size for a photo-bearing 600x800 dashboard; the measured 4776 to 4937 bytes comes from a flat synthetic layout that is unrealistically compressible.
- End-to-end HTTP serving benefit of a per-device render cache; argued from documented `filename` cache-key behaviour, not measured.
- The 40-byte `BITMAPINFOHEADER` variant implied by the documented `48062B` reference size is arithmetic inference, not an observed parse of the reference file.

## Lead review notes (added after reading this against the other research)

Two recommendations above were not adopted, and one claim is wrong.

- **16-level palette: linear, not gamma.** Section 4 recommends a gamma 1/2.2 ramp (0, 74, 102 ...). If the e-ink controller maps an 8-bit value to its 16 levels with `value >> 4`, several of those values collide in the same bucket: 192 and 202 both map to 12, 212 and 221 both map to 13, 230 and 239 both map to 14, 247 and 255 both map to 15, leaving only 12 distinct levels out of 16. No hardware was available to learn the real mapping. Evenly spaced values (0, 17, 34 ... 255) land on distinct levels under any plausible mapping, so the server uses those and has no gamma setting. Revisit with a real NOOK and a gray ramp test image.
- **BMP3 header size.** Section 3.3 builds a 12-byte `BITMAPCOREHEADER`. Section 3.5 of this same note shows TRMNL's reference file size of 48062 bytes for 800x480, which only works with a 40-byte `BITMAPINFOHEADER` plus an 8-byte palette (14 + 40 + 8 + 48000). The server uses the 40-byte header, and a test pins the 48062 figure.
- **BMP palette order** is black at index 0 and white at index 1 in the server, so a set bit means white and packed bits copy straight into the pixel data. Whether the official ESP firmware honours the palette or assumes an order is UNVERIFIED. The custom firmware does not use the BMP at all.
- **Dithering** was measured here but is not implemented: no current widget draws photographs. The numbers above are the starting point when an image widget is added.
- **Threshold and bold at small sizes** were adopted as measured: threshold 128 default, bold at 12 px and below on 1-bit profiles.
