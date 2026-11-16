/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package computedeployment

import (
	"slices"
	"strings"
	"testing"

	"github.com/NVIDIA/ccluster/catalogs/deployments/deploymentstest"
)

func TestValidateSSHInjectorImage(t *testing.T) {
	empty := ""
	image := "registry.example.com/compute-ssh:1"
	for _, tt := range []struct {
		name    string
		image   *string
		wantErr bool
	}{
		{name: "unset uses the chart default", image: nil},
		{name: "override", image: &image},
		{name: "empty", image: &empty, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := Values{SSHInjectorImage: tt.image}.Validate()
			got := err != nil && strings.Contains(err.Error(), "sshInjectorImage")
			if got != tt.wantErr {
				t.Fatalf("Validate() reports sshInjectorImage = %t, want %t: %v", got, tt.wantErr, err)
			}
		})
	}
}

// TestChartEnvMatchesTemplates keeps chartEnv in step with the templates, so
// secretEnvVars cannot repeat a variable the chart sets.
func TestChartEnvMatchesTemplates(t *testing.T) {
	got := slices.Sorted(slices.Values(chartEnv))
	if want := deploymentstest.TemplateEnv(t, "."); !slices.Equal(got, want) {
		t.Fatalf("chartEnv = %v, templates set %v", got, want)
	}
}
