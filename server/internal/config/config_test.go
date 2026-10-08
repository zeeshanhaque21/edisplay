package config

import (
	"strings"
	"testing"
)

func mustParse(t *testing.T, y string) *Config {
	t.Helper()
	c, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func wantErr(t *testing.T, y, contains string) {
	t.Helper()
	_, err := Parse([]byte(y))
	if err == nil {
		t.Fatalf("expected an error containing %q", contains)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error %q does not contain %q", err, contains)
	}
}

const minimal = `
homeassistant: {demo: true}
screens:
  home: {root: {type: text, text: hi}}
`

func TestExampleConfigLoads(t *testing.T) {
	c, err := Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Devices) != 2 || len(c.Screens) != 2 || !c.HA.Demo {
		t.Fatalf("unexpected example config: %d devices, %d screens", len(c.Devices), len(c.Screens))
	}
	if root, _, _ := c.Layout("home", "nook"); root.Children[0].Type != "clock" {
		t.Fatal("nook should get its portrait variant")
	}
	if root, _, _ := c.Layout("home", "weact29"); root.Children[0].Type != "cols" {
		t.Fatal("weact29 should get the default layout")
	}
}

func TestDefaults(t *testing.T) {
	c := mustParse(t, minimal)
	if c.Listen != ":8080" || c.DefaultProfile != "og" || c.DefaultRefresh != 900 || !c.AutoRegister {
		t.Fatalf("defaults wrong: %+v", c)
	}
	if len(c.DefaultPlaylist) != 1 || c.DefaultPlaylist[0] != "home" {
		t.Fatalf("default playlist = %v", c.DefaultPlaylist)
	}
	for _, p := range []string{"weact29", "og", "nook", "scribe"} {
		if _, ok := c.AllProfiles[p]; !ok {
			t.Errorf("missing builtin profile %s", p)
		}
	}
}

func TestEnvExpansion(t *testing.T) {
	t.Setenv("EDISPLAY_TEST_TOKEN", "s3cret-value")
	c := mustParse(t, minimal+"admin_token: ${EDISPLAY_TEST_TOKEN}\n")
	if c.AdminToken != "s3cret-value" {
		t.Fatalf("admin_token = %q", c.AdminToken)
	}
	wantErr(t, minimal+"admin_token: ${EDISPLAY_DEFINITELY_UNSET}\n", "EDISPLAY_DEFINITELY_UNSET")
}

func TestEnvExpansionIgnoresComments(t *testing.T) {
	t.Setenv("EDISPLAY_TEST_TOKEN", "abc")
	y := minimal + "# token: ${NOT_SET_ANYWHERE}\nadmin_token: ${EDISPLAY_TEST_TOKEN} # ${ALSO_NOT_SET}\ntimezone: UTC\n"
	c := mustParse(t, y)
	if c.AdminToken != "abc" {
		t.Fatalf("admin_token = %q", c.AdminToken)
	}
	// a # inside quotes is data, not a comment
	c = mustParse(t, "homeassistant: {demo: true}\nscreens: {home: {root: {type: text, text: 'Room #1 ${EDISPLAY_TEST_TOKEN}'}}}\n")
	if got := c.Screens["home"].Root.Text; got != "Room #1 abc" {
		t.Fatalf("text = %q", got)
	}
}

func TestRejectsMistakes(t *testing.T) {
	cases := map[string]struct{ yaml, want string }{
		"typo in key":         {minimal + "lissten: ':9'\n", "lissten"},
		"no screens":          {"homeassistant: {demo: true}\n", "at least one screen"},
		"loopback base":       {minimal + "base_url: http://localhost:8080\n", "LAN address"},
		"base without scheme": {minimal + "base_url: 192.168.1.5:8080\n", "base_url"},
		"token missing":       {"homeassistant: {url: 'http://ha:8123'}\nscreens: {home: {root: {type: text, text: hi}}}\n", "token"},
		"bad node":            {"homeassistant: {demo: true}\nscreens: {a: {root: {type: pie}}}\n", "unknown type"},
		"unknown profile":     {minimal + "devices: [{id: a, profile: nope}]\n", "unknown profile"},
		"unknown screen":      {minimal + "devices: [{id: a, playlist: [ghost]}]\n", "unknown screen"},
		"refresh too low":     {minimal + "devices: [{id: a, refresh: 5}]\n", "refresh"},
		"short api key":       {minimal + "devices: [{id: a, api_key: abc}]\n", "api_key"},
		"variant profile":     {"homeassistant: {demo: true}\nscreens: {a: {root: {type: spacer}, variants: {zzz: {type: spacer}}}}\n", "unknown profile"},
		"bad custom profile":  {minimal + "profiles: {x: {width: 10, height: 10, levels: 16, format: bmp}}\n", "bmp"},
		"bad timezone":        {minimal + "timezone: Mars/Olympus\n", "timezone"},
		"default profile":     {minimal + "default_profile: nope\n", "default_profile"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) { wantErr(t, c.yaml, c.want) })
	}
}

func TestDeviceDefaultsAndCustomProfile(t *testing.T) {
	c := mustParse(t, minimal+`
profiles:
  ws42: {width: 400, height: 300, raw: true, format: bmp}
devices:
  - {id: a, profile: ws42}
`)
	d := c.Devices[0]
	if d.Refresh != 900 || len(d.Playlist) != 1 {
		t.Fatalf("device defaults not applied: %+v", d)
	}
	p := c.AllProfiles["ws42"]
	if p.Levels != 2 || p.Threshold != 128 || p.Name != "ws42" {
		t.Fatalf("custom profile not normalized: %+v", p)
	}
}

func TestSupervisorTokenAutoConfig(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "tok")
	c := mustParse(t, "screens: {home: {root: {type: text, text: hi}}}\n")
	if c.HA.URL != "http://supervisor/core" || c.HA.Token != "tok" {
		t.Fatalf("add-on auto config failed: %+v", c.HA)
	}
}

func TestEmptyFile(t *testing.T) {
	wantErr(t, "", "at least one screen")
}

func TestInteractiveDefaultsDisabled(t *testing.T) {
	c := mustParse(t, minimal)
	if c.Interactive.Enabled {
		t.Fatal("interactive must be disabled by default")
	}
	if c.IsInteractiveDevice("scribe") {
		t.Fatal("no device is interactive while disabled")
	}
}

func TestInteractiveValidation(t *testing.T) {
	base := minimal + "interactive:\n  enabled: true\n  devices: [scribe]\n  timezone: America/Los_Angeles\n"
	if c := mustParse(t, base); !c.IsInteractiveDevice("scribe") || c.IsInteractiveDevice("other") {
		t.Fatal("allowlist not enforced")
	}
	if c := mustParse(t, base); c.Interactive.Loc == nil || c.Interactive.Loc.String() != "America/Los_Angeles" {
		t.Fatalf("interactive timezone not resolved: %v", c.Interactive.Loc)
	}
	if c := mustParse(t, base+"  calendars: [primary]\n"); !c.CalendarAllowed("primary") || c.CalendarAllowed("hidden") {
		t.Fatal("calendar allowlist not enforced")
	}
	// Every error case must carry a real timezone so the intended check is the
	// one that fires, not the timezone guard.
	tz := "  timezone: America/Los_Angeles\n"
	wantErr(t, minimal+"interactive: {enabled: true}\n", "devices is empty")
	wantErr(t, minimal+"interactive: {enabled: true, devices: [scribe]}\n", "timezone is empty")
	wantErr(t, minimal+"interactive: {enabled: true, devices: [scribe], timezone: Local}\n", "real IANA zone")
	wantErr(t, minimal+"interactive: {enabled: true, devices: [scribe], timezone: Mars/Olympus}\n", "timezone")
	wantErr(t, minimal+"interactive:\n  enabled: true\n  devices: [Bad_ID]\n"+tz, "valid device id")
	wantErr(t, minimal+"interactive:\n  enabled: true\n  devices: [a, a]\n"+tz, "duplicate")
	wantErr(t, minimal+"interactive:\n  enabled: true\n  devices: [a]\n  tracker_prompt_time: \"25:00\"\n"+tz, "HH:MM")
	wantErr(t, minimal+"interactive:\n  enabled: true\n  devices: [a]\n  tracker_check_ins: true\n"+tz, "tracker_prompt_time")
	wantErr(t, minimal+"interactive:\n  enabled: true\n  devices: [a]\n  trackers: [{id: t, initial_days: -1}]\n"+tz, "initial_days")
}
