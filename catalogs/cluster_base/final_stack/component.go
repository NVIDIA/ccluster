/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package finalstack describes the values of catalogs/cluster_base/final_stack.
package finalstack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
	certmanagerv1 "github.com/NVIDIA/ccluster/internal/api/certmanager/v1"
)

const (
	// Name is the component's name in a CCLComponentSet.
	Name = "final-stack"
	// Chart is the chart directory, relative to the repository root.
	Chart = "catalogs/cluster_base/final_stack"
)

// Values is the top-level values document for catalogs/cluster_base/final_stack.
//
// It is empty: this chart wraps no upstream dependency, and its one template, the
// cluster's cert-manager ClusterIssuer, reads no values.
type Values struct{}

// New returns the final-stack chart entry, installed into namespace with values.
// The zero Values means "chart defaults".
func New(
	namespace string,
	values Values,
) (cclusternvidiacomv1alpha1.ComponentEntry, error) {
	return catalogs.Entry(Chart, namespace, values)
}

// ClusterIssuer is the name of the cert-manager ClusterIssuer this chart renders, which
// the Certificates of catalogs/deployments/inference_deployment and dynamo_deployment
// name in their issuerRef.
const ClusterIssuer = "acme-ca"

// Verify checks that the ClusterIssuer the catalog's Certificates name can issue: it
// exists under the name they hardcode, and cert-manager reports it Ready. For this
// chart's ACME issuer, cert-manager sets Ready once it has accepted the issuer and
// registered its account with Let's Encrypt. Ready is stored status: it stays True after
// the cert-manager controller stops, so it does not show that the controller runs now;
// cert_manager's Verifier checks that. Nor does it mean HTTP-01 challenges will succeed,
// which needs each host to resolve publicly and port 80 of the LoadBalancer it resolves
// to, the shared Gateway's or ingress-nginx's, to be reachable from the internet.
//
// So a Ready issuer with an HTTP-01 solver also fails when an HTTP01LoadBalancers
// LoadBalancer reports an address the ACME server can never reach: private, loopback,
// link-local, or in the shared address space 100.64.0.0/10. On such a plane, such as a
// k3s workstation whose servicelb hands out the node's LAN address, every challenge fails
// and counts against the ACME server's failed-validation limit. A LoadBalancer that
// reports only a hostname is not judged, nor is a public address whose port 80 is
// blocked.
//
// A Ready condition whose observedGeneration is behind the issuer's generation was set
// for an earlier spec, such as before a catalog upgrade the controller has not yet
// reconciled, and counts as not ready whatever its status.
//
// Any issuer named ClusterIssuer passes, so a cluster that brings its own, such as a
// platform-managed DNS-01 issuer of that name, verifies too, whatever its LoadBalancers'
// addresses. A cluster without
// cert-manager has no ClusterIssuer kind, and that is reported as such rather than as a
// failed read. Nothing here depends on the cluster's domain, so the CCLClusterConfig spec
// is not consulted.
//
// r must be able to read cert-manager.io/v1 ClusterIssuers and list Services: the
// operator's scheme registers internal/api/certmanager/v1 and its ClusterRole grants get,
// list and watch on both.
func Verify(ctx context.Context, r client.Reader, _ cclusternvidiacomv1alpha1.CCLClusterConfigSpec) error {
	var issuer certmanagerv1.ClusterIssuer
	if err := r.Get(ctx, client.ObjectKey{Name: ClusterIssuer}, &issuer); err != nil {
		switch {
		case meta.IsNoMatchError(err):
			return errors.New("ClusterIssuer kind not served, is cert-manager installed?")
		case apierrors.IsNotFound(err):
			return fmt.Errorf("ClusterIssuer %s not found", ClusterIssuer)
		}
		return fmt.Errorf("reading ClusterIssuer %s: %w", ClusterIssuer, err)
	}
	for _, c := range issuer.Status.Conditions {
		if c.Type != certmanagerv1.IssuerConditionReady {
			continue
		}
		if c.ObservedGeneration != 0 && c.ObservedGeneration < issuer.Generation {
			return fmt.Errorf("ClusterIssuer %s not ready: cert-manager has not observed generation %d, "+
				"Ready is for generation %d", ClusterIssuer, issuer.Generation, c.ObservedGeneration)
		}
		if c.Status == metav1.ConditionTrue {
			if !issuer.HasHTTP01Solver() {
				return nil
			}
			return verifyHTTP01Reachable(ctx, r)
		}
		return fmt.Errorf("ClusterIssuer %s not ready: %s: %s", ClusterIssuer, c.Reason, c.Message)
	}
	return fmt.Errorf("ClusterIssuer %s not ready", ClusterIssuer)
}

// HTTP01LoadBalancers are the ccluster.nvidia.com/loadbalancer values of the LoadBalancers
// that ACME HTTP-01 challenges for the catalog's endpoints reach: catalogs/cluster_base's
// ingress_nginx labels its controller Service nginx, and gateway_istio its gateway
// Service gateway.
var HTTP01LoadBalancers = []string{"nginx", "gateway"}

// sharedAddressSpace is 100.64.0.0/10, the carrier-grade NAT range of RFC 6598, which
// netip.Addr.IsPrivate does not cover.
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

// unreachableKind names why the internet cannot reach addr, or returns "" for an address
// it may reach.
func unreachableKind(addr netip.Addr) string {
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		return "loopback"
	case addr.IsLinkLocalUnicast():
		return "link-local"
	case addr.IsPrivate():
		return "private"
	case sharedAddressSpace.Contains(addr):
		return "shared (100.64.0.0/10)"
	}
	return ""
}

// verifyHTTP01Reachable fails when an HTTP01LoadBalancers LoadBalancer Service reports an
// IP the internet cannot reach. It names every such address, in label value, namespace
// and name order. An address that does not parse is left to the control plane, which
// leaves it out of DNS.
func verifyHTTP01Reachable(ctx context.Context, r client.Reader) error {
	var services corev1.ServiceList
	if err := r.List(ctx, &services, client.HasLabels{cclusternvidiacomv1alpha1.LabelLoadBalancer}); err != nil {
		return fmt.Errorf("listing LoadBalancer Services: %w", err)
	}
	label := func(s corev1.Service) string { return s.Labels[cclusternvidiacomv1alpha1.LabelLoadBalancer] }
	slices.SortFunc(services.Items, func(a, b corev1.Service) int {
		return cmp.Or(cmp.Compare(label(a), label(b)), cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	var unreachable []string
	for _, service := range services.Items {
		name := label(service)
		if service.Spec.Type != corev1.ServiceTypeLoadBalancer || !slices.Contains(HTTP01LoadBalancers, name) {
			continue
		}
		for _, ingress := range service.Status.LoadBalancer.Ingress {
			addr, err := netip.ParseAddr(ingress.IP)
			if err != nil {
				continue
			}
			if kind := unreachableKind(addr); kind != "" {
				unreachable = append(unreachable, fmt.Sprintf("LoadBalancer %q has %s address %s", name, kind, addr))
			}
		}
	}
	if len(unreachable) == 0 {
		return nil
	}
	return fmt.Errorf("%s solves HTTP-01, but %s, which the ACME server cannot reach; "+
		"give it a public address or bring an %s that uses DNS-01",
		ClusterIssuer, strings.Join(unreachable, " and "), ClusterIssuer)
}
