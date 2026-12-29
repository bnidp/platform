{{/*
The release name is the name of every resource: <app> for staging and prod, <app>-pr-<n> for a
preview, so that several previews of one app can live in the same namespace.
*/}}
{{- define "app.name" -}}
{{- .Release.Name -}}
{{- end }}

{{- define "app.imageTag" -}}
{{- if eq .Values.platform.env "preview" -}}
{{- .Values.platform.version -}}
{{- else -}}
{{- printf "%s@%s" .Values.platform.version .Values.platform.digest -}}
{{- end -}}
{{- end }}

{{- define "app.expectedHost" -}}
{{- $name := include "app.name" . -}}
{{- if eq .Values.platform.env "staging" -}}
{{- printf "%s-staging.lab.localhost" $name -}}
{{- else -}}
{{- printf "%s.lab.localhost" $name -}}
{{- end -}}
{{- end }}

{{/*
Selector of the pods of this release, the same labels chartpack puts on its pods.
*/}}
{{- define "app.podSelector" -}}
app.kubernetes.io/instance: {{ .Release.Name }}
platform.bnidp.io/app: {{ .Values.platform.app }}
{{- end }}
