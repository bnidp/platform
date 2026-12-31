# Contracts

The names and interfaces every part of the platform is built against. If code and this page
disagree, fix one of them in the same change.

## Shape

- **Flux** (Flux Operator) deploys the platform from a signed OCI artifact. **Argo CD**, with its UI,
  deploys tenant apps only. Flux installs Argo CD, so Argo CD cannot widen its own rights.
- **Helm.** Platform components are `HelmRelease` objects or plain YAML. Teams and apps use
  two charts of ours: `charts/team` and `charts/app`.
- **No Terraform.** Team resources are rendered from `catalog/teams/<team>.yaml`. OpenBao is
  configured by its declarative self-initialisation plus one policy templated by namespace. What is on
  GitHub is Crossplane objects, rendered from the same file by `charts/github`.
- **Values and versions in git, not rendered YAML.** Per app and environment `gitops` holds one
  file, `staging.yaml` or `prod.yaml`: version, digest, chart commit, app commit. Argo CD runs Helm on exactly those, so
  previews, staging and prod are rendered the same way. ~~Rendered YAML in git~~: about 250 lines per
  app and environment that nobody reviews at scale. ~~Rendered OCI artifacts~~:
  a chart update would need a release of every app.
- **One artifact for all components.** Every merge reconciles all of them in the order of `dependsOn`, about 20 s
  where nothing changed. ~~One artifact per component~~ (Flux's `ArtifactGenerator`): under a second for most
  changes, but `dependsOn` then only asks whether the other component is healthy, not whether it has this merge. A
  new version of an operator could start before the policy that admits its image.

## Repositories

| Repo | Contents |
|---|---|
| `bnidp/platform` | `catalog/ charts/ clusters/ components/ extensions/ policies/ mise-tasks/ docs/` |
| `bnidp/gitops` | `apps/<team>/<app>/staging.yaml` and `prod.yaml` on `main`, written by Kargo only, by pull request |
| `bnidp/.github` (local folder `dot-github`) | reusable workflows, Renovate preset, org profile |
| `bnidp/{dotnet,go,java,node,python,rust}-app-template` | templates for `<app>` repos |

`platform` layout: `components/<name>/` holds a `kustomization.yaml`, its source and `HelmRelease`
or plain YAML. `clusters/lab/` holds the kind config, the `FluxInstance` and one Flux
`Kustomization` per component with `dependsOn` and `wait: true`.

A component with a Helm chart has its settings in `components/<name>/values.yaml`, as plain chart values:
`helm template -f` takes the file as it is. `components/helm-values` says how they reach the `HelmRelease`.

## Names

| Thing | Value |
|---|---|
| kind cluster / kube context | `bnidp` / `kind-bnidp` (every command passes `--context kind-bnidp`) |
| Registry | `ghcr.io/bnidp` |
| Label prefix | `platform.bnidp.io/` (`team`, `env`, `app`, `tenant`) |
| Environments | `preview`, `staging`, `prod` |
| Tenant namespaces | `<team>-staging`, `<team>-prod`, `<team>-preview` |
| Kargo project namespace | `<team>` |
| Applications namespace | `argocd-system`; Application `<app>-<env>`, AppProject `<team>`. Application `<team>-pipelines` deploys nothing: [it shows the team's pipelines](kargo-ui.md) |
| App repo / image | `bnidp/<app>` / `ghcr.io/bnidp/<app>`, tag `v<semver>`, preview `pr-<n>-<full head sha>`. [Several apps in one repository](#shared-repositories): git tag `<app>-v<semver>`, the image is the same |
| Hosts | prod `<app>.lab.localhost`, staging `<app>-staging.lab.localhost`, preview `<app>-pr-<n>.lab.localhost` |
| Platform UIs | `argocd.lab.localhost`, `kargo.lab.localhost`, `grafana.lab.localhost`, `idm.lab.localhost` |
| Gateway | `lab` in `envoy-gateway-system`, listener `https`, wildcard `*.lab.localhost` certificate; `idm.lab.localhost` is TLS passthrough |
| Issuer | ClusterIssuer `lab-ca` (existing name-constrained intermediate) |
| Groups | Kanidm group `<team>` for the admins of a team, `<team>-viewers` for its viewers; OIDC group claim `<team>@idm.lab.localhost`; platform admins `platform@idm.lab.localhost` |
| Platform namespaces | `<component>-system`; Cilium in `kube-system`; Kargo in `kargo-system` |

## Catalog: `catalog/teams/<team>.yaml`

This file is the values file of `charts/team` and `charts/github`. People do not write it: a
[ticket in Jira](jira.md) does.

```yaml
team: notes                 # ^[a-z][a-z0-9-]{1,18}[a-z0-9]$, equals the file name; platform
                            # namespaces and environment suffixes are refused
description: Notes product team
members:                    # Kanidm persons; a person is in one team
  - {name: alice, displayName: Alice, github: alice-gh}   # github: login, optional; without it the
                            # person signs in to the platform but is in no GitHub team. One login may be in several teams
  - {name: bob, displayName: Bob, role: viewer, jira: "712020:4f1c…"}   # role: admin or viewer, see Roles. jira: Atlassian account ID, optional: who asks in Jira
                            # as this person. One account is one person. It is public like the rest of this file: the
                            # ID is opaque, and tells a name only to who can sign in to the same Jira site
githubTeamId: 1234          # only for a GitHub team that is older than its entry: it is used as it is
quota: {cpu: "2", memory: 4Gi, pods: 30}   # per environment namespace
apps:
  - {name: notes-api}       # repository bnidp/<name>, which exists
  - {name: notes-web, template: rust-app-template}   # repository that is made from the template
  - {name: notes-jobs, repository: notes-tools, path: apps/notes-jobs}   # folder of an existing repository
```

One line per member and per app: `platform:pack` refuses another style, and so does CI.

### Roles

`role` says what a person may do with what the team has. An entry without it is an admin: that is what everybody was before
there were roles. Jira always writes it. A team has at least one admin.

| | `admin` | `viewer` |
|---|---|---|
| Kanidm group | `<team>` | `<team>-viewers` |
| Argo CD | sees the apps and their logs, syncs previews and staging | sees the apps and their logs |
| Kargo, and the tab Pipeline | sees everything of the team, promotes, retries, aborts, asks for new versions | sees everything of the team |
| Tab Metrics & Logs, metrics and logs in Grafana | those of the team | the same |
| [Grafana](#grafana-for-teams) | saves dashboards, folders and alert rules in the place of the team | looks at them |
| GitHub | with a login: pushes to the team's repositories, approves prod | nothing beyond what everybody has. The repositories are public. A login stays in the catalog, for the day the person becomes an admin |
| Jira | adds apps from templates and removes apps without anybody | nothing without the approval of the platform team, except a new link for the own sign-in |

The names are those of Argo CD, Kargo and Grafana, and say what they do in one word. "Member" is anybody in the team; who runs
the platform is always called a platform admin.

**One place decides:** `charts/team/templates/kanidm.yaml` puts the person in one of the two groups. Everything else only knows the
groups, and a program that does not know the second one gives a viewer nothing. The GitHub team and Jira read `role` itself: they do
not ask Kanidm. A person in both groups for a moment, while a role changes, counts as an admin.

A new role counts at the next sign-in. Without one it takes a quarter of an hour at most in Argo CD and Kargo, whose tokens live that long
and are made with the groups of the moment, and an hour in Grafana.

Two things a viewer can do that are no change: ask Argo CD to compare an app with git again, and ask Kargo, in its own UI, to look
for new versions now. Both do that by themselves all the time, and neither has a right of its own to take away.

`charts/team` renders: namespaces (PSA `restricted`), ResourceQuota, LimitRange, default-deny
CiliumNetworkPolicies, RBAC, ServiceAccount `deployer`, the canary's AnalysisTemplate, AppProject with
`destinationServiceAccounts`, an ApplicationSet per environment and one for previews,
Kargo `Project`, `ProjectConfig`, `PromotionTask`, a `Warehouse` and two `Stage`s per app, Kanidm
groups and persons, and an ESO `SecretStore` per namespace.

## Shared repositories

One repository per app is the rule. With `repository` and `path` an app lives in a folder of a repository that other
apps use too, also those of other teams. The last part of `path` is the name of the app, `template` does not go with
it, and the repository of one app cannot be a shared one as well. The image, hosts, namespaces and files in `gitops`
are those of any other app.

| | |
|---|---|
| Folder | what a repository of its own has at its root: `Containerfile`, `mise.toml` with the tasks, `deploy/` |
| CI | `app-ci.yaml` with the input `path`, for the apps a change concerns |
| Release | tag `<app>-v<semver>`, which release-please makes in manifest mode. `app-release.yaml` has no input: it takes the folder from the catalog, and refuses an app that the catalog has elsewhere |
| Preview | label `preview-<app>`; one pull request can have several |
| Kargo | takes the newest tag of the app, not the highest version: it reads versions only from tags that are nothing else. After a fix of an older line there is no new Freight until a release with a higher version |
| Pull requests | Argo CD asks for them with a token of the GitHub App that can only read (`components/argocd-credentials`) |

GitHub gives write access to a repository, not to a folder. What another team in the same repository can do:

| Another team | Stopped by |
|---|---|
| cannot change your app on `main` | `.github/CODEOWNERS` with a line per folder, and a ruleset on `main` that demands a pull request and the code owner's review. Without the ruleset the file is only a hint. The platform does not make it: whoever owns the repository does |
| cannot deploy another image as yours to staging or prod | the check of `gitops`: the image must be signed by `app-release.yaml` for the tag, commit and repository of your app |
| cannot deploy to your prod | the approval of your team in `gitops` |
| **can** release what is on `main` of your folder, by a tag, and so deploy it to your staging | |
| **can** hold up your releases: push a tag or an image with a high version. Nothing wrong is deployed, but Kargo offers nothing new until somebody deletes it | |
| **can** run code in your previews: label a pull request that changes your folder, or push the image of a preview. It runs as your team in `<team>-preview`, with the secrets there, and reaches the staging apps that admit yours | |

So share a repository only between teams that would let each other run code in their previews.

## GitHub

`charts/github` renders Crossplane objects in `crossplane-system`, a chart and a Flux `Kustomization` of
their own: when GitHub or Crossplane is down, the cluster side of a team is still deployed.

| Object | May | So |
|---|---|---|
| Repository with `template` | observe, create, update settings | squash only, branches deleted on merge. If the name is taken the creation fails, and the team gets no access |
| Repository without `template` | observe | nothing in it changes, except the label `preview` when it is missing. A [shared](#shared-repositories) one gets a label `preview-<app>` per app |
| `.github/CODEOWNERS`, with `template` only | observe, create | written when it does not exist, then never again |
| Team | observe, create, update; with `githubTeamId` observe | |
| Rule `prod: team <team>` in `gitops` | observe, create, update | the team must approve `apps/<team>/*/prod.yaml`. It adds to the ruleset `main`, without a bypass |
| Membership, access of the team to its repositories and to `gitops` | everything | goes away with the catalog entry |

Nothing here has `Delete` for a repository, a team or a rule: what leaves the catalog stays on GitHub.

An app leaves the catalog before its team does, in a pull request of its own (`apps: []` for the last one): Argo CD
deletes what the app had as the ServiceAccount `deployer` of the team, and stands still when that is gone first. Then
its files in `gitops` can be deleted by a pull request.

The numbers GitHub gives to teams and rules live only in the cluster. After `lab:down` and `lab:up`, or when a
number is lost, the Composition `githubteam` asks GitHub for what it does not know (step `adopt`) and takes over
what the platform made before. Nobody has to edit the catalog. It adopts only with proof, never because of a name:

| Object | Adopted when |
|---|---|
| Rule | `gitops` has the rule `prod: team <team>`: only administrators can make one |
| Team | that rule names it as the reviewer |
| Repository with `template` | that team can push to it already |

Without proof the object is created, and that fails when the name is taken: a request for a name that belongs to
somebody else gives nobody access. So does a rebuild between the creation of a team or a repository and its
proof, a few seconds later; `mise run lab:status` shows it. When GitHub does not answer, nothing is created. A
team that left the catalog and comes back gets its old GitHub team again, but not its repositories made from a
template: the access, and with it the proof, went away with the entry.

`githubTeamId` is not for rebuilds. It is the consent to use a team that the platform did not make, and keeps
Crossplane from changing it.

The key of the GitHub App is the Secret `github-app` in `crossplane-system`, made by `lab:up`. The provider
reads it, and External Secrets copies it to Kargo's shared credential, whose `github-token-scopes` follow
the catalog. External Secrets also makes the token of the step `adopt` from it: for an hour, read only. No
team can read any of them. The App administers every repository of the organization, so whoever
holds the key, or controls the provider, controls the organization's repositories and with them what the
cluster runs.

## Jira

[How it works](jira.md). A person is an Atlassian account ID, never a name: `jira:` in the catalog says which one. The
text of a ticket is hostile everywhere: the service compares it with patterns, answers without repeating it, and logs
none of it.

Whoever merges in `platform` controls the cluster, so the service cannot. It starts one workflow, with a token of the
GitHub App for this repository that lasts an hour. The workflow believes a signature (Ed25519), not the token: the
private key is only in the cluster and with the owner, the public one is the variable `JIRA_PUBLIC_KEY`. An order is
valid for an hour, changes `catalog/teams` only, and is checked again by the same code.

| Somebody has | Can | Cannot |
|---|---|---|
| an account in Jira | write tickets and comments. Many wrong commands get one answer, and nothing is ordered without approval | approve; see a sign-in ticket; change a status |
| the account of a team's admin | add apps from templates (up to 20) and remove apps of that team without anybody, **prod included**; take over that person's sign-in with `/reset-login` | touch another team, an existing repository or people. With the account of a viewer: only the sign-in |
| the account of an approver | **approve every request**, so also give a GitHub login write access to the repository of any app, and with it release that app | approve their own, where `OWN_REQUESTS` is `refused`. Approve what was changed after it was shown: a changed request is shown again |
| the right to edit tickets | break a ticket: the state on it is signed, for this ticket | forge an approval, or move one to another request by putting an old state back: the comments of the service show that it is old, and the request is shown again. A command that somebody else edited does not count |
| the Jira token | read every ticket the account sees, **sign-in links that nobody has used yet included**; write false answers. With the account of a person, as in this lab: approve as that person | sign an order |
| the GitHub token | start, stop, repeat and disable workflows here: releases stand still, or `main` is published once more | order anything, write, merge. Repeating an order of the last hour fails, because it is done |
| the Kanidm token | reset the sign-in of **every member of a team** | that of a platform admin: they have high privilege, because they are in the same role (`components/jira-service/identity.yaml`). Read credentials, change people or groups |
| the pod, or its Secret with the key | all of the three, and **order every change of the catalog** without anybody: the same as an approver. Every one is a merged pull request, and another one undoes it | change the platform itself or `gitops`, or read a Secret of another namespace |
| the right to change variables of this repository, or administer the App | replace the public key: they control the organization anyway | |

What only Jira holds, Jira's administrators can break: they can join the group that approves. Jira's audit log shows it.

## App repository

`deploy/values.yaml` plus `deploy/values-<env>.yaml` are values of `charts/app`
([what can be set](../charts/app/README.md)). Teams never set the image, the host or platform labels: these
arrive as `platform.{team,env,app,version,digest,host}`. App container is `app`, HTTP port is named `http`,
probes are `/healthz` and `/readyz`, metrics on port `metrics` (see Metrics).

`charts/app` defaults to an Argo Rollout canary, traffic-weighted through the Gateway API plugin
(`argoproj-labs/gatewayAPI`) on HTTPRoute `<app>` between Services `<app>-stable` and
`<app>-canary`. Argo CD ignores the HTTPRoute backend weights. A worker (`Deployment`) or `CronJob` has no
route and no canary.

### Behaviour

What the image must do in any language. `charts/app/conformance.sh <app directory> <method> <path> <JSON body>`
builds and runs it as the platform does, without a cluster, and checks every line of this table; in an app it
is `mise run conformance`. Who checks the rest: [production-readiness.md](production-readiness.md).

| | Contract |
|---|---|
| Image | user 65532 by number, `ENTRYPOINT` is the program itself; no shell, package manager, setuid file or `VOLUME` |
| Files | the root filesystem is read-only; only `/tmp` can be written, and it is not kept |
| Configuration | environment variables, all required: without one the app exits with an error that names it. For each `<NAME>` the app also reads the file that `<NAME>_FILE` names, which is how secrets arrive |
| `/healthz` | the process answers. It never asks another system, the database included |
| `/readyz` | 200 when it may get requests, 503 from SIGTERM on |
| SIGTERM | keeps serving for `SHUTDOWN_DELAY_SECS`, now with `Connection: close` in every answer, so that clients that keep their connection leave before the listener does. Idle connections stay open meanwhile: a request may be on its way. Then stops listening, finishes open requests within `REQUEST_TIMEOUT_SECS`, closes idle connections and exits with 0. Both together are shorter than `terminationGracePeriodSeconds` (30 unless set) |
| Idle connections | stay open longer than the gateway keeps them, which is an hour: who closes first can lose a request |
| Requests | a body that is too large gets 413, one that is wrong 4xx. No answer tells language, versions or stack |
| Memory | stays under the limit of `deploy/values.yaml` under load. A runtime with a heap must be told the limit |
| Logs | JSON lines on stdout or stderr, also the last one before a crash, with `timestamp` (RFC 3339), `level` and `message`. Lines about a request have `request_id`, from the header `x-request-id` or made up, and `trace_id` when it is [traced](#traces). No secret, no query |
| Traces | if it sends any: only with `OTEL_EXPORTER_OTLP_ENDPOINT`, never a reason to fail, to start later or to end more than a second later. No secret, query, body or personal data in a span: the route template, not the path |

### Database

`database: {postgres: {}}` gives the app a PostgreSQL of its own in every environment: a CloudNativePG `Cluster`
`<app>-db` in the team's namespace, in the version the platform chooses. It is no superuser's: the app owns the
database `app`.

| What | How |
|---|---|
| Connection | `postgresql://<user>:<password>@<host>:5432/app` in the file that `DATABASE_URL_FILE` names, in container `app` and in every container of a hook. The platform sets it, a team that sets it too is refused |
| Order | the database is healthy before hooks with `when: before` run, and these are done before the app's pods start |
| Migrations | in a hook. The version before keeps running during a canary and after an abort, so a migration only adds; what nothing uses any more goes in a later release |
| Reached by | the app's pods and its hooks, nobody else. A team can read no Secret and open no terminal in a pod |
| Preview | an empty one of its own, deleted with the preview |
| Size | `storage`, 1Gi unless set. The lab's volumes cannot grow: another size later needs a new database |
| Cost | 256Mi of memory per instance, one volume; both count in the team's quota. With 5 volumes per namespace, 5 previews at a time can have a database |
| `instances: 2` | the database survives the loss of a pod within seconds; replication is asynchronous, so the last writes can be lost. With one instance it is away while its pod restarts |
| Backup | in prod always, in staging with `backup: true`, in a preview never. Every point of the last 14 days can be restored, and after `lab:down` and `lab:up` the database comes back by itself. It costs 64Mi requested and 256Mi limit per instance. [How](backup.md) |

The platform makes the `ObjectStore` of a database, its credentials and its daily base backup; no team can read or
change them. A database with a backup is made only when the backup keeper has prepared an archive for it.

In prod, neither removing the setting nor removing the app deletes the database: Argo CD leaves the `Cluster` and
its network policy (`Prune=false,Delete=false`), and the setting takes them up again. A platform admin deletes
them (`kubectl -n <team>-prod delete cluster.postgresql.cnpg.io <app>-db`); its backups stay, and a new one starts
from them. In staging the database goes with the
setting. Removing a **team** from the catalog deletes its namespaces, and with them every database of the team; the backups stay.

The operator and its backup plugin have rights in the namespaces of teams, which `platform:pack` lists from the catalog, and in that of
Grafana, whose own database is made and backed up in the same way.

### Calls

The caller declares `calls: [<team>/<app>]`, the app it calls `calledBy: [<team>/<app>]`. Traffic opens when both do,
to port `http` only. Within one team it takes both as well: a chart renders one app's values, so it cannot know
the other side, and a policy that opened another app would be one that admission has to refuse.

| Caller in | Calls | URL, in `<APP>_URL` of container `app` (`payments-api`: `PAYMENTS_API_URL`) |
|---|---|---|
| prod | prod | `http://<app>-stable.<team>-prod.svc` |
| staging | staging | `http://<app>-stable.<team>-staging.svc` |
| preview | staging | the same as staging. A preview has no neighbours, and never reaches prod |

`calledBy` in staging therefore admits previews of the caller too, which run code nobody has reviewed: they can
change data of your staging. Nobody can call a preview.

**During a canary an internal call always gets the stable version.** Only the Gateway splits traffic, and a Service
over both versions would split by number of pods: half the calls from the first second, for an app with one
replica. The price: the canary is judged by the traffic of the Gateway alone. An app that only other apps call
has an idle canary, which passes [untested](#canary).

The network decides who can connect. It does not tell the called app who is calling.

An app hands on the header `traceparent` with every call to another app, so that both are in one [trace](#traces). What comes from
outside with such a header loses it at the gateway: a trace starts there.

### Internet

`internet: [api.github.com]` opens port 443 to exact host names; no wildcards, addresses or other ports. The team
decides and its reviewers see it in the pull request. The platform does not approve hosts: it could not judge
whether a team needs one, and every policy can be listed (`kubectl get ciliumnetworkpolicies -A`).

Cilium allows the **addresses** the cluster's DNS returned for the name. Another site at the same address, as on
a CDN, is reachable too, and any name can still be looked up: this stops accidents and simple malware, not
someone who prepares for it. Hooks have no internet access and call no other app.

### Resources

| | Rule | Because |
|---|---|---|
| Memory | stated once: requested and the limit | it cannot be throttled. A pod that uses more than it requested is the first to be killed when the node runs short, whatever its priority |
| CPU | requested, no limit | a limit only throttles, also on an idle node |
| Disk | 64Mi for logs, and the sizes of the pod's `emptyDir`s, requested and the limit | the kubelet evicts a pod that takes more, within about a minute |

This holds for apps, sidecars, hooks and databases. The sidecar that makes backups keeps 64Mi and 256Mi: a
change of it would restart the databases of prod without anybody's approval. The platform's own components also request what they use and
have a higher limit: together the limits are more than the node has, and requested in full they would leave no room for apps.

A team's quota counts limits, so nothing changes for it. `limits.ephemeral-storage` is 20Gi per environment.

### Priority

When the node is full, previews give way to staging, staging to prod, and all of them to the platform
(`policies/priorities.yaml`). The namespace decides: a policy writes the class into every pod of a team, whatever it asked for.

| Who acts | Goes first |
|---|---|
| The scheduler, when a pod finds no place | the lowest class |
| The kubelet, when memory runs short | pods above their request, then the lowest class. In this lab it does not act: kind switches its limits off |
| The kernel, when there is none left | about whoever is furthest above its request, which an app never is. It knows no classes |

### Rollout

| Setting | Value | Because |
|---|---|---|
| Surge 1, unavailable 0 | everywhere | a new pod is ready before an old one stops, also with one replica |
| `scaleDownDelaySeconds` 30 | staging, prod | the gateway leaves the old pods before they stop |
| `minReadySeconds` | not set | the canary's pauses and measurements are longer |
| `progressDeadlineSeconds` 600, then abort | staging, prod | pods that do not start in ten minutes go away, the version before keeps all traffic, and the Application is `Degraded` until the next version. The first version has none before it: it stays `Degraded` |

One replica is enough for a rollout, not for an eviction: the only pod is gone before its successor is ready, which takes
the time to verify the signature and to start. A disruption budget would not help, it would only
stop a node from being drained. So prod has two replicas unless a team says otherwise.

### Autoscaling

`autoscaling.hpa: {enabled: true, minReplicas: 2, maxReplicas: 6}` keeps the CPU of container `app` at 80 % of what it
requests. More pods come at once; one a minute goes after five minutes in which fewer were enough. The numbers come from
metrics-server, which checks the certificate of the kubelet: `lab:up` hands it the CA. Previews do not scale.

The chart leaves out `replicas`, so Argo CD does not undo what the autoscaler does. An app that had more than one replica
therefore has one for about 20 s when it switches this on: do it when there is little traffic.

## Versions

`clusters/lab/versions.yaml` has every version the cluster runs. An upgrade is a changed line there, by Renovate
or by hand, and a merge. The components hold the settings, with `${versions.<component>.<entry>}` where a version
belongs, or a part of it: `.name`, `.tag`, `.digest`. `platform:pack` fills them in, so the signed artifact is
complete, `lab:up` starts from the same versions as Flux, and a component is built from what `platform:pack` made,
not from git. It fails when an entry is missing, malformed or not used with its digest. `mise run versions` shows
what runs next to what this checkout wants.

| Not in the file | Because |
|---|---|
| Images a chart chooses itself | the chart is pinned by digest, and names their tags |
| The images of the platform: the Kargo extension, the apps | their own releases pin them |
| Tools of people and CI | `mise.toml` |

**The digest decides.** Flux does not look at the tag next to it: change both.

**kind and SeaweedFS** do not run in the cluster. `lab:up` moves SeaweedFS; a new node image needs `lab:down` first.

**PostgreSQL** is also in `charts/app`, which Argo CD renders from git; CI compares the two. The database of Grafana has the new image
at once, and restarts. Databases go on
running the image of before until their environment has the new chart, so admission must accept both:

1. In one pull request change `postgresql.image` and `charts/app`, keep the old line as `postgresql.previous`, and
   add `'${versions.postgresql.previous}'` to the lists in `policies/images.yaml` and `policies/databases.yaml`. CI
   fails without them.
2. When no database runs it any more (`mise run versions`), remove `previous` from the three files.

## Metrics

What an app must expose, in any language: `GET /metrics` on the container port named `metrics`, in the
Prometheus text format, with

| Name | Type | Labels |
|---|---|---|
| `http_requests_total` | counter | `route`: the route template (`/v1/notes/{id}`, not the path); `status`: the three-digit code |

It counts every answered request on port `http`, **including the kubelet's** to `/healthz` and
`/readyz`: that is how an idle app differs from one that measures nothing. Every 5xx must be counted,
also those of middleware. A request that takes too long is a 503, not a 408: the canary has to see it. An
unknown path is counted with a fixed `route`, such as `unmatched`. No label may have a value that a client can
make up, the method included. The histogram `http_request_duration_seconds` and the label `method` are in every
template; more labels and metrics are welcome. A target with more than 5000 samples is not scraped.

VictoriaMetrics scrapes the pods of tenant namespaces every 5 seconds and keeps 7 days. The network policy `allow-metrics` of
`charts/team` admits it; the one that `charts/app` makes names a store that is gone, and goes with the next change of that chart. It sets
`namespace`, `pod`, `app`, `team`, `env` and `pod_template_hash`; the same label from an app becomes
`exported_<label>`.

## Monitoring

| What | Where from | How often |
|---|---|---|
| Teams' apps | port `metrics` of their pods | 5 s |
| The platform's components | every container port named `metrics`, `http-metrics`, `http-prom`, `metrics-port` or `prometheus` outside the teams' namespaces | 30 s |
| What containers are charged for, and prices | `components/opencost` | 60 s |
| State of Kubernetes objects, Rollouts and Kargo's stages | kube-state-metrics, of the [chart](#the-operator) | 30 s |
| Containers and the node | the kubelet, and node-exporter, of the [chart](#the-operator) | 30 s |
| API server | its own metrics | 60 s |

Of the platform only the metrics that `components/victoria-metrics/scrape.yaml` lists are kept: about 10,000 series
of some 150,000. **A dashboard or an alert that needs another one adds its name there.** Of teams' apps everything is kept.

**Labels.** Everything about a namespace of a team has `team` and `env`, whoever measured it: requests, containers,
quotas, Rollouts, Argo CD's applications, the routes of the gateway. So `team` is the one label to filter by.

**One process** scrapes and stores: a second one, like VMAgent, would cost its memory again. A change of
`scrape.yaml` is read without a restart, within two minutes, and refused when it is wrong. A new version restarts it,
for about 15 seconds, which a [canary](#canary) does not notice.

**Logs** of every container are in VictoriaLogs (`components/victoria-logs`), read from the files of the node by the OpenTelemetry Collector
in `components/node-agents`, which may read those files and nothing else there. It is the program that takes the [traces](#traces), too.
JSON lines become fields, `message` is the text, and the time is when the line was written. **Events** of Kubernetes come the same way and are
next to them: Kubernetes itself forgets them after an hour. Both are kept for 7 days, or as many whole days as fit into 800 MiB, together for all.
A restart of the collector, or of the store, neither loses a line nor brings one twice: how far it has read is on a volume.

**A namespace has a budget for its logs**, so that one container that writes without end does not shorten the memory of
all. A team's namespace may write 16 MiB at once and 8 MiB an hour after that, a namespace of the platform four times as much.
A line counts as it goes to the store, with its names, some 200 bytes more than its text. When the budget is used up, lines of that namespace are dropped
until it has filled up a little, whichever container wrote them; the other namespaces notice nothing. Every minute a line with `source` `budget` says for each
container how many were dropped, `logs_dropped_lines_total` counts them per namespace, and the alert `LogsDropped` tells the
team. That is what the collector has read: the kubelet throws files away at 50 MB per container, and what somebody writes faster than it
reads is lost uncounted. The apps here write about 0.2 MiB an hour. 8 MiB are some 5 requests a second with a line each: an app
with more traffic should not log every request.

The budget is a program of ours next to the collector, `components/node-agents/budget.py`, through which the lines go to the store. ~~The collector
itself~~ counts bytes for traces only. ~~A receiver for each team that reads slowly~~: a look at a file reads it to its end, however seldom
(`max_batches` counts files, not bytes), so it limits nothing and only delays lines. ~~A limit in the store~~: VictoriaLogs has one for everything together. ~~A collector
built by us~~ with such a processor would be one more thing to build at every version.

| Query (LogsQL) | Finds |
|---|---|
| `{k8s.namespace.name="shop-prod"}` | logs and events of a namespace |
| `{k8s.namespace.name="shop-prod"} service.name:="orders-prod"` | logs of an app |
| `{k8s.pod.name="orders-…"}` | of one pod, also when it is gone or was restarted |
| `{source="events"} type:=Warning` | events only |
| `{k8s.namespace.name="shop-prod"} source:=budget` | how many lines were dropped |

**The names are those of OpenTelemetry**, the same in logs, events and traces: `k8s.namespace.name`, `k8s.pod.name`, `k8s.container.name`, and
`service.name`, which is `<app>-<env>`. The first three come from the path of the file, which the kubelet chose, and `service.name` from the label of the pod. Fields that a
container prints as `k8s…`, `kubernetes…`, `platform…`, `service…`, `_…` or `source` are left out, also nested ones: otherwise a team could write into the logs of
another. ~~vlagent~~, the collector of VictoriaLogs, was tried (1.57.0) and lets that happen: with it a line that prints a field `kubernetes.pod_namespace`, flat or nested, is in the
logs of the namespace that it names, and its setting `ignoreFields` removes the true names as well. The OpenTelemetry Collector does the same when it takes JSON apart without care;
`mise run check:logs` tries 17 ways.

**Who sees what.** People look at https://grafana.lab.localhost, signed in through Kanidm. A team sees the metrics,
logs and events of its own three namespaces and Kargo project, platform admins see all, anybody else nothing. Not
Grafana decides that but `components/vmauth`, through which every query goes: Grafana sends the token of whoever looks,
and vmauth adds the filter of the team to the query, whatever the query says, or refuses it.

| | |
|---|---|
| Which team | a scope in the token, `team_<team>`, that Kanidm gives to admins and viewers of the team. `platform:pack` writes scope and filter for every team of the catalog |
| Metrics | `extra_label=team=<team>` |
| Logs and events | `extra_stream_filters={k8s.namespace.name=~"<team>(-(staging\|prod\|preview))?"}` |
| Traces | a tenant of their own in the store: `AccountID`, set by vmauth |
| Paths | only those that read, by name. Nobody writes, deletes or exports from there |
| How much | 4 queries of a team at a time; more wait, so that no team takes the stores from the others. VictoriaLogs runs two at a time for all, and refuses one that needs more than 48 MB: ask for less time or fewer groups |
| Who leaves a team | has access for an hour at most: Kanidm fixes the scopes at the sign-in, so Grafana asks for a new one every hour |
| Dashboards | `Team` for everybody and `Platform` for platform admins are files in `components/grafana/dashboards`. So are those that VictoriaMetrics writes about its own programs, in the folder `Monitoring itself`, for platform admins. Teams [save their own](#grafana-for-teams) |

In Argo CD the tab `Metrics & Logs` shows the same for one app, or for one of its resources. It does not go through vmauth: its backend knows the
person from Argo CD, and [adds the filters itself](kargo-ui.md#security).

**What Grafana keeps** (people, sessions, what is saved there) is in a PostgreSQL of its own, `grafana-db`, with a
[backup](backup.md). A new pod of Grafana signs nobody out, and takes over before the old one stops. It is not a cache: nothing about
metrics or logs is in it, and Grafana needs none. What it caches for itself, a few entries, is in the same database; Redis would only be worth its memory
with several replicas. Two replicas are possible now, and one is enough here.

The stores have no login of their own. Whoever reaches their port reads everything and can delete it, so their
network policies name each caller.

**For other programs.** Prometheus' API is `http://vmsingle-platform.victoria-metrics-system.svc:8428`, LogsQL is
`http://vlsingle-platform.victoria-metrics-system.svc:9428`, Jaeger's API for traces `http://vtsingle-platform.victoria-metrics-system.svc:10428/select/jaeger`. A new caller needs a line in the network policy of the store.
If it answers teams it has to add the filters above itself, from an identity that it has checked.

**Checks that can be run again.** The first five run in CI too, with containers of their own and the configuration of this repository, and
touch no cluster. The others only read the lab. `mise run check:<name>`:

| | Checks |
|---|---|
| `operator` | An API server with the full schemas accepts our objects, the operator can use them, and VictoriaMetrics, vmalert and Alertmanager accept what it makes of them. `alert-route` and `separation` run on what it makes, too |
| `separation` | A pod of one team cannot write into the traces of another, whatever it says about itself. A member of one team gets nothing of another through vmauth and `kargo-bridge`: queries, subqueries, arguments and headers that try, paths that are not listed, and tokens that are expired, unsigned, signed by somebody else, for another audience or without a team. Most requests are made as an admin as well, who must get the data by them. **Whoever changes the filters, or what the bridge asks, adds what it could give away** |
| `alert-route` | A real rule fires and arrives at a receiver, through vmalert and Alertmanager with their real rules and route, and the watchdog notices when vmalert stops. Only the waiting times and the address of the receiver are the test's |
| `logs` | What a container prints never gets into the logs of another team, whatever it says about itself. No secret after `token=`, and no event with a link to set a password, is stored. No line is lost or comes twice when the collector, the budget or the store restarts, a file is put aside or a pod is gone. A flood of one team costs the others nothing |
| `metrics-kept` | `scrape.yaml` keeps every metric that a dashboard, an alert or the tab in Argo CD asks for |
| `metrics` | All of them, and those of the canary, are in the store. The script lists the few that are there only when something is wrong |
| `alerts` | No alert fires but those that the script lists, with the reason |

**Alerts** are VMRules in `components/alerting`: ours in `rules.yaml`, and in `kubernetes.yaml` those that the chart would bring and that make
sense on one node of kind. Where both said the same, ours stayed: `components/alerting/NOTICE` lists what was left out and why. Each has a section in the [runbook](runbook.md) or links to that of its
authors. vmalert evaluates them and Alertmanager groups and silences them. A team sees its own by the label `team`, platform admins see all
and may silence them. Where they are sent is a setting, `components/victoria-metrics/receivers.yaml`: in this lab nowhere.

**Who watches the alerts.** One alert, `Watchdog`, always fires. Alertmanager sends it every minute to `components/watchdog`, a small program that belongs to
neither. When nothing has come for five minutes, its pod is not ready any more, so `lab:status` and an event of Kubernetes say it, and the dashboard
Platform. Nothing leaves the cluster. When the whole cluster stands still nobody notices: that would need somebody outside.

**Secrets in logs.** Kaniop writes a link into an event, `TokenCreated` of a `KanidmPersonAccount`, with which anybody
who has it sets the password of that person. A policy (`components/kaniop/events-policy.yaml`) replaces the text before
Kubernetes stores the event, so nobody can read the link there, and the collector drops these events too. In every other event and log line
what follows `token=` is replaced by `REDACTED`, before anything else is done with it. That is a net for accidents: a program that logs a secret in
another form is not caught, so an app must log none (Behaviour, Logs).

**Lost with the cluster.** `lab:down` keeps no metrics, logs, traces, events or silences. `lab:up` starts them empty.

### The operator

`components/victoria-metrics` is the official chart of VictoriaMetrics (`victoria-metrics-k8s-stack`), in two releases: the operator with
its 27 kinds, and what is made of them.

| | Made of | In |
|---|---|---|
| Metrics, alerts, exporters | VMSingle, VMAlert, VMAlertmanager, kube-state-metrics, node-exporter | the chart: `components/victoria-metrics/values.yaml` |
| Alert rules and [cost](#cost) | VMRule | `components/alerting` |
| Logs and events | VLSingle | `components/victoria-logs` |
| Traces | VTSingle | `components/victoria-traces` |
| Who reads what | VMAuth, and VMUsers that `platform:pack` makes for every team | `components/vmauth` |

| | |
|---|---|
| Works in | `victoria-metrics-system` only (`watchNamespaces`), with a Role there and no ClusterRole. It can read and write every Secret of this namespace, and no other one |
| Objects of teams | impossible, three times over: the operator does not look into other namespaces; no role of a team has these kinds, and the chart does not add them to the roles `admin` and `view` of Kubernetes; admission refuses them outside this namespace (`policies/monitoring.yaml`). A rule or a user of the proxy has no filter for a team, so one would read everything |
| Grafana | is not that of the chart but [ours](#grafana-for-teams), with an organization for every team |
| Scraping | `scrape.yaml`, as a whole. The store has a ServiceAccount of ours, because one that the operator makes would find pods in this namespace only. Objects like VMPodScrape are not used: with a file it is one place that says what is kept |
| Costs | the operator 40 MiB, a second container of 9 MiB next to everything that reads a configuration, and 30 to 60 MiB in the API server |
| Kinds without schemas | the chart has them with the schemas of their specs too, and then the API server needs 110 MiB more. Without them nobody complains about a misspelt field in the cluster: `mise run check:operator` does, in CI, with an API server that has the schemas |
| Removing it | what it made has a finalizer that only the operator takes off. So delete the HelmRelease `victoria-metrics` first and wait, and only then what has the operator: together they leave stores behind that nobody can delete |
| What the chart fetches by itself | is switched off: rules and dashboards from the main branches of five repositories, while it is installed. The cluster runs only what `release.yaml` signed |

### Grafana for teams

Every team has an organization of its own in Grafana, named like the team, and its members get into this one only. That is how Grafana
keeps dashboards, folders and alert rules apart: nobody can find, open or change what is in another one. Platform admins are in all of them and in
the first one, `Main Org.`, which has the dashboard `Platform`; they switch at the top left.

| | |
|---|---|
| Comes from git | the datasources `metrics`, `logs` and `traces`, and the dashboard `Team` in the folder "From the platform". A team cannot change them, and has more folders as it likes |
| Admins of the team | save dashboards, folders and alert rules. They are `Editor` in Grafana, not `Admin`, who could add datasources and people |
| Viewers | look, and ask questions of their own in Explore. They save nothing |
| In no team | can sign in and sees nothing |
| At most | 200 dashboards and 50 alert rules per team, each rule at most once a minute |
| Somebody leaves | the session ends within a minute, and what they saved stays with the team |

`components/grafana/organizations.py` makes these places through Grafana's API, because Grafana reads organizations from no file. A new team has its
place a minute after the release of its entry: nobody has to do anything, and nobody is signed out, although Grafana gets a new pod for its new
`org_mapping`. **A team that leaves the catalog loses its place, with everything in it**, like its namespaces and databases. The [backup](backup.md)
has it for 14 days: `db:copy grafana-system/grafana` makes the database of before next to the running one.

The API needs an administrator. That is no person and has no password: `organizations.py` signs a token for itself that is valid for a minute, with a
key made in the cluster that only its pod and Grafana can read. The gateway removes such a token from every request, so it works only
inside the cluster, where only this pod reaches Grafana.

**Alert rules of a team.** Grafana evaluates them when nobody is there, so without a token of a person. They use the datasource **Metrics for alerts**,
which has a token of the team, made in the cluster. vmauth puts the same filter on it, and accepts it for metrics only and only with the header that Grafana
adds to the question of a rule. In a dashboard or in Explore this datasource answers nothing, so there everybody needs their own token as before. Whoever
adds this header by hand, through Grafana's proxy for datasources, gets what they may see anyway: the metrics of their own team. A rule on the datasource Metrics
can be saved, and then shows an error: 401, no token.

~~Rules on logs~~: the store works on two queries at a time for all, and rules would take them. ~~No rules of teams~~ would be safer by one token for each team, but then
every threshold is a pull request to the platform.

**Nothing is sent.** A rule that fires is in Grafana, under Alerting, and nowhere else. The only kind of contact point that is allowed is mail, and there is no
mail server. A webhook would let a team send requests from inside the cluster; the network policy of Grafana stops that a second time: its pod reaches vmauth,
its database, Kanidm, DNS, and github.com for a plugin.

## Traces

A trace shows one request, call by call, through all apps it reaches: which one took the time, and which one failed. The
[chart](../charts/app/README.md) tells every app where to send its spans, and opens the one way there. An app from a template does so
without any setting; one without an SDK of OpenTelemetry ignores the variables and sends nothing.

```
app --OTLP/HTTP--> collector --tenant of the team--> VictoriaTraces --vmauth--> Grafana
                             --tenant of all-------->
```

| Question | Decision | Because |
|---|---|---|
| Store | VictoriaTraces, one node (`components/victoria-traces`), 3 days | works and is operated like VictoriaLogs |
| Way in | one OpenTelemetry Collector, `http://collector.victoria-traces-system.svc:4318`, HTTP only | the store believes any header about the tenant, so no app may reach it |
| Whose is a span | that of the pod whose address the connection has | nothing that a sender can write counts |
| Trace of several teams | each sees its own spans | a span has names, addresses and errors of an app |
| Way out | vmauth, with the token of the person, to Jaeger's API of the store | this API is what Grafana's view of a trace needs. It takes no filter, so every team has a tenant instead |
| Platform admins | a second copy of everything in a tenant for them | no query reads two tenants, and only they see a trace of several teams as a whole |
| Which ones are kept | what failed or took a second first, then all others, both as far as the budget goes | with few requests everything is there, so a line in the log leads to its trace |
| Argo CD | links: *Traces of the app* on the Application, and every `trace_id` in the tab `Metrics & Logs` | Grafana has the view already |
| Exemplars | none | the apps' metrics would have to change in six languages |

**Whose a span is.** The collector asks Kubernetes which pod has the address that the connection comes from, and removes what the
sender says about itself, but for the version and the SDK. It writes `platform.team`, `platform.env`, `platform.app`, `k8s.namespace.name`,
`k8s.pod.name`, and `service.name` as `<app>-<env>`. It reads no header like `X-Forwarded-For`. A pod cannot send from another
address: Cilium drops that ("Invalid source ip"). Addresses are used again, so the sender also names the UID of its pod, which the chart
puts into `OTEL_RESOURCE_ATTRIBUTES`. Both must be of the same pod, or the span is dropped: so the first spans of a new pod never go to
the team that had the address before. The UID opens nothing by itself.

**Other teams in a trace.** A call to an app of another team shows as `→ team <team>` in Grafana, and its attribute `platform.note`
says that its members see the rest under the same trace ID. So both can talk about one request. What each learns of the other:

| | |
|---|---|
| The caller | what it knows anyway: whom it called, how long that took, the status. Not what happened there: no name, attribute, error or address of a span |
| The called app | that a request belongs to a trace, its ID and that of the calling span. Its own part begins there, without its parent |
| Neither | whether the other one keeps its part: every environment has a budget of its own |

**A budget**, per environment of a team, so that no team fills the store or shortens the memory of the others: 4 MiB at once and 1 KiB a
second after that, and next to it half as much for traces with an error or a span of a second or longer. A span has about 320 bytes, so this is
13,000 spans at once, and then three a second. Two teams that use all of it fill about 800 MiB of the store in two days. With a
third team lower the budgets in `components/victoria-traces/team.yaml`, or give the store more. The store drops whole days beyond 800 MiB, but never the last two.

At most 1000 traces of an environment wait for their decision, for 10 seconds. With more than 100 a second the oldest go undecided, also failed ones.
A trace of more than 128 KiB is dropped, as is a request of more than 4 MiB. A flood of one team costs the collector CPU, and others noticed nothing
of one with 25,000 to 190,000 spans a second: when its memory runs short it refuses all for a moment, and the SDKs send again.

What the budget drops is counted, for the team too:
`otelcol_processor_tail_sampling_count_traces_sampled{decision="not_sampled",policy=~".+[.]rest"}`, and in all what went undecided:
`otelcol_processor_tail_sampling_sampling_trace_dropped_too_early`. **No alert:** nothing is broken, and nobody would do anything.

**Not in a trace:** the probes of the kubelet; a query of a URL, which the collector cuts off as a net for accidents; metrics and logs, for which there
are other ways. A trace is there about a minute after its request.

**Without the collector** an app works as before. It logs that spans are lost and forgets them: they are not kept for later.
The collector restarts when a team comes or goes, which loses some seconds of spans.

~~The tenant from a header of the app~~, ~~a token per app~~: a secret more for every app, and the address says it already.
~~Sampling in the apps~~: they do not know yet what will fail. ~~The agent of OpenTelemetry for Java~~: with it `orders` started
in 6.5 s instead of 1.7 and took 70 MiB more. The few spans that the template makes itself cost 0.3 s and 10 to 25 MiB.

## Vulnerabilities

`components/trivy` scans every image that runs, of teams and of the platform, once a day and one at a time.

| | CI, Grype | Cluster, Trivy |
|---|---|---|
| Scans | an image, when it is released | the images that run, every day |
| Finds | what was known on that day | what became known since |
| Also | | images we do not release: databases, Kanidm, Argo CD |
| Then | a critical one with a fix stops the release | the alert `FixableVulnerability`, for a team's own image in prod |

Nothing is stopped or restarted because of it. A team sees the images in its namespaces in Argo CD (tab `Metrics & Logs`) and
in Grafana, by the same label `team` as all metrics. Platform admins see all. Low ones are left out.

Critical and high ones are listed by name, with the package, both versions and a title: of an app's image all of them, also
without a fix, of other images those that have one. Each is a time series, so an image has at most 50 in the list, critical
ones first, then those with a fix. Medium ones are listed for the teams' own images only, 40 of an image, in a metric of their own
(`trivy_medium_vulnerability_info`), and shown in Argo CD on demand. The counts are always complete.

**Secrets in images.** The teams' own images are also searched for what looks like a password, a token or a key: files, the environment and the
history. The metric `trivy_image_secret_info` has the rule that matched, the severity and the file, 20 of an image. **The text itself leaves the scanner in no form**:
not in a metric, a log or its cache. Whoever finds one here makes a new secret first: the image is public, and stays in the registry.

It is one pod of 60 MiB, up to 768 MiB while it scans (the search for secrets needs up to 150 MiB more for an image than without), which is also the limit for all scans together. It may list pods
and nothing else, no Secret in particular, so an image that needs a login cannot be scanned: here none does. The results
are metrics. ~~The operator of Trivy~~: 11 more kinds, a report per workload in etcd, a Job per scan.

Its two databases take 3.5 GB on the disk of the node, and up to 7 GB while new ones arrive: some 100 MB every day, 1 GB for
Java every few days. A new pod fetches them again, and has every result after about ten minutes. Two tools do not
always agree about severity or fix: they use different sources. Neither says whether an app uses the broken code.

## Cost

What a team and an app cost per month: in Grafana, dashboard Team, for the team, and Platform, for admins, and per app in
Argo CD, tab `Metrics & Logs`. Nothing is billed.

| | |
|---|---|
| A container is charged for | what it requests, or what it uses when that is more. `components/opencost` measures it |
| A volume | its size |
| Prices | `components/opencost/prices.json`, in EUR per core, GiB of memory and GiB of disk, each per hour. A merge changes them, from then on |
| An app | its pods, those of its hooks, and its database, in one environment. Previews count for the app |
| A team | its three environments. Its share of the platform and of the idle rest is not in it: admins see both next to the teams |
| Not counted | network, backups, GitHub, people |
| How far back | 7 days, like all metrics. A month is the rate of now times 730 hours, a forecast and no sum |

**The prices are an example**, for a machine of one's own: 1,500 EUR over 4 years and 30 W at 0.30 EUR per kWh are 0.052 EUR per
hour, for 12 cores, 32 GiB and 1 TB. Half of it is for the cores, 40 % for memory and 10 % for the disk. Put in your own.

`components/alerting/cost.yaml` makes the cost from what OpenCost measures, as metrics with the label `team`. That is why a team
sees only its own: OpenCost's API and UI know no teams, so nobody reaches them. A team cannot see the price of the node, which
has no team, but can work it out from its own cost.

## Canary

Staging and prod: 20% for 60 s, 50% for 60 s, then 100%: about 2 minutes, plus the start of the new
pods. The first version of an app in an environment, and previews, have no canary and no analysis.

From 20 s after the canary pods are ready, every 10 s, AnalysisTemplate `canary` (`charts/team`) looks
at the canary pods only. The steps, the analysis and the provider are the platform's; a team's values
that change them fail the render.

| Situation | Decision |
|---|---|
| 5% or more of the canary's requests since its start are 5xx, probes not counted | abort at the first such measurement. With little traffic one 5xx is enough |
| No traffic, but the probes are counted | pass: an idle app must be able to roll out. The version is then **not** tested by requests |
| No `http_requests_total` with these labels, or the pods cannot be scraped | abort: no signal is not a good signal |
| VictoriaMetrics does not answer | abort at the fourth error in a row, 30 to 50 s later; a restart takes less. An outage that starts in the last minute of a canary can go unnoticed |

An abort sends all traffic back to the stable version, and the Application is `Degraded`. The Rollout
stays aborted until the next version, or until a platform admin retries it
(`kubectl argo rollouts retry rollout <app>`).

## Promotion

1. A `v*` tag makes CI build, scan, sign and push the image.
2. The `Warehouse` makes Freight from the image (semver) and the app repository commit of that tag, which in a
   shared repository is `<app>-v*`.
3. `staging` promotes automatically: Kargo opens a PR to `gitops` that changes
   `apps/<team>/<app>/staging.yaml` and merges it as soon as the check of `gitops` passes. The check also asks
   for the signature that `app-release.yaml` made for this tag, commit and repository.
4. `prod` takes Freight verified in staging and opens a PR that changes `prod.yaml`. The PR is opened by the
   GitHub App, so a person can approve it. Kargo waits for the merge. The check demands that the release
   is or was in staging, so prod can go back to an older one.
   An app has no Application in an environment before its first promotion there.
5. Argo CD renders `charts/app` at those commits and syncs it as ServiceAccount `deployer` of the target namespace.

## Rules

- Images by digest in staging and prod, as `<tag>@<digest>`.
  Kyverno (CEL policies only) verifies the signature:
  issuer `https://token.actions.githubusercontent.com`, workflow
  `bnidp/.github/.github/workflows/app-release.yaml` at an exact, listed commit. Not "any ref": a
  fork's commit is reachable through the parent repository, so any ref would accept a forged workflow.
- The one image from elsewhere is a database: pods that the CloudNativePG operator itself makes may run its image,
  the plugin that makes the backups and the PostgreSQL of `charts/app`, by digest. No other pod may have a label `cnpg.io/`.
- A team's network policies are those `charts/app` renders. Policy `tenant-network-policies` refuses any wider one.
- Every version is in [one file](#versions) and pinned, by digest where a registry serves it. Actions are pinned by SHA.
- Every container has requests and a memory limit, no CPU limit ([Resources](#resources)). The Docker VM has 12 GiB.
- Nothing secret, no personal email and no private hostname in git: the repositories are public.
- The cluster runs only what `platform`'s `release.yaml` signed on `main`: a change reaches it by merge.
