/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package inferencedeployment

import (
	"testing"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
	"github.com/NVIDIA/ccluster/catalogs/deployments"
	"github.com/NVIDIA/ccluster/catalogs/deployments/deploymentstest"
)

func TestHealthReportsHostnameConflict(t *testing.T) {
	node, listenerSet := deploymentstest.ListenerSet("llm", "llm.gateway.plane.tenant.example.com", true)
	got := Health(t.Context(), v1alpha1.ComponentEntry{Chart: Chart}, catalogs.Observation{
		ApplicationHealth: "Progressing",
		Resources:         catalogs.ObservedResources{node},
		Reader:            &deploymentstest.Reader{Objects: map[string]map[string]any{"ListenerSet/llm": listenerSet}},
	})
	if got.Status != v1alpha1.ComponentHealthDegraded || got.Reason != deployments.ReasonHostnameConflict {
		t.Errorf("health = %q/%q, want %q/%q",
			got.Status, got.Reason, v1alpha1.ComponentHealthDegraded, deployments.ReasonHostnameConflict)
	}
}

// The paused ScaledObject is excluded from Application health by the chart (covered by
// deployments.TestDeploymentPause). Health still follows the other resources' verdict,
// including a Rollout scaling down or a Certificate that has not become ready.
func TestHealthFollowsArgoCDWhileScalingToZero(t *testing.T) {
	for _, tc := range []struct {
		name, argo string
		want       v1alpha1.ComponentHealth
	}{
		{"Rollout at zero replicas", "Healthy", v1alpha1.ComponentHealthHealthy},
		{"Rollout still scaling down", "Progressing", v1alpha1.ComponentHealthProgressing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Health(t.Context(), v1alpha1.ComponentEntry{Chart: Chart}, catalogs.Observation{
				ApplicationHealth: tc.argo,
				Reader:            &deploymentstest.Reader{},
			})
			if got.Status != tc.want {
				t.Errorf("health = %q, want %q", got.Status, tc.want)
			}
		})
	}
}
