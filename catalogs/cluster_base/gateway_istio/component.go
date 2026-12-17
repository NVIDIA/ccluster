/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package gatewayistio describes the values of catalogs/cluster_base/gateway_istio, the
// cluster's shared Gateway API Gateway, gateway-system/ccl-gateway, which istiod serves.
// templates/gateway.yaml describes its listeners and which namespaces may attach to it.
package gatewayistio

import (
	"errors"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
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
	// Image is the bearer-authz image. It must provide /bearer-authz. Unset, the chart
	// uses ghcr.io/nvidia/ccluster-bearer-authz at the image tag the control-plane
	// operator passes to every chart, the one built with the catalog revision the
	// operator deploys.
	Image *string `json:"image,omitempty"`
}

// Validate rejects an empty bearerAuthz.image, as compute_deployment does an empty
// sshInjectorImage: unset, not empty, selects the default.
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
