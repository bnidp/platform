# shellcheck shell=bash
# clusters/lab/versions.yaml, and how it gets into the files that name a version.

# versions: the file as {"<component>.<entry>": {ref, name, tag, digest}}; digest is null where there is none.
versions() {
  yq --output-format json "${ROOT}/clusters/lab/versions.yaml" | jq --compact-output '
    [to_entries[] | .key as $component | .value | to_entries[] | "\($component).\(.key)" as $key | .value as $ref
      | (($ref | capture("^(?<name>[^@ ]+):(?<tag>[^:/@ ]+)(@(?<digest>sha256:[0-9a-f]{64}))?$"))
        | select(.digest or (.name | test("^(https://|github\\.com/)"))))
        // error("versions.yaml: \($key): want <name>:<version>@sha256:<digest>, or https:// or github.com/ without a digest, got \($ref)")
      | {($key): (. + {ref: $ref})}] | add'
}

# version <component>.<entry>
version() {
  versions | jq --exit-status --raw-output --arg key "$1" '.[$key].ref // error("versions.yaml has no \($key)")'
}

# fill_versions <directory>: replace ${versions.<component>.<entry>}, the whole entry, and the same with .name, .tag
# or .digest. Fails when a file wants what is not there, or when nothing uses an entry with its digest.
fill_versions() {
  local versions file filled used unused
  versions="$(versions)"
  used="$({ grep --recursive --only-matching --no-filename --extended-regexp '\$\{versions\.[^}]+\}' "$1" |
    sed -E 's/^\$\{versions\.(.*)\}$/\1/'
    # What lab:up needs outside the cluster.
    grep --recursive --only-matching --no-filename --extended-regexp '\$\(version [a-z0-9.-]+\)' "${ROOT}/mise-tasks/lib" |
      sed -E 's/^\$\(version (.*)\)$/\1/'; } | sort --unique)"
  unused="$(jq --raw-output --arg used "${used}" '($used | split("\n")) as $used | to_entries[]
    | select(.key as $key | [$key, "\($key).\(if .value.digest then "digest" else "tag" end)"] | any(IN($used[])) | not) | .key' <<<"${versions}")"
  [[ -z "${unused}" ]] || die "versions.yaml: nothing uses, or not with the digest: ${unused//$'\n'/, }"
  while IFS= read -r file; do
    filled="$(jq --raw-input --slurp --raw-output --argjson versions "${versions}" '
      ($versions | with_entries(.key as $key | .value | to_entries[] | select(.value != null)
        | {key: (if .key == "ref" then $key else "\($key).\(.key)" end), value: .value})) as $values
      | gsub("\\$\\{versions\\.(?<key>[^}]*)\\}"; $values[.key] // error("versions.yaml has no \(.key)"))' "${file}")" ||
      die "cannot fill in the versions of ${file}"
    printf '%s\n' "${filled}" >"${file}"
  done < <(grep --recursive --files-with-matches --fixed-strings "\${versions." "$1")
}
