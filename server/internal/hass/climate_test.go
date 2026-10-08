package hass

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClimate is a stateful HA climate endpoint used to prove service payloads,
// readback and honest pending/failure states.
type fakeClimate struct {
	mu         sync.Mutex
	state      string
	target     *float64
	targetLow  *float64
	targetHigh *float64
	current    float64
	// failReads makes GET /api/states return 500 for the next n reads.
	failReads int
	// failReadsAfterService makes every read after the next service call fail,
	// modelling a service success followed by a read outage.
	failReadsAfterService bool
	serviceHappened       bool
	// serviceCalls records each climate service invocation.
	serviceCalls []map[string]any
	// serviceStatus, when non-zero, is returned for the next service call.
	serviceStatus int
	// ignoreApply makes the entity not adopt the requested state, to test
	// pending readback.
	ignoreApply bool
	// applyDelayRounds delays reflecting the applied state by n readback reads.
	applyDelayRounds int
}

func newFakeClimate() *fakeClimate {
	return &fakeClimate{state: "cool", current: 79}
}

func (f *fakeClimate) snapshot() ClimateState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return climateStateFrom(f)
}

func (f *fakeClimate) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/states/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		if f.failReads > 0 {
			f.failReads--
			f.mu.Unlock()
			http.Error(w, "boom", 500)
			return
		}
		if f.failReadsAfterService && f.serviceHappened {
			f.mu.Unlock()
			http.Error(w, "boom", 500)
			return
		}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{
			"entity_id": "climate.thermostat",
			"state":     f.state,
			"attributes": map[string]any{
				"unit_of_measurement": "°F",
				"current_temperature": f.current,
				"temperature":         ptrOrNil(f.target),
				"target_temp_low":     ptrOrNil(f.targetLow),
				"target_temp_high":    ptrOrNil(f.targetHigh),
				"min_temp":            50,
				"max_temp":            90,
				"target_temp_step":    1,
				"hvac_modes":          []string{"off", "heat", "cool", "heat_cool"},
				"supported_features":  3, // TARGET_TEMPERATURE | TARGET_TEMPERATURE_RANGE
			},
		})
	})
	mux.HandleFunc("POST /api/services/climate/{svc}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.serviceCalls = append(f.serviceCalls, body)
		f.serviceHappened = true
		if f.serviceStatus != 0 {
			code := f.serviceStatus
			f.serviceStatus = 0
			http.Error(w, "fail", code)
			return
		}
		if f.applyDelayRounds > 0 {
			f.applyDelayRounds--
			w.WriteHeader(http.StatusOK)
			return
		}
		if !f.ignoreApply {
			f.applyServiceLocked(r.PathValue("svc"), body)
		}
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeClimate) applyServiceLocked(svc string, body map[string]any) {
	switch svc {
	case "set_hvac_mode":
		if m, ok := body["hvac_mode"].(string); ok {
			f.state = m
		}
	case "set_temperature":
		if m, ok := body["hvac_mode"].(string); ok {
			f.state = m
		}
		if v, ok := body["temperature"].(float64); ok {
			f.target = &v
		}
		if v, ok := body["target_temp_low"].(float64); ok {
			f.targetLow = &v
		}
		if v, ok := body["target_temp_high"].(float64); ok {
			f.targetHigh = &v
		}
	}
}

func climateStateFrom(f *fakeClimate) ClimateState {
	return ClimateState{
		EntityID: "climate.thermostat", Mode: f.state, Unit: "°F",
		CurrentTemp: &f.current, Target: f.target, TargetLow: f.targetLow, TargetHigh: f.targetHigh,
		MinTemp: 50, MaxTemp: 90, Step: 1,
		Modes:    []string{"cool", "heat", "heat_cool", "off"},
		Features: FeatureTargetTemperature | FeatureTargetTemperatureRange,
	}
}

func ptrOrNil(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func newClimate(t *testing.T, f *fakeClimate) *Climate {
	t.Helper()
	srv := f.server(t)
	c := New(srv.URL, "tok")
	return NewClimate(c, "climate.thermostat")
}

func f64(v float64) *float64 { return &v }

// fastTimings shrinks the apply readback timing for tests that do not assert on
// latency, keeping the suite quick.
func fastTimings(t *testing.T) {
	t.Helper()
	oldWait, oldInt, oldAtt := PostInvalidateWait, readbackInterval, ReadbackAttempts
	PostInvalidateWait, readbackInterval, ReadbackAttempts = 0, time.Millisecond, 3
	t.Cleanup(func() { PostInvalidateWait, readbackInterval, ReadbackAttempts = oldWait, oldInt, oldAtt })
}

func TestClimateApplySingleTarget(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	fastTimings(t)
	out, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeCool, Target: f64(77)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Pending {
		t.Fatalf("expected confirmed apply, got pending %+v", out)
	}
	if out.State.Mode != ModeCool || out.State.Target == nil || *out.State.Target != 77 {
		t.Fatalf("readback did not reflect the applied target: %+v", out.State)
	}
	// Exactly one service call, with only allowlisted fields.
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.serviceCalls) != 1 {
		t.Fatalf("expected 1 service call, got %d", len(f.serviceCalls))
	}
	call := f.serviceCalls[0]
	if call["entity_id"] != "climate.thermostat" || call["temperature"].(float64) != 77 {
		t.Fatalf("bad service payload: %+v", call)
	}
	if _, ok := call["hvac_mode"]; ok {
		t.Fatalf("no hvac_mode change was requested; payload should not include it: %+v", call)
	}
}

func TestClimateApplyModeChangeIncludesHvacMode(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	fastTimings(t)
	out, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeat, Target: f64(68)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Pending || out.State.Mode != ModeHeat {
		t.Fatalf("heat apply failed: %+v", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.serviceCalls[0]["hvac_mode"] != "heat" {
		t.Fatalf("mode change must send hvac_mode: %+v", f.serviceCalls[0])
	}
}

func TestClimateApplyHeatCoolPairedTargets(t *testing.T) {
	f := newFakeClimate()
	f.state = "heat_cool"
	cl := newClimate(t, f)
	fastTimings(t)
	out, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeatCool, TargetLow: f64(65), TargetHigh: f64(75)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Pending {
		t.Fatalf("paired apply not confirmed: %+v", out)
	}
	if out.State.TargetLow == nil || *out.State.TargetLow != 65 || out.State.TargetHigh == nil || *out.State.TargetHigh != 75 {
		t.Fatalf("paired readback wrong: %+v", out.State)
	}
}

func TestClimateApplyOffIsModeOnly(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	fastTimings(t)
	out, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeOff})
	if err != nil {
		t.Fatal(err)
	}
	if out.Pending || out.State.Mode != ModeOff {
		t.Fatalf("off apply failed: %+v", out)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	call := f.serviceCalls[0]
	if call["hvac_mode"] != "off" {
		t.Fatalf("off must call set_hvac_mode: %+v", call)
	}
	if _, ok := call["temperature"]; ok {
		t.Fatalf("off must not send a setpoint: %+v", call)
	}
}

func TestClimateRejectsUnsupportedMode(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: "dry"}); err == nil {
		t.Fatal("expected unsupported mode rejection")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.serviceCalls) != 0 {
		t.Fatalf("no service call should be made for an unsupported mode: %+v", f.serviceCalls)
	}
}

func TestClimateRejectsOutOfBounds(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeCool, Target: f64(120)}); err == nil {
		t.Fatal("expected out-of-bounds rejection")
	}
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeCool, Target: f64(40)}); err == nil {
		t.Fatal("expected below-min rejection")
	}
}

func TestClimateRejectsBadLowHighOrder(t *testing.T) {
	f := newFakeClimate()
	f.state = "heat_cool"
	cl := newClimate(t, f)
	// Low >= High is invalid.
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeatCool, TargetLow: f64(80), TargetHigh: f64(70)}); err == nil {
		t.Fatal("expected low >= high rejection")
	}
	// heat_cool with a single target is the wrong shape.
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeatCool, Target: f64(70)}); err == nil {
		t.Fatal("expected wrong-shape rejection")
	}
	// heat with paired targets is the wrong shape.
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeat, TargetLow: f64(60), TargetHigh: f64(70)}); err == nil {
		t.Fatal("expected wrong-shape rejection for single-target mode")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.serviceCalls) != 0 {
		t.Fatalf("no calls should be made for invalid payloads: %+v", f.serviceCalls)
	}
}

func TestClimateApplyInvalidatesCacheBeforeReadback(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	fastTimings(t)
	ctx := context.Background()
	// Prime the cache with the pre-apply state.
	if st, err := cl.State(ctx); err != nil || st.Mode != "cool" {
		t.Fatalf("prime read: %+v %v", st, err)
	}
	// The apply changes state; readback must not serve the cached cool mode.
	out, err := cl.Apply(ctx, ClimateTarget{Mode: ModeHeat, Target: f64(66)})
	if err != nil {
		t.Fatal(err)
	}
	if out.State.Mode != ModeHeat {
		t.Fatalf("readback served stale cache: %+v", out.State)
	}
}

func TestClimateApplyPendingWhenReadbackLags(t *testing.T) {
	f := newFakeClimate()
	f.applyDelayRounds = 99 // never reflects within the bounded retries
	cl := newClimate(t, f)
	old := ReadbackAttempts
	ReadbackAttempts = 2
	oldWait, oldInt := PostInvalidateWait, readbackInterval
	PostInvalidateWait, readbackInterval = 0, time.Millisecond
	defer func() { ReadbackAttempts = old; PostInvalidateWait, readbackInterval = oldWait, oldInt }()

	out, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeat, Target: f64(66)})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Pending {
		t.Fatalf("expected Pending when readback does not confirm, got %+v", out)
	}
}

func TestClimateApplyReadbackErrorIsHonest(t *testing.T) {
	f := newFakeClimate()
	// The service call succeeds, then every readback fails.
	cl := newClimate(t, f)
	ctx := context.Background()
	f.mu.Lock()
	f.failReadsAfterService = true
	f.mu.Unlock()
	old := ReadbackAttempts
	ReadbackAttempts = 2
	oldWait, oldInt := PostInvalidateWait, readbackInterval
	PostInvalidateWait, readbackInterval = 0, time.Millisecond
	defer func() { ReadbackAttempts = old; PostInvalidateWait, readbackInterval = oldWait, oldInt }()

	out, err := cl.Apply(ctx, ClimateTarget{Mode: ModeHeat, Target: f64(66)})
	if err != nil {
		t.Fatal(err)
	}
	if out.ReadbackError == nil {
		t.Fatalf("expected an honest readback error, got %+v", out)
	}
	if !out.Pending {
		t.Fatalf("unread state must not be reported as applied: %+v", out)
	}
}

// TestClimateApplyDoesNotRepeatAfterTimeout is the critical safety property:
// an ambiguous service failure must NOT trigger a second write.
func TestClimateApplyDoesNotRepeatAfterTimeout(t *testing.T) {
	f := newFakeClimate()
	f.serviceStatus = 504
	cl := newClimate(t, f)
	if _, err := cl.Apply(context.Background(), ClimateTarget{Mode: ModeHeat, Target: f64(66)}); err == nil {
		t.Fatal("expected the ambiguous failure to surface")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.serviceCalls) != 1 {
		t.Fatalf("ambiguous failure caused %d writes; must be exactly 1", len(f.serviceCalls))
	}
}

func TestClimateStateReadsFreshNotCached(t *testing.T) {
	f := newFakeClimate()
	cl := newClimate(t, f)
	ctx := context.Background()
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"state": f.state,
			"attributes": map[string]any{
				"unit_of_measurement": "°F", "current_temperature": 79,
				"min_temp": 50, "max_temp": 90, "target_temp_step": 1,
				"hvac_modes": []string{"off", "heat", "cool", "heat_cool"}, "supported_features": 3,
			},
		})
	}))
	defer srv.Close()
	cl2 := NewClimate(New(srv.URL, "tok"), "climate.thermostat")
	for i := 0; i < 3; i++ {
		if _, err := cl2.State(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if reads.Load() != 3 {
		t.Fatalf("climate State must bypass the read cache; got %d reads for 3 calls", reads.Load())
	}
	_ = cl
}

// TestClimateRejectsUnknownBoundsFailClosed proves a live entity that reports no
// usable temperature limits (min and max both 0, as HA does when it cannot
// supply them) is refused rather than sent an unvalidatable setpoint.
func TestClimateRejectsUnknownBoundsFailClosed(t *testing.T) {
	st := ClimateState{
		EntityID: "climate.thermostat", Mode: "cool", MinTemp: 0, MaxTemp: 0, Step: 1,
		Features: FeatureTargetTemperature, Modes: []string{"cool", "heat", "heat_cool", "off"},
	}
	if st.BoundsKnown() {
		t.Fatal("0/0 limits must be reported as unknown")
	}
	if err := checkBounds(st, "temperature", 68); err == nil {
		t.Fatal("expected fail-closed rejection when limits are unknown")
	}
	// A well-formed payload must also be refused, not just an extreme one.
	if _, err := validateTarget(st, ClimateTarget{Mode: ModeCool, Target: f64(68)}); err == nil {
		t.Fatal("expected validateTarget to fail closed with unknown bounds")
	}
}

// TestClimateRejectsInvertedLimits proves a nonsensical min>max is refused.
func TestClimateRejectsInvertedLimits(t *testing.T) {
	st := ClimateState{
		EntityID: "climate.thermostat", Mode: "cool", MinTemp: 90, MaxTemp: 50, Step: 1,
		Features: FeatureTargetTemperature, Modes: []string{"cool", "heat", "heat_cool", "off"},
	}
	if err := checkBounds(st, "temperature", 68); err == nil {
		t.Fatal("expected rejection of inverted limits")
	}
}

// TestClimateMissingStepStillValidatesBounds proves that an absent step does not
// disable bounds validation, and does not by itself make a valid setpoint fail.
func TestClimateMissingStepStillValidatesBounds(t *testing.T) {
	st := ClimateState{
		EntityID: "climate.thermostat", Mode: "cool", MinTemp: 50, MaxTemp: 90, Step: 0,
		Features: FeatureTargetTemperature, Modes: []string{"cool", "heat", "heat_cool", "off"},
	}
	if err := checkBounds(st, "temperature", 68); err != nil {
		t.Fatalf("valid setpoint with no step should pass: %v", err)
	}
	if err := checkBounds(st, "temperature", 40); err == nil {
		t.Fatal("out-of-bounds setpoint must still fail when step is absent")
	}
}

// TestClimateParseMissingLimitsIsUnknown proves parsing an entity that omits
// min/max/step yields unknown bounds so validation fails closed.
func TestClimateParseMissingLimitsIsUnknown(t *testing.T) {
	body := []byte(`{"entity_id":"climate.thermostat","state":"cool","attributes":{"hvac_modes":["cool","heat","heat_cool","off"],"supported_features":1}}`)
	st, err := parseClimate("climate.thermostat", body, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st.BoundsKnown() {
		t.Fatalf("omitted limits must be unknown, got min=%v max=%v", st.MinTemp, st.MaxTemp)
	}
	if err := checkBounds(st, "temperature", 68); err == nil {
		t.Fatal("expected fail-closed rejection after parsing missing limits")
	}
}
