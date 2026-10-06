package hass

import (
	"context"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"

	"edisplay/internal/render"
)

// Demo is a render.Data with plausible fake values for any entity, so the whole
// pipeline can be tried (and tested) with no Home Assistant at all.
type Demo struct{}

func seed(entity string) float64 {
	h := fnv.New32a()
	h.Write([]byte(entity))
	return float64(h.Sum32()%1000) / 1000
}

func (Demo) State(_ context.Context, entity string) (render.State, error) {
	s := seed(entity)
	unit, base, span := "", 0.0, 100.0
	switch {
	case strings.Contains(entity, "temp"):
		unit, base, span = "°C", 15, 10
	case strings.Contains(entity, "power"), strings.Contains(entity, "energy"):
		unit, base, span = "W", 100, 2000
	case strings.Contains(entity, "humid"), strings.Contains(entity, "batt"):
		unit, base, span = "%", 20, 70
	}
	attrs := map[string]any{"friendly_name": entity}
	if unit != "" {
		attrs["unit_of_measurement"] = unit
	}
	return render.State{State: strconv.FormatFloat(base+s*span, 'f', 1, 64), Attrs: attrs}, nil
}

func (Demo) Template(_ context.Context, tpl string) (string, error) {
	return "demo", nil
}

func (Demo) History(_ context.Context, entity string, _ int, n int) ([]float64, error) {
	s := seed(entity)
	out := make([]float64, n)
	for i := range out {
		out[i] = 20 + 5*math.Sin(float64(i)/float64(n)*6.28*(1+s)) + 2*math.Sin(float64(i)/7)
	}
	return out, nil
}

// PublishState is a no-op: there is no Home Assistant to receive it.
func (Demo) PublishState(context.Context, string, string, map[string]any) error { return nil }

// Config returns the machine's own zone.
func (Demo) Config(context.Context) (string, error) { return time.Local.String(), nil }
