#!/usr/bin/env bash
# Renders an app's deploy/ values with this chart for every environment, so a values file the chart
# rejects fails the pull request and not the promotion.
#
# Usage: check-values.sh <app> <deploy directory>
set -euo pipefail

[[ $# -eq 2 ]] || { echo "usage: check-values.sh <app> <deploy directory>" >&2; exit 2; }
app=$1
deploy=$2
chart=$(cd "$(dirname "$0")" && pwd)
digest="sha256:$(printf '0%.0s' {1..64})"

[[ -f "$deploy/values.yaml" ]] || { echo "$deploy/values.yaml is missing" >&2; exit 1; }
for file in "$deploy"/values*.yaml; do
  # Argo CD applies its own platform.* last, so it would drop these without a word.
  if grep -q '^platform:' "$file"; then
    echo "$file: platform is set by the platform, remove it" >&2
    exit 1
  fi
done

for env in preview staging prod; do
  name=$app version=v0.0.0 host="$app.lab.localhost"
  # a preview runs a tag, so the schema refuses a digest there
  pin=(--set-literal "platform.digest=$digest")
  if [[ $env == staging ]]; then
    host="$app-staging.lab.localhost"
  elif [[ $env == preview ]]; then
    name="$app-pr-1" version="pr-1-$(printf '0%.0s' {1..40})" host="$app-pr-1.lab.localhost" pin=()
  fi
  files=(-f "$deploy/values.yaml")
  [[ ! -f "$deploy/values-$env.yaml" ]] || files+=(-f "$deploy/values-$env.yaml")
  objects=$(helm template "$name" "$chart" --namespace "check-$env" "${files[@]}" ${pin[@]+"${pin[@]}"} \
    --set-literal platform.team=check --set-literal "platform.env=$env" --set-literal "platform.app=$app" \
    --set-literal "platform.version=$version" --set-literal "platform.host=$host")
  if [[ $env == prod ]] && grep -q '^  replicas: 1$' <<<"$objects"; then
    echo "::warning file=$deploy/values.yaml::one replica in prod: nobody answers for some seconds whenever its pod is evicted"
  fi
  echo "$env: $(grep -c '^kind:' <<<"$objects") objects"
done
