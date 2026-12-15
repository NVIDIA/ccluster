/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const (
	pauseKEDAAnnotation = "autoscaling.keda.sh/paused-replicas"
	pauseArgoAnnotation = "argocd.argoproj.io/ignore-healthcheck"
)

// Pause retains resource identity, pod templates, the route and configured scaling bounds
// so clearing the flag resumes the same deployment without a new pod revision.
func TestDeploymentPause(t *testing.T) {
	const frontend = "Frontend"
	helm := helmBinary(t)
	for _, tt := range []struct {
		name, chart, values string
		pools               map[string]float64
		// disaggregated charts render static pools and no ScaledObject.
		disaggregated bool
	}{
		{name: "inference fixed", chart: inferenceChart},
		{name: "inference", chart: inferenceChart, values: "hpa: {minReplicas: 2, maxReplicas: 4}\n"},
		{name: "inference rollout paused", chart: inferenceChart, values: "rolloutPaused: true\n"},
		{name: "dynamo fixed", chart: dynamoChart, pools: map[string]float64{frontend: 1}},
		{name: "dynamo aggregated", chart: dynamoChart, values: "hpa: {minReplicas: 2, maxReplicas: 4}\n",
			pools: map[string]float64{frontend: 1}},
		{name: "dynamo disaggregated", chart: dynamoChart, values: `
servingMode: disaggregated
workerPool: null
prefillPool: &pool
  replicas: 3
  tensorParallelSize: 1
  resources:
    limits: {cpu: "1", memory: 1Gi, acceleratorCount: 1}
    requests: {cpu: "1", memory: 1Gi, acceleratorCount: 1}
decodePool:
  <<: *pool
  replicas: 2
`, pools: map[string]float64{frontend: 1, "VllmPrefillWorker": 3, "VllmDecodeWorker": 2},
			disaggregated: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := []string{filepath.Join(tt.chart, "ci", "default-values.yaml"), writeValues(t, tt.values)}
			active := renderChart(t, helm, tt.chart, files...)
			paused := renderChart(t, helm, tt.chart, append(files, writeValues(t, "deploymentPaused: true\n"))...)
			resumed := renderChart(t, helm, tt.chart, append(files, writeValues(t, "deploymentPaused: false\n"))...)
			if !reflect.DeepEqual(active, resumed) {
				t.Fatal("explicit resume differs from the default active deployment")
			}
			if len(active) != len(paused) {
				t.Fatal("pause changed the resource count")
			}
			for _, obj := range active {
				if obj["kind"] == "ScaledObject" {
					annotations, _, err := unstructured.NestedStringMap(obj, "metadata", "annotations")
					if err != nil {
						t.Fatal(err)
					}
					if _, ignored := annotations[pauseArgoAnnotation]; ignored {
						t.Fatal("active ScaledObject must contribute Application health")
					}
				}
			}
			var scaled, pools int
			for i, obj := range paused {
				switch obj["kind"] {
				case "ScaledObject":
					scaled++
					a, _, err := unstructured.NestedStringMap(obj, "metadata", "annotations")
					if err != nil {
						t.Fatal(err)
					}
					if a[pauseKEDAAnnotation] != "0" {
						t.Fatal("pause must suspend KEDA at zero replicas")
					}
					if a[pauseArgoAnnotation] != "true" {
						t.Fatal("paused ScaledObject must not suspend Application health")
					}
					unstructured.RemoveNestedField(obj, "metadata", "annotations", pauseArgoAnnotation)
					unstructured.RemoveNestedField(obj, "metadata", "annotations", pauseKEDAAnnotation)
					rest, _, err := unstructured.NestedStringMap(obj, "metadata", "annotations")
					if err != nil {
						t.Fatal(err)
					}
					if len(rest) == 0 {
						unstructured.RemoveNestedField(obj, "metadata", "annotations")
					}
				case "DynamoGraphDeployment":
					components, _, err := unstructured.NestedSlice(obj, "spec", "components")
					if err != nil {
						t.Fatal(err)
					}
					for _, c := range components {
						component, _ := c.(map[string]any)
						poolName, _ := component["name"].(string)
						want, static := tt.pools[poolName]
						if !static {
							if _, found := component["replicas"]; found {
								t.Fatal("aggregated replicas must remain owned by KEDA")
							}
							continue
						}
						pools++
						if component["replicas"] != float64(0) {
							t.Fatalf("%s replicas = %v, want zero", component["name"], component["replicas"])
						}
						component["replicas"] = want
					}
					if err := unstructured.SetNestedSlice(obj, components, "spec", "components"); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(obj, active[i]) {
					t.Errorf("pause changed %v beyond scaling", obj["kind"])
				}
			}
			wantScaled := 1
			if tt.disaggregated {
				wantScaled = 0
			}
			if scaled != wantScaled || pools != len(tt.pools) {
				t.Fatalf("checked %d ScaledObjects and %d static pools, want %d and %d",
					scaled, pools, wantScaled, len(tt.pools))
			}
		})
	}
}

// A paused deployment keeps its HTTPRoute and its Service.
// TestDeploymentPause shows that pausing changes nothing else. What a client sees while
// paused comes from the Gateway, so no chart test covers it.
func TestPauseRetainsEndpoint(t *testing.T) {
	helm := helmBinary(t)
	for _, chart := range []string{inferenceChart, dynamoChart} {
		for _, protocol := range []string{"HTTP", "GRPC"} {
			for _, paused := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/paused=%t", chart, protocol, paused), func(t *testing.T) {
					name := "ci-inference"
					if chart == dynamoChart {
						name = "ci-dynamo"
					}
					values := fmt.Sprintf("deploymentPaused: %t\nbackendProtocol: %s\n", paused, protocol)
					objects := renderChart(t, helm, chart, filepath.Join(chart, "ci", "default-values.yaml"),
						writeValues(t, values))
					route := find(t, objects, "HTTPRoute", name)
					wantEqual(t, "route annotations", get(route, "metadata", "annotations"), nil)
					wantEqual(t, "route backend", get(route, "spec", "rules"), []any{
						map[string]any{"backendRefs": []any{map[string]any{"name": name, "port": float64(8000)}}},
					})
					find(t, objects, "Service", name)
				})
			}
		}
	}
}

// A paused deployment is Healthy only because of how these charts' controllers treat zero
// replicas (docs/development.md): Argo Rollouts reports a Rollout at zero Healthy, KEDA
// honours paused-replicas and the Dynamo operator reports a zero-replica graph successful.
// That was verified by hand at these versions. The test fails on a bump so that someone
// repeats the check, then updates the version here and the versions in the docs.
func TestPauseDependsOnVerifiedControllerVersions(t *testing.T) {
	for _, dep := range []struct{ chart, name, verified string }{
		{"argo_rollouts", "argo-rollouts", "2.37.7"},
		{"keda", "keda", "2.19.0"},
		{"dynamo_platform", "dynamo-platform", "1.5.1"},
	} {
		t.Run(dep.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "cluster_base", dep.chart, "Chart.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			var chart struct {
				Dependencies []struct{ Name, Version string }
			}
			if err := yaml.Unmarshal(data, &chart); err != nil {
				t.Fatal(err)
			}
			for _, d := range chart.Dependencies {
				if d.Name == dep.name {
					if d.Version != dep.verified {
						t.Errorf("%s is %s, pause was verified at %s: pause a deployment on a cluster "+
							"and confirm it reports Healthy at zero replicas (docs/development.md), "+
							"then update this test", dep.name, d.Version, dep.verified)
					}
					return
				}
			}
			t.Errorf("%s Chart.yaml has no %s dependency", dep.chart, dep.name)
		})
	}
}
