package config

import (
	"os"
	"strings"
	"testing"
)

// setEnvFromFile applies the KEY=value lines of a .env file (no quoting rules beyond the
// plain form used by .env.example) with t.Setenv.
func setEnvFromFile(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		values[strings.TrimSpace(k)] = v
		t.Setenv(strings.TrimSpace(k), v)
	}
	return values
}

// The deployment template is filled from .env at deploy time; this loads it with the values of
// .env.example, so the template and the documented variables cannot drift apart.
func TestScribeBetaDeploymentTemplate(t *testing.T) {
	env := setEnvFromFile(t, "../../../.env.example")
	t.Setenv("EDISPLAY_BETA_DATA_DIR", t.TempDir())
	t.Setenv("EDISPLAY_ADMIN_TOKEN", "FAKE_ADMIN_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_SCRIBE_BETA_DEVICE_KEY", "FAKE_DEVICE_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_CALENDAR_TOKEN_FILE", "/fake/calendar-token.json")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_ID", "FAKE_CLIENT_ID")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_SECRET", "FAKE_CLIENT_SECRET")
	t.Setenv("EDISPLAY_HASS_TOKEN", "")
	t.Setenv("HASS_URL", "") // render_config.py blanks the URL in demo mode
	c, err := Load("../../../ops/scribe-beta/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != env["SCRIBE_BETA_LISTEN"] || c.BaseURL != env["SCRIBE_BETA_BASE_URL"] || c.AutoRegister || !c.Interactive.Enabled {
		t.Fatal("beta must listen where .env says, be explicitly allowlisted and not auto-register")
	}
	if !c.HA.Demo || c.HA.PublishTelemetry {
		t.Fatal("the example uses Home Assistant demo data and publishes no telemetry")
	}
	if c.Interactive.Timezone != env["TIMEZONE"] || len(c.Interactive.Calendars) != 2 || c.Interactive.CalendarAccount != env["GOOGLE_ACCOUNT"] {
		t.Fatalf("timezone, account and calendars must come from .env: %+v", c.Interactive)
	}
	if len(c.Interactive.Trackers) != 2 || c.Interactive.Weather.Label != env["WEATHER_LABEL"] || !c.Interactive.CheckIns {
		t.Fatalf("trackers and weather must come from .env: %+v", c.Interactive)
	}
	if len(c.Devices) != 1 || c.Devices[0].ID != env["SCRIBE_DEVICE_ID"] || c.Devices[0].APIKey == c.AdminToken {
		t.Fatal("beta requires one device with a separate device-scoped credential")
	}
	p := c.AllProfiles["scribe-beta"]
	if p.Width != 2480 || p.Height != 1860 || p.Levels != 16 {
		t.Fatal("beta render profile must preserve native landscape geometry and grayscale")
	}
}

// With a real Home Assistant the same template carries the URL, token and thermostat entity.
func TestScribeBetaTemplateWithHomeAssistant(t *testing.T) {
	setEnvFromFile(t, "../../../.env.example")
	t.Setenv("HASS_DEMO", "false")
	t.Setenv("HASS_URL", "http://ha.example:8123")
	t.Setenv("EDISPLAY_HASS_TOKEN", "FAKE_HASS_TOKEN")
	t.Setenv("EDISPLAY_BETA_DATA_DIR", t.TempDir())
	t.Setenv("EDISPLAY_ADMIN_TOKEN", "FAKE_ADMIN_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_SCRIBE_BETA_DEVICE_KEY", "FAKE_DEVICE_SECRET_NEVER_USED_ON_NETWORK")
	t.Setenv("EDISPLAY_CALENDAR_TOKEN_FILE", "/fake/calendar-token.json")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_ID", "FAKE_CLIENT_ID")
	t.Setenv("EDISPLAY_CALENDAR_CLIENT_SECRET", "FAKE_CLIENT_SECRET")
	c, err := Load("../../../ops/scribe-beta/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.HA.Demo || c.HA.URL != "http://ha.example:8123" || c.Interactive.ClimateEntity != "climate.thermostat" {
		t.Fatalf("Home Assistant settings did not come through: %+v", c.HA)
	}
}
