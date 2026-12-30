# Requests through Jira

A ticket in Jira Cloud makes a team, its people and its apps, and every later change is a comment on a ticket. An
installation without Jira changes the same files by pull requests ([onboarding.md](onboarding.md)).

## How a request goes

1. `jira-service` in the cluster asks Jira every 20 seconds what changed. A laptop has no address for a webhook.
2. It checks the ticket with the rules of `extensions/jira/request`, and shows on the ticket what would change. A
   mistake is named there; correct the field, and the ticket is read again.
3. A member of the platform team writes `/approve`. An admin of a team needs nobody for a new app from a template, or
   to remove an app that has a repository of its own. A viewer needs an approval for everything but the own sign-in.
4. The service signs the request and starts the workflow `catalog.yaml`. That checks signature and request again,
   opens the pull request, runs CI, merges it and starts the release.
5. Flux and Crossplane do the rest. The service sees it in the cluster, puts the links on the ticket and closes it.
   Every new person with a Jira account gets a ticket of their own with the link for the first sign-in.

## What can be asked for

**Create** in Jira, choose the project and one of the types below. The form asks for what the request needs and gives an
example for each field; the summary is only for people. If the small dialog misses an optional field, open the whole form
with the icon at its top right.

| Ticket | Command, a comment of its own | Approval |
|---|---|---|
| Platform: new team | | platform team |
| Platform: add app | `/add-app <name> <template>` | none for an admin of the team, up to 20 apps |
| | `/add-app <name> existing`, `/add-app <name> <repository>/<folder>` | platform team |
| Platform: remove app | `/remove-app <name>` | none for an admin of the team, unless the repository is shared |
| Platform: add person | `/add-person <name>, <Display Name>, <admin or viewer>, <GitHub login or ->, @mention` | platform team |
| Platform: change role | `/set-role <name> <admin or viewer>` | platform team |
| Platform: remove person | `/remove-person <name>` | platform team |
| Platform: remove team | `/remove-team`, after its apps are gone | platform team |
| | `/reset-login`: a new link for one's own sign-in | none |
| | `/retry`, `/help` | |
| | `/approve`, `/reject <reason>` | |

The commands work on any ticket of the team, also a closed one, one request at a time. What the
two roles may do: [contracts.md](contracts.md#roles). A team keeps at least one admin. Any other comment is ignored,
and one that begins with `/` is answered with the list. The status only says what the service knows: nobody else can
change it, so moving a ticket approves nothing.

## The link for a sign-in

A password is never in Jira. The link opens Kanidm, where the person adds a passkey, or a password with a
code from an authenticator app (TOTP): Kanidm accepts no password alone. It works once
and for an hour. The service takes it off the ticket when it was used or its time is over, by editing the comment: Jira
keeps the text of a **deleted** comment in the history of the ticket. A comment that is edited sends no mail, and the
link is only ever edited in, so no mail has it.

Jira cannot show a comment to one person, only to a group or a role. So the link is on a ticket of its own with the
issue security level `Only this person`. Who can see it:

- its assignee, and the account of the service with everybody who has its token;
- an administrator of Jira who lets themselves in, by changing the security level or taking over an account. That is
  in Jira's audit log. Being administrator alone does not show it.

A ticket without the level never gets a link. Jira **Free** has no security levels: there `jira:setup` fails, and the
way is a pull request to `catalog/teams` and `mise run idm:reset-password`.

## Set it up

Needs Jira Cloud Standard or more, and an administrator of the site.

1. **An account for the service**, not your own: whoever approves must be somebody else than who writes the answers.
   Best is a [service account](https://support.atlassian.com/user-management/docs/manage-api-tokens-for-service-accounts/)
   (five are free) with access to Jira and an API token with the scopes `read:jira-work`, `write:jira-work` and
   `read:jira-user`. A token lasts a year at most.
2. **A group of those who approve.** Apps in it do not count, only people. More than one, or nobody can approve what
   the only one asks for.
3. **The files**, in `~/.config/bnidp-lab/jira`, mode 600: `email` and `api-token` of that account, and `settings.json`:

   ```json
   {
     "site": "https://example.atlassian.net",
     "api": "https://api.atlassian.com/ex/jira/<cloud id>",
     "project": "IDP",
     "approverGroup": "platform-team"
   }
   ```

   A token with scopes works only at `api.atlassian.com`; the ID is in `https://example.atlassian.net/_edge/tenant_info`.
   For a token without scopes `api` is the same as `site`.
4. **The project**: `mise run jira:setup <directory with email and api-token of an administrator> plan`, then the same
   with `apply`. It needs the right *Administer Jira* and an unscoped token, which you can revoke afterwards. It makes
   the project, six fields, eight issue types, a screen for each, a workflow and the schemes for rights, security,
   fields and mails, all named after the project or `Platform`. It can run again at any time: it adds what a new
   version of the platform needs, like a type of ticket, and corrects the texts of the forms. It changes nothing else on
   the site. If somebody has changed the rights of the project, it changes them back: Jira itself lets its own
   apps in when the project is new, and the setup removes them. So let `plan` run now and then.
5. **The key** that signs: `gh variable set JIRA_PUBLIC_KEY --repo bnidp/platform --body "$(mise run jira:key)"`. The
   private half stays in the directory. Without the variable the workflow refuses everything.
6. In `clusters/lab/components/jira-service.yaml` choose `OWN_REQUESTS`: `refused`, unless you are alone.
7. `mise run lab:up`. It copies the files into the cluster; run it again after changing one of them.

Then give the people who are in the catalog already their `jira:`, by a pull request. Until then they count as
strangers. The account ID is the end of the address of their profile in Jira.

## Run it

| | |
|---|---|
| Is it at work? | `kubectl --context kind-bnidp -n jira-service-system logs deployment/jira-service`: one line per problem, with the key of the ticket and never its text |
| Metrics | port `metrics`: `jira_service_last_poll_timestamp_seconds` stands still when Jira does not answer, `jira_service_errors_total`, `jira_service_requests_total{action,outcome}`, `jira_service_http_requests_total{api,status}` |
| It was down | nothing is lost: what changed in the last 30 days is looked at again. The state of a ticket is on the ticket, signed, in the property `bnidp-platform` |
| A ticket says that somebody changed what the platform keeps on it | the signature does not match: somebody who may edit the ticket wrote the property, or the key was replaced. Open a new one |
| A token or the key was stolen | revoke it in Atlassian, or delete `signing-key` and do step 5 again; then `lab:up`. Open tickets are rejected, because their state has the old signature: open them again |
| Turn it off | empty its role first, or Kanidm refuses to delete the account: `kubectl --context kind-bnidp -n kanidm-system patch kanidmgroup service-desk --type merge --patch '{"spec":{"members":["platform"]}}'`. Move `settings.json` away, and `kubectl --context kind-bnidp -n flux-system delete resourcesetinputprovider jira-service`. The project in Jira stays |

It needs about 20 MiB, and three requests a minute while nothing happens. When Jira answers 429 it waits as long as
Jira says. Orders of many teams run at the same time; before a merge the workflow compares with `main` once more.
What can go wrong with stolen tokens and hostile text: [contracts.md](contracts.md#jira).
