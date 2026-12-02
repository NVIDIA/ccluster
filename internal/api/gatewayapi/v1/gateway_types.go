/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ConditionProgrammed is True on a Gateway whose data plane the controller has set up.
// What that covers is up to the controller.
const ConditionProgrammed = "Programmed"

// Gateway is a set of listeners that the controller of its GatewayClass serves.
//
// Partial: only the status conditions are declared. Read-only use; writing an object read
// into this type back would delete the rest.
//
// See https://gateway-api.sigs.k8s.io/reference/spec/#gateway for the full API.
//
// +kubebuilder:object:root=true
type Gateway struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Status GatewayStatus `json:"status,omitempty"`
}

// GatewayStatus is what the Gateway controller reports on a Gateway.
type GatewayStatus struct {
	// conditions are the Gateway's own conditions, such as ConditionAccepted and
	// ConditionProgrammed. The CRD defaults both to Unknown with reason Pending until a
	// controller writes them.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// GatewayList is a list of Gateways.
//
// +kubebuilder:object:root=true
type GatewayList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Gateway `json:"items"`
}
