package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// banked runs a 25 minute focus session to completion and returns the ledger entry and revision.
func banked(t *testing.T, e *ienv, clk *fakeClock) (id string, start, end time.Time, rev int64) {
	t.Helper()
	const key = "scribe-key-123456"
	_, snap := e.req(t, "GET", "/api/dashboard", key, "")
	rev = int64(snap["revision"].(float64))
	if code, out := e.req(t, "POST", "/api/dashboard/timer", key,
		fmt.Sprintf(`{"action":"start","revision":%d,"request_id":"s1","name":"Writing"}`, rev)); code != 200 {
		t.Fatalf("start = %d %v", code, out)
	}
	clk.t = clk.t.Add(26 * time.Minute) // past the planned 25
	_, out := e.req(t, "GET", "/api/dashboard", key, "")
	entries := out["focus_log"].(map[string]any)["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("expected one banked entry, got %v", entries)
	}
	m := entries[0].(map[string]any)
	start, _ = time.Parse(time.RFC3339, m["start"].(string))
	end, _ = time.Parse(time.RFC3339, m["end"].(string))
	return m["id"].(string), start, end, int64(out["revision"].(float64))
}

func TestFocusLogEditAndDeleteRoutes(t *testing.T) {
	const key = "scribe-key-123456"
	clk := &fakeClock{t: time.Date(2026, 10, 7, 15, 0, 0, 0, time.UTC)}
	e := setupInteractiveClock(t, clk)
	id, start, end, rev := banked(t, e, clk)
	path := "/api/dashboard/focus-log/" + id
	body := func(name string, s, en time.Time, req string, r int64) string {
		return fmt.Sprintf(`{"request_id":%q,"revision":%d,"name":%q,"start":%q,"end":%q}`, req, r, name,
			s.Format(time.RFC3339), en.Format(time.RFC3339))
	}

	// Needs the device key.
	if code, _ := e.req(t, "PATCH", path, "", body("x", start, end, "n1", rev)); code != http.StatusUnauthorized {
		t.Fatalf("no key = %d, want 401", code)
	}
	if code, _ := e.req(t, "DELETE", path+"?request_id=n2&revision=1", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("delete without key = %d, want 401", code)
	}

	// Rename and shorten by five minutes.
	code, out := e.req(t, "PATCH", path, key, body("Deep work", start, end.Add(-5*time.Minute), "p1", rev))
	if code != http.StatusOK {
		t.Fatalf("patch = %d %v", code, out)
	}
	entry := out["focus_log"].(map[string]any)["entries"].([]any)[0].(map[string]any)
	if entry["name"] != "Deep work" || int(entry["focused_seconds"].(float64)) != int((end.Sub(start)-5*time.Minute)/time.Second) {
		t.Fatalf("entry after edit: %v", entry)
	}
	rev = int64(out["revision"].(float64))

	// A refused edit says why, in plain words.
	code, out = e.req(t, "PATCH", path, key, body("x", start, clk.t.Add(time.Hour), "p2", rev))
	if code != http.StatusBadRequest {
		t.Fatalf("future end = %d, want 400", code)
	}
	if msg := out["error"].(map[string]any)["message"]; msg != "A session cannot end in the future" {
		t.Fatalf("message = %q", msg)
	}
	if code, _ := e.req(t, "PATCH", path, key, `{"request_id":"p3","revision":1,"name":"x","start":"nope","end":"nope"}`); code != http.StatusBadRequest {
		t.Fatalf("bad times = %d, want 400", code)
	}
	if code, _ := e.req(t, "PATCH", "/api/dashboard/focus-log/0000000000000000", key, body("x", start, end, "p4", rev)); code != http.StatusNotFound {
		t.Fatalf("unknown slice = %d, want 404", code)
	}
	if code, _ := e.req(t, "PATCH", path, key, body("x", start, end.Add(-5*time.Minute), "p5", rev-1)); code != http.StatusConflict {
		t.Fatalf("stale revision = %d, want 409", code)
	}

	// Delete needs its request id and revision, then removes the slice.
	if code, _ := e.req(t, "DELETE", path, key, ""); code != http.StatusBadRequest {
		t.Fatalf("delete without params = %d, want 400", code)
	}
	code, out = e.req(t, "DELETE", fmt.Sprintf("%s?request_id=d1&revision=%d", path, rev), key, "")
	if code != http.StatusOK {
		t.Fatalf("delete = %d %v", code, out)
	}
	if n := len(out["focus_log"].(map[string]any)["entries"].([]any)); n != 0 {
		t.Fatalf("slice still listed after delete: %d entries", n)
	}
	if code, _ := e.req(t, "DELETE", fmt.Sprintf("%s?request_id=d2&revision=%d", path, rev+1), key, ""); code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", code)
	}
}
