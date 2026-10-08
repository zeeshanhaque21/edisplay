# edisplay

A tiny server and set of device clients that put Home Assistant dashboards on e-paper screens and old e-readers.

The server speaks the [TRMNL](https://usetrmnl.com) BYOS protocol, so anything that already talks to a TRMNL server works with it unchanged.
It draws every screen itself in pure Go, with no headless browser, and ships as one static binary of about 8.5 MB.

## What is in the box

| Part | Where | What it does |
|---|---|---|
| Server | `server/` | Renders screens from Home Assistant data, serves them over the TRMNL protocol, mirrors device battery and signal back into Home Assistant, and hosts the web UI. |
| Web UI | `/ui/` on the server | Live emulators of every display, a layout editor, an image previewer and pusher, and OTA firmware uploads. See [web UI](docs/web-ui.md). |
| Publisher | `edisp` (`server/cmd/edisp`) | Push pictures, screenshots or a watched file from your computer to any display. |
| Nook client | existing project | The NOOK Simple Touch already has a community TRMNL client. Nothing to build, see [the Nook guide](docs/devices/nook-simple-touch.md). |
| Kindle client | `kindle/edisplay-kindle/` | Native interactive GTK client for jailbroken Kindle Scribe devices. See [the Kindle Scribe guide](docs/devices/kindle-scribe.md). |
| Deployment | `deploy/`, `.env` | One command builds the arm64 image and runs it on the server. Personal settings live in `.env` (see `.env.example`). See [deployment](docs/deployment.md). |
| Kindle Scribe deploy | `ops/scribe-beta/` | `deploy.py` ships the beta server and the Kindle client from `.env`. See [the guide](ops/scribe-beta/README.md). |
| Hardware | `docs/hardware/`, `case/` | Wiring diagram for the Wemos, panel and LiPo with USB charging, and an Onshape-built 3D-printable case. |
| Home Assistant snippets | `ha/` | `rest_command` and automation examples. |
| Research | `docs/research/` | The protocol, hardware and library findings behind each decision. |

| Device | Profile | Resolution | Colour | Client |
|---|---|---:|---|---|
| WeAct Studio 2.9" e-paper | `weact29`, `weact29_flip` | 296x128 | 1-bit | ESP32-S3 or ESP8266 firmware |
| NOOK Simple Touch (BNRV300) | `nook` | 600x800 | 16 grays | community Android app |
| Kindle Scribe | `scribe` | 1860x2480 | 16 grays | native interactive GTK app |
| TRMNL OG and other 800x480 panels | `og` | 800x480 | 1-bit | official TRMNL firmware |
| Anything else | custom `profiles:` entry | any | 1-bit or 16 gray | any TRMNL-compatible client |

## Quick start

You need Go (the Makefile pins `go1.26.4`, see [development](docs/development.md) for why) or Docker.

```sh
make run
```

That starts the server on port 8080 with fake data, so you can see everything working before Home Assistant is involved.
Open <http://localhost:8080/> for the web UI: emulators of each display, a live layout editor and an image previewer.
`make install` puts the `edisp` publisher in `~/.local/bin`.

For real data:

1. Copy `server/config.example.yaml` to `config.yaml`.
2. Set `homeassistant.demo: false`, then fill in `url` and `token` (a long-lived token from an admin user).
3. List your devices and write your screens. [Configuration](docs/configuration.md) explains every option.
4. Run `./server/bin/edisplayd -config config.yaml`, or `docker compose up -d`.
5. Set up a client: [ESP firmware](docs/devices/esp-firmware.md) or [NOOK](docs/devices/nook-simple-touch.md).
6. Wire up Home Assistant: [Home Assistant guide](docs/home-assistant.md).
7. To run it on a server instead of your laptop: `make deploy`, see [deployment](docs/deployment.md).

## How it works

1. A device wakes on its timer and calls `GET /api/display`, sending its battery and signal strength.
2. The server picks the next screen from that device's playlist and renders it at the device's resolution.
3. It answers with an image URL and a `filename` that is a hash of the picture.
4. If the hash matches what the device already shows, the device goes back to sleep without touching the panel.
5. Otherwise it downloads the image, draws it, and sleeps for `refresh_rate` seconds.
6. In the background the server writes `sensor.edisplay_<device>_battery`, `_rssi`, `_last_seen` and `_screen` into Home Assistant.

[Architecture](docs/architecture.md) covers the protocol, the rendering pipeline and the security model.

## Verification status

Read this before you rely on anything.

| Area | Status |
|---|---|
| Server: protocol, rendering, registry, config, image push, OTA offers | Automated tests pass (`make test`, with the race detector). Exercised over real HTTP by simulated clients, and the deployed instance answered the same checks. |
| Web UI | Loaded in a real browser. Devices, Studio, Image and Firmware views were exercised, including an image upload and push. Not tested on a phone or in other browsers. |
| Publisher (`edisp`) | Pushed to and cleared an image on the deployed server. |
| Deployment | Ran on a home server as a container, healthy, reachable on the LAN. Re-running `make deploy` keeps config and data. |
| Home Assistant client | Tested against a fake Home Assistant only. Home Assistant is reachable from the container, but the server runs in demo mode until you give it a token. |
| ESP8266 firmware | Flashed to a Wemos D1 mini over USB. It joined Wi-Fi, registered with the server and updated itself over the air from 0.1.2 to 0.1.3 (MD5 verified), all confirmed on its serial log. **Never driven a panel**: nothing was wired to it, so drawing a frame and the deep-sleep wake wire are unverified. |
| ESP32-S3 firmware | Compiles. Never flashed. |
| Kindle Scribe client | Cross-compiled as ARM EABI5 in Docker. **Not tried on a Scribe.** |
| Raw frame to panel orientation | Verified against GxEPD2's `drawPixel` source. The `weact29` versus `weact29_flip` choice depends on how you mount the panel. |

## Layout

```
server/        Go server (cmd/edisplayd, cmd/edisp, internal/{api,config,device,hass,render,ui})
firmware/      PlatformIO project (src/main.cpp, include/config.h)
kindle/        native GTK client and Kindle package
deploy/        Image build and server install (deploy.sh, compose.yaml, default config)
ops/           Kindle Scribe deploy tooling and the private-data check
.env.example   Every personal setting, documented (copy to .env)
case/          3D-printable case: FeatureScript source, STL files, notes
ha/            Home Assistant example YAML
docs/          Guides, and docs/research for the evidence behind decisions
compose.yaml   Docker Compose for the server
Makefile       build, test, run, preview, firmware builds
```
