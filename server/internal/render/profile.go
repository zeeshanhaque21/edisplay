package render

import "fmt"

// Profile describes one kind of display: its pixel size and how frames are encoded for it.
type Profile struct {
	Name      string `yaml:"-"`
	Width     int    `yaml:"width"`
	Height    int    `yaml:"height"`
	Levels    int    `yaml:"levels"`    // 2 (1-bit) or 16 (gray)
	Format    string `yaml:"format"`    // image_url encoding: bmp (1-bit only) or png
	Raw       bool   `yaml:"raw"`       // also publish a packed 1-bit frame (raw_url) for MCU firmware
	Rotate    int    `yaml:"rotate"`    // degrees clockwise (0, 90, 180, 270) applied to the raw frame only, to match the panel's native orientation
	Threshold int    `yaml:"threshold"` // 1-bit cutoff: gray >= threshold is white (default 128)
}

// Builtin profiles. Unknown hardware is added under `profiles:` in the config file.
var Builtin = map[string]Profile{
	// The Kindle Scribe is a 10.2" 16-level grayscale panel.
	"scribe":        {Width: 1860, Height: 2480, Levels: 16, Format: "png"},
	// The WeAct 2.9" panel is natively 128x296 portrait. Landscape content is rotated 90 degrees
	// clockwise, which is what GxEPD2 setRotation(1) does. weact29_flip is for the other mounting.
	"weact29":      {Width: 296, Height: 128, Levels: 2, Format: "bmp", Raw: true, Rotate: 90},
	"weact29_flip": {Width: 296, Height: 128, Levels: 2, Format: "bmp", Raw: true, Rotate: 270},
	"og":           {Width: 800, Height: 480, Levels: 2, Format: "bmp"},
	"nook":         {Width: 600, Height: 800, Levels: 16, Format: "png"},
}

// Normalize applies defaults and validates the profile.
func (p *Profile) Normalize() error {
	if p.Width <= 0 || p.Height <= 0 || p.Width > 4096 || p.Height > 4096 {
		return fmt.Errorf("profile %q: width and height must be 1..4096", p.Name)
	}
	if p.Levels == 0 {
		p.Levels = 2
	}
	if p.Levels != 2 && p.Levels != 16 {
		return fmt.Errorf("profile %q: levels must be 2 or 16", p.Name)
	}
	if p.Format == "" {
		p.Format = "png"
	}
	if p.Format != "png" && p.Format != "bmp" {
		return fmt.Errorf("profile %q: format must be png or bmp", p.Name)
	}
	if p.Format == "bmp" && p.Levels != 2 {
		return fmt.Errorf("profile %q: bmp format needs levels: 2", p.Name)
	}
	if p.Raw && p.Levels != 2 {
		return fmt.Errorf("profile %q: raw needs levels: 2", p.Name)
	}
	switch p.Rotate {
	case 0, 90, 180, 270:
	default:
		return fmt.Errorf("profile %q: rotate must be 0, 90, 180 or 270", p.Name)
	}
	if p.Rotate != 0 && !p.Raw {
		return fmt.Errorf("profile %q: rotate only applies to the raw frame, set raw: true", p.Name)
	}
	if p.Threshold == 0 {
		p.Threshold = 128
	}
	if p.Threshold < 1 || p.Threshold > 255 {
		return fmt.Errorf("profile %q: threshold must be 1..255", p.Name)
	}
	return nil
}
