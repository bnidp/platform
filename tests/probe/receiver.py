"""A receiver of alerts that prints each message of Alertmanager on a line."""

import http.server


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_POST(self) -> None:
        print(self.rfile.read(int(self.headers["Content-Length"])).decode(), flush=True)
        self.send_response(200)
        self.end_headers()


http.server.ThreadingHTTPServer(("", 8080), Receiver).serve_forever()
