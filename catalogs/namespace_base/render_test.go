/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package namespacebase

import (
	"path/filepath"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/NVIDIA/ccluster/catalogs/catalogstest"
	gatewayistio "github.com/NVIDIA/ccluster/catalogs/cluster_base/gateway_istio"
)

// TestGatewayReachesWorkloads checks that this chart lets the shared Gateway, as
// gateway_istio renders it, proxy to workload pods, and lets workloads call it.
func TestGatewayReachesWorkloads(t *testing.T) {
	var gateway metav1.PartialObjectMetadata
	catalogstest.Only(t, catalogstest.Render(t, filepath.Join("..", "..", gatewayistio.Chart)),
		"Gateway", &gateway)
	objects := catalogstest.Render(t, ".")

	// istiod labels the Gateway's pods with its name, so this follows a rename.
	gatewayPods := networkingv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{corev1.LabelMetadataName: gateway.Namespace},
		},
		PodSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"gateway.networking.k8s.io/gateway-name": gateway.Name},
		},
	}
	isGatewayPods := func(peer networkingv1.NetworkPolicyPeer) bool {
		return equality.Semantic.DeepEqual(peer, gatewayPods)
	}
	var policy networkingv1.NetworkPolicy
	catalogstest.Only(t, objects, "NetworkPolicy", &policy)
	if !slices.ContainsFunc(policy.Spec.Ingress, func(rule networkingv1.NetworkPolicyIngressRule) bool {
		return slices.ContainsFunc(rule.From, isGatewayPods)
	}) {
		t.Errorf("NetworkPolicy %s admits no ingress from %s/%s's pods", policy.Name, gateway.Namespace, gateway.Name)
	}
	if !slices.ContainsFunc(policy.Spec.Egress, func(rule networkingv1.NetworkPolicyEgressRule) bool {
		return slices.ContainsFunc(rule.To, isGatewayPods)
	}) {
		t.Errorf("NetworkPolicy %s allows no egress to %s/%s's pods", policy.Name, gateway.Namespace, gateway.Name)
	}

	var authz struct {
		metav1.ObjectMeta `json:"metadata"`
		Spec              struct {
			Action string `json:"action"`
			Rules  []struct {
				From []struct {
					Source struct {
						Namespaces []string `json:"namespaces"`
					} `json:"source"`
				} `json:"from"`
			} `json:"rules"`
		} `json:"spec"`
	}
	catalogstest.Only(t, objects, "AuthorizationPolicy", &authz)
	// Istio treats an empty action as ALLOW.
	if authz.Spec.Action != "" && authz.Spec.Action != "ALLOW" {
		t.Errorf("AuthorizationPolicy %s has action %s, want ALLOW", authz.Name, authz.Spec.Action)
	}
	admitted := false
	for _, rule := range authz.Spec.Rules {
		for _, from := range rule.From {
			admitted = admitted || slices.Contains(from.Source.Namespaces, gateway.Namespace)
		}
	}
	if !admitted {
		t.Errorf("AuthorizationPolicy %s does not admit namespace %s", authz.Name, gateway.Namespace)
	}
}
