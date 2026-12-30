{{- define "team.repoURL" -}}
https://github.com/bnidp/{{ . }}.git
{{- end }}

{{/* The repository of an entry of `apps`: its own, or the one it shares. */}}
{{- define "team.repository" -}}
{{ .repository | default .name }}
{{- end }}

{{/*
Who may do what follows from the group a person is in, and `role` in the catalog decides the group (kanidm.yaml).
Everything else only names the groups: Argo CD, Kargo with its bridge, Grafana and vmauth.
*/}}
{{- define "team.group" -}}
{{ .Values.team }}@idm.lab.localhost
{{- end }}

{{- define "team.viewerGroup" -}}
{{ .Values.team }}-viewers@idm.lab.localhost
{{- end }}

{{- define "team.labels" -}}
platform.bnidp.io/team: {{ .Values.team }}
{{- end }}

{{/*
The namespaced kinds charts/app renders. The deployer Role and the AppProject whitelist are built
from this one list, so Argo CD cannot be made to apply anything the chart does not produce.
*/}}
{{- define "team.appKinds" -}}
- {group: "", resource: configmaps, kind: ConfigMap}
- {group: "", resource: persistentvolumeclaims, kind: PersistentVolumeClaim}
- {group: "", resource: serviceaccounts, kind: ServiceAccount}
- {group: "", resource: services, kind: Service}
- {group: apps, resource: deployments, kind: Deployment}
- {group: argoproj.io, resource: rollouts, kind: Rollout}
- {group: autoscaling, resource: horizontalpodautoscalers, kind: HorizontalPodAutoscaler}
- {group: batch, resource: cronjobs, kind: CronJob}
- {group: batch, resource: jobs, kind: Job}
- {group: cilium.io, resource: ciliumnetworkpolicies, kind: CiliumNetworkPolicy}
- {group: external-secrets.io, resource: externalsecrets, kind: ExternalSecret}
- {group: gateway.networking.k8s.io, resource: httproutes, kind: HTTPRoute}
- {group: policy, resource: poddisruptionbudgets, kind: PodDisruptionBudget}
- {group: postgresql.cnpg.io, resource: clusters, kind: Cluster}
{{- end }}
