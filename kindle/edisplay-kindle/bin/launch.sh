#!/bin/sh
set -eu
# KUAL launches actions synchronously; detach so it can close its own window.
# Usage:
#   launch.sh              -> interactive Calendar + Pomodoro dashboard
#   launch.sh --dashboard  -> same, explicit
#   launch.sh --image      -> legacy image viewer / return-to-reading client
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
umask 077
mkdir -p "$ROOT/data"
if [ ! -x "$ROOT/bin/edisplay-kindle" ]; then
  chmod +x "$ROOT/bin/edisplay-kindle"
fi

# Reach the server over Tailscale when the config asks for a proxy and the
# optional userspace daemon is installed (see docs). It keeps its own login, so
# starting it is all that is needed; it is a no-op when already running.
TS=/mnt/us/tailscale
if grep -q '^proxy=' "$ROOT/config.dashboard.ini" 2>/dev/null && [ -x "$TS/tailscaled" ] && [ -z "$(pidof tailscaled)" ]; then
  mkdir -p /var/run/tailscale "$TS/state"
  GOGC=50 GOMEMLIMIT=40MiB "$TS/tailscaled" --tun=userspace-networking --socks5-server=127.0.0.1:1055 \
    --state="$TS/state/tailscaled.state" --socket=/var/run/tailscale/tailscaled.sock \
    >"$TS/tailscaled.log" 2>&1 </dev/null &
fi

MODE=--dashboard
if [ "$#" -gt 0 ]; then
  case "$1" in
    --image) MODE= ;;
    --dashboard|--interactive) MODE=--dashboard ;;
    *) MODE="$1" ;;
  esac
fi

# Optional deep sleep between uses (needs sleep_after_seconds in the config).
if [ "$MODE" = "--dashboard" ] && grep -q '^sleep_after_seconds=' "$ROOT/config.dashboard.ini" 2>/dev/null; then
  setsid sh "$ROOT/bin/sleeper.sh" </dev/null >/dev/null 2>&1 &
fi

if [ -n "$MODE" ]; then
  "$ROOT/bin/edisplay-kindle" "$MODE" >>"$ROOT/data/app.log" 2>&1 </dev/null &
else
  "$ROOT/bin/edisplay-kindle" >>"$ROOT/data/app.log" 2>&1 </dev/null &
fi
