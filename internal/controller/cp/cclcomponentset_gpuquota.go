/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	argov1 "github.com/NVIDIA/ccluster/internal/api/argocd/v1alpha1"
)

// The quota records this decision only while unregistering its plane.
// Read directly: a stale decision could start cascading deletion before detachment.
func (r *CCLComponentSetReconciler) gpuQuotaCleanupSkipped(ctx context.Context, set *v1alpha1.CCLComponentSet) (bool, error) {
	if set.Annotations[annotationGPUQuotaUID] == "" {
		return false, nil
	}
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	var quota v1alpha1.CCLGPUQuota
	err := reader.Get(ctx, client.ObjectKey{Namespace: set.Namespace, Name: set.Annotations[annotationGPUQuotaName]}, &quota)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return gpuQuotaOwned(set, &quota) && !quota.DeletionTimestamp.IsZero() &&
		meta.IsStatusConditionTrue(quota.Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped), nil
}

// Remove only Argo's cascade protection, including on an already terminating
// Application. Other finalizers keep their owners' cleanup guarantees.
func (r *CCLComponentSetReconciler) detachGPUQuotaApplication(ctx context.Context, owned map[string]*argov1.Application) (bool, error) {
	for _, name := range sortedNames(owned) {
		app := owned[name]
		before := app.DeepCopy()
		changed := controllerutil.RemoveFinalizer(app, argov1.ResourcesFinalizer)
		changed = controllerutil.RemoveFinalizer(app, argov1.ResourcesFinalizer+"/background") || changed
		if app.Spec.SyncPolicy != nil && app.Spec.SyncPolicy.Automated != nil {
			app.Spec.SyncPolicy.Automated = nil
			changed = true
		}
		if changed {
			return true, client.IgnoreNotFound(r.Patch(ctx, app,
				client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})))
		}
	}
	return false, nil
}
