/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNormalizeHost(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"echo.example.com", "echo.example.com"},
		{"ECHO.Example.COM", "echo.example.com"},
		{"echo.example.com:443", "echo.example.com"},
		{"echo.example.com:18443", "echo.example.com"},
		{"echo.example.com:", "echo.example.com"},
		{"echo.example.com.", "echo.example.com"},
		{"echo.example.com..:443", "echo.example.com"},
		{"echo.example.com.:443", "echo.example.com"},
		{"[::1]", "[::1]"},
		{"[::1]:8080", "[::1]"},
		{"", ""},
	} {
		if got := normalizeHost(tt.in); got != tt.want {
			t.Errorf("normalizeHost(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestBearerToken(t *testing.T) {
	for _, tt := range []struct {
		name    string
		headers []string
		want    string
		wantOK  bool
	}{
		{"bearer token", []string{"Bearer abc.DEF-123"}, "abc.DEF-123", true},
		{"scheme in any case", []string{"bearer abc"}, "abc", true},
		{"scheme in upper case", []string{"BEARER abc"}, "abc", true},
		{"no header", nil, "", false},
		{"two headers", []string{"Bearer abc", "Bearer abc"}, "", false},
		{"empty token", []string{"Bearer "}, "", false},
		{"scheme only", []string{"Bearer"}, "", false},
		{"bare token", []string{"abc"}, "", false},
		{"other scheme", []string{"Basic abc"}, "", false},
		{"scheme without space", []string{"Bearerabc"}, "", false},
		{"two spaces", []string{"Bearer  abc"}, "", false},
		{"token with a space", []string{"Bearer abc def"}, "", false},
		{"token with a tab", []string{"Bearer abc\tdef"}, "", false},
		{"merged headers", []string{"Bearer abc, Bearer def"}, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			header := http.Header{}
			for _, v := range tt.headers {
				header.Add("Authorization", v)
			}
			got, ok := bearerToken(header)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("bearerToken(%q) = %q, %t, want %q, %t", tt.headers, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestCheckHandler(t *testing.T) {
	ctx := t.Context()
	tokens := newTokenIndex()
	tokens.setListenerSet(ctx, acceptedListenerSet("tenant-a", "echo-a", "echo-a.example.com"))
	tokens.setSecret(ctx, tokenSecret("tenant-a", "echo-a-bearer-token", "echo-a.example.com", "token-a"))
	// A deployment whose token Secret is missing.
	tokens.setListenerSet(ctx, acceptedListenerSet("tenant-a", "open", "open.example.com"))
	// Two namespaces serve this host, so every request to it is denied.
	tokens.setListenerSet(ctx, acceptedListenerSet("tenant-a", "both-a", "both.example.com"))
	tokens.setListenerSet(ctx, acceptedListenerSet("tenant-b", "both-b", "both.example.com"))
	tokens.setSecret(ctx, tokenSecret("tenant-a", "both-bearer-token", "both.example.com", "token-both"))

	tokens.markSynced(ctx)
	handler := checkHandler{tokens: tokens}

	for _, tt := range []struct {
		name          string
		host          string
		authorization string
		want          int
	}{
		{"served host without a Secret", "open.example.com", "", http.StatusForbidden},
		{"served host without a Secret, with any token", "open.example.com", "Bearer whatever", http.StatusForbidden},
		{"unserved host", "unknown.example.com", "Bearer token-a", http.StatusForbidden},
		{"protected host with its token", "echo-a.example.com", "Bearer token-a", http.StatusOK},
		{"protected host with port and case", "ECHO-A.example.com:443", "bearer token-a", http.StatusOK},
		{"protected host without token", "echo-a.example.com", "", http.StatusUnauthorized},
		{"protected host with port, without token", "echo-a.example.com:8443", "", http.StatusUnauthorized},
		{"protected host with trailing dot, without token", "echo-a.example.com.", "", http.StatusUnauthorized},
		{"protected host with wrong token", "echo-a.example.com", "Bearer token-b", http.StatusUnauthorized},
		{"protected host with token prefix", "echo-a.example.com", "Bearer token-", http.StatusUnauthorized},
		{"protected host with token suffix", "echo-a.example.com", "Bearer token-ab", http.StatusUnauthorized},
		{"protected host with token in other case", "echo-a.example.com", "Bearer TOKEN-A", http.StatusUnauthorized},
		{"protected host with bare token", "echo-a.example.com", "token-a", http.StatusUnauthorized},
		{"ambiguous host with its token", "both.example.com", "Bearer token-both", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			r.Host = tt.host
			if tt.authorization != "" {
				r.Header.Set("Authorization", tt.authorization)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Fatalf("status = %d, want %d", w.Code, tt.want)
			}
			if got := w.Header().Get("WWW-Authenticate"); (w.Code == http.StatusUnauthorized) != (got == "Bearer") {
				t.Errorf("WWW-Authenticate = %q on status %d", got, w.Code)
			}
		})
	}

	t.Run("before the caches sync", func(t *testing.T) {
		idx := newTokenIndex()
		idx.setListenerSet(ctx, acceptedListenerSet("tenant-a", "echo-a", "echo-a.example.com"))
		idx.setSecret(ctx, tokenSecret("tenant-a", "echo-a-bearer-token", "echo-a.example.com", "token-a"))
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = "echo-a.example.com"
		r.Header.Set("Authorization", "Bearer token-a")
		w := httptest.NewRecorder()
		checkHandler{tokens: idx}.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})
}

// tokenSecret returns a bearer token Secret as the deployment charts write it.
func tokenSecret(namespace, name, host, token string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   namespace,
			Name:        name,
			Labels:      map[string]string{tokenLabel: "true"},
			Annotations: map[string]string{hostAnnotation: host},
		},
		Data: map[string][]byte{tokenKey: []byte(token)},
	}
}
