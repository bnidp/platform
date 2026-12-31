"""Writes the logs that the collector hands over to VictoriaLogs, as far as the budget of their namespace goes.

The store keeps the logs of everybody in one place of a fixed size, so a namespace that writes without end would shorten the
memory of all. Nothing in the collector or the store counts bytes per namespace; docs/contracts.md, Monitoring, says what
was looked at. What a namespace writes beyond its budget is dropped here, counted, and once a minute told to those who read its logs.

The clock is that of the lines, not of this program: after a pause it gets what hours have written at once. A request is
answered with 200 when the store has it. Before that nothing is counted, because the collector sends it again.
"""

import http.server
import json
import sys
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Iterator
from dataclasses import dataclass, field, replace
from typing import Any, NamedTuple

MiB = 1024 * 1024
STREAM = ("k8s.namespace.name", "k8s.pod.name", "k8s.container.name", "source")
STORE = f"http://vlsingle-platform.victoria-metrics-system.svc:9428/insert/jsonline?_stream_fields={','.join(STREAM)}"


class Limit(NamedTuple):
    """What a namespace may write at once, and per hour after that, in bytes."""

    burst: int
    hour: int


# Admission keeps these endings for teams.
TEAM_ENDINGS = ("-staging", "-prod", "-preview")
TEAM = Limit(16 * MiB, 8 * MiB)
PLATFORM = Limit(64 * MiB, 32 * MiB)


@dataclass
class Budget:
    limit: Limit
    left: float
    # Seconds since 1970, of the newest line.
    at: float
    dropped: int = 0

    def refilled(self, at: float) -> float:
        return min(self.limit.burst, self.left + max(0.0, at - self.at) * self.limit.hour / 3600)


@dataclass
class State:
    # One request after the other, however long the store takes.
    sending: threading.Lock = field(default_factory=threading.Lock)
    # Held for moments only: Kubernetes and the scraper ask while the store is slow.
    lock: threading.Lock = field(default_factory=threading.Lock)
    budgets: dict[str, Budget] = field(default_factory=dict)
    # Lines since the last report, by namespace, pod and container.
    lost: dict[tuple[str, str, str], int] = field(default_factory=dict)


def limit_of(namespace: str) -> Limit:
    return TEAM if namespace.endswith(TEAM_ENDINGS) else PLATFORM


def value(any_value: dict[str, Any]) -> str | int | float | bool:
    """A value of OTLP. The collector has flattened maps and lists; one that is left is text, so that it can name no field."""
    for kind, content in any_value.items():
        if kind == "intValue":
            return int(content)
        return content if isinstance(content, (str, float, int, bool)) else json.dumps(content)
    return ""


def attributes(pairs: list[dict[str, Any]]) -> dict[str, Any]:
    return {pair["key"]: value(pair.get("value", {})) for pair in pairs}


def lines(request: dict[str, Any]) -> Iterator[tuple[dict[str, Any], int, dict[str, Any]]]:
    """Whose a line is, its time in nanoseconds, and the line. Whose it is goes in last: nothing in the line replaces it."""
    for resource in request.get("resourceLogs", []):
        owner = attributes(resource["resource"].get("attributes", []))
        for scope in resource["scopeLogs"]:
            for record in scope["logRecords"]:
                at = int(record["timeUnixNano"])
                yield owner, at, attributes(record.get("attributes", [])) | {"_time": at, "_msg": str(value(record.get("body", {})))} | owner


def store(encoded: list[bytes]) -> None:
    if not encoded:
        return
    request = urllib.request.Request(STORE, b"\n".join(encoded), {"Content-Type": "application/stream+json"})
    with urllib.request.urlopen(request, timeout=50):
        pass


def take(state: State, request: dict[str, Any]) -> None:
    with state.sending:
        # What changes, kept apart until the store has the lines.
        changed: dict[str, Budget] = {}
        lost: dict[tuple[str, str, str], int] = {}
        kept: list[bytes] = []
        for owner, nanoseconds, line in lines(request):
            namespace, at = owner["k8s.namespace.name"], nanoseconds / 1e9
            encoded = json.dumps(line, ensure_ascii=False, separators=(",", ":")).encode(errors="replace")
            budget = changed.get(namespace)
            if budget is None:
                budget = changed[namespace] = replace(state.budgets.get(namespace, Budget(limit_of(namespace), limit_of(namespace).burst, at)))
            budget.left, budget.at = budget.refilled(at), max(budget.at, at)
            if len(encoded) > budget.left:
                budget.dropped += 1
                container = (namespace, owner.get("k8s.pod.name", ""), owner.get("k8s.container.name", ""))
                lost[container] = lost.get(container, 0) + 1
                continue
            budget.left -= len(encoded)
            kept.append(encoded)
        store(kept)
        with state.lock:
            state.budgets |= changed
            for container, count in lost.items():
                state.lost[container] = state.lost.get(container, 0) + count


def report(state: State) -> None:
    """One line per container that lost some, among its own."""
    while True:
        time.sleep(60)
        with state.lock:
            told = dict(state.lost)
        try:
            store([
                json.dumps({
                    "_time": time.time_ns(),
                    "_msg": f"{count} lines of this container were dropped: namespace {namespace} writes more logs than its budget",
                    "level": "warn", "source": "budget", "dropped": count,
                    "k8s.namespace.name": namespace, "k8s.pod.name": pod, "k8s.container.name": container,
                }).encode()
                for (namespace, pod, container), count in told.items()
            ])
        except (urllib.error.URLError, TimeoutError) as error:
            print(f"cannot report dropped lines, trying again in a minute: {error}", file=sys.stderr, flush=True)
            continue
        with state.lock:
            state.lost = {container: count - told.get(container, 0) for container, count in state.lost.items() if count > told.get(container, 0)}


def metrics(state: State) -> str:
    """Also of the namespaces that lost nothing: an alert sees a counter rise only when it knows where it was."""
    with state.lock:
        return "# TYPE logs_dropped_lines_total counter\n" + "".join(
            f'logs_dropped_lines_total{{namespace="{namespace}"}} {budget.dropped}\n' for namespace, budget in sorted(state.budgets.items())
        )


class Collector(http.server.BaseHTTPRequestHandler):
    """The collector, which is the only one that reaches this port."""

    protocol_version = "HTTP/1.1"
    state: State

    def do_POST(self) -> None:
        body = self.rfile.read(int(self.headers["Content-Length"]))
        try:
            take(self.state, json.loads(body))
        except (KeyError, ValueError) as error:
            # It would be as wrong the next time, and hold up all others: the collector logs it and goes on.
            self.answer(400, f"these are not the lines of a container or events: {error!r}")
            return
        except urllib.error.HTTPError as error:
            self.answer(400 if 400 <= error.code < 500 and error.code != 429 else 503, f"VictoriaLogs answers {error.code}: {error.read().decode(errors='replace')}")
            return
        except (urllib.error.URLError, TimeoutError) as error:
            # The collector tries again for as long as it gets this.
            self.answer(503, f"VictoriaLogs does not take the lines: {error}")
            return
        self.answer(200, "{}")

    def answer(self, status: int, text: str) -> None:
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(text.encode())))
        self.end_headers()
        self.wfile.write(text.encode())

    def log_message(self, format: str, *args: object) -> None:
        """A line for every request would be read and sent, which is a request."""


class Metrics(http.server.BaseHTTPRequestHandler):
    state: State

    def do_GET(self) -> None:
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; version=0.0.4")
        self.end_headers()
        self.wfile.write(metrics(self.state).encode())

    def log_message(self, format: str, *args: object) -> None:
        """As above."""


def main() -> None:
    Collector.state = Metrics.state = state = State()
    threading.Thread(target=report, args=(state,), daemon=True).start()
    threading.Thread(target=http.server.ThreadingHTTPServer(("", 8080), Metrics).serve_forever, daemon=True).start()
    http.server.ThreadingHTTPServer(("127.0.0.1", 4318), Collector).serve_forever()


if __name__ == "__main__":
    main()
