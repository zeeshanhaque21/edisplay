# Deployment

The server runs as one container on a home server, beside Home Assistant.
Everything is in `deploy/`.
The Kindle Scribe dashboard has its own tooling, see [`ops/scribe-beta/README.md`](../ops/scribe-beta/README.md).

## Settings: `.env`

Everything personal (host names and addresses, accounts, places) lives in a `.env` file in the repo root and nowhere else.
`.env` is git-ignored; [`.env.example`](../.env.example) documents every variable.

```sh
cp .env.example .env     # then edit it
```

`deploy/deploy.sh` and `ops/scribe-beta/deploy.py` both read it.
`python3 ops/check_private_data.py` fails if any value from your `.env` appears in a tracked file; run it before you push.

## Container deploy

Files:

| File | Purpose |
|---|---|
| `deploy.sh` | Builds the arm64 image on the Mac, ships it over ssh, installs the files, starts it, waits for health. |
| `compose.yaml` | The container: read-only filesystem, no capabilities, runs as the server account, a real healthcheck. |
| `config.yaml` | The default server config, installed once. |

```sh
make deploy          # first install, and every update
```

It is safe to re-run.
`config.yaml`, `.env` and `data/` on the server are never overwritten, so your edits and the device keys survive an update.
The target comes from `EDISPLAY_SERVER_USER`, `EDISPLAY_SERVER_HOST`, `EDISPLAY_SERVER_DIR`, `EDISPLAY_PORT` and `EDISPLAY_BASE_URL` in `.env`; set any of them in the environment to override it for one run.

## What is where

On the server, in `~/docker/edisplay/` (or `EDISPLAY_SERVER_DIR`):

| Path | Contents |
|---|---|
| `config.yaml` | The live config. Edit it, then `docker compose restart`. |
| `.env` | `EDISPLAY_ADMIN_TOKEN` (generated), `HA_TOKEN`, port, and the uid the container runs as. Mode 600. |
| `data/` | Generated device keys (`state.json`), pushed images, OTA firmware. Back this up. |

The service listens on `EDISPLAY_BASE_URL` (port `EDISPLAY_PORT`).
The web UI is at `/ui/`, and devices use the same address as their server URL.

On the Mac, `~/.config/edisplay/env` holds the URL and admin token for `edisp`.

## Connecting Home Assistant

The server starts in demo mode, with fake values, because it needs a token from Home Assistant that only you can create.
Point it at your Home Assistant, for example `http://homeassistant.local:8123`.

1. In Home Assistant open your profile, then Security, and create a long-lived access token named `edisplay`. It must belong to an administrator.
2. On the server put it in `~/docker/edisplay/.env` as `HA_TOKEN=...`.
3. In `~/docker/edisplay/config.yaml` delete `demo: true` and uncomment the `url` and `token` lines.
4. Edit the `home` and `energy` screens so they use your real entity ids. The Studio tab shows the result live.
5. `cd ~/docker/edisplay && docker compose up -d` (a restart does not re-read `.env`; `up -d` does).

Then add the snippets in `ha/` to Home Assistant so it can pin screens and alert on battery.
They use the admin token as `edisplay_bearer` in `secrets.yaml`.
If Home Assistant runs in a VM, check that the container can reach its address.

## Operating it

```sh
ssh "$EDISPLAY_SERVER_USER@$EDISPLAY_SERVER_HOST"
cd ~/docker/edisplay
docker compose logs -f edisplay     # requests, render warnings, device logs
docker compose ps                   # health
docker compose restart              # re-read config.yaml (clears in-memory telemetry)
```

- A validation error in `config.yaml` stops the container at startup with the reason in the log. Check a file first with `docker compose run --rm edisplay -check -config /config/config.yaml`.
- `docker compose down` does not delete `data/`.
- If Watchtower runs on the host: The compose file opts out, because the image is local and has no registry to pull from.

## Security

- Device endpoints trust the LAN. Anyone who can reach the server port and knows a configured MAC address can fetch that device's key. Do not forward the port to the internet.
- The admin token is the only credential for the UI and API. It is passed in a header by `edisp` and kept in browser local storage by the UI.
- The OTA download path is public by necessity, since a bootloader has no credentials. It serves only files you uploaded as firmware.
