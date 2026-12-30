# Onboarding

## A new team, or a new app

With Jira: open a ticket in its project, for example `Platform: new team`, and follow it there ([jira.md](jira.md)).

Without Jira, the forms on GitHub do the same for a new team and a new app. Where Jira is set up, an issue made with
them is closed and points there:

1. Anyone opens an issue in this repository with the form
   [New team](https://github.com/bnidp/platform/issues/new?template=new-team.yaml) or
   [New app](https://github.com/bnidp/platform/issues/new?template=new-app.yaml). Issues are public: no
   e-mail addresses, nothing secret.
2. A workflow checks every field and opens a pull request that changes one file in `catalog/teams/`. A
   mistake is answered on the issue; open a new one, editing starts nothing.
3. The platform team reviews and merges it. That is the only approval.
4. Flux and Crossplane create the rest, and the issue gets the links: namespaces, quota, Argo CD and Kargo
   projects, sign-in group, GitHub team, repository from the template, access, code owners.

Someone who is not yet in the GitHub organization gets an invitation by mail and has to accept it.

## Templates

They behave the same and have the same tasks; none needs names filled in.

| Template | Language and framework | CPU, memory it requests |
|---|---|---|
| [`dotnet-app-template`](https://github.com/bnidp/dotnet-app-template) | C# on .NET 10, ASP.NET Core minimal APIs | 50m, 128Mi |
| [`go-app-template`](https://github.com/bnidp/go-app-template) | Go, standard library | 25m, 64Mi |
| [`java-app-template`](https://github.com/bnidp/java-app-template) | Java 25, Spring Boot, virtual threads | 100m, 256Mi |
| [`node-app-template`](https://github.com/bnidp/node-app-template) | TypeScript, Fastify | 50m, 192Mi |
| [`python-app-template`](https://github.com/bnidp/python-app-template) | Python 3.15, FastAPI | 50m, 128Mi |
| [`rust-app-template`](https://github.com/bnidp/rust-app-template) | Rust, axum | 25m, 64Mi |

Take the language the team knows. [What each of them costs](template-benchmark.md) matters less than that.

## What still needs a person

| Step | Who | Why |
|---|---|---|
| Without Jira: first password of a person: `mise run idm:reset-password <name>`, handed over in private | platform team | Kanidm can mail a link, but the lab has no mail server and mail addresses must not be in this public repository. It cannot take GitHub as identity provider: it demands token introspection (RFC 7662), which GitHub does not have |
| A secret of an app: `mise run secret:set <team>-<env> <app> <property>`, the value on standard input | platform team | A team can read its secrets, through its apps only, and write none |
| After the first release of an app, make its package public: Package settings, Change visibility | organization owner | GitHub has no API for it. Until then the cluster cannot pull the image |

## The first change

Clone the repository, push a branch, open a pull request, label it `preview`: the preview is
`https://<app>-pr-<n>.lab.localhost` (label `preview-<app>` where apps share a repository). After merging, release-please opens a release pull request; merging
that deploys to staging. Promote to prod in Kargo, then a member of the team approves the pull request in
`gitops`. Commits follow [Conventional Commits](https://www.conventionalcommits.org/): only `feat` and `fix`
make a release.

## A database, another app, the internet

An app reaches nothing but the cluster's DNS until its `deploy/values.yaml` says so. Nobody at the platform
has to approve it; it is reviewed with the code.

```yaml
database: {postgres: {}}          # DATABASE_URL_FILE; migrations run in a hook with `when: before`
calls: [payments/payments-api]    # PAYMENTS_API_URL; payments-api must list this app under calledBy
internet: [api.github.com]        # port 443
```

What each of them means, in a canary and in a preview too: [contracts.md](contracts.md#database). A
database in prod is [backed up](backup.md); staging too with `database: {postgres: {backup: true}}`.

## What an existing app must bring

The platform does not touch the code of a repository that exists. It has to be public and in the
organization, and its name is the name of the app. Before the request, it needs

- a `Containerfile` at the root that builds for amd64 and arm64 and runs as a non-root user with a read-only
  root filesystem,
- the endpoints and ports of [contracts.md](contracts.md#app-repository): `/healthz`, `/readyz`, and
  `http_requests_total` on port `metrics`. Without that metric every canary is aborted,
- the [behaviour](contracts.md#behaviour) that `charts/app/conformance.sh` checks,
- `deploy/values.yaml` and `values-{preview,staging,prod}.yaml`; [charts/app](../charts/app/README.md)
  lists what they can set and `charts/app/check-values.sh <app> deploy` checks them,
- the workflows `preview`, `release` and `release-please` of
  one of the templates, pinned as they are there: images that another
  workflow signed are refused in staging and prod,
- tags `v<major>.<minor>.<patch>` on `main`.

An app in a folder of a repository that apps share brings the same in its folder, whose name is the name of the
app; its tags are `<app>-v<major>.<minor>.<patch>` and its preview label is `preview-<app>`. Answer `Folder of an
existing repository` and give repository and folder, `demo-apps/apps/orders`. The workflows and the configuration of
release-please in `bnidp/demo-apps` are the example. Read first
[what the other teams in it can do](contracts.md#shared-repositories), and set the ruleset named there.

Recommended: squash merges only and `.github/CODEOWNERS` with `* @bnidp/<team>`. The platform sets neither here.
