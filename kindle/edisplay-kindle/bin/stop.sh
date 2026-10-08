#!/bin/sh
# Ask a running dashboard to quit; terminate it if it does not within 3 seconds.
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
mkdir -p "$ROOT/data"
touch "$ROOT/data/stop"
sleep 3
PIDS=$(pidof edisplay-kindle)
[ -n "$PIDS" ] && kill -TERM $PIDS
rm -f "$ROOT/data/stop"
# The sleep manager exits on its own once the dashboard is gone; clear its pid file.
SP=$(cat /tmp/edisplay-sleeper.pid 2>/dev/null)
[ -n "$SP" ] && grep -q sleeper "/proc/$SP/cmdline" 2>/dev/null && kill "$SP" 2>/dev/null
rm -f /tmp/edisplay-sleeper.pid
