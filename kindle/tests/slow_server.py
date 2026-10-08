#!/usr/bin/env python3
"""Slow fixture server for the lifetime regression.

Delays every mutation response so the client's worker is still inside curl when
the test destroys the app, reproducing the BLOCKING-C2 exit-mid-action window.
It speaks the same contract shape as fixture_api.py but always answers with a
valid dashboard body after the delay.
"""
import argparse
import json
import time
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

DEVICE_TOKEN = "test-scribe-token"
DELAY_SECONDS = 4.0


def dashboard_state():
    started = datetime.now(timezone.utc).replace(microsecond=0)
    return {
        "revision": "1",
        "server_time": "2026-10-06T21:42:38Z",
        "timezone": "America/Los_Angeles",
        "timer": {
            "status": "running", "phase": "focus", "name": "Deep work",
            "deadline": "2026-10-06T22:07:38Z", "remaining_seconds": 1500,
            "focused_seconds": 0, "focus_minutes": 25, "break_minutes": 5,
        },
        "recent_names": ["Deep work"],
        "focus_log": {"status": "ok", "pending_count": 0, "entries": []},
        "calendar": {"status": "ok", "events": []},
        "thermostat": {"status": "ok", "indoor_temperature": 71, "unit": "F",
                       "mode": "heat", "target": 70, "min_temp": 50, "max_temp": 90,
                       "step": 1, "modes": ["heat"], "pending": False},
        "trackers": {"status": "ok", "configured": False, "items": []},
        "weather": {"status": "unavailable"},
        "picture": {"status": "unavailable", "url": ""},
    }


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def _send(self, code, payload):
        body = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.headers.get("Access-Token", "") != DEVICE_TOKEN:
            self._send(401, {"error": {"code": "unauthorized", "message": "bad token"}})
            return
        self._send(200, dashboard_state())

    def do_POST(self):
        # Drain the body, then stall so the client is mid-request at teardown.
        length = int(self.headers.get("Content-Length", 0) or 0)
        if length:
            self.rfile.read(length)
        time.sleep(DELAY_SECONDS)
        self._send(200, dashboard_state())


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=18812)
    args = parser.parse_args()
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
