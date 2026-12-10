{{- /*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{/* The Secret the Gateway's authorization service finds by its label; it requires
     "Authorization: Bearer <token>" on requests to the annotated host, and denies every
     request to a host with no such Secret. */}}
{{- define "edge.bearerTokenSecret" -}}
{{- /* Values.Validate checks the token, but callers that skip it, such as the Python SDK,
       reach the template directly. Fail rather than run a deployment no request can
       reach. */ -}}
{{- if not .Values.endpointBearerToken }}
{{- fail "endpointBearerToken is required: the Gateway's authorization service denies every request to a host without one" }}
{{- end }}
{{- $token := toString .Values.endpointBearerToken }}
{{- if regexMatch "[ \t\r\n]" $token }}
{{- fail "endpointBearerToken may not contain a space, tab, CR or LF" }}
{{- end }}
apiVersion: v1
kind: Secret
metadata:
  name: {{ .Values.name }}-bearer-token
  namespace: {{ .Release.Namespace }}
  labels:
    ccluster.nvidia.com/bearer-token: "true"
  annotations:
    ccluster.nvidia.com/host: {{ include "edge.host" . | quote }}
type: Opaque
data:
  token: {{ $token | b64enc | quote }}
{{- end -}}
