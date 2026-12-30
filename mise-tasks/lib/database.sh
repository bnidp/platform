# shellcheck shell=bash
# shellcheck disable=SC2034 # the tasks use what parse_database sets
# What the tasks for databases and backups share.

# parse_database <namespace>/<app> <time>: sets namespace, database and target.
parse_database() {
  [[ $# -eq 2 && "$1" =~ ^([a-z][a-z0-9-]*-(prod|staging)/[a-z][a-z0-9-]*|grafana-system/grafana)$ ]] ||
    die "want <team>-prod/<app>, <team>-staging/<app> or grafana-system/grafana, and a time"
  [[ "$2" =~ ^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] ||
    die "'$2' is not a time in UTC like 2026-12-30T14:05:00Z"
  [[ ! "$2" > "$(date -u +%Y-%m-%dT%H:%M:%SZ)" ]] || die "$2 is in the future"
  namespace="${1%/*}" database="${1#*/}-db" target="$2"
}

# archive_for <namespace> <database> <time>: the number of the archive that has this time; fails when none has.
archive_for() {
  kc --namespace backup-system exec deployment/keeper -- /venv/bin/python3 /keeper/keeper.py source "$@"
}

# exists <namespace> <database>
exists() {
  [[ -n "$(kc --namespace "$1" get clusters.postgresql.cnpg.io "$2" --ignore-not-found --output name)" ]]
}

# archive_changes <namespace> <database>: wait until all changes up to now are in the backup storage.
archive_changes() {
  local primary file
  primary="$(kc --namespace "$1" get clusters.postgresql.cnpg.io "$2" --output jsonpath='{.status.currentPrimary}')"
  [[ -n "${primary}" ]] || return 1
  # A message makes sure that there is a change to archive: an unused segment is not switched.
  file="$(query "$1" "${primary}" "select pg_walfile_name(pg_logical_emit_message(true, 'backup', 'now'))")" || return 1
  query "$1" "${primary}" "select pg_switch_wal()" >/dev/null || return 1
  for _ in {1..60}; do
    # Names of WAL files sort by time within a timeline, and a database never goes back to an older one.
    [[ "$(query "$1" "${primary}" "select coalesce(last_archived_wal >= '${file}', false) from pg_stat_archiver")" == t ]] && return
    sleep 1
  done
  return 1
}

query() {
  kc --namespace "$1" exec "$2" --container postgres -- psql --quiet --no-align --tuples-only --command "$3"
}

# wait_healthy <namespace> <database>
wait_healthy() {
  local phase
  for _ in {1..120}; do
    phase="$(kc --namespace "$1" get clusters.postgresql.cnpg.io "$2" --ignore-not-found --output jsonpath='{.status.phase}')"
    case "${phase}" in
      "Cluster in healthy state") return ;;
      *unrecoverable*) die "$1/$2 could not be restored. Often the time is after the last change in its archive: choose an earlier one. kubectl --context ${CONTEXT} -n $1 logs $2-1 --all-containers" ;;
    esac
    sleep 5
  done
  die "$1/$2 is not healthy after 10 minutes: ${phase:-nothing made it}"
}
