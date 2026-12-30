# What the templates cost

`charts/app/benchmark.py <app directory>...` measured the six templates in one session on 2026-12-30, on a MacBook with
an M2 Pro, Docker Desktop with 6 CPUs and 12 GiB, arm64: Rust 1.101.0, Go 1.27.5, Node.js 26.15.1, .NET 10.0.16,
Java 25.0.5.1 with Spring Boot 4.2.1, Python 3.15.3 with FastAPI 0.168.5.

| | Rust | Go | Node.js | C# | Java | Python |
|---|---|---|---|---|---|---|
| Image, compressed / unpacked, MB | 11 / 41 | 4 / 12 | 64 / 211 | 51 / 135 | 81 / 225 | 46 / 146 |
| Known vulnerabilities, critical / high / with a fix | 0 / 11 / 0 | 0 / 0 / 0 | 0 / 13 / 0 | 0 / 0 / 0 | 0 / 3 / 0 | 0 / 11 / 0 |
| `docker start` to ready, ms | 263 (209 to 468) | 251 (201 to 359) | 499 (381 to 734) | 484 (375 to 878) | 1467 (1166 to 1985) | 526 (389 to 732) |
| Memory idle, MiB | 0.9 | 2.4 | 35 | 19 | 110 | 40 |
| Memory after 80000 requests, MiB | 3.4 | 8.8 | 62 | 36 | 160 | 40 |
| CPU per 1000 requests, ms | 63 (58 to 66) | 95 (94 to 96) | 102 (94 to 110) | 162 (147 to 172) | 185 (160 to 216) | 207 (193 to 221) |
| p50, ms | 0.18 | 0.20 | 0.25 | 0.22 | 0.30 | 0.54 |
| p99, ms | 1.2 (1.1 to 3.4) | 1.5 (1.4 to 1.6) | 3.2 (3.0 to 18.5) | 3.0 (1.9 to 3.0) | 7.3 (2.8 to 13.6) | 14.6 (2.9 to 38.1) |

Medians, with the range where it says something: 10 starts, 3 rounds of load, the apps taking turns.

## Next to the numbers of others

A widely read comparison claims other sizes and idle memory. It does not measure the same thing: other apps, base
images, versions and machines, and we do not know how it counts either number.

| | Go | Node.js | C# | Java | Python |
|---|---|---|---|---|---|
| Image there, MB | 24 | 80 | 250 | 180 | 300 |
| Image here, compressed / unpacked, MB | 4 / 12 | 64 / 211 | 51 / 135 | 81 / 225 | 46 / 146 |
| Idle memory there, MB | 8 | 45 | 95 | 120 | 85 |
| Idle memory here, MiB | 2.4 | 35 | 19 | 110 | 40 |

C# and Python differ most. Why cannot be told from outside, so this is no proof that either number is wrong.

## Method

- Load: `POST /v1/hello` with a small JSON body at a fixed 2000 requests per second over 50 connections, 10 s to
  warm up and 30 s measured, with oha in a container on the same Docker network. Latency is corrected for
  coordinated omission. All requests were answered with 200.
- The app runs hardened as on the platform, with a memory limit of 256 MiB for each and `LOG_LEVEL=info`, so a line is
  logged per request. App and load generator have two CPUs each, not the same ones.
- CPU and memory come from the cgroup, memory without the file cache: that can be dropped, and it counts for the container
  that reads a file first. The first JVM on a node shows about 70 MiB more.
- Image: the root filesystem, and the same through gzip. Vulnerabilities: grype 0.122.1.

## What it does not say

- The route does nothing. The work of a real app, its libraries and its database decide its cost, not these numbers.
- The limit decides how much a garbage collector uses: Java and Node.js take a share of it for the heap. With another
  limit they show other numbers.
- 10 s are a short time to warm up a JVM or .NET: their CPU and p99 would get better after minutes.
- Each template has a framework of its own. This compares templates, not languages: Go uses its standard library alone,
  Java a large framework.
- A local Kubernetes cluster ran on the same machine, at about one CPU, and other work. The ranges of p99 overlap: only
  the median and the CPU tell the apps apart.
- The time to ready is mostly Docker's own work for all but Java: Rust and Go cannot be told apart, nor can Node.js, C#
  and Python. With a tenth of a CPU, Java needs 45 s, Python 4 s and C# 3 s.
- 2000 requests per second is a moderate load. This is no comparison of the highest throughput, where Node.js and
  Python would stop first, because one process runs their code on one CPU.
- arm64 on a laptop. Nothing was measured on amd64 or on a server.
