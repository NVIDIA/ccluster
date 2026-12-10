/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments_test

import (
	"errors"
	"testing"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
	"github.com/NVIDIA/ccluster/catalogs/deployments"
	"github.com/NVIDIA/ccluster/catalogs/deployments/deploymentstest"
)

func TestWithHostnameConflict(t *testing.T) {
	const name, host = "llm", "llm.gateway.plane.tenant.example.com"
	node, conflicted := deploymentstest.ListenerSet(name, host, true)
	_, accepted := deploymentstest.ListenerSet(name, host, false)
	// The spec changed after istiod wrote the conflict, and istiod has not seen it yet.
	_, stale := deploymentstest.ListenerSet(name, host, true)
	stale["metadata"].(map[string]any)["generation"] = int64(2)
	holding := func(obj map[string]any) *deploymentstest.Reader {
		return &deploymentstest.Reader{Objects: map[string]map[string]any{"ListenerSet/" + name: obj}}
	}

	// Argo CD's health while the HTTPRoute on a rejected ListenerSet has no parent status.
	progressing := catalogs.Health{
		Status:  v1alpha1.ComponentHealthProgressing,
		Message: "HTTPRoute llm: Waiting for HTTPRoute status",
	}
	crashing := catalogs.Health{Status: v1alpha1.ComponentHealthDegraded, Reason: "CrashLoopBackOff"}

	for _, tc := range []struct {
		name      string
		health    catalogs.Health
		resources catalogs.ObservedResources
		reader    *deploymentstest.Reader
		want      catalogs.Health
		wantReads int
	}{
		{
			name:      "another ListenerSet serves the host",
			health:    progressing,
			resources: catalogs.ObservedResources{node},
			reader:    holding(conflicted),
			want: catalogs.Health{
				Status:  v1alpha1.ComponentHealthDegraded,
				Reason:  deployments.ReasonHostnameConflict,
				Message: "ListenerSet llm: another ListenerSet on the Gateway already serves " + host,
			},
			wantReads: 1,
		},
		{
			name:      "the Gateway accepted the listener",
			health:    progressing,
			resources: catalogs.ObservedResources{node},
			reader:    holding(accepted),
			want:      progressing,
			wantReads: 1,
		},
		{
			name:      "the conflict predates the current spec",
			health:    progressing,
			resources: catalogs.ObservedResources{node},
			reader:    holding(stale),
			want:      progressing,
			wantReads: 1,
		},
		{
			name:      "an unreadable ListenerSet keeps the health",
			health:    progressing,
			resources: catalogs.ObservedResources{node},
			reader:    &deploymentstest.Reader{Err: errors.New("unreachable")},
			want:      progressing,
			wantReads: 1,
		},
		{
			name:      "a ListenerSet gone since the tree was cached keeps the health",
			health:    progressing,
			resources: catalogs.ObservedResources{node},
			reader:    &deploymentstest.Reader{},
			want:      progressing,
			wantReads: 1,
		},
		{
			name:      "a revision that rendered an Ingress has no ListenerSet to read",
			health:    progressing,
			reader:    holding(conflicted),
			want:      progressing,
			wantReads: 0,
		},
		{
			name:      "a Degraded component is not read",
			health:    crashing,
			resources: catalogs.ObservedResources{node},
			reader:    holding(conflicted),
			want:      crashing,
			wantReads: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := deployments.WithHostnameConflict(t.Context(),
				catalogs.Observation{Resources: tc.resources, Reader: tc.reader}, tc.health)
			if got != tc.want {
				t.Errorf("health = %+v, want %+v", got, tc.want)
			}
			if tc.reader.Reads != tc.wantReads {
				t.Errorf("reads = %d, want %d", tc.reader.Reads, tc.wantReads)
			}
		})
	}
}
