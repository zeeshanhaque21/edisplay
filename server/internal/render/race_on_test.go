//go:build race

package render

// The race detector slows allocation-heavy code roughly 20x, so timing limits scale with it.
const timingScale = 25
