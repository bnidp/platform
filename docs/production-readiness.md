# Production readiness

The items of LearnKube's production best practices, who takes care of each, what proves it, and what is
missing. "Conformance" is `charts/app/conformance.sh`; "template" means the Go, Node.js and Rust templates.
An app that does not come from a template has to pass the same test.

## The app

| Item | Who | Evidence | Gap |
|---|---|---|---|
| Liveness and readiness probes | platform sets them, template answers | `charts/app/tests`, conformance | |
| Liveness depends on nothing else | template | conformance, with the database paused | a team can still break it later: the test runs only when the app declares a database |
| Startup probe for slow starters | team | `healthChecks.startup` renders | no default, undocumented; matters for Java and C# |
| Starts without its dependencies | team | | an app with a database exits when it is away, and is restarted with a growing delay |
| Graceful shutdown | template | conformance: a slow request in flight and an idle connection | |
| Runs as PID 1, gets the signal itself | template | conformance: entry point, SIGTERM | |
| More than one replica in prod | template | `deploy/values-prod.yaml` | nothing demands it of an app |
| Spread over nodes, disruption budget | platform | `charts/app/tests` | one node: untested in this lab |
| Requests, memory limit, no CPU limit | platform demands, team measures | LimitRange, quota, conformance under a short load | the templates' numbers fit the templates ([measured](template-benchmark.md)) |
| Runtime respects the memory limit | template | conformance; Go soft limit and Node.js heap follow the cgroup | |
| Logs: JSON on stdout, no secret | template | conformance | nobody collects the logs of apps: they go with the pod |
| No state on the local disk | platform | read-only root filesystem | |
| `/tmp` is bounded | platform | | no size limit by default: a pod can fill the node's disk |
| Configuration from outside, validated at the start | template | conformance, variable by variable | |
| Secrets as files | template is ready | conformance: `<NAME>_FILE` | `charts/app` gives `DATABASE_URL` as a variable |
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
| Quota and default limits per namespace | platform | `charts/team` | none for ephemeral storage |
| Network: closed unless declared | platform | default-deny policies, `policies/` | |
| Least privilege, no ServiceAccount token | platform | `charts/app`, `charts/team` | |
| Progressive delivery, abort by metrics | platform | [Canary](contracts.md#canary) | an idle canary passes untested |
| Rollout settings | platform | | surge, unavailable and deadline are the defaults of Argo Rollouts |
| Autoscaling | platform | `autoscaling.hpa` renders | no metrics API: it never scales |
| Priority of pods | platform | | no PriorityClass: under pressure apps and previews are equal |
| Backups | platform | [backup.md](backup.md) | see there |

## Gaps in `charts/app`, in the order to close them

1. **`/tmp` without a size limit** (`emptyDir: {}`). A team can set `podSettings.volumes: [{name: tmp, emptyDir:
   {sizeLimit: 16Mi}}]`; the default should have one. Conformance runs with 16 MiB.
2. **Secrets as variables**: `DATABASE_URL` should be a mounted file with `DATABASE_URL_FILE`. All apps have to
   read that first.
3. **No default startup probe**, and `healthChecks.startup` without `httpGet` gets no endpoint, as the other two
   do. The Rollout is accepted, but Kubernetes refuses its pods ("must specify a handler type").
4. **Rollout settings** `maxSurge`, `maxUnavailable` and `progressDeadlineSeconds` are not set or checked.
5. **Priority classes**: previews should give way to staging, staging to prod.
6. **Autoscaling** needs a metrics API, or metrics of VictoriaMetrics.

`terminationGracePeriodSeconds` can be set, and nothing in the chart compares it with the app's delay and timeout;
conformance does.
