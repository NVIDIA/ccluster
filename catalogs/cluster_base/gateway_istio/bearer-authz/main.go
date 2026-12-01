/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Command bearer-authz is the external authorization service of the shared Istio
// Gateway. A gateway-wide AuthorizationPolicy with action CUSTOM sends the headers of
// every request but ACME HTTP-01 challenges here, and the service answers whether the
// request carries the bearer token its host requires. Tokens come from Secrets the
// deployment charts write into tenant namespaces. Every deployment must set one, so a
// request to a host without a token is denied.
//
// It speaks Envoy's HTTP ext_authz protocol rather than gRPC: the check needs only the
// Host and Authorization headers, and HTTP keeps go-control-plane and gRPC out of the
// module.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

const (
	// checkAddr serves the ext_authz checks. The istio component's extension provider
	// and the chart's Service name port 8000.
	checkAddr = ":8000"
	// probeAddr serves /healthz and /readyz for the chart's probes.
	probeAddr = ":8081"
	// shutdownDelay keeps the service answering after SIGTERM while the gateway's
	// endpoint list drops the pod. A check sent to a closed server fails, and the
	// gateway denies the request.
	shutdownDelay = 5 * time.Second
	// shutdownTimeout bounds how long in-flight checks may run after the delay.
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 5 * time.Second
)

func main() {
	zapOpts := zap.Options{}
	zapOpts.BindFlags(flag.CommandLine)
	flag.Parse()

	log := zap.New(zap.UseFlagOptions(&zapOpts))
	// client-go's informers log through klog.
	klog.SetLogger(log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(logr.NewContext(ctx, log))
	stop()
	if err != nil {
		log.Error(err, "Stopped bearer-authz service")
		os.Exit(1)
	}
}

// run serves checks and probes until ctx is cancelled, then drains and shuts down.
func run(ctx context.Context) error {
	log := logr.FromContextOrDiscard(ctx)
	// In the pod, the in-cluster config; locally, --kubeconfig or KUBECONFIG.
	cfg, err := config.GetConfig()
	if err != nil {
		return fmt.Errorf("loading the Kubernetes client configuration: %w", err)
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return fmt.Errorf("creating the Kubernetes client: %w", err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return fmt.Errorf("creating the dynamic client: %w", err)
	}

	tokens := newTokenIndex()
	informersSynced, err := startInformers(ctx, tokens, kube, dyn)
	if err != nil {
		return err
	}
	go func() {
		if cache.WaitForCacheSync(ctx.Done(), informersSynced...) {
			log.Info("Synced Secret and ListenerSet caches")
			tokens.markSynced(ctx)
		}
	}()

	// Request contexts carry the logger, and SIGTERM does not cancel them.
	baseContext := func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	check := &http.Server{
		Addr: checkAddr,
		// The handler takes every path. A ServeMux would answer unclean paths, which
		// checks carry unchanged, with a redirect that Envoy returns to the client.
		Handler:           checkHandler{tokens: tokens},
		ReadHeaderTimeout: readHeaderTimeout,
		BaseContext:       baseContext,
		// Otherwise the server answers "OPTIONS *" with 200 itself, for any host.
		DisableGeneralOptionsHandler: true,
	}
	probes := http.NewServeMux()
	probes.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	probes.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !tokens.synced.Load() {
			http.Error(w, "caches not synced", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	probe := &http.Server{
		Addr:              probeAddr,
		Handler:           probes,
		ReadHeaderTimeout: readHeaderTimeout,
		BaseContext:       baseContext,
	}

	// Both ports are bound before the log line, so a port in use fails startup instead of
	// following "Started".
	errs := make(chan error, 2)
	for _, srv := range []*http.Server{check, probe} {
		// The error names the address, as in "listen tcp :8081: bind: address already in use".
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			return err
		}
		go func() {
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				errs <- fmt.Errorf("serving %s: %w", srv.Addr, err)
			}
		}()
	}
	log.Info("Started bearer-authz service", "checkAddr", checkAddr, "probeAddr", probeAddr,
		"gateway", sharedGateway.String())

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	log.Info("Started draining bearer-authz service", "delay", shutdownDelay.String())
	time.Sleep(shutdownDelay)
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	return errors.Join(check.Shutdown(shutdownCtx), probe.Shutdown(shutdownCtx))
}
