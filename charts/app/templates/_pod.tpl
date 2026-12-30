{{- /* Derived from chartpack 2.1.0 (Apache-2.0) and changed, see NOTICE. */ -}}

{{/*
Volumes of podSettings and /tmp, as JSON. Every emptyDir has a size: without one a pod can fill the node's disk.
*/}}
{{- define "app.ownVolumes" -}}
{{- $volumes := list -}}
{{- $hasTmp := false -}}
{{- range .Values.podSettings.volumes -}}
{{- $volume := deepCopy . -}}
{{- if hasKey $volume "emptyDir" -}}
{{- $_ := set $volume "emptyDir" (merge (default dict $volume.emptyDir) (dict "sizeLimit" "64Mi")) -}}
{{- end -}}
{{- if eq .name "tmp" }}{{ $hasTmp = true }}{{ end -}}
{{- $volumes = append $volumes $volume -}}
{{- end -}}
{{- if not $hasTmp }}{{ $volumes = append $volumes (dict "name" "tmp" "emptyDir" (dict "sizeLimit" "64Mi")) }}{{ end -}}
{{- toJson $volumes -}}
{{- end }}

{{/*
MiB that the emptyDirs of a pod may take of the node's disk. Those in memory count as the container's memory.
*/}}
{{- define "app.ephemeral" -}}
{{- $total := 0 -}}
{{- range include "app.ownVolumes" . | fromJsonArray -}}
{{- if and .emptyDir (ne (default "" .emptyDir.medium) "Memory") -}}
{{- $size := toString .emptyDir.sizeLimit -}}
{{- if not (regexMatch "^[1-9][0-9]*(Mi|Gi)$" $size) -}}
{{- fail (printf "podSettings.volumes %s: emptyDir.sizeLimit must be a whole number of Mi or Gi, not %s" .name $size) -}}
{{- end -}}
{{- $total = add $total (mul (regexFind "^[0-9]+" $size | int) (hasSuffix "Gi" $size | ternary 1024 1)) -}}
{{- end -}}
{{- end -}}
{{- $total -}}
{{- end }}

{{/*
All volumes of a pod: its own and those the containers name: (dict "root" $ "platformEnv" <map: container name ->
list> "containers" <map: container name for messages -> values>)
*/}}
{{- define "app.volumes" -}}
{{- $root := .root -}}
{{- $volumes := dict -}}
{{- range include "app.ownVolumes" $root | fromJsonArray }}{{ $_ := set $volumes .name . }}{{ end -}}
{{- range $_, $env := .platformEnv -}}
{{- range $env -}}
{{- if eq .name "DATABASE_URL_FILE" -}}
{{- $secret := dict "secretName" (printf "%s-db-app" (include "app.name" $root)) "items" (list (dict "key" "uri" "path" "url")) -}}
{{- $_ := set $volumes "platform-database" (dict "name" "platform-database" "secret" $secret) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- range $where, $c := .containers -}}
{{- range $key, $e := $c.env -}}
{{- if and $e $e.secretFile -}}
{{- $volume := printf "secret-%s" $e.secretFile.name -}}
{{- $_ := set $volumes $volume (dict "name" $volume "secret" (dict "secretName" (printf "%s-%s" (include "app.name" $root) $e.secretFile.name))) -}}
{{- end -}}
{{- end -}}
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
{{- $ephemeral := include "app.ephemeral" $root | int -}}
{{- $byPath := dict -}}
{{- range $name, $c := .containers }}{{ $_ := set $byPath (printf "%scontainers.%s" $where $name) $c }}{{ end -}}
{{- range $name, $c := .initContainers }}{{ $_ := set $byPath (printf "%sinitContainers.%s" $where $name) $c }}{{ end -}}
{{- with pick $root.Values.podSettings "securityContext" "nodeSelector" "tolerations" "terminationGracePeriodSeconds" }}
{{ toYaml . }}
{{- end }}
{{- with .initContainers }}
initContainers:
  {{- range $name, $c := . }}
  - {{ include "app.container" (dict "root" $root "name" $name "config" $c "where" (printf "%sinitContainers.%s" $where $name) "platformEnv" list "ephemeral" $ephemeral) | nindent 4 | trim }}
  {{- end }}
{{- end }}
containers:
  {{- range $name, $c := .containers }}
  - {{ include "app.container" (dict "root" $root "name" $name "config" $c "where" (printf "%scontainers.%s" $where $name) "platformEnv" (index $platformEnv $name | default list) "ephemeral" $ephemeral) | nindent 4 | trim }}
  {{- end }}
volumes:
  {{- include "app.volumes" (dict "root" $root "platformEnv" $platformEnv "containers" $byPath) | trim | nindent 2 }}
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
{{- /* The pods of each version over nodes and zones, as far as there are any: a full node does not stop a pod. */ -}}
{{- $spread := list -}}
{{- if ne .Values.workloadType "CronJob" -}}
{{- $version := eq .Values.workloadType "Rollout" | ternary "rollouts-pod-template-hash" "pod-template-hash" -}}
{{- range list "kubernetes.io/hostname" "topology.kubernetes.io/zone" -}}
{{- $spread = append $spread (dict "maxSkew" 1 "topologyKey" . "whenUnsatisfiable" "ScheduleAnyway" "matchLabelKeys" (list $version)) -}}
{{- end -}}
{{- end -}}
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
  {{- with $pod.affinity }}
  affinity:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with default $spread $pod.topologySpreadConstraints }}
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
