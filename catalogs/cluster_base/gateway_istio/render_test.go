/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package gatewayistio

import (
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs/catalogstest"
)

// gateway holds the fields of a Gateway API Gateway that the tests read.
type gateway struct {
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		GatewayClassName string            `json:"gatewayClassName"`
		AllowedListeners allowedNamespaces `json:"allowedListeners"`
		Listeners        []listener        `json:"listeners"`
		Infrastructure   struct {
			Labels        map[string]string `json:"labels"`
			ParametersRef struct {
				Group string `json:"group"`
				Kind  string `json:"kind"`
				Name  string `json:"name"`
			} `json:"parametersRef"`
		} `json:"infrastructure"`
	} `json:"spec"`
}

type listener struct {
	Name          string            `json:"name"`
	Port          int32             `json:"port"`
	AllowedRoutes allowedNamespaces `json:"allowedRoutes"`
}

// allowedNamespaces is a Gateway's allowedListeners and a listener's allowedRoutes.
type allowedNamespaces struct {
	Namespaces struct {
		From string `json:"from"`
	} `json:"namespaces"`
}

// TestGateway pins the Gateway fields that gateway.yaml says others rely on.
func TestGateway(t *testing.T) {
	var gw gateway
	catalogstest.Only(t, catalogstest.Render(t, "."), "Gateway", &gw)

	if gw.Namespace != "gateway-system" || gw.Name != "ccl-gateway" {
		t.Errorf("Gateway is %s/%s, want gateway-system/ccl-gateway", gw.Namespace, gw.Name)
	}
	if gw.Spec.GatewayClassName != "istio" {
		t.Errorf("gatewayClassName is %q, want istio", gw.Spec.GatewayClassName)
	}
	if from := gw.Spec.AllowedListeners.Namespaces.From; from != "All" {
		t.Errorf("allowedListeners admits namespaces from %q, want All", from)
	}
	if i := slices.IndexFunc(gw.Spec.Listeners, func(l listener) bool { return l.Name == "http" }); i < 0 {
		t.Error("no listener named http")
	} else if l := gw.Spec.Listeners[i]; l.Port != 80 || l.AllowedRoutes.Namespaces.From != "All" {
		t.Errorf("listener http is on port %d and admits routes from %q, want port 80 and All",
			l.Port, l.AllowedRoutes.Namespaces.From)
	}
	if lb := gw.Spec.Infrastructure.Labels[cclusternvidiacomv1alpha1.LabelLoadBalancer]; lb != "gateway" {
		t.Errorf("infrastructure label %s is %q, want gateway", cclusternvidiacomv1alpha1.LabelLoadBalancer, lb)
	}
}

// TestGatewayParameters checks the ConfigMap that the Gateway's parametersRef names.
// istiod merges its settings into the Deployment, HPA and PDB it generates for the Gateway.
func TestGatewayParameters(t *testing.T) {
	objects := catalogstest.Render(t, ".")
	var gw gateway
	catalogstest.Only(t, objects, "Gateway", &gw)

	ref := gw.Spec.Infrastructure.ParametersRef
	if ref.Group != "" || ref.Kind != "ConfigMap" {
		t.Fatalf("parametersRef is group %q kind %q, want a ConfigMap", ref.Group, ref.Kind)
	}
	var params *corev1.ConfigMap
	for _, obj := range objects {
		if obj.GetKind() == ref.Kind && obj.GetNamespace() == gw.Namespace && obj.GetName() == ref.Name {
			params = &corev1.ConfigMap{}
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, params); err != nil {
				t.Fatal(err)
			}
		}
	}
	if params == nil {
		t.Fatalf("parametersRef names ConfigMap %s/%s, which the chart does not render", gw.Namespace, ref.Name)
	}
	var (
		hpa        autoscalingv2.HorizontalPodAutoscaler
		pdb        policyv1.PodDisruptionBudget
		deployment appsv1.Deployment
	)
	for key, into := range map[string]any{
		"horizontalPodAutoscaler": &hpa,
		"podDisruptionBudget":     &pdb,
		"deployment":              &deployment,
	} {
		if raw, ok := params.Data[key]; !ok {
			t.Errorf("ConfigMap %s has no %s", ref.Name, key)
		} else if err := yaml.UnmarshalStrict([]byte(raw), into); err != nil {
			t.Errorf("ConfigMap %s %s is not a %T: %v", ref.Name, key, into, err)
		}
	}
	// An emptied setting still decodes, so check the value each one is there for.
	if hpa.Spec.MaxReplicas < 1 {
		t.Errorf("ConfigMap %s sets no horizontalPodAutoscaler maxReplicas", ref.Name)
	}
	if pdb.Spec.MinAvailable == nil && pdb.Spec.MaxUnavailable == nil {
		t.Errorf("ConfigMap %s sets neither minAvailable nor maxUnavailable in podDisruptionBudget", ref.Name)
	}
	// istiod labels the Gateway's pods with its name, so a rename must reach this selector.
	var terms []corev1.PodAffinityTerm
	if affinity := deployment.Spec.Template.Spec.Affinity; affinity != nil && affinity.PodAntiAffinity != nil {
		terms = append(terms, affinity.PodAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution...)
		for _, weighted := range affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution {
			terms = append(terms, weighted.PodAffinityTerm)
		}
	}
	if !slices.ContainsFunc(terms, func(term corev1.PodAffinityTerm) bool {
		return term.LabelSelector != nil &&
			term.LabelSelector.MatchLabels["gateway.networking.k8s.io/gateway-name"] == gw.Name
	}) {
		t.Errorf("ConfigMap %s deployment spreads no pods of Gateway %s", ref.Name, gw.Name)
	}
}

// TestBearerAuthzImage checks that bearer-authz runs the image built with the catalog:
// the tag the cp operator passes to every chart, when bearerAuthz.image is unset.
func TestBearerAuthzImage(t *testing.T) {
	var deployment appsv1.Deployment
	catalogstest.Only(t, catalogstest.Render(t, "."), "Deployment", &deployment)
	want := "ghcr.io/nvidia/ccluster-bearer-authz:" + catalogstest.ImageTag
	containers := deployment.Spec.Template.Spec.Containers
	images := make([]string, 0, len(containers))
	for _, c := range containers {
		images = append(images, c.Image)
	}
	if len(images) != 1 || images[0] != want {
		t.Errorf("Deployment %s runs images %v, want [%s]", deployment.Name, images, want)
	}
}
