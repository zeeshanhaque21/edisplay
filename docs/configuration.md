# Configuration reference

The server reads one YAML file, passed with `-config` (default `config.yaml`).
`server/config.example.yaml` is a complete, runnable example.

Check a file without starting the server:

```sh
./server/bin/edisplayd -check -config config.yaml
```

## Rules that apply everywhere

- Unknown keys are errors, so a typo fails at startup instead of being silently ignored.
- `${VAR}` is replaced from the environment. A variable that is not set is an error. Text after a `#` comment marker is never expanded, so commented-out examples stay inert.
- Everything is validated at startup: layouts, profiles, playlists, formats. A broken config never reaches a sleeping device.

## Top level

| Key | Default | Meaning |
|---|---|---|
| `listen` | `:8080` | Address to listen on. |
| `base_url` | derived | Address devices use to reach the server, such as `http://192.168.1.10:8080`. When empty it is taken from each request's `Host` header. Must not be `localhost`, `127.x` or `0.0.0.0`. Behind a TLS proxy set it, or rely on `X-Forwarded-Proto`. |
| `data_dir` | `./data` | Where `state.json` (generated keys and auto-registered devices) lives. Must be writable. |
| `timezone` | machine zone | IANA zone for clock widgets. When empty and Home Assistant is configured, Home Assistant's own zone is used. |
| `admin_token` | empty | Bearer token for the admin endpoints and `/preview`. Empty leaves them open and logs a warning. |
| `auto_register` | `true` | Let unknown devices call `/api/setup` and join. |
| `default_profile` | `og` | Profile for auto-registered devices that do not name a known one. |
| `default_playlist` | all screens, sorted | Playlist for auto-registered devices. |
| `default_refresh` | `900` | Seconds between wakes. Allowed range 30 to 86400. This is the main battery lever. |

## `homeassistant`

| Key | Default | Meaning |
|---|---|---|
| `url` | none | For example `http://homeassistant.local:8123`. |
| `token` | none | Long-lived access token. Use an **admin** user's token: templates and telemetry write-back are admin-only. Required when `url` is set. |
| `publish_telemetry` | `true` | Write `sensor.edisplay_<device>_*` into Home Assistant. |
| `demo` | `false` | Serve plausible fake values for any entity. No Home Assistant needed. |

If `url` and `token` are both empty and the `SUPERVISOR_TOKEN` environment variable is set, the server uses `http://supervisor/core` and that token, which is how a Home Assistant add-on is authenticated.
If nothing is configured, text and clock widgets still work and entity widgets show `--`.

## `profiles`

A profile describes a display. Built-ins: `weact29`, `weact29_flip`, `og`, `nook`.
Add your own, or override a built-in by reusing its name.

```yaml
profiles:
  waveshare42:
    width: 400
    height: 300
    levels: 2
    format: bmp
    raw: true
```

| Key | Default | Meaning |
|---|---|---|
| `width`, `height` | required | Logical size in pixels, 1 to 4096. |
| `levels` | `2` | `2` for 1-bit, `16` for grayscale. |
| `format` | `png` | Encoding of `image_url`: `png`, or `bmp` (1-bit only). |
| `raw` | `false` | Also offer `raw_url`, the packed 1-bit frame for MCU firmware. Needs `levels: 2`. |
| `rotate` | `0` | Degrees clockwise (0, 90, 180, 270) applied to the raw frame only, to match the panel's native orientation. Needs `raw: true`. |
| `threshold` | `128` | 1-bit cutoff. A gray value at or above it is white. Lower it for bolder text. |

## `devices`

```yaml
devices:
  - id: kitchen
    mac: "AA:BB:CC:DD:EE:01"
    profile: weact29
    refresh: 900
    playlist: [home, energy]
```

| Key | Default | Meaning |
|---|---|---|
| `id` | required | Lowercase letters, digits, `-` and `_`, up to 32. Used in URLs and Home Assistant entity names. |
| `mac` | none | Hardware address in any common spelling. When set, requests carrying a different `ID` header are rejected. |
| `api_key` | generated | A key you choose, at least 8 characters, for clients that make you type one (the NOOK app). Never written to disk and never returned by the API. |
| `profile` | `default_profile` | Which display this is. |
| `refresh` | `default_refresh` | Seconds between wakes. |
| `playlist` | `default_playlist` | Screens shown in order, one per wake. |
| `battery_min_v`, `battery_max_v` | 3.3, 4.2 | Used to estimate a percentage when a device reports volts but not a percentage. |

Generated keys are stored in `data_dir/state.json`.
Deleting that file makes every generated key change, so devices re-register on their next wake.

## `screens`

```yaml
screens:
  home:
    refresh: 1800        # optional: overrides the device refresh while this screen is shown
    root: { ... }        # the layout
    variants:            # optional: a different layout per profile
      nook: { ... }
```

A screen needs a `root`. A `variants` entry named after a profile replaces `root` for that profile.
The playlist moves to the next screen on every wake. An admin override pins one screen until it expires.

## Layout nodes

Every node has a `type`. Containers split their box, widgets draw into it.

### Fields available on every node

| Field | Meaning |
|---|---|
| `flex` | Share of the parent's space. Default 1. `flex: 0.1` makes a thin divider row. |
| `pad` | Inner padding in pixels. |
| `border` | Draw a 1 px frame. |
| `invert` | White ink on a black box. |

### Containers

- `rows` stacks `children` top to bottom. `cols` places them left to right.
- `gap` is the space between children in pixels.

### Widgets

| Type | Fields | What it draws |
|---|---|---|
| `text` | `text` or `entity`, `attribute`, `unit`, `format`, `size`, `bold`, `mono`, `wrap`, `align` | A line of text, or wrapped paragraphs with `wrap: true`. With `entity` it shows the state. |
| `clock` | `time`, `size`, `bold`, `align` | The current time. `time` is a Go layout: `15:04`, `Mon 2 Jan 15:04`. The reference moment is `Mon Jan 2 15:04:05 2006`. |
| `value` | `entity`, `attribute`, `label`, `unit`, `format`, `size`, `align`, `mono` | A small label over a big number with a smaller unit beside it. The unit defaults to the entity's `unit_of_measurement`. |
| `bar` | `entity`, `label`, `min`, `max`, `unit`, `format` | A progress bar with the label left and the value right. Scale defaults to 0..100. |
| `spark` | `entity`, `label`, `hours`, `unit`, `format` | A line graph of the last `hours` (default 24), one sample per pixel. The header with label and current value appears when the box is at least 40 px tall. Gaps in the data show as gaps. |
| `list` | `items` | Rows of `label` on the left and value on the right, all at one font size. Each item takes `label`, `text`, `entity`, `attribute`, `unit`, `format`. |
| `rule` | none | A 1 px line across the middle of its box. |
| `spacer` | none | Empty space. |

### Sizing and alignment

- `size: 0` (the default) fits the text to its box. Give a pixel size to pin it.
- On 1-bit profiles, text of 12 px or smaller is drawn bold automatically.
- `align` is `left`, `center` or `right`. Default `left`.
- Text that cannot fit even at the minimum size is cut with `...`.

### `format`

One printf float verb, for example `%.1f`, `%.0f%%` or `%05.1f`.
Anything else is rejected at startup.
Without it, numbers show one decimal under 100, none from 100 up, and a trailing `.0` is dropped.
Values that are not numbers are shown as they are.
`unavailable` and `unknown` show as `--`.

### Home Assistant templates

Any text field containing `{{` or `{%` is rendered by Home Assistant.

```yaml
- type: text
  text: "{{ states('sensor.outside_temperature') | round(0) }} degrees, {{ states('weather.home') }}"
```

- Templates need an admin token.
- Results are cached for 15 seconds.
- A failing template shows `--` and logs the reason. Check the server log for lines containing `render`.

## Designing for small panels

- Run `make run`, open `/preview`, and look at the actual 1-bit output.
- Use `value` for numbers you want to read from across a room, and `list` for several small facts.
- Keep a 296x128 panel to about three or four items. Use `variants` to give a 600x800 panel a richer screen.
- If thin text looks broken, lower `threshold` on the profile (for example 110) for heavier strokes.
