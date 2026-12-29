# charts/app

What an app is on the platform. A team writes values in `deploy/values.yaml` and `deploy/values-<env>.yaml`
of its repository; Argo CD adds `platform.{team,env,app,version,digest,host}` (ApplicationSets in
`charts/team`) and renders this chart for every environment. Name, image, labels, host and canary come from
`platform.*` only. The chart is derived from chartpack 2.1.0, see `NOTICE`.

## Values

`values.yaml` has the defaults, `values.schema.json` every key. Unknown keys are refused.

```yaml
containers:
  app:                                    # the app; its image is the release's
    env:
      LOG_LEVEL: {value: info}
      DB_PASSWORD: {valueFrom: {secretKeyRef: {name: db, key: password}}}
    mounts:
      - {path: /etc/app, configMap: settings, readOnly: true}
config:
  configMaps:
    settings: {data: {greeting: hello}}
  externalSecrets:
    db: {data: [{secretKey: password, remoteRef: {key: db, property: password}}]}   # kv/<namespace>/db
workloads:
  rollout: {replicaCount: 2}
```

| Key | What |
|---|---|
| `workloadType` | `Rollout` (default): HTTP service with route, canary and metrics. `Deployment`: worker without HTTP. `CronJob`: needs `workloads.cronJob.schedule` |
| `containers.app` | `command args workingDir env ports healthChecks resources mounts lifecycle securityContext`. A Rollout has the ports `http` 8080 and `metrics` 9090 and the probes `/healthz` and `/readyz` unless they are set |
| `containers.<name>`, `initContainers.<name>` | the same, plus `image: ghcr.io/bnidp/<name>:<tag>@sha256:...`; without it the app's image. Init containers run in alphabetical order; `restartPolicy: Always` makes one a sidecar |
| `env.<NAME>` | `value` (a string), or `valueFrom` with `configMapKeyRef`, `secretKeyRef`, `fieldRef` or `resourceFieldRef`. `<any>: {configMapRef: {name}}` or `{secretRef: {name}}` takes all keys. `null` removes a variable |
| `mounts[]` | `path` and one of `configMap`, `secret`, `persistence`, `volume` (of `podSettings.volumes`); `readOnly`, `subPath`. `/tmp` is always writable |
| `config.configMaps`, `config.externalSecrets`, `persistence` | objects named `<app>-<key>`. `env` and `mounts` use the key alone. A changed ConfigMap restarts the pods, a changed secret does not. A volume is deleted with its entry or its app |
| `podSettings` | `labels annotations securityContext volumes nodeSelector tolerations affinity topologySpreadConstraints terminationGracePeriodSeconds` |
| `workloads` | `rollout.replicaCount`; `deployment.{replicaCount,strategy}`; `cronJob` and `job`: fields of the Kubernetes objects |
| `autoscaling.hpa` | `enabled minReplicas maxReplicas metrics behavior`. The cluster has no metrics API yet, so an HPA only keeps `minReplicas` |
| `pdb` | `minAvailable` or `maxUnavailable` (default 1), used with more than one replica |
| `hooks.<name>` | a Job with `containers`, `backoffLimit` and `activeDeadlineSeconds`; `when: before` the workload is updated, or `after` it is healthy. It can run more than once per release, so it must be repeatable |

A preview always has one replica, no canary and no HPA.

## What is not here

Routes, Services, policies, RBAC, Secrets and monitors: the platform makes the ones an app needs. A one-off
Job is a hook. StatefulSets are not offered.

## Changing it

- The selector and pod labels must stay as they are: a selector is immutable, and a changed pod template
  restarts every app. Nothing that changes with the version of the chart may be in the pod template.
- A new kind also goes into `team.appKinds` of `charts/team`; CI compares the two.
- `mise x -- untt charts/app` runs the tests. `check-values.sh <app> <deploy directory>` is what the CI of an
  app runs, with the chart on `main`.
- A release that names an older chart commit keeps the chart, and the canary, of that commit.

The AnalysisTemplate `canary` comes from `charts/team`, one per namespace. What it measures and decides:
`docs/contracts.md`, Canary.
