#!/usr/bin/env python3
"""Builds each app and measures it with the hardening of the platform. docs/template-benchmark.md has the method.

It reports and judges nothing: numbers of different machines, or of a busy one, cannot be compared.
"""

import http.client
import json
import socket
import statistics
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

LOAD = "ghcr.io/hatoo/oha:1.17.0@sha256:9e8cd7468794d692acda410de42738aa1d2fa0268a5c56d1d58581874ee2b0eb"
NETWORK = "app-benchmark"
MEMORY = 256 * 1024 * 1024
APP_CPUS, LOAD_CPUS = "0,1", "2,3"
RATE, CONNECTIONS, WARMUP, SECONDS = 2000, 50, "10s", "30s"
STARTS, ROUNDS = 10, 3
SETTINGS = {
    "PORT": "8080",
    "METRICS_PORT": "9090",
    "LOG_LEVEL": "info",
    "SHUTDOWN_DELAY_SECS": "0",
    "REQUEST_TIMEOUT_SECS": "20",
}


def docker(*args: str) -> str:
    return subprocess.run(["docker", *args], check=True, text=True, stdout=subprocess.PIPE).stdout.strip()


class DockerSocket(http.client.HTTPConnection):
    """The API: `docker stats` rounds, and has no total of the CPU time."""

    def connect(self) -> None:
        endpoint = docker("context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(endpoint.removeprefix("unix://"))


def usage(container: str) -> tuple[float, float]:
    """CPU seconds since the start, and memory in MiB without the file cache.

    The cache can be dropped, and counts for the container that reads a file first: the second one of a JVM has
    70 MiB less.
    """
    connection = DockerSocket("docker")
    connection.request("GET", f"/containers/{container}/stats?stream=false&one-shot=true")
    stats: dict[str, Any] = json.load(connection.getresponse())
    memory = stats["memory_stats"]
    used = memory["usage"] - memory["stats"]["active_file"] - memory["stats"]["inactive_file"]
    return stats["cpu_stats"]["cpu_usage"]["total_usage"] / 1e9, used / 2**20


def create(image: str) -> str:
    settings = [part for name, value in SETTINGS.items() for part in ("--env", f"{name}={value}")]
    return docker(
        "create", "--network", NETWORK, "--network-alias", "app", "--publish", "127.0.0.1::8080",
        "--read-only", "--tmpfs", "/tmp:size=16m", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
        "--memory", str(MEMORY), "--memory-swap", str(MEMORY), "--cpuset-cpus", APP_CPUS, *settings, image,
    )  # fmt: skip


def published_port(container: str) -> int | None:
    """For a moment after the start Docker does not know it."""
    address = docker("port", container, "8080/tcp")
    return int(address.rsplit(":", 1)[1]) if address else None


def is_ready(port: int) -> bool:
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
    try:
        connection.request("GET", "/readyz")
        return connection.getresponse().status == 200
    except (OSError, http.client.HTTPException):
        return False  # not yet: `start` has the deadline
    finally:
        connection.close()


def start(container: str) -> float:
    """Milliseconds from `docker start` to the first 200 of /readyz, the work of Docker included."""
    begin = time.monotonic()
    docker("start", container)
    port = published_port(container)
    while port is None or not is_ready(port):
        if time.monotonic() - begin > 30:
            raise TimeoutError(f"not ready after 30 s: {docker('logs', container)}")
        time.sleep(0.002)
        port = port or published_port(container)
    return (time.monotonic() - begin) * 1000


def load(duration: str) -> dict[str, Any]:
    out = docker(
        "run", "--rm", "--network", NETWORK, "--cpuset-cpus", LOAD_CPUS, LOAD,
        "--no-tui", "--output-format", "json", "-z", duration, "-c", str(CONNECTIONS), "-q", str(RATE),
        "--latency-correction", "-m", "POST", "-T", "application/json", "-d", '{"name":"Ada"}',
        "http://app:8080/v1/hello",
    )  # fmt: skip
    return json.loads(out)


def measure_load(image: str) -> dict[str, float]:
    container = create(image)
    try:
        start(container)
        time.sleep(10)
        _, idle = usage(container)
        load(WARMUP)
        cpu_before, _ = usage(container)
        begin = time.monotonic()
        result = load(SECONDS)
        seconds = time.monotonic() - begin
        cpu_after, loaded = usage(container)
        codes = result["statusCodeDistribution"]
        if set(codes) != {"200"}:
            raise RuntimeError(f"{image} answered {codes}, errors {result['errorDistribution']}")
        return {
            "idle MiB": idle,
            "loaded MiB": loaded,
            "CPU ms per 1000 requests": (cpu_after - cpu_before) * 1e6 / codes["200"],
            "CPU cores": (cpu_after - cpu_before) / seconds,
            "requests/s": result["summary"]["requestsPerSec"],
            "p50 ms": result["latencyPercentiles"]["p50"] * 1000,
            "p99 ms": result["latencyPercentiles"]["p99"] * 1000,
        }
    finally:
        docker("rm", "--force", container)


def measure_start(image: str) -> float:
    container = create(image)
    try:
        return start(container)
    finally:
        docker("rm", "--force", container)


def main(directories: list[Path]) -> None:
    images = {directory.name: f"app-benchmark/{directory.name}" for directory in directories}
    for directory in directories:
        docker("buildx", "build", "--quiet", "--load", "--file", str(directory / "Containerfile"),
               "--tag", images[directory.name], str(directory))  # fmt: skip
    docker("network", "create", NETWORK)
    try:
        # Taking turns: what else the machine does hits all of them.
        starts = [{name: measure_start(image) for name, image in images.items()} for _ in range(STARTS)]
        rounds = [{name: measure_load(image) for name, image in images.items()} for _ in range(ROUNDS)]
    finally:
        docker("network", "rm", NETWORK)
        docker("image", "rm", *images.values())
    for name in images:
        times = [turn[name] for turn in starts]
        print(f"{name}\n  start to ready, ms: median {statistics.median(times):.0f}, {min(times):.0f} to {max(times):.0f}")
        for key in rounds[0][name]:
            values = [turn[name][key] for turn in rounds]
            print(f"  {key}: median {statistics.median(values):.2f}, {min(values):.2f} to {max(values):.2f}")


if __name__ == "__main__":
    if len(sys.argv) < 2:
        sys.exit("usage: benchmark.py <app directory>...")
    main([Path(argument).resolve() for argument in sys.argv[1:]])
