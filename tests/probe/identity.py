"""Two servers in one that say who somebody is, over HTTPS: the discovery document and keys of an OIDC issuer, which are
files, and as much of the API server as is asked for here: the ServiceAccounts `team` and `viewer` of a Kargo project
(charts/team) for the bridge, and for the collector of traces the pods and namespaces, which are files too."""

import http.server
import json
import re
import ssl
import threading
from pathlib import Path

FILES = Path("/files")


class Identity(http.server.BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        path, _, query = self.path.partition("?")
        if path in ("/api/v1/pods", "/api/v1/namespaces"):
            self.listed(path.rsplit("/", 1)[1], query)
            return
        account = re.fullmatch(r"/api/v1/namespaces/([a-z0-9-]+)/serviceaccounts/(team|viewer)", path)
        if account:
            status, body = self.account(account[1], account[2])
        elif path.endswith("/.well-known/openid-configuration"):
            status, body = 200, (FILES / "discovery.json").read_bytes()
        elif path.endswith("/keys"):
            status, body = 200, (FILES / "keys.json").read_bytes()
        else:
            status, body = 404, b"{}"
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def listed(self, kind: str, query: str) -> None:
        # A client that wants the list as a stream asks again without one when this is refused.
        status = 422 if "sendInitialEvents=true" in query else 200
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        if status == 422:
            self.wfile.write(b'{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Invalid", "code": 422}')
        elif "watch=true" in query:
            # Nothing changes.
            self.wfile.flush()
            threading.Event().wait()
        else:
            self.wfile.write((FILES / f"{kind}.json").read_bytes())

    def account(self, team: str, name: str) -> tuple[int, bytes]:
        if self.headers["Impersonate-User"] != f"system:serviceaccount:{team}:team":
            return 403, json.dumps({"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Forbidden", "code": 403}).encode()
        group = team if name == "team" else f"{team}-viewers"
        claims = json.dumps({"groups": [f"{group}@idm.lab.localhost"]})
        return 200, json.dumps({
            "kind": "ServiceAccount", "apiVersion": "v1",
            "metadata": {"name": name, "namespace": team, "annotations": {"rbac.kargo.akuity.io/claims": claims}},
        }).encode()


server = http.server.ThreadingHTTPServer(("", 443), Identity)
tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
tls.load_cert_chain(FILES / "tls.crt", FILES / "tls.key")
server.socket = tls.wrap_socket(server.socket, server_side=True)
server.serve_forever()
