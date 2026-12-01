/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/NVIDIA/ccluster/catalogs/deployments"
	dynamodeployment "github.com/NVIDIA/ccluster/catalogs/deployments/dynamo_deployment"
	inferencedeployment "github.com/NVIDIA/ccluster/catalogs/deployments/inference_deployment"
)

// TestEndpointValidate: the domain and a bearer token are required, the token may not
// carry whitespace the authorization service never accepts, a certificate authority is
// rejected because the Gateway cannot check clients against it, and so is an
// implementation the edge library has no templates for.
func TestEndpointValidate(t *testing.T) {
	istio, envoy := deployments.Istio, deployments.GatewayImplementation("envoy-gateway")
	for _, tt := range []struct {
		name    string
		edit    func(*deployments.Endpoint)
		wantErr error // nil for a valid endpoint
	}{
		{name: "domain and token", edit: func(*deployments.Endpoint) {}},
		{name: "no domain", edit: func(e *deployments.Endpoint) { e.Domain = "" }, wantErr: deployments.ErrMissingValue},
		{
			name:    "no token",
			edit:    func(e *deployments.Endpoint) { e.EndpointBearerToken = nil },
			wantErr: deployments.ErrMissingValue,
		},
		{
			name:    "empty token",
			edit:    func(e *deployments.Endpoint) { e.EndpointBearerToken = new("") },
			wantErr: deployments.ErrMissingValue,
		},
		{
			name:    "token with a space",
			edit:    func(e *deployments.Endpoint) { e.EndpointBearerToken = new("s3cret token") },
			wantErr: deployments.ErrInvalidValue,
		},
		{
			name:    "token with a trailing newline",
			edit:    func(e *deployments.Endpoint) { e.EndpointBearerToken = new("s3cret\n") },
			wantErr: deployments.ErrInvalidValue,
		},
		{
			name: "blank certificate authority",
			edit: func(e *deployments.Endpoint) { e.EndpointCertificateAuthority = new(" ") },
		},
		{
			name:    "certificate authority",
			edit:    func(e *deployments.Endpoint) { e.EndpointCertificateAuthority = new("-----BEGIN CERTIFICATE-----") },
			wantErr: deployments.ErrInvalidValue,
		},
		{name: "istio", edit: func(e *deployments.Endpoint) { e.GatewayImplementation = &istio }},
		{
			name:    "unsupported implementation",
			edit:    func(e *deployments.Endpoint) { e.GatewayImplementation = &envoy },
			wantErr: deployments.ErrInvalidValue,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			endpoint := deployments.Endpoint{Domain: "edge-1.team-a.example.com", EndpointBearerToken: new("s3cret")}
			tt.edit(&endpoint)
			err := endpoint.Validate()
			if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestChartsValidateEndpoint: the charts that embed Endpoint report its errors.
func TestChartsValidateEndpoint(t *testing.T) {
	pem := "-----BEGIN CERTIFICATE-----"
	endpoint := deployments.Endpoint{EndpointCertificateAuthority: &pem}
	for chart, validate := range map[string]func() error{
		inferencedeployment.Chart: inferencedeployment.Values{Endpoint: endpoint}.Validate,
		dynamodeployment.Chart:    dynamodeployment.Values{Endpoint: endpoint}.Validate,
	} {
		if err := validate(); err == nil || !strings.Contains(err.Error(), "endpointCertificateAuthority") {
			t.Errorf("%s: Validate() = %v, want the Endpoint's endpointCertificateAuthority error", chart, err)
		}
	}
}
