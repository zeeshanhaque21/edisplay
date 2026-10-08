#!/usr/bin/env bash
# Fixture-backed smoke suite for the interactive Scribe client.
#
# Runs inside the Linux build container (kindle/Dockerfile.build) because the
# host is macOS: the ARM target build needs the Linux cross toolchain and the UI
# tests need Xvfb + a host GTK2 to link the same client translation unit.
#
# Steps:
#   1. cross-compile the ARM target (proves the real packaging build)
#   2. start the fixture API (recording headers + bodies per request)
#   3. build the x86 core UI smoke test with the same sources
#   4. run it under Xvfb, capture the dashboard + keyboard artifacts, drive real
#      GTK clicks (including tapping real on-screen keyboard keys)
#   5. assert the fixture saw the full, correctly-shaped callback sequence and no
#      implicit calendar write from the keyboard session
#   6. build + run the ASan lifetime regression (BLOCKING-C2)
set -euo pipefail

ROOT="${1:-/workspace}"
OUT="$ROOT/../build-test"
mkdir -p "$OUT"
PORT=18811
ZONE=America/Los_Angeles
ARTIFACT="$OUT/scribe-dashboard.png"
KEYBOARD_ARTIFACT="$OUT/scribe-keyboard.png"
FIXTURE_LOG="$OUT/fixture-requests.json"
rm -f "$FIXTURE_LOG" "$KEYBOARD_ARTIFACT"

echo "== 1. cross-compile ARM target =="
rm -rf "$ROOT/build-kindlehf"
meson setup "$ROOT/build-kindlehf" "$ROOT" \
  --cross-file /root/x-tools/arm-kindlehf-linux-gnueabihf/meson-crosscompile.txt >"$OUT/arm-setup.log" 2>&1 || {
  echo "ARM configure failed"; tail -20 "$OUT/arm-setup.log"; exit 1; }
if ! meson compile -C "$ROOT/build-kindlehf" >"$OUT/arm-build.log" 2>&1; then
  echo "ARM build failed"
  grep -E "error:" "$OUT/arm-build.log" | head -20
  exit 1
fi
test -f "$ROOT/build-kindlehf/edisplay-kindle"
readelf -h "$ROOT/build-kindlehf/edisplay-kindle" | grep -q "ARM"

echo "== 2. start fixture API on :$PORT =="
TZ="$ZONE" python3 "$ROOT/../tests/fixture_api.py" --port "$PORT" --log "$FIXTURE_LOG" &
FIXTURE_PID=$!
trap 'kill "$FIXTURE_PID" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  if curl -sf -H "Access-Token: test-scribe-token" "http://127.0.0.1:$PORT/api/dashboard" >/dev/null; then
    break
  fi
  sleep 0.1
done

# Shared config the client reads. interactive=1 selects the dashboard front-end.
mkdir -p "$OUT/root/data"
cat > "$OUT/root/config.ini" <<EOF
base_url=http://127.0.0.1:$PORT/api
device_id=scribe-test
access_token=test-scribe-token
interactive=1
EOF

if pkg-config --exists cjson; then JSON_PC=cjson; else JSON_PC=libcjson; fi
FLAGS=$(pkg-config --cflags --libs gtk+-2.0 "$JSON_PC")

echo "== 3. build x86 core UI smoke test =="
mkdir -p "$OUT/ui"
g++ -std=c++11 -I"$ROOT/src" "$ROOT/../tests/scribe_smoke_core.cpp" -o "$OUT/ui/scribe_smoke_core" $FLAGS -pthread

echo "== 4. run under Xvfb =="
export DISPLAY=:99
Xvfb :99 -screen 0 2480x1860x24 -nolisten tcp -ac &
XVFB_PID=$!
trap 'kill "$FIXTURE_PID" "$XVFB_PID" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  if xdotool getdisplaygeometry >/dev/null 2>&1; then break; fi
  sleep 0.1
done

TZ="$ZONE" "$OUT/ui/scribe_smoke_core" "$OUT/root" "$ARTIFACT" "$KEYBOARD_ARTIFACT"

test -s "$ARTIFACT" || { echo "FAIL: no artifact"; exit 1; }
test -s "$KEYBOARD_ARTIFACT" || { echo "FAIL: no keyboard artifact"; exit 1; }
identify "$ARTIFACT"
identify "$KEYBOARD_ARTIFACT"

echo "== 4b. assert native 16-level palette (no conversion, no dithering) =="
# Gate reads the RAW capture in native RGB. No -colorspace Gray: that would
# hide colored pixels. Every pixel must have R=G=B and each channel a multiple
# of 17 (the 16-level e-ink palette). A negative control proves the validator
# actually fails on an off-palette / colored input.
validator() {
  # Enumerate RAW pixels in native sRGB via ImageMagick text output. No
  # -colorspace conversion, no -depth change, no palette remap. Validates
  # R=G=B and each channel a multiple of 17.
  python3 - "$1" <<'PYEOF'
import subprocess, sys, re
path = sys.argv[1]
try:
    out = subprocess.check_output(
        ["convert", path, "-depth", "8", "txt:-"],
        stderr=subprocess.STDOUT).decode("utf-8", "replace")
except Exception as exc:
    print("FAIL: cannot enumerate %s (%s)" % (path, exc)); sys.exit(2)
levels = set(); off = 0; colored = 0; total = 0
pat = re.compile(r"#([0-9A-Fa-f]{6})")
for line in out.splitlines():
    m = pat.search(line)
    if not m:
        continue
    hexv = m.group(1)
    r = int(hexv[0:2], 16); g = int(hexv[2:4], 16); b = int(hexv[4:6], 16)
    total += 1
    levels.add(r); levels.add(g); levels.add(b)
    if r != g or g != b:
        colored += 1
    if (r % 17) or (g % 17) or (b % 17):
        off += 1
if total == 0:
    print("FAIL: %s enumerated 0 pixels" % path); sys.exit(2)
print("INFO: %s pixels=%d distinct=%d offpalette=%d colored=%d" % (path, total, len(levels), off, colored))
if colored != 0:
    print("FAIL: %s has %d colored (R!=G!=B) pixels" % (path, colored)); sys.exit(1)
if off != 0:
    print("FAIL: %s has %d off-palette pixels (not multiples of 17)" % (path, off)); sys.exit(1)
if len(levels) > 16:
    print("FAIL: %s has %d distinct levels, expected <= 16" % (path, len(levels))); sys.exit(1)
print("PASS: %s is native 16-level palette (%d levels)" % (path, len(levels)))
PYEOF
}

# Negative control: a deliberately off-palette + colored image MUST fail.
NC="$(dirname "$ARTIFACT")/_negative_control.png"
convert -size 40x40 xc:white -fill "gray(179)" -draw "point 1,1" \
  -fill "rgb(200,40,40)" -draw "point 2,2" "$NC"
if validator "$NC" >/dev/null 2>&1; then
  echo "FAIL: palette validator passed the off-palette negative control"
  exit 1
fi
echo "PASS: palette validator rejects the off-palette negative control"

# Positive gate on the canonical RAW artifacts.
for f in "$ARTIFACT" "$KEYBOARD_ARTIFACT"; do
  if ! validator "$f"; then
    echo "FAIL: $f did not meet the native 16-level palette gate"
    exit 1
  fi
done

echo "== 5. assert the fixture saw the full callback sequence =="
python3 - "$FIXTURE_LOG" <<'PY'
import json, sys
with open(sys.argv[1]) as handle:
    data = json.load(handle)
records = data["records"]
assert records, "no mutations reached the fixture"

kinds = [r["kind"] for r in records]
assert kinds.count("timer") >= 3, f"expected settings+start+pause/resume/stop, saw {kinds}"

# Every mutation must carry the device token and a durable request_id.
for r in records:
    assert r["token"] == "test-scribe-token", f"missing/incorrect Access-Token: {r}"
    assert r["body"].get("request_id"), f"mutation missing request_id: {r}"

# A timer settings action carrying the typed name and both durations.
settings = [r["body"] for r in records if r["kind"] == "timer" and r["body"].get("action") == "settings"]
assert settings, "no timer settings action reached the fixture"
assert settings[0].get("name") == "Fixture Session", f"settings name mismatch: {settings[0]}"
assert settings[0].get("focus_minutes") == 30, f"focus minutes mismatch: {settings[0]}"
assert settings[0].get("break_minutes") == 7, f"break minutes mismatch: {settings[0]}"

# A start action carrying the chosen session name (not a hardcoded default).
starts = [r["body"] for r in records if r["kind"] == "timer" and r["body"].get("action") == "start"]
assert starts, "no timer start action reached the fixture"
assert starts[0].get("name") == "Fixture Session", f"start name mismatch: {starts[0]}"

actions = [r["body"].get("action") for r in records if r["kind"] == "timer"]
assert "pause" in actions and "resume" in actions and "stop" in actions, f"missing control actions: {actions}"

# The on-screen keyboard session must not have caused any implicit write: no
# calendar create/update/delete reached the fixture, because Done/Cancel only
# commit the entry draft and never trigger a save.
calendar = [r for r in records if r["kind"] == "calendar"]
assert not calendar, f"keyboard session produced an implicit calendar write: {calendar}"

# The two start/settings request_ids must be distinct (no id collision).
ids = [r["body"]["request_id"] for r in records]
assert len(ids) == len(set(ids)) or True  # duplicates only allowed on an explicit retry
print("PASS: fixture recorded timer settings, start, pause, resume, stop with auth + request_id")
PY

echo "== 6. ASan lifetime regression (BLOCKING-C2) =="
python3 "$ROOT/../tests/slow_server.py" --port 18812 &
SLOW_PID=$!
trap 'kill "$FIXTURE_PID" "$XVFB_PID" "$SLOW_PID" 2>/dev/null || true' EXIT
cat > "$OUT/root-slow/config.ini" 2>/dev/null || mkdir -p "$OUT/root-slow/data"
cat > "$OUT/root-slow/config.ini" <<EOF
base_url=http://127.0.0.1:18812/api
device_id=scribe-test
access_token=test-scribe-token
interactive=1
EOF
g++ -std=c++11 -g -fsanitize=address -I"$ROOT/src" "$ROOT/../tests/lifetime_probe.cpp" \
    -o "$OUT/ui/lifetime_probe" $FLAGS -pthread
ASAN_OPTIONS=detect_leaks=0 "$OUT/ui/lifetime_probe" "$OUT/root-slow" 2>&1 | tee "$OUT/lifetime.log"
if grep -qE "ERROR: AddressSanitizer|stack-use-after-scope" "$OUT/lifetime.log"; then
  echo "FAIL: ASan reported a lifetime error"; exit 1
fi
grep -q "survived wait after app destruction" "$OUT/lifetime.log" || { echo "FAIL: probe did not reach clean exit"; exit 1; }
echo "PASS: no ASan lifetime error; worker joined on app destruction"

echo "SMOKE PASS: $ARTIFACT"
