# shellcheck shell=bash
# The backup storage of the lab: SeaweedFS (Apache-2.0) in a container next to kind, so that lab:down does not
# touch it. Outside the lab this is a cloud's object storage; then only `storage_secret` stays, with its endpoint.

STORAGE_IMAGE=docker.io/chrislusf/seaweedfs:4.59@sha256:99e4fa17c0e5e449e75faa67957a6216b4c342f9c5ab868474c25d5f028c3aef
STORAGE_CONTAINER=bnidp-backup
STORAGE_HOST=storage.backup-system.svc
STORAGE_PORT=8443

# storage_files <directory> <CA directory>: keys that must outlive the cluster, and what follows from them.
storage_files() {
  local dir="$1" ca="$2" name
  mkdir -p "${dir}/server"
  for name in admin.key encryption.key; do
    [[ -f "${dir}/${name}" ]] || openssl rand -hex 32 >"${dir}/${name}"
  done
  jq --null-input --rawfile key "${dir}/admin.key" '{identities: [{name: "admin",
    credentials: [{accessKey: "admin", secretKey: ($key | rtrimstr("\n"))}],
    actions: ["Admin", "Read", "List", "Tagging", "Write"]}]}' >"${dir}/server/s3.json"
  openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=${STORAGE_HOST}" \
    -keyout "${dir}/server/tls.key" -out "${dir}/server/tls.csr" 2>/dev/null
  openssl x509 -req -in "${dir}/server/tls.csr" -CA "${ca}/intermediate_ca.crt" -CAkey "${ca}/intermediate_ca.key" \
    -days 365 -extfile <(echo "subjectAltName=DNS:${STORAGE_HOST}") 2>/dev/null |
    cat - "${ca}/intermediate_ca.crt" >"${dir}/server/tls.crt"
  # SeaweedFS opens a gRPC port next to S3 that can make users. Only its own certificate gets in.
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 3650 -subj "/CN=seaweedfs" \
    -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
    -keyout "${dir}/server/grpc.key" -out "${dir}/server/grpc.crt" 2>/dev/null
  {
    printf '[grpc]\nca = "/etc/seaweedfs/grpc.crt"\n'
    for name in master volume filer s3 client; do
      printf '[grpc.%s]\ncert = "/etc/seaweedfs/grpc.crt"\nkey = "/etc/seaweedfs/grpc.key"\n' "${name}"
    done
  } >"${dir}/server/security.toml"
}

# start_storage <directory of the files> <data directory>: always a new container, for a new image, option or
# certificate. The network is kind's.
start_storage() {
  local dir="$1" data="$2" subnet
  mkdir -p "${data}"
  subnet="$(docker network inspect kind --format '{{range .IPAM.Config}}{{println .Subnet}}{{end}}' | grep --max-count 1 '\.')" ||
    die "the Docker network kind has no IPv4 subnet"
  if docker container inspect "${STORAGE_CONTAINER}" >/dev/null 2>&1; then
    docker stop "${STORAGE_CONTAINER}" >/dev/null
    docker rm "${STORAGE_CONTAINER}" >/dev/null
  fi
  # A fixed address: the cluster has it in an EndpointSlice, and Docker may restart. All but S3 is on localhost.
  docker run --detach --name "${STORAGE_CONTAINER}" --restart unless-stopped \
    --network kind --ip "${subnet%.*}.250" \
    --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
    --memory 384m --volume "${data}:/data" --volume "${dir}/server:/etc/seaweedfs:ro" \
    --entrypoint /usr/bin/weed "${STORAGE_IMAGE}" -logtostderr=true server -dir=/data \
    -ip=127.0.0.1 -ip.bind=127.0.0.1 -master.volumeSizeLimitMB=256 -volume.max=0 -filer \
    -s3 -s3.ip.bind=0.0.0.0 -s3.port="${STORAGE_PORT}" -s3.config=/etc/seaweedfs/s3.json \
    -s3.cert.file=/etc/seaweedfs/tls.crt -s3.key.file=/etc/seaweedfs/tls.key \
    -s3.iam.readOnly=false -s3.iam.selfServiceRequiresGrant=true -s3.port.iceberg=0 -s3.port.lance=0 >/dev/null
}

# storage_secret <directory> <CA directory>: the one place in the cluster with endpoint and credentials.
storage_secret() {
  jq --null-input --rawfile admin "$1/admin.key" --rawfile encryption "$1/encryption.key" --rawfile ca "$2/root_ca.crt" \
    --arg endpoint "https://${STORAGE_HOST}:${STORAGE_PORT}" '{
      apiVersion: "v1", kind: "Secret", metadata: {name: "storage", namespace: "backup-system"},
      stringData: {endpoint: $endpoint, region: "us-east-1", ACCESS_KEY_ID: "admin", ACCESS_SECRET_KEY: $admin,
        "encryption-master": $encryption, "ca.crt": $ca}}'
}

# storage_address: where Service storage leads.
storage_address() {
  local address
  address="$(docker container inspect "${STORAGE_CONTAINER}" --format '{{.NetworkSettings.Networks.kind.IPAddress}}')"
  jq --null-input --arg address "${address}" --argjson port "${STORAGE_PORT}" '{
    apiVersion: "discovery.k8s.io/v1", kind: "EndpointSlice", addressType: "IPv4",
    metadata: {name: "storage-lab", namespace: "backup-system", labels: {"kubernetes.io/service-name": "storage"}},
    ports: [{name: "https", port: $port, protocol: "TCP"}], endpoints: [{addresses: [$address], conditions: {ready: true}}]}'
}
