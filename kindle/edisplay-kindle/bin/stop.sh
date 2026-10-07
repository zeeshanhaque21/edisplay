#!/bin/sh
# Ask a running dashboard to quit; terminate it if it does not within 3 seconds.
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
mkdir -p "$ROOT/data"
touch "$ROOT/data/stop"
sleep 3
PIDS=$(pidof edisplay-kindle)
[ -n "$PIDS" ] && kill -TERM $PIDS
rm -f "$ROOT/data/stop"
