#!/usr/bin/env bash
# Renders an app's deploy/ values with this chart for every environment, so a values file the chart
# rejects fails the pull request and not the promotion. Lives next to the chart: templates/guard.yaml and the values below change together.
#
# Usage: check-values.sh <app> <deploy directory>
set -euo pipefail

[[ $# -eq 2 ]] || { echo "usage: check-values.sh <app> <deploy directory>" >&2; exit 2; }
app=$1
deploy=$2
chart=$(cd "$(dirname "$0")" && pwd)
digest="sha256:$(printf '0%.0s' {1..64})"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

[[ -f "$deploy/values.yaml" ]] || { echo "$deploy/values.yaml is missing" >&2; exit 1; }
helm dependency build "$chart" >/dev/null

for env in preview staging prod; do
  name=$app version=v0.0.0 tag="v0.0.0@$digest" host="$app.lab.localhost"
  rollout="{strategy: {canary: {stableService: $app-stable, canaryService: $app-canary, trafficRouting: {plugins: {argoproj-labs/gatewayAPI: {httpRoute: $app}}}}}}"
  if [[ $env == staging ]]; then
    host="$app-staging.lab.localhost"
  elif [[ $env == preview ]]; then
    name="$app-pr-1" version="pr-1-$(printf '0%.0s' {1..40})" host="$app-pr-1.lab.localhost"
    tag=$version
    rollout="{replicaCount: 1, strategy: {canary: {steps: [], analysis: null}}}"
  fi
  # a preview runs a tag, so the schema refuses a digest there
  pin=()
  [[ $env == preview ]] || pin=(--set-literal "platform.digest=$digest")
  labels="{platform.bnidp.io/team: check, platform.bnidp.io/env: $env, platform.bnidp.io/app: $app}"
  cat > "$work/platform.yaml" <<YAML
app:
  fullnameOverride: $name
  containers: {app: {image: {repository: ghcr.io/bnidp/$app, tag: "$tag"}}}
  global: {labels: $labels}
  podSettings: {labels: $labels}
  workloads: {rollout: $rollout}
YAML
  files=(-f "$deploy/values.yaml")
  [[ ! -f "$deploy/values-$env.yaml" ]] || files+=(-f "$deploy/values-$env.yaml")
  # Argo CD applies the platform values last, so a team value on a platform path is silently overridden.
  # For staging and prod they go first here: the guard then rejects such a value in the pull request.
  if [[ $env == preview ]]; then files+=(-f "$work/platform.yaml"); else files=(-f "$work/platform.yaml" "${files[@]}"); fi
  helm template "$name" "$chart" --namespace "check-$env" "${files[@]}" "${pin[@]}" \
    --set-literal platform.team=check --set-literal "platform.env=$env" --set-literal "platform.app=$app" \
    --set-literal "platform.version=$version" \
    --set-literal "platform.host=$host" > "$work/$env.yaml"
  echo "$env: $(grep -c '^kind:' "$work/$env.yaml") objects"
done
