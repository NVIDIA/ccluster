/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"path/filepath"
	"testing"
)

// TestCertificateClusterIssuer checks that the Certificates of the inference and dynamo
// charts name the ClusterIssuer that catalogs/cluster_base/final_stack creates. The edge
// library spells the name out, and a mismatch leaves every host without a certificate.
func TestCertificateClusterIssuer(t *testing.T) {
	helm := helmBinary(t)

	var issuers []string
	for _, obj := range renderChart(t, helm, filepath.Join("..", "cluster_base", "final_stack")) {
		if obj["kind"] == "ClusterIssuer" {
			name, _ := get(obj, "metadata", "name").(string)
			issuers = append(issuers, name)
		}
	}
	if len(issuers) != 1 {
		t.Fatalf("final_stack renders ClusterIssuers %q, want exactly one", issuers)
	}
	issuer := issuers[0]

	for _, chart := range []string{inferenceChart, dynamoChart} {
		t.Run(chart, func(t *testing.T) {
			certificates := 0
			for _, obj := range renderChart(t, helm, chart, filepath.Join(chart, "ci", "default-values.yaml")) {
				if obj["kind"] != "Certificate" {
					continue
				}
				certificates++
				kind, name := get(obj, "spec", "issuerRef", "kind"), get(obj, "spec", "issuerRef", "name")
				if kind != "ClusterIssuer" || name != issuer {
					t.Errorf("Certificate %v names %v %v, want ClusterIssuer %q from final_stack",
						get(obj, "metadata", "name"), kind, name, issuer)
				}
			}
			if certificates == 0 {
				t.Fatal("no Certificate rendered")
			}
		})
	}
}
