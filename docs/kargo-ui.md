# Kargo inside Argo CD

A team works in one UI. Argo CD shows the pipeline of an app, compares staging with prod, and promotes,
retries and aborts. The sources are in `extensions/kargo`: `ui/` is an Argo CD UI extension, `bridge/` is
`kargo-bridge`, the backend behind Argo CD's proxy extension `kargo`. It also shows how an app is doing.

| Where | What |
|---|---|
| Application, tab `Pipeline` | versions, stages, the running promotion with its steps, errors, differences, history |
| Application, tab `Metrics & Logs` | [five views](#metrics-and-logs) of this app in this environment |
| Pod, ReplicaSet, Rollout, Deployment, StatefulSet, Job, CronJob and database, tab `Metrics & Logs` | metrics, logs and events of the pods of this resource |
| Application, header | one line about the promotion state; a click opens the pipeline |
| Sidebar, `Pipelines` | every app of the team, also one that was never promoted |
| Application `<team>-pipelines` | deploys nothing. Argo CD admits a request to a backend only for an Application the user may see, and this one exists from the first day (`charts/team/templates/pipelines.yaml`) |

Approval of prod stays on GitHub. Creating projects, stages or credentials, approving Freight by hand, verification
runs and logs stay in Kargo's own UI.

## Metrics and logs

| View | What |
|---|---|
| Overview | alerts of the team that fire or are pending, in all environments, each with its section of the [runbook](runbook.md), and the quota of the team in this environment |
| Metrics | requests, errors, duration and [cost](contracts.md#cost), and a line per pod for CPU, memory, restarts and network. A pod has the same colour in every chart. Of more than 10 pods those with the most CPU are drawn, and the page says how many are not |
| Logs, Events | the newest 200 lines. A `trace_id` leads to the [trace](contracts.md#traces) in Grafana. The search looks through the whole time range, in the text and in all fields, and does not tell capitals from small letters |
| Vulnerabilities | what is found in the images that run, by severity, and files in them that [look like a secret](contracts.md#vulnerabilities) |

Metrics, logs and events are for 1 hour to 7 days. A view asks when it is opened and on `Reload`, and polls nothing. Grafana has
everything else: queries of one's own, canary against stable.

## Who may do what

| | Sees | Promotes, retries, aborts, checks for new versions |
|---|---|---|
| Admin of the team | every pipeline of the team | yes |
| Viewer of the team | every pipeline of the team | no |
| Platform admin | every pipeline | yes |
| Someone else who may see an Application | the pipeline of that app, not its metrics and logs | no |

## Links and look of Argo CD

Both are in `components/argocd/values.yaml`.

| On | Links to |
|---|---|
| every page | how to get a new app, and the [documentation for teams](https://github.com/bnidp/docs) |
| Application, `Details` | the dashboard `Team` for this app and environment, its traces of the last hour, its settings in Git at the deployed commit, the [runbook](runbook.md), the documentation |
| resource with pods, `Summary` | logs and CPU of the same pods in Grafana, Explore, for the last hour |

A link only opens a page: what somebody sees in Grafana is decided there, by the token.

The look is a style sheet over that of Argo CD, which has no setting for a name or a logo. Text and its ground have a contrast of at least 4.5 where
the style sheet sets them. The colours of states, green for `Synced` for example, and of buttons that are switched off are those of Argo CD, and some have less.

`New App`, `Delete` and `Sync` are there for everybody, also where Argo CD then refuses. It has no setting that hides them, and its style sheet is the same for
all, so it cannot know who looks. ~~An extension that asks for the rights and hides them~~: it would have to reach into
pages that are not its own, and break with them.

## Security

1. **Argo CD** authenticates the user, and checks that the user may see the Application in
   `Argocd-Application-Name`, that this Application is in the project in `Argocd-Project-Name`, and that the user may
   call the extension. It then removes the cookie and sets user, groups and the token itself. Everybody
   may call the extension (`policy.default: role:pipelines`), which opens nothing without an Application.
2. **The bridge** accepts a request only with the token that Argo CD adds (made in the cluster by External Secrets,
   `components/argocd/kargo-bridge-token.yaml`) and only from the pods of `argocd-server` (network policy).
   The project is the one Argo CD verified. No path, query or body can name another.
3. **Membership** is what Kargo itself uses: the groups in the annotation `rbac.kargo.akuity.io/claims` of
   ServiceAccounts `team`, for admins, and `viewer`. Without a group of the first, or that of platform admins, every change is
   refused; without one of the second either, metrics and logs too. [Roles](contracts.md#roles).
4. **Kubernetes** sees the ServiceAccount `team` of that project, by impersonation. It cannot read Secrets, change
   Stages, Warehouses or policies, or reach another project. Kargo's webhook checks the promotion again.
   As itself the bridge can only read Warehouses. It needs that for `Check now`, a call to Kargo's API, which
   refreshes a Warehouse for everyone who may read it.

**Metrics and logs** are in the same extension and bridge, not in a service of their own: who asks, for which
Application, and who is in the team is the same question here, and it is answered in one place. The stores know no
users, so what the bridge asks decides what is seen:

- Team, environment and app come from the name of the Application, which Argo CD has checked and no team can choose
  (`charts/team` makes them). The caller must be in the team, or be a platform admin.
- The queries are fixed, in `bridge/observe.go`. The browser sends one of four time ranges, and can narrow the answer: to a
  resource, a level, a text. A request with anything else in it is refused, not cleaned.
- A resource (`bridge/resource.go`) is one of eight kinds, with a name that this app can have: `orders`, `orders-<hash>`, `orders-db`.
  The names of its pods come from that name, not from the browser. Then the store is asked for the label `platform.bnidp.io/app` of these pods,
  which `charts/app` sets: with a pod of another app among them the request is refused, for example for `shop-api-migrate` in `shop`.
- A text has one line of at most 200 characters. It becomes a quoted pattern of LogsQL in which every character stands for itself, so quotes, `|`,
  `or` and `field:` in it are only text.
- The filter of the namespace is in every selector, and a second time as `extra_label` and `extra_stream_filters`,
  which the stores put on every part of a query.
- A team has 4 queries at a time, the number of `components/vmauth`; more wait for 10 seconds.
- The answer has at most 200 lines, each cut at 2000 characters, and the page shows them as text.
- The alerts are those of the team in all its environments, by `extra_label=team=<team>`.
- Every look is logged with the person, and the kind and name of the resource, but not the text that was searched for. An event has no label of the app, so the events of an app whose name
  continues that of another one (`shop`, `shop-api`) show in both; they are of the same team.

`mise run check:separation` tries to get around all this, in CI as well ([Monitoring](contracts.md#monitoring)).

**Changes from another site.** Argo CD's cookie is `SameSite=Lax`. That does not protect against the teams' apps:
they are on the same site, `lab.localhost`. Argo CD's check of the content type covers `/api/` only, not extensions.
What protects is that the required headers and `application/json` need a CORS preflight, which nothing answers,
and that the bridge demands `POST` and `Sec-Fetch-Site: same-origin`, a header that no page can set.

**Who did it.** Kargo's `create-actor` can only name the ServiceAccount. The bridge adds the person as
`platform.bnidp.io/requested-by` and `platform.bnidp.io/aborted-by` on the Promotion, and logs every change.
The UI shows `requested-by` only when `create-actor` says that the bridge made the Promotion. One made
with a kubeconfig shows as `administrator (kubectl)`: the user in it, `kubernetes-admin`, is no person. A member with
Kargo's API could still edit that annotation afterwards; the log of the bridge is the independent record.
The name is the claim `email`, so each person has the address `<name>@idm.lab.localhost`, which is no mailbox.

**The weakest point** is `argocd-server`: whoever controls it, or reads its token, can be any user of any team here.
The damage ends at what a team may do in Kargo, and prod still needs the approval on GitHub.

**What the browser gets.** Errors have a short text and a reference; the reason is in the log of the bridge under that
reference. Text from Kargo, logs and scans is never HTML, and links lead only to `https://github.com`, `https://ghcr.io` and our Grafana: there only
from a `trace_id` of 32 hexadecimal digits. The ID of a
vulnerability is a link only if it has the form of a CVE (to `https://nvd.nist.gov`) or a GHSA (to `https://github.com`).

## Release

A merge to `main` that changes `extensions/kargo` builds one image with the bridge and the UI for both architectures,
scans and signs it, and pushes it as `ghcr.io/bnidp/platform:kargo-bridge-<commit>`: that package is public
already. `platform:pin-image` writes its digest into the artifact for Flux, so no digest is in git. The tag `latest`
stays with the artifact. Argo CD's server mounts the UI from the image (an image volume; proven on Kubernetes 1.37 with containerd 2.3).

## Upgrades

| Change | Breaks | Shows as |
|---|---|---|
| Argo CD changes `extensionsAPI`, its CSS classes or React | the tabs, the header item or the page. Argo CD itself keeps working: errors stay in the extension | nothing, or "This view failed" |
| Argo CD changes the classes of its pages | colours and logo of `configs.styles` | a page that looks like Argo CD again, in part |
| Argo CD changes the proxy extension, which is alpha | every request | "Argo CD did not allow this" or "does not know the Kargo extension" |
| Kargo changes the CRDs `v1alpha1`, the names of its steps or `/v1beta1/.../refresh` | data, pull requests or `Check now` | missing parts, or "Kargo did not answer as expected" |

A renamed metric or log field empties a chart or the list: the names are those of `docs/contracts.md`, Monitoring.

Raise the version of `github.com/akuity/kargo/api` in `bridge/go.mod` together with Kargo. Kargo has no tags for that
module, so it is the commit of the release: `go get github.com/akuity/kargo/api@<commit>`.

## Work on it

```sh
cd extensions/kargo && mise install
cd bridge && go test ./...
cd ../ui && npm ci && npm run check && npm run build && npm test   # needs Google Chrome
```
