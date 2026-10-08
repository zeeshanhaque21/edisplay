# Deploying the Kindle Scribe dashboard

This directory holds everything needed to deploy the Focus & Family dashboard: an isolated server instance on a home server (the "beta server") and the client on a Kindle Scribe.
Every personal value (hosts, addresses, accounts, places) comes from `.env` in the repo root; nothing personal is stored in the repo.

## What gets deployed

| Piece | Where | How |
|---|---|---|
| Beta server (`edisplayd`, arm64) | The server host, under `SCRIBE_BETA_BASE_DIR/releases/<release>/` | `deploy.py server RELEASE` |
| Google Calendar access | `SCRIBE_BETA_OAUTH_DIR` on the server host | `calendar-auth.py` (once) |
| Kindle client and scripts | `/mnt/us/extensions/edisplay-kindle/` on the Scribe | `deploy.py kindle-install`, then `deploy.py client` for updates |
| Home-screen tile "Focus & Family" | `/mnt/us/documents/edisplay-focus.sh` | installed by `kindle-install` |
| Scribe settings (`config.dashboard.ini`) | the same directory | written by `kindle-install` from `.env` |

The server's admin key and the Scribe's device key are generated on the server host (mode 600, in `SCRIBE_BETA_BASE_DIR/state/`).
`kindle-install` copies the device key from the server straight to the Scribe without printing it.

## Before you start

On your computer: `ssh` access to the server host with a key, Go, Docker, Python 3, and the Kindle toolchain (`KINDLE_XTOOLS`, see [`kindle/edisplay-kindle/README.md`](../../kindle/edisplay-kindle/README.md)).

On the server host: Python 3 (for the swap script), and a directory you own for `SCRIBE_BETA_BASE_DIR`.
The server binary is cross-compiled for arm64; pass `--arch amd64` to `deploy.py server` for an x86 host.

On the Scribe, set these up by hand once (they are device prerequisites, not part of this repo):

1. A jailbroken Scribe with KUAL installed.
2. SSH as root with an empty password, on the port in `SCRIBE_SSH_PORT`. Pin its host key under the alias in `SCRIBE_SSH_HOSTKEY` (`ssh-keyscan -p PORT HOST`, then replace the host in `~/.ssh/known_hosts` with the alias).
3. Optional, only if the server is reachable through Tailscale rather than your LAN: the userspace `tailscaled` and `tailscale` binaries in `/mnt/us/tailscale/`, logged in. `launch.sh` starts it for you and the client reaches the server through its SOCKS5 proxy; put `socks5h://127.0.0.1:1055` in `SCRIBE_PROXY`.
4. Optional: KOReader's `fbink` at `/mnt/us/koreader/fbink`, used to flash the screen clear every few minute updates while sleeping.

## Steps

```sh
cp .env.example .env              # edit every value
python3 ops/scribe-beta/deploy.py check
```

`check` prints what `.env` resolves to (no secrets), proves the server config renders, and tests both SSH paths.
The Scribe must be awake for its check; press the power button.

1. **Google Calendar.** Create an OAuth client (type Desktop app, Calendar API enabled) in the Google Cloud console, download its JSON, then:

   ```sh
   python3 ops/scribe-beta/calendar-auth.py ~/Downloads/client_secret.json
   ```

   Open the printed URL signed in as `GOOGLE_ACCOUNT` and approve. The token and client file are copied to `SCRIBE_BETA_OAUTH_DIR` (mode 600).

2. **Server.** Choose any release name; use a new one for every update.

   ```sh
   python3 ops/scribe-beta/deploy.py server r1
   ```

   It builds the binary, renders `config.yaml` from `.env`, uploads both, and starts the server with a verified restart: it only stops the running process after confirming that its binary is the previous release, and it prints `healthy` once `/healthz` answers.
   With `HASS_DEMO=false` it needs the Home Assistant token on the host: set `HASS_TOKEN` in `.env` for the first run (it is written to `state/hass-token`, mode 600, and never printed), then clear it.

3. **Scribe.**

   ```sh
   python3 ops/scribe-beta/deploy.py build-image     # once: the cross-compile image
   python3 ops/scribe-beta/deploy.py kindle-install
   ```

   Then open KUAL > edisplay Kindle, or tap "Focus & Family" on the home screen.
   `config.dashboard.ini` is kept if it already exists; pass `--force-config` to rewrite it.

## Updating

```sh
python3 ops/scribe-beta/deploy.py server r2     # server changes
python3 ops/scribe-beta/deploy.py client        # client changes (build, install, relaunch)
```

## Files

| File | Purpose |
|---|---|
| `deploy.py` | `check`, `render`, `build-image`, `server`, `client`, `kindle-install` |
| `config.yaml` | Server config template. `${NAME}` values come from `.env`; `EDISPLAY_*` secrets are read by the server at start-up. |
| `render_config.py` | Fills the template from `.env` (also `python3 render_config.py` prints it) |
| `prepare-env.py` | Runs on the server host: creates the private keys and starts the server without printing credentials |
| `calendar-auth.py` | One-time Google authorisation, then installs the credential on the server host |
| `kindle-ssh.py` | SSH/SCP transport for the Scribe (empty password, pinned host key) |
| `envfile.py` | `.env` loader shared by the scripts |
| `test_deploy_tools.py`, `test_prepare_env.py` | Tests: `python3 test_deploy_tools.py` |

## Keeping personal data out of git

`python3 ops/check_private_data.py` searches every tracked file for the values in your `.env` (and for the extra words in `PRIVACY_CHECK_EXTRA`) and fails if it finds one.
Run it before pushing.

## Troubleshooting

- `Missing in .env: NAME`: the variable is documented in `.env.example`; copy it over.
- The Scribe does not answer: it sleeps between wakes. Press the power button, or create `data/stay-awake` in the extension directory while you work.
- `uploaded binary checksum mismatch` or `refusing to stop pid`: the running server is not the release recorded in `releases/current`. Check `SCRIBE_BETA_BASE_DIR/releases/` on the host before retrying.
