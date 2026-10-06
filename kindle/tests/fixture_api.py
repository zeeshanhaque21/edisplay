"""Fixture API implementing the shared interactive Scribe HTTP contract.

The client worker is exercised against this fixture while the real server
agent builds the same endpoints. It speaks plain JSON, authenticates with the
`Access-Token` header, keeps a revision counter, and returns the full dashboard
state after every mutation so the client never infers a transition.

Run standalone:
    python3 tests/fixture_api.py --port 18811 --log /path/requests.log
"""
import argparse
import json
import threading
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

DEVICE_TOKEN = "test-scribe-token"
REVISION = {"value": 1}
REQUESTS = {"count": 0, "timer_actions": [], "event_writes": [], "thermostat_applies": []}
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
        snapshot = {"count": REQUESTS["count"],
                    "timer_actions": list(REQUESTS["timer_actions"]),
                    "event_writes": list(REQUESTS["event_writes"]),
                    "thermostat_applies": list(REQUESTS["thermostat_applies"])}
    try:
        with open(path, "w") as handle:
            json.dump(snapshot, handle)
            handle.flush()
    except OSError:
        pass


def now_rfc3339():
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def dashboard_state():
    started = datetime.now(timezone.utc).replace(microsecond=0)
    return {
        "revision": str(REVISION["value"]),
        "server_time": now_rfc3339(),
        "timezone": "America/Los_Angeles",
        "timer": {
            "status": "running" if REQUESTS["timer_actions"] else "idle",
            "phase": "focus",
            "name": "Deep work",
            "deadline": (started + timedelta(minutes=25)).isoformat().replace("+00:00", "Z")
            if REQUESTS["timer_actions"] else None,
            "remaining_seconds": 1500,
            "focused_seconds": 300,
            "focus_minutes": 25,
            "break_minutes": 5,
        },
        "recent_names": ["Deep work", "Writing", "Reading"],
        "focus_log": {
            "status": "ok",
            "pending_count": 0,
            "entries": [
                {"id": "f1", "name": "Deep work", "start": now_rfc3339(),
                 "end": now_rfc3339(), "focused_seconds": 1500,
                 "intervals": [{"start": now_rfc3339(), "end": now_rfc3339()}]},
            ],
        },
        "calendar": {
            "status": "ok",
            "calendars": [{"id": "primary", "name": "Primary", "writable": True}],
            "events": [
                {"id": "e1", "calendar_id": "primary", "name": "Standup",
                 "description": "Daily sync", "start": now_rfc3339(),
                 "end": (started + timedelta(hours=1)).isoformat().replace("+00:00", "Z"),
                 "all_day": False, "etag": "\"etag-1\"", "recurring_event_id": "", "writable": True},
                {"id": "e2", "calendar_id": "primary", "name": "Holiday",
                 "description": "", "start": started.strftime("%Y-%m-%d"),
                 "end": (started + timedelta(days=1)).strftime("%Y-%m-%d"),
                 "all_day": True, "etag": "\"etag-2\"", "recurring_event_id": "", "writable": True},
            ],
        },
        "thermostat": {
            "status": "ok", "indoor_temperature": 71, "unit": "F", "mode": "heat",
            "target": 70, "target_low": 0, "target_high": 0, "min_temp": 50,
            "max_temp": 90, "step": 1, "modes": ["heat", "cool", "off"],
            "observed_at": now_rfc3339(), "pending": False,
        },
        "trackers": {"status": "ok", "configured": False, "items": [
            {"id": "spaa", "name": "SPAA", "days": None, "due_dates": [], "history": []},
            {"id": "edge", "name": "Edge", "days": None, "due_dates": [], "history": []},
            {"id": "lying", "name": "Lying", "days": None, "due_dates": [], "history": []},
        ]},
        "weather": {"status": "unavailable"},
        "picture": {"status": "unavailable", "url": ""},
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

    def do_GET(self):
        with LOCK:
            REQUESTS["count"] += 1
        if not self._authorized():
            self._send(401, {"error": {"code": "unauthorized", "message": "Bad device token."}})
            return
        if self.path.rstrip("/") == "/api/dashboard":
            self._send(200, dashboard_state())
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
        with LOCK:
            REVISION["value"] += 1
            REQUESTS[kind].append(body)
        dump_requests()
        self._send(200, dashboard_state())

    def do_POST(self):
        if self.path.rstrip("/") == "/api/dashboard/timer":
            self._mutate("timer_actions")
            return
        if self.path.rstrip("/") == "/api/dashboard/thermostat":
            self._mutate("thermostat_applies")
            return
        if self.path.rstrip("/") == "/api/dashboard/trackers/check-in":
            self._send(503, {"error": {"code": "unavailable", "message": "Trackers not configured."}})
            return
        if self.path.rstrip("/") == "/api/dashboard/calendar/events":
            self._mutate("event_writes")
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})

    def do_PATCH(self):
        if self.path.startswith("/api/dashboard/calendar/events/"):
            self._mutate("event_writes")
            return
        self._send(404, {"error": {"code": "not_found", "message": "Unknown path."}})

    def do_DELETE(self):
        if self.path.startswith("/api/dashboard/calendar/events/"):
            self._mutate("event_writes")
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
