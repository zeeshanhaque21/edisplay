package hass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Climate control lives beside the read/telemetry client but is deliberately
// separate from PublishState: PublishState writes a synthetic sensor into Home
// Assistant, whereas these calls invoke the climate domain services that talk
// to the physical thermostat. Conflating the two would let telemetry writes
// masquerade as device control.

// Climate modes observed on the real Nest (climate.thermostat).
const (
	ModeHeat     = "heat"
	ModeCool     = "cool"
	ModeHeatCool = "heat_cool"
	ModeOff      = "off"
)

// ClimateFeatures is the bitmask HA reports in the `supported_features`
// attribute of a climate entity.
type ClimateFeatures int

const (
	FeatureTargetTemperature ClimateFeatures = 1 << iota
	FeatureTargetTemperatureRange
	FeatureTargetHumidity
	FeatureFanMode
	FeaturePresetMode
	FeatureSwingMode
	FeatureAuxHeat
	FeatureTargetHumidityRange
	FeatureTurnOn
	FeatureTurnOff
	FeatureSwingHorizontalMode
)

// ClimateState is a point-in-time read of a climate entity, including the
// attributes used to validate a control request. It is never synthesised: a
// failed read returns an error, and callers show an unavailable state.
type ClimateState struct {
	EntityID    string          `json:"entity_id"`
	Mode        string          `json:"mode"`
	Unit        string          `json:"unit"`
	CurrentTemp *float64        `json:"current_temperature"`
	Target      *float64        `json:"target"`
	TargetLow   *float64        `json:"target_low"`
	TargetHigh  *float64        `json:"target_high"`
	MinTemp     float64         `json:"min_temp"`
	MaxTemp     float64         `json:"max_temp"`
	Step        float64         `json:"step"`
	Modes       []string        `json:"modes"`
	Features    ClimateFeatures `json:"features"`
	ObservedAt  time.Time       `json:"observed_at"`
}

// Supports reports whether the entity advertises the feature.
func (s ClimateState) Supports(f ClimateFeatures) bool { return s.Features&f != 0 }

// BoundsKnown reports whether the entity reported usable min/max limits. HA
// reports 0/0 (or omits the attributes) when it cannot supply limits; without
// real limits a setpoint cannot be validated, so callers must fail closed
// rather than send an unvalidatable temperature.
func (s ClimateState) BoundsKnown() bool { return s.MinTemp != 0 || s.MaxTemp != 0 }

// SupportsMode reports whether the entity lists the mode.
func (s ClimateState) SupportsMode(m string) bool {
	for _, x := range s.Modes {
		if x == m {
			return true
		}
	}
	return false
}

// ClimateTarget is an explicit, validated Apply request. Mode is required; the
// setpoint shape must match the mode:
//   - off: no target fields;
//   - heat / cool: exactly Target (single setpoint);
//   - heat_cool: exactly TargetLow and TargetHigh, with Low < High.
type ClimateTarget struct {
	Mode       string
	Target     *float64
	TargetLow  *float64
	TargetHigh *float64
}

// ClimateOutcome is the result of an Apply, always including a fresh readback
// and an honest pending/failed state. Applied reports whether the requested
// state was observed; it is never true merely because the service call
// returned success.
type ClimateOutcome struct {
	Requested ClimateTarget
	State     ClimateState
	// Pending means the service call was accepted but the fresh readback did
	// not yet show the requested state within the bounded retries.
	Pending bool
	// ReadbackError is set when the post-apply state could not be read at all;
	// the caller shows the last known state as stale.
	ReadbackError error
}

// ErrClimateUnavailable means the entity or integration is not configured.
var ErrClimateUnavailable = errors.New("climate entity is unavailable")

// PostInvalidateWait is how long to wait before the first readback attempt,
// giving HA a moment to reflect the service call.
var PostInvalidateWait = 400 * time.Millisecond

// ReadbackAttempts is the bounded number of fresh reads after an Apply.
var ReadbackAttempts = 4

// readbackInterval is the delay between readback attempts.
var readbackInterval = 700 * time.Millisecond

// sleep is swappable so tests do not wait.
var sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Climate reads and controls one configured climate entity. It shares the
// Client's HTTP transport, token and read cache, but its writes go to the
// service API rather than the state API.
type Climate struct {
	c        *Client
	entityID string
}

// NewClimate returns a control bound to entity, which must be the configured
// allowlisted entity. The caller supplies it from server-side configuration.
func NewClimate(c *Client, entityID string) *Climate {
	return &Climate{c: c, entityID: entityID}
}

// EntityID returns the configured entity.
func (cl *Climate) EntityID() string { return cl.entityID }

// State reads the entity freshly, bypassing the read cache. A climate read must
// never be served stale when validation or confirmation depends on it.
func (cl *Climate) State(ctx context.Context) (ClimateState, error) {
	if cl.entityID == "" {
		return ClimateState{}, ErrClimateUnavailable
	}
	b, err := cl.c.do(ctx, http.MethodGet, "/api/states/"+url.PathEscape(cl.entityID), nil, nil)
	if err != nil {
		return ClimateState{}, err
	}
	return parseClimate(cl.entityID, b, time.Now())
}

// Invalidate drops the cached entity state so a subsequent render read is
// fresh. Apply calls it before readback.
func (cl *Climate) Invalidate() { cl.c.invalidate("s:" + cl.entityID) }

// Apply validates the request against a FRESH read of the entity, then invokes
// exactly one climate service and performs a bounded fresh readback.
//
// It never repeats the service call after a timeout: a transport error could
// mean the device applied the change, so repeating risks a double action. The
// outcome reports Pending rather than success until readback confirms.
func (cl *Climate) Apply(ctx context.Context, req ClimateTarget) (ClimateOutcome, error) {
	before, err := cl.State(ctx)
	if err != nil {
		return ClimateOutcome{}, err
	}
	payload, err := validateTarget(before, req)
	if err != nil {
		return ClimateOutcome{}, err
	}

	// One service: set_hvac_mode for off (mode-only, no setpoint), otherwise
	// set_temperature with hvac_mode included only when the mode actually
	// changes. payload already holds only the allowlisted setpoint fields.
	service := "set_hvac_mode"
	body := map[string]any{"entity_id": cl.entityID, "hvac_mode": ModeOff}
	if req.Mode != ModeOff {
		service = "set_temperature"
		body = map[string]any{"entity_id": cl.entityID}
		for k, v := range payload {
			body[k] = v
		}
		if req.Mode != before.Mode {
			body["hvac_mode"] = req.Mode
		}
	}

	if _, err := cl.c.do(ctx, http.MethodPost, "/api/services/climate/"+service, nil, body); err != nil {
		// Ambiguous failure: do not retry. Surface it; the caller shows an
		// honest failure and the user may re-Apply deliberately.
		return ClimateOutcome{}, err
	}

	cl.Invalidate()
	if err := sleep(ctx, PostInvalidateWait); err != nil {
		return ClimateOutcome{}, err
	}
	return cl.confirm(ctx, req)
}

// confirm performs the bounded fresh readback. It returns Pending when the
// requested state is not observed within the attempts, and never claims
// Applied from a stale or unread state.
func (cl *Climate) confirm(ctx context.Context, req ClimateTarget) (ClimateOutcome, error) {
	out := ClimateOutcome{Requested: req}
	for i := 0; i < ReadbackAttempts; i++ {
		if i > 0 {
			if err := sleep(ctx, readbackInterval); err != nil {
				return out, err
			}
		}
		cl.Invalidate()
		st, err := cl.State(ctx)
		if err != nil {
			out.ReadbackError = err
			continue
		}
		out.State = st
		out.ReadbackError = nil
		if targetSatisfied(st, req) {
			return out, nil
		}
	}
	out.Pending = true
	return out, nil
}

// targetSatisfied reports whether a state matches a request within tolerance.
func targetSatisfied(st ClimateState, req ClimateTarget) bool {
	if st.Mode != req.Mode {
		return false
	}
	switch {
	case req.Mode == ModeOff:
		return true // mode matched above; off is mode-only
	case req.TargetLow != nil && req.TargetHigh != nil:
		return near(st.TargetLow, req.TargetLow) && near(st.TargetHigh, req.TargetHigh)
	case req.Target != nil:
		return near(st.Target, req.Target)
	}
	return false
}

func near(have *float64, want *float64) bool {
	if have == nil || want == nil {
		return false
	}
	return math.Abs(*have-*want) < 0.25
}

// validateTarget checks the request against the entity's FRESH attributes,
// returning the service payload. It rejects unsupported modes, out-of-bounds
// and wrongly-shaped setpoints, so an unsupported control is never sent.
func validateTarget(st ClimateState, req ClimateTarget) (map[string]any, error) {
	if req.Mode == "" {
		return nil, fmt.Errorf("climate: mode is required")
	}
	if !st.SupportsMode(req.Mode) {
		return nil, fmt.Errorf("climate: mode %q is not supported by %s (has %s)",
			req.Mode, st.EntityID, strings.Join(st.Modes, ","))
	}
	switch req.Mode {
	case ModeOff:
		if req.Target != nil || req.TargetLow != nil || req.TargetHigh != nil {
			return nil, fmt.Errorf("climate: off mode takes no target")
		}
		return map[string]any{}, nil
	case ModeHeatCool:
		if !st.Supports(FeatureTargetTemperatureRange) {
			return nil, fmt.Errorf("climate: %s does not support a temperature range", st.EntityID)
		}
		if req.TargetLow == nil || req.TargetHigh == nil || req.Target != nil {
			return nil, fmt.Errorf("climate: heat_cool needs both target_low and target_high")
		}
		if *req.TargetLow >= *req.TargetHigh {
			return nil, fmt.Errorf("climate: target_low must be below target_high")
		}
		if err := checkBounds(st, "target_temp_low", *req.TargetLow); err != nil {
			return nil, err
		}
		if err := checkBounds(st, "target_temp_high", *req.TargetHigh); err != nil {
			return nil, err
		}
		return map[string]any{"target_temp_low": *req.TargetLow, "target_temp_high": *req.TargetHigh}, nil
	case ModeHeat, ModeCool:
		if !st.Supports(FeatureTargetTemperature) {
			return nil, fmt.Errorf("climate: %s does not support a single target temperature", st.EntityID)
		}
		if req.Target == nil || req.TargetLow != nil || req.TargetHigh != nil {
			return nil, fmt.Errorf("climate: %s needs exactly one target temperature", req.Mode)
		}
		if err := checkBounds(st, "temperature", *req.Target); err != nil {
			return nil, err
		}
		return map[string]any{"temperature": *req.Target}, nil
	default:
		return nil, fmt.Errorf("climate: mode %q is not an allowlisted control", req.Mode)
	}
}

// checkBounds validates a setpoint against the entity's reported min/max and
// step. Bounds and step come from the live entity, never hardcoded, so an
// entity that reports different limits is honoured.
//
// Safety: when the entity reports no usable limits (both min and max are 0, as
// HA does when it cannot supply them), the value cannot be validated, so this
// fails closed rather than sending an unvalidatable setpoint. A missing step is
// not fatal - it only skips the step-multiple check, which is a rounding
// convenience rather than a safety limit.
func checkBounds(st ClimateState, field string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("climate: %s is not a finite number", field)
	}
	if !st.BoundsKnown() {
		return fmt.Errorf("climate: %s reports no temperature limits (min/max both 0); refusing to send %s %.2f", st.EntityID, field, v)
	}
	lo, hi := st.MinTemp, st.MaxTemp
	if lo > hi {
		return fmt.Errorf("climate: %s reports inverted limits %.0f..%.0f; refusing to send %s %.2f", st.EntityID, lo, hi, field, v)
	}
	if v < lo || v > hi {
		return fmt.Errorf("climate: %s %.2f outside %.0f..%.0f", field, v, lo, hi)
	}
	if st.Step > 0 {
		// Allow a tiny epsilon so a float that is 0.1-stepped does not fail.
		r := math.Abs(math.Round(v/st.Step)*st.Step - v)
		if r > 1e-6 {
			return fmt.Errorf("climate: %s %.2f is not a multiple of step %.2f", field, v, st.Step)
		}
	}
	return nil
}

// parseClimate maps the HA state JSON into a ClimateState.
func parseClimate(entityID string, b []byte, now time.Time) (ClimateState, error) {
	var raw struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return ClimateState{}, err
	}
	st := ClimateState{EntityID: entityID, Mode: raw.State, ObservedAt: now}
	a := raw.Attributes
	st.Unit = str(a["unit_of_measurement"])
	st.CurrentTemp = fptr(a["current_temperature"])
	st.Target = fptr(a["temperature"])
	st.TargetLow = fptr(a["target_temp_low"])
	st.TargetHigh = fptr(a["target_temp_high"])
	st.MinTemp = fnum(a["min_temp"])
	st.MaxTemp = fnum(a["max_temp"])
	st.Step = fnum(a["target_temp_step"])
	if st.Step == 0 {
		st.Step = fnum(a["step"])
	}
	st.Modes = strlist(a["hvac_modes"])
	st.Features = ClimateFeatures(int(fnum(a["supported_features"])))
	sort.Strings(st.Modes)
	return st, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func fnum(v any) float64 {
	f, _ := v.(float64)
	return f
}

func fptr(v any) *float64 {
	if f, ok := v.(float64); ok && !math.IsInf(f, 0) && !math.IsNaN(f) {
		return &f
	}
	return nil
}

func strlist(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
