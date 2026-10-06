# Home Assistant integration surface for the e-paper dashboard server

Research date: 2026-10-05.
Every endpoint below was read from the live documentation pages or from `home-assistant/core` source at branch `dev`, not from memory.
Where the docs and the source disagree, the source wins and the disagreement is called out.
Anything I could not confirm is marked `UNVERIFIED`.

Primary sources:

- REST API: https://developers.home-assistant.io/docs/api/rest (page states "Last updated on Aug 19, 2026")
- WebSocket API: https://developers.home-assistant.io/docs/api/websocket
- App communication (Supervisor token): https://developers.home-assistant.io/docs/apps/communication (page states "Last updated on Jun 15, 2026")
- App configuration (`homeassistant_api`): https://developers.home-assistant.io/docs/apps/configuration
- Authentication (LLAT): https://www.home-assistant.io/docs/authentication/
- RESTful Command: https://www.home-assistant.io/integrations/rest_command/
- MQTT discovery: https://www.home-assistant.io/integrations/mqtt/
- Sensor states and classes: https://www.home-assistant.io/integrations/sensor/
- Native app integration sensors: https://developers.home-assistant.io/docs/api/native-app-integration/sensors
- Native app integration sending data: https://developers.home-assistant.io/docs/api/native-app-integration/sending-data

Note on URLs: the developer docs site was restructured.
The old paths `/docs/rest_api/` and `/docs/websocket_api/` now 404; the live paths are `/docs/api/rest` and `/docs/api/websocket`.
Likewise `/integrations/rest/` is now the polling RESTful sensor integration, and `rest_command` moved to `/integrations/rest_command/`.

---

## 1. REST API

### Base URL, ports, prerequisites

The REST API is served on the same port as the web frontend.
The default is port 80 on Home Assistant OS installs and 8123 otherwise, unless `SETUP_PORT` changes it.
Every call needs the header `Authorization: Bearer TOKEN`, where `TOKEN` is a long-lived access token.
Responses are JSON only, with the single exception of `/api/template` (plain text) and `/api/error_log` (plain text).
Success is 200 or 201.
The other codes you can see are 400, 401, 404, and 405.

Two setup prerequisites that bite in the field:

- If you are not running the frontend, you must add `api:` to `configuration.yaml` for `/api/*` to exist at all (source: https://developers.home-assistant.io/docs/api/rest).
- `/api/history/period` and `/api/logbook` are registered by the `history` integration, whose manifest declares `"dependencies": ["http", "recorder"]` (source: `homeassistant/components/history/manifest.json`). No `history` setup means no history endpoint, and the recorder is a hard dependency, so a history query is always a real database query.

`/api/` needs the trailing slash. The full path is `/api/`, not `/api`.

### `GET /api/states`

Returns a JSON array of every entity in the state machine.
Each object carries `entity_id`, `state`, `last_changed`, `last_updated`, and `attributes`.

```json
[
  {
    "attributes": {},
    "entity_id": "sun.sun",
    "last_changed": "2016-05-30T21:43:32.418320+00:00",
    "last_updated": "2016-05-30T21:43:32.418320+00:00",
    "state": "below_horizon"
  }
]
```

No admin required; any authenticated user with read permission gets the whole set.
There is no filtering or projection parameter, which is the reason to avoid this endpoint as a hot read path (see gotchas).

### `GET /api/states/<entity_id>`

Returns a single state object.
Returns 404 with body `{"message": "Entity not found."}` if the entity is not in the state machine.

```json
{
  "attributes": {
    "azimuth": 336.34,
    "elevation": -17.67,
    "friendly_name": "Sun",
    "next_rising": "2016-05-31T03:39:14+00:00",
    "next_setting": "2016-05-31T19:16:42+00:00"
  },
  "entity_id": "sun.sun",
  "last_changed": "2016-05-30T21:43:29.204838+00:00",
  "last_updated": "2016-05-30T21:50:30.529465+00:00",
  "state": "below_horizon"
}
```

Source: `APIEntityStateView.get` in `homeassistant/components/api/__init__.py`.
It checks `user.permissions.check_entity(entity_id, POLICY_READ)` and raises `Unauthorized` on failure, so a token without read access to that entity gets 401 rather than 404.

This is the endpoint to use as our primary read path: one request per rendered entity, small payloads, no permission ambiguity.

### `POST /api/states/<entity_id>` (creating sensors from outside)

Request body, minimum viable:

```json
{ "state": "25", "attributes": { "unit_of_measurement": "\u00b0C" } }
```

- `state` is required and must not be null.
- `attributes` is an optional object.
- `force_update` is optional and defaults to false.

Return codes, verified in `APIEntityStateView.post`:

- 201 Created if the entity did not exist, with a `Location: /api/states/<entity_id>` header.
- 200 OK if the entity already existed.
- 400 with one of these exact bodies: `Invalid JSON specified.`, `State data should be a JSON object.`, `No state specified.`, `Invalid entity ID specified.`, `Invalid state specified.`
- 500 with `Error storing state.` in the pathological case.
- 401 for a non-admin user. This is a hard requirement, not a recommendation: the handler starts with `if not user.is_admin: raise Unauthorized`.

The docs add an important warning that the source confirms: "This endpoint sets the representation of a device within Home Assistant and will not communicate with the actual device."

**What happens on HA restart: the entity disappears.** I traced this through the source rather than trusting the docs, because the docs are silent on it.

- The state machine is in-memory. `hass.states.async_set` writes the state and fires `EVENT_STATE_CHANGED`.
- The recorder listens for that event and does persist the row, so a REST-created entity does show up in `/api/history/period` after a restart.
- Nothing reloads it back into the state machine. `homeassistant/bootstrap.py` calls `restore_state.async_load(hass, load_empty=recovery)`, and `homeassistant/helpers/restore_state.py` only repopulates entities that are registered `RestoreEntity` objects (`self.entities`) or were previously stored in that same `.storage` file within the expiration window.
- No file under `homeassistant/components/recorder/` contains a `restore_state` call. I enumerated the whole recorder package and grepped it. The recorder never pushes states back at startup.

So after a Home Assistant restart, `GET /api/states/sensor.edisplay_battery` returns 404 until our server POSTs it again.
This is recoverable and cheap for us, and the recovery rule is written into the decisions section.

**Which attributes make it show properly.** There is no schema validation on the attributes object, so anything you send is stored verbatim. What matters is that the frontend and recorder read well-known attribute names:

- `friendly_name`: what the UI shows. Without it you get the raw entity_id.
- `unit_of_measurement`: the unit suffix. Use `%` for battery and `dBm` for RSSI.
- `device_class`: picks the icon, unit, display format, and which automation triggers and conditions can target the entity. `battery` gives you the "Battery level crossed threshold" trigger and the "Battery level" condition. `signal_strength` is the right class for RSSI. Without a device class you have a generic sensor.
- `state_class`: `measurement`, `total`, `total_increasing`, or `measurement_angle`. Only applies to sensors whose state is a number. It is what makes the recorder keep short-term (5 min, purged after 10 days by default) and long-term (hourly, never purged) statistics, which is what the Energy dashboard and statistics cards read. Use `measurement` for battery percent and RSSI.

Source for state class and device class semantics: https://www.home-assistant.io/integrations/sensor/.

What you do **not** get, verified: no entity registry entry, therefore no device grouping, no per-entity enable/disable, no user-facing entity settings, and no `RestoreEntity` persistence. UNVERIFIED: whether `state_class` on a REST-created entity produces long-term statistics entries in the recorder. The recorder reads `state_class` from the attributes it stores, so it should, but I did not find an explicit test or doc statement.

If true persistence and proper device grouping are required later, the officially supported external-sensor path is the `mobile_app` webhook API (`register_sensor` then `update_sensor_states`) documented at https://developers.home-assistant.io/docs/api/native-app-integration/sensors. It requires `name`, `state`, `type`, and a `unique_id` on registration, plus an app registration handshake to obtain the webhook ID. It survives restarts because the sensors are backed by real entities. The cost is the registration dance, so it is not the first thing to reach for.

`DELETE /api/states/<entity_id>` also requires admin and removes the state immediately.

### `POST /api/template`

Request:

```json
{ "template": "Paulus is at {{ states('device_tracker.paulus') }}!" }
```

- `template` is required. `variables` is an optional object passed into the render.
- Response is `text/plain; charset=utf-8`, not JSON. Verified: `APITemplateView.post` returns `tpl.async_render(..., parse_result=False)` with no `json_message`, and `homeassistant/helpers/http.py` turns a `str` result into `web.Response(text=result)`, whose aiohttp default content type is `text/plain`.
- 400 bodies: `Invalid JSON specified.`, `Template data should be a JSON object.`, and `Error rendering template: <message>`.
- Admin required: the method is decorated `@require_admin`.
- The 400 catch is broad: it catches both `ValueError` and `TemplateError`, so an arithmetic or type error inside a template surfaces as a clean 400 rather than a 500.
- Gotcha: `data["template"]` is indexed without a guard, so a body that omits the `template` key raises an unhandled `KeyError` and surfaces as a 500. Always send the key.

This is the single most valuable endpoint for us: one admin-authenticated POST can render an arbitrary dashboard payload inside Home Assistant, where all `states()`, `calendar`, `weather`, and `now()` helpers are already available and timezone-correct.
It also removes the need to hand-roll Jinja-ish logic in Go for anything that needs Home Assistant semantics.

### `GET /api/history/period/<timestamp>`

The view is `HistoryPeriodView` in `homeassistant/components/history/__init__.py`.
`url = "/api/history/period"` with `extra_urls = ["/api/history/period/{datetime}"]`, so the timestamp segment is genuinely optional and defaults to one day before the request.

Parameters:

- `filter_entity_id` (required): one or more entity_ids, comma separated. The handler lowercases the whole string before splitting. A missing value returns 400 `filter_entity_id is missing`.
- `end_time` (optional): ISO timestamp. Unparsable returns 400 `Invalid end_time`. Defaults to `start_time + 1 day`.
- `minimal_response` (optional): presence-only flag. Interior states are reduced to `state` and `last_changed`; the first and last state in each entity's series keep their full attributes.
- `no_attributes` (optional): presence-only flag. Skips attributes from the database entirely.
- `significant_changes_only` (optional): **defaults to true.** The handler computes `query.get("significant_changes_only", "1") != "0"`. To disable it you must send `significant_changes_only=0`. The public docs list the parameter without mentioning the default, so a reader would reasonably assume off means off. This is the single most dangerous undocumented behaviour in this endpoint.
- `skip_initial_state` (optional, undocumented): present unless the key appears in the query string. Controls whether the state immediately before `start_time` is included.

Response shape: a JSON array, one inner array per entity, each holding that entity's state rows in time order.
Each row has `entity_id`, `state`, `last_changed`, `last_updated`, and (unless trimmed) `attributes`.

```json
[
  [
    {
      "attributes": { "friendly_name": "Weather Temperature", "unit_of_measurement": "\u00b0C" },
      "entity_id": "sensor.weather_temperature",
      "last_changed": "2016-02-06T22:15:00+00:00",
      "last_updated": "2016-02-06T22:15:00+00:00",
      "state": "-3.9"
    },
    { "last_changed": "2016-02-06T22:20:00+00:00", "state": "-2.9" }
  ]
]
```

Other verified behaviours:

- A `filter_entity_id` that is neither present in the state machine nor syntactically valid returns 400 `Invalid filter_entity_id`.
- An unparsable path timestamp returns 400 `Invalid datetime`.
- `start_time` in the future returns `[]` immediately.
- Entity ids are filtered through `filter_entity_ids_by_permission(..., POLICY_READ)`; if nothing survives you get `[]` rather than a 403.
- Both `start_time` and `end_time` go through `dt_util.as_utc`, so any valid offset is accepted and normalized. Responses come back as UTC ISO timestamps with a `+00:00` offset. Read `/api/config` for the instance `time_zone` to render local time.

**Cost on a big install.** The query runs in `hass.async_add_executor_job`, so it does not block the event loop, but it is a real SQL query against the recorder `states` table holding the JSON attributes column.
Cost scales with rows in the window multiplied by the number of requested entity_ids, and with attribute payload size unless `no_attributes` is set.
The docs describe `minimal_response` and `no_attributes` as "much faster" and that is accurate.
There are two short-circuit optimisations, `has_states_before` and `entities_may_have_state_changes_after`, but both only help when the result would be empty, so they are not a general performance lever.
Practical rules for us: always send `filter_entity_id`, keep windows short, add `minimal_response` and `no_attributes` for sparkline work, and set an explicit `end_time` so a slow request cannot silently widen.

### `GET /api/calendars` and `GET /api/calendars/<entity_id>`

Source: `CalendarListView` and `CalendarEventView` in `homeassistant/components/calendar/__init__.py`.
Neither requires admin. Both check `POLICY_READ` per entity.

```json
[
  { "entity_id": "calendar.holidays", "name": "National Holidays" },
  { "entity_id": "calendar.personal", "name": "Personal Calendar" }
]
```

Events, with `start` and `end` exclusive:

```json
[
  { "summary": "Cinco de Mayo", "start": { "date": "2022-05-05" }, "end": { "date": "2022-05-06" } },
  {
    "summary": "Birthday Party",
    "start": { "dateTime": "2022-05-06T20:00:00-07:00" },
    "end": { "dateTime": "2022-05-06T23:00:00-07:00" },
    "description": "Don't forget to bring balloons",
    "location": "Brian's House"
  }
]
```

The `date` versus `dateTime` distinction matters for rendering: `date` means an all-day event with no time component.
Do not assume `dateTime` is present.

For comparison, `/api/logbook/<timestamp>` exists and returns a flat array with `when`, `name`, `message`, `domain`, `entity_id`, and `context_user_id`.
Its filter parameter is `entity=` (singular), not `filter_entity_id`.

### `GET /api/config`

Returns instance configuration, no admin required.

```json
{
  "latitude": 45.8781529,
  "longitude": 8.458853651,
  "location_name": "Home",
  "elevation": 510,
  "time_zone": "Europe/Zurich",
  "unit_system": { "length": "km", "mass": "g", "temperature": "\u00b0C", "volume": "L" },
  "version": "0.56.2",
  "components": [ "sensor.cpuspeed", "frontend", "config.core", "http", "map", "api", "recorder", "history", "websocket_api" ],
  "config_dir": "/home/ha/.homeassistant",
  "whitelist_external_dirs": ["/home/ha/.homeassistant/www", "/home/ha/.homeassistant/"]
}
```

Use `time_zone` for local-time rendering and `unit_system.temperature` to decide whether to format a value in Celsius or Fahrenheit rather than hardcoding a unit.
UNVERIFIED: the docs example still shows `version` as `0.56.2`, which is a stale sample; assume `version` is a semver-ish string like `2026.9.4` on a current instance.

---

## 2. Authentication

### Long-lived access tokens

Source: https://www.home-assistant.io/docs/authentication/

Creation path, per the current docs:

- Go to your user profile and open the Security tab.
- Choose "Create long-lived access tokens".
- Give it a name, copy the generated token, and use it as the bearer credential.

Notes from the same page:

- These settings only affect your own account.
- A refresh token is created each time you sign in from a device, and unused refresh tokens are removed after 90 days without a sign-in.
- The docs explicitly recommend a long-lived access token rather than a refresh token when you need a permanent credential, which is our case.

Header format on every REST call:

```
Authorization: Bearer <token>
```

The REST API docs spell out the same curl shape:

```bash
curl \
  -H "Authorization: Bearer TOKEN" \
  -H "Content-Type: application/json" \
  http://IP_ADDRESS:8123/ENDPOINT
```

UNVERIFIED: the docs do not state whether long-lived access tokens expire.
Treat them as long-lived and design for the possibility of revocation (a 401 must be a loud, non-retrying condition on our side).

Also from the authentication page, useful for support cases: a legacy `api_password` supplied where a bearer token is expected produces the log warning `You need to use a bearer token to access /blah/blah from 192.0.2.4`.

### Add-on case: SUPERVISOR_TOKEN

Source: https://developers.home-assistant.io/docs/apps/communication

An add-on can reach the Home Assistant Core API through an internal proxy, so it needs no password, no port, and no URL discovery.
Three steps, verbatim from the docs:

1. Add `homeassistant_api: true` to the add-on's `config.yaml`.
2. Read the environment variable `SUPERVISOR_TOKEN`.
3. Use it as the Home Assistant Core bearer token.

Base URL and example:

```
http://supervisor/core/api

curl -X GET -H "Authorization: Bearer ${SUPERVISOR_TOKEN}" -H "Content-Type: application/json" http://supervisor/core/api/config
```

Websocket equivalent, same page: `ws://supervisor/core/websocket`, authenticated with `SUPERVISOR_TOKEN` as the password.

Separate and distinct from the above, also from the same page:

- The Supervisor's own API is at `http://supervisor/`, needs `hassio_api: true`, uses `Authorization: Bearer ${SUPERVISOR_TOKEN}`, and may need `hassio_role: default`.
- Some Supervisor endpoints work without `hassio_api: true` at all: `/core/api`, `/core/api/stream`, `/core/websocket`, `/addons/self/*`, `/services*`, `/discovery*`, `/info`. Note the "For Home Assistant API access requirements, see above", meaning `/core/api` being listed does not exempt you from `homeassistant_api: true`.
- Network addressing: add-ons resolve each other by `{REPO}_{SLUG}` (for example `local_my_app`), with underscores replaced by hyphens for a valid DNS hostname.

One more add-on-specific capability that matters for the MQTT option below, from the same page:

- The Services API hands an add-on broker credentials with no user configuration: `bashio::services mqtt host`, `bashio::services mqtt username`, `bashio::services mqtt password`. MySQL is also supported.

Security note: `SUPERVISOR_TOKEN` is a broad credential.
From the App configuration page, `homeassistant_api: true` is a separate switch from `hassio_api: true`, and `full_access` and `privileged` should be avoided unless truly required.

---

## 3. Home Assistant pushing to our server

### `rest_command`

Source: https://www.home-assistant.io/integrations/rest_command/

Config shape, from the docs:

```yaml
rest_command:
  my_request:
    url: https://example.com/api/endpoint
    method: POST
    headers:
      authorization: !secret edisplay_headers_secret
      content-type: "application/json"
    payload: '{"battery": {{ battery }}, "rssi": {{ rssi }}}'
    content_type: "application/json; charset=utf-8"
    timeout: 30
```

Options, with documented defaults:

- `url` (required, template-capable).
- `method`: get, patch, post, put, or delete. Default `get`.
- `headers` (map). Supports `!secret`.
- `payload` (template). Any `{{ name }}` is filled from the action's `data:`.
- `authentication`: basic or digest. Default `basic`.
- `username`, `password` for basic or digest.
- `timeout` in seconds. Default 10. Raise this for image or chart payloads.
- `content_type`. Default is not documented; set it explicitly.
- `verify_ssl`: default true.
- `insecure_cipher`: default false.
- `skip_url_encoding`: default false, skips internal URL canonicalisation.

Bearer token handling: there is no dedicated option, because `headers` is a free-form map.
Put `authorization: "Bearer <token>"` in `headers` and it works.
The documented dynamic-payload example does exactly this shape with `authorization: !secret rest_headers_secret`.

Changing `configuration.yaml` requires a restart to apply. There is also a `rest_command.reload` action to reload without a restart.

Calling it from an automation, from the docs:

```yaml
automation:
  - alias: "Device reported in"
    triggers:
      - trigger: state
        entity_id: binary_sensor.edisplay_charging
    actions:
      - action: rest_command.edisplay_telemetry
        data:
          battery: "{{ states('sensor.edisplay_battery') }}"
          rssi: "{{ states('sensor.edisplay_rssi') }}"
```

Reading the response back:

```yaml
- action: rest_command.edisplay_telemetry
  response_variable: telemetry_response
- if: "{{ telemetry_response['status'] != 200 }}"
  then:
    - action: persistent_notification.create
      data:
        message: "edisplay push failed: {{ telemetry_response['status'] }}"
```

The docs state that a rest_command response is a dict with `status` (the HTTP code), `content` (body as text or JSON), and `headers`.
Consistency warning: the final `else` branch of the docs' own Traefik example reads `traefik_response['returncode']`, which contradicts the documented `status` key.
Trust `status` and treat `returncode` as a docs typo.

`rest_command` is a system integration with `"iot_class": "local_push"` in its manifest, introduced in 0.36 and used by 7.4% of active installs.
No broker, no extra service, no extra port on our side.

### MQTT discovery comparison

Source: https://www.home-assistant.io/integrations/mqtt/

Broker requirement, from the docs:

- You must run a broker. The recommended option is the official Mosquitto broker app, and Home Assistant can set it up automatically with generated credentials when you add the MQTT integration.
- ActiveMQ's MQTT broker and the RabbitMQ MQTT plugin are not supported. Use Mosquitto or another known-good broker.

How discovery works:

- Publish a JSON config payload to `homeassistant/<component>/<node_id>/config`, for example `homeassistant/sensor/edisplay_battery/config`.
- Then publish values to `homeassistant/<component>/<node_id>/state`.
- Config payload keys include `name`, `unique_id`, `device_class`, `unit_of_measurement`, `state_class`, `state_topic`, `value_template`, `qos`, and `payload_available`.
- For a multi-entity device you can use component discovery with a `cmps` block (`p` for platform, `device_class`, `unit_of_measurement`, `value_template`, `unique_id`) alongside a device block (`dev` with `ids`, `name`, `mf`, `mdl`, `sw`, `sn`, `hw`) and an origin block (`o`).
- `unique_id` matters: "For every configured MQTT entity Home Assistant automatically assigns a unique entity_id. If the unique_id option is configured, you can change the entity_id after creation, and the changes are stored in the Entity Registry."

Restart behaviour, straight from the docs:

- "When Home Assistant is restarting, discovered MQTT items with a unique ID will be unavailable until a new discovery message is received."
- "MQTT items without a unique ID will not be added at startup."
- So the publisher must re-announce. The documented options are subscribing to the `homeassistant/status` birth message, publishing retained config messages, or publishing retained state messages.

The documented warning is worth quoting in our own design notes: "A disadvantage of using retained messages is that these messages retain at the broker, even when the device or service stops working... Retained messages can create ghost entities that keep coming back."

There is also `availability` / `availability_topic` with `payload_available` (default `online`) and `payload_not_available` (default `offline`), and a `message_expiry_interval` option so retained messages can expire.

MQTT pros for our use case: real push from the device side, retained state so entities survive HA restarts without our server running, and genuine availability semantics via the availability topic.

MQTT cons: it is a second infrastructure dependency we do not otherwise need, it requires broker setup and credentials, retention and ghost-entity behaviour needs care, and HA restart means discovered entities go unavailable until re-announcement.

### Custom integration comparison

A HACS-distributed custom integration (a `custom_components/edisplay/` Python package) would give us everything: a real entity registry entry with a `unique_id`, device grouping, restore-state support, a proper config flow, a coordinator with polling, and longevity across HA versions via the quality scale.

The cost is substantial: it is a Python codebase that must track HA's internal APIs and manifests, needs `hacs.json` and a hosted repository to install from, needs translations, and becomes a maintenance obligation for as long as we support it.
For three numeric telemetry values it is not a proportionate trade.

### Recommendation

Use `rest_command` for Home Assistant to our server, and have our server own the write-back via `POST /api/states/<entity_id>`.

Reasoning:

- `rest_command` is built in, needs no broker, no extra service, and no new inbound port on our side. That is the lightest robust option.
- It is push from HA to us, which is the correct direction for a BYOS server we do not want to expose publicly.
- We already need an authenticated HTTPS client to HA for rendering. Adding the telemetry write-back is one more POST on the same connection with the same token, so the marginal cost is a few lines.
- The real MQTT advantage, surviving HA restarts, is recoverable more cheaply: our server re-pushes every telemetry value on startup and on every device poll, so the only exposed window is a Home Assistant restart with our server also down.
- MQTT becomes the right call later if the user already runs a broker, or if we need real availability semantics we would otherwise have to fake with a `last_seen` attribute. That is a configuration change we can support with the same server, since the server already knows how to talk to HA.

---

## 4. Websocket API: is it worth it for a 15-minute device?

No.

A device that wakes every 15 minutes has nothing to gain from a persistent subscription, because there is no action to take on an event: the next thing that happens is a render 15 minutes later, and the render reads current state anyway. Holding a socket open between renders trades one cheap point-in-time read for a permanently open connection that must authenticate (`auth_required` then `auth` then `auth_ok`), subscribe, keep itself alive with `ping`/`pong` heartbeats, and then re-authenticate and re-subscribe after every Home Assistant restart, every network blip, and every proxy timeout. That is constant background work and constant failure surface in exchange for events that arrive long before anyone can act on them. It is also strictly worse than a snapshot for correctness, since `subscribe_events` without an entity filter delivers every `state_changed` in the instance and we would have to filter client-side. `POST /api/template` or a handful of `GET /api/states/<entity_id>` calls give us an atomic, consistent, single-shot snapshot with one round trip and no persistent state. Reserve the websocket for a genuinely always-on consumer, such as a future companion-app-grade integration or a long-lived dashboard service that must react within seconds.

Source for the protocol details above: https://developers.home-assistant.io/docs/api/websocket.

---

## 5. Gotchas

**Rate limits.** There is no documented request rate limit for the Home Assistant REST API, and I verified there is no rate-limiting code in `homeassistant/components/http/` (checked `__init__.py`, `view.py`, `helpers/http.py`, and `ban.py` for any limiter).
UNVERIFIED: whether Home Assistant Cloud / Nabu Casa applies its own transport-level limits. We should still self-throttle, because the real constraint is Home Assistant's event loop and the recorder's thread pool, not a documented limit.

**401s can get our IP banned.** This is the most dangerous operational gotcha, and it is undocumented.
`homeassistant/components/http/ban.py` installs a middleware that counts **every** `HTTPUnauthorized` response as a failed login attempt for the remote IP.
When the counter reaches `login_attempts_threshold`, the IP is banned and the ban is persisted to `ip_bans.yaml`, so it survives restarts.
The default `login_attempts_threshold` is `-1` (`NO_LOGIN_ATTEMPT_THRESHOLD`), and `process_wrong_login` returns early when the threshold is below 1, so banning is **off by default**.
But a user who sets it will ban our server if we retry a stale token in a loop.
Rule: never retry a 401 with backoff. Treat it as fatal and surface it to the user.
The Supervisor IP is explicitly exempt from bans, and requests arriving over the Supervisor unix socket skip ban checks entirely.

**Timeouts.** `rest_command` defaults to a 10 second timeout, which is tight for a render payload.
Our own HTTP client needs its own explicit timeout; no server-side request timeout is documented for the REST API.
Also note `homeassistant/helpers/http.py` returns 503 immediately if `hass.is_stopping`, so a call racing a shutdown gets 503, not a timeout.

**Large `/api/states` payloads.** The endpoint returns the entire state machine with full attributes and has no filtering.
On a large install, camera and image entities contribute heavy attributes.
UNVERIFIED: no published size figure exists, and I did not measure one.
The structure is O(entities x attributes), so it should not be our hot path. Use per-entity `GET /api/states/<entity_id>`, or one `POST /api/template` that returns only the fields we will render.

**`unavailable` and `unknown`.** Both are valid state strings, documented on the sensor page: `unavailable` means the entity is currently unavailable, `unknown` means the state is not yet known.
Neither is a number and neither is an error to be retried; both must be special-cased before any numeric parse or your render will panic or print garbage.
For our REST-created entities the situation is worse than for normal entities: nothing marks them unavailable automatically, so if our server dies the sensor keeps its last value forever and looks perfectly healthy.
We must publish `last_seen` ourselves and treat a stale `last_seen` as offline.
RSSI should use `device_class: signal_strength` with unit `dBm`, and battery `device_class: battery` with unit `%`.

**Timezone handling in history.** Request timestamps are parsed with `dt_util.parse_datetime` and normalised with `dt_util.as_utc`, so any valid UTC offset is accepted.
A timestamp with no timezone designator is rejected as `Invalid datetime`.
Responses come back as UTC with a `+00:00` offset; local rendering needs `/api/config` `time_zone`.
`/api/calendars/<entity_id>` is the exception: events return `dateTime` in the event's own offset, or `date` for all-day events.

**Template errors.** `POST /api/template` returns 400 with body `{"message": "Error rendering template: <message>"}`, catching both `TemplateError` and `ValueError`.
A body missing the `template` key produces an unhandled `KeyError` and a 500, so the key is not optional in practice.
The 400 body is the only signal we get, so the error message must be surfaced rather than swallowed.

**Admin-only endpoints.** Verified from `homeassistant/components/api/__init__.py`: `POST /api/states/<entity_id>`, `DELETE /api/states/<entity_id>`, `POST /api/template`, `POST /api/events/<event_type>`, `GET /api/error_log`, and `GET /api/stream` all require an admin user.
`GET /api/states`, `GET /api/states/<entity_id>`, `GET /api/config`, `GET /api/calendars*`, and `GET /api/history/period*` do not.
A token belonging to a non-admin user will render fine and then fail on telemetry push, so our documented setup must say "create the token as an admin account".

**`significant_changes_only` defaults to true.** Already covered in section 1 but repeated here because it silently drops data. Pass `significant_changes_only=0` explicitly if we need every recorded row.

**Presence-only query flags.** `minimal_response`, `no_attributes`, and `skip_initial_state` are tested for key presence, not value. `?no_attributes=0` enables `no_attributes`. This is easy to get wrong when building query strings programmatically.

**`POST /api/states` replaces attributes wholesale.** It does not merge with the previous attributes object. Every push must send the complete attribute set we want, or previously published attributes silently disappear.

**Trailing slash.** `GET /api/` needs `/api/`. Hitting `/api` gives 404, which looks like a routing failure rather than a typo.

---

## Decisions for our implementation

- Use a long-lived access token from an **admin** account; `POST /api/states/<entity_id>`, `POST /api/template`, and `DELETE /api/states/<entity_id>` are all admin-gated, so a non-admin token renders fine then breaks telemetry.
- Read path: per-entity `GET /api/states/<entity_id>` calls, not `GET /api/states`. Do not pull the whole state machine to render a handful of tiles.
- Use `POST /api/template` as an optional fast path for any tile that needs Home Assistant semantics (`states()`, calendar, weather, `now()`); expect `text/plain`, expect 400 on template errors, and treat a missing `template` key as a 500.
- Read `/api/config` once at startup for `time_zone` and `unit_system.temperature`; never hardcode a Celsius unit and never assume history timestamps are local (they are UTC).
- Telemetry push: `rest_command` in Home Assistant calls our server, and our server writes back with `POST /api/states/<entity_id>` (`http://supervisor/core/api` + `homeassistant_api: true` + `SUPERVISOR_TOKEN` when we ship as an add-on). Configure it with `headers: { authorization: "Bearer <token>", content-type: application/json }` via `!secret`, `timeout: 30`, explicit `content_type`, and read responses with `status`, not the docs' stray `returncode`.
- Publish three entities per device with real metadata: battery as `device_class: battery`, unit `%`, `state_class: measurement`; RSSI as `device_class: signal_strength`, unit `dBm`, `state_class: measurement`; last seen as `device_class: timestamp`. Always include `friendly_name`.
- Always send the full `attributes` object on every POST, since `POST /api/states` replaces rather than merges. Never retry a 401: 401s count toward `ip_ban_enabled` and can get our IP banned and persisted.
- Re-push all telemetry on server startup and on every device poll to cover the HA restart window, since REST-created entities do not survive one. Skip the websocket; reconsider MQTT only if the user already runs a broker or needs real availability semantics.
- Publish our own `last_seen` and treat staleness as offline, because REST-created entities never transition to `unavailable` on their own, and skip `unavailable` and `unknown` states explicitly before any numeric parse.
- For history sparklines: always pass `filter_entity_id`, use a short explicit window with `end_time`, add `minimal_response` and `no_attributes`, and set `significant_changes_only=0` if you need every row.