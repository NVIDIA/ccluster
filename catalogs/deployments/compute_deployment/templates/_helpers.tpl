{{- /*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{/* Render a pod's labels or annotations: the chart's own keys in .chart, then each key
     of .caller (podLabels or podAnnotations) the chart does not set. The chart's value
     wins, so a caller cannot move a selector or a key another chart reads. */}}
{{- define "podMetadata" -}}
{{- $merged := .chart -}}
{{- range $key, $value := .caller -}}
{{- if not (hasKey $merged $key) -}}
{{- $_ := set $merged $key (toString $value) -}}
{{- end -}}
{{- end -}}
{{- toYaml $merged -}}
{{- end -}}

{{/* The pod's imagePullSecrets entries: the Secret imagePullSecret creates, then each
     of imagePullSecretNames not already listed; empty when neither is set. A repeated
     name can fail server-side apply, which keys imagePullSecrets by name. */}}
{{- define "imagePullSecrets" -}}
{{- $names := list -}}
{{- if .imagePullSecret -}}
{{- $names = append $names (printf "%s-image-pull-secret" .name) -}}
{{- end -}}
{{- range uniq (concat $names (.imagePullSecretNames | default list)) }}
- name: {{ . | quote }}
{{- end }}
{{- end -}}

{{/* The compute-ssh launcher image: sshInjectorImage when set, otherwise the image built
     from compute-ssh/ with the catalog revision, tagged global.ccluster.imageTag. The cp
     operator sets that tag on every chart from its --catalog-image-tag. */}}
{{- define "sshInjectorImage" -}}
{{- if .Values.sshInjectorImage -}}
{{- .Values.sshInjectorImage -}}
{{- else -}}
{{- $tag := dig "ccluster" "imageTag" "" (.Values.global | default dict) -}}
{{- if not $tag -}}
{{- fail "sshInjectorImage is unset and global.ccluster.imageTag is empty: run the chart through a cp operator with --catalog-image-tag, or set sshInjectorImage" -}}
{{- end -}}
{{- printf "ghcr.io/nvidia/ccluster-compute-ssh:%v" $tag -}}
{{- end -}}
{{- end -}}
