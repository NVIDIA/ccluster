{{- /*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{- /*
Every template here reads the including chart's values: deployments.Endpoint holds the
keys only this library reads, and the rest, such as name and containerPort, are the
chart's own.

What differs between Gateway implementations lives in templates/<implementation>/, which
defines the same edge.<implementation>.* templates for each. The edge.* templates below pick
the implementation's, so an including chart never names one.
*/ -}}

{{/* Every object that serves the deployment through the shared Gateway: the listener and
     its route, and the bearer token Secret. A chart renders them all from one template,
     so it cannot leave one out. */}}
{{- define "edge.objects" -}}
{{ include "edge.listener" . }}
---
{{ include "edge.bearerTokenSecret" . }}
{{- end -}}

{{/* The host the deployment serves: deploymentUrl, or <name>.gateway.<domain>, under the
     *.gateway.<domain> record the control plane publishes for the shared Gateway. */}}
{{- define "edge.host" -}}
{{- default (printf "%s.gateway.%s" .Values.name .Values.domain) .Values.deploymentUrl -}}
{{- end -}}

{{/* The Gateway implementation to render for, istio when unset; fails on one with no
     templates here. A null in the values removes the chart's default, so the default is
     repeated here. */}}
{{- define "edge.gatewayImplementation" -}}
{{- $implementation := .Values.gatewayImplementation | default "istio" | toString -}}
{{- if not (has $implementation (list "istio")) -}}
{{- fail (printf "gatewayImplementation %q is not supported; the chart supports istio" $implementation) -}}
{{- end -}}
{{- $implementation -}}
{{- end -}}

{{/* The appProtocol of the Service port the HTTPRoute targets. */}}
{{- define "edge.appProtocol" -}}
{{- include (printf "edge.%s.appProtocol" (include "edge.gatewayImplementation" .)) . -}}
{{- end -}}

{{/* The PromQL request rate that wakes a deployment scaled to zero: what the Gateway
     reports for the Service while it has no endpoints. */}}
{{- define "edge.activationQuery" -}}
{{- include (printf "edge.%s.activationQuery" (include "edge.gatewayImplementation" .)) . -}}
{{- end -}}

{{/* The objects that route requests carrying the same X-Session-Id header to the same
     pod when sessionAffinity is set. */}}
{{- define "edge.sessionAffinity" -}}
{{- include (printf "edge.%s.sessionAffinity" (include "edge.gatewayImplementation" .)) . -}}
{{- end -}}
