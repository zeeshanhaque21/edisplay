package hass

import (
	"context"
	"errors"

	"edisplay/internal/render"
)

// ErrNotConfigured is what Offline returns for every read.
var ErrNotConfigured = errors.New("home assistant is not configured")

// Offline is the data source when no Home Assistant is set up: static and clock widgets
// still work, anything that needs an entity shows "--".
type Offline struct{}

func (Offline) State(context.Context, string) (render.State, error) {
	return render.State{}, ErrNotConfigured
}
func (Offline) Template(context.Context, string) (string, error) { return "", ErrNotConfigured }
func (Offline) History(context.Context, string, int, int) ([]float64, error) {
	return nil, ErrNotConfigured
}
