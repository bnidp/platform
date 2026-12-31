# shellcheck shell=bash
# What the operator of VictoriaMetrics makes of our objects, for checks without a cluster: an API server with the kinds of
# the chart, schemas included, and the operator with the settings that it has in the lab. No pod runs there. After probe.sh.

MONITORING=victoria-metrics-system

# made <kubectl argument>...: ask that API server.
made() {
  kubectl --kubeconfig "${PROBE_DIR}/kubeconfig" --namespace "${MONITORING}" "$@"
}

# chart_values <release>: the file with its values in what platform:pack made.
chart_values() {
  case "$1" in
    victoria-metrics-operator) echo "${PROBE_DIR}/stage/components/victoria-metrics/operator-values.yaml" ;;
    victoria-metrics) echo "${PROBE_DIR}/stage/components/victoria-metrics/values.yaml" ;;
    *) die "no release $1 of the chart of VictoriaMetrics" ;;
  esac
}

# render <release>
render() {
  helm template "$1" "${PROBE_DIR}/chart/victoria-metrics-k8s-stack" --namespace "${MONITORING}" --values "$(chart_values "$1")"
}

# start_api: etcd and an API server, on a port of this machine that is free.
start_api() {
  local port
  openssl genrsa -out "${PROBE_DIR}/accounts.key" 2048 2>/dev/null
  echo 'probe,probe,probe,"system:masters"' >"${PROBE_DIR}/tokens.csv"
  chmod a+r "${PROBE_DIR}"/{accounts.key,tokens.csv}
  probe_start etcd "$(version checks.etcd)" etcd --data-dir=/tmp/etcd --listen-client-urls=http://0.0.0.0:2379 --advertise-client-urls=http://etcd:2379
  # `kubernetes` is a name in its certificate.
  probe_start api --network-alias kubernetes --publish 127.0.0.1::6443 --volume "${PROBE_DIR}/accounts.key:/accounts.key:ro" \
    --volume "${PROBE_DIR}/tokens.csv:/tokens.csv:ro" \
    "$(version checks.apiserver)" kube-apiserver --etcd-servers=http://etcd:2379 --cert-dir=/tmp/certificates --token-auth-file=/tokens.csv \
    --service-account-issuer=https://kubernetes.default.svc --service-account-key-file=/accounts.key --service-account-signing-key-file=/accounts.key \
    --disable-admission-plugins=ServiceAccount
  port="$(docker port "${PROBE}-api" 6443 | head -1)"
  jq --null-input --arg server "https://${port}" '{apiVersion: "v1", kind: "Config", "current-context": "probe",
    clusters: [{name: "probe", cluster: {$server, "insecure-skip-tls-verify": true}}],
    contexts: [{name: "probe", context: {cluster: "probe", user: "probe"}}], users: [{name: "probe", user: {token: "probe"}}]}' >"${PROBE_DIR}/kubeconfig"
  wait_until "the API server" made --request-timeout=5s get --raw /readyz
}

# objects <component> <kind>...: these objects of what platform:pack made, in a file, whose name is the answer.
objects() {
  local component="$1" file
  shift
  file="$(mktemp "${PROBE_DIR}/objects.XXXXXX")"
  kubectl kustomize "${PROBE_DIR}/stage/components/${component}" |
    kinds="$*" yq 'select(.kind as $kind | strenv(kinds) | split(" ") | contains([$kind]))' >"${file}"
  [[ -s "${file}" ]] || die "${component} has none of: $*"
  echo "${file}"
}

# start_operator <file of objects>...: with the custom resources of the chart and of these files. Fails when the API server refuses one.
start_operator() {
  local file env=() args=() line
  helm pull "oci://$(version victoria-metrics.chart | sed 's/:[^:@]*@/@/')" --untar --untardir "${PROBE_DIR}/chart" 2>/dev/null ||
    die "cannot fetch the chart of VictoriaMetrics"
  start_api
  made create namespace "${MONITORING}" >/dev/null
  made apply --server-side --filename "${PROBE_DIR}/chart/victoria-metrics-k8s-stack/charts/victoria-metrics-operator/charts/crds/crds/crd.yaml" >/dev/null
  made wait --for=condition=Established crd --all --timeout=60s >/dev/null
  # A field that the schema does not know is an error here. In the lab nobody would say so.
  for file in "$@"; do
    made apply --server-side --validate=strict --filename "${file}" >/dev/null || die "${file} is refused"
  done
  render victoria-metrics | yq 'select(.apiVersion == "operator.victoriametrics.com/*")' |
    made apply --server-side --validate=strict --filename - >/dev/null || die "the API server refuses what the chart makes of its values"

  render victoria-metrics-operator | yq 'select(.kind == "Deployment")' >"${PROBE_DIR}/operator.yaml"
  while IFS= read -r line; do env+=(--env "${line}"); done < <(
    yq '.spec.template.spec.containers[0].env[] | select(has("value")) | .name + "=" + .value' "${PROBE_DIR}/operator.yaml")
  while IFS= read -r line; do args+=("${line}"); done < <(yq '.spec.template.spec.containers[0].args[]' "${PROBE_DIR}/operator.yaml")
  jq '.clusters[0].cluster.server = "https://api:6443"' "${PROBE_DIR}/kubeconfig" >"${PROBE_DIR}/kubeconfig-inside"
  chmod a+r "${PROBE_DIR}/kubeconfig-inside"
  probe_start operator "${env[@]}" --env KUBECONFIG=/kubeconfig --env POD_NAME=operator --env "POD_NAMESPACE=${MONITORING}" \
    --volume "${PROBE_DIR}/kubeconfig-inside:/kubeconfig:ro" "$(version victoria-metrics.operator)" "${args[@]}" "--leader-elect=false"
}

# made_file <Secret or ConfigMap> <name> <key>: the content, unpacked when it is.
made_file() {
  local file
  file="$(mktemp "${PROBE_DIR}/made.XXXXXX")"
  made get "$1" "$2" --output json | jq --exit-status --raw-output --arg key "$3" '
    if .kind == "Secret" or .binaryData[$key] then .binaryData[$key] // .data[$key] else (.data[$key] | @base64) end // error("no key \($key)")' |
    base64 --decode >"${file}" || return 1
  if gzip --test "${file}" 2>/dev/null; then gunzip --stdout <"${file}"; else cat "${file}"; fi
}

# start_made <Deployment or StatefulSet> <name> <container> <host name> <argument of docker run>...: with the image and the arguments
# that the operator gave it.
start_made() {
  local kind="$1" name="$2" container="$3" host="$4" args=() arg image
  shift 4
  wait_until "${kind} ${name}" made get "${kind}" "${name}"
  image="$(made get "${kind}" "${name}" --output json | jq --exit-status --raw-output --arg name "${container}" '
    .spec.template.spec.containers[] | select(.name == $name) | .image')"
  while IFS= read -r arg; do args+=("${arg}"); done < <(made get "${kind}" "${name}" --output json |
    jq --exit-status --raw-output --arg name "${container}" '.spec.template.spec.containers[] | select(.name == $name) | .args[]')
  probe_start "${host}" "$@" "${image}" "${args[@]}"
}
