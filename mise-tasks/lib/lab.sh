# shellcheck shell=bash
# shellcheck disable=SC2034 # the scripts that source this file use the variables
# Shared by the tasks. Not executable, so mise does not list it.

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CLUSTER=bnidp
CONTEXT="kind-${CLUSTER}"
CONFIG_DIR="${HOME}/.config/bnidp"
# settings.json, email and api-token of the account that the Jira service uses (docs/jira.md).
JIRA_DIR="${HOME}/.config/bnidp-lab/jira"

die() {
  echo "ERROR: $*" >&2
  exit 1
}

kc() {
  kubectl --context "${CONTEXT}" "$@"
}
