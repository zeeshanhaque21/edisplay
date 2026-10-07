// Package weather reads current conditions from Open-Meteo (no API key). It is
// the dashboard's weather source: a failed or slow upstream never fails the
// dashboard, the caller shows an explicit unavailable state instead.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	defaultBase = "https://api.open-meteo.com"
	cacheTTL    = 10 * time.Minute
	staleLimit  = 2 * time.Hour
)

// Options configures a Client. BaseURL exists so tests can use a fake server.
type Options struct {
	Latitude  float64
	Longitude float64
	Label     string
	// Unit is "F" (default) or "C".
	Unit    string
	BaseURL string
	HTTP    *http.Client
	Now     func() time.Time
}

// Reading is the dashboard weather section.
type Reading struct {
	Status      string  `json:"status"`
	Location    string  `json:"location"`
	Temperature float64 `json:"temperature"`
	Unit        string  `json:"unit"`
	Condition   string  `json:"condition"`
	High        float64 `json:"high"`
	Low         float64 `json:"low"`
}

type Client struct {
	opt Options
	mu  sync.Mutex
	got time.Time
	cur Reading
}

func New(o Options) (*Client, error) {
	if o.Latitude < -90 || o.Latitude > 90 || o.Longitude < -180 || o.Longitude > 180 {
		return nil, errors.New("weather: latitude/longitude out of range")
	}
	if o.Unit == "" {
		o.Unit = "F"
	}
	if o.Unit != "F" && o.Unit != "C" {
		return nil, errors.New("weather: unit must be F or C")
	}
	if o.BaseURL == "" {
		o.BaseURL = defaultBase
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 8 * time.Second}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Client{opt: o}, nil
}

// Read returns cached conditions while fresh, refreshes otherwise, and serves
// the last good reading for up to two hours when the upstream is down.
func (c *Client) Read(ctx context.Context) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.opt.Now()
	if !c.got.IsZero() && now.Sub(c.got) < cacheTTL {
		return c.cur, nil
	}
	r, err := c.fetch(ctx)
	if err != nil {
		if !c.got.IsZero() && now.Sub(c.got) < staleLimit {
			return c.cur, nil
		}
		return nil, err
	}
	c.cur, c.got = r, now
	return r, nil
}

func (c *Client) fetch(ctx context.Context) (Reading, error) {
	q := url.Values{}
	q.Set("latitude", fmt.Sprintf("%.4f", c.opt.Latitude))
	q.Set("longitude", fmt.Sprintf("%.4f", c.opt.Longitude))
	q.Set("current", "temperature_2m,weather_code")
	q.Set("daily", "temperature_2m_max,temperature_2m_min")
	q.Set("forecast_days", "1")
	q.Set("timezone", "auto")
	if c.opt.Unit == "F" {
		q.Set("temperature_unit", "fahrenheit")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.opt.BaseURL+"/v1/forecast?"+q.Encode(), nil)
	if err != nil {
		return Reading{}, err
	}
	resp, err := c.opt.HTTP.Do(req)
	if err != nil {
		return Reading{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Reading{}, fmt.Errorf("weather: upstream status %d", resp.StatusCode)
	}
	var body struct {
		Current struct {
			Temperature *float64 `json:"temperature_2m"`
			Code        int      `json:"weather_code"`
		} `json:"current"`
		Daily struct {
			Max []float64 `json:"temperature_2m_max"`
			Min []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Reading{}, fmt.Errorf("weather: decode: %w", err)
	}
	if body.Current.Temperature == nil {
		return Reading{}, errors.New("weather: upstream returned no current temperature")
	}
	r := Reading{
		Status:      "ok",
		Location:    c.opt.Label,
		Temperature: *body.Current.Temperature,
		Unit:        c.opt.Unit,
		Condition:   condition(body.Current.Code),
	}
	if len(body.Daily.Max) > 0 && len(body.Daily.Min) > 0 {
		r.High, r.Low = body.Daily.Max[0], body.Daily.Min[0]
	}
	return r, nil
}

// condition maps a WMO weather code to a short label.
func condition(code int) string {
	switch {
	case code == 0:
		return "Clear"
	case code <= 2:
		return "Partly cloudy"
	case code == 3:
		return "Overcast"
	case code == 45 || code == 48:
		return "Fog"
	case code >= 51 && code <= 57:
		return "Drizzle"
	case code >= 61 && code <= 67, code >= 80 && code <= 82:
		return "Rain"
	case code >= 71 && code <= 77, code == 85 || code == 86:
		return "Snow"
	case code >= 95:
		return "Thunderstorm"
	}
	return ""
}
