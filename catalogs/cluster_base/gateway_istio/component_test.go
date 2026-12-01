/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package gatewayistio

import (
	"os"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// Catalogs are read from git at a revision, so the default bearer-authz tag cannot be
// stamped at release time like the operator images. The release PR writes it next to
// VERSION instead, and this test fails the PR when the two disagree.
func TestDefaultBearerAuthzImageMatchesVersion(t *testing.T) {
	version, err := os.ReadFile("../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values Values
	if err := yaml.UnmarshalStrict(raw, &values); err != nil {
		t.Fatal(err)
	}
	want := "ghcr.io/nvidia/ccluster-bearer-authz:" + strings.TrimSpace(string(version))
	if values.BearerAuthz == nil || values.BearerAuthz.Image == nil || *values.BearerAuthz.Image != want {
		t.Fatalf("values.yaml bearerAuthz.image is not %q (the tag must equal VERSION)", want)
	}
}

func TestValidateBearerAuthzImage(t *testing.T) {
	empty := ""
	image := "registry.example.com/bearer-authz:1"
	for _, tt := range []struct {
		name    string
		values  Values
		wantErr bool
	}{
		{"defaults", Values{}, false},
		{"image unset", Values{BearerAuthz: &BearerAuthz{}}, false},
		{"image set", Values{BearerAuthz: &BearerAuthz{Image: &image}}, false},
		{"image empty", Values{BearerAuthz: &BearerAuthz{Image: &empty}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.values.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() = %v, want error %t", err, tt.wantErr)
			}
		})
	}
}
