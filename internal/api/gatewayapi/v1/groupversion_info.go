/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package v1 contains a partial mirror of Gateway API's gateway.networking.k8s.io/v1 API,
// covering only the ListenerSet fields the bearer-authz service reads and the Gateway
// status the ip operator's gateway_istio Verifier reads.
//
// The gateway_api component installs the CRDs. As with internal/api/argocd/v1alpha1,
// unstructured.Unstructured would cost compile-time checking of the field names, and the
// mirror lives under internal/api/ so that `make manifests` does not generate a CRD for it.
// AddToScheme registers Gateway, which the ip operator reads through its typed client.
// bearer-authz reads ListenerSets through a dynamic informer, so ListenerSet is not
// registered.
//
// +kubebuilder:object:generate=true
// +groupName=gateway.networking.k8s.io
package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the API group and version of the mirrored types.
	GroupVersion = schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1"}

	// SchemeBuilder is used to add go types to the GroupVersionKind scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)

	// AddToScheme adds the registered types in this group-version to the given scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

func addKnownTypes(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion, &Gateway{}, &GatewayList{})
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}

// GatewayKind is the kind of a Gateway, the parent a ListenerSet attaches to.
const GatewayKind = "Gateway"
