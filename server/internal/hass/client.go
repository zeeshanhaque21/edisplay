// Package hass is a small Home Assistant REST client: just the calls the display server needs.
package hass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"edisplay/internal/render"
)

// ErrUnauthorized is returned on 401/403. Callers must not retry it:
// Home Assistant counts every 401 toward its IP ban threshold.
var ErrUnauthorized = errors.New("home assistant rejected the access token")

const (
	stateTTL   = 15 * time.Second
	historyTTL = 5 * time.Minute
	maxBody    = 4 << 20

	authBackoff = 5 * time.Minute
)

type cacheEntry struct {
	val     any
	expires time.Time
}

// Client talks to the Home Assistant REST API with a bearer token and a short read cache.
type Client struct {
	base  string
	token string
	http  *http.Client

	mu           sync.Mutex
	cache        map[string]cacheEntry
	authBadUntil time.Time
}

// New returns a client. base is e.g. http://homeassistant.local:8123 or http://supervisor/core.
func New(base, token string) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 10 * time.Second},
		cache: map[string]cacheEntry{},
	}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	c.mu.Lock()
	blocked := time.Now().Before(c.authBadUntil)
	c.mu.Unlock()
	if blocked {
		return nil, ErrUnauthorized
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		if resp.StatusCode == http.StatusUnauthorized {
			c.mu.Lock()
			c.authBadUntil = time.Now().Add(authBackoff) // every further 401 counts toward an IP ban
			c.mu.Unlock()
		}
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%s: not found", path)
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, snippet(data))
	}
	return data, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 120 {
		s = s[:120] + "..."
	}
	return s
}

func (c *Client) cached(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok || time.Now().After(e.expires) {
		delete(c.cache, key)
		return nil, false
	}
	return e.val, true
}

func (c *Client) store(key string, v any, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) > 512 {
		c.cache = map[string]cacheEntry{}
	}
	c.cache[key] = cacheEntry{v, time.Now().Add(ttl)}
}

// invalidate drops one cached entry so the next read is fresh. Climate control
// uses it after a service call so readback is not served from the read cache.
func (c *Client) invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.cache, key)
}

// Config returns the instance time zone; it doubles as a reachability and token check.
func (c *Client) Config(ctx context.Context) (timeZone string, err error) {
	b, err := c.do(ctx, http.MethodGet, "/api/config", nil, nil)
	if err != nil {
		return "", err
	}
	var cfg struct {
		TimeZone string `json:"time_zone"`
	}
	return cfg.TimeZone, json.Unmarshal(b, &cfg)
}

// State implements render.Data.
func (c *Client) State(ctx context.Context, entity string) (render.State, error) {
	if v, ok := c.cached("s:" + entity); ok {
		return v.(render.State), nil
	}
	b, err := c.do(ctx, http.MethodGet, "/api/states/"+url.PathEscape(entity), nil, nil)
	if err != nil {
		return render.State{}, err
	}
	var s struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return render.State{}, err
	}
	st := render.State{State: s.State, Attrs: s.Attributes}
	c.store("s:"+entity, st, stateTTL)
	return st, nil
}

// Template implements render.Data using HA's own Jinja engine (needs an admin token).
func (c *Client) Template(ctx context.Context, tpl string) (string, error) {
	if v, ok := c.cached("t:" + tpl); ok {
		return v.(string), nil
	}
	b, err := c.do(ctx, http.MethodPost, "/api/template", nil, map[string]string{"template": tpl})
	if err != nil {
		return "", err
	}
	out := string(b)
	c.store("t:"+tpl, out, stateTTL)
	return out, nil
}

type sample struct {
	t time.Time
	v float64
}

// History implements render.Data: n evenly spaced samples over the last `hours`.
func (c *Client) History(ctx context.Context, entity string, hours, n int) ([]float64, error) {
	key := fmt.Sprintf("h:%s:%d:%d", entity, hours, n)
	if v, ok := c.cached(key); ok {
		return v.([]float64), nil
	}
	end := time.Now().UTC()
	start := end.Add(-time.Duration(hours) * time.Hour)
	q := url.Values{
		"filter_entity_id":         {entity},
		"end_time":                 {end.Format(time.RFC3339)},
		"minimal_response":         {""},
		"no_attributes":            {""},
		"significant_changes_only": {"0"}, // HA defaults this to true, which drops rows
	}
	b, err := c.do(ctx, http.MethodGet, "/api/history/period/"+start.Format(time.RFC3339), q, nil)
	if err != nil {
		return nil, err
	}
	pts, err := resample(b, start, end, n)
	if err != nil {
		return nil, err
	}
	c.store(key, pts, historyTTL)
	return pts, nil
}

// resample turns HA's [[{state,last_changed}...]] into n buckets, carrying the last value forward.
func resample(body []byte, start, end time.Time, n int) ([]float64, error) {
	var raw [][]struct {
		State       string    `json:"state"`
		LastChanged time.Time `json:"last_changed"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if len(raw) == 0 {
		return out, nil
	}
	var pts []sample
	for _, r := range raw[0] {
		f, err := strconv.ParseFloat(r.State, 64)
		if err != nil || math.IsInf(f, 0) {
			f = math.NaN() // unavailable, unknown, non-numeric: show a gap, not a stale value
		}
		pts = append(pts, sample{r.LastChanged, f})
	}
	span := end.Sub(start)
	j, last, have := 0, 0.0, false
	for i := range out {
		at := start.Add(span * time.Duration(i+1) / time.Duration(n))
		for j < len(pts) && !pts[j].t.After(at) {
			last, have = pts[j].v, true
			j++
		}
		if have {
			out[i] = last
		}
	}
	return out, nil
}

// PublishState writes a (non-persistent) sensor into HA. attrs must be the full set every time.
func (c *Client) PublishState(ctx context.Context, entity, state string, attrs map[string]any) error {
	_, err := c.do(ctx, http.MethodPost, "/api/states/"+url.PathEscape(entity), nil,
		map[string]any{"state": state, "attributes": attrs})
	return err
}
