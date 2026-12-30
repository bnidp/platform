# Backup and restore

| What | How | How often | Kept |
|---|---|---|---|
| Databases of prod, and of staging where a team sets `backup: true` | Barman Cloud plugin of CloudNativePG: base backup and every change since (WAL) | changes: at the latest every 5 minutes. Base: daily from 01:00 UTC, and at once for a new database | every point of the last 14 days |
| The database of Grafana: who is signed in, and what is saved there | the same | the same | the same |
| OpenBao | copy of its volume while it is stopped: its PebbleDB storage has no online backup | daily from 01:00 UTC, about 10 seconds without OpenBao | 14 days, at least 7 copies |
| Kanidm: people, passwords, groups | like OpenBao, about 10 seconds without sign-in | like OpenBao | like OpenBao |

`mise run lab:down` backs all of it up once more and does not delete the cluster when that fails. If the cluster is
lost without it, the last 5 minutes of a database and the last day of OpenBao and Kanidm are gone.

## What comes back by itself

`lab:down`, then `lab:up`: nothing else to do. Secrets, passwords and databases are those of the last backup.

- **OpenBao and Kanidm** look into the storage before they start with an empty volume. They do not start when the
  storage has a copy that they cannot read.
- **A database** that is made while the storage has an archive of its name starts from the end of the last one.
  Admission sees to that (`policies/databases.yaml`), so git says nothing about it.

- **Grafana** starts again and again until its database is there, about a minute. What it encrypts there it encrypts with a key
  that the keeper derives from `encryption.key` (`data-key` in Secret `backup-storage`), so the database of before can be read. Even
  who was signed in still is.

An empty database never replaces one with data unnoticed:

- Every database gets an archive of its own, `<namespace>/<app>-db/<number>/`; an older one is only read. Barman
  refuses to write into an archive that is not empty.
- Admission refuses a database until the keeper (`components/backup`) has looked at its archives. That takes less
  than a minute; Argo CD tries again.
- When the last archive has no complete base backup, the database is **not** made: going back further would lose
  data without a word. `mise run lab:status` says so, and a person chooses a time with `db:restore`.
- The keeper prepares an archive for every app in staging and prod, whether it has a database or not. When the app leaves the
  catalog, it removes that `ObjectStore` only if there is no database and no backup of that name; everything else stays.

## Restore a database to a point in time

Times are in UTC. Both commands first archive what the running database has changed until now, and change nothing
when there is no backup for that time.

```sh
# next to the running one: look, compare, copy rows back. It needs room in the team's quota.
mise run db:copy notes-prod/notes-api 2026-12-30T14:05:00Z

# in place: the app is down for about a minute, then runs with the data of that time
mise run db:restore notes-prod/notes-api 2026-12-30T14:05:00Z
```

The database of Grafana is `grafana-system/grafana`. In place, nobody can look at dashboards for a few minutes.

`db:copy` prints how to look into the copy and how to delete it. `db:restore` prints the time that undoes it.

## See that it works

`mise run lab:status` lists the last backup of everything and each `PROBLEM`: a database that does not archive, a
backup older than 26 hours, storage that does not answer, a keeper that has stopped. VictoriaMetrics has the same as
`backup_problem`, `backup_last_success_timestamp_seconds` and `backup_checked_timestamp_seconds`. Two
[alerts](runbook.md#backupproblem) watch them.

`mise run backup:now` backs up everything at once.

## Start empty on purpose

Delete the database, then its archives; this cannot be undone. For OpenBao the last two arguments are
`openbao-system snapshots`, and its volume has to go too.

```sh
kubectl --context kind-bnidp -n notes-prod delete clusters.postgresql.cnpg.io notes-api-db --cascade=foreground
kubectl --context kind-bnidp -n backup-system exec deployment/keeper -- \
  /venv/bin/python3 /keeper/keeper.py forget notes-prod notes-api-db
```

## The storage

[SeaweedFS](https://github.com/seaweedfs/seaweedfs) (Apache-2.0) in the container `bnidp-backup` next to kind, started
by `lab:up` and left alone by `lab:down`. MinIO and Garage are AGPL; the Versity gateway is Apache-2.0 too, but does not
encrypt.

| Path | What |
|---|---|
| `~/.local/share/bnidp/backup` | the backups |
| `~/.config/bnidp/backup/encryption.key` | **without it nobody can read them.** The key of each bucket is derived from it |
| `~/.config/bnidp/openbao-unseal.key` | without it a restored OpenBao stays sealed |

- **In transit** TLS with a certificate of the lab CA. **At rest** AES-256 with a key per bucket that the client sends
  with each request (SSE-C); the storage does not keep it. Names and sizes of objects are not encrypted.
- **Teams** have one bucket and one user per environment, and the storage enforces it. The network lets only the pods
  of databases there. OpenBao's and Kanidm's users cannot delete.
- **On a real platform** this is a cloud's object storage. Endpoint, region and credentials are in Secret
  `backup-system/storage`; the keeper makes buckets and users with the S3 and IAM API of AWS. What changes with it:
  Service `storage` and the two network policies that name it, and SSE-KMS instead of SSE-C.

## Not covered

- The storage is on the disk of the same machine. Copy the paths above elsewhere to survive its loss.
- The credentials in a database's namespace may delete that database's own archives, because Barman does the
  retention. Whoever takes over the database's pod can too. There is no object lock.
- A restored database has a new password: `db:restore` restarts the app, other clients have to be restarted.
- Kanidm is restored into the version that git names. Kanidm supports only the version of the copy, or an upgrade of it.
- Volumes of apps (`persistence`), previews, metrics, logs, events, and staging databases that did not ask.
- Kaniop's own backup objects are not used: its documentation calls them experimental and not to be relied on.
