package render

import (
	"context"
	"fmt"
	"regexp"
)

// State is the subset of a Home Assistant entity state the widgets use.
type State struct {
	State string
	Attrs map[string]any
}

// Data supplies live values to widgets. The hass package implements it.
type Data interface {
	State(ctx context.Context, entity string) (State, error)
	// Template renders a Home Assistant Jinja template and returns plain text.
	Template(ctx context.Context, tpl string) (string, error)
	// History returns n evenly spaced samples over the last `hours`, NaN where unknown.
	History(ctx context.Context, entity string, hours, n int) ([]float64, error)
}

// Node is one element of a screen layout. Containers (rows, cols) split their
// box by Flex; every other Type is a widget drawn into its box.
type Node struct {
	Type     string  `yaml:"type,omitempty"`
	Flex     float64 `yaml:"flex,omitempty"`   // share of the parent box (default 1)
	Gap      int     `yaml:"gap,omitempty"`    // pixels between children (containers)
	Pad      int     `yaml:"pad,omitempty"`    // inner padding in pixels
	Border   bool    `yaml:"border,omitempty"` // 1px frame around the box
	Invert   bool    `yaml:"invert,omitempty"` // white ink on a black box
	Children []Node  `yaml:"children,omitempty"`

	Text      string  `yaml:"text,omitempty"`      // text, label override; may contain {{ HA templates }}
	Entity    string  `yaml:"entity,omitempty"`    // HA entity id
	Attribute string  `yaml:"attribute,omitempty"` // read this attribute instead of the state
	Label     string  `yaml:"label,omitempty"`
	Unit      string  `yaml:"unit,omitempty"`   // default: the entity's unit_of_measurement
	Format    string  `yaml:"format,omitempty"` // printf verb for numeric values, e.g. "%.1f"
	Time      string  `yaml:"time,omitempty"`   // clock: Go time layout (default 15:04)
	Size      int     `yaml:"size,omitempty"`   // font px; 0 fits the box
	Bold      bool    `yaml:"bold,omitempty"`
	Mono      bool    `yaml:"mono,omitempty"`
	Wrap      bool    `yaml:"wrap,omitempty"`
	Align     string  `yaml:"align,omitempty"` // left | center | right
	Min       float64 `yaml:"min,omitempty"`   // bar scale
	Max       float64 `yaml:"max,omitempty"`
	Hours     int     `yaml:"hours,omitempty"` // spark window (default 24)
	Items     []Item  `yaml:"items,omitempty"` // list rows
}

// Item is one row of a list widget.
type Item struct {
	Label     string `yaml:"label,omitempty"`
	Text      string `yaml:"text,omitempty"`
	Entity    string `yaml:"entity,omitempty"`
	Attribute string `yaml:"attribute,omitempty"`
	Unit      string `yaml:"unit,omitempty"`
	Format    string `yaml:"format,omitempty"`
}

// formatRe allows exactly one float verb, so Sprintf on a float64 can never emit %!d(...).
var formatRe = regexp.MustCompile(`^[^%]*%[-+ 0]?[0-9]*(\.[0-9]+)?[feEgG][^%]*$`)

func checkFormat(f string) error {
	if f != "" && !formatRe.MatchString(f) {
		return fmt.Errorf("format %q must contain one float verb such as %%.1f", f)
	}
	return nil
}

var knownTypes = map[string]bool{
	"rows": true, "cols": true, "text": true, "value": true, "bar": true,
	"spark": true, "list": true, "clock": true, "rule": true, "spacer": true,
}

// Validate checks the tree so config mistakes fail at startup, not on a sleeping device.
func (n *Node) Validate(path string) error {
	if !knownTypes[n.Type] {
		return fmt.Errorf("%s: unknown type %q", path, n.Type)
	}
	switch n.Align {
	case "", "left", "center", "right":
	default:
		return fmt.Errorf("%s: align must be left, center or right", path)
	}
	if n.Flex < 0 || n.Gap < 0 || n.Pad < 0 || n.Size < 0 || n.Hours < 0 {
		return fmt.Errorf("%s: flex, gap, pad, size and hours must not be negative", path)
	}
	if err := checkFormat(n.Format); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	switch n.Type {
	case "rows", "cols":
		if len(n.Children) == 0 {
			return fmt.Errorf("%s: %s needs children", path, n.Type)
		}
		for i := range n.Children {
			if err := n.Children[i].Validate(fmt.Sprintf("%s.children[%d]", path, i)); err != nil {
				return err
			}
		}
	case "text":
		if n.Text == "" && n.Entity == "" {
			return fmt.Errorf("%s: text needs text or entity", path)
		}
	case "value", "bar", "spark":
		if n.Entity == "" {
			return fmt.Errorf("%s: %s needs entity", path, n.Type)
		}
		if n.Type == "bar" && n.Max != 0 && n.Max <= n.Min {
			return fmt.Errorf("%s: bar max must be greater than min", path)
		}
	case "list":
		if len(n.Items) == 0 {
			return fmt.Errorf("%s: list needs items", path)
		}
		for i, it := range n.Items {
			if it.Text == "" && it.Entity == "" {
				return fmt.Errorf("%s.items[%d]: needs text or entity", path, i)
			}
			if err := checkFormat(it.Format); err != nil {
				return fmt.Errorf("%s.items[%d]: %w", path, i, err)
			}
		}
	}
	return nil
}
