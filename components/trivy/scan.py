"""Scans every image that runs in the cluster for known vulnerabilities, once a day and one at a time.

CI scans an image when it is released. What is found about it later nobody sees there, because nothing scans it again:
that is what this is for. The results are metrics with the namespace, so a team sees its own like all of its metrics.

It asks the API server which pods run and reads nothing else there. The images come from their registries, without a
login. The images of the teams' apps are also searched for secrets. What was found is kept in CACHE, so a
restart of the container scans nothing twice.
"""

import http.server
import json
import os
import re
import shutil
import ssl
import subprocess
import threading
import time
import urllib.request
from collections import Counter
from pathlib import Path
from typing import Any, NamedTuple

INTERVAL = 60
# The database of vulnerabilities is new every day.
MAX_AGE = 24 * 3600
RETRY = 2 * 3600
SCAN_TIMEOUT = 15 * 60
SEVERITIES = ("CRITICAL", "HIGH", "MEDIUM")
# Every one is a time series, and an image can bring as many as it likes. The counts are always complete.
MAX_LISTED = 50
# Of medium ones and of secrets, for the images of the teams' apps only.
MAX_MEDIUM = 40
MAX_SECRETS = 20
MAX_TITLE = 120
CACHE = Path("/cache")
TEMPORARY = Path(os.environ["TMPDIR"])
RESULTS = CACHE / "results"
ACCOUNT = Path("/var/run/secrets/kubernetes.io/serviceaccount")
TRIVY = [
    "/trivy/trivy", "image", "--image-src", "remote", "--format", "json",
    "--cache-dir", str(CACHE / "trivy"), "--timeout", f"{SCAN_TIMEOUT}s", "--quiet", "--no-progress",
    # Both databases from one registry. The one for Java is what finds a library inside a JAR.
    "--db-repository", "ghcr.io/aquasecurity/trivy-db:2", "--java-db-repository", "ghcr.io/aquasecurity/trivy-java-db:1",
    "--skip-version-check", "--disable-telemetry",
]

Object = dict[str, Any]


class Running(NamedTuple):
    """An image in a namespace. app is empty for what is no app of a team, like its database."""

    namespace: str
    app: str
    image: str  # with its tag, for people
    reference: str  # with its digest, for the registry


def pods() -> list[Object]:
    request = urllib.request.Request(
        "https://kubernetes.default.svc/api/v1/pods",
        # The token is replaced every hour.
        headers={"Authorization": f"Bearer {(ACCOUNT / 'token').read_text()}"},
    )
    tls = ssl.create_default_context(cafile=str(ACCOUNT / "ca.crt"))
    with urllib.request.urlopen(request, context=tls, timeout=30) as answer:
        return json.load(answer)["items"]


def reference_of(image: str, image_id: str) -> str:
    """The digest that runs. The images that kind loaded into the node itself have none a registry knows, but a tag."""
    known = re.fullmatch(r"[^/@]+\.[^/@]+/[^@]+@sha256:[0-9a-f]{64}", image_id)
    return image_id if known and "/import-" not in image_id else image


def running_in(items: list[Object]) -> set[Running]:
    found = set()
    for pod in items:
        spec, status = pod["spec"], pod["status"]
        images = {c["name"]: c["image"] for c in spec["containers"] + spec.get("initContainers", [])}
        # An init container that has done its work is of no interest. One that goes on is a sidecar.
        for container in status.get("containerStatuses", []) + status.get("initContainerStatuses", []):
            if "running" in container.get("state", {}):
                image = images[container["name"]]
                found.add(Running(
                    pod["metadata"]["namespace"],
                    pod["metadata"].get("labels", {}).get("platform.bnidp.io/app", ""),
                    image.partition("@")[0],
                    reference_of(image, container["imageID"]),
                ))
    return found


def result_file(reference: str) -> Path:
    return RESULTS / (re.sub(r"[^A-Za-z0-9.-]", "_", reference) + ".json")


def read_result(reference: str) -> Object | None:
    file = result_file(reference)
    return json.loads(file.read_text()) if file.exists() else None


def write_result(reference: str, result: Object) -> None:
    file = result_file(reference)
    part = file.with_suffix(".part")
    part.write_text(json.dumps(result))
    part.replace(file)


def is_due(result: Object | None, now: float) -> bool:
    return result is None or now - result["tried"] > (RETRY if result["failed"] else MAX_AGE)


def urgency(listed: list[str]) -> tuple[int, bool, list[str]]:
    """Critical first, then what somebody can act on."""
    severity, _, _, _, fix, _ = listed
    return SEVERITIES.index(severity), fix == "", listed


def title_of(vulnerability: Object) -> str:
    # Not every one has a title.
    title = " ".join(vulnerability.get("Title", "").split())
    return title if len(title) <= MAX_TITLE else title[:MAX_TITLE] + "…"


def summary(report: Object) -> Object:
    """How many of each severity, with and without a fix, and which ones: the first with a fix and the first without."""
    vulnerabilities = {
        (v["VulnerabilityID"], v["PkgName"], v["InstalledVersion"]): v
        for part in report.get("Results", [])
        for v in part.get("Vulnerabilities", [])
        if v["Severity"] in SEVERITIES
    }
    counts = Counter((v["Severity"], "FixedVersion" in v) for v in vulnerabilities.values())
    everything = sorted(
        ([v["Severity"], v["VulnerabilityID"], v["PkgName"], v["InstalledVersion"], v.get("FixedVersion", ""), title_of(v)]
         for v in vulnerabilities.values()),
        key=urgency,
    )
    listed = [v for v in everything if v[0] != "MEDIUM"]
    # The report has the lines around a secret too. Nothing of them leaves this function.
    secrets = sorted({
        # Trivy names the image itself for what is in its environment or history.
        (secret["RuleID"], secret["Severity"], "configuration of the image" if part["Target"] == report["ArtifactName"] else part["Target"])
        for part in report.get("Results", [])
        for secret in part.get("Secrets", [])
    })
    return {
        "counts": [[s, fixed, counts[(s, fixed)]] for s in SEVERITIES for fixed in (True, False)],
        "listed": [v for v in listed if v[4]][:MAX_LISTED] + [v for v in listed if not v[4]][:MAX_LISTED],
        "medium": [v for v in everything if v[0] == "MEDIUM"][:MAX_MEDIUM],
        "secrets": len(secrets),
        "secrets_listed": secrets[:MAX_SECRETS],
    }


UNKNOWN: Object = {"scanned": 0, "counts": [], "listed": [], "medium": [], "secrets": 0, "secrets_listed": []}


def scan(reference: str, scanners: str) -> None:
    before = read_result(reference)
    # As failed first: a scan that takes the container down with it is not started again at once, and for ever.
    write_result(reference, {**(before or UNKNOWN), "tried": time.time(), "failed": True})
    # What a scan that was killed has left.
    shutil.rmtree(TEMPORARY, ignore_errors=True)
    TEMPORARY.mkdir()
    done = subprocess.run([*TRIVY, "--scanners", scanners, reference], capture_output=True, text=True, timeout=SCAN_TIMEOUT + 60, check=False)
    if done.returncode != 0:
        print(f"{reference}: not scanned: {done.stderr.strip()[-1000:]}", flush=True)
        return
    found = summary(json.loads(done.stdout))
    write_result(reference, {**found, "scanned": time.time(), "tried": time.time(), "failed": False})
    print(f"{reference}: scanned: {found['counts']}, secrets: {found['secrets']}", flush=True)


def line(name: str, labels: dict[str, str], value: int) -> str:
    def quoted(text: str) -> str:
        return text.replace("\\", "\\\\").replace("\n", "\\n").replace('"', '\\"')

    return f"{name}{{{','.join(f'{k}=\"{quoted(v)}\"' for k, v in labels.items())}}} {value}"


def metrics_of(images: set[Running]) -> str:
    lines = []
    for running in sorted(images):
        result = read_result(running.reference)
        labels = {"namespace": running.namespace, "app": running.app, "image": running.image}
        if result is None:
            # So that it is known to wait for its first scan.
            lines.append(line("trivy_scan_failed", labels, 0))
            continue
        lines.append(line("trivy_scan_failed", labels, int(result["failed"])))
        if result["scanned"] == 0:
            continue
        lines.append(line("trivy_scan_timestamp_seconds", labels, int(result["scanned"])))
        for severity, fixed, count in result["counts"]:
            lines.append(line("trivy_image_vulnerabilities", {**labels, "severity": severity, "fixable": str(fixed).lower()}, count))
        # What has no fix is listed for the images of the teams' apps only: of the others nobody here can change it, and
        # each one is a time series.
        listed = sorted((v for v in result["listed"] if v[4] or running.app), key=urgency)
        named = [("trivy_vulnerability_info", v) for v in listed[:MAX_LISTED]]
        if running.app:
            # A name of its own, so that nobody gets them who asks for the urgent ones.
            named += [("trivy_medium_vulnerability_info", v) for v in result["medium"]]
            lines.append(line("trivy_image_secrets", labels, result["secrets"]))
            for rule, severity, file in result["secrets_listed"]:
                lines.append(line("trivy_image_secret_info", {**labels, "rule": rule, "severity": severity, "file": file}, 1))
        for name, (severity, vulnerability, package, installed, fix, title) in named:
            lines.append(line(name, {
                **labels, "severity": severity, "vulnerability": vulnerability, "package": package,
                "installed": installed, "fixed": fix, "title": title}, 1))
    return "\n".join(lines) + "\n"


class Scanner:
    def __init__(self) -> None:
        self.images: set[Running] = set()

    def look(self) -> None:
        self.images = running_in(pods())

    def round(self) -> None:
        self.look()
        wanted = {running.reference for running in self.images}
        for file in RESULTS.iterdir():
            if file not in {result_file(reference) for reference in wanted}:
                file.unlink()
        # What was never scanned first, then the oldest.
        results = {reference: read_result(reference) for reference in wanted}
        due = [reference for reference, result in results.items() if is_due(result, time.time())]
        # Only the teams can do something about a secret in an image, and a search for them takes more memory.
        ours = {running.reference for running in self.images if running.app}
        for reference in sorted(due, key=lambda r: (results[r] or {"tried": 0})["tried"]):
            scan(reference, "vuln,secret" if reference in ours else "vuln")
            self.look()

    def metrics(self) -> str:
        return metrics_of(self.images)


def serve(scanner: Scanner) -> None:
    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            body = scanner.metrics().encode() if self.path == "/metrics" else b""
            self.send_response(200)
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, format: str, *args: Any) -> None:
            """Requests of the kubelet and the scraper are not worth a line."""

    http.server.ThreadingHTTPServer(("", 8080), Handler).serve_forever()


def main() -> None:
    RESULTS.mkdir(exist_ok=True)
    scanner = Scanner()
    threading.Thread(target=serve, args=(scanner,), daemon=True).start()
    while True:
        try:
            scanner.round()
        except (OSError, subprocess.TimeoutExpired, json.JSONDecodeError) as error:
            # The API server is away for a moment, or one image cannot be read. The next round tries again;
            # the alert VulnerabilityScanStale tells when that does not help.
            print(f"round not finished: {type(error).__name__}: {error}", flush=True)
        time.sleep(INTERVAL)


if __name__ == "__main__":
    main()
