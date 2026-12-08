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

func TestInferenceSessionAffinityOnlyChangesDestinationRulePolicy(t *testing.T) {
	const chart = "inference_deployment"
	helm := helmBinary(t)
	defaults := filepath.Join(chart, "ci", "default-values.yaml")
	disabled := renderChart(t, helm, chart, defaults, writeValues(t, "sessionAffinity: false\n"))
	enabled := renderChart(t, helm, chart, defaults, writeValues(t, "sessionAffinity: true\n"))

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
	header, found, err := unstructured.NestedString(
		rule, "spec", "trafficPolicy", "loadBalancer", "consistentHash", "httpHeaderName",
	)
	if err != nil || !found || header != "X-Session-Id" {
		t.Fatalf("enabled affinity must hash X-Session-Id: header=%q, found=%t, err=%v", header, found, err)
	}
	unstructured.RemoveNestedField(rule, "spec", "trafficPolicy")
	if len(disabled) != len(enabled) {
		t.Fatalf("affinity changed the number of resources: disabled=%d, enabled=%d", len(disabled), len(enabled))
	}
	for i, before := range disabled {
		if !reflect.DeepEqual(before, enabled[i]) {
			t.Errorf("affinity changed %v %v outside the DestinationRule trafficPolicy", before["kind"], before["metadata"])
		}
	}
}
