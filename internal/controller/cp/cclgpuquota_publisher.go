/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	v1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	kaischeduler "github.com/NVIDIA/ccluster/catalogs/cluster_base/kai_scheduler"
	kaigpuquota "github.com/NVIDIA/ccluster/catalogs/resources/kai_gpu_quota"
	argov1 "github.com/NVIDIA/ccluster/internal/api/argocd/v1alpha1"
	kaiv1 "github.com/NVIDIA/ccluster/internal/api/kai/v1"
	kaiv2 "github.com/NVIDIA/ccluster/internal/api/kai/v2"
)

const (
	gpuQuotaComponentName      = "queue"
	gpuQuotaCleanupRetryWindow = 3 * time.Minute
)

var (
	errGPUQuotaComponentSetConflict = errors.New("CCLComponentSet is not owned by this CCLGPUQuota UID")
	errGPUQuotaRemoteCleanup        = errors.New("could not access remote quota resources")
)

func gpuQuotaComponent(q *v1alpha1.CCLGPUQuota) v1alpha1.ComponentSpec {
	entry, _ := kaigpuquota.New(corev1.NamespaceDefault, kaigpuquota.Values{
		Name: gpuQuotaResourceName(q), DisplayName: gpuQuotaDisplayName(q), QuotaUID: string(q.UID), GPULimit: q.Spec.GPULimit,
	})
	return v1alpha1.ComponentSpec{Name: gpuQuotaComponentName, InfraPlaneRef: v1alpha1.LocalObjectReference{Name: q.Spec.InfraPlaneRef.Name}, ComponentEntry: entry}
}

func (r *CCLGPUQuotaReconciler) publishGPUQuota(ctx context.Context, q *v1alpha1.CCLGPUQuota) (*v1alpha1.CCLComponentSet, error) {
	var result *v1alpha1.CCLComponentSet
	err := retry.OnError(retry.DefaultBackoff, staleRead, func() error {
		set := &v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Namespace: q.Namespace, Name: gpuQuotaResourceName(q)}}
		if err := r.reader().Get(ctx, client.ObjectKeyFromObject(set), set); client.IgnoreNotFound(err) != nil {
			return err
		}
		if set.ResourceVersion != "" && !gpuQuotaOwned(set, q) {
			return errGPUQuotaComponentSetConflict
		}
		result = set
		if !set.DeletionTimestamp.IsZero() {
			return nil
		}
		before := set.DeepCopy()
		stampGPUQuota(set, q)
		set.Spec.Components = []v1alpha1.ComponentSpec{gpuQuotaComponent(q)}
		_, err := createOrPatchArgoCDObject(ctx, r.Client, before, set, set.Spec)
		return err
	})
	return result, err
}

func verifyGPUQuotaScheduler(ctx context.Context, reader client.Reader) (string, error) {
	if err := kaischeduler.Verify(ctx, reader, v1alpha1.CCLClusterConfigSpec{}); err != nil {
		// The verifier wraps failed API reads; missing or unready KAI is
		// reported directly. Preserve the read failure's classification.
		if errors.Unwrap(err) != nil {
			return gpuQuotaReadReason(err), err
		}
		return v1alpha1.CCLGPUQuotaReasonDependencyUnavailable, err
	}
	var shards kaiv1.SchedulingShardList
	if err := reader.List(ctx, &shards); err != nil {
		return gpuQuotaReadReason(err), err
	}
	if len(shards.Items) != 1 || shards.Items[0].Name != kaiv1.DefaultSchedulingShardName || shards.Items[0].Spec.PartitionLabelValue != "" {
		return v1alpha1.CCLGPUQuotaReasonUnsupportedTopology, errors.New("quota publication requires exactly one unpartitioned default KAI SchedulingShard")
	}
	return "", nil
}

// finalizeGPUQuota leaves Application writes and cascading deletion to the
// component-set controller, then confirms the live Queue is gone.
func (r *CCLGPUQuotaReconciler) finalizeGPUQuota(ctx context.Context, q *v1alpha1.CCLGPUQuota) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(q, gpuQuotaFinalizer) {
		return ctrl.Result{}, nil
	}
	blocked := func(message string) (ctrl.Result, error) {
		return r.gpuQuotaStatus(ctx, q, false, v1alpha1.CCLGPUQuotaReasonCleanupBlocked, message)
	}
	var set v1alpha1.CCLComponentSet
	err := r.reader().Get(ctx, client.ObjectKey{Namespace: q.Namespace, Name: gpuQuotaResourceName(q)}, &set)
	setMissing := apierrors.IsNotFound(err)
	if err != nil && !setMissing {
		return ctrl.Result{}, err
	}
	if !setMissing && !gpuQuotaOwned(&set, q) {
		return blocked("CCLComponentSet ownership differs; refused quota cleanup")
	}
	if !setMissing || q.Status.ComponentSetName != "" {
		plane, reason, err := r.quotaInfraPlane(ctx, q)
		if err != nil {
			if reason == "" {
				return ctrl.Result{}, err
			}
			return blocked(err.Error())
		}
		var app argov1.Application
		err = r.reader().Get(ctx, client.ObjectKey{Namespace: q.Namespace, Name: applicationName(gpuQuotaResourceName(q), gpuQuotaComponentName)}, &app)
		appMissing := apierrors.IsNotFound(err) || meta.IsNoMatchError(err)
		if err != nil && !appMissing {
			return ctrl.Result{}, err
		}
		expectedSet := &v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Name: gpuQuotaResourceName(q), Namespace: q.Namespace}}
		stampGPUQuota(expectedSet, q)
		if !appMissing && !componentSetOwner.ownedBy(&app, expectedSet) {
			return blocked("Application ownership differs; refused quota cleanup")
		}
		queueMissing, message, err := r.gpuQuotaCleanupForDeletion(ctx, plane, q)
		if err != nil {
			return ctrl.Result{}, err
		}
		if message != "" {
			return blocked(message)
		}
		if !setMissing {
			if set.DeletionTimestamp.IsZero() {
				if err := r.Delete(ctx, &set, client.Preconditions{UID: &set.UID}); client.IgnoreNotFound(err) != nil {
					return ctrl.Result{}, err
				}
			}
			return r.gpuQuotaStatus(ctx, q, false, v1alpha1.CCLGPUQuotaReasonDeleting, "Waited for the quota CCLComponentSet and Queue to be removed")
		}
		if !queueMissing || !appMissing {
			return blocked(fmt.Sprintf("Quota Queue %q or Application %q remains; remove it before completing deletion", gpuQuotaResourceName(q), applicationName(gpuQuotaResourceName(q), gpuQuotaComponentName)))
		}
	}
	before := q.DeepCopy()
	controllerutil.RemoveFinalizer(q, gpuQuotaFinalizer)
	return ctrl.Result{}, client.IgnoreNotFound(r.Patch(ctx, q, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})))
}

// gpuQuotaCleanupForDeletion confirms remote cleanup or persists the unregister
// decision before any local teardown can discard Argo's cascade protection.
func (r *CCLGPUQuotaReconciler) gpuQuotaCleanupForDeletion(ctx context.Context, plane *v1alpha1.CCLInfraPlane, q *v1alpha1.CCLGPUQuota) (bool, string, error) {
	// Retries finish only local teardown, even if connectivity has returned.
	if meta.IsStatusConditionTrue(q.Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped) {
		return true, "", nil
	}
	reader, err := r.gpuQuotaRemoteClient(ctx, plane, true)
	if errors.Is(err, errClusterSecretConflict) {
		return false, err.Error(), nil
	}
	if err != nil && !errors.Is(err, errGPUQuotaRemoteCleanup) {
		return false, "", err
	}
	if err == nil {
		var queue *kaiv2.Queue
		var message string
		queue, message, err = gpuQuotaCleanupQueue(ctx, reader, q)
		if err == nil {
			return queue == nil && message == "", message, nil
		}
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	if plane.DeletionTimestamp.IsZero() || now.Before(plane.DeletionTimestamp.Add(gpuQuotaCleanupRetryWindow)) {
		return false, err.Error(), nil
	}
	message := fmt.Sprintf("Skipped remote Queue cleanup during CCLInfraPlane deletion; remote resources may remain: %v", err)
	_, statusErr := r.gpuQuotaStatus(ctx, q, false, v1alpha1.CCLGPUQuotaReasonCleanupSkipped, message,
		metav1.Condition{Type: v1alpha1.CCLGPUQuotaConditionCleanupSkipped, Status: metav1.ConditionTrue,
			Reason: v1alpha1.CCLGPUQuotaReasonCleanupSkipped, Message: message})
	if statusErr != nil {
		return false, "", statusErr
	}
	logf.FromContext(ctx).Info("Skipped remote CCLGPUQuota cleanup", "quota", q.Name, "namespace", q.Namespace, "queue", gpuQuotaResourceName(q), "infraPlane", plane.Name, "error", err)
	return true, "", nil
}

// gpuQuotaCleanupQueue refuses deletion while consumers remain or ownership is unknown.
func gpuQuotaCleanupQueue(ctx context.Context, reader client.Reader, q *v1alpha1.CCLGPUQuota) (*kaiv2.Queue, string, error) {
	var pods corev1.PodList
	if err := reader.List(ctx, &pods, client.MatchingLabels{"kai.scheduler/queue": gpuQuotaResourceName(q)}); err != nil {
		return nil, "", fmt.Errorf("%w: could not verify Queue consumers: %w", errGPUQuotaRemoteCleanup, err)
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			return nil, "queue still has Pods; remove consumers before deleting this publisher-only quota", nil
		}
	}
	var queue kaiv2.Queue
	if err := reader.Get(ctx, client.ObjectKey{Name: gpuQuotaResourceName(q)}, &queue); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("%w: could not confirm Queue removal: %w", errGPUQuotaRemoteCleanup, err)
	}
	if queue.Annotations[annotationGPUQuotaUID] != string(q.UID) {
		return nil, "remaining Queue ownership differs; refused quota cleanup", nil
	}
	return &queue, "", nil
}
