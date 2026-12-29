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
Probes of container `app`, as JSON. A probe that says only how often still asks the default endpoint.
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
{{- toJson $checks -}}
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
URLs of the apps it calls: (dict "root" $ "calls" <bool>)
*/}}
{{- define "app.platformEnv" -}}
{{- $root := .root -}}
{{- $env := list -}}
{{- if include "app.hasDatabase" $root -}}
{{- $env = append $env (dict "name" "DATABASE_URL" "valueFrom" (dict "secretKeyRef" (dict "name" (printf "%s-db-app" (include "app.name" $root)) "key" "uri"))) -}}
{{- end -}}
{{- if .calls -}}
{{- range $root.Values.calls -}}
{{- /* The stable Service: during a canary other apps keep calling the version that is proven. */ -}}
{{- $url := printf "http://%s-stable.%s-%s.svc" (base .) (dir .) (include "app.callEnv" $root) -}}
{{- $env = append $env (dict "name" (printf "%s_URL" (base . | upper | replace "-" "_")) "value" $url) -}}
{{- end -}}
{{- end -}}
{{- toJson $env -}}
{{- end }}

{{/*
One container: (dict "root" $ "name" <name> "config" <values> "where" <for messages> "platformEnv" <list>)
*/}}
{{- define "app.container" -}}
{{- $root := .root -}}
{{- $c := .config -}}
{{- $where := .where -}}
{{- $env := .platformEnv -}}
{{- $envFrom := list -}}
{{- range .platformEnv -}}
{{- if index (default dict $c.env) .name -}}
{{- fail (printf "%s.env.%s: the platform sets this variable, because of `database` or `calls`; remove it" $where .name) -}}
{{- end -}}
{{- end -}}
{{- range $key, $e := $c.env -}}
{{- $where := printf "%s.env.%s" $where $key -}}
{{- if not $e -}}
{{- /* null in values-<env>.yaml takes a variable out again */ -}}
{{- else if hasKey $e "value" -}}
{{- $env = append $env (dict "name" $key "value" $e.value) -}}
{{- else if $e.configMapRef -}}
{{- $name := include "app.reference" (dict "root" $root "kind" "config.configMaps" "name" $e.configMapRef.name "where" $where) -}}
{{- $envFrom = append $envFrom (dict "configMapRef" (dict "name" $name)) -}}
{{- else if $e.secretRef -}}
{{- $name := include "app.reference" (dict "root" $root "kind" "config.externalSecrets" "name" $e.secretRef.name "where" $where) -}}
{{- $envFrom = append $envFrom (dict "secretRef" (dict "name" $name)) -}}
{{- else -}}
{{- $from := deepCopy $e.valueFrom -}}
{{- with $from.configMapKeyRef -}}
{{- $_ := set . "name" (include "app.reference" (dict "root" $root "kind" "config.configMaps" "name" .name "where" $where)) -}}
{{- end -}}
{{- with $from.secretKeyRef -}}
{{- $_ := set . "name" (include "app.reference" (dict "root" $root "kind" "config.externalSecrets" "name" .name "where" $where)) -}}
{{- end -}}
{{- $env = append $env (dict "name" $key "valueFrom" $from) -}}
{{- end -}}
{{- end -}}
{{- $mounts := list -}}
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
{{- with pick $c "command" "args" "workingDir" "restartPolicy" "lifecycle" "resources" }}
{{ toYaml . }}
{{- end }}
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
{{ $check }}Probe:
  {{- toYaml $probe | nindent 2 }}
{{- end }}
volumeMounts:
  {{- toYaml $mounts | nindent 2 }}
{{- end }}
