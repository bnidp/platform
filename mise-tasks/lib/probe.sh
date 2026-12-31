# shellcheck shell=bash
# For checks that need parts of the platform which are not those of the lab: containers in a network of their own, with
# the names that the parts have in the cluster. So they run with their real configuration, and without a cluster.

PROBE="bnidp-probe-$$"
PROBE_DIR=""

# probe_begin: a network and a directory, both gone at the end of the script.
probe_begin() {
  PROBE_DIR="$(mktemp -d)"
  trap probe_end EXIT
  docker network create "${PROBE}" >/dev/null
  mkdir "${PROBE_DIR}/stage"
  "${ROOT}/mise-tasks/platform/pack" "${PROBE_DIR}/stage" >/dev/null
  # Containers read it as another user.
  chmod -R a+rX "${PROBE_DIR}"
}

probe_end() {
  local containers volumes
  containers="$(docker ps --all --quiet --filter "label=${PROBE}")"
  # shellcheck disable=SC2086 # one ID per word
  [[ -z "${containers}" ]] || docker rm --force ${containers} >/dev/null
  docker network rm "${PROBE}" >/dev/null || true
  volumes="$(docker volume ls --quiet --filter "name=^${PROBE}-")"
  # shellcheck disable=SC2086 # one name per word
  [[ -z "${volumes}" ]] || docker volume rm ${volumes} >/dev/null
  rm -rf "${PROBE_DIR:?}"
}

# probe_start <host name> <argument of docker run>...
probe_start() {
  local name="$1"
  shift
  docker run --detach --label "${PROBE}" --name "${PROBE}-${name%%.*}" --network "${PROBE}" --network-alias "${name}" "$@" >/dev/null
}

# probe_url <host name> <port>: how this machine reaches it. Docker takes a port that is free.
probe_url() {
  echo "http://$(docker port "${PROBE}-${1%%.*}" "$2" | head -1)"
}

# wait_until <what for> <command>...
wait_until() {
  local what="$1"
  shift
  for _ in {1..120}; do
    if "$@" >/dev/null 2>&1; then
      return
    fi
    sleep 0.5
  done
  docker ps --all --filter "label=${PROBE}" --format '{{.Names}} {{.Status}}' >&2
  die "waited a minute for ${what}"
}

# forward <namespace> <service> <port>: sets FORWARDED to a URL on this machine. kubectl takes a free port and tells
# which, so what answers there is this service and nobody else's.
forward() {
  local log pid
  log="$(mktemp)"
  # Not kc: the process to end is kubectl itself, not a shell around it.
  kubectl --context "${CONTEXT}" --namespace "$1" port-forward --address 127.0.0.1 "service/$2" ":$3" >"${log}" 2>&1 &
  pid=$!
  # shellcheck disable=SC2064 # the values of now
  trap "kill ${pid}; rm -f '${log}'" EXIT
  for _ in {1..60}; do
    FORWARDED="$(sed -n 's|^Forwarding from \(127.0.0.1:[0-9]*\) .*|http://\1|p' "${log}")"
    [[ -z "${FORWARDED}" ]] || return 0
    sleep 0.5
  done
  die "no way to $1/$2: $(cat "${log}")"
}
