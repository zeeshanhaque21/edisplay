#!/usr/bin/env bash
# Desktop page-navigation capture. Run inside the build container:
#   bash /kindle/tests/run_pages_shot.sh /kindle/edisplay-kindle
set -euo pipefail
ROOT="${1:-/workspace}"
OUT="$ROOT/../build-test/pages"
mkdir -p "$OUT/root/data"
PORT=18813
TZ=America/Los_Angeles python3 "$ROOT/../tests/fixture_api.py" --port "$PORT" --log "$OUT/fixture.json" &
FX=$!
trap 'kill "$FX" "${XV:-}" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  curl -sf -H "Access-Token: test-scribe-token" "http://127.0.0.1:$PORT/api/dashboard" >/dev/null && break
  sleep 0.1
done
cat > "$OUT/root/config.ini" <<EOF
base_url=http://127.0.0.1:$PORT/api
device_id=scribe-test
access_token=test-scribe-token
interactive=1
EOF
if pkg-config --exists cjson; then JSON_PC=cjson; else JSON_PC=libcjson; fi
g++ -std=c++11 -w -I"$ROOT/src" "$ROOT/../tests/pages_shot.cpp" -o "$OUT/pages_shot" $(pkg-config --cflags --libs gtk+-2.0 "$JSON_PC") -pthread
Xvfb :98 -screen 0 2480x1860x24 -nolisten tcp -ac &
XV=$!
sleep 1
DISPLAY=:98 TZ=America/Los_Angeles timeout 120 "$OUT/pages_shot" "$OUT/root" "$OUT"
