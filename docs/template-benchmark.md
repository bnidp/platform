# What the templates cost

`charts/app/benchmark.py <app directory>...` measured the three templates on 2026-12-30, on a MacBook with an M2 Pro,
Docker Desktop with 6 CPUs and 12 GiB, arm64, Rust 1.100.1, Go 1.27.5 and Node.js 26.15.1.

| | Rust | Go | Node.js |
|---|---|---|---|
| Image, compressed / unpacked, MB | 11 / 41 | 4 / 12 | 64 / 211 |
| Known vulnerabilities, critical / high / with a fix | 0 / 11 / 0 | 0 / 0 / 0 | 0 / 13 / 0 |
| `docker start` to ready, ms | 229 (187 to 447) | 207 (200 to 352) | 422 (347 to 836) |
| Memory idle, MiB | 0.9 | 2.4 (2.3 to 3.4) | 35 |
| Memory after 80000 requests, MiB | 3.4 | 8.8 (8.7 to 9.8) | 62 |
| CPU per 1000 requests, ms | 51 (51 to 54) | 84 | 83 (81 to 86) |
| p50, ms | 0.16 | 0.19 | 0.22 |
| p99, ms | 1.3 (1.2 to 1.5) | 1.4 (1.3 to 1.7) | 1.7 (1.5 to 2.1) |

Medians, with the range where it says something: 10 starts, 3 rounds of load, the apps taking turns.

## Method

- Load: `POST /v1/hello` with a small JSON body at a fixed 2000 requests per second over 50 connections, 10 s to
  warm up and 30 s measured, with oha in a container on the same Docker network. Latency is corrected for
  coordinated omission. All requests were answered with 200.
- The app runs hardened as on the platform, with a memory limit of 192 MiB and `LOG_LEVEL=info`, so a line is logged
  per request. App and load generator have two CPUs each, not the same ones.
- CPU and memory come from the cgroup, memory without the file cache that can be dropped.
- Image: the root filesystem, and the same through gzip. Vulnerabilities: grype 0.122.1.

## What it does not say

- The route does nothing. The work of a real app, its libraries and its database decide its cost, not these numbers.
- A local Kubernetes cluster and another one ran on the same machine, at about one CPU. Differences in latency below
  half a millisecond mean nothing here.
- The time to ready is mostly Docker's own work, the same for all: Rust and Go cannot be told apart.
- 2000 requests per second is a moderate load. This is no comparison of the highest throughput, where Node.js would
  stop first, because one process runs JavaScript on one CPU.
- arm64 on a laptop. Nothing was measured on amd64 or on a server.
