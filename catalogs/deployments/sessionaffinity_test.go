/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"path/filepath"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// TestInferenceSessionAffinityOnlyChangesDestinationRulePolicy checks that toggling
// affinity only changes routing. A pod template change would trigger Argo Rollouts
// to replace the existing pods.
func TestInferenceSessionAffinityOnlyChangesDestinationRulePolicy(t *testing.T) {
	helm := helmBinary(t)
	defaults := filepath.Join(inferenceChart, "ci", "default-values.yaml")
	disabled := renderChart(t, helm, inferenceChart, defaults, writeValues(t, "sessionAffinity: false\n"))
	enabled := renderChart(t, helm, inferenceChart, defaults, writeValues(t, "sessionAffinity: true\n"))

	destinationRule := func(objects []map[string]any) map[string]any {
		t.Helper()
		for _, obj := range objects {
			if obj["kind"] == "DestinationRule" {
				return obj
			}
		}
		t.Fatal("missing inference DestinationRule")
		return nil
	}

	_, found, err := unstructured.NestedFieldNoCopy(destinationRule(disabled), "spec", "trafficPolicy")
	if found || err != nil {
		t.Fatalf("disabled affinity must omit trafficPolicy: found=%t, err=%v", found, err)
	}
	rule := destinationRule(enabled)
	wantPolicy := map[string]any{
		"loadBalancer": map[string]any{
			"localityLbSetting": map[string]any{"enabled": false},
			"consistentHash":    map[string]any{"httpHeaderName": "X-Session-Id"},
		},
	}
	policy, found, err := unstructured.NestedFieldNoCopy(rule, "spec", "trafficPolicy")
	if err != nil || !found || !reflect.DeepEqual(policy, wantPolicy) {
		t.Fatalf("enabled affinity trafficPolicy = %v, want %v (found=%t, err=%v)", policy, wantPolicy, found, err)
	}
	unstructured.RemoveNestedField(rule, "spec", "trafficPolicy")
	if len(disabled) != len(enabled) {
		t.Fatalf("affinity changed the number of resources: disabled=%d, enabled=%d", len(disabled), len(enabled))
	}
	for i, before := range disabled {
		if !reflect.DeepEqual(before, enabled[i]) {
			t.Errorf("affinity changed %v outside the DestinationRule trafficPolicy\ndisabled: %v\nenabled:  %v",
				before["kind"], before, enabled[i])
		}
	}
}
