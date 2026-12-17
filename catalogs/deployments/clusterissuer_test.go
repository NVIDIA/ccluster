/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"path/filepath"
	"testing"
)

const kindClusterIssuer = "ClusterIssuer"

// TestCertificateClusterIssuer checks that the Certificates of the inference and dynamo
// charts name the ClusterIssuer that catalogs/cluster_base/final_stack creates, and carry
// the labels its Gateway solver selects. Each side spells these out: a mismatched name
// leaves every host without a certificate, and missing labels send the challenge to the
// nginx ingress class, which the host's DNS record does not lead to.
func TestCertificateClusterIssuer(t *testing.T) {
	helm := helmBinary(t)

	var issuers []map[string]any
	for _, obj := range renderChart(t, helm, filepath.Join("..", "cluster_base", "final_stack")) {
		if obj["kind"] == kindClusterIssuer {
			issuers = append(issuers, obj)
		}
	}
	if len(issuers) != 1 {
		t.Fatalf("final_stack renders %d ClusterIssuers, want exactly one", len(issuers))
	}
	issuer := get(issuers[0], "metadata", "name")

	// The Gateway solver selects by label. The ingress solver must have no selector, so
	// that it takes every other Certificate, such as those cert-manager creates for an
	// Ingress.
	var gatewayLabels map[string]any
	solvers, _ := get(issuers[0], "spec", "acme", "solvers").([]any)
	for _, s := range solvers {
		solver, _ := s.(map[string]any)
		switch {
		case get(solver, "http01", "gatewayHTTPRoute") != nil:
			gatewayLabels, _ = get(solver, "selector", "matchLabels").(map[string]any)
		case get(solver, "http01", "ingress") != nil && solver["selector"] != nil:
			t.Errorf("acme-ca's ingress solver has selector %v, want none", solver["selector"])
		}
	}
	if len(gatewayLabels) == 0 {
		t.Fatalf("acme-ca has no Gateway solver that selects by label: %v", solvers)
	}

	for _, chart := range []string{inferenceChart, dynamoChart} {
		t.Run(chart, func(t *testing.T) {
			certificates := 0
			for _, obj := range renderChart(t, helm, chart, filepath.Join(chart, "ci", "default-values.yaml")) {
				if obj["kind"] != "Certificate" {
					continue
				}
				certificates++
				name := get(obj, "metadata", "name")
				kind, issuerName := get(obj, "spec", "issuerRef", "kind"), get(obj, "spec", "issuerRef", "name")
				if kind != kindClusterIssuer || issuerName != issuer {
					t.Errorf("Certificate %v names %v %v, want ClusterIssuer %v from final_stack",
						name, kind, issuerName, issuer)
				}
				labels, _ := get(obj, "metadata", "labels").(map[string]any)
				for key, want := range gatewayLabels {
					if labels[key] != want {
						t.Errorf("Certificate %v label %s = %v, want %v for acme-ca's Gateway solver",
							name, key, labels[key], want)
					}
				}
			}
			if certificates == 0 {
				t.Fatal("no Certificate rendered")
			}
		})
	}
}
