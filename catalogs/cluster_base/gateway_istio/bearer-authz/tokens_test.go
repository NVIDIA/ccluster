/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"crypto/sha256"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"

	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
)

const (
	testHost  = "echo.example.com"
	testToken = "abc"
	tokenA    = "token-a"
)

func TestHostPolicies(t *testing.T) {
	secretA := cache.NewObjectName("tenant-a", "echo-bearer-token")
	secretA2 := cache.NewObjectName("tenant-a", "other-bearer-token")
	secretB := cache.NewObjectName("tenant-b", "echo-bearer-token")
	listenerA := cache.NewObjectName("tenant-a", "echo")
	listenerB := cache.NewObjectName("tenant-b", "echo")
	claim := func(token string) tokenClaim {
		return tokenClaim{host: testHost, digest: sha256.Sum256([]byte(token)), validToken: true}
	}

	for _, tt := range []struct {
		name               string
		claimBySecret      map[cache.ObjectName]tokenClaim
		hostsByListenerSet map[cache.ObjectName][]string
		// wantToken is the token the host requires, "" when every request is denied.
		wantToken string
	}{
		{
			name:               "served host without a Secret denies",
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
		},
		{
			name:               "Secret in the serving namespace sets the token",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: claim(tokenA)},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
			wantToken:          tokenA,
		},
		{
			name:               "Secret in another namespace does not set the token",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretB: claim("token-b")},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
		},
		{
			name:               "Secret in another namespace cannot override the token",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: claim(tokenA), secretB: claim("token-b")},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
			wantToken:          tokenA,
		},
		{
			name:          "Secret for a host no namespace serves denies",
			claimBySecret: map[cache.ObjectName]tokenClaim{secretA: claim(tokenA)},
		},
		{
			name:               "two serving namespaces, as while the host moves, deny",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: claim(tokenA)},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}, listenerB: {testHost}},
		},
		{
			name:               "two Secrets in the serving namespace deny",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: claim(tokenA), secretA2: claim("token-a2")},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
		},
		{
			name:               "invalid token denies",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: {host: testHost}},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
		},
		{
			name:               "Secret without a host denies",
			claimBySecret:      map[cache.ObjectName]tokenClaim{secretA: {validToken: true}},
			hostsByListenerSet: map[cache.ObjectName][]string{listenerA: {testHost}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policyByHost, _ := hostPolicies(tt.claimBySecret, tt.hostsByListenerSet)
			p := policyIn(policyByHost, testHost)
			if tt.wantToken == "" {
				if p.denial == "" {
					t.Errorf("policy = %+v, want a denial", p)
				}
			} else if p.denial != "" || !p.accepts(tt.wantToken) {
				t.Errorf("policy = %+v, want token %q", p, tt.wantToken)
			}
		})
	}
}

func TestServedHosts(t *testing.T) {
	for _, tt := range []struct {
		name   string
		modify func(*gatewayv1.ListenerSet)
		want   []string
	}{
		{name: "accepted listener", want: []string{testHost}},
		{
			name:   "hostname is normalized",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.Listeners[0].Hostname = new("ECHO.example.com.") },
			want:   []string{testHost},
		},
		{
			name:   "parent namespace defaults to the ListenerSet's",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Namespace = "gateway-system"; ls.Spec.ParentRef.Namespace = nil },
			want:   []string{testHost},
		},
		{
			name:   "other Gateway",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.ParentRef.Name = "other-gateway" },
		},
		{
			name:   "parent namespace defaults to a namespace without the Gateway",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.ParentRef.Namespace = nil },
		},
		{
			name:   "other parent kind",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.ParentRef.Kind = "ListenerSet" },
		},
		{
			name: "ListenerSet not accepted",
			modify: func(ls *gatewayv1.ListenerSet) {
				ls.Status.Conditions[0].Status = metav1.ConditionFalse
			},
		},
		{
			name: "listener not accepted",
			modify: func(ls *gatewayv1.ListenerSet) {
				ls.Status.Listeners[0].Conditions[0].Status = metav1.ConditionFalse
			},
		},
		{
			name: "listener conflicted",
			modify: func(ls *gatewayv1.ListenerSet) {
				ls.Status.Listeners[0].Conditions[1].Status = metav1.ConditionTrue
			},
		},
		{
			// A hostname edit bumps the generation; the old status says nothing about it.
			name:   "status from an older generation",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Generation = 2 },
		},
		{
			name:   "listener without status",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Status.Listeners = nil },
		},
		{
			name:   "listener on another port",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.Listeners[0].Port = 8443 },
		},
		{
			name:   "listener without hostname",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.Listeners[0].Hostname = nil },
		},
		{
			name:   "wildcard hostname",
			modify: func(ls *gatewayv1.ListenerSet) { ls.Spec.Listeners[0].Hostname = new("*.example.com") },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ls := acceptedListenerSet("tenant-a", "echo", testHost)
			if tt.modify != nil {
				tt.modify(ls)
			}
			if got := servedHosts(ls); !slices.Equal(got, tt.want) {
				t.Errorf("servedHosts() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTokenClaimOf(t *testing.T) {
	for _, tt := range []struct {
		name           string
		host           string
		token          string
		wantHost       string
		wantValidToken bool
	}{
		{"valid", "Echo.Example.com", testToken, testHost, true},
		{"missing host", "", testToken, "", true},
		{"host with port is normalized", "echo.example.com:443", testToken, testHost, true},
		{"wildcard host", "*.example.com", testToken, "", true},
		{"host that is not a DNS name", "echo_a.example.com", testToken, "", true},
		{"empty token", testHost, "", testHost, false},
		{"token with a newline", testHost, "abc\n", testHost, false},
		{"token with a space", testHost, "abc def", testHost, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := tokenClaimOf(tokenSecret("tenant-a", "echo-bearer-token", tt.host, tt.token))
			if got.host != tt.wantHost || got.validToken != tt.wantValidToken {
				t.Errorf("tokenClaimOf() = host %q validToken %t, want host %q validToken %t",
					got.host, got.validToken, tt.wantHost, tt.wantValidToken)
			}
		})
	}

	t.Run("missing token key", func(t *testing.T) {
		secret := tokenSecret("tenant-a", "echo-bearer-token", testHost, testToken)
		secret.Data = nil
		if got := tokenClaimOf(secret); got.validToken {
			t.Errorf("tokenClaimOf() validToken = true, want false")
		}
	})
}

// TestListenerOnAnotherPort checks that another namespace's listener for a host on a port
// other than httpsPort leaves the owner's token in force, rather than denying the host.
func TestListenerOnAnotherPort(t *testing.T) {
	ctx := t.Context()
	tokens := newTokenIndex()
	tokens.setListenerSet(ctx, acceptedListenerSet("tenant-a", "echo", testHost))
	tokens.setSecret(ctx, tokenSecret("tenant-a", "echo-bearer-token", testHost, tokenA))
	other := acceptedListenerSet("tenant-b", "echo", testHost)
	other.Spec.Listeners[0].Port = 8443
	tokens.setListenerSet(ctx, other)
	tokens.markSynced(ctx)
	assertAccepts(t, tokens, map[string]bool{tokenA: true})
}

func assertAccepts(t *testing.T, tokens *tokenIndex, want map[string]bool) {
	t.Helper()
	p := tokens.policyFor(testHost)
	if p.denial != "" {
		t.Fatalf("every request to %s is denied: %s", testHost, p.denial)
	}
	for token, accepted := range want {
		if got := p.accepts(token); got != accepted {
			t.Errorf("accepts(%q) = %t, want %t", token, got, accepted)
		}
	}
}

// acceptedListenerSet returns a ListenerSet on sharedGateway with one HTTPS listener for
// hostname, as Istio reports it once it serves the listener.
func acceptedListenerSet(namespace, name, hostname string) *gatewayv1.ListenerSet {
	accepted := func() []metav1.Condition {
		return []metav1.Condition{{Type: gatewayv1.ConditionAccepted, Status: metav1.ConditionTrue, ObservedGeneration: 1}}
	}
	return &gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Generation: 1},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{
				Group:     "gateway.networking.k8s.io",
				Kind:      "Gateway",
				Name:      sharedGateway.Name,
				Namespace: new(sharedGateway.Namespace),
			},
			Listeners: []gatewayv1.ListenerEntry{{Name: "https", Hostname: new(hostname), Port: httpsPort}},
		},
		Status: gatewayv1.ListenerSetStatus{
			Conditions: accepted(),
			Listeners: []gatewayv1.ListenerEntryStatus{{
				Name: "https",
				Conditions: append(accepted(), metav1.Condition{
					Type: gatewayv1.ListenerConditionConflicted, Status: metav1.ConditionFalse, ObservedGeneration: 1,
				}),
			}},
		},
	}
}
