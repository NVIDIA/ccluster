/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestActivationQuery runs inference_deployment's scale-from-zero query through promtool.
// The deployment wakes for the 5 minutes after a request the shared Gateway let through,
// including the one that creates a series, which rate() misses (NVIDIA/ccluster#401). It
// does not wake on a series that only looks new because Prometheus lost its history or
// missed scrapes, or on requests the query must leave out.
func TestActivationQuery(t *testing.T) {
	query := gatewayQuery(t)
	promtool := toolBinary(t, "PROMTOOL", "promtool")

	// Samples are one minute apart, in promtool's notation: "_x10 1x20" is no sample for
	// 10 minutes, then 1 until minute 30.
	const (
		oldPod     = "86400+60x30"
		oldPodGap  = "86400+60x9 stale _x2 87180+60x17"
		oldPodLate = "_x10 87000+60x20"
		newPod     = "_x10 0+60x20"

		oldSeries     = "5x30"
		oldSeriesGap  = "5x9 stale _x2 5x17"
		oldSeriesLate = "_x10 5x20"
		firstRequest  = "_x10 1x20"
		manyRequests  = "_x10 1+1x20"
	)
	for _, tt := range []struct {
		name   string
		series map[string]string
		// The query is 1 from minute from until minute until, and 0 otherwise.
		from, until int
	}{
		{
			name:   "first request",
			series: map[string]string{uptime("a"): oldPod, requests("a"): firstRequest},
			from:   10, until: 15,
		},
		{
			name:   "later request",
			series: map[string]string{uptime("a"): oldPod, requests("a"): "1x10 2x19"},
			from:   11, until: 15,
		},
		{
			name:   "first request on a new Gateway pod",
			series: map[string]string{uptime("a"): newPod, requests("a"): "_x11 1x19"},
			from:   11, until: 16,
		},
		{
			name: "first request on one of three Gateway pods",
			series: map[string]string{
				uptime("a"): oldPod, requests("a"): firstRequest,
				uptime("b"): oldPod, requests("b"): oldSeries,
				uptime("c"): oldPod, requests("c"): oldSeries,
			},
			from: 10, until: 15,
		},
		{
			name: "first request on every Gateway pod",
			series: map[string]string{
				uptime("a"): oldPod, requests("a"): firstRequest,
				uptime("b"): oldPod, requests("b"): firstRequest,
				uptime("c"): oldPod, requests("c"): firstRequest,
			},
			from: 10, until: 15,
		},
		{
			name:   "Prometheus lost its history",
			series: map[string]string{uptime("a"): oldPodLate, requests("a"): oldSeriesLate},
		},
		{
			// The wake is late, not lost: it waits for 5 minutes of history.
			name:   "first request 2 minutes after Prometheus lost its history",
			series: map[string]string{uptime("a"): oldPodLate, requests("a"): "_x12 1x18"},
			from:   15, until: 17,
		},
		{
			name:   "missed scrapes",
			series: map[string]string{uptime("a"): oldPodGap, requests("a"): oldSeriesGap},
		},
		{
			name: "missed scrapes of one of three Gateway pods",
			series: map[string]string{
				uptime("a"): oldPodGap, requests("a"): oldSeriesGap,
				uptime("b"): oldPod, requests("b"): oldSeries,
				uptime("c"): oldPod, requests("c"): oldSeries,
			},
		},
		{
			// Or a client without the bearer token could keep the deployment running.
			name: "requests the authorization service denied",
			series: map[string]string{
				uptime("a"): oldPod, requests("a", `"UH"`, `"UAEX"`): manyRequests,
			},
		},
		{
			name: "requests the deployment's sidecar reports",
			series: map[string]string{
				uptime("a"): oldPod, requests("a", `reporter="source"`, `reporter="destination"`): manyRequests,
			},
		},
		{
			name: "requests a meshed client reports",
			series: map[string]string{
				uptime("a"): oldPod,
				requests("a", `workload_namespace="gateway-system"`, `workload_namespace="client"`): manyRequests,
			},
		},
		{
			name: "requests for another Service",
			series: map[string]string{
				uptime("a"): oldPod, requests("a", `"ci-inference"`, `"other"`): manyRequests,
			},
		},
		{
			name: "requests for the same Service name in another namespace",
			series: map[string]string{
				uptime("a"): oldPod, requests("a", `"ccluster-ci"`, `"other"`): manyRequests,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := make([]map[string]any, 0, len(tt.series))
			for series, values := range tt.series {
				input = append(input, map[string]any{"series": series, "values": values})
			}
			evals := make([]map[string]any, 0, 31)
			for minute := range 31 {
				want := 0
				if tt.from <= minute && minute < tt.until {
					want = 1
				}
				evals = append(evals, map[string]any{
					// KEDA wakes the deployment on any value above 0, so ceil makes a
					// fractional rate 1. A value above 1 would add replicas beyond the first.
					"expr":        "ceil(" + query + ")",
					"eval_time":   fmt.Sprintf("%dm", minute),
					"exp_samples": []map[string]any{{"labels": "{}", "value": want}},
				})
			}
			file, err := json.Marshal(map[string]any{
				"evaluation_interval": "1m",
				"tests": []map[string]any{
					{"interval": "1m", "input_series": input, "promql_expr_test": evals},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "test.yaml")
			if err := os.WriteFile(path, file, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.CommandContext(t.Context(), promtool, "test", "rules", path).CombinedOutput()
			if err != nil {
				t.Errorf("promtool test rules: %v\n%s", err, out)
			}
		})
	}
}

// gatewayQuery returns the query of inference_deployment's scale-from-zero trigger,
// rendered with the chart's ci values.
func gatewayQuery(t *testing.T) string {
	t.Helper()
	objects := renderChart(t, helmBinary(t), "inference_deployment",
		filepath.Join("inference_deployment", "ci", "default-values.yaml"))
	scaledObject := find(t, objects, "ScaledObject", "ci-inference-scaledobject")
	triggers, _ := get(scaledObject, "spec", "triggers").([]any)
	for _, trigger := range triggers {
		m, _ := trigger.(map[string]any)
		if get(m, "metadata", "metricName") == "ci-inference-gateway-rps" {
			return fmt.Sprint(get(m, "metadata", "query"))
		}
	}
	t.Fatalf("ScaledObject triggers %v have no ci-inference-gateway-rps trigger", triggers)
	return ""
}

// uptime is the envoy_server_uptime series of a Gateway pod.
func uptime(pod string) string {
	return fmt.Sprintf(`envoy_server_uptime{namespace="gateway-system",pod=%q}`, pod)
}

// requests is the istio_requests_total series of a Gateway pod for requests to the
// deployment at zero replicas. oldnew are pairs to replace in it, as in
// strings.NewReplacer.
func requests(pod string, oldnew ...string) string {
	series := fmt.Sprintf(`istio_requests_total{reporter="source",source_workload_namespace="gateway-system",`+
		`destination_service_namespace="ccluster-ci",destination_service_name="ci-inference",`+
		`response_flags="UH",pod=%q}`, pod)
	return strings.NewReplacer(oldnew...).Replace(series)
}
