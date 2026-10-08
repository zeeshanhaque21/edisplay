"""Fixture API implementing the shared interactive Scribe HTTP contract.

The client worker is exercised against this fixture while the real server
agent builds the same endpoints. It speaks plain JSON, authenticates with the
`Access-Token` header, keeps a revision counter, and returns the full dashboard
state after every mutation so the client never infers a transition.

Every request appends a durable record (method, path, headers, body) to the log
on each mutation, so the smoke test can assert auth, schema, revision,
request_id idempotency and conditional ETag usage rather than counting 200s.

Run standalone:
    python3 tests/fixture_api.py --port 18811 --log /path/requests.log
"""
import argparse
import json
import threading
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

DEVICE_TOKEN = "test-scribe-token"
REVISION = {"value": 1}
REQUESTS = {"count": 0, "records": [], "hide_queries": [], "focus_refused": []}
# A retained name list the fixture serves and extends on each settings/start.
RECENT_NAMES = ["Deep work", "Writing", "Reading"]
# Injected fault mode, set by the harness for a specific request index.
FAULT = {"mode": None}
LOCK = threading.Lock()
LOG_PATH = {"value": None}


def dump_requests():
    """Persist the request log after every mutation.

    Dumping only in atexit loses the log when the harness kills the process
    with a signal (the trap path), so the timer-action assertion would read a
    stale or missing file. Writing on each mutation makes the evidence durable.
    """
    path = LOG_PATH["value"]
    if not path:
        return
    with LOCK:
        snapshot = {"count": REQUESTS["count"], "records": list(REQUESTS["records"]),
                    "hide_queries": list(REQUESTS["hide_queries"]),
                    "focus_refused": list(REQUESTS["focus_refused"])}
    try:
        with open(path, "w") as handle:
            json.dump(snapshot, handle)
            handle.flush()
    except OSError:
        pass


DUE = {"on": False}  # POST /__due makes the evening check-in due
PICTURE_ID = "0123456789abcdef"


def picture_png():
    """A 620x210 8-bit gray gradient on the 16-level palette (multiples of 17)."""
    import struct
    import zlib
    w, h = 620, 210
    row = b"\x00" + bytes(((x * 16 // w) % 16) * 17 for x in range(w))
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 0, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(row * h)) + chunk(b"IEND", b""))


def pacific_today():
    from zoneinfo import ZoneInfo
    return datetime.now(ZoneInfo("America/Los_Angeles")).date()


def local_z(hour, minute, day_offset=0):
    """Pacific wall-clock time on the current Pacific day, as a UTC Z string."""
    from datetime import timedelta
    from zoneinfo import ZoneInfo
    day = pacific_today() + timedelta(days=day_offset)
    wall = datetime(day.year, day.month, day.day, hour, minute, tzinfo=ZoneInfo("America/Los_Angeles"))
    return wall.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def now_rfc3339():
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def _utc(dt):
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _parse(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def focus_entries():
    """Finished focus slices: two adjacent ones, then whatever accepted edits and deletes did."""
    entries = [
        {"id": "f1", "name": "Deep work", "start": local_z(21, 0), "end": local_z(22, 45)},
        {"id": "f2", "name": "Review", "start": local_z(22, 45), "end": local_z(23, 15)},
    ]
    for record in REQUESTS["records"]:
        if record["kind"] != "focus":
            continue
        fid = record["path"].split("?")[0].rsplit("/", 1)[1]
        if record["method"] == "DELETE":
            entries = [e for e in entries if e["id"] != fid]
        else:
            for e in entries:
                if e["id"] == fid:
                    e["name"] = record["body"]["name"]
                    e["start"] = _utc(_parse(record["body"]["start"]))
                    e["end"] = _utc(_parse(record["body"]["end"]))
    for e in entries:
        seconds = int((_parse(e["end"]) - _parse(e["start"])).total_seconds())
        e["focused_seconds"] = seconds
        e["intervals"] = [{"start": e["start"], "end": e["end"]}]
    return entries


def dashboard_state():
    started = datetime.now(timezone.utc).replace(microsecond=0)
    # The fixture pins the timezone to the contract zone and reports a fixed
    # server time so the renderer's zone conversion is deterministic: 2026-10-06
    # 21:42Z is 14:42 PDT.
    server_time = "2026-10-06T21:42:38Z"
    timer_actions = [r for r in REQUESTS["records"] if r["kind"] == "timer"]
    # Replay the recorded actions into a small state machine so the dashboard
    # shows Pause/Resume/Stop exactly when the real server would.
    status = "idle"
    phase = "focus"
    for record in timer_actions:
        action = record["body"].get("action")
        if action == "start":
            phase = record["body"].get("phase", "focus")
            # A focus session named "Quick..." finishes at once, so tests can see
            # what the user is offered when a session ends.
            status = "completed" if (phase == "focus" and str(record["body"].get("name", "")).startswith("Quick")) else "running"
        elif action == "resume":
            status = "running"
        elif action == "pause":
            status = "paused"
        elif action in ("stop", "reset"):
            status = "idle"
    started_focus = status == "running"
    settings = [r["body"] for r in timer_actions if r["body"].get("action") == "settings"]
    focus_minutes = settings[-1].get("focus_minutes", 25) if settings else 25
    break_minutes = settings[-1].get("break_minutes", 5) if settings else 5
    started_name = None
    for record in timer_actions:
        if record["body"].get("action") == "start":
            started_name = record["body"].get("name")
    # A session named "Over..." is five minutes past its plan, so tests see overtime.
    overtime = 300 if (status == "running" and str(started_name or "").startswith("Over")) else 0
    # Like Home Assistant: an off thermostat reports no target.
    thermo_mode, thermo_target = "heat", 70
    for record in REQUESTS["records"]:
        if record["kind"] == "thermostat":
            body = record["body"]
            thermo_mode = body.get("mode", thermo_mode)
            thermo_target = None if thermo_mode == "off" else body.get("target", thermo_target if thermo_target is not None else 70)
    # Trackers start at day 2; a reset or a slipped check-in makes today day 1.
    names = {"alpha": "Alpha", "bravo": "Bravo", "charlie": "Charlie"}
    tracker_days = {k: 2 for k in names}
    answered = set()
    for record in REQUESTS["records"]:
        if record["kind"] != "tracker":
            continue
        body = record["body"]
        tid = body.get("tracker_id")
        if tid not in tracker_days:
            continue
        if body.get("on_track") is not True:
            tracker_days[tid] = 1
        answered.add(tid)
    return {
        "revision": REVISION["value"],
        "server_time": server_time,
        "timezone": "America/Los_Angeles",
        "timer": {
            "status": status,
            "phase": phase,
            "name": started_name or (RECENT_NAMES[0] if RECENT_NAMES else ""),
            "deadline": (datetime.now(timezone.utc) + timedelta(seconds=1500 - 1800 * (overtime > 0))).strftime("%Y-%m-%dT%H:%M:%SZ") if status == "running" else None,
            "remaining_seconds": (0 if overtime else 1500) if status in ("running", "paused") else 0,
            "overtime_seconds": overtime,
            "focused_seconds": 300,
            "focus_minutes": focus_minutes,
            "break_minutes": break_minutes,
        },
        "recent_names": list(RECENT_NAMES),
        "focus_log": {
            "status": "ok",
            "pending_count": 0,
            "entries": focus_entries(),
        },
        "calendar": {
            "status": "ok",
            "calendars": [{"id": "primary", "name": "Primary", "writable": True},
                          {"id": "partner", "name": "Partner", "writable": True}],
            "events": [
                {"id": "e1", "calendar_id": "primary", "name": "Standup",
                 "description": "Daily sync", "start": local_z(14, 42),
                 "end": local_z(15, 42),
                 "all_day": False, "etag": "\"etag-1\"", "recurring_event_id": "", "writable": True},
                # Late-evening event: 23:00-23:59 PDT (06:00-06:59Z next day) to
                # assert the card fits above the footer at the rail bottom.
                {"id": "e2", "calendar_id": "primary", "name": "Late review",
                 "description": "", "start": local_z(23, 0),
                 "end": local_z(23, 59),
                 "all_day": False, "etag": "\"etag-2\"", "recurring_event_id": "", "writable": True},
                {"id": "e3", "calendar_id": "primary", "name": "Holiday",
                 "description": "", "start": pacific_today().isoformat(),
                 "end": (pacific_today() + __import__("datetime").timedelta(days=1)).isoformat(),
                 "all_day": True, "etag": "\"etag-3\"", "recurring_event_id": "", "writable": True},
                {"id": "e4", "calendar_id": "partner", "name": "Partner dinner",
                 "description": "", "start": local_z(17, 30),
                 "end": local_z(18, 15),
                 "all_day": False, "etag": "\"etag-4\"", "recurring_event_id": "", "writable": True},
            ],
        },
        "thermostat": {
            "status": "ok", "indoor_temperature": 71, "unit": "F", "mode": thermo_mode,
            "target": thermo_target, "target_low": 0, "target_high": 0, "min_temp": 50,
            "max_temp": 90, "step": 1, "modes": ["heat", "cool", "heat_cool", "off"],
            "observed_at": now_rfc3339(), "pending": False,
        },
        "trackers": {"status": "ok", "configured": True, "today": pacific_today().isoformat(), "prompt_time": "20:00",
                     "items": [{"id": k, "name": names[k], "days": tracker_days[k], "due_dates": [], "answers": [],
                                "check_in_due": DUE["on"] and k not in answered} for k in names]},
        "weather": {"status": "unavailable"},
        "picture": {"status": "ok", "id": PICTURE_ID, "name": "fixture.png", "path": "/dashboard/picture/" + PICTURE_ID},
    }


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def _authorized(self):
        return self.headers.get("Access-Token", "") == DEVICE_TOKEN

    def _send(self, code, payload):
        body = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _read_body(self):
        length = int(self.headers.get("Content-Length", 0) or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            return json.loads(raw.decode("utf-8"))
        except Exception:
            return {}

    def _record(self, kind, body):
        record = {
            "kind": kind,
            "method": self.command,
            "path": self.path,
            "token": self.headers.get("Access-Token", ""),
            "if_match": self.headers.get("If-Match", ""),
            "content_type": self.headers.get("Content-Type", ""),
            "body": body,
        }
        with LOCK:
            REQUESTS["count"] += 1
            REQUESTS["records"].append(record)

    def do_GET(self):
        if not self._authorized():
            self._send(401, {"error": {"code": "unauthorized", "message": "Bad device token."}})
            return
        parts = urlsplit(self.path)
        if parts.path.rstrip("/") == "/api/dashboard":
            state = dashboard_state()
            hidden = [h for h in parse_qs(parts.query).get("hide", [""])[0].split(",") if h]
            if hidden:
                # Like the real server: hidden calendars are still listed, but their
                # events are not returned. The query is logged as evidence.
                state["calendar"]["events"] = [e for e in state["calendar"]["events"] if e["calendar_id"] not in hidden]
                with LOCK:
                    REQUESTS["hide_queries"].append(hidden)
                dump_requests()
            self._send(200, state)
            return
        if self.path == "/api/dashboard/picture/" + PICTURE_ID:
            body = picture_png()
            self.send_response(200)
            self.send_header("Content-Type", "image/png")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})

    def _mutate(self, kind):
        if not self._authorized():
            self._send(401, {"error": {"code": "unauthorized", "message": "Bad device token."}})
            return
        body = self._read_body()
        if not body.get("request_id"):
            self._send(400, {"error": {"code": "invalid", "message": "Missing request_id."}})
            return
        # Fault injection: a 409 conflict or an unresolved 503 before recording.
        with LOCK:
            mode = FAULT["mode"]
            FAULT["mode"] = None
        if mode == "conflict":
            self._record(kind, body)
            dump_requests()
            self._send(409, {"error": {"code": "conflict", "message": "Stale revision."}})
            return
        if mode == "unavailable":
            self._record(kind, body)
            dump_requests()
            self._send(503, {"error": {"code": "unavailable", "message": "Provider unavailable."}})
            return
        # Idempotency: a repeated request_id must not advance the revision twice.
        with LOCK:
            for existing in REQUESTS["records"]:
                if existing["body"].get("request_id") == body.get("request_id") and existing["kind"] == kind:
                    self._record(kind, body)
                    dump_requests()
                    self._send(200, dashboard_state())
                    return
            REVISION["value"] += 1
            if kind == "calendar" and body.get("name"):
                pass
        self._record(kind, body)
        if kind == "timer" and body.get("name"):
            with LOCK:
                if body["name"] not in RECENT_NAMES:
                    RECENT_NAMES.insert(0, body["name"])
                    del RECENT_NAMES[10:]
        dump_requests()
        self._send(200, dashboard_state())

    def do_POST(self):
        if self.path.rstrip("/") == "/api/dashboard/timer":
            self._mutate("timer")
            return
        if self.path.rstrip("/") == "/api/dashboard/thermostat":
            self._mutate("thermostat")
            return
        if self.path.rstrip("/") in ("/api/dashboard/trackers/check-in", "/api/dashboard/trackers/reset"):
            self._mutate("tracker")
            return
        if self.path == "/__due":
            DUE["on"] = True
            self._send(200, {})
            return
        if self.path.rstrip("/") == "/api/dashboard/calendar/events":
            self._mutate("calendar")
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})

    def _focus(self):
        """PATCH/DELETE /api/dashboard/focus-log/{id} with the real server's overlap rule."""
        from zoneinfo import ZoneInfo
        if not self._authorized():
            self._send(401, {"error": {"code": "unauthorized", "message": "Bad device token."}})
            return
        parts = urlsplit(self.path)
        fid = parts.path.rsplit("/", 1)[1]
        if self.command == "PATCH":
            body = self._read_body()
        else:
            query = parse_qs(parts.query)
            body = {"request_id": query.get("request_id", [""])[0], "revision": query.get("revision", [""])[0]}
        if not body.get("request_id"):
            self._send(400, {"error": {"code": "invalid", "message": "Missing request_id."}})
            return
        with LOCK:
            entries = focus_entries()
        if not any(e["id"] == fid for e in entries):
            self._send(404, {"error": {"code": "not_found", "message": "Unknown dashboard state."}})
            return
        if self.command == "PATCH":
            start, end = _parse(body["start"]), _parse(body["end"])
            for other in entries:
                if other["id"] != fid and start < _parse(other["end"]) and _parse(other["start"]) < end:
                    zone = ZoneInfo("America/Los_Angeles")
                    msg = "Overlaps %s, %s - %s" % (other["name"], _parse(other["start"]).astimezone(zone).strftime("%H:%M"),
                                                   _parse(other["end"]).astimezone(zone).strftime("%H:%M"))
                    with LOCK:
                        REQUESTS["focus_refused"].append({"id": fid, "message": msg})
                    dump_requests()
                    self._send(400, {"error": {"code": "invalid", "message": msg}})
                    return
        self._record("focus", body)
        with LOCK:
            REVISION["value"] += 1
        dump_requests()
        self._send(200, dashboard_state())

    def do_PATCH(self):
        if self.path.startswith("/api/dashboard/focus-log/"):
            self._focus()
            return
        if self.path.startswith("/api/dashboard/calendar/events/"):
            # The contract requires the saved ETag in If-Match on update.
            if not self.headers.get("If-Match"):
                self._send(428, {"error": {"code": "precondition_required", "message": "If-Match required."}})
                return
            self._mutate("calendar")
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})

    def do_DELETE(self):
        if self.path.startswith("/api/dashboard/focus-log/"):
            self._focus()
            return
        if self.path.startswith("/api/dashboard/calendar/events/"):
            if not self.headers.get("If-Match"):
                self._send(428, {"error": {"code": "precondition_required", "message": "If-Match required."}})
                return
            self._mutate("calendar")
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=18811)
    parser.add_argument("--log")
    args = parser.parse_args()
    server = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    LOG_PATH["value"] = args.log
    dump_requests()

    import atexit
    atexit.register(dump_requests)
    server.serve_forever()


if __name__ == "__main__":
    main()
