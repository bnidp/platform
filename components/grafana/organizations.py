"""Gives every team of the catalog a place in Grafana: an organization with the datasources, the folder and the
dashboard of the platform. What is missing is made within INTERVAL seconds, and all of it is written again when this
starts, which it does after every change of its files. The organization of a team that left the catalog is deleted.

Who gets in with which role is not decided here, but by org_mapping in grafana.ini.

It signs in with a token that it signs itself, valid for a minute. Grafana accepts only this one user that way.
"""

import base64
import hashlib
import hmac
import http.server
import json
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

INTERVAL = 30
GRAFANA = "http://grafana.grafana-system.svc"
CONFIG = Path("/etc/organizations")
KEYS = Path("/etc/organizations-keys")
SELF = "organizations"
# The one of the platform admins, which Grafana has from the beginning. Its content is files (datasources.yaml).
PLATFORM_ORGANIZATION = 1
FOLDER = "platform"
VIEW = 1

Object = dict[str, Any]


def encoded(content: bytes) -> str:
    return base64.urlsafe_b64encode(content).rstrip(b"=").decode()


def token() -> str:
    header = {"alg": "HS256", "typ": "JWT"}
    now = int(time.time())
    # `aud` and `sub` are what grafana.ini expects in [auth.jwt].
    claims = {"aud": "grafana", "sub": SELF, "role": "GrafanaAdmin", "iat": now, "exp": now + 60}
    content = f"{encoded(json.dumps(header).encode())}.{encoded(json.dumps(claims).encode())}"
    key = (KEYS / "grafana").read_bytes()
    return f"{content}.{encoded(hmac.digest(key, content.encode(), 'sha256'))}"


def call(method: str, path: str, body: Object | None, organization: int) -> Any:
    request = urllib.request.Request(
        f"{GRAFANA}{path}",
        method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={"Content-Type": "application/json", "X-JWT-Assertion": token(), "X-Grafana-Org-Id": str(organization)},
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as answer:
            return json.load(answer)
    except urllib.error.HTTPError as error:
        error.msg = f"{method} {path} in organization {organization}: {error.read().decode()[:300]}"
        raise


def exists(path: str, organization: int) -> bool:
    try:
        call("GET", path, None, organization)
    except urllib.error.HTTPError as error:
        if error.code == 404:
            return False
        raise
    return True


def alerts_token(team: str) -> str:
    """The same as in components/vmauth/alert-tokens.yaml."""
    return hashlib.sha256(f"{(KEYS / 'alerts').read_text()}/{team}".encode()).hexdigest()


def datasources_of(team: str, provided: list[Object]) -> list[Object]:
    """Those of the platform, and one more for alert rules: they run without a person, so without anybody's token."""
    metrics = next(d for d in provided if d["uid"] == "metrics")
    alerts = metrics | {
        "uid": "metrics-alerts",
        "name": "Metrics for alerts",
        "isDefault": False,
        "jsonData": metrics["jsonData"] | {"oauthPassThru": False, "httpHeaderName1": "Authorization"},
        "secureJsonData": {"httpHeaderValue1": f"Bearer {alerts_token(team)}"},
    }
    return [*provided, alerts]


def furnish(organization: int, wanted: list[Object], dashboard: Object, everything: bool) -> None:
    present = {d["uid"] for d in call("GET", "/api/datasources", None, organization)}
    for datasource in wanted:
        if datasource["uid"] not in present:
            call("POST", "/api/datasources", datasource, organization)
        elif everything:
            call("PUT", f"/api/datasources/uid/{datasource['uid']}", datasource, organization)
    for uid in present - {d["uid"] for d in wanted}:
        call("DELETE", f"/api/datasources/uid/{uid}", None, organization)
    if not exists(f"/api/folders/{FOLDER}", organization):
        call("POST", "/api/folders", {"uid": FOLDER, "title": "From the platform"}, organization)
        everything = True
    if everything:
        # Without this, editors could change what is in it.
        permissions = [{"role": role, "permission": VIEW} for role in ("Viewer", "Editor")]
        call("POST", f"/api/folders/{FOLDER}/permissions", {"items": permissions}, organization)
    if everything or not exists(f"/api/dashboards/uid/{dashboard['uid']}", organization):
        body = {"dashboard": dashboard, "folderUid": FOLDER, "overwrite": True, "message": "From git"}
        call("POST", "/api/dashboards/db", body, organization)
        call("PUT", "/api/org/preferences", {"homeDashboardUID": dashboard["uid"]}, organization)


def reconcile(everything: bool) -> None:
    config = json.loads((CONFIG / "config.json").read_text())
    dashboard = json.loads((CONFIG / "team.json").read_text())
    organizations = {o["name"]: o["id"] for o in call("GET", "/api/orgs?perpage=5000", None, PLATFORM_ORGANIZATION)}
    for team in config["teams"]:
        new = team not in organizations
        if new:
            organizations[team] = call("POST", "/api/orgs", {"name": team}, PLATFORM_ORGANIZATION)["orgId"]
            print(f"{team}: new organization", flush=True)
        furnish(organizations[team], datasources_of(team, config["datasources"]), dashboard, everything or new)
    for name, number in organizations.items():
        if number != PLATFORM_ORGANIZATION and name not in config["teams"]:
            call("DELETE", f"/api/orgs/{number}", None, PLATFORM_ORGANIZATION)
            print(f"{name}: left the catalog, organization deleted", flush=True)
    # Who left loses the session at once. And somebody of the same name may come later, who is another person for Kanidm:
    # Grafana would refuse them.
    for user in call("GET", "/api/users?perpage=5000", None, PLATFORM_ORGANIZATION):
        if user["login"] != SELF and user["login"] not in config["people"]:
            call("DELETE", f"/api/admin/users/{user['id']}", None, PLATFORM_ORGANIZATION)
            print(f"{user['login']}: left the catalog, user deleted", flush=True)


class State:
    finished = 0.0


def serve() -> None:
    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            self.send_response(200 if time.time() - State.finished < 4 * INTERVAL else 503)
            self.end_headers()

        def log_message(self, format: str, *args: Any) -> None:
            """Requests of the kubelet are not worth a line."""

    http.server.ThreadingHTTPServer(("", 8080), Handler).serve_forever()


def main() -> None:
    threading.Thread(target=serve, daemon=True).start()
    everything, last = True, ""
    while True:
        try:
            reconcile(everything)
            everything, last, State.finished = False, "", time.time()
        except (urllib.error.URLError, TimeoutError, ConnectionError) as error:
            problem = f"PROBLEM {type(error).__name__} {error}"
            if problem != last:
                print(problem, flush=True)
            last = problem
        time.sleep(INTERVAL if State.finished else 5)


if __name__ == "__main__":
    main()
