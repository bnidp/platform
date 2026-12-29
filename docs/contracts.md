# Contracts

The names and interfaces every part of the platform is built against. If code and this page
disagree, fix one of them in the same change.

## Shape

- **Flux** (Flux Operator) deploys the platform from a signed OCI artifact. **Argo CD**, with its UI,
  deploys tenant apps only. Flux installs Argo CD, so Argo CD cannot widen its own rights.
- **Helm, not CUE.** Platform components are `HelmRelease` objects or plain YAML. Teams and apps use
  two charts of ours: `charts/team` and `charts/app` (a thin wrapper around chartpack).
- **No Terraform.** Team resources are rendered from `catalog/teams/<team>.yaml`. OpenBao is
  configured by its declarative self-initialisation plus one policy templated by namespace.
- **Rendered manifests.** Kargo renders an app's chart and commits plain YAML to `gitops`; Argo CD
  syncs that YAML. Only previews are rendered by Argo CD.

## Repositories

| Repo | Contents |
|---|---|
| `bnidp/platform` | `catalog/ charts/ clusters/ components/ policies/ mise-tasks/ docs/` |
| `bnidp/gitops` | rendered apps, written by Kargo only; branch per environment |
| `bnidp/.github` (local folder `dot-github`) | reusable workflows, Renovate preset, org profile |
| `bnidp/rust-app-template` | template for `<app>` repos |

`platform` layout: `components/<name>/` holds a `kustomization.yaml`, its source and `HelmRelease`
or plain YAML. `clusters/lab/` holds the kind config, the `FluxInstance` and one Flux
`Kustomization` per component with `dependsOn` and `wait: true`.

## Names

| Thing | Value |
|---|---|
| kind cluster / kube context | `bnidp` / `kind-bnidp` (every command passes `--context kind-bnidp`) |
| Registry | `ghcr.io/bnidp` |
| Label prefix | `platform.bnidp.io/` (`team`, `env`, `app`, `tenant`) |
| Environments | `preview`, `staging`, `prod` |
| Tenant namespaces | `<team>-staging`, `<team>-prod`, `<team>-preview` |
| Kargo project namespace | `<team>` |
| Applications namespace | `argocd-system`; Application `<app>-<env>`, AppProject `<team>` |
| App repo / image | `bnidp/<app>` / `ghcr.io/bnidp/<app>`, tag `v<semver>`, preview `pr-<n>-<full head sha>` |
| Hosts | prod `<app>.lab.localhost`, staging `<app>-staging.lab.localhost`, preview `<app>-pr-<n>.lab.localhost` |
| Platform UIs | `argocd.lab.localhost`, `kargo.lab.localhost`, `idm.lab.localhost` |
| Gateway | `lab` in `envoy-gateway-system`, listener `https`, wildcard `*.lab.localhost` certificate; `idm.lab.localhost` is TLS passthrough |
| Issuer | ClusterIssuer `lab-ca` (existing name-constrained intermediate) |
| Groups | Kanidm group `<team>`, OIDC group claim `<team>@idm.lab.localhost`; admins `platform@idm.lab.localhost` |
| Platform namespaces | `<component>-system`; Cilium in `kube-system`; Kargo in `kargo-system` |

## Catalog: `catalog/teams/<team>.yaml`

This file is the values file of `charts/team`.

```yaml
team: notes                 # ^[a-z][a-z0-9-]{1,18}[a-z0-9]$, equals the file name; platform
                            # namespaces and environment suffixes are refused
description: Notes product team
members:                    # Kanidm persons; a person is in one team
  - {name: alice, displayName: Alice}
quota: {cpu: "2", memory: 4Gi, pods: 30}   # per environment namespace
apps:
  - {name: notes-api}       # repository bnidp/<name>
```

`charts/team` renders: namespaces (PSA `restricted`), ResourceQuota, LimitRange, default-deny
CiliumNetworkPolicies, RBAC, ServiceAccount `deployer`, AppProject with
`destinationServiceAccounts`, one Application per app and environment, the preview ApplicationSet,
Kargo `Project`, `ProjectConfig`, `PromotionTask`, a `Warehouse` and two `Stage`s per app, Kanidm
group and persons, and an ESO `SecretStore` per namespace.

## App repository

`deploy/values.yaml` plus `deploy/values-<env>.yaml` are values of `charts/app`; chartpack values
sit under the key `app`. Teams never set the image tag, the host or platform labels: these arrive as
`platform.{team,env,app,version,digest,host}` plus the chartpack paths derived from them
(`charts/app/README.md`). App container is `app`, HTTP port is named `http`,
probes are `/healthz` and `/readyz`, metrics on port `metrics`.

`charts/app` defaults to an Argo Rollout canary, traffic-weighted through the Gateway API plugin
(`argoproj-labs/gatewayAPI`) on HTTPRoute `<app>` between Services `<app>-stable` and
`<app>-canary`. Argo CD ignores the HTTPRoute backend weights.

## Promotion

1. A `v*` tag makes CI build, scan, sign and push the image.
2. The `Warehouse` makes Freight from the image (semver) and the app repository commit of that tag.
3. `staging` promotes automatically: clone, render `charts/app` with that commit's values, commit
   `apps/<team>/<app>/` to branch `staging` of `gitops`. Both environment branches start from
   `main`; Kargo only replaces that directory.
4. `prod` takes Freight verified in staging and opens a PR to branch `prod`. The PR is opened by the
   GitHub App, so a person can approve it. Kargo waits for the merge.
   Until its first promotion an Application reports a comparison error: its branch path is missing.
5. Argo CD syncs the branch as ServiceAccount `deployer` of the target namespace.

## Rules

- Images by digest in staging and prod, as `<tag>@<digest>` (chartpack has no digest field).
  Kyverno (CEL policies only) verifies the signature:
  issuer `https://token.actions.githubusercontent.com`, workflow
  `bnidp/.github/.github/workflows/app-release.yaml` at an exact, listed commit. Not "any ref": a
  fork's commit is reachable through the parent repository, so any ref would accept a forged workflow.
- Every chart version is pinned; Renovate moves it. Actions are pinned by SHA.
- Every container has requests and a memory limit, no CPU limit. The Docker VM has 12 GiB.
- Nothing secret, no personal email and no private hostname in git: the repositories are public.
- Until the repositories are published, the lab pulls the platform artifact from a local registry,
  without signature verification. Publishing turns verification on.
