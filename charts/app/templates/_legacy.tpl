{{/*
Until every release has values without the top-level key `app` (docs/contracts.md, "Moving off `app:`"):
puts what is under `app` where it belongs now, without the paths charts/team derives from platform.* for
the older chart. Then delete this file, the lines that include it, and `app` in values.schema.json.
*/}}
{{- define "app.legacyValues" -}}
{{- with .Values.app -}}
{{- $old := omit (deepCopy .) "fullnameOverride" "global" -}}
{{- range $c := list (dig "containers" "app" dict $old) }}{{ $_ := unset $c "image" }}{{ end -}}
{{- $labels := dig "podSettings" "labels" dict $old -}}
{{- range $key := list "team" "env" "app" }}{{ $_ := unset $labels (printf "platform.bnidp.io/%s" $key) }}{{ end -}}
{{- range $key, $value := $old -}}
{{- if kindIs "map" $value -}}
{{- $value = mergeOverwrite (default dict (index $.Values $key)) $value -}}
{{- end -}}
{{- $_ := set $.Values $key $value -}}
{{- end -}}
{{- end -}}
{{- end }}
