/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// testIP is the address of every valid LoadBalancer in these tests.
const testIP = "192.0.2.1"

func lbs(n int) []LoadBalancerStatus {
	out := make([]LoadBalancerStatus, n)
	for i := range out {
		out[i] = LoadBalancerStatus{Name: fmt.Sprintf("lb-%03d", i), IP: testIP}
	}
	return out
}

func TestAdmitLoadBalancers(t *testing.T) {
	valid := LoadBalancerStatus{Name: "ingress", IP: testIP}
	for _, tt := range []struct {
		name         string
		in           []LoadBalancerStatus
		wantAdmitted []LoadBalancerStatus
		wantRejected []string
	}{
		{name: "none", in: nil, wantAdmitted: nil},
		{name: "valid entries keep their order", in: lbs(3), wantAdmitted: lbs(3)},
		{
			name:         "empty name",
			in:           []LoadBalancerStatus{{IP: testIP}, valid},
			wantAdmitted: []LoadBalancerStatus{valid},
			wantRejected: []string{`"": name must be 1 to 63 characters`},
		},
		{
			name:         "name longer than 63 characters",
			in:           []LoadBalancerStatus{{Name: strings.Repeat("a", 64)}, valid},
			wantAdmitted: []LoadBalancerStatus{valid},
			wantRejected: []string{fmt.Sprintf("%q: name must be 1 to 63 characters", strings.Repeat("a", 64))},
		},
		{
			name:         "a name of exactly 63 characters is admitted",
			in:           []LoadBalancerStatus{{Name: strings.Repeat("a", 63)}},
			wantAdmitted: []LoadBalancerStatus{{Name: strings.Repeat("a", 63)}},
		},
		{
			name:         "ip longer than 45 characters",
			in:           []LoadBalancerStatus{{Name: "api", IP: strings.Repeat("1", 46)}, valid},
			wantAdmitted: []LoadBalancerStatus{valid},
			wantRejected: []string{`"api": ip is longer than 45 characters`},
		},
		{
			name:         "hostname longer than 253 characters",
			in:           []LoadBalancerStatus{{Name: "api", Hostname: strings.Repeat("h", 254)}, valid},
			wantAdmitted: []LoadBalancerStatus{valid},
			wantRejected: []string{`"api": hostname is longer than 253 characters`},
		},
		{
			// The list is a map keyed on name; the first entry for a name is kept.
			name:         "a name listed twice keeps the first entry",
			in:           []LoadBalancerStatus{valid, {Name: "ingress", IP: "192.0.2.2"}},
			wantAdmitted: []LoadBalancerStatus{valid},
			wantRejected: []string{`"ingress": listed more than once`},
		},
		{
			name:         "past the limit",
			in:           lbs(MaxLoadBalancers + 1),
			wantAdmitted: lbs(MaxLoadBalancers),
			wantRejected: []string{fmt.Sprintf(`"lb-%03d": past the limit of %d LoadBalancers`, MaxLoadBalancers, MaxLoadBalancers)},
		},
		{
			// A rejected entry takes no place under the limit.
			name:         "a rejected entry does not count toward the limit",
			in:           append([]LoadBalancerStatus{{IP: testIP}}, lbs(MaxLoadBalancers)...),
			wantAdmitted: lbs(MaxLoadBalancers),
			wantRejected: []string{`"": name must be 1 to 63 characters`},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			admitted, rejected := AdmitLoadBalancers(tt.in)
			if !slices.Equal(admitted, tt.wantAdmitted) {
				t.Errorf("admitted = %v, want %v", admitted, tt.wantAdmitted)
			}
			if !slices.Equal(rejected, tt.wantRejected) {
				t.Errorf("rejected = %q, want %q", rejected, tt.wantRejected)
			}
		})
	}
}

// TestMaxLoadBalancersMatchesTheSchema keeps MaxLoadBalancers equal to the MaxItems
// marker on CCLClusterConfigStatus.LoadBalancers, which cannot name the constant, in both
// CRDs that carry the list: CCLClusterConfig's status and the copy in CCLInfraPlane's
// status.clusterConfig.
func TestMaxLoadBalancersMatchesTheSchema(t *testing.T) {
	for _, tt := range []struct {
		file string
		path []string
	}{
		{file: "ccluster.nvidia.com_cclclusterconfigs.yaml", path: []string{"status", "loadBalancers"}},
		{file: "ccluster.nvidia.com_cclinfraplanes.yaml", path: []string{"status", "clusterConfig", "loadBalancers"}},
	} {
		t.Run(tt.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "..", "config", "crd", "bases", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			var crd apiextensionsv1.CustomResourceDefinition
			if err := yaml.Unmarshal(raw, &crd); err != nil {
				t.Fatal(err)
			}
			if len(crd.Spec.Versions) != 1 || crd.Spec.Versions[0].Schema == nil {
				t.Fatalf("want one served version with a schema, got %d", len(crd.Spec.Versions))
			}
			schema := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
			for _, field := range tt.path {
				property, ok := schema.Properties[field]
				if !ok {
					t.Fatalf("schema has no %s", strings.Join(tt.path, "."))
				}
				schema = &property
			}
			if schema.MaxItems == nil || *schema.MaxItems != MaxLoadBalancers {
				t.Fatalf("%s maxItems = %v, want MaxLoadBalancers (%d)", strings.Join(tt.path, "."), schema.MaxItems, MaxLoadBalancers)
			}
		})
	}
}
