/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package v2 is a read-only partial mirror of scheduling.run.ai/v2 Queues.
// KAI owns this API and its CRD; CCluster publishes it only through Argo CD.
// +kubebuilder:object:generate=true
// +groupName=scheduling.run.ai
package v2

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	GroupVersion  = schema.GroupVersion{Group: "scheduling.run.ai", Version: "v2"}
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		s.AddKnownTypes(GroupVersion, &Queue{}, &QueueList{})
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})
	AddToScheme = SchemeBuilder.AddToScheme
)

// Queue models the configuration the quota publisher verifies. Never write it.
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
type Queue struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              QueueSpec `json:"spec,omitempty"`
}

type QueueSpec struct {
	DisplayName string                   `json:"displayName,omitempty"`
	ParentQueue string                   `json:"parentQueue,omitempty"`
	Resources   map[string]ResourceQuota `json:"resources,omitempty"`
}

type ResourceQuota struct {
	Quota           float64 `json:"quota"`
	Limit           float64 `json:"limit"`
	OverQuotaWeight float64 `json:"overQuotaWeight,omitempty"`
}

// +kubebuilder:object:root=true
type QueueList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Queue `json:"items"`
}
