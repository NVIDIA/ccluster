/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CCLGPUQuotaSpec defines one independently published GPU budget.
// +kubebuilder:title=CCLGPUQuotaSpec
type CCLGPUQuotaSpec struct {
	// infraPlaneRef names a registration in this namespace and is immutable.
	// Replacing the registration under that name changes the deployment destination.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="infraPlaneRef is immutable"
	InfraPlaneRef LocalObjectReference `json:"infraPlaneRef"`
	// displayName is an optional, editable label. It need not be unique.
	// If omitted, the resource name is used. Renaming preserves the Queue identity.
	// +optional
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName,omitempty"`
	// gpuLimit sets both KAI GPU quota and limit: -1 is unlimited, 0 admits no GPUs,
	// and a positive integer caps aggregate allocation. CPU and memory are unlimited.
	// A decrease does not immediately evict running Pods. This initial publisher
	// supports whole GPUs in a single default scheduling shard, not MIG or DRA.
	// +required
	// +kubebuilder:validation:Minimum=-1
	// +kubebuilder:validation:Maximum=2147483647
	GPULimit int64 `json:"gpuLimit"`
	// acceptingNewWorkloads defaults to true and records retirement intent.
	// False sets Retired=True without changing the Queue, GPU limit or running Pods.
	// Workload assignment is not supported in this release, so this field does not
	// yet admit or reject workloads. Once assignment is supported, false is intended
	// to prevent additional workloads from using the quota while allowing workloads
	// already assigned to it to continue using it.
	// +optional
	// +kubebuilder:default=true
	AcceptingNewWorkloads *bool `json:"acceptingNewWorkloads,omitempty"`
}

// CCLGPUQuotaStatus reports publication of the current desired configuration.
// +kubebuilder:title=CCLGPUQuotaStatus
type CCLGPUQuotaStatus struct {
	// observedGeneration is the quota generation evaluated by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// componentSetName identifies the managed CCLComponentSet in this namespace.
	// +optional
	ComponentSetName string `json:"componentSetName,omitempty"`
	// queueName is the UID-derived, cluster-scoped KAI Queue name. It is not a
	// supported manual binding API: durable workload references are a later feature.
	// +optional
	QueueName string `json:"queueName,omitempty"`
	// conditions include Ready, Retired and CleanupSkipped. Ready reports successful
	// publication of the current policy through the owned CCLComponentSet. It does
	// not promise scheduler availability, GPU capacity or a reservation.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

const (
	CCLGPUQuotaConditionCleanupSkipped = "CleanupSkipped"
	CCLGPUQuotaConditionReady          = "Ready"
	CCLGPUQuotaConditionRetired        = "Retired"

	CCLGPUQuotaReasonReady                 = "Ready"
	CCLGPUQuotaReasonPublishing            = "Publishing"
	CCLGPUQuotaReasonInfraPlaneNotFound    = "InfraPlaneNotFound"
	CCLGPUQuotaReasonInfraPlaneUnavailable = "InfraPlaneUnavailable"
	CCLGPUQuotaReasonComponentSetConflict  = "ComponentSetConflict"
	CCLGPUQuotaReasonDependencyUnavailable = "DependencyUnavailable"
	CCLGPUQuotaReasonUnsupportedTopology   = "UnsupportedTopology"
	CCLGPUQuotaReasonAccessDenied          = "AccessDenied"
	CCLGPUQuotaReasonClusterUnreachable    = "ClusterUnreachable"
	CCLGPUQuotaReasonDeleting              = "Deleting"
	CCLGPUQuotaReasonCleanupBlocked        = "CleanupBlocked"
	CCLGPUQuotaReasonCleanupSkipped        = "CleanupSkipped"
	CCLGPUQuotaReasonRetired               = "Retired"
	CCLGPUQuotaReasonActive                = "Active"
)

// CCLGPUQuota publishes one standalone KAI Queue through Argo CD. It is a
// publisher foundation: this release does not accept workload quota references,
// implement use grants, or support manually binding workloads to its Queues.
//
// +genclient
// +resourceName=cclgpuquotas
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=cclgpuquotas,shortName=cclgq
// +kubebuilder:printcolumn:name="Display",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="GPUs",type=integer,JSONPath=`.spec.gpuLimit`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type CCLGPUQuota struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`
	// +required
	Spec CCLGPUQuotaSpec `json:"spec"`
	// +optional
	Status CCLGPUQuotaStatus `json:"status,omitzero"`
}

// CCLGPUQuotaList contains a list of CCLGPUQuota.
// +kubebuilder:object:root=true
type CCLGPUQuotaList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []CCLGPUQuota `json:"items"`
}
