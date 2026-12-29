{{- /* Derived from chartpack 2.1.0 (Apache-2.0) and changed, see NOTICE. */ -}}

{{/*
Volumes of podSettings and those the mounts name: (dict "root" $ "where" <map: container name for messages -> values>)
*/}}
{{- define "app.volumes" -}}
{{- $root := .root -}}
{{- $volumes := dict -}}
{{- range $root.Values.podSettings.volumes }}{{ $_ := set $volumes .name . }}{{ end -}}
{{- if not (hasKey $volumes "tmp") }}{{ $_ := set $volumes "tmp" (dict "name" "tmp" "emptyDir" dict) }}{{ end -}}
{{- range $where, $c := .containers -}}
{{- range $c.mounts -}}
{{- $where := printf "%s.mounts %s" $where .path -}}
{{- if .configMap -}}
{{- $object := include "app.reference" (dict "root" $root "kind" "config.configMaps" "name" .configMap "where" $where) -}}
{{- $volume := printf "configmap-%s" .configMap -}}
{{- $_ := set $volumes $volume (dict "name" $volume "configMap" (dict "name" $object)) -}}
{{- else if .secret -}}
{{- $object := include "app.reference" (dict "root" $root "kind" "config.externalSecrets" "name" .secret "where" $where) -}}
{{- $volume := printf "secret-%s" .secret -}}
{{- $_ := set $volumes $volume (dict "name" $volume "secret" (dict "secretName" $object)) -}}
{{- else if .persistence -}}
{{- $object := include "app.reference" (dict "root" $root "kind" "persistence" "name" .persistence "where" $where) -}}
{{- $volume := printf "persistence-%s" .persistence -}}
{{- $_ := set $volumes $volume (dict "name" $volume "persistentVolumeClaim" (dict "claimName" $object)) -}}
{{- else if not (hasKey $volumes .volume) -}}
{{- fail (printf "%s: volume %q is not in podSettings.volumes" $where .volume) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- range $_, $volume := $volumes }}
- {{ toYaml $volume | nindent 2 | trim }}
{{- end }}
{{- end }}

{{/*
The parts every pod has: (dict "root" $ "containers" <map> "initContainers" <map> "where" <path prefix for messages> "platformEnv" <map: container name -> list>)
*/}}
{{- define "app.podSpec" -}}
{{- $root := .root -}}
{{- $where := .where -}}
{{- $platformEnv := .platformEnv -}}
{{- $byPath := dict -}}
{{- range $name, $c := .containers }}{{ $_ := set $byPath (printf "%scontainers.%s" $where $name) $c }}{{ end -}}
{{- range $name, $c := .initContainers }}{{ $_ := set $byPath (printf "%sinitContainers.%s" $where $name) $c }}{{ end -}}
{{- with pick $root.Values.podSettings "securityContext" "nodeSelector" "tolerations" "terminationGracePeriodSeconds" }}
{{ toYaml . }}
{{- end }}
{{- with .initContainers }}
initContainers:
  {{- range $name, $c := . }}
  - {{ include "app.container" (dict "root" $root "name" $name "config" $c "where" (printf "%sinitContainers.%s" $where $name) "platformEnv" list) | nindent 4 | trim }}
  {{- end }}
{{- end }}
containers:
  {{- range $name, $c := .containers }}
  - {{ include "app.container" (dict "root" $root "name" $name "config" $c "where" (printf "%scontainers.%s" $where $name) "platformEnv" (index $platformEnv $name | default list)) | nindent 4 | trim }}
  {{- end }}
volumes:
  {{- include "app.volumes" (dict "root" $root "containers" $byPath) | trim | nindent 2 }}
{{- end }}

{{/*
Pod template of the workload.
*/}}
{{- define "app.podTemplate" -}}
{{- $pod := .Values.podSettings -}}
{{- $app := merge (dict "ports" (include "app.ports" . | fromJson) "healthChecks" (include "app.healthChecks" . | fromJson)) .Values.containers.app -}}
{{- $containers := merge (dict "app" $app) .Values.containers -}}
{{- $annotations := deepCopy (default dict $pod.annotations) -}}
{{- /* A changed ConfigMap rolls the pods. */ -}}
{{- range $name, $config := .Values.config.configMaps -}}
{{- if $config }}{{ $_ := set $annotations (printf "checksum/configmap-%s" $name) (toJson $config.data | sha256sum) }}{{ end -}}
{{- end -}}
{{- $spread := dict "podAntiAffinity" (dict "preferredDuringSchedulingIgnoredDuringExecution" (list (dict
      "weight" 100
      "podAffinityTerm" (dict
        "topologyKey" "kubernetes.io/hostname"
        "labelSelector" (dict "matchLabels" (include "app.selectorLabels" . | fromYaml)))))) -}}
metadata:
  labels:
    {{- include "app.selectorLabels" . | nindent 4 }}
    {{- include "app.platformLabels" . | nindent 4 }}
    {{- with $pod.labels }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
  {{- with $annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
spec:
  serviceAccountName: {{ include "app.name" . }}
  affinity:
    {{- toYaml (merge (deepCopy (default dict $pod.affinity)) $spread) | nindent 4 }}
  {{- with $pod.topologySpreadConstraints }}
  topologySpreadConstraints:
    {{- range $constraint := . }}
    - {{ toYaml (merge (deepCopy $constraint) (dict "labelSelector" (dict "matchLabels" (include "app.selectorLabels" $ | fromYaml)))) | nindent 6 | trim }}
    {{- end }}
  {{- end }}
  {{- if eq .Values.workloadType "CronJob" }}
  restartPolicy: OnFailure
  {{- end }}
  {{- include "app.podSpec" (dict "root" . "containers" $containers "initContainers" .Values.initContainers "where" "" "platformEnv" (dict "app" (include "app.platformEnv" (dict "root" . "calls" true) | fromJsonArray))) | trim | nindent 2 }}
{{- end }}
