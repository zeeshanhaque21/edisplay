# Home Assistant integration

The server talks to Home Assistant over its REST API in both directions.
The reasoning and the evidence are in [research/home-assistant-integration.md](research/home-assistant-integration.md).

## 1. Create a token

1. In Home Assistant open your profile, then the Security tab.
2. Under Long-lived access tokens create one named `edisplay`.
3. Copy it immediately. It is shown once.

The token must belong to an **administrator**.
Reading states works for any user, but `POST /api/template` and `POST /api/states` are admin-only.
With a non-admin token screens render, templates show `--`, and telemetry sensors never appear.

Put it in the environment, not the file:

```yaml
homeassistant:
  url: http://homeassistant.local:8123
  token: ${HA_TOKEN}
```

## 2. What the server reads

- `GET /api/states/<entity>` for each entity a widget uses, cached for 15 seconds.
- `POST /api/template` for any text containing a template, cached for 15 seconds.
- `GET /api/history/period/...` for sparklines, cached for 5 minutes.
- `GET /api/config` once at startup, for the time zone when you have not set one.

It never reads the whole state list.

## 3. What the server writes

On every wake of a device the server posts these sensors, where `<id>` is the device id with `-` turned into `_`:

| Entity | State | Notes |
|---|---|---|
| `sensor.edisplay_<id>_battery` | percent | `device_class: battery`. Reported by the device, or estimated from volts. |
| `sensor.edisplay_<id>_battery_voltage` | volts | Only when the device reports it. |
| `sensor.edisplay_<id>_rssi` | dBm | `device_class: signal_strength`. |
| `sensor.edisplay_<id>_last_seen` | timestamp | `device_class: timestamp`. |
| `sensor.edisplay_<id>_screen` | screen name | The screen shown on the last wake. |

Things to know:

- These sensors are created by the REST API, not by an integration. They have no unique id, so they cannot be moved to an area or renamed in the UI, and they do not belong to a device.
- They do **not** survive a Home Assistant restart. They reappear when each device next wakes, which is up to one refresh interval later.
- They never become `unavailable` on their own. To detect a dead device compare `last_seen` with the clock, as in `ha/automations.yaml`.
- Every post carries the full attribute set, because the API replaces attributes rather than merging them.

Turn it off with `publish_telemetry: false`.

## 4. Controlling the displays from Home Assistant

Devices are asleep, so changes show up at the next wake, not instantly.
With `refresh: 900` that is up to 15 minutes.

1. Add the commands from `ha/rest_command.yaml` to your configuration and put the bearer value in `secrets.yaml`:

   ```yaml
   edisplay_bearer: "Bearer <your admin_token>"
   ```

2. Call them from automations or scripts:

   ```yaml
   action: rest_command.edisplay_show
   data:
     device: kitchen
     screen: alert
     seconds: 1800
   ```

3. `rest_command.edisplay_clear` returns the device to its playlist. `rest_command.edisplay_reset` makes it forget its Wi-Fi and key on its next wake.

`ha/automations.yaml` has working examples: an alert screen while a door is open, a low battery notification, and a device-went-quiet check.

## 5. Running as a Home Assistant add-on

Not packaged yet.
The server already uses `SUPERVISOR_TOKEN` and `http://supervisor/core` when it finds them, so the missing pieces are an add-on manifest, an image build, and testing inside Home Assistant OS.
Until then run the container beside Home Assistant with `compose.yaml`.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| Widgets show `--` | Check the server log for lines with `render`. The reason is printed: unknown entity, unavailable, token rejected. |
| Every widget shows `--` and the log says the token was rejected | The token is wrong or revoked. The server then stops calling Home Assistant for 5 minutes, because every 401 counts toward Home Assistant's IP ban threshold. Fix the token and restart the server to retry immediately. |
| Templates show `--` but entities work | The token belongs to a non-admin user. |
| No `sensor.edisplay_*` entities | Telemetry needs an admin token, `publish_telemetry: true` and a device that has woken at least once since Home Assistant started. |
| Sparkline is empty | The entity has no numeric history in the window. Open the entity's history in Home Assistant to confirm. |
| Home Assistant unreachable at startup | The server still starts, logs a warning, and screens show `--` until it answers. |
