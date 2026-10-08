package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Go has no HEIC decoder, so HEIC and HEIF pictures are converted to PNG by
// ImageMagick (which reads them through libheif) before the normal pipeline
// sees them. The converter is looked up once per call: the EDISPLAY_HEIC_CONVERTER
// environment variable if set, else `magick` (ImageMagick 7), else `convert` (6).

const (
	heifMaxPNG    = 256 << 20 // refuse to buffer more than this much converted output
	heifLongSide  = "3000x3000>"
	heifStderrMax = 200
)

// heifTimeout bounds one conversion; a variable so tests can shorten it.
var heifTimeout = 60 * time.Second

// heifSlots serialises conversions: decoding a 12 megapixel HEIC is heavy on a small server.
var heifSlots = make(chan struct{}, 1)

// heifBrands are the ISO-BMFF major brands that mean "a HEIF still image".
var heifBrands = map[string]string{
	"heic": "heic", "heix": "heic", "heim": "heic", "heis": "heic", "hevc": "heic", "hevx": "heic",
	"hevm": "heic", "hevs": "heic", "mif1": "heic", "msf1": "heic",
	"avif": "avif", "avis": "avif",
}

// heifCoder returns the ImageMagick coder name for a HEIF/AVIF file, or "".
func heifCoder(b []byte) string {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return ""
	}
	return heifBrands[string(b[8:12])]
}

// capWriter buffers output up to max bytes and refuses the rest.
type capWriter struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.max {
		w.over = true
		return 0, errors.New("output too large")
	}
	return w.buf.Write(p)
}

func isExit(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee)
}

// HEIFAvailable reports whether a converter is installed, i.e. whether HEIC uploads can work.
func HEIFAvailable() bool {
	_, err := heifConverter()
	return err == nil
}

// IsHEIF reports whether b is a HEIC/HEIF/AVIF file.
func IsHEIF(b []byte) bool { return heifCoder(b) != "" }

func heifConverter() (string, error) {
	if p := os.Getenv("EDISPLAY_HEIC_CONVERTER"); p != "" {
		return p, nil
	}
	for _, name := range []string{"magick", "convert"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("not a supported image: HEIC conversion is not available on this server (ImageMagick with HEIC support is required)")
}

// HEIFToPNG converts one HEIC/HEIF/AVIF file to a PNG no larger than 3000 pixels on a side.
// Orientation comes from the HEIF rotation box, which libheif applies while decoding.
func HEIFToPNG(ctx context.Context, data []byte) ([]byte, error) {
	coder := heifCoder(data)
	if coder == "" {
		return nil, errors.New("not a supported image: not a HEIC file")
	}
	bin, err := heifConverter()
	if err != nil {
		return nil, err
	}
	select {
	case heifSlots <- struct{}{}:
		defer func() { <-heifSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, heifTimeout)
	defer cancel()

	// No shell and a forced input coder: the bytes can only ever be read as HEIF.
	cmd := exec.CommandContext(ctx, bin,
		"-limit", "memory", "1GiB", "-limit", "map", "2GiB", "-limit", "time", "60",
		coder+":-", "-resize", heifLongSide, "png:-")
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out := &capWriter{max: heifMaxPNG}
	cmd.Stdout = out
	// A converter that hangs is killed on timeout; WaitDelay then force-closes the pipes so
	// a child process holding them open cannot keep this call waiting.
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	png := out.buf.Bytes()
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		return nil, errors.New("not a supported image: converting this HEIC file took too long")
	case out.over:
		return nil, errors.New("not a supported image: converted HEIC picture is too large")
	case err != nil && !isExit(err): // the program could not be run at all, as opposed to failing on the file
		return nil, fmt.Errorf("not a supported image: HEIC conversion could not start: %w", err)
	case err != nil || len(png) == 0:
		msg := strings.Join(strings.Fields(stderr.String()), " ")
		if len(msg) > heifStderrMax {
			msg = msg[:heifStderrMax]
		}
		return nil, fmt.Errorf("not a supported image: this HEIC file could not be read (%s)", msg)
	}
	return png, nil
}
