/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterIssuer is a cert-manager issuer that Certificates in any namespace can request,
// such as the acme-ca issuer catalogs/cluster_base/final_stack renders.
//
// Partial and read-only: it declares only the spec fields the infra-plane operator reads,
// so writing a ClusterIssuer read into this type back would delete the rest of its issuer
// configuration. The operator only reads it.
//
// See https://cert-manager.io/docs/reference/api-docs/#cert-manager.io/v1.ClusterIssuer
// for the full API.
//
// +kubebuilder:object:root=true
type ClusterIssuer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   IssuerSpec   `json:"spec,omitempty"`
	Status IssuerStatus `json:"status,omitempty"`
}

// IssuerSpec is the part of an issuer's configuration the operator reads.
type IssuerSpec struct {
	// acme configures an ACME issuer, such as one for Let's Encrypt. It is nil for any
	// other kind of issuer.
	ACME *ACMEIssuer `json:"acme,omitempty"`
}

// ACMEIssuer is the part of an ACME issuer's configuration the operator reads.
type ACMEIssuer struct {
	// solvers are how the issuer answers the ACME server's challenges, tried in order of
	// their selectors.
	Solvers []ACMEChallengeSolver `json:"solvers,omitempty"`
}

// ACMEChallengeSolver is one way of answering ACME challenges. Exactly one of its solver
// fields is set; only HTTP01 is declared here.
type ACMEChallengeSolver struct {
	// http01 answers HTTP-01 challenges, which the ACME server sends to port 80 of every
	// address the challenged name resolves to.
	HTTP01 *ACMEChallengeSolverHTTP01 `json:"http01,omitempty"`
}

// ACMEChallengeSolverHTTP01 is an HTTP-01 solver. The operator reads only whether one is
// set, so none of its fields are declared.
type ACMEChallengeSolverHTTP01 struct{}

// HasHTTP01Solver reports whether the issuer is an ACME issuer with an HTTP-01 solver.
func (i *ClusterIssuer) HasHTTP01Solver() bool {
	if i.Spec.ACME == nil {
		return false
	}
	for _, solver := range i.Spec.ACME.Solvers {
		if solver.HTTP01 != nil {
			return true
		}
	}
	return false
}

// IssuerStatus is what cert-manager reports back on an issuer.
type IssuerStatus struct {
	// conditions describe the issuer's current state. cert-manager sets the Ready type.
	Conditions []IssuerCondition `json:"conditions,omitempty"`
}

// IssuerConditionReady is the condition cert-manager sets True once an issuer can issue:
// for an ACME issuer, once its account is registered with the ACME server.
const IssuerConditionReady = "Ready"

// IssuerCondition is one of an issuer's conditions.
type IssuerCondition struct {
	// type of the condition, such as IssuerConditionReady.
	Type string `json:"type"`
	// status of the condition: True, False or Unknown.
	Status metav1.ConditionStatus `json:"status"`
	// reason is a machine-readable explanation of the status.
	Reason string `json:"reason,omitempty"`
	// message is a human-readable explanation of the status.
	Message string `json:"message,omitempty"`
	// observedGeneration is the .metadata.generation the condition was set for. One lower
	// than the issuer's current generation means cert-manager has not seen its spec yet.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// ClusterIssuerList contains a list of ClusterIssuer.
//
// +kubebuilder:object:root=true
type ClusterIssuerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterIssuer `json:"items"`
}
