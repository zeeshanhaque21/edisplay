# Deployment (moonscape)

The server runs as one container on moonscape, beside the Home Assistant VM.
Everything is in `deploy/`:

| File | Purpose |
|---|---|
| `deploy.sh` | Builds the arm64 image on the Mac, ships it over ssh, installs the files, starts it, waits for health. |
| `compose.yaml` | The container: read-only filesystem, no capabilities, runs as the `moonscape` user, a real healthcheck. |
| `config.yaml` | The default server config, installed once. |

```sh
make deploy          # first install, and every update
```

It is safe to re-run.
`config.yaml`, `.env` and `data/` on the server are never overwritten, so your edits and the device keys survive an update.
Set `HOST`, `DIR` or `EDISPLAY_PORT` in the environment to deploy somewhere else.

## What is where

On moonscape, in `~/docker/edisplay/` (the same place as its other stacks):

| Path | Contents |
|---|---|
| `config.yaml` | The live config. Edit it, then `docker compose restart`. |
| `.env` | `EDISPLAY_ADMIN_TOKEN` (generated), `HA_TOKEN`, port, and the uid the container runs as. Mode 600. |
| `data/` | Generated device keys (`state.json`), pushed images, OTA firmware. Back this up. |

The service listens on `http://192.168.68.119:8096`.
The web UI is at `/ui/`, and devices use the same address as their server URL.

On the Mac, `~/.config/edisplay/env` holds the URL and admin token for `edisp`.

## Connecting Home Assistant

The server starts in demo mode, with fake values, because it needs a token from Home Assistant that only you can create.
Home Assistant OS is the libvirt VM `haos`, reachable at `http://192.168.68.112:8123`.

1. In Home Assistant open your profile, then Security, and create a long-lived access token named `edisplay`. It must belong to an administrator.
2. On moonscape put it in `~/docker/edisplay/.env` as `HA_TOKEN=...`.
3. In `~/docker/edisplay/config.yaml` delete `demo: true` and uncomment the `url` and `token` lines.
4. Edit the `home` and `energy` screens so they use your real entity ids. The Studio tab shows the result live.
5. `cd ~/docker/edisplay && docker compose up -d` (a restart does not re-read `.env`; `up -d` does).

Then add the snippets in `ha/` to Home Assistant so it can pin screens and alert on battery.
They use the admin token as `edisplay_bearer` in `secrets.yaml`.
The container can reach both `192.168.68.112` and the libvirt address `192.168.122.10`, which was tested.

## Operating it

```sh
ssh moonscape@192.168.68.119
cd ~/docker/edisplay
docker compose logs -f edisplay     # requests, render warnings, device logs
docker compose ps                   # health
docker compose restart              # re-read config.yaml (clears in-memory telemetry)
```

- A validation error in `config.yaml` stops the container at startup with the reason in the log. Check a file first with `docker compose run --rm edisplay -check -config /config/config.yaml`.
- `docker compose down` does not delete `data/`.
- Watchtower runs on this host. The compose file opts out, because the image is local and has no registry to pull from.

## Security

- Device endpoints trust the LAN. Anyone who can reach port 8096 and knows a configured MAC address can fetch that device's key. Do not forward the port to the internet.
- The admin token is the only credential for the UI and API. It is passed in a header by `edisp` and kept in browser local storage by the UI.
- The OTA download path is public by necessity, since a bootloader has no credentials. It serves only files you uploaded as firmware.
