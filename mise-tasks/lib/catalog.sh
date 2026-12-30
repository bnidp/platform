# shellcheck shell=bash
# Shared by the tasks that write and check the catalog. Not executable, so mise does not list it.

# catalog_style <file>: the entry as the platform writes it: one line per member and per app.
catalog_style() {
  yq '... style = "" | (.members[], .quota, .apps[]) style = "flow"' "$1"
}

# catalog_json <directory>: every entry in it, as one JSON array.
catalog_json() {
  local file
  for file in "$1"/*.yaml; do
    [[ ! -e "${file}" ]] || yq --output-format json "${file}"
  done | jq --slurp --compact-output .
}
