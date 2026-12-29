# Kargo inside Argo CD

A team works in one UI. Argo CD shows the pipeline of an app, compares staging with prod, and promotes,
retries and aborts. The sources are in `extensions/kargo`: `ui/` is an Argo CD UI extension, `bridge/` is
`kargo-bridge`, the backend behind Argo CD's proxy extension `kargo`.

| Where | What |
|---|---|
| Application, tab `Pipeline` | versions, stages, the running promotion with its steps, errors, differences, history |
| Application, header | one line about the promotion state; a click opens the pipeline |
| Sidebar, `Pipelines` | every app of the team, also one that was never promoted |
| Application `<team>-pipelines` | deploys nothing. Argo CD admits a request to a backend only for an Application the user may see, and this one exists from the first day (`charts/team/templates/pipelines.yaml`) |

Approval of prod stays on GitHub. Creating projects, stages or credentials, approving Freight by hand, verification
runs and logs stay in Kargo's own UI.

## Who may do what

| | Sees | Promotes, retries, aborts, checks for new versions |
|---|---|---|
| Member of the team | every pipeline of the team | yes |
| Platform admin | every pipeline | yes |
| Someone else who may see an Application | the pipeline of that app | no |

## Security

1. **Argo CD** authenticates the user, and checks that the user may see the Application in
   `Argocd-Application-Name`, that this Application is in the project in `Argocd-Project-Name`, and that the user may
   call the extension. It then removes the cookie and sets user, groups and the token itself. Everybody
   may call the extension (`policy.default: role:pipelines`), which opens nothing without an Application.
2. **The bridge** accepts a request only with the token that Argo CD adds (made in the cluster by External Secrets,
   `components/argocd/kargo-bridge-token.yaml`) and only from the pods of `argocd-server` (network policy).
   The project is the one Argo CD verified. No path, query or body can name another.
3. **Membership** is what Kargo itself uses: the groups in the annotation `rbac.kargo.akuity.io/claims` of
   ServiceAccount `team`. Without one of them, or the admin group, every change is refused.
4. **Kubernetes** sees the ServiceAccount `team` of that project, by impersonation. It cannot read Secrets, change
   Stages, Warehouses or policies, or reach another project. Kargo's webhook checks the promotion again.
   As itself the bridge can only read Warehouses. It needs that for `Check now`, a call to Kargo's API, which
   refreshes a Warehouse for everyone who may read it.

**Changes from another site.** Argo CD's cookie is `SameSite=Lax`. That does not protect against the teams' apps:
they are on the same site, `lab.localhost`. Argo CD's check of the content type covers `/api/` only, not extensions.
What protects is that the required headers and `application/json` need a CORS preflight, which nothing answers,
and that the bridge demands `POST` and `Sec-Fetch-Site: same-origin`, a header that no page can set.

**Who did it.** Kargo's `create-actor` can only name the ServiceAccount. The bridge adds the person as
`platform.bnidp.io/requested-by` and `platform.bnidp.io/aborted-by` on the Promotion, and logs every change.
The UI shows `requested-by` only when `create-actor` says that the bridge made the Promotion. A member with
Kargo's API could still edit that annotation afterwards; the log of the bridge is the independent record.
The name is the claim `email`, so each person has the address `<name>@idm.lab.localhost`, which is no mailbox.

**The weakest point** is `argocd-server`: whoever controls it, or reads its token, can be any user of any team here.
The damage ends at what a team may do in Kargo, and prod still needs the approval on GitHub.

**What the browser gets.** Errors have a short text and a reference; the reason is in the log of the bridge under that
reference. Text from Kargo is never HTML, and links lead only to `https://github.com` and `https://ghcr.io`.

## Release

A merge to `main` that changes `extensions/kargo` builds one image with the bridge and the UI for both architectures,
scans and signs it, and pushes it as `ghcr.io/bnidp/platform:kargo-bridge-<commit>`: that package is public
already. `platform:pin-bridge` writes its digest into the artifact for Flux, so no digest is in git. The tag `latest`
stays with the artifact. Argo CD's server mounts the UI from the image (an image volume; proven on Kubernetes 1.37 with containerd 2.3).

## Upgrades

| Change | Breaks | Shows as |
|---|---|---|
| Argo CD changes `extensionsAPI`, its CSS classes or React | the tab, the header item or the page. Argo CD itself keeps working: errors stay in the extension | nothing, or "The Kargo view failed" |
| Argo CD changes the proxy extension, which is alpha | every request | "Argo CD did not allow this" or "does not know the Kargo extension" |
| Kargo changes the CRDs `v1alpha1`, the names of its steps or `/v1beta1/.../refresh` | data, pull requests or `Check now` | missing parts, or "Kargo did not answer as expected" |

Raise the version of `github.com/akuity/kargo/api` in `bridge/go.mod` together with Kargo. Kargo has no tags for that
module, so it is the commit of the release: `go get github.com/akuity/kargo/api@<commit>`.

## Work on it

```sh
cd extensions/kargo && mise install
cd bridge && go test ./...
cd ../ui && npm ci && npm run check && npm run build && npm test   # needs Google Chrome
```
