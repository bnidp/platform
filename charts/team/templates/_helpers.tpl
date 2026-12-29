{{- define "team.repoURL" -}}
https://github.com/bnidp/{{ . }}.git
{{- end }}

{{- define "team.group" -}}
{{ .Values.team }}@idm.lab.localhost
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
- {group: "", resource: serviceaccounts, kind: ServiceAccount}
- {group: "", resource: services, kind: Service}
- {group: argoproj.io, resource: rollouts, kind: Rollout}
- {group: autoscaling, resource: horizontalpodautoscalers, kind: HorizontalPodAutoscaler}
- {group: cilium.io, resource: ciliumnetworkpolicies, kind: CiliumNetworkPolicy}
- {group: external-secrets.io, resource: externalsecrets, kind: ExternalSecret}
- {group: gateway.networking.k8s.io, resource: httproutes, kind: HTTPRoute}
- {group: monitoring.coreos.com, resource: servicemonitors, kind: ServiceMonitor}
- {group: policy, resource: poddisruptionbudgets, kind: PodDisruptionBudget}
{{- end }}
