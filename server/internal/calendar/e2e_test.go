package calendar_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"edisplay/internal/calendar"
	"edisplay/internal/hass"
)

// This file is the representative end-to-end mock: one flow that exercises a
// full calendar create/read/edit/delete, a paused-timer focus interval sync
// through the Focus Log, and a thermostat Apply with fresh readback. It runs
// entirely against local fakes; no live Google, Home Assistant or OAuth call
// is made. Run it before the broader per-package suites when changing either
// provider.

func TestRepresentativeEndToEndMock(t *testing.T) {
	// --- fake Google Calendar ---
	events := map[string]map[string]map[string]any{"primary": {}, "cal-focus": {}}
	var lastSvc map[string]any
	gmux := http.NewServeMux()
	gmux.HandleFunc("GET /users/me/calendarList", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"items": []any{
			map[string]any{"id": "primary", "summary": "Primary", "accessRole": "owner"},
			map[string]any{"id": "cal-focus", "summary": "Focus Log", "accessRole": "owner", "description": "marker: edisplayFocusLog"},
		}})
	})
	gmux.HandleFunc("GET /users/me/calendarList/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		desc := ""
		if id == "cal-focus" {
			desc = "marker: edisplayFocusLog"
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "summary": id, "accessRole": "owner", "description": desc})
	})
	gmux.HandleFunc("POST /calendars/{cal}/events", func(w http.ResponseWriter, r *http.Request) {
		cal := r.PathValue("cal")
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		id, _ := body["id"].(string)
		if id == "" {
			id = "auto-1"
		}
		if _, dup := events[cal][id]; dup {
			http.Error(w, `{"error":{"code":409}}`, 409)
			return
		}
		body["id"] = id
		body["etag"] = `"etag-` + id + `"`
		body["status"] = "confirmed"
		events[cal][id] = body
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(body)
	})
	gmux.HandleFunc("GET /calendars/{cal}/events/{id}", func(w http.ResponseWriter, r *http.Request) {
		ev := events[r.PathValue("cal")][r.PathValue("id")]
		if ev == nil {
			http.Error(w, `{"error":{"code":404}}`, 404)
			return
		}
		json.NewEncoder(w).Encode(ev)
	})
	gmux.HandleFunc("PATCH /calendars/{cal}/events/{id}", func(w http.ResponseWriter, r *http.Request) {
		cal, id := r.PathValue("cal"), r.PathValue("id")
		ev := events[cal][id]
		if ev == nil {
			http.Error(w, `{"error":{"code":404}}`, 404)
			return
		}
		if im := r.Header.Get("If-Match"); im != "" && im != ev["etag"] {
			http.Error(w, `{"error":{"code":412}}`, 412)
			return
		}
		var patch map[string]any
		json.NewDecoder(r.Body).Decode(&patch)
		ev["summary"] = patch["summary"]
		ev["description"] = patch["description"]
		ev["start"] = patch["start"]
		ev["end"] = patch["end"]
		ev["etag"] = `"etag-` + id + `-v2"`
		json.NewEncoder(w).Encode(ev)
	})
	gmux.HandleFunc("DELETE /calendars/{cal}/events/{id}", func(w http.ResponseWriter, r *http.Request) {
		cal, id := r.PathValue("cal"), r.PathValue("id")
		ev := events[cal][id]
		if ev == nil {
			http.Error(w, `{"error":{"code":404}}`, 404)
			return
		}
		if im := r.Header.Get("If-Match"); im != "" && im != ev["etag"] {
			http.Error(w, `{"error":{"code":412}}`, 412)
			return
		}
		delete(events[cal], id)
		w.WriteHeader(http.StatusNoContent)
	})
	gmux.HandleFunc("GET /calendars/{cal}/events", func(w http.ResponseWriter, r *http.Request) {
		var items []any
		for _, e := range events[r.PathValue("cal")] {
			items = append(items, e)
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	gsrv := httptest.NewServer(gmux)
	defer gsrv.Close()

	// --- fake Home Assistant climate ---
	climate := map[string]any{"state": "cool", "temperature": 79.0}
	hmux := http.NewServeMux()
	hmux.HandleFunc("GET /api/states/{id}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"entity_id": "climate.thermostat",
			"state":     climate["state"],
			"attributes": map[string]any{
				"unit_of_measurement": "°F", "current_temperature": 79.0,
				"temperature": climate["temperature"],
				"min_temp":    50, "max_temp": 90, "target_temp_step": 1,
				"hvac_modes": []string{"off", "heat", "cool", "heat_cool"}, "supported_features": 3,
			},
		})
	})
	hmux.HandleFunc("POST /api/services/climate/{svc}", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		lastSvc = body
		if m, ok := body["hvac_mode"].(string); ok {
			climate["state"] = m
		}
		if v, ok := body["temperature"].(float64); ok {
			climate["temperature"] = v
		}
		w.WriteHeader(http.StatusOK)
	})
	hsrv := httptest.NewServer(hmux)
	defer hsrv.Close()

	ctx := context.Background()
	loc, _ := time.LoadLocation("America/Los_Angeles")

	// ---- Calendar create/read/edit/delete ----
	gc, err := calendar.NewWithBase(gsrv.URL, gsrv.Client())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 6, 9, 0, 0, 0, loc)
	created, err := gc.CreateEvent(ctx, "primary", calendar.EventInput{
		Name: "Standup", Description: "<p>sync</p>", Start: start, End: start.Add(15 * time.Minute),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Description != "sync" {
		t.Fatalf("description not plain text: %q", created.Description)
	}
	read, err := gc.GetEvent(ctx, "primary", created.ID)
	if err != nil || read.Name != "Standup" {
		t.Fatalf("read: %+v %v", read, err)
	}
	edited, err := gc.UpdateEvent(ctx, "primary", read.ID, read.ETag, calendar.EventInput{
		Name: "Standup v2", Description: "updated", Start: start, End: start.Add(30 * time.Minute),
	})
	if err != nil || edited.Name != "Standup v2" {
		t.Fatalf("edit: %+v %v", edited, err)
	}
	if err := gc.DeleteEvent(ctx, "primary", edited.ID, edited.ETag); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// ---- Paused-timer focus interval sync ----
	fl := calendar.NewFocusLog(gc)
	if _, err := fl.Ensure(ctx); err != nil {
		t.Fatalf("focus log ensure: %v", err)
	}
	// Two actual running segments around a pause, as the ledger would emit.
	seg1 := calendar.FocusInterval{
		SegmentID: "3f2504e0-4f89-11d3-9a0c-0305e82c3301", Name: "Focus: spec",
		Start: start, End: start.Add(10 * time.Minute), FocusedSeconds: 600, SessionID: "s1",
	}
	seg2 := calendar.FocusInterval{
		SegmentID: "3f2504e0-4f89-11d3-9a0c-0305e82c3302", Name: "Focus: spec",
		Start: start.Add(20 * time.Minute), End: start.Add(30 * time.Minute), FocusedSeconds: 600, SessionID: "s1",
	}
	if r1, err := fl.Upsert(ctx, seg1); err != nil || !r1.Created {
		t.Fatalf("focus upsert 1: %+v %v", r1, err)
	}
	if r2, err := fl.Upsert(ctx, seg2); err != nil || !r2.Created {
		t.Fatalf("focus upsert 2: %+v %v", r2, err)
	}
	// A retry of segment 1 reconciles rather than duplicating.
	if r, err := fl.Upsert(ctx, seg1); err != nil || !r.Reconciled {
		t.Fatalf("focus upsert retry: %+v %v", r, err)
	}
	if n := len(events[fl.CalendarID()]); n != 2 {
		t.Fatalf("expected 2 distinct focus segments, got %d", n)
	}

	// ---- Thermostat Apply + readback ----
	hc := hass.New(hsrv.URL, "tok")
	cl := hass.NewClimate(hc, "climate.thermostat")
	out, err := cl.Apply(ctx, hass.ClimateTarget{Mode: hass.ModeHeat, Target: ptr(68)})
	if err != nil {
		t.Fatalf("climate apply: %v", err)
	}
	if out.Pending || out.State.Mode != "heat" || out.State.Target == nil || *out.State.Target != 68 {
		t.Fatalf("climate readback wrong: %+v", out)
	}
	if lastSvc["entity_id"] != "climate.thermostat" || lastSvc["temperature"].(float64) != 68 || lastSvc["hvac_mode"] != "heat" {
		t.Fatalf("climate service payload wrong: %+v", lastSvc)
	}
}

func ptr(v float64) *float64 { return &v }
