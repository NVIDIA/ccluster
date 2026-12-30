/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package clusterbase

import (
	"slices"
	"testing"

	certmanager "github.com/NVIDIA/ccluster/catalogs/cluster_base/cert_manager"
	dynamoplatform "github.com/NVIDIA/ccluster/catalogs/cluster_base/dynamo_platform"
	gatewayapi "github.com/NVIDIA/ccluster/catalogs/cluster_base/gateway_api"
	gatewayistio "github.com/NVIDIA/ccluster/catalogs/cluster_base/gateway_istio"
	"github.com/NVIDIA/ccluster/catalogs/cluster_base/istio"
	"github.com/NVIDIA/ccluster/catalogs/cluster_base/longhorn"
	metricsserver "github.com/NVIDIA/ccluster/catalogs/cluster_base/metrics_server"
)

// TestInstallOrder checks the order constraints that the comments in Components give.
// A component waits for the ones before it to finish (DESIGN.md §5).
func TestInstallOrder(t *testing.T) {
	components, err := Components("plane")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(components))
	for i, component := range components {
		names[i] = component.Name
	}
	index := func(name string) int {
		i := slices.Index(names, name)
		if i < 0 {
			t.Fatalf("Components lacks %s: %v", name, names)
		}
		return i
	}
	for _, pair := range []struct{ before, after string }{
		{gatewayapi.Name, istio.Name},
		{gatewayapi.Name, certmanager.Name},
		{metricsserver.Name, istio.Name},
		{istio.Name, gatewayistio.Name},
		{longhorn.Name, dynamoplatform.Name},
	} {
		if index(pair.before) > index(pair.after) {
			t.Errorf("%s comes after %s, want it before", pair.before, pair.after)
		}
	}
}
