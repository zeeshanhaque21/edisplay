#!/usr/bin/env bash
# Fixture-backed smoke test for the interactive Scribe client.
#
# Runs inside the Linux build container (kindle/Dockerfile.build) because the
# host is macOS: the ARM target build needs the Linux cross toolchain and the
# UI test needs Xvfb + a host GTK2 to link the same client translation unit.
#
# Steps:
#   1. cross-compile the ARM target (proves the real packaging build)
#   2. start the fixture API
#   3. build the UI smoke test for x86 with the same sources
#   4. run it under Xvfb, capture the rendered artifact, assert the timer
#      callback reached the fixture
set -euo pipefail

ROOT="${1:-/workspace}"
OUT="$ROOT/../build-test"
mkdir -p "$OUT"
PORT=18811
ARTIFACT="$OUT/scribe-dashboard.png"
FIXTURE_LOG="$OUT/fixture-requests.json"

echo "== 1. cross-compile ARM target =="
meson setup --reconfigure --cross-file /root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt "$ROOT/build-kindlehf" >/dev/null
meson compile -C "$ROOT/build-kindlehf"
test -f "$ROOT/build-kindlehf/edisplay-kindle"
readelf -h "$ROOT/build-kindlehf/edisplay-kindle" | grep -q "ARM"

echo "== 2. start fixture API on :$PORT =="
python3 "$ROOT/../tests/fixture_api.py" --port "$PORT" --log "$FIXTURE_LOG" &
FIXTURE_PID=$!
trap 'kill "$FIXTURE_PID" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  if curl -sf -H "Access-Token: test-scribe-token" "http://127.0.0.1:$PORT/api/dashboard" >/dev/null; then
    break
  fi
  sleep 0.1
done

echo "== 3. build x86 UI smoke test =="
mkdir -p "$OUT/ui"
if pkg-config --exists cjson; then
  JSON_PC=cjson
else
  JSON_PC=libcjson
fi
FLAGS=$(pkg-config --cflags --libs gtk+-2.0 "$JSON_PC")
g++ -std=c++11 -I"$ROOT/src" "$ROOT/../tests/scribe_smoke.cpp" -o "$OUT/ui/scribe_smoke" $FLAGS -pthread

echo "== 4. run under Xvfb =="
mkdir -p "$OUT/root/data"
cat > "$OUT/root/config.ini" <<EOF
base_url=http://127.0.0.1:$PORT/api
device_id=scribe-test
access_token=test-scribe-token
interactive=1
EOF
export DISPLAY=:99
Xvfb :99 -screen 0 2480x1860x24 -nolisten tcp -ac &
XVFB_PID=$!
trap 'kill "$FIXTURE_PID" "$XVFB_PID" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  if xdotool getdisplaygeometry >/dev/null 2>&1; then break; fi
  sleep 0.1
done

"$OUT/ui/scribe_smoke" "$OUT/root" "$ARTIFACT"

test -s "$ARTIFACT" || { echo "FAIL: no artifact"; exit 1; }
identify "$ARTIFACT"

echo "== 5. assert fixture saw the timer callback =="
python3 - "$FIXTURE_LOG" <<'PY'
import json, sys
with open(sys.argv[1]) as handle:
    data = json.load(handle)
assert data["timer_actions"], "no timer mutation reached the fixture"
action = data["timer_actions"][0]
assert action.get("request_id"), "mutation missing request_id"
assert action["action"] == "start", f"unexpected action {action}"
print("PASS: fixture recorded timer action", action["action"])
PY

echo "SMOKE PASS: $ARTIFACT"
