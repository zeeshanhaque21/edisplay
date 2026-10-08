package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fake(t *testing.T, calls *int32, fail *atomic.Bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if r.URL.Query().Get("temperature_unit") != "fahrenheit" {
			t.Errorf("unit not requested: %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"current":{"temperature_2m":71.6,"weather_code":2},"daily":{"temperature_2m_max":[80.1],"temperature_2m_min":[58.2]}}`))
	}))
}

func TestReadCachesAndServesStale(t *testing.T) {
	var calls int32
	var fail atomic.Bool
	srv := fake(t, &calls, &fail)
	defer srv.Close()
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	c, err := New(Options{Latitude: 40.71, Longitude: -74.0, Label: "Springfield", BaseURL: srv.URL, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := v.(Reading)
	if r.Status != "ok" || r.Temperature != 71.6 || r.Location != "Springfield" || r.Condition != "Partly cloudy" || r.High != 80.1 || r.Low != 58.2 {
		t.Fatalf("bad reading: %+v", r)
	}
	now = now.Add(5 * time.Minute)
	c.Read(context.Background())
	if calls != 1 {
		t.Fatalf("cache miss within TTL: %d calls", calls)
	}
	fail.Store(true)
	now = now.Add(20 * time.Minute)
	if _, err := c.Read(context.Background()); err != nil {
		t.Fatalf("stale reading not served while upstream down: %v", err)
	}
	now = now.Add(3 * time.Hour)
	if _, err := c.Read(context.Background()); err == nil {
		t.Fatal("expected error once the reading is too old")
	}
}

func TestNewRejectsBadInput(t *testing.T) {
	if _, err := New(Options{Latitude: 91}); err == nil {
		t.Fatal("latitude 91 accepted")
	}
	if _, err := New(Options{Unit: "K"}); err == nil {
		t.Fatal("unit K accepted")
	}
}
