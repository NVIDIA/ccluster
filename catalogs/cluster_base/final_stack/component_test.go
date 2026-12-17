/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package finalstack

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	certmanagerv1 "github.com/NVIDIA/ccluster/internal/api/certmanager/v1"
)

func scheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := certmanagerv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// issuer returns a ClusterIssuer named name with conditions.
func issuer(name string, conditions ...certmanagerv1.IssuerCondition) *certmanagerv1.ClusterIssuer {
	return &certmanagerv1.ClusterIssuer{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status:     certmanagerv1.IssuerStatus{Conditions: conditions},
	}
}

func ready(status metav1.ConditionStatus, reason, message string) certmanagerv1.IssuerCondition {
	return certmanagerv1.IssuerCondition{
		Type: certmanagerv1.IssuerConditionReady, Status: status, Reason: reason, Message: message,
	}
}

func observed(c certmanagerv1.IssuerCondition, generation int64) certmanagerv1.IssuerCondition {
	c.ObservedGeneration = generation
	return c
}

func withGeneration(i *certmanagerv1.ClusterIssuer, generation int64) *certmanagerv1.ClusterIssuer {
	i.Generation = generation
	return i
}

// TestVerify pins the issuer to the name the catalog's Certificates name, and passes only
// once cert-manager reports it Ready.
func TestVerify(t *testing.T) {
	tests := []struct {
		name    string
		objects []client.Object
		want    string // "" means "expect nil"
	}{
		{
			name:    "ready",
			objects: []client.Object{issuer("acme-ca", ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""))},
		},
		{
			name: "not found",
			want: "ClusterIssuer acme-ca not found",
		},
		{
			// A ready issuer the Certificates do not name is no use to them.
			name:    "another name",
			objects: []client.Object{issuer("letsencrypt", ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""))},
			want:    "ClusterIssuer acme-ca not found",
		},
		{
			// The ACME server cannot be reached, for one.
			name: "not ready",
			objects: []client.Object{issuer("acme-ca", ready(metav1.ConditionFalse, "ErrRegisterACMEAccount",
				"Failed to register ACME account: connection refused"))},
			want: "ClusterIssuer acme-ca not ready: ErrRegisterACMEAccount: " +
				"Failed to register ACME account: connection refused",
		},
		{
			// cert-manager has not reconciled it yet, or its controller is not running.
			name:    "no conditions",
			objects: []client.Object{issuer("acme-ca")},
			want:    "ClusterIssuer acme-ca not ready",
		},
		{
			// The spec changed and cert-manager has not reconciled it, say its controller
			// is down after a catalog upgrade: the True is for the old spec.
			name: "ready for an older generation",
			objects: []client.Object{withGeneration(issuer("acme-ca", observed(
				ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""), 1)), 2)},
			want: "ClusterIssuer acme-ca not ready: cert-manager has not observed generation 2, " +
				"Ready is for generation 1",
		},
		{
			name: "ready for the current generation",
			objects: []client.Object{withGeneration(issuer("acme-ca", observed(
				ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""), 2)), 2)},
		},
		{
			name: "only other conditions",
			objects: []client.Object{issuer("acme-ca",
				certmanagerv1.IssuerCondition{Type: "Other", Status: metav1.ConditionTrue})},
			want: "ClusterIssuer acme-ca not ready",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := fake.NewClientBuilder().WithScheme(scheme(t)).WithObjects(tt.objects...).Build()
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

// TestVerifyReadErrors: a cluster without cert-manager has no ClusterIssuer kind, which
// is reported as such, and any other failed read is returned rather than reported as a
// missing issuer.
func TestVerifyReadErrors(t *testing.T) {
	gvk := certmanagerv1.GroupVersion.WithKind("ClusterIssuer")
	tests := []struct {
		name  string
		err   error
		check func(error) bool
	}{
		{
			name: "kind not served",
			err:  &meta.NoKindMatchError{GroupKind: gvk.GroupKind(), SearchedVersions: []string{gvk.Version}},
			check: func(err error) bool {
				return err != nil && err.Error() == "ClusterIssuer kind not served, is cert-manager installed?"
			},
		},
		{
			name: "forbidden",
			err: apierrors.NewForbidden(schema.GroupResource{Group: "cert-manager.io", Resource: "clusterissuers"},
				"acme-ca", errors.New("no RBAC")),
			check: apierrors.IsForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := fake.NewClientBuilder().WithScheme(scheme(t)).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return tt.err
				},
			}).Build()
			if err := Verify(context.Background(), r, cclusternvidiacomv1alpha1.CCLClusterConfigSpec{}); !tt.check(err) {
				t.Fatalf("unexpected error %v", err)
			}
		})
	}
}

// TestClusterIssuerMatchesTemplate keeps ClusterIssuer the name the chart renders.
func TestClusterIssuerMatchesTemplate(t *testing.T) {
	raw, err := os.ReadFile("templates/cluster-issuers.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The template holds no actions but its license comment.
	_, doc, ok := strings.Cut(string(raw), "-}}")
	if !ok {
		t.Fatal("license comment not found")
	}
	var obj metav1.PartialObjectMetadata
	if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Kind != "ClusterIssuer" || obj.Name != ClusterIssuer {
		t.Fatalf("template renders %s %q, want ClusterIssuer %q", obj.Kind, obj.Name, ClusterIssuer)
	}
}

// http01Issuer is a Ready acme-ca with an HTTP-01 solver, as the chart renders it.
func http01Issuer() *certmanagerv1.ClusterIssuer {
	i := issuer(ClusterIssuer, ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""))
	i.Spec.ACME = &certmanagerv1.ACMEIssuer{Solvers: []certmanagerv1.ACMEChallengeSolver{
		{HTTP01: &certmanagerv1.ACMEChallengeSolverHTTP01{}},
	}}
	return i
}

// loadBalancer is a LoadBalancer Service labelled name that reports addresses, each an IP
// unless it starts with "host:".
func loadBalancer(namespace, name string, addresses ...string) *corev1.Service {
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: namespace + "-lb",
			Labels: map[string]string{cclusternvidiacomv1alpha1.LabelLoadBalancer: name},
		},
		Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	for _, address := range addresses {
		if hostname, ok := strings.CutPrefix(address, "host:"); ok {
			svc.Status.LoadBalancer.Ingress = append(svc.Status.LoadBalancer.Ingress,
				corev1.LoadBalancerIngress{Hostname: hostname})
			continue
		}
		svc.Status.LoadBalancer.Ingress = append(svc.Status.LoadBalancer.Ingress, corev1.LoadBalancerIngress{IP: address})
	}
	return svc
}

func schemeWithServices(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := scheme(t)
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestVerifyHTTP01Reachable: a Ready issuer with an HTTP-01 solver fails while the
// nginx or gateway LoadBalancer reports an address the ACME server cannot reach.
func TestVerifyHTTP01Reachable(t *testing.T) {
	const unreachableSuffix = ", which the ACME server cannot reach; " +
		"give it a public address or bring an acme-ca that uses DNS-01"
	dns01Issuer := issuer(ClusterIssuer, ready(metav1.ConditionTrue, "ACMEAccountRegistered", ""))
	dns01Issuer.Spec.ACME = &certmanagerv1.ACMEIssuer{Solvers: []certmanagerv1.ACMEChallengeSolver{{}}}
	notReady := http01Issuer()
	notReady.Status.Conditions = []certmanagerv1.IssuerCondition{ready(metav1.ConditionFalse, "Pending", "")}
	clusterIP := loadBalancer("ingress-nginx", "nginx", "192.168.50.63")
	clusterIP.Spec.Type = corev1.ServiceTypeClusterIP

	tests := []struct {
		name    string
		objects []client.Object
		want    string // "" means "expect nil"
	}{
		{
			name:    "public address",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "203.0.113.7", "2001:db8::7")},
		},
		{
			name:    "k3s servicelb gives the node's LAN address (#379)",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "192.168.50.63")},
			want:    `acme-ca solves HTTP-01, but LoadBalancer "nginx" has private address 192.168.50.63` + unreachableSuffix,
		},
		{
			name:    "shared address space, which IsPrivate does not cover",
			objects: []client.Object{http01Issuer(), loadBalancer("istio-system", "gateway", "100.64.0.9")},
			want: `acme-ca solves HTTP-01, but LoadBalancer "gateway" has shared (100.64.0.0/10) address 100.64.0.9` +
				unreachableSuffix,
		},
		{
			// netip's IsPrivate and friends unmap an IPv4-mapped address themselves;
			// Prefix.Contains does not.
			name:    "a shared address written IPv4-mapped",
			objects: []client.Object{http01Issuer(), loadBalancer("istio-system", "gateway", "::ffff:100.64.0.9")},
			want: `acme-ca solves HTTP-01, but LoadBalancer "gateway" has shared (100.64.0.0/10) address ::ffff:100.64.0.9` +
				unreachableSuffix,
		},
		{
			name:    "loopback",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "127.0.0.1")},
			want:    `acme-ca solves HTTP-01, but LoadBalancer "nginx" has loopback address 127.0.0.1` + unreachableSuffix,
		},
		{
			name:    "link-local",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "fe80::1")},
			want:    `acme-ca solves HTTP-01, but LoadBalancer "nginx" has link-local address fe80::1` + unreachableSuffix,
		},
		{
			name:    "IPv6 unique local, and a private address written IPv4-mapped",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "fd00::5", "::ffff:10.0.0.5")},
			want: `acme-ca solves HTTP-01, but LoadBalancer "nginx" has private address fd00::5 and ` +
				`LoadBalancer "nginx" has private address ::ffff:10.0.0.5` + unreachableSuffix,
		},
		{
			name: "every unreachable address, in label value order",
			objects: []client.Object{http01Issuer(),
				loadBalancer("ingress-nginx", "nginx", "192.168.50.63"),
				loadBalancer("istio-system", "gateway", "10.1.2.3")},
			want: `acme-ca solves HTTP-01, but LoadBalancer "gateway" has private address 10.1.2.3 and ` +
				`LoadBalancer "nginx" has private address 192.168.50.63` + unreachableSuffix,
		},
		{
			name:    "a hostname is not judged",
			objects: []client.Object{http01Issuer(), loadBalancer("ingress-nginx", "nginx", "host:lb.internal.example")},
		},
		{
			name:    "another LoadBalancer's private address does not matter",
			objects: []client.Object{http01Issuer(), loadBalancer("team-a", "compute-a", "192.168.50.64")},
		},
		{
			name:    "a Service that is not a LoadBalancer is not judged",
			objects: []client.Object{http01Issuer(), clusterIP},
		},
		{
			name:    "an issuer without HTTP-01 is not judged",
			objects: []client.Object{dns01Issuer, loadBalancer("ingress-nginx", "nginx", "192.168.50.63")},
		},
		{
			name:    "a ClusterIssuer that is not ready reports that first",
			objects: []client.Object{notReady, loadBalancer("ingress-nginx", "nginx", "192.168.50.63")},
			want:    "ClusterIssuer acme-ca not ready: Pending: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := fake.NewClientBuilder().WithScheme(schemeWithServices(t)).WithObjects(tt.objects...).Build()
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

// TestVerifyHTTP01ListError: a failed Service list is returned, not read as no
// LoadBalancers.
func TestVerifyHTTP01ListError(t *testing.T) {
	r := fake.NewClientBuilder().WithScheme(schemeWithServices(t)).WithObjects(http01Issuer()).
		WithInterceptorFuncs(interceptor.Funcs{
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
				return apierrors.NewForbidden(schema.GroupResource{Resource: "services"}, "", errors.New("no RBAC"))
			},
		}).Build()
	err := Verify(context.Background(), r, cclusternvidiacomv1alpha1.CCLClusterConfigSpec{})
	if !apierrors.IsForbidden(err) {
		t.Fatalf("want the Forbidden list error, got %v", err)
	}
}

// TestTemplateIssuerSolvesHTTP01: the issuer the chart renders reads as one with an
// HTTP-01 solver, so the Verifier judges the catalog's own acme-ca.
func TestTemplateIssuerSolvesHTTP01(t *testing.T) {
	raw, err := os.ReadFile("templates/cluster-issuers.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, doc, ok := strings.Cut(string(raw), "-}}")
	if !ok {
		t.Fatal("license comment not found")
	}
	var obj certmanagerv1.ClusterIssuer
	if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
		t.Fatal(err)
	}
	if !obj.HasHTTP01Solver() {
		t.Fatalf("the chart's %s reads as having no HTTP-01 solver: %+v", ClusterIssuer, obj.Spec)
	}
}

// TestHTTP01LoadBalancersMatchCharts keeps HTTP01LoadBalancers the label values the
// ingress_nginx and gateway_istio charts give their LoadBalancers.
func TestHTTP01LoadBalancersMatchCharts(t *testing.T) {
	key := regexp.QuoteMeta(cclusternvidiacomv1alpha1.LabelLoadBalancer)
	label := regexp.MustCompile(`(?m)^\s*` + key + `:\s*(\S+)\s*$`)
	paths := []string{"../ingress_nginx/values.yaml", "../gateway_istio/templates/gateway.yaml"}
	got := make([]string, 0, len(paths))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		matches := label.FindAllSubmatch(raw, -1)
		if len(matches) != 1 {
			t.Fatalf("%s sets %s %d times, want once", path, cclusternvidiacomv1alpha1.LabelLoadBalancer, len(matches))
		}
		got = append(got, string(matches[0][1]))
	}
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(HTTP01LoadBalancers))) {
		t.Fatalf("charts label their LoadBalancers %v, HTTP01LoadBalancers is %v", got, HTTP01LoadBalancers)
	}
}
