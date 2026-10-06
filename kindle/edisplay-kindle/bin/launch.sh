#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
umask 077
mkdir -p "$ROOT/data"
if [ ! -x "$ROOT/bin/edisplay-kindle" ]; then
  chmod +x "$ROOT/bin/edisplay-kindle"
fi
# KUAL launches actions synchronously; detach so it can close its own window.
"$ROOT/bin/edisplay-kindle" >>"$ROOT/data/app.log" 2>&1 </dev/null &
