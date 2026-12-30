# Production readiness

The platform is measured against LearnKube's
[Kubernetes production readiness checklist](https://learnkube.com/production-best-practices) of 40 items, version of
6 May 2026. The numbers are its order. **31 are met, 8 partly and 1 does not apply.**

"Conformance" is `charts/app/conformance.sh`; "template" means the C#, Go, Java, Node.js, Python and Rust
templates. An app that does not come from a template has to pass the same test. "Met" means that the platform or a template does it and something
proves it, not that a team cannot undo it.

## 1. The application

| # | Item | | Who | Evidence | Missing |
|---|---|---|---|---|---|
| 1 | Logs to stdout | met | template | JSON without secrets: conformance | |
| 2 | Configuration from variables or files | met | template | validated at the start, variable by variable: conformance | |
| 3 | Shuts down gracefully | met | template | a slow request in flight, an idle connection, the program is PID 1: conformance | |
| 4 | Health signals | met | template | liveness asks nothing else: conformance, with the database paused | a team can break it later: the test runs only when the app declares a database |
| 5 | No state on the local disk | met | platform | read-only root filesystem | |
| 6 | Long-lived connections | met | template | clients are sent away while the app drains: conformance | a client that keeps its connection does not see new pods until then |
| 7 | Minimal image | met | template | no shell, package manager or setuid file: conformance | |
| 8 | Stable tags, no `:latest` | met | platform | version and digest in `gitops`, policy `tenant-image-digest` | |

## 2. The manifests

| # | Item | | Who | Evidence | Missing |
|---|---|---|---|---|---|
| 9 | Readiness, liveness and startup probes | met | platform | `charts/app/tests` | |
| 10 | Requests and limits | met | platform | memory requested as limited, no CPU limit: LimitRange, quota; the runtime respects the limit: conformance | Python has no limit for its heap: an app that needs more is killed |
| 11 | Ephemeral storage bounded | met | platform | `charts/app/tests`; live: evicted after 53 s | |
| 12 | Explicit rolling update | met | platform | [Rollout](contracts.md#rollout); live: no request of 100,000 lost with one replica, a version that does not start is aborted | |
| 13 | Old and new version together | partly | team | every canary runs both; migrations are a hook that conformance runs twice | nothing checks that a migration only adds, and the old version is not tested on the new schema |
| 14 | Reload of ConfigMaps and Secrets | partly | platform | a changed ConfigMap restarts the pods | a changed secret does not: it counts from the next release on |
| 15 | Non-root, read-only, no capabilities | met | platform | PSA `restricted`, conformance | |
| 16 | PodDisruptionBudget | met | platform | with more than one replica, the default in prod; live: one of two pods evicted under load, nothing lost | a team may still choose one replica |
| 17 | Spread over nodes and zones | partly | platform | `charts/app/tests` | this lab has one node: untested |
| 18 | Secrets as files | met | platform, template reads them | conformance: `<NAME>_FILE` | |
| 19 | Meaningful labels | met | platform | team, environment, app and version are written by the chart | |
| 20 | Supported API versions | partly | platform | everything runs on the Kubernetes of `versions.yaml` | nothing warns before an upgrade |

## 3. Security

| # | Item | | Who | Evidence | Missing |
|---|---|---|---|---|---|
| 21 | Pod Security Standards | met | platform | `restricted` in every tenant namespace | |
| 22 | ServiceAccount with minimal rights | met | platform | one per app, without a token: `charts/app`, `charts/team` | |
| 23 | Network closed unless declared | met | platform | default-deny policies, `policies/` | |
| 24 | Images scanned, from a trusted registry | met | platform | scanned and signed at the release, with SBOM and provenance; policy `tenant-image-signature`; what runs is [scanned every day](contracts.md#vulnerabilities) | a new finding stops nothing: the team is told |
| 25 | Admission policies | met | platform | `policies/`, for everything in tenant namespaces | |
| 26 | Workload identity for cloud resources | does not apply | | the lab uses no cloud. Tenants reach OpenBao with a ServiceAccount, not with a password | |
| 27 | External secret store | met | platform | OpenBao, External Secrets | |

## 4. Scaling

| # | Item | | Who | Evidence | Missing |
|---|---|---|---|---|---|
| 28 | Scales horizontally | met | platform | [Autoscaling](contracts.md#autoscaling) | by CPU only |
| 29 | Explicit bounds and scale-down | met | platform | `charts/app/tests`: no autoscaler without a minimum and a maximum; one pod a minute goes | |
| 30 | Vertical scaling as an option | met | platform | decided: apps scale horizontally, a database gets fixed memory, nothing resizes pods by itself | |
| 31 | Requests from real usage | partly | team | the templates were [measured](template-benchmark.md) under a short load | the highest use of 7 days is next to the request in Grafana; no app has been sized by it yet |
| 32 | Priority classes | met | platform | `policies/priorities.yaml`; live: a staging pod took the place of a preview | |
| 33 | Scale-down drains | met | template | live: 4 to 2 pods under load, nothing lost | |
| 34 | Scaling under load tested | met | platform | live: 2 to 4 pods in 15 s with a canary meanwhile, 1.77 million requests, none lost | with a template; an app has to be tested by its team |

## 5. Going live

| # | Item | | Who | Evidence | Missing |
|---|---|---|---|---|---|
| 35 | Health is visible | partly | platform | state and pipeline in Argo CD; requests, errors, duration, logs and events of every app [in Grafana](contracts.md#monitoring), for its team; alerts; [traces](contracts.md#traces) through the apps of a team, without a setting | alerts reach nobody who does not look: the lab has nowhere to send them. An app sends traces from the release on that has the SDK |
| 36 | Events collected | met | platform | [kept for 7 days](contracts.md#monitoring) next to the logs | those of the last hour are there twice after a restart of the collector |
| 37 | Rollback or roll forward decided | met | platform | a canary goes back by itself when [errors rise](contracts.md#canary); an older version is promoted again in Kargo; a database only goes forward | the way back through Kargo has not been tried here |
| 38 | Known what happens when a pod or node dies | partly | platform | live: a pod evicted under load, with one replica and with two; [backups](backup.md) restored | the loss of a node: this lab has one |
| 39 | Runbook | met | platform | [runbook.md](runbook.md), a section for every alert: CI | written ahead: no incident has tested it |
| 40 | Cost reviewed | partly | platform | cost per team, app and environment, and what is idle, [in Grafana](contracts.md#cost) | the prices are an example, and nobody has reviewed anything yet |

## Beyond the checklist

| Item | Who | Evidence | Missing |
|---|---|---|---|
| Starts without its dependencies | team | | an app with a database exits when it is away, and is restarted with a growing delay |
| Dependencies locked, no install scripts, licences | template | lock files, `mise run lint` | |
| Base images by digest, moved by a bot | template | Containerfile, Renovate preset | |
| Quota and default limits per namespace | platform | `charts/team` | |
| Progressive delivery, abort by metrics | platform | [Canary](contracts.md#canary) | an idle canary passes untested |
| Pods start quickly | platform | the signature check asks the newest signer first; measured: 0.2 s when it has checked a matching image before | a signer that does not match costs 5 s per container, every time; at 30 s pods are refused |
| Backups | platform | [backup.md](backup.md) | see there |

`terminationGracePeriodSeconds` can be set, and nothing in the chart compares it with the app's delay and timeout;
conformance does.
