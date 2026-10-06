package hass

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fakeHA(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if r.Header.Get("Authorization") != "Bearer good" {
				http.Error(w, "nope", http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/config", auth(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"time_zone":"Europe/London"}`))
	}))
	mux.HandleFunc("GET /api/states/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "sensor.missing" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"state":"21.5","attributes":{"unit_of_measurement":"°C"}}`))
	}))
	mux.HandleFunc("POST /api/template", auth(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["template"] == "{{ broken" {
			http.Error(w, `{"message":"TemplateSyntaxError"}`, http.StatusBadRequest)
			return
		}
		w.Write([]byte("hello"))
	}))
	mux.HandleFunc("GET /api/history/period/{start}", auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("filter_entity_id") != "sensor.t" || q.Get("significant_changes_only") != "0" {
			http.Error(w, "bad query", 400)
			return
		}
		start, _ := time.Parse(time.RFC3339, r.PathValue("start"))
		row := func(d time.Duration, s string) string {
			return `{"state":"` + s + `","last_changed":"` + start.Add(d).Format(time.RFC3339) + `"}`
		}
		w.Write([]byte(`[[` + row(time.Hour+time.Minute, "10") + `,` + row(2*time.Hour+time.Minute, "unavailable") + `,` + row(3*time.Hour+time.Minute, "30") + `]]`))
	}))
	var posted map[string]any
	mux.HandleFunc("POST /api/states/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&posted)
		w.WriteHeader(http.StatusCreated)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestStateCachedAndErrors(t *testing.T) {
	var hits atomic.Int32
	c := New(fakeHA(t, &hits).URL, "good")
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		st, err := c.State(ctx, "sensor.t")
		if err != nil || st.State != "21.5" || st.Attrs["unit_of_measurement"] != "°C" {
			t.Fatalf("State = %+v, %v", st, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream call (cached), got %d", hits.Load())
	}
	if _, err := c.State(ctx, "sensor.missing"); err == nil {
		t.Fatal("expected not found")
	}
}

func TestUnauthorizedBacksOff(t *testing.T) {
	var hits atomic.Int32
	c := New(fakeHA(t, &hits).URL, "bad")
	for i := 0; i < 5; i++ {
		if _, err := c.State(context.Background(), "sensor.t"); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("err = %v", err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("a rejected token was retried %d times; HA would ban us", hits.Load())
	}
}

func TestTemplateAndError(t *testing.T) {
	var hits atomic.Int32
	c := New(fakeHA(t, &hits).URL, "good")
	if out, err := c.Template(context.Background(), "{{ x }}"); err != nil || out != "hello" {
		t.Fatalf("Template = %q, %v", out, err)
	}
	if _, err := c.Template(context.Background(), "{{ broken"); err == nil {
		t.Fatal("expected template error")
	}
}

func TestHistoryResamplesAndSkipsUnavailable(t *testing.T) {
	var hits atomic.Int32
	c := New(fakeHA(t, &hits).URL, "good")
	pts, err := c.History(context.Background(), "sensor.t", 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	// 4h window, 4 buckets sampled at +1h, +2h, +3h, +4h. Samples: 10 at +1h01, unavailable at +2h01
	// (must show as a gap, not a carried-over 10), 30 at +3h01.
	if !math.IsNaN(pts[0]) || pts[1] != 10 || !math.IsNaN(pts[2]) || pts[3] != 30 {
		t.Fatalf("pts = %v", pts)
	}
}

func TestPublishAndConfig(t *testing.T) {
	var hits atomic.Int32
	c := New(fakeHA(t, &hits).URL, "good")
	if err := c.PublishState(context.Background(), "sensor.edisplay_k_battery", "87", map[string]any{"unit_of_measurement": "%"}); err != nil {
		t.Fatal(err)
	}
	if tz, err := c.Config(context.Background()); err != nil || tz != "Europe/London" {
		t.Fatalf("Config = %q, %v", tz, err)
	}
}
