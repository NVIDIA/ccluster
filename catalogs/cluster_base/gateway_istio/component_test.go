/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package gatewayistio

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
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

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, discoveryv1.AddToScheme, gatewayv1.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	return scheme
}

// gateway returns the shared Gateway at generation 2 with conditions.
func gateway(conditions ...metav1.Condition) *gatewayv1.Gateway {
	return &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: gatewayName, Generation: 2},
		Status:     gatewayv1.GatewayStatus{Conditions: conditions},
	}
}

var (
	// accepted and programmed are the conditions istiod writes on a Gateway it serves, for
	// generation 2.
	accepted = metav1.Condition{
		Type: gatewayv1.ConditionAccepted, Status: metav1.ConditionTrue, ObservedGeneration: 2,
		Reason: "Accepted", Message: "Resource accepted",
	}
	programmed = metav1.Condition{
		Type: gatewayv1.ConditionProgrammed, Status: metav1.ConditionTrue, ObservedGeneration: 2,
		Reason:  "Programmed",
		Message: "Resource programmed, assigned to service(s) ccl-gateway-istio.gateway-system.svc.cluster.local:80",
	}
	// pending is the Accepted condition as the Gateway CRD defaults it, before any
	// controller writes it.
	pending = metav1.Condition{
		Type: gatewayv1.ConditionAccepted, Status: metav1.ConditionUnknown,
		Reason: "Pending", Message: "Waiting for controller",
	}
	// addressNotAssigned is the Programmed condition istiod 1.32 writes, for generation 2,
	// while the LoadBalancer Service it generated has no external address.
	addressNotAssigned = metav1.Condition{
		Type: gatewayv1.ConditionProgrammed, Status: metav1.ConditionFalse, ObservedGeneration: 2,
		Reason: "AddressNotAssigned",
		Message: "Assigned to service(s) ccl-gateway-istio.gateway-system.svc.cluster.local:80, " +
			"but failed to assign to all requested addresses: " +
			`address pending for hostname "ccl-gateway-istio.gateway-system.svc.cluster.local"`,
	}
)

// stale returns c as istiod wrote it for generation 1.
func stale(c metav1.Condition) metav1.Condition {
	c.ObservedGeneration = 1
	return c
}

// service returns the Service name in gatewayNamespace and an EndpointSlice with one
// endpoint, ready or not.
func service(name string, ready bool) []client.Object {
	return []client.Object{
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: name}},
		&discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: gatewayNamespace,
				Name:      name + "-abcde",
				Labels:    map[string]string{discoveryv1.LabelServiceName: name},
			},
			Endpoints: []discoveryv1.Endpoint{{
				Addresses:  []string{"10.0.0.1"},
				Conditions: discoveryv1.EndpointConditions{Ready: new(ready)},
			}},
		},
	}
}

func authorizationPolicy() *metav1.PartialObjectMetadata {
	p := &metav1.PartialObjectMetadata{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: authorizationPolicyName},
	}
	p.SetGroupVersionKind(authorizationPolicyKind)
	return p
}

// TestVerify covers states of the chart that envtest cannot reach without running istiod
// and the pods: the Gateway's conditions, and its pods' and bearer-authz's readiness.
func TestVerify(t *testing.T) {
	tests := []struct {
		name    string
		objects []client.Object
		want    string // "" means "expect nil"
	}{
		{
			name: "verified",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed), authorizationPolicy()},
				service(gatewayService, true), service(bearerAuthzService, true)),
		},
		{
			// The LoadBalancer Service istiod generated has no external address yet, so no
			// request from outside the cluster arrives, however ready the rest is.
			name: "address not assigned",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, addressNotAssigned), authorizationPolicy()},
				service(gatewayService, true), service(bearerAuthzService, true)),
			want: "Gateway gateway-system/ccl-gateway is not Programmed: AddressNotAssigned: " +
				addressNotAssigned.Message,
		},
		{
			name: "not installed",
			want: "no Gateway gateway-system/ccl-gateway found",
		},
		{
			// No controller serves the istio GatewayClass, such as before istiod runs.
			name:    "no controller",
			objects: []client.Object{gateway(pending)},
			want:    "Gateway gateway-system/ccl-gateway is not Accepted: Pending: Waiting for controller",
		},
		{
			name:    "no conditions",
			objects: []client.Object{gateway()},
			want:    "Gateway gateway-system/ccl-gateway does not report Accepted",
		},
		{
			name:    "no Programmed condition",
			objects: []client.Object{gateway(accepted)},
			want:    "Gateway gateway-system/ccl-gateway does not report Programmed",
		},
		{
			// istiod has not yet acted on the latest spec, such as right after an upgrade.
			name:    "Accepted for an older generation",
			objects: []client.Object{gateway(stale(accepted), programmed)},
			want:    "Gateway gateway-system/ccl-gateway reports Accepted for generation 1, not the current 2",
		},
		{
			name:    "Programmed for an older generation",
			objects: []client.Object{gateway(accepted, stale(programmed))},
			want:    "Gateway gateway-system/ccl-gateway reports Programmed for generation 1, not the current 2",
		},
		{
			// Deleted, and istiod has not yet regenerated it or updated the Gateway's status.
			name:    "no gateway Service",
			objects: []client.Object{gateway(accepted, programmed)},
			want:    "no Service gateway-system/ccl-gateway-istio found",
		},
		{
			// The gateway pods fail their readiness probe. istiod still sets Programmed.
			name: "gateway pods not ready",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed)},
				service(gatewayService, false)),
			want: "no ready endpoints for Service gateway-system/ccl-gateway-istio",
		},
		{
			// The Gateway would pass every request unchecked.
			name: "no AuthorizationPolicy",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed)},
				service(gatewayService, true), service(bearerAuthzService, true)),
			want: "no AuthorizationPolicy gateway-system/bearer-authz found",
		},
		{
			// The Gateway denies every request.
			name: "no bearer-authz Service",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed), authorizationPolicy()},
				service(gatewayService, true)),
			want: "no Service gateway-system/bearer-authz found",
		},
		{
			// The pods run but fail their readiness probe, such as before their caches sync.
			// The Gateway denies every request.
			name: "bearer-authz not ready",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed), authorizationPolicy()},
				service(gatewayService, true), service(bearerAuthzService, false)),
			want: "no ready endpoints for Service gateway-system/bearer-authz",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(tt.objects...).Build()
			err := Verify(context.Background(), r, cclusternvidiacomv1alpha1.CCLClusterConfigSpec{})
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("want nil, got %v", err)
			case tt.want != "" && (err == nil || err.Error() != tt.want):
				t.Fatalf("want %q, got %v", tt.want, err)
			}
		})
	}
}

// TestVerifyReturnsReadErrors: a read the operator cannot make is not reported as a
// missing object, which would send a user looking for an install problem that is really
// RBAC or the API server.
func TestVerifyReturnsReadErrors(t *testing.T) {
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "test"}, "", errors.New("no RBAC"))
	tests := []struct {
		name    string
		objects []client.Object
		failGet func(client.Object) bool
	}{
		{
			name: "Gateway",
			failGet: func(obj client.Object) bool {
				_, ok := obj.(*gatewayv1.Gateway)
				return ok
			},
		},
		{
			name: "AuthorizationPolicy",
			objects: slices.Concat(
				[]client.Object{gateway(accepted, programmed)},
				service(gatewayService, true)),
			failGet: func(obj client.Object) bool {
				_, ok := obj.(*metav1.PartialObjectMetadata)
				return ok
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(tt.objects...).
				WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object,
						opts ...client.GetOption) error {
						if tt.failGet(obj) {
							return forbidden
						}
						return c.Get(ctx, key, obj, opts...)
					},
				}).Build()
			err := Verify(context.Background(), r, cclusternvidiacomv1alpha1.CCLClusterConfigSpec{})
			if !apierrors.IsForbidden(err) {
				t.Fatalf("want the Forbidden error wrapped, got %v", err)
			}
		})
	}
}
