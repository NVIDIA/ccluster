/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package v1 contains a partial mirror of Gateway API's gateway.networking.k8s.io/v1 API,
// covering only the ListenerSet fields the bearer-authz service reads.
//
// The gateway_api component installs the CRDs. As with internal/api/argocd/v1alpha1,
// unstructured.Unstructured would cost compile-time checking of the field names, and the
// mirror lives under internal/api/ so that `make manifests` does not generate a CRD for it.
// bearer-authz reads ListenerSets through a dynamic informer, so the package registers no
// scheme; add one with the first typed client that needs it.
//
// +kubebuilder:object:generate=true
// +groupName=gateway.networking.k8s.io
package v1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the API group and version of the mirrored types.
var GroupVersion = schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1"}

// GatewayKind is the kind of a Gateway, the parent a ListenerSet attaches to.
const GatewayKind = "Gateway"
