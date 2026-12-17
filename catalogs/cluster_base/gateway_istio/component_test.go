/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package gatewayistio

import "testing"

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
