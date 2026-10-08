package config

import "testing"

func TestScribeBetaDeploymentTemplate(t *testing.T) {
	t.Setenv("EDISPLAY_BETA_DATA_DIR", t.TempDir())
	t.Setenv("EDISPLAY_ADMIN_TOKEN", "FAKE_ADMIN_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_SCRIBE_BETA_DEVICE_KEY", "FAKE_DEVICE_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_CALENDAR_TOKEN_FILE", "/fake/calendar-token.json")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_ID", "FAKE_CLIENT_ID")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_SECRET", "FAKE_CLIENT_SECRET")
	t.Setenv("EDISPLAY_FOCUS_LOG_CALENDAR", "")
	c, err := Load("../../../ops/scribe-beta/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "192.168.68.119:8099" || c.AutoRegister || !c.Interactive.Enabled {
		t.Fatal("beta must be LAN-bound, explicitly allowlisted and not auto-registering")
	}
	if c.HA.Demo || c.HA.PublishTelemetry || c.Interactive.ClimateEntity != "" || c.Interactive.CheckIns {
		t.Fatal("beta must not fabricate HA data, publish telemetry or enable unrelated controls")
	}
	if c.Interactive.Timezone != "America/Los_Angeles" || len(c.Interactive.Calendars) != 3 {
		t.Fatal("beta timezone and selected calendars must match the authorized account")
	}
	if len(c.Devices) != 1 || c.Devices[0].ID != "scribe-beta" || c.Devices[0].APIKey == c.AdminToken {
		t.Fatal("beta requires one device with a separate device-scoped credential")
	}
	p := c.AllProfiles["scribe-beta"]
	if p.Width != 2480 || p.Height != 1860 || p.Levels != 16 {
		t.Fatal("beta render profile must preserve native landscape geometry and grayscale")
	}
}
