/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Condition types the Gateway controller sets, as Gateway API defines them.
const (
	// ConditionAccepted is True on a Gateway whose configuration the controller accepts,
	// on a ListenerSet the parent Gateway admits, and on a listener the controller serves.
	ConditionAccepted = "Accepted"
	// ListenerConditionConflicted is True when a listener shares its port and hostname
	// with a listener that takes precedence, such as one on an older ListenerSet.
	ListenerConditionConflicted = "Conflicted"
)

// ListenerSet adds listeners to a parent Gateway from the ListenerSet's own namespace.
// The Gateway admits it through spec.allowedListeners.
//
// Partial: only the fields that tell which hostnames a namespace serves are declared.
// Read-only use; writing an object read into this type back would delete the rest.
//
// See https://gateway-api.sigs.k8s.io/reference/spec/#listenerset for the full API.
//
// +kubebuilder:object:root=true
type ListenerSet struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ListenerSetSpec   `json:"spec,omitempty"`
	Status ListenerSetStatus `json:"status,omitempty"`
}

// ListenerSetSpec is the parent Gateway and the listeners added to it.
type ListenerSetSpec struct {
	// parentRef is the Gateway the listeners attach to.
	ParentRef ParentGatewayReference `json:"parentRef"`

	// listeners are the listeners added to the parent Gateway.
	Listeners []ListenerEntry `json:"listeners,omitempty"`
}

// ParentGatewayReference names a ListenerSet's parent Gateway.
type ParentGatewayReference struct {
	// group is the parent's API group. The CRD defaults it to gateway.networking.k8s.io,
	// so a stored object always has it.
	Group string `json:"group,omitempty"`

	// kind is the parent's kind. The CRD defaults it to Gateway, so a stored object always
	// has it.
	Kind string `json:"kind,omitempty"`

	// name is the parent's name.
	Name string `json:"name"`

	// namespace is the parent's namespace. Unset means the ListenerSet's own.
	Namespace *string `json:"namespace,omitempty"`
}

// ListenerEntry is one listener of a ListenerSet.
type ListenerEntry struct {
	// name identifies the listener within the ListenerSet and in its status.
	Name string `json:"name"`

	// hostname is the host the listener matches. Unset matches every host.
	Hostname *string `json:"hostname,omitempty"`

	// port is the network port the listener receives on.
	Port int32 `json:"port"`
}

// ListenerSetStatus is what the Gateway controller reports on a ListenerSet.
type ListenerSetStatus struct {
	// conditions are the ListenerSet's own conditions, such as Accepted.
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// listeners are the per-listener statuses, matched to spec.listeners by name.
	Listeners []ListenerEntryStatus `json:"listeners,omitempty"`
}

// ListenerEntryStatus is the status of one listener of a ListenerSet.
type ListenerEntryStatus struct {
	// name is the listener's name in spec.listeners.
	Name string `json:"name"`

	// conditions are the listener's conditions, such as Accepted and Conflicted.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
