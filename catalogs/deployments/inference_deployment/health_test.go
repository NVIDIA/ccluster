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
