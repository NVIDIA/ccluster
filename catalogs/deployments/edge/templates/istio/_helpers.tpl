{{- /*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{- /* istiod's Gateway API implementation. */ -}}

{{/* istiod takes the upstream protocol from appProtocol, at the Gateway and at a meshed
     pod's sidecar, and its protocol sniffing does not recognise gRPC. */}}
{{- define "edge.istio.appProtocol" -}}
{{- ternary "grpc" "http" (eq (.Values.backendProtocol | default "HTTP") "GRPC") -}}
{{- end -}}

{{/* istio_requests_total that the Gateway reports for the Service. It keeps
     destination_service_name and destination_service_namespace while the Service has no
     endpoints, when the Gateway answers 503 with response_flags UH. A gateway reports as
     reporter="source", from its own namespace; the filter on both leaves out what a
     meshed client or the deployment's own sidecar reports, so only requests through the
     shared Gateway count, as only requests through the Ingress did before. Requests the
     Gateway's authorization service denied carry response_flags UAEX and are left out,
     so a client without the bearer token can neither wake the deployment nor keep it
     running. The envoy-stats PodMonitor of catalogs/cluster_base/kube_prometheus_stack
     scrapes the metric from the Gateway's pods.

     rate() misses the request that creates a series, since the series starts at 1: the
     first 503 UH a Gateway pod answers for the Service is one (NVIDIA/ccluster#401). The
     second term counts a series that exists now but not one window ago, only on a
     Gateway pod Prometheus already saw one window ago or that started within the window,
     so lost history or a failed scrape does not make old series look new and wake every
     deployment scaled to zero. */}}
{{- define "edge.istio.activationQuery" -}}
{{- $window := 300 -}}
{{- $requests := printf `istio_requests_total{
      reporter="source",
      source_workload_namespace="gateway-system",
      destination_service_namespace="%s",
      destination_service_name="%s",
      response_flags!~".*UAEX.*"
    }` .Release.Namespace .Values.name -}}
{{- $uptime := `envoy_server_uptime{namespace="gateway-system"}` -}}
(
  sum(rate({{ $requests }}[{{ $window }}s]))
  or on() vector(0)
)
+
(
  count(
    ({{ $requests }} unless {{ $requests }} offset {{ $window }}s)
    and on(pod)
    (({{ $uptime }} < {{ $window }}) or ({{ $uptime }} offset {{ $window }}s))
  )
  or on() vector(0)
)
{{- end -}}

{{/* A DestinationRule on the Service, with a consistent-hash policy only under
     sessionAffinity. It is always rendered, so toggling sessionAffinity changes only this
     policy; without one it changes no routing. */}}
{{- define "edge.istio.sessionAffinity" -}}
apiVersion: networking.istio.io/v1
kind: DestinationRule
metadata:
  name: {{ .Values.name | quote }}
  namespace: {{ .Release.Namespace }}
  labels:
    platform.centml.ai/deployment-id: "{{ .Values.deploymentId }}"
spec:
  host: {{ .Values.name }}.{{ .Release.Namespace }}.svc.cluster.local
  {{- if .Values.sessionAffinity }}
  trafficPolicy:
    loadBalancer:
      # Pin locality LB to off so the consistent-hash invariant stays
      # self-contained: if the mesh-level default is ever flipped on,
      # Gateway replicas in different zones would build different endpoint
      # rings and the same X-Session-Id could route to different pods.
      localityLbSetting:
        enabled: false
      # Field is `consistentHash` (not `consistentHashLB` — the type name);
      # wrong name is silently dropped.
      consistentHash:
        httpHeaderName: "X-Session-Id"
  # outlierDetection deliberately omitted: it silently enables Istio
  # locality-aware routing (istio/istio#41674, #48084), which breaks
  # consistent hash across multi-zone Gateway replicas. Pod health is
  # handled by the rollout's readinessProbe + endpoints controller.
  {{- end }}
{{- end -}}
