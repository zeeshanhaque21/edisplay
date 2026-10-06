package device

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func opts() Options {
	return Options{
		Auto: true, DefaultProfile: "og", DefaultPlaylist: []string{"home"}, DefaultRefresh: 900,
		ProfileOK: func(p string) bool { return p == "og" || p == "weact29" || p == "nook" },
	}
}

func specs() []Spec {
	return []Spec{
		{ID: "kitchen", MAC: "aa-bb-cc-dd-ee-ff", Profile: "weact29", Refresh: 900, Playlist: []string{"home", "weather"}},
		{ID: "nook", MAC: "11:22:33:44:55:66", APIKey: "chosen-by-user", Profile: "nook", Refresh: 1800, Playlist: []string{"home"}},
	}
}

func TestNormalizeMAC(t *testing.T) {
	for _, in := range []string{"aa:bb:cc:dd:ee:ff", "AA-BB-CC-DD-EE-FF", "aabb.ccdd.eeff", "AABBCCDDEEFF"} {
		if got, ok := NormalizeMAC(in); !ok || got != "AA:BB:CC:DD:EE:FF" {
			t.Errorf("NormalizeMAC(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "AA:BB", "ZZ:BB:CC:DD:EE:FF", "AA:BB:CC:DD:EE:FF:00"} {
		if _, ok := NormalizeMAC(in); ok {
			t.Errorf("NormalizeMAC(%q) should fail", in)
		}
	}
}

func TestKeysPersistAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	r1, err := Open(path, specs(), opts())
	if err != nil {
		t.Fatal(err)
	}
	k1, _ := r1.ByMAC("AA:BB:CC:DD:EE:FF")
	n, _ := r1.ByMAC("11:22:33:44:55:66")
	if k1.Key == "" || n.Key != "chosen-by-user" {
		t.Fatalf("keys: generated=%q chosen=%q", k1.Key, n.Key)
	}
	r2, err := Open(path, specs(), opts())
	if err != nil {
		t.Fatal(err)
	}
	k2, _ := r2.ByMAC("AA:BB:CC:DD:EE:FF")
	if k2.Key != k1.Key || k2.Friendly != k1.Friendly {
		t.Fatalf("generated key or friendly id changed across restart: %q/%q vs %q/%q", k1.Key, k1.Friendly, k2.Key, k2.Friendly)
	}
	if d, ok := r2.ByKey("chosen-by-user"); !ok || d.ID != "nook" {
		t.Fatal("lookup by chosen key failed")
	}
	if _, ok := r2.ByKey(""); ok {
		t.Fatal("empty key must never match")
	}
}

func TestAutoRegisterPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	r1, _ := Open(path, specs(), opts())
	d, err := r1.Register("de:ad:be:ef:00:01", "weact29")
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "dev-ef0001" || d.Profile != "weact29" || !d.Auto || d.Key == "" {
		t.Fatalf("registered %+v", d)
	}
	again, _ := r1.Register("DE-AD-BE-EF-00-01", "og")
	if again.Key != d.Key {
		t.Fatal("registering the same MAC twice must return the same device")
	}
	if u, _ := r1.Register("de:ad:be:ef:00:02", "bogus-model"); u.Profile != "og" {
		t.Fatalf("unknown model should fall back to the default profile, got %q", u.Profile)
	}
	r2, _ := Open(path, specs(), opts())
	got, ok := r2.ByKey(d.Key)
	if !ok || got.ID != d.ID {
		t.Fatal("auto-registered device lost on restart")
	}
}

func TestAutoRegisterOff(t *testing.T) {
	o := opts()
	o.Auto = false
	r, _ := Open("", specs(), o)
	if _, err := r.Register("de:ad:be:ef:00:01", ""); err == nil {
		t.Fatal("unknown device must be rejected when auto_register is off")
	}
	if _, err := r.Register("aa:bb:cc:dd:ee:ff", ""); err != nil {
		t.Fatal("a configured device must still be able to set up")
	}
}

func TestPlaylistAndOverride(t *testing.T) {
	r, _ := Open("", specs(), opts())
	now := time.Now()
	var seq []string
	for i := 0; i < 4; i++ {
		s, _ := r.Next("kitchen", now)
		seq = append(seq, s)
	}
	if strings.Join(seq, ",") != "home,weather,home,weather" {
		t.Fatalf("playlist order = %v", seq)
	}
	if s, _ := r.Peek("kitchen", now); s != "weather" {
		t.Fatalf("Peek = %q, want the last shown screen and no advance", s)
	}
	r.SetOverride("kitchen", "alert", time.Minute, now)
	for i := 0; i < 2; i++ {
		if s, _ := r.Next("kitchen", now); s != "alert" {
			t.Fatalf("override ignored: %q", s)
		}
	}
	if s, _ := r.Next("kitchen", now.Add(2*time.Minute)); s != "home" {
		t.Fatalf("expired override should resume the playlist where it left off, got %q", s)
	}
	r.SetOverride("kitchen", "alert", time.Minute, now)
	r.ClearOverride("kitchen")
	if s, _ := r.Next("kitchen", now); s == "alert" {
		t.Fatal("cleared override still active")
	}
}

func TestResetIsOneShot(t *testing.T) {
	r, _ := Open("", specs(), opts())
	r.SetReset("kitchen")
	if !r.TakeReset("kitchen") || r.TakeReset("kitchen") {
		t.Fatal("reset must fire exactly once")
	}
}

func TestTelemetryAndPercentEstimate(t *testing.T) {
	r, _ := Open("", specs(), opts())
	v, rssi := 3.75, -61
	d, _ := r.Touch("kitchen", Telemetry{Volts: &v, RSSI: &rssi, FW: "0.1.0"}, time.Now())
	if d.Percent == nil || *d.Percent != 50 {
		t.Fatalf("percent from 3.75V = %v, want 50", d.Percent)
	}
	nook := 88.0
	d, _ = r.Touch("nook", Telemetry{Percent: &nook}, time.Now())
	if *d.Percent != 88 {
		t.Fatal("a reported percent must win over estimation")
	}
	if EstimatePercent(2.0, 0, 0) != 0 || EstimatePercent(5.0, 0, 0) != 100 {
		t.Fatal("estimate must clamp to 0..100")
	}
}

func TestValidation(t *testing.T) {
	bad := map[string][]Spec{
		"bad id":        {{ID: "Has Space"}},
		"duplicate id":  {{ID: "a"}, {ID: "a"}},
		"bad mac":       {{ID: "a", MAC: "nope"}},
		"duplicate mac": {{ID: "a", MAC: "aa:bb:cc:dd:ee:ff"}, {ID: "b", MAC: "AA-BB-CC-DD-EE-FF"}},
		"duplicate key": {{ID: "a", APIKey: "samesamekey"}, {ID: "b", APIKey: "samesamekey"}},
	}
	for name, s := range bad {
		if _, err := Open("", s, opts()); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestKeyNeverSerialized(t *testing.T) {
	r, _ := Open("", specs(), opts())
	b, _ := json.Marshal(r.List())
	if strings.Contains(string(b), "chosen-by-user") || strings.Contains(string(b), "api_key") {
		t.Fatalf("api key leaked in %s", b)
	}
}
