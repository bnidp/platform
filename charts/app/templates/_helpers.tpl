{{- /* Derived from chartpack 2.1.0 (Apache-2.0) and changed, see NOTICE. */ -}}

{{/*
The name of the app's objects: <app>, or <app>-pr-<n> for a preview, so that several previews of one
app can live in the same namespace.
*/}}
{{- define "app.name" -}}
{{- $p := .Values.platform -}}
{{- if eq $p.env "preview" -}}
{{- printf "%s-%s" $p.app (regexFind "^pr-[0-9]+" $p.version) -}}
{{- else -}}
{{- $p.app -}}
{{- end -}}
{{- end }}

{{- define "app.image" -}}
{{- $p := .Values.platform -}}
ghcr.io/bnidp/{{ $p.app }}:{{ $p.version }}{{ with $p.digest }}@{{ . }}{{ end }}
{{- end }}

{{- define "app.platformLabels" -}}
platform.bnidp.io/team: {{ .Values.platform.team }}
platform.bnidp.io/env: {{ .Values.platform.env }}
platform.bnidp.io/app: {{ .Values.platform.app }}
{{- end }}

{{/*
Never change these: a selector is immutable, so every app would have to be deleted first.
*/}}
{{- define "app.selectorLabels" -}}
app.kubernetes.io/name: app
app.kubernetes.io/instance: {{ include "app.name" . }}
{{- end }}

{{/*
Metadata of an object: (dict "root" $ "suffix" <optional> "annotations" <optional>)
*/}}
{{- define "app.metadata" -}}
name: {{ include "app.name" .root }}{{ with .suffix }}-{{ . }}{{ end }}
namespace: {{ .root.Release.Namespace }}
labels:
  helm.sh/chart: {{ .root.Chart.Name }}-{{ .root.Chart.Version }}
  app.kubernetes.io/version: {{ .root.Values.platform.version }}
  app.kubernetes.io/managed-by: {{ .root.Release.Service }}
  {{- include "app.selectorLabels" .root | nindent 2 }}
  {{- include "app.platformLabels" .root | nindent 2 }}
{{- with .annotations }}
annotations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end }}

{{/*
The configuration a hook may need is there, and an ExternalSecret has its Secret, before the hook runs.
*/}}
{{- define "app.configWave" -}}
argocd.argoproj.io/sync-wave: "-2"
{{- end }}

{{/*
Replicas of a Rollout or Deployment: (dict "root" $ "workload" <values>). A preview has one. A service in prod has
two unless it says otherwise: while the only pod of an app is replaced on another node, nobody answers.
*/}}
{{- define "app.minReplicas" -}}
{{- $hpa := .root.Values.autoscaling.hpa -}}
{{- if eq .root.Values.platform.env "preview" -}}
1
{{- else if $hpa.enabled -}}
{{- required "autoscaling.hpa.minReplicas is required when the HPA is enabled" $hpa.minReplicas -}}
{{- else -}}
{{- $count := .workload.replicaCount -}}
{{- if kindIs "invalid" $count }}{{ $count = eq .root.Values.platform.env "prod" | ternary 2 1 }}{{ end -}}
{{- $count -}}
{{- end -}}
{{- end }}

{{- define "app.hasHPA" -}}
{{- if and .Values.autoscaling.hpa.enabled (ne .Values.platform.env "preview") -}}
{{- if eq .Values.workloadType "CronJob" -}}
{{- fail "autoscaling.hpa: a CronJob cannot be scaled" -}}
{{- end -}}
true
{{- end -}}
{{- end }}

{{- define "app.hasDatabase" -}}
{{- if kindIs "map" .Values.database.postgres }}true{{ end -}}
{{- end }}

{{/*
PostgreSQL of every database. A change restarts it, so it goes through staging like any other change of
this chart. CI holds it equal to clusters/lab/versions.yaml; how to change both: docs/contracts.md, Versions.
*/}}
{{- define "app.postgresImage" -}}
ghcr.io/cloudnative-pg/postgresql:18.7-minimal-trixie@sha256:f438b123b736732a3632dd6475336f28f5ba6f0ae947f0a857d554b03d4d980d
{{- end }}

{{/*
The environment that `calls` reach: the same one, and staging for a preview, which has no neighbours.
*/}}
{{- define "app.callEnv" -}}
{{- eq .Values.platform.env "preview" | ternary "staging" .Values.platform.env -}}
{{- end }}
