# Runbook

What to do when something does not work. Alerts are in Grafana (https://grafana.lab.localhost): a team sees its own in
the dashboard Team, platform admins see all under Alerting. **Nobody is called**: where alerts go is set in
`components/victoria-metrics/receivers.yaml`, and this lab has nowhere.

Commands need `--context kind-bnidp`, left out here.

## Who

| What | Who |
|---|---|
| An app, its database's content, its requests and limits, a stopped canary | the team in the label `team`: `catalog/teams/<team>.yaml` has its members |
| Everything in a namespace that ends in `-system`, the node, sign-in, Argo CD and Kargo themselves | platform admins: `components/kanidm/platform-admins.yaml` |
| Restoring a database, retrying a stopped canary | platform admins, asked by the team |

## Where to look

| | |
|---|---|
| How an app is doing, with its last logs and events | Argo CD, the application, tab **Metrics & Logs** |
| Logs of a pod, also one that is gone | Grafana, Team, **Logs**; or Explore with `{kubernetes.pod_name="<pod>"}`. 7 days, all restarts together |
| Logs of the container before the last restart | `kubectl -n <namespace> logs <pod> --previous` |
| What Kubernetes did | Grafana, Team, **Events**; or `{source="events",kubernetes.pod_namespace="<namespace>"}` |
| What changed | the last pull requests in `gitops` under `apps/<team>/<app>`; for the platform the last merges in `platform` |
| The whole platform | Grafana, dashboard Platform; `mise run lab:status` |

## State of a pod

| State | Means | Check |
|---|---|---|
| `Pending` | no room on the node, or its volume is not there | events: `FailedScheduling` says what is missing. The quota shows in the Rollout or ReplicaSet, not here |
| `ContainerCreating`, long | a Secret, ConfigMap or volume is missing | events: `FailedMount` |
| `ImagePullBackOff` | the image does not exist, or the registry does not answer | events. The digest in `gitops` |
| `CreateContainerConfigError` | a key of a Secret or ConfigMap is missing | events |
| `CrashLoopBackOff` | the program ends again and again | previous logs. The last line of an app names a missing variable |
| `Running`, not ready | `/readyz` does not answer 200 | logs of the app |
| `OOMKilled`, exit code 137 | more memory than its limit | [ContainerOOMKilled](#containeroomkilled) |
| `Evicted` | wrote more to disk than it may | events. Logs and `emptyDir` count |
| No pod at all | admission refused it, or the quota is full | events of the Rollout. The message of the policy says what to change |

## Back or forward

- **A canary that fails goes back by itself.** All traffic is on the version before, nothing is urgent. Fix it and release.
- **A bad version that got through:** in Kargo promote the Freight of the version before to `prod`, approve the pull
  request. As quick as a release, and nothing has to be built. Not tried in this lab yet.
- **Forward** when the version before cannot run: a migration that removed something, or data only the new one reads. A
  database never goes back with the app.
- **Data is wrong or lost:** [restore it to a point in time](backup.md#restore-a-database-to-a-point-in-time).
- **The platform:** revert the merge in `platform`. Flux applies it within a minute or two. Do not change the cluster by hand:
  Flux and Argo CD undo it.

## Alerts

An alert whose text links to runbooks.prometheus-operator.dev has its section there: `components/alerting/kubernetes.yaml`.

### Watchdog

This one always fires, and is as it should be. When it does **not**, alerting itself is broken, and no alert here means nothing. The dashboard
Platform shows it (**Alerting last heard** is red) and `mise run lab:status` (the pod `watchdog` is not ready); a minute more or less
after a restart is normal. The way is vmalert, Alertmanager, watchdog: `kubectl -n victoria-metrics-system get pods`, then the logs of the first of them
that does not work. vmalert needs the store: `vmsingle-platform`.

### PodCrashLooping

A container has kept crashing for 10 minutes. Look at its previous logs and the exit code (`kubectl describe pod`):
137 is [memory](#containeroomkilled), 1 is mostly a wrong or missing setting. Did it start with a release? Then
[back or forward](#back-or-forward).

### ContainerOOMKilled

It used more memory than its limit and was killed. Grafana, Team, **Memory by pod**: a slow climb is a leak, a jump is one
request or job. Raise the memory in `deploy/values.yaml`, where it is requested and limited at once, a quarter above the
highest use. For the platform it is in `components/<name>/values.yaml` or next to the container.

### PodNotStarting

Pending for 15 minutes: [state of a pod](#state-of-a-pod). When the node is full, `kubectl describe node` shows what
is requested. Previews go first; close some pull requests.

### PlatformWorkloadDown

A component has fewer pods ready than it should. Its pods, events and logs, and its `HelmRelease` or `Kustomization`:
`kubectl get kustomizations,helmreleases -A`. What VictoriaMetrics' operator makes has a status of its own, with the reason:
`kubectl -n victoria-metrics-system get vmsingle,vmalert,vmalertmanager,vmauth,vmuser,vmrule,vlsingle,vtsingle`. What stops meanwhile: without Kyverno no pod of a team starts, without
Envoy nobody reaches anything, without VictoriaMetrics every canary is stopped.

A StatefulSet (Alertmanager, OpenBao) does not replace a pod that never became ready, also not after the fix:
delete the pod then.

### AppErrors

More than 5 % of the requests got a 5xx for 5 minutes. Grafana, Team: since when, which status, only the canary or stable
too. Then the logs with `level:~"(?i)error"`. 503 only: the app is not ready, or an app it calls is away. After a
release: [back or forward](#back-or-forward).

### AppDown

No pod of the app is available. [State of a pod](#state-of-a-pod).

### CanaryAborted

The new version was stopped, by errors or because its pods did not start; users have the version before. Argo CD shows
the AnalysisRun with the reason. `metrics-present` failed: the app does not measure as [Metrics](contracts.md#metrics)
says. An **error** instead of a failure: VictoriaMetrics did not answer, and the version may be good: a platform admin runs
`kubectl argo rollouts retry rollout <app> -n <namespace>`. The alert ends with the next version.

### PromotionFailed

Kargo could not finish a promotion. Argo CD, the team's application `<team>-pipelines`, or Kargo's UI: the failed step has a
message. Mostly the check of `gitops` failed or its pull request was closed. Promote again when that is solved.

### LogsDropped

A namespace writes more logs than its [budget](contracts.md#monitoring), so lines of it are missing, of every app in it and not only of
the loud one. `{kubernetes.pod_namespace="<namespace>"} source:=budget` in Grafana, Explore, names the containers and how
many lines each lost. Mostly one repeats an error without a pause, or logs at `debug`. What it wrote last:
`kubectl -n <namespace> logs <pod> --tail=20`. Stop that, or log less per request; the budget fills up again by itself.

### KubeJobFailed

A Job has failed for good: for an app a hook, mostly a migration, so the sync of Argo CD stands still and the version before runs. Its logs
in Grafana, Team, **Logs**, also when the pod is gone. After the fix release again; the alert ends when the Job is deleted, which the next sync does.
For the platform: `kubectl -n <namespace> describe job <name>`.

### KubeHpaMaxedOut

The app has as many pods as `autoscaling.hpa.maxReplicas` allows and would take more. Is it real traffic, or a loop? Grafana, Team, **Requests by
status** and **CPU by pod**. Raise `maxReplicas`, if the quota has room, or the CPU that a pod requests.

### KubeQuotaAlmostFull

A namespace uses more than 90 % of its quota. A release needs room for one more pod of the app, so the next one may not start. Grafana, Team,
**What the apps need** shows who requests more than it uses. Lower that, close previews, or ask for more: `quota` in the catalog.

### FixableVulnerability

An image of the team runs in prod with a critical vulnerability for which a fix exists. When it was released it was not known,
or had no fix. Argo CD, the application, tab **Metrics & Logs**, names the package and the version with the fix. Merge the open
pull request of Renovate, or raise the base image or the library, and release: the alert ends when the new version runs. It
cannot be silenced by the team; is the code not reachable, ask a platform admin.

### NodeMemoryLow

Less than 8 % left. kind switches the kubelet's own protection off, so the kernel kills whoever it finds. Grafana,
Platform, **Memory by namespace**: what grew? Close previews, or stop what is not needed. Outside the cluster:
`docker stats`.

### NodeDiskFilling

The disk is over 85 % full. All volumes, images and logs share it, also those of other containers of Docker. `docker system
df` shows what takes it. Old images are the usual reason; do not prune volumes, the backups' data is next to them.

### NodeSystemSaturation

For a quarter of an hour more than two programs have waited for each CPU. Everything is slow, and probes start to fail. Grafana, Platform, **CPU by
namespace**; outside the cluster `docker stats`: a build or another cluster on the same machine counts too.

### NodeMemoryMajorPagesFaults

The node reads parts of programs from the disk again and again, because memory is short: that comes before
[NodeMemoryLow](#nodememorylow). Do the same.

### NodeDiskIOSaturation

Requests wait for the disk. Grafana, Platform, **Pods waiting for memory, disk or CPU**. Often it is memory again, or a backup, a scan of images or
a build. etcd suffers first: the API server becomes slow.

### VolumeFilling

VictoriaMetrics has filled 85 % of its volume. **Active series and new ones per hour** in the dashboard Platform: who brought
more? Drop them in `components/victoria-metrics/scrape.yaml`, or keep fewer days.

### FluxNotReady

A part of the platform has not been applied for 15 minutes. `kubectl get kustomizations,helmreleases -A` has the message; what
depends on it waits too, so start with the first in the order of `clusters/lab/components/components.yaml`. Fix it by a
merge, or revert the last one.

### ApplicationNotHealthy

Argo CD could not apply an app, or it does not run. The application in Argo CD has the message. `OutOfSync`: a sync failed, mostly
because admission refused something. `Degraded`: often a [stopped canary](#canaryaborted).

### CertificateExpiring

cert-manager has not renewed a certificate that ends within 14 days, or cannot make it. `kubectl describe certificate -n
<namespace> <name>`, then its CertificateRequest. When it ends, browsers and other components refuse the connection. The
lab's own CA in `~/.config/bnidp-lab/ca` is not watched.

### ExternalSecretNotReady

External Secrets cannot read or make a Secret. `kubectl describe externalsecret -n <namespace> <name>`. In a team's
namespace mostly the key is not in OpenBao: `mise run secret:set`. All at once: OpenBao is away or sealed.

### BackupProblem

`mise run lab:status` says what is wrong. Until it is solved the last good backup is what there is, so do not run `lab:down` or
delete a database. [Backups](backup.md).

### BackupKeeperStopped

Nothing checks or makes backups. Logs of `deployment/keeper` in `backup-system`; does the container `bnidp-backup` run?
`mise run lab:up` starts it.

### VulnerabilityScanStale

What is shown about these images is old, or they were never scanned. `kubectl -n trivy-system logs deployment/trivy` has the
reason: mostly the registry does not answer, limits how much somebody may fetch, or sends to a host that
`components/trivy/networkpolicy.yaml` does not name. It tries again every two hours. Which images:
`time() - trivy_scan_timestamp_seconds > 259200 or trivy_scan_failed == 1` in Grafana, Explore.

### TargetDown

A component runs and does not answer with its metrics, so other alerts are blind for it. Is its pod ready? Does its network
policy admit VictoriaMetrics? For an app: `/metrics` on the port `metrics`; its next canary would be stopped.

### VictoriaMetrics itself

Alerts about the programs that watch the rest. Each has a dashboard by its authors in Grafana, folder **Monitoring itself**, for platform admins.

| Alert | Then |
|---|---|
| ConfigurationReloadFailure, AlertingRulesError, RecordingRulesError | a rule is wrong, which CI should have found. Logs of `deployment/vmalert-platform` |
| TooManyMissedIterations | the store answers slowly. Its dashboard: slow queries, memory |
| RemoteWriteErrors | vmalert cannot write into the store, so teams do not see their alerts. Is `vmsingle-platform` ready? |
| AlertmanagerErrors | Alertmanager does not answer: `vmalertmanager-platform-0` |
| ReconcileErrors | the operator cannot make what an object says. Its status has the reason: `kubectl -n victoria-metrics-system get vmsingle,vmalert,vmalertmanager,vmauth,vmuser,vmrule,vlsingle,vtsingle -o yaml`. What runs keeps running as before |
| RowsRejectedOnIngestion | a store refuses data; the label `reason` says why. Too old or in the future: a clock. Too long, or too many labels: who sends that? |
| TooHighMemoryUsage | more than 80 % of its limit for ten minutes: soon it is killed. New series, or a large query? Otherwise raise the limit |

### ScrapeConfigRefused

Something in `components/victoria-metrics/scrape.yaml` is wrong, which CI should have found. The file before is still in use.
The log of `deployment/vmsingle-platform` in `victoria-metrics-system` names the line. Correct it before the pod restarts: then it could not start.

### MetricsMissing

Something that alerts are made of is not there at all. The dashboard Platform, **Targets down**, and the pods of
`victoria-metrics-system` and `node-agents-system`. No alert here means anything until they are back.
