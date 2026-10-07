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

MODE=--dashboard
if [ "$#" -gt 0 ]; then
  case "$1" in
    --image) MODE= ;;
    --dashboard|--interactive) MODE=--dashboard ;;
    *) MODE="$1" ;;
  esac
fi

if [ -n "$MODE" ]; then
  "$ROOT/bin/edisplay-kindle" "$MODE" >>"$ROOT/data/app.log" 2>&1 </dev/null &
else
  "$ROOT/bin/edisplay-kindle" >>"$ROOT/data/app.log" 2>&1 </dev/null &
fi
