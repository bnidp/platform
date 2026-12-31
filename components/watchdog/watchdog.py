"""Notices when alerting itself has stopped. The alert Watchdog fires all the time, and Alertmanager sends it here every
minute. When it has not come for SILENCE seconds, vmalert, Alertmanager or the store is away, and this says so in ways
that need none of the three: its pod is not ready any more, which `mise run lab:status` lists and Kubernetes makes an event
of. The time is also a metric, for the dashboard Platform.
"""

import http.server
import json
import time

SILENCE = 300


class Watchdog(http.server.BaseHTTPRequestHandler):
    started = time.time()
    heard: float | None = None

    def do_POST(self) -> None:
        message = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if any(alert["status"] == "firing" and alert["labels"]["alertname"] == "Watchdog" for alert in message["alerts"]):
            Watchdog.heard = time.time()
        self.answer(200, "")

    def do_GET(self) -> None:
        if self.path == "/metrics":
            self.answer(200, "" if self.heard is None else f"watchdog_heard_timestamp_seconds {self.heard:.0f}\n")
            return
        # A new pod gives alerting the same time.
        silent = time.time() - (self.heard or self.started)
        self.answer(200 if silent < SILENCE else 503, f"nothing heard from alerting for {silent:.0f} s\n")

    def answer(self, status: int, text: str) -> None:
        self.send_response(status)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.end_headers()
        self.wfile.write(text.encode())

    def log_message(self, format: str, *args: object) -> None:
        """One line a minute would say nothing."""


http.server.ThreadingHTTPServer(("", 8080), Watchdog).serve_forever()
