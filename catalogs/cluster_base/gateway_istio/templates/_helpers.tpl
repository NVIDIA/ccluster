{{- /*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{/* The bearer-authz image: bearerAuthz.image, or the one tagged
     global.ccluster.imageTag. See DESIGN.md §4. */}}
{{- define "bearerAuthzImage" -}}
{{- if .Values.bearerAuthz.image -}}
{{- .Values.bearerAuthz.image -}}
{{- else -}}
{{- $tag := dig "ccluster" "imageTag" "" (.Values.global | default dict) -}}
{{- printf "ghcr.io/nvidia/ccluster-bearer-authz:%v" (required "bearerAuthz.image is unset and global.ccluster.imageTag is empty: run the chart through a cp operator with --catalog-image-tag, or set bearerAuthz.image" $tag) -}}
{{- end -}}
{{- end -}}
