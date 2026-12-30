# Production readiness

The items of LearnKube's production best practices, who takes care of each, what proves it, and what is
missing. "Conformance" is `charts/app/conformance.sh`; "template" means the Go, Node.js and Rust templates.
An app that does not come from a template has to pass the same test.

## The app

| Item | Who | Evidence | Gap |
|---|---|---|---|
| Liveness and readiness probes | platform sets them, template answers | `charts/app/tests`, conformance | |
| Liveness depends on nothing else | template | conformance, with the database paused | a team can still break it later: the test runs only when the app declares a database |
| Startup probe for slow starters | platform | `charts/app/tests`; ready 1 s after the start of a Go app | |
| Starts without its dependencies | team | | an app with a database exits when it is away, and is restarted with a growing delay |
| Graceful shutdown | template | conformance: a slow request in flight and an idle connection | |
| Runs as PID 1, gets the signal itself | template | conformance: entry point, SIGTERM | |
| More than one replica in prod | platform: the default; a warning for one | `charts/app/tests`; live: one pod evicted under load lost 134 requests, one of two lost none | a team may still choose one |
| Spread over nodes, disruption budget | platform | `charts/app/tests` | one node: untested in this lab |
| Memory requested as limited, no CPU limit | platform demands, team measures | LimitRange, quota, conformance under a short load | the templates' numbers fit the templates ([measured](template-benchmark.md)) |
| Runtime respects the memory limit | template | conformance; Go soft limit and Node.js heap follow the cgroup | |
| Logs: JSON on stdout, no secret | template | conformance | nobody collects the logs of apps: they go with the pod |
| No state on the local disk | platform | read-only root filesystem | |
| `/tmp` is bounded | platform | `charts/app/tests`, conformance; live: evicted after 53 s | |
| Configuration from outside, validated at the start | template | conformance, variable by variable | |
| Secrets as files | platform, template reads them | conformance: `<NAME>_FILE` | [until every app has moved](contracts.md#moving-to-secrets-as-files-and-one-number-for-memory), a variable without `urlFile` |
| Migrations apart from the start, additive | team | hook; conformance runs it twice | that a migration only adds is not checked |
| Rollback works | platform | release files name chart, image and commit | the old version is not tested on the new schema |
| Metrics, one contract | template | conformance, AnalysisTemplate `canary` | no dashboards and no alerts for teams |
| Tracing | nobody | | missing |

## The image

| Item | Who | Evidence | Gap |
|---|---|---|---|
| Base images by digest, moved by a bot | template | Containerfile, Renovate preset | |
| Minimal: no shell, package manager, setuid file | template | conformance | |
| User 65532, read-only, no capabilities, seccomp | platform demands | PSA `restricted`, conformance | |
| Dependencies locked, no install scripts, licences | template | lock files, `mise run lint` | |
| Scanned | platform | `app-release.yaml` | at the release only: an image that runs is not scanned again |
| Signed, with SBOM and provenance | platform | `app-release.yaml`, policy `tenant-image-signature` | |

## The platform

| Item | Who | Evidence | Gap |
|---|---|---|---|
| Quota and default limits per namespace | platform | `charts/team` | |
| Network: closed unless declared | platform | default-deny policies, `policies/` | |
| Least privilege, no ServiceAccount token | platform | `charts/app`, `charts/team` | |
| Progressive delivery, abort by metrics | platform | [Canary](contracts.md#canary) | an idle canary passes untested |
| Rollout settings | platform | [Rollout](contracts.md#rollout); live: no request of 100,000 lost with one replica, a version that does not start is aborted | |
| Autoscaling | platform | [Autoscaling](contracts.md#autoscaling); live: 2 to 4 pods in 15 s, a canary meanwhile, back to 2 | CPU only |
| Priority of pods | platform | `policies/priorities.yaml`; live: a staging pod took the place of a preview | |
| Pods start quickly | platform | | the signature check takes 10 s per container, every time; with three containers it reaches its limit of 30 s and pods are refused |
| Backups | platform | [backup.md](backup.md) | see there |

`terminationGracePeriodSeconds` can be set, and nothing in the chart compares it with the app's delay and timeout;
conformance does.
