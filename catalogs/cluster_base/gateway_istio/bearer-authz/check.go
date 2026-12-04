/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"net/http"
	"strings"

	"github.com/go-logr/logr"
)

// checkHandler answers Envoy's HTTP ext_authz checks, which carry the original Host and
// the provider's listed headers. A 200 lets the request through. Envoy returns a 4xx to
// the client as it is, and answers a 5xx with the provider's statusOnError instead.
type checkHandler struct {
	tokens *tokenIndex
}

func (h checkHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := logr.FromContextOrDiscard(r.Context())
	host := normalizeHost(r.Host)
	// Until the caches sync no policy is built, so every host is denied here.
	policy := h.tokens.policyFor(host)
	if policy.denial != "" {
		log.V(1).Info("Denied request to host", "host", host, "reason", policy.denial)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	token, ok := bearerToken(r.Header)
	if !ok || !policy.accepts(token) {
		log.V(1).Info("Denied request without valid bearer token", "host", host, "tokenPresent", ok)
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "missing or invalid bearer token", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// normalizeHost reduces a Host header to the form the Gateway routes by: no port, no
// trailing dots, lower case. Normalizing more than Envoy does is safe: an extra spelling
// then needs a token for a host Envoy would not route.
func normalizeHost(host string) string {
	// The last colon starts a port, unless it is inside an IPv6 literal's brackets.
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	return strings.ToLower(strings.TrimRight(host, "."))
}

// bearerToken returns the token of an "Authorization: Bearer <token>" header. It
// accepts exactly one Authorization header, the scheme in any case (RFC 7235), one space
// and a token without whitespace.
func bearerToken(header http.Header) (string, bool) {
	values := header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}
