#!/usr/bin/env bash
# Functional flow suite. Run inside the build container:
#   bash /kindle/tests/run_flows.sh /kindle/edisplay-kindle
set -euo pipefail
ROOT="${1:-/workspace}"
OUT="$ROOT/../build-test/flows"
rm -rf "$OUT"
mkdir -p "$OUT/root/data"
PORT=18814
LOG="$OUT/fixture.json"
TZ=America/Los_Angeles python3 "$ROOT/../tests/fixture_api.py" --port "$PORT" --log "$LOG" &
FX=$!
trap 'kill "$FX" "${XV:-}" "${PROXY_PID:-}" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do
  curl -sf -H "Access-Token: test-scribe-token" "http://127.0.0.1:$PORT/api/dashboard" >/dev/null && break
  sleep 0.1
done
# Every request goes through a local SOCKS5 relay, as on the device where it is
# the Tailscale daemon. The relay log proves the client really used it.
PROXY_PORT=$((PORT + 1))
: > "$OUT/proxy.log"
python3 "$(dirname "$0")/socks_proxy.py" "$PROXY_PORT" "$OUT/proxy.log" &
PROXY_PID=$!
cat > "$OUT/root/config.ini" <<EOF
base_url=http://127.0.0.1:$PORT/api
device_id=scribe-test
access_token=test-scribe-token
interactive=1
proxy=socks5h://127.0.0.1:$PROXY_PORT
sleep_after_seconds=60
wake_at=20:00
EOF
if pkg-config --exists cjson; then JSON_PC=cjson; else JSON_PC=libcjson; fi
g++ -std=c++11 -w -I"$ROOT/src" "$ROOT/../tests/flows.cpp" -o "$OUT/flows" $(pkg-config --cflags --libs gtk+-2.0 "$JSON_PC") -pthread
Xvfb :97 -screen 0 2480x1860x24 -nolisten tcp -ac &
XV=$!
sleep 1
DISPLAY=:97 TZ=America/Los_Angeles timeout 400 "$OUT/flows" "$OUT/root" "$PORT"

echo "== proxy assertions =="
# The client must have reached the API, and downloaded the picture, via the relay.
grep -q "^CONNECT 127.0.0.1:$PORT$" "$OUT/proxy.log" || { echo "FAIL: no request went through the SOCKS proxy"; exit 1; }
[ "$(grep -c "^CONNECT 127.0.0.1:$PORT$" "$OUT/proxy.log")" -ge 10 ] || { echo "FAIL: too few proxied requests"; exit 1; }
echo "PASS: $(grep -c "^CONNECT" "$OUT/proxy.log") client connections went through the SOCKS proxy"
echo "== fixture assertions =="
python3 - "$LOG" <<'PY'
import json, re, sys
records = json.load(open(sys.argv[1]))["records"]
def pick(kind, method=None, **match):
    out = []
    for r in records:
        if r["kind"] != kind or (method and r["method"] != method):
            continue
        if all(r["body"].get(k) == v for k, v in match.items()):
            out.append(r)
    return out

assert all(r["token"] == "test-scribe-token" for r in records), "a request lacked the device token"
assert all(r["body"].get("request_id") for r in records), "a request lacked request_id"

s = pick("timer", action="settings")
w = [r for r in s if r["body"]["name"] == "Writing"]
assert w, f"recent name not sent: {s}"
assert w[-1]["body"]["focus_minutes"] == 30 and w[-1]["body"]["break_minutes"] == 5, f"stepper minutes: {w[-1]['body']}"
starts = pick("timer", action="start")
assert [r["body"].get("phase", "focus") for r in starts] == ["focus", "break", "focus", "focus"], f"focus, break, focus, focus expected: {[r['body'] for r in starts]}"
assert starts[0]["body"]["name"] == "Quick" and starts[1]["body"]["name"] == "Quick", starts
assert starts[2]["body"]["name"] == "Deep work" and starts[3]["body"]["name"] == "Over time", starts
assert len(pick("timer", action="stop")) == 3, "the break, Deep work and Over time were each stopped once"

lay = pick("calendar", "POST", name="Partner pick")
assert len(lay) == 1 and lay[0]["body"]["calendar_id"] == "partner", f"new event must go to the chosen calendar: {lay}"
hides = json.load(open(sys.argv[1])).get("hide_queries", [])
assert hides and all(h == ["partner"] for h in hides), f"the client must send hide=partner while Partner is switched off: {hides}"

blob = json.load(open(sys.argv[1]))
fe = [r for r in records if r["kind"] == "focus"]
patches = [r for r in fe if r["method"] == "PATCH"]
dels = [r for r in fe if r["method"] == "DELETE"]
assert len(patches) == 1 and patches[0]["path"].endswith("/f1") and patches[0]["body"]["name"] == "Deep work 2", f"one accepted rename expected: {patches}"
assert re.search(r"T21:00:00-0[78]:00$", patches[0]["body"]["start"]) and re.search(r"T22:45:00-0[78]:00$", patches[0]["body"]["end"]), patches[0]["body"]
assert len(dels) == 1 and "/f2?" in dels[0]["path"] and "request_id=" in dels[0]["path"] and "revision=" in dels[0]["path"], f"No must not delete; Yes deletes once: {dels}"
refused = blob["focus_refused"]
assert len(refused) == 1 and refused[0]["message"] == "Overlaps Review, 22:45 - 23:15", f"the overlapping edit must have been sent and refused: {refused}"

c = pick("calendar", "POST", name="Flow test")
assert len(c) == 1, f"event create count {len(c)}"
b = c[0]["body"]
assert b["all_day"] is False and b["calendar_id"] == "primary", b
assert re.search(r"T10:00:00-0[78]:00$", b["start"]) and re.search(r"T11:00:00-0[78]:00$", b["end"]), b
assert b["description"] == "made by the flow test", b

p = pick("calendar", "PATCH")
assert len(p) == 1 and p[0]["path"].endswith("/e1"), f"patch: {p}"
assert p[0]["if_match"] == '"etag-1"', f"PATCH If-Match: {p[0]['if_match']}"
assert p[0]["body"]["name"] == "Standup renamed", p[0]["body"]

d = pick("calendar", "DELETE")
assert len(d) == 1, f"deletes: {len(d)} (cancel must not delete)"
assert "/e1" in d[0]["path"] and "calendar_id=primary" in d[0]["path"], d[0]["path"]
assert re.search(r"[?&]request_id=[^&]+", d[0]["path"]), f"the real server reads request_id from the query: {d[0]['path']}"
assert d[0]["if_match"] == '"etag-1"', f"DELETE If-Match: {d[0]['if_match']}"

t = pick("thermostat", "POST")
assert len(t) == 2, t
assert t[0]["body"]["target"] == 71 and t[0]["body"]["mode"] == "heat", t
assert t[1]["body"]["mode"] == "off" and "target" not in t[1]["body"], f"mode-only request expected: {t[1]}"
from datetime import datetime
from zoneinfo import ZoneInfo
today = datetime.now(ZoneInfo("America/Los_Angeles")).date().isoformat()
tr = [r for r in records if r["kind"] == "tracker"]
resets = [r for r in tr if r["path"].endswith("/trackers/reset")]
assert len(resets) == 1 and resets[0]["body"]["tracker_id"] == "alpha", f"cancel must not reset; resets: {resets}"
checks = [r for r in tr if r["path"].endswith("/trackers/check-in")]
got = {(r["body"]["tracker_id"], r["body"]["on_track"]) for r in checks}
assert got == {("bravo", False), ("charlie", True)}, f"check-ins: {got}"
assert all(r["body"]["date"] == today for r in checks), "check-ins must be filed under the server's local date"
assert all(r["method"] == "POST" for r in tr)
print("PASS: fixture saw settings, create, patch, delete (once), thermostat with correct headers and bodies")
PY
