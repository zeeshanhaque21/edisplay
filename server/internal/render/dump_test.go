package render

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// EDISPLAY_DUMP=/some/dir go test ./internal/render -run TestDump
// writes what each profile would actually send to its panel, for eyeballing layouts.
func TestDump(t *testing.T) {
	dir := os.Getenv("EDISPLAY_DUMP")
	if dir == "" {
		t.Skip("set EDISPLAY_DUMP to write preview PNGs")
	}
	small := &Node{Type: "rows", Pad: 3, Gap: 3, Children: []Node{
		{Type: "cols", Flex: 3, Gap: 6, Children: []Node{
			{Type: "value", Entity: "sensor.temp", Label: "Living room"},
			{Type: "value", Entity: "sensor.power", Label: "Power"},
		}},
		{Type: "rule", Flex: 0.1},
		{Type: "cols", Flex: 1, Gap: 6, Children: []Node{
			{Type: "bar", Entity: "sensor.batt", Label: "Battery"},
			{Type: "clock", Time: "Mon 15:04", Align: "right"},
		}},
	}}
	tall := &Node{Type: "rows", Pad: 10, Gap: 10, Children: []Node{
		{Type: "clock", Time: "Monday 2 January", Flex: 0.6, Bold: true},
		{Type: "rule", Flex: 0.1},
		{Type: "value", Entity: "sensor.temp", Label: "Living room", Flex: 2},
		{Type: "spark", Entity: "sensor.temp", Label: "Temperature, 24h", Flex: 2},
		{Type: "bar", Entity: "sensor.batt", Label: "Battery"},
		{Type: "list", Flex: 3, Items: []Item{
			{Label: "Power", Entity: "sensor.power"},
			{Label: "Outside", Entity: "sensor.temp"},
			{Label: "Unavailable", Entity: "sensor.gone"},
		}},
		{Type: "text", Text: "Bins out tonight, then the long long text wraps", Wrap: true, Flex: 1},
	}}
	for name, root := range map[string]*Node{"weact29": small, "og": small, "nook": tall} {
		p := Builtin[name]
		p.Name = name
		_ = p.Normalize()
		res := Render(context.Background(), p, root, testData, time.Date(2026, 10, 5, 14, 30, 0, 0, time.UTC))
		// Encode as PNG so every profile is viewable, whatever its wire format.
		p.Format = "png"
		f, err := Encode(p, res.Image)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), f.Image, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
