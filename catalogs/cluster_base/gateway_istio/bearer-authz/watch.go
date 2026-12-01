/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
)

// listenerSets is the ListenerSet resource. No generated client exists for the mirror
// type, so the informer is dynamic and converts each object on its way into the cache.
var listenerSets = gatewayv1.GroupVersion.WithResource("listenersets")

// startInformers feeds tokens from the bearer token Secrets, selected by label in every
// namespace, and from every ListenerSet. The returned functions report when each handler
// has processed its informer's initial list.
func startInformers(
	ctx context.Context,
	tokens *tokenIndex,
	kube kubernetes.Interface,
	dyn dynamic.Interface,
) ([]cache.InformerSynced, error) {
	secretFactory := informers.NewSharedInformerFactoryWithOptions(kube, 0,
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.LabelSelector = tokenLabel + "=true"
		}))
	secretHandler, err := secretFactory.Core().V1().Secrets().Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { tokens.setSecret(ctx, obj.(*corev1.Secret)) },
		UpdateFunc: func(_, obj any) { tokens.setSecret(ctx, obj.(*corev1.Secret)) },
		DeleteFunc: func(obj any) {
			if name, err := cache.DeletionHandlingObjectToName(obj); err == nil {
				tokens.removeSecret(ctx, name)
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("adding the Secret event handler: %w", err)
	}

	listenerSetFactory := dynamicinformer.NewDynamicSharedInformerFactory(dyn, 0)
	listenerSetInformer := listenerSetFactory.ForResource(listenerSets).Informer()
	// The cache then holds the small typed object rather than the unstructured one with
	// its managed fields, and each object is converted once.
	if err := listenerSetInformer.SetTransform(listenerSetOf); err != nil {
		return nil, fmt.Errorf("setting the ListenerSet transform: %w", err)
	}
	listenerSetHandler, err := listenerSetInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj any) { tokens.setListenerSet(ctx, obj.(*gatewayv1.ListenerSet)) },
		UpdateFunc: func(_, obj any) { tokens.setListenerSet(ctx, obj.(*gatewayv1.ListenerSet)) },
		DeleteFunc: func(obj any) {
			if name, err := cache.DeletionHandlingObjectToName(obj); err == nil {
				tokens.removeListenerSet(ctx, name)
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("adding the ListenerSet event handler: %w", err)
	}

	secretFactory.Start(ctx.Done())
	listenerSetFactory.Start(ctx.Done())
	return []cache.InformerSynced{secretHandler.HasSynced, listenerSetHandler.HasSynced}, nil
}

// listenerSetOf converts the dynamic informer's object into the mirror type, without the
// managed fields and annotations the service never reads. Any other object passes through:
// client-go's watch-list path transforms the initial list twice, so an object can arrive
// already converted.
func listenerSetOf(obj any) (any, error) {
	u, ok := obj.(*unstructured.Unstructured)
	if !ok {
		return obj, nil
	}
	ls := &gatewayv1.ListenerSet{}
	// The mirror's fields are a subset of the CRD schema, so an object the API server
	// accepted converts.
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.UnstructuredContent(), ls); err != nil {
		return nil, fmt.Errorf("converting ListenerSet: %w", err)
	}
	ls.ManagedFields = nil
	ls.Annotations = nil
	return ls, nil
}
