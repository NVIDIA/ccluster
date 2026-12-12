/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"path/filepath"
	"strings"
	"testing"
)

// computeChart is the compute deployment chart, by its directory here.
const computeChart = "compute_deployment"

// TestPruneOptions checks the Argo CD options on the two objects an automated sync must
// not prune the usual way. The inference config ConfigMap is named after revisionNumber,
// and the previous revision's pods still mount the old one during a rollout, so it is
// pruned last. The compute home PVC holds user data and stops rendering once
// homePvcName is set, so it is never pruned. Argo CD reads both options from the live
// object, so they must be on the object as rendered before the change that drops it.
func TestPruneOptions(t *testing.T) {
	helm := helmBinary(t)
	configFile := writeValues(t, `configFile:
  filename: config.yaml
  mountPath: /etc/inference
  content: "a: 1\n"
`)

	for _, tt := range []struct {
		name   string
		chart  string
		values []string
		kind   string
		prefix string
		want   map[string]string
	}{
		{
			name:   "inference config ConfigMap",
			chart:  inferenceChart,
			values: []string{configFile},
			kind:   "ConfigMap",
			prefix: "inference-config-",
			want:   map[string]string{"argocd.argoproj.io/sync-options": "PruneLast=true"},
		},
		{
			name:   "compute home PVC",
			chart:  computeChart,
			kind:   "PersistentVolumeClaim",
			prefix: "ci-compute",
			want: map[string]string{
				"argocd.argoproj.io/sync-options":    "Prune=false",
				"argocd.argoproj.io/compare-options": "IgnoreExtraneous",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			values := append([]string{filepath.Join(tt.chart, "ci", "default-values.yaml")}, tt.values...)
			found := 0
			for _, obj := range renderChart(t, helm, tt.chart, values...) {
				metadata, _ := obj["metadata"].(map[string]any)
				name, _ := metadata["name"].(string)
				if obj["kind"] != tt.kind || !strings.HasPrefix(name, tt.prefix) {
					continue
				}
				found++
				annotations, _ := metadata["annotations"].(map[string]any)
				for key, want := range tt.want {
					if got := annotations[key]; got != want {
						t.Errorf("%s %s: annotation %s = %v, want %q", tt.kind, name, key, got, want)
					}
				}
			}
			if found != 1 {
				t.Fatalf("rendered %d %s named %s*, want 1", found, tt.kind, tt.prefix)
			}
		})
	}
}

// TestComputeHomePVCNotRenderedWithHomePvcName pins why the compute home PVC needs
// Prune=false: naming a separately managed claim stops rendering the chart's own, and
// an automated sync prunes whatever stops rendering.
func TestComputeHomePVCNotRenderedWithHomePvcName(t *testing.T) {
	helm := helmBinary(t)
	ci := filepath.Join(computeChart, "ci", "default-values.yaml")
	external := writeValues(t, "homePvcName: shared-home\n")
	for _, obj := range renderChart(t, helm, computeChart, ci, external) {
		if obj["kind"] == "PersistentVolumeClaim" {
			metadata, _ := obj["metadata"].(map[string]any)
			t.Errorf("homePvcName set, but the chart still renders PersistentVolumeClaim %v", metadata["name"])
		}
	}
}
