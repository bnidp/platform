# charts/app

Thin wrapper around chartpack 2.1.0 (alias `app`). Teams write chartpack values under `app:` in
`deploy/values.yaml` and `deploy/values-<env>.yaml` of their repository and never set the image, the
host or platform labels.

## Why the renderer passes derived values

A parent chart cannot compute the values of a subchart, and chartpack does not template its image,
labels or Rollout strategy. So the renderer passes `platform.*` and the chartpack paths derived from
it, and `templates/guard.yaml` fails the render when the two disagree.

`platform.{team,env,app,version,digest,host}`: `version` is the image tag (`v1.2.3`, or
`pr-<n>-<head sha>` for a preview), `digest` is `sha256:...` and is required outside preview.
The release name is the resource name: `<app>`, or `<app>-pr-<n>` for a preview.

Derived values (`platform-values.yaml`, `<name>` = release name):

```yaml
app:
  fullnameOverride: <name>
  containers: {app: {image: {repository: ghcr.io/bnidp/<app>, tag: <version>@<digest>}}}  # preview: tag <version>
  global: {labels: {platform.bnidp.io/team: <team>, platform.bnidp.io/env: <env>, platform.bnidp.io/app: <app>}}
  podSettings: {labels: <same three labels>}
  workloads:
    rollout:   # staging and prod
      strategy: {canary: {stableService: <name>-stable, canaryService: <name>-canary,
        trafficRouting: {plugins: {argoproj-labs/gatewayAPI: {httpRoute: <name>}}}}}
    # preview instead: {replicaCount: 1, strategy: {canary: {steps: [], analysis: null}}}
```

## Who renders it

Argo CD, for every environment: the ApplicationSets in `charts/team` pass these values after the team
files, so a team value on a platform path never takes effect. `check-values.sh` is what the app's CI
runs; it puts the platform values first for staging and prod, so the guard rejects such a value in the
pull request instead of letting it be dropped silently.

## What the wrapper adds

`HTTPRoute <name>` (host from `platform.host`, Gateway `lab`, listener `https`), a
`CiliumNetworkPolicy` that lets only the Gateway pods reach port `http`, one that lets only
VictoriaMetrics reach port `metrics`, and a PodDisruptionBudget
when `replicaCount` is above 1. The schema forbids the chartpack paths that would create other
routes, RBAC, Secrets or extra resources.

## Canary analysis

The steps and the reference to AnalysisTemplate `canary` are defaults of this chart, and `guard.yaml`
refuses any other: a release that names an older chart commit keeps the canary of that commit. The
template itself comes from `charts/team`, one per namespace. This chart cannot name one after the app
(chartpack does not template the strategy), and two apps of a team would fight over a shared name.
What it measures and decides: `docs/contracts.md`, Canary.
