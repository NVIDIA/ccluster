/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package gatewayistio describes the values of catalogs/cluster_base/gateway_istio, the
// cluster's shared Gateway API Gateway, gateway-system/ccl-gateway, which istiod serves.
// templates/gateway.yaml describes its listeners and which namespaces may attach to it.
package gatewayistio

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
)

const (
	// Name is the component's name in a CCLComponentSet.
	Name = "gateway-istio"
	// Chart is the chart directory, relative to the repository root.
	Chart = "catalogs/cluster_base/gateway_istio"
)

// Values is the top-level values document for catalogs/cluster_base/gateway_istio.
//
// Nothing about the Gateway itself is configurable: other charts attach to it by its
// fixed name and namespace.
type Values struct {
	BearerAuthz *BearerAuthz `json:"bearerAuthz,omitempty"`
}

// BearerAuthz configures bearer-authz, the ext_authz service that checks bearer tokens
// at the Gateway. The chart's AuthorizationPolicy sends it every request but ACME
// HTTP-01 challenges, and a request passes only with the token that a Secret in the
// namespace serving its host on port 443 sets; see bearer-authz/ in this chart.
type BearerAuthz struct {
	// Image is the bearer-authz image. It must provide /bearer-authz. The chart ships
	// ghcr.io/nvidia/ccluster-bearer-authz at this repository's VERSION.
	Image *string `json:"image,omitempty"`
}

// Validate rejects an empty bearerAuthz.image, which would render a Deployment that cannot
// pull and so deny every request through the Gateway.
func (v Values) Validate() error {
	if v.BearerAuthz != nil && v.BearerAuthz.Image != nil && *v.BearerAuthz.Image == "" {
		return errors.New("bearerAuthz.image is empty; leave it unset for the default")
	}
	return nil
}

// New returns the gateway-istio chart entry, installed into namespace with values. The
// chart's objects are all in gateway-system, whatever namespace is.
func New(
	namespace string,
	values Values,
) (cclusternvidiacomv1alpha1.ComponentEntry, error) {
	return catalogs.Entry(Chart, namespace, values)
}

// Names of the objects Verify reads. The chart's templates fix them, and istiod derives
// gatewayService from the Gateway's name and class: <gateway>-<gatewayClassName>.
const (
	gatewayNamespace        = "gateway-system"
	gatewayName             = "ccl-gateway"
	gatewayService          = "ccl-gateway-istio"
	authorizationPolicyName = "bearer-authz"
	bearerAuthzService      = "bearer-authz"
)

// authorizationPolicyKind is read as metadata only, so the Verifier needs no Istio API
// type.
var authorizationPolicyKind = schema.GroupVersionKind{
	Group: "security.istio.io", Version: "v1", Kind: "AuthorizationPolicy",
}

// Verify checks that the shared Gateway serves tenant requests and checks their bearer
// tokens, in this order:
//
//   - The Gateway is Accepted and Programmed for its current generation.
//   - Its Service has a ready endpoint: Istio sets Programmed without waiting for the
//     gateway pods to be ready.
//   - The AuthorizationPolicy exists. Without it the Gateway checks no tokens.
//   - The bearer-authz Service has a ready endpoint. Without one the Gateway denies every
//     request.
//
// The istio component's extension provider is that component's configuration and is not
// checked here. The CCLClusterConfig spec is not consulted.
func Verify(ctx context.Context, r client.Reader, _ cclusternvidiacomv1alpha1.CCLClusterConfigSpec) error {
	if err := verifyGateway(ctx, r); err != nil {
		return err
	}
	if err := catalogs.VerifyServiceReady(ctx, r, gatewayNamespace, gatewayService); err != nil {
		return err
	}
	if err := verifyAuthorizationPolicy(ctx, r); err != nil {
		return err
	}
	return catalogs.VerifyServiceReady(ctx, r, gatewayNamespace, bearerAuthzService)
}

// verifyGateway returns nil when the Gateway is Accepted and Programmed for its current
// generation.
func verifyGateway(ctx context.Context, r client.Reader) error {
	key := client.ObjectKey{Namespace: gatewayNamespace, Name: gatewayName}
	var gw gatewayv1.Gateway
	if err := r.Get(ctx, key, &gw); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("no Gateway %s found", key)
		}
		return fmt.Errorf("reading Gateway %s: %w", key, err)
	}
	for _, t := range []string{gatewayv1.ConditionAccepted, gatewayv1.ConditionProgrammed} {
		c := apimeta.FindStatusCondition(gw.Status.Conditions, t)
		switch {
		case c == nil:
			return fmt.Errorf("no %s condition on Gateway %s", t, key)
		// Status goes before generation. The CRD's default condition, Unknown with
		// "Waiting for controller", has no generation, and its message says more.
		case c.Status != metav1.ConditionTrue:
			return fmt.Errorf("%s=%s on Gateway %s: %s: %s", t, c.Status, key, c.Reason, c.Message)
		case c.ObservedGeneration != gw.Generation:
			return fmt.Errorf("stale %s on Gateway %s: observed generation %d, want %d",
				t, key, c.ObservedGeneration, gw.Generation)
		}
	}
	return nil
}

// verifyAuthorizationPolicy returns nil when the AuthorizationPolicy exists.
func verifyAuthorizationPolicy(ctx context.Context, r client.Reader) error {
	key := client.ObjectKey{Namespace: gatewayNamespace, Name: authorizationPolicyName}
	policy := &metav1.PartialObjectMetadata{}
	policy.SetGroupVersionKind(authorizationPolicyKind)
	if err := r.Get(ctx, key, policy); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("no AuthorizationPolicy %s found", key)
		}
		return fmt.Errorf("reading AuthorizationPolicy %s: %w", key, err)
	}
	return nil
}
