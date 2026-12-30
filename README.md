# platform

A multi-tenant container platform on a laptop: kind with Cilium (no kube-proxy), Flux for the
platform, Argo CD with its UI for teams, Kargo for promotion, Argo Rollouts for canaries, Kanidm for
sign-in, OpenBao for secrets, Crossplane for GitHub, VictoriaMetrics, VictoriaLogs and Grafana to
see what happens, CloudNativePG for databases and Kyverno as the fence. Everything is Helm and YAML; no
Terraform.

| Path | What |
|---|---|
| `catalog/teams/` | one file per team: members, quota, apps. The only thing onboarding changes |
| `charts/team` | what a team gets: namespaces, quotas, network policy, Argo CD and Kargo projects, groups |
| `charts/github` | what a team gets on GitHub: team, repositories, access. Crossplane applies it |
| `charts/app` | the golden path for an app |
| `components/` | the platform's own parts, one directory each |
| `extensions/kargo` | Kargo's pipelines and promotions, and the metrics and logs of an app, inside Argo CD's UI |
| `extensions/jira` | the service that turns tickets of Jira into changes of the catalog |
| `policies/` | what admission refuses in team namespaces |
| `clusters/lab/` | the cluster, the order the components are deployed in, and [every version](clusters/lab/versions.yaml) |
| `docs/contracts.md` | names and interfaces; read this first |
| `docs/production-readiness.md` | the 40 items of LearnKube's [production checklist](https://learnkube.com/production-best-practices): what is met, what proves it, what is missing |
| `docs/backup.md` | what is backed up, and the commands to restore it |
| `docs/runbook.md` | what to do when something does not work, alert by alert |
| `docs/onboarding.md` | how a new team or app gets on the platform |
| `docs/jira.md` | requests through Jira: how they go, how to set up your own, its security |
| `docs/kargo-ui.md` | what teams can see and do inside Argo CD, and its security |

## Run it

Needs Docker with 12 GiB, [mise](https://mise.jdx.dev) and a lab CA in `~/.config/bnidp-lab/ca`.

```sh
mise trust && mise install
mise run lab:up              # create or update the cluster
mise run lab:status
mise run versions            # what runs next to what git wants
mise run lab:down            # back up and delete it; lab:up brings the data back
mise run idm:reset-password  # passwords for the people in the catalog
```

With Jira, `mise run jira:setup` and `mise run jira:key` come first: [docs/jira.md](docs/jira.md).

It also needs the private key of the GitHub App in `~/.config/bnidp-lab/github-app/private-key.pem`.

Then open https://argocd.lab.localhost, https://kargo.lab.localhost and https://grafana.lab.localhost.

## Related repositories

[`.github`](https://github.com/bnidp/.github) reusable CI,
[`gitops`](https://github.com/bnidp/gitops) what runs where,
`{dotnet,go,java,node,python,rust}-app-template` start an app here
([which one](docs/onboarding.md#templates)).
