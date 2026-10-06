# Development

## Toolchain

Any Go 1.26 or newer works. `go.mod` asks for 1.26.4.

Firmware needs PlatformIO (`pio`).
The ESP32 platform is the pioarduino fork (Arduino core 3.x), pinned in `platformio.ini`.

Docker is OrbStack on the dev Mac. See [orbstack](#orbstack-and-the-docker-socket) below.

## Everyday commands

| Command | Does |
|---|---|
| `make test` | `go vet` and all tests with the race detector. |
| `make run` | Builds and runs the demo config on port 8080. |
| `make check CONFIG=config.yaml` | Validates a config. |
| `make preview` | Writes PNGs of three sample layouts to `/tmp/edisplay-preview`. |
| `make fw-build` | Compiles both firmware targets. |
| `make docker` | Builds the image (needs a Docker daemon). |
| `make install` | Builds and links `edisp` into `~/.local/bin`. |
| `make deploy` | Builds the arm64 image and runs it on the server. |
| `make fw-publish ENV=esp8266` | Uploads the built firmware for OTA. |

## Code map

```
server/cmd/edisplayd        main: wiring, shutdown, -check, -health
server/cmd/edisp            publisher CLI: push, watch, clear, firmware
server/internal/config      YAML loading, ${ENV}, validation, defaults
server/internal/device      registry, API keys, playlists, overrides, telemetry
server/internal/hass        Home Assistant client, demo and offline data sources
server/internal/render      layout tree, widgets, text fitting, quantizing, encoders
server/internal/api         TRMNL protocol handlers, admin, image push, OTA firmware, preview
server/internal/ui          embedded web app (static/, no build step)
firmware/src/main.cpp       the whole device client
kindle/edisplay-kindle      native GTK client for jailbroken Scribe
```

`render.Data` is the seam between rendering and Home Assistant.
`hass.Demo` and `hass.Offline` implement it for demos and for running without Home Assistant, and tests use small fakes.

## Adding a widget

1. Add the type to `knownTypes` and its required-field rules to `Node.Validate` in `render/node.go`.
2. Add a case in `painter.draw` and a method in `render/render.go`. Fetch data through `p.data`, never straight from Home Assistant.
3. Missing data must degrade to `--` and call `p.warn`, never fail.
4. Add it to a render test, run `make preview`, and look at the 1-bit output. Do not trust a test alone for visual quality.
5. Document it in `docs/configuration.md`.

## Adding a profile

Built-in profiles are in `render/profile.go`.
For a new panel you usually only need an entry under `profiles:` in the config.
If it is to be a built-in, add a test next to `TestRawFrameIsNativeSize`.

## Tests worth knowing

- `TestBMPMatchesTRMNLReferenceSize`: an 800x480 BMP must be exactly 48062 bytes, the size of TRMNL's reference image.
- `TestRotateMatchesGxEPD2Rotations`: asserts the server's rotation equals GxEPD2's `drawPixel` mapping for rotations 1 and 3, pixel for pixel.
- `TestUnknownCredentialsNeverTriggerFirmwareReset`: an error response must never contain `reset_firmware`.
- `TestUnauthorizedBacksOff`: a rejected Home Assistant token is not retried, to avoid an IP ban.
- `TestSameContentSameFilename`: unchanged content keeps its filename, which is what spares the panel redraws.

## What has not been verified

See the table in the [README](../README.md#verification-status).
The largest gaps are all hardware: flashing and driving the panel, ESP8266 memory under load, power draw, the real NOOK client, and a real Home Assistant instance.

## OrbStack and the Docker socket

Docker here is OrbStack, which puts its socket at `~/.orbstack/run/docker.sock`.
The `docker` CLI finds it through its active context (`orbstack`).
Anything that reads `/var/run/docker.sock` directly (SDKs, Testcontainers, some compose setups) fails, because that path does not exist.
OrbStack normally creates that link by asking for administrator rights when it starts, and that link is absent on this Mac.

What is in place, none of which needs administrator rights:

- `~/.zshenv` exports `DOCKER_HOST=unix://$HOME/.orbstack/run/docker.sock`, which SDKs and the CLI honour in every zsh shell, including non-interactive ones.
- `~/.docker/run/docker.sock` is a symlink to the same socket. That is the path newer SDKs try when `DOCKER_HOST` is not set.

What would still fail is a tool that hardcodes `/var/run/docker.sock`.
Creating that link needs sudo, so it is a one-time step to run yourself:

```sh
sudo ln -sf ~/.orbstack/run/docker.sock /var/run/docker.sock
```

macOS clears `/var/run` on reboot, so it may need repeating until OrbStack recreates it itself.

## Known pitfalls

- macOS has no `timeout` command. `timeout 20 docker info && echo up || echo down` reports "down" because `timeout` itself is missing. A probe like that wrongly concluded Docker was not running during this project. Use `docker version --format '{{.Server.Version}}'` and read its output instead.
