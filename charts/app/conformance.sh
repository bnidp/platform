#!/usr/bin/env bash
# Builds an app's Containerfile, runs the image as the platform does and checks what docs/contracts.md
# demands of an app in any language. Needs docker, helm, yq, jq and curl; no cluster.
#
# Usage: conformance.sh <app directory> <method> <path> <JSON body>
#   The request is one of the app's own: it reads its body and answers 2xx, as often as it is sent.
#   Its body is sent in two halves too, so it has to be longer than one character.
#
# How the image runs comes from deploy/values.yaml, rendered with this chart for staging: variables, ports,
# memory limit, probes, hooks, database. Exit code 1: a check failed. 2: the test could not run.
#
# shellcheck disable=SC2329 # `check` calls the functions
# shellcheck disable=SC2016 # jq and the database's shell have variables of their own
set -euo pipefail
export LC_ALL=C

die() { echo "conformance: $*" >&2; exit 2; }
[[ $# -eq 4 ]] || die "usage: conformance.sh <app directory> <method> <path> <JSON body>"
for tool in docker helm yq jq curl; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done
root=$(cd "$1" && pwd)
method=$2 path=$3 body=$4
chart=$(cd "$(dirname "$0")" && pwd)
app=$(basename "$root")

# What the platform demands and a render does not say.
readonly USER_ID=65532 MAX_SAMPLES=5000
readonly LOAD_REQUESTS=20000 LOAD_CONNECTIONS=20 HUGE_BODY_MIB=16
# Read by a language runtime or a library, which have defaults of their own.
readonly RUNTIME_VARIABLES='^(GO|NODE_|UV_|JAVA_|JDK_|DOTNET_|PYTHON|RUST_|MALLOC_|OTEL_)'

run="conformance-$$"
work=$(mktemp -d "${TMPDIR:-/tmp}/conformance.XXXXXX")
# In every secret of the app, in a query and in no log.
secret="secret-$run-$RANDOM$RANDOM"

cleanup() {
  exec 3>&- 4>&-
  docker ps --all --quiet --filter "label=conformance=$run" | while read -r id; do
    docker rm --force --volumes "$id" >/dev/null
  done
  docker network rm "$run" >/dev/null 2>&1 || true
  docker image rm "$run" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

failures=0
pass() { echo "  ok    $*"; }
fail() { echo "  FAIL  $*"; failures=$((failures + 1)); }
note() { echo "        $*"; }
# check <what is demanded> <command...>
check() {
  local what=$1
  shift
  if "$@"; then pass "$what"; else fail "$what"; fi
}
equals() { [[ "$1" == "$2" ]] || { note "got '$1', expected '$2'"; return 1; }; }
holds() { jq --exit-status "$1" "$2" >/dev/null; }
# lacks <pattern> <file>
lacks() { ! grep --extended-regexp --max-count 3 -e "$1" "$2" | sed 's/^/        /' | cut -c1-200 | grep .; }
finish() {
  [[ $failures -eq 0 ]] || { echo "$app: $failures checks failed"; exit 1; }
  echo "$app conforms"
  exit 0
}
now_ms() { jq --null-input 'now * 1000 | floor'; }

### What the platform would run

files=(--values "$root/deploy/values.yaml")
[[ ! -f "$root/deploy/values-staging.yaml" ]] || files+=(--values "$root/deploy/values-staging.yaml")
helm template "$app" "$chart" --namespace conformance-staging "${files[@]}" \
  --set-literal platform.team=conformance --set-literal platform.env=staging --set-literal "platform.app=$app" \
  --set-literal platform.version=v0.0.0 --set-literal "platform.digest=sha256:$(printf '0%.0s' {1..64})" \
  --set-literal "platform.host=$app-staging.lab.localhost" |
  yq --output-format json --indent 0 | jq --slurp 'map(select(. != null))' >"$work/objects.json"
rendered() { jq --raw-output "$@" "$work/objects.json"; }

kind=$(rendered '.[] | select(.kind | IN("Rollout", "Deployment", "CronJob")) | .kind')
rendered '.[] | select(.kind | IN("Rollout", "Deployment", "CronJob")) | (.spec.jobTemplate.spec // .spec).template.spec' >"$work/pod.json"
jq '.containers[] | select(.name == "app")' "$work/pod.json" >"$work/app.json"
grace=$(jq '.terminationGracePeriodSeconds // 30' "$work/pod.json")
tmp_size=$(jq --raw-output '.volumes[] | select(.name == "tmp") | .emptyDir.sizeLimit' "$work/pod.json")

to_bytes() {
  case $1 in
    *Gi) echo $((${1%Gi} << 30)) ;;
    *Mi) echo $((${1%Mi} << 20)) ;;
    *Ki) echo $((${1%Ki} << 10)) ;;
    *[!0-9]* | '') die "'$1' is not in Ki, Mi or Gi" ;;
    *) echo "$1" ;;
  esac
}

# secret_value <variable>
secret_value() {
  if [[ $1 == DATABASE_URL ]]; then
    printf 'postgresql://app:%s@database:5432/app' "$secret"
  else
    printf '%s' "$secret"
  fi
}

# config_files <container JSON>: one line per file of a mounted ConfigMap: its path, and what it says as JSON.
config_files() {
  rendered --compact-output --slurpfile pod "$work/pod.json" --slurpfile container "$1" '. as $objects
    | $container[0].volumeMounts[] as $mount
    | $pod[0].volumes[] | select(.name == $mount.name and .configMap) | .configMap.name as $map
    | $objects[] | select(.kind == "ConfigMap" and .metadata.name == $map) | .data | to_entries[]
    | [$mount.mountPath + "/" + .key, .value]'
}

# environment <container JSON> <directory>: writes the value of every variable to a file of its name. A secret
# or a ConfigMap that the platform hands over as <NAME>_FILE becomes <NAME>: the test gives every variable in
# both ways.
environment() {
  local entry name value content
  mkdir -p "$2"
  config_files "$1" >"$work/config-files"
  # A file that no variable names would be missing in the test, without a word.
  [[ $(jq --slurpfile files <(jq --slurp . "$work/config-files") '[.env[]?.value] as $values
    | (.envFrom // []) + [.volumeMounts[] | . as $mount
      | select(.name != "tmp" and (.mountPath | test("^/run/(database$|secrets/)") | not))
      | select([$files[0][] | select(.[0] | startswith($mount.mountPath + "/"))] | (length > 0 and all(.[0] | IN($values[]))) | not)]
    | length' "$1") -eq 0 ]] ||
    die "envFrom, and mounts other than /tmp and ConfigMaps whose every file a <NAME>_FILE names, are not supported by this test yet"
  while read -r entry; do
    name=$(jq --raw-output .name <<<"$entry")
    # Not for the app: OTEL_RESOURCE_ATTRIBUTES refers to it. Nobody takes the spans here, and an app has to bear that.
    [[ $name != K8S_POD_UID ]] || continue
    case $(jq --raw-output 'if has("value") then "value" else .valueFrom | keys[0] end' <<<"$entry") in
      value)
        value=$(jq --raw-output .value <<<"$entry")
        if [[ $name == *_FILE && $value =~ ^/run/(database|secrets)/ ]]; then
          secret_value "${name%_FILE}" >"$2/${name%_FILE}"
        elif [[ $name == *_FILE ]] && content=$(jq --exit-status --join-output --arg path "$value" 'select(.[0] == $path)[1]' "$work/config-files"); then
          printf '%s' "$content" >"$2/${name%_FILE}"
        else
          printf '%s' "$value" >"$2/$name"
        fi
        ;;
      configMapKeyRef)
        rendered --join-output --argjson ref "$(jq .valueFrom.configMapKeyRef <<<"$entry")" \
          '.[] | select(.kind == "ConfigMap" and .metadata.name == $ref.name) | .data[$ref.key]' >"$2/$name"
        ;;
      *) die "variable $name: this kind of valueFrom is not supported by this test yet" ;;
    esac
  done < <(jq --compact-output '.env[]?' "$1")
  chmod -R a+rX "$2"
}

# launch <container JSON> <docker argument...>: starts it in the background as Kubernetes would, prints its ID.
launch() {
  local container=$1 limit
  shift
  limit=$(to_bytes "$(jq --raw-output '.resources.limits.memory // ""' "$container")")
  local command=()
  while IFS= read -r argument; do command+=("$argument"); done < <(jq --raw-output '.args[]?' "$container")
  local entrypoint
  entrypoint=$(jq --raw-output '.command // [] | length' "$container")
  [[ $entrypoint -eq 0 ]] || die "a command in deploy/values.yaml is not supported by this test: use the image's ENTRYPOINT and args"
  docker run --detach --label "conformance=$run" --network "$run" \
    --read-only --tmpfs "/tmp:size=$(to_bytes "$tmp_size"),mode=1777" \
    --cap-drop ALL --security-opt no-new-privileges \
    --memory "$limit" --memory-swap "$limit" \
    "$@" "$run" ${command[@]+"${command[@]}"}
}

exited() { [[ $(docker inspect --format '{{.State.Status}}' "$1") == exited ]]; }
exit_code() { docker inspect --format '{{.State.ExitCode}}' "$1"; }
# wait_exit <container> <seconds>
wait_exit() {
  local end=$(($(now_ms) + $2 * 1000))
  until exited "$1"; do
    [[ $(now_ms) -lt $end ]] || return 1
    sleep 0.1
  done
}

env_args=()
# read_env <directory> <name to leave out, or nothing>: sets env_args.
read_env() {
  local file
  env_args=()
  for file in "$1"/*; do
    [[ -f "$file" && $(basename "$file") != "$2" ]] || continue
    env_args+=(--env "$(basename "$file")=$(<"$file")")
  done
}
is_runtime_variable() { [[ $1 =~ $RUNTIME_VARIABLES ]]; }

### The image

echo "building the image of $app"
docker buildx build --quiet --load --file "$root/Containerfile" --tag "$run" "$root" >/dev/null
docker network create "$run" >/dev/null
docker image inspect "$run" --format '{{json .Config}}' >"$work/image.json"
exported=$(docker create --label "conformance=$run" "$run")
docker export "$exported" >"$work/rootfs.tar"
docker rm "$exported" >/dev/null
tar -tf "$work/rootfs.tar" >"$work/files"

echo "image: $(($(wc -c <"$work/rootfs.tar") / 1000000)) MB unpacked, $(($(gzip --stdout "$work/rootfs.tar" | wc -c) / 1000000)) MB compressed"
user=$(jq --raw-output '.User // ""' "$work/image.json")
check "runs as user $USER_ID, by number" equals "${user%%:*}" "$USER_ID"
check "the entry point is a program, not a shell or a package manager" \
  holds '(.Entrypoint // .Cmd)[0] | test("(^|/)(sh|bash|dash|ash|npm|npx|yarn|pnpm)$") | not' "$work/image.json"
check "declares no volume" holds '(.Volumes // {}) == {}' "$work/image.json"
check "has no shell" lacks '(^|/)bin/(sh|bash|dash|ash|zsh|busybox)$' "$work/files"
check "has no package manager or build tool" \
  lacks '(^|/)(apt|apt-get|dpkg|apk|rpm|dnf|yum|microdnf|npm|npx|yarn|pnpm|corepack|pip3?|uv|cargo|rustc|gcc|tsc|mvn|gradle|javac|nuget)$' "$work/files"
tar -tvf "$work/rootfs.tar" | grep -E '^[^d]..[sS]|^.{6}[sS]' >"$work/setuid" || true
check "has no setuid or setgid file" lacks . "$work/setuid"

### Configuration

echo "configuration"
environment "$work/app.json" "$work/env"

# fails_without <variable>: the app stops by itself and says which variable is missing.
fails_without() {
  local id
  read_env "$work/env" "$1"
  id=$(launch "$work/app.json" ${env_args[@]+"${env_args[@]}"})
  wait_exit "$id" 15 || { note "still running after 15 s"; docker rm --force "$id" >/dev/null; return 1; }
  docker logs "$id" >"$work/missing.log" 2>&1
  [[ $(exit_code "$id") -ne 0 ]] || { note "exit code 0"; return 1; }
  grep --quiet --word-regexp "$1" "$work/missing.log" || { note "the message does not name it"; return 1; }
  json_lines "$work/missing.log"
}

# json_lines <file>: every line is an object with the fields every app has.
json_lines() {
  jq --raw-input --raw-output --slurp 'split("\n")[] | select(. != "") | . as $line
    | (try fromjson catch null)
    | select((type == "object" and ([.timestamp, .level, .message] | all(type == "string"))) | not)
    | "not a JSON object with timestamp, level and message: \($line)"' "$1" >"$work/not-json"
  lacks . "$work/not-json"
}

for file in "$work"/env/*; do
  name=$(basename "$file")
  is_runtime_variable "$name" || check "without $name it does not start and says so, in JSON" fails_without "$name"
done

### Database and hooks

if [[ -n $(rendered '.[] | select(.kind == "Cluster") | .kind') ]]; then
  echo "database"
  # As the operator sets it up: the app owns the database and is no superuser.
  database=$(docker run --quiet --detach --label "conformance=$run" --network "$run" --network-alias database \
    --env "PASSWORD=$secret" --entrypoint bash "$(rendered '.[] | select(.kind == "Cluster") | .spec.imageName')" -c '
      set -e
      initdb --auth scram-sha-256 --username postgres --pwfile <(echo "$PASSWORD") --pgdata /tmp/data >/dev/null
      echo "host all all all scram-sha-256" >>/tmp/data/pg_hba.conf
      printf "%s\n" "CREATE ROLE app LOGIN PASSWORD '\''$PASSWORD'\''" "CREATE DATABASE app OWNER app" |
        postgres --single -D /tmp/data postgres >/dev/null
      exec postgres -D /tmp/data -c "listen_addresses=*" -c unix_socket_directories=/tmp')
  for _ in {1..60}; do
    ! docker exec "$database" pg_isready --quiet --host 127.0.0.1 || break
    sleep 0.5
  done
  docker exec "$database" pg_isready --quiet --host 127.0.0.1 || die "Postgres did not start: $(docker logs "$database" 2>&1 | tail -3)"
fi

# hook_passes <container JSON>
hook_passes() {
  local id
  rm -rf "$work/hook-env"
  environment "$1" "$work/hook-env"
  read_env "$work/hook-env" ""
  id=$(launch "$1" ${env_args[@]+"${env_args[@]}"})
  wait_exit "$id" 60 || { note "still running after 60 s"; return 1; }
  [[ $(exit_code "$id") -eq 0 ]] || { docker logs "$id" 2>&1 | tail -3; return 1; }
}
while read -r hook; do
  jq . <<<"$hook" >"$work/hook.json"
  name=$(jq --raw-output .name "$work/hook.json")
  check "hook container $name succeeds" hook_passes "$work/hook.json"
  check "hook container $name succeeds again" hook_passes "$work/hook.json"
done < <(rendered --compact-output '.[] | select(.kind == "Job" and .metadata.annotations["argocd.argoproj.io/hook"] == "Sync")
  | .spec.template.spec.containers[]')

if [[ $kind != Rollout ]]; then
  echo "a $kind has no HTTP: the other checks do not apply"
  finish
fi

### Start

http_port=$(jq '.ports[] | select(.name == "http") | .containerPort' "$work/app.json")
metrics_port=$(jq '.ports[] | select(.name == "metrics") | .containerPort' "$work/app.json")
[[ -f "$work/env/SHUTDOWN_DELAY_SECS" && -f "$work/env/REQUEST_TIMEOUT_SECS" ]] ||
  die "deploy/values.yaml must set SHUTDOWN_DELAY_SECS and REQUEST_TIMEOUT_SECS"
delay=$(<"$work/env/SHUTDOWN_DELAY_SECS")
request_timeout=$(<"$work/env/REQUEST_TIMEOUT_SECS")
# After that long without an answer the kubelet restarts it.
start_bound=$(jq '(.startupProbe // .livenessProbe) | (.initialDelaySeconds // 0) + (.periodSeconds // 10) * (.failureThreshold // 3)' "$work/app.json")

# serve <docker argument...>: starts the app; sets container, address and metrics_address. An app that
# stopped already has no address: `ready` reports it.
serve() {
  container=$(launch "$work/app.json" --publish "127.0.0.1::$http_port" --publish "127.0.0.1::$metrics_port" "$@")
  address=$(docker port "$container" "$http_port/tcp" 2>/dev/null) || address=""
  metrics_address=$(docker port "$container" "$metrics_port/tcp" 2>/dev/null) || metrics_address=""
}
# status <curl argument...>: the status code, 000 without an answer. Headers and bodies are kept.
status() {
  : >"$work/headers.last"
  : >"$work/body.last"
  curl --silent --max-time 10 --dump-header "$work/headers.last" --output "$work/body.last" --write-out '%{http_code}' "$@" || true
  cat "$work/headers.last" >>"$work/headers"
}
ready() {
  local begin
  begin=$(now_ms)
  until [[ -n $address && $(status "http://$address/readyz") == 200 ]]; do
    if exited "$container"; then
      docker logs "$container" 2>&1 | tail -5 | sed 's/^/        /'
      return 1
    fi
    [[ $(($(now_ms) - begin)) -lt $((start_bound * 1000)) ]] || { note "not ready after $start_bound s"; return 1; }
    sleep 0.05
  done
  note "after $(($(now_ms) - begin)) ms"
}

mkdir "$work/files.d"
from_files=()
for file in "$work"/env/*; do
  name=$(basename "$file")
  if is_runtime_variable "$name"; then
    from_files+=(--env "$name=$(<"$file")")
  else
    { cat "$file"; echo; } >"$work/files.d/$name"
    from_files+=(--env "${name}_FILE=/run/conformance/$name")
  fi
done
chmod -R a+rX "$work" "$work/files.d"
serve --volume "$work/files.d:/run/conformance:ro" "${from_files[@]}"
check "starts with every variable <NAME> in the file that <NAME>_FILE names" ready
docker rm --force "$container" >/dev/null

echo "HTTP"
read_env "$work/env" ""
serve "${env_args[@]}"
check "is ready within $start_bound s" ready
if exited "$container"; then finish; fi

request=(--request "$method" --header 'content-type: application/json')
url="http://$address$path"
is_2xx() { [[ $1 == 2?? ]] || { note "got $1: $(head -c 200 "$work/body.last")"; return 1; }; }
is_refusal() { [[ $1 == 4?? ]] || { note "got $1: $(head -c 200 "$work/body.last")"; return 1; }; }
# Where a language puts file, line and stack.
no_internals() {
  lacks '\.(rs|go|js|ts|mjs|java|cs|py):[0-9]+|goroutine |panicked|Traceback|[a-z]Exception|node_modules|Go struct' "$work/body.last"
}

# An idle client that keeps its connection, as the gateway does.
exec 3<>"/dev/tcp/${address%:*}/${address##*:}"
# ask <file descriptor>: GET /healthz over it, prints the status line. The rest of the answer is read, not used.
ask() {
  local first
  printf 'GET /healthz HTTP/1.1\r\nhost: conformance\r\n\r\n' >&"$1" || return 0
  IFS= read -r -t 5 -u "$1" first || return 0
  while IFS= read -r -t 1 -u "$1" _; do :; done
  printf '%s' "${first%$'\r'}"
}
ask 3 >/dev/null

check "/healthz answers 200" equals "$(status "http://$address/healthz")" 200
check "$method $path answers 2xx" is_2xx "$(status "${request[@]}" --data "$body" --header "x-request-id: $run" "$url?token=$secret")"
unknown="unknown-$run"
check "an unknown path answers 404" equals "$(status "http://$address/$unknown")" 404
check "and nothing about the inside" no_internals
check "a body that is no JSON answers 4xx" is_refusal "$(status "${request[@]}" --data '{"' "$url")"
check "and nothing about the inside" no_internals
# A JSON string: a parser that stops at the first wrong character would answer 400 before it is too large.
{ printf '"'; head -c $((HUGE_BODY_MIB << 20)) /dev/zero | tr '\0' 'a'; printf '"'; } >"$work/huge"
check "a body of $HUGE_BODY_MIB MiB answers 413" equals "$(status "${request[@]}" --header 'expect:' --data-binary "@$work/huge" "$url")" 413
status --request "METHOD-$run" "http://$address/healthz" >/dev/null
status "http://$address/metrics" >/dev/null
check "the port http does not serve metrics" lacks http_requests_total "$work/body.last"
check "no header tells what it is made with" lacks '^([Ss]erver|[Xx]-[Pp]owered-[Bb]y|[Xx]-[Aa]sp[Nn]et[^:]*):' "$work/headers"

if [[ -n ${database:-} ]]; then
  docker pause "$database" >/dev/null
  check "/healthz answers 200 without the database" equals "$(status "http://$address/healthz")" 200
  docker unpause "$database" >/dev/null
fi

### Load

echo "load: $LOAD_REQUESTS requests over $LOAD_CONNECTIONS connections"
docker stats --format '{{.MemPerc}}' "$container" >"$work/memory" 2>/dev/null &
stats=$!
begin=$(now_ms)
curl --silent --parallel --parallel-max "$LOAD_CONNECTIONS" "${request[@]}" --data "$body" --output /dev/null \
  --write-out '%{http_code}\n' "$url?n=[1-$LOAD_REQUESTS]" >"$work/load" || true
note "took $(($(now_ms) - begin)) ms"
sleep 3 # docker stats samples once a second
kill -KILL "$stats" 2>/dev/null || true # it does not stop for SIGTERM
wait "$stats" 2>/dev/null || true
check "all answers are 2xx" equals "$(grep -c '^2..$' "$work/load" || true)" "$LOAD_REQUESTS"
memory=$(grep -oE '[0-9]+\.[0-9]+%' "$work/memory" | tr -d % | sort -n | tail -1)
below_90() { note "highest sample: ${1:-none} % of $(jq --raw-output .resources.limits.memory "$work/app.json")"; [[ -n $1 && ${1%.*} -lt 90 ]]; }
check "memory stays below 90 % of the limit" below_90 "$memory"
check "it was not killed for memory" equals "$(docker inspect --format '{{.State.Running}} {{.State.OOMKilled}}' "$container")" "true false"

### Metrics

echo "metrics"
scrape() { curl --silent --max-time 10 --dump-header "$work/metrics.headers" --output "$work/metrics" "http://$metrics_address/metrics" || true; }
# counted <label="value" ...>: the sum of http_requests_total over the samples with these labels.
counted() {
  local pattern samples
  samples=$(grep '^http_requests_total{' "$work/metrics" || true)
  for pattern in "$@"; do samples=$(grep -E -e "[{,]$pattern" <<<"$samples" || true); done
  awk 'NF {sum += $2} END {printf "%d", sum}' <<<"$samples"
}
at_least() { [[ $1 -ge $2 ]] || { note "counted $1, expected at least $2"; return 1; }; }
scrape
check "are text in the Prometheus format" grep --quiet --ignore-case '^content-type: text/plain' "$work/metrics.headers"
check "http_requests_total is a counter" grep --quiet '^# TYPE http_requests_total counter' "$work/metrics"
check "every request is counted" at_least "$(counted 'status="2..".*')" $((LOAD_REQUESTS + 2))
check "probes are counted by route" at_least "$(counted 'route="/healthz"' 'status="200"')" 1
check "an unknown path is counted" at_least "$(counted 'status="404"')" 1
check "a refused body is counted" at_least "$(counted 'status="413"')" 1
check "a client cannot make up label values" lacks "$run" "$work/metrics"
check "http_request_duration_seconds is a histogram" grep --quiet '^http_request_duration_seconds_bucket{' "$work/metrics"
samples=$(grep -c '^[^#]' "$work/metrics" || true)
check "fewer than $MAX_SAMPLES samples" test "$samples" -lt "$MAX_SAMPLES"

### SIGTERM

echo "SIGTERM"
check "delay $delay s and request timeout $request_timeout s fit in the grace period of $grace s" test $((delay + request_timeout)) -lt "$grace"
# HTTP allows a server to leave out the reason phrase, as Tomcat does.
is_200_line() { [[ $1 == "HTTP/1.1 200 "* ]] || { note "got '${1:-no answer}'"; return 1; }; }
check "a connection that was idle meanwhile still works" is_200_line "$(ask 3)"

# A request in flight: the second half of its body follows after the listener is closed.
half=$((${#body} / 2))
exec 4<>"/dev/tcp/${address%:*}/${address##*:}"
printf '%s %s HTTP/1.1\r\nhost: conformance\r\ncontent-type: application/json\r\ncontent-length: %d\r\n\r\n%s' \
  "$method" "$path" "${#body}" "${body:0:half}" >&4
sleep 0.5

begin=$(now_ms)
docker kill --signal TERM "$container" >/dev/null
elapsed() { echo $(($(now_ms) - begin)); }
turns_unready() {
  until [[ $(status "http://$address/readyz") == 503 ]]; do
    [[ $(elapsed) -lt 2000 ]] || return 1
    sleep 0.05
  done
  note "after $(elapsed) ms"
}
check "/readyz answers 503 at once" turns_unready
: >"$work/headers"
status "http://$address/$unknown" >/dev/null
check "/healthz still answers 200" equals "$(status "http://$address/healthz")" 200
check "new requests are still served during the delay" is_2xx "$(status "${request[@]}" --data "$body" "$url")"
# Clients that keep their connection, as the gateway and other apps do, then leave before the listener closes.
check "meanwhile every answer has the header Connection: close" \
  equals "$(grep --count --ignore-case $'^connection: close\r$' "$work/headers")" "$(grep --count '^HTTP/' "$work/headers")"
scrape
check "a 5xx is counted, and metrics are served while it drains" at_least "$(counted 'route="/readyz"' 'status="503"')" 1

stops_listening() {
  until [[ $(status "http://$address/healthz") == 000 ]]; do
    [[ $(elapsed) -lt $(((delay + 2) * 1000)) ]] || { note "still answers after $(elapsed) ms"; return 1; }
    sleep 0.1
  done
  note "after $(elapsed) ms"
  [[ $(elapsed) -ge $((delay * 1000 - 500)) ]] || { note "earlier than the delay of $delay s"; return 1; }
}
check "it stops listening after the delay" stops_listening
sleep 1
answer=""
if ! exited "$container"; then
  (printf '%s' "${body:half}" >&4) 2>/dev/null || true
  IFS= read -r -t 10 -u 4 answer || true
fi
is_2xx_line() { [[ $1 == "HTTP/1.1 2"* ]] || { note "got '${1:-no answer}'"; return 1; }; }
check "the request in flight is finished" is_2xx_line "$answer"
exec 4>&-
check "it exits within 3 s after that, with an idle connection open" wait_exit "$container" 3
note "$(elapsed) ms after SIGTERM"
check "the exit code is 0" equals "$(docker inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$container")" "exited 0"

### Logs

echo "logs"
docker logs "$container" >"$work/log" 2>&1
check "are JSON lines with timestamp, level and message" json_lines "$work/log"
check "contain no secret and no query" lacks "$secret" "$work/log"
check "a request is logged with its x-request-id" grep --quiet "\"request_id\":\"$run\"" "$work/log"

finish
