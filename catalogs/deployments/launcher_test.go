/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestComputeLauncherImage checks where compute_deployment takes its launcher image from:
// sshInjectorImage when set, otherwise the image tag the cp operator passes to every
// chart. With neither, rendering fails rather than pulling an image that does not exist.
func TestComputeLauncherImage(t *testing.T) {
	const chart = "compute_deployment"
	helm := helmBinary(t)
	defaults := filepath.Join(chart, "ci", "default-values.yaml")
	for _, tt := range []struct {
		name   string
		values string // on top of ci/default-values.yaml
		want   string
	}{
		{name: "tag from the operator", values: `global: {ccluster: {imageTag: "0123456"}}`,
			want: "ghcr.io/nvidia/ccluster-compute-ssh:0123456"},
		{name: "image set", values: `sshInjectorImage: registry.example.com/compute-ssh:1`,
			want: "registry.example.com/compute-ssh:1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objects := renderChart(t, helm, chart, defaults, writeValues(t, tt.values))
			if got := launcherImages(objects); len(got) != 1 || got[0] != tt.want {
				t.Errorf("launcher images = %v, want [%s]", got, tt.want)
			}
		})
	}

	t.Run("neither", func(t *testing.T) {
		_, err := helmTemplate(t, helm, chart, defaults, writeValues(t, `global: {ccluster: {imageTag: ""}}`))
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("helm template returned %v, want it to fail", err)
		}
		if !strings.Contains(string(exitErr.Stderr), "global.ccluster.imageTag") {
			t.Errorf("helm template failed without naming global.ccluster.imageTag:\n%s", exitErr.Stderr)
		}
	})
}

// launcherImages returns the image of every ssh-launcher-init container in objects.
func launcherImages(objects []map[string]any) []string {
	var images []string
	for _, obj := range objects {
		visit(obj, func(key string, value any) {
			containers, ok := value.([]any)
			if key != "initContainers" || !ok {
				return
			}
			for _, c := range containers {
				if c, ok := c.(map[string]any); ok && c["name"] == "ssh-launcher-init" {
					image, _ := c["image"].(string)
					images = append(images, image)
				}
			}
		})
	}
	return images
}
