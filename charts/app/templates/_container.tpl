{{- /* Derived from chartpack 2.1.0 (Apache-2.0) and changed, see NOTICE. */ -}}

{{/*
Ports of container `app`, as JSON. An HTTP service always has http and metrics (docs/contracts.md).
*/}}
{{- define "app.ports" -}}
{{- $ports := deepCopy (default dict .Values.containers.app.ports) -}}
{{- if eq .Values.workloadType "Rollout" -}}
{{- $ports = merge $ports (dict "http" (dict "port" 8080) "metrics" (dict "port" 9090)) -}}
{{- end -}}
{{- toJson $ports -}}
{{- end }}

{{/*
Probes of container `app`, as JSON. A probe that says only how often still asks the default endpoint. The
startup probe asks what liveness asks: every second, so that a fast app is not held up, and for two minutes,
in which a slow one is not restarted.
*/}}
{{- define "app.healthChecks" -}}
{{- $checks := deepCopy (default dict .Values.containers.app.healthChecks) -}}
{{- if eq .Values.workloadType "Rollout" -}}
{{- range $name, $path := dict "liveness" "/healthz" "readiness" "/readyz" -}}
{{- $check := default dict (index $checks $name) -}}
{{- if not (pick $check "httpGet" "tcpSocket" "grpc" "exec") -}}
{{- $check = merge $check (dict "httpGet" (dict "path" $path "port" "http")) -}}
{{- end -}}
{{- $_ := set $checks $name $check -}}
{{- end -}}
{{- end -}}
{{- with pick (default dict $checks.liveness) "httpGet" "tcpSocket" "grpc" "exec" -}}
{{- $startup := default (dict "periodSeconds" 1 "failureThreshold" 120) $checks.startup -}}
{{- if not (pick $startup "httpGet" "tcpSocket" "grpc" "exec") -}}
{{- $_ := set $checks "startup" (merge $startup .) -}}
{{- end -}}
{{- end -}}
{{- toJson $checks -}}
{{- end }}

{{/*
Resources of a container: (dict "config" <values> "ephemeral" <MiB of the pod's emptyDirs>)
Memory is stated once: it cannot be throttled, and a pod that uses more than it requested is the first to be
killed when the node runs short. CPU has no limit: one only throttles.
*/}}
{{- define "app.resources" -}}
{{- $r := default dict .config.resources -}}
{{- /* What the kubelet keeps of a container's logs, 5 files of 10 MiB, and the emptyDirs of the pod. */ -}}
{{- $disk := printf "%dMi" (add 64 .ephemeral) -}}
{{- $both := dict "memory" ($r.memory | default "256Mi") "ephemeral-storage" $disk -}}
requests:
  {{- toYaml (merge (dict "cpu" ($r.cpu | default "50m")) $both) | nindent 2 }}
limits:
  {{- toYaml $both | nindent 2 }}
{{- end }}

{{/*
The object name of an entry of config.configMaps, config.externalSecrets or persistence:
(dict "root" $ "kind" <path below> "name" <entry> "where" <for the message>)
*/}}
{{- define "app.reference" -}}
{{- $entries := dict "config.configMaps" .root.Values.config.configMaps "config.externalSecrets" .root.Values.config.externalSecrets "persistence" .root.Values.persistence -}}
{{- if not (index $entries .kind | default dict | dig .name nil) -}}
{{- fail (printf "%s: %q is not in %s" .where .name .kind) -}}
{{- end -}}
{{- include "app.name" .root }}-{{ .name -}}
{{- end }}

{{/*
Variables the platform sets, as a JSON list: the database for the app and its hooks, and with "calls" the
URLs of the apps it calls, and where its spans go: (dict "root" $ "calls" <bool>)
*/}}
{{- define "app.platformEnv" -}}
{{- $root := .root -}}
{{- $env := list -}}
{{- if include "app.hasDatabase" $root -}}
{{- $env = append $env (dict "name" "DATABASE_URL_FILE" "value" "/run/database/url") -}}
{{- end -}}
{{- if .calls -}}
{{- range $root.Values.calls -}}
{{- /* The stable Service: during a canary other apps keep calling the version that is proven. */ -}}
{{- $url := printf "http://%s-stable.%s-%s.svc" (base .) (dir .) (include "app.callEnv" $root) -}}
{{- $env = append $env (dict "name" (printf "%s_URL" (base . | upper | replace "-" "_")) "value" $url) -}}
{{- end -}}
{{- $env = concat $env (include "app.traceEnv" $root | fromJsonArray) -}}
{{- end -}}
{{- toJson $env -}}
{{- end }}

{{/*
What every SDK of OpenTelemetry reads by itself, as a JSON list; an app without one sends nothing. Spans only: metrics are
scraped and logs collected. The collector believes nothing that an app says about itself, but wants the UID of its pod.
Every span is sent, also when a caller says that its trace is not kept: the collector decides. Of the context only the IDs
go along with a call, because the next app may be another team's.
*/}}
{{- define "app.traceEnv" -}}
{{- $env := list (dict "name" "K8S_POD_UID" "valueFrom" (dict "fieldRef" (dict "fieldPath" "metadata.uid"))) -}}
{{- range $name, $value := dict
  "OTEL_EXPORTER_OTLP_ENDPOINT" "http://collector.victoria-traces-system.svc:4318"
  "OTEL_EXPORTER_OTLP_PROTOCOL" "http/protobuf"
  "OTEL_LOGS_EXPORTER" "none"
  "OTEL_METRICS_EXPORTER" "none"
  "OTEL_PROPAGATORS" "tracecontext"
  "OTEL_RESOURCE_ATTRIBUTES" (printf "k8s.pod.uid=$(K8S_POD_UID),service.version=%s" .Values.platform.version)
  "OTEL_TRACES_SAMPLER" "always_on" -}}
{{- $env = append $env (dict "name" $name "value" $value) -}}
{{- end -}}
{{- toJson $env -}}
{{- end }}

{{/*
One container: (dict "root" $ "name" <name> "config" <values> "where" <for messages> "platformEnv" <list>
"ephemeral" <MiB of the pod's emptyDirs>)
*/}}
{{- define "app.container" -}}
{{- $root := .root -}}
{{- $c := .config -}}
{{- $where := .where -}}
{{- $env := .platformEnv -}}
{{- $envFrom := list -}}
{{- $mounts := list -}}
{{- range .platformEnv -}}
{{- range $name := list .name (trimSuffix "_FILE" .name) (printf "%s_FILE" .name) -}}
{{- if index (default dict $c.env) $name -}}
{{- fail (printf "%s.env.%s: the platform sets this variable; remove it" $where $name) -}}
{{- end -}}
{{- end -}}
{{- if eq .name "DATABASE_URL_FILE" -}}
{{- $mounts = append $mounts (dict "name" "platform-database" "mountPath" "/run/database" "readOnly" true) -}}
{{- end -}}
{{- end -}}
{{- $secretFiles := dict -}}
{{- range $key, $e := $c.env -}}
{{- $where := printf "%s.env.%s" $where $key -}}
{{- if not $e -}}
{{- /* null in values-<env>.yaml takes a variable out again */ -}}
{{- else if hasKey $e "value" -}}
{{- $env = append $env (dict "name" $key "value" $e.value) -}}
{{- else if $e.configMapRef -}}
{{- $name := include "app.reference" (dict "root" $root "kind" "config.configMaps" "name" $e.configMapRef.name "where" $where) -}}
{{- $envFrom = append $envFrom (dict "configMapRef" (dict "name" $name)) -}}
{{- else if $e.secretFile -}}
{{- $_ := include "app.reference" (dict "root" $root "kind" "config.externalSecrets" "name" $e.secretFile.name "where" $where) -}}
{{- $env = append $env (dict "name" (printf "%s_FILE" $key) "value" (printf "/run/secrets/%s/%s" $e.secretFile.name $e.secretFile.key)) -}}
{{- $_ := set $secretFiles $e.secretFile.name true -}}
{{- else -}}
{{- $from := deepCopy $e.valueFrom -}}
{{- with $from.configMapKeyRef -}}
{{- $_ := set . "name" (include "app.reference" (dict "root" $root "kind" "config.configMaps" "name" .name "where" $where)) -}}
{{- end -}}
{{- $env = append $env (dict "name" $key "valueFrom" $from) -}}
{{- end -}}
{{- end -}}
{{- range $name, $_ := $secretFiles -}}
{{- $mounts = append $mounts (dict "name" (printf "secret-%s" $name) "mountPath" (printf "/run/secrets/%s" $name) "readOnly" true) -}}
{{- end -}}
{{- $hasTmp := false -}}
{{- range $c.mounts -}}
{{- $volume := .volume -}}
{{- if .configMap }}{{ $volume = printf "configmap-%s" .configMap }}{{ end -}}
{{- if .secret }}{{ $volume = printf "secret-%s" .secret }}{{ end -}}
{{- if .persistence }}{{ $volume = printf "persistence-%s" .persistence }}{{ end -}}
{{- $mounts = append $mounts (merge (dict "name" $volume "mountPath" .path) (pick . "readOnly" "subPath")) -}}
{{- if eq .path "/tmp" }}{{ $hasTmp = true }}{{ end -}}
{{- end -}}
{{- /* The root filesystem is read-only. */ -}}
{{- if not $hasTmp }}{{ $mounts = append $mounts (dict "name" "tmp" "mountPath" "/tmp") }}{{ end -}}
{{- /* What Pod Security `restricted` demands of every container. */ -}}
{{- $security := merge (deepCopy (default dict $c.securityContext)) (dict "allowPrivilegeEscalation" false "readOnlyRootFilesystem" true "capabilities" (dict "drop" (list "ALL"))) -}}
name: {{ .name }}
image: {{ default (include "app.image" $root) $c.image }}
imagePullPolicy: IfNotPresent
{{- with pick $c "command" "args" "workingDir" "restartPolicy" "lifecycle" }}
{{ toYaml . }}
{{- end }}
resources:
  {{- include "app.resources" . | nindent 2 }}
securityContext:
  {{- toYaml $security | nindent 2 }}
{{- with $c.ports }}
ports:
  {{- range $name, $port := . }}
  - name: {{ $name }}
    containerPort: {{ $port.port }}
    protocol: {{ default "TCP" $port.protocol }}
  {{- end }}
{{- end }}
{{- with $env }}
env:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $envFrom }}
envFrom:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- range $check, $probe := $c.healthChecks }}
{{- if not (pick $probe "httpGet" "tcpSocket" "grpc" "exec") }}
{{- fail (printf "%s.healthChecks.%s: say what to ask: httpGet, tcpSocket, grpc or exec" $where $check) }}
{{- end }}
{{ $check }}Probe:
  {{- toYaml $probe | nindent 2 }}
{{- end }}
volumeMounts:
  {{- toYaml $mounts | nindent 2 }}
{{- end }}
