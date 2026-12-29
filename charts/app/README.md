# charts/app

Thin wrapper around chartpack 2.1.0 (alias `app`). Teams write chartpack values under `app:` in
`deploy/values.yaml` and `deploy/values-<env>.yaml` of their repository and never set the image, the
host or platform labels.

## Why the renderer passes derived values

A parent chart cannot compute the values of a subchart, and chartpack does not template its image,
labels or Rollout strategy. So the renderer passes `platform.*` and the chartpack paths derived from
it, and `templates/guard.yaml` fails the render when the two disagree. The derived values go in a
file that comes **before** the team files, so a team value on a platform path makes the render fail
instead of being silently dropped. `platform.*` is set with `--set-literal` and always wins.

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
    # preview instead: {replicaCount: 1, strategy: {canary: {steps: []}}}
```

## The command Kargo runs (PromotionTask `render` in `charts/team`)

```sh
# values-<env>.yaml is optional (Kargo: ignoreMissingValueFiles)
helm dependency build charts/app          # uses Chart.lock
helm template <app> charts/app --namespace <team>-<env> \
  -f platform-values.yaml -f src/deploy/values.yaml -f src/deploy/values-<env>.yaml \
  --set-literal platform.team=<team> --set-literal platform.env=<env> --set-literal platform.app=<app> \
  --set-literal platform.version=<tag> --set-literal platform.digest=<digest> --set-literal platform.host=<host>
```

Kargo's `helm-template` step does the same with `valuesFiles`, `setValues` and `buildDependencies`.
The preview ApplicationSet passes the same values as `helm.valuesObject`, which Argo CD applies
after the team files, so there a team value on a platform path is overridden, not rejected.

## What the wrapper adds

`HTTPRoute <name>` (host from `platform.host`, Gateway `lab`, listener `https`), a
`CiliumNetworkPolicy` that lets only the Gateway pods reach port `http`, and a PodDisruptionBudget
when `replicaCount` is above 1. The schema forbids the chartpack paths that would create other
routes, RBAC, Secrets or extra resources.
