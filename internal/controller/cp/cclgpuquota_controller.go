/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/internal/remote"
)

const (
	gpuQuotaFinalizer               = "ccluster.nvidia.com/gpu-quota"
	annotationGPUQuotaName          = "ccluster.nvidia.com/gpu-quota-name"
	annotationGPUQuotaNamespace     = "ccluster.nvidia.com/gpu-quota-namespace"
	annotationGPUQuotaUID           = "ccluster.nvidia.com/gpu-quota-uid"
	gpuQuotaDependencyRetryInterval = 30 * time.Second
)

var gpuQuotaOwner = ownerAnnotations{annotationGPUQuotaName, annotationGPUQuotaNamespace}

// CCLGPUQuotaReconciler publishes standalone Queues. It accepts no workload
// bindings and never writes to an infra-plane cluster directly.
type CCLGPUQuotaReconciler struct {
	client.Client
	APIReader client.Reader
	// Now defaults to time.Now and keeps cleanup deadlines testable across restarts.
	Now             func() time.Time
	ArgoCDNamespace string
	RemoteClients   remote.ClientFactory
}

// +kubebuilder:rbac:groups=ccluster.nvidia.com,resources=cclgpuquotas,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=ccluster.nvidia.com,resources=cclgpuquotas/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ccluster.nvidia.com,resources=cclgpuquotas/finalizers,verbs=update
// +kubebuilder:rbac:groups=ccluster.nvidia.com,resources=cclcomponentsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list
// +kubebuilder:rbac:groups=kai.scheduler,resources=configs;schedulingshards,verbs=get;list
// +kubebuilder:rbac:groups=scheduling.run.ai,resources=queues,verbs=get

// reader avoids using a stale registration or ownership read to publish or finalize.
func (r *CCLGPUQuotaReconciler) reader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

func gpuQuotaResourceName(q *v1alpha1.CCLGPUQuota) string { return "cclq-" + string(q.UID) }

func gpuQuotaOwned(obj client.Object, q *v1alpha1.CCLGPUQuota) bool {
	return gpuQuotaOwner.claimedBy(obj, q) && obj.GetAnnotations()[annotationGPUQuotaUID] == string(q.UID)
}

func stampGPUQuota(obj client.Object, q *v1alpha1.CCLGPUQuota) {
	gpuQuotaOwner.stamp(obj, q)
	obj.GetAnnotations()[annotationGPUQuotaUID] = string(q.UID)
}

// Reconcile publishes desired policy and delegates rollout reporting to its set.
func (r *CCLGPUQuotaReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var q v1alpha1.CCLGPUQuota
	if err := r.reader().Get(ctx, req.NamespacedName, &q); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !q.DeletionTimestamp.IsZero() {
		return r.finalizeGPUQuota(ctx, &q)
	}
	base := q.DeepCopy()
	if controllerutil.AddFinalizer(&q, gpuQuotaFinalizer) {
		return ctrl.Result{}, r.Patch(ctx, &q, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
	}
	status := func(reason, message string) (ctrl.Result, error) {
		return r.gpuQuotaStatus(ctx, &q, false, reason, message)
	}
	var existing v1alpha1.CCLComponentSet
	err := r.reader().Get(ctx, client.ObjectKey{Namespace: q.Namespace, Name: gpuQuotaResourceName(&q)}, &existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if err == nil {
		if !gpuQuotaOwned(&existing, &q) {
			return status(v1alpha1.CCLGPUQuotaReasonComponentSetConflict, errGPUQuotaComponentSetConflict.Error())
		}
		if gpuQuotaComponentsMatch(existing.Spec.Components, gpuQuotaComponent(&q)) {
			return r.gpuQuotaPublicationStatus(ctx, &q, &existing)
		}
	}
	plane, reason, err := r.quotaInfraPlane(ctx, &q)
	if err != nil {
		if reason == "" {
			return ctrl.Result{}, err
		}
		return status(reason, err.Error())
	}
	available := meta.FindStatusCondition(plane.Status.Conditions, v1alpha1.CCLInfraPlaneConditionAvailable)
	if available == nil || available.Status != metav1.ConditionTrue || available.ObservedGeneration != plane.Generation {
		return status(v1alpha1.CCLGPUQuotaReasonInfraPlaneUnavailable, "CCLInfraPlane is not currently available")
	}
	remoteClient, err := r.gpuQuotaRemoteClient(ctx, plane, false)
	if err != nil && !errors.Is(err, errGPUQuotaRemoteCleanup) {
		return ctrl.Result{}, err
	}
	if err != nil {
		reason = gpuQuotaReadReason(err)
	} else {
		reason, err = verifyGPUQuotaScheduler(ctx, remoteClient)
	}
	if err != nil {
		result, statusErr := status(reason, err.Error())
		result.RequeueAfter = gpuQuotaDependencyRetryInterval
		return result, statusErr
	}
	// Record publication intent before a create that could succeed despite a timeout.
	if q.Status.ComponentSetName == "" {
		before := q.DeepCopy()
		q.Status.ComponentSetName = gpuQuotaResourceName(&q)
		q.Status.QueueName = gpuQuotaResourceName(&q)
		return ctrl.Result{}, r.Status().Patch(ctx, &q, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}
	set, err := r.publishGPUQuota(ctx, &q)
	if errors.Is(err, errGPUQuotaComponentSetConflict) {
		return status(v1alpha1.CCLGPUQuotaReasonComponentSetConflict, err.Error())
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	return r.gpuQuotaPublicationStatus(ctx, &q, set)
}

func (r *CCLGPUQuotaReconciler) gpuQuotaPublicationStatus(ctx context.Context, q *v1alpha1.CCLGPUQuota, set *v1alpha1.CCLComponentSet) (ctrl.Result, error) {
	if !set.DeletionTimestamp.IsZero() || set.Status.ObservedGeneration != set.Generation {
		return r.gpuQuotaStatus(ctx, q, false, v1alpha1.CCLGPUQuotaReasonPublishing, "Waited for the current quota CCLComponentSet rollout")
	}
	for _, kind := range []string{v1alpha1.CCLComponentSetConditionValidated, v1alpha1.CCLComponentSetConditionComponentsApplied, v1alpha1.CCLComponentSetConditionProgressing} {
		c := meta.FindStatusCondition(set.Status.Conditions, kind)
		if c == nil || c.ObservedGeneration != set.Generation {
			return r.gpuQuotaStatus(ctx, q, false, v1alpha1.CCLGPUQuotaReasonPublishing, "Waited for the current quota CCLComponentSet rollout")
		}
		want := metav1.ConditionTrue
		if kind == v1alpha1.CCLComponentSetConditionProgressing {
			want = metav1.ConditionFalse
		}
		if c.Status != want {
			return r.gpuQuotaStatus(ctx, q, false, c.Reason, c.Message)
		}
	}
	return r.gpuQuotaStatus(ctx, q, true, v1alpha1.CCLGPUQuotaReasonReady, "Published the current quota policy through CCLComponentSet")
}

func (r *CCLGPUQuotaReconciler) quotaInfraPlane(ctx context.Context, q *v1alpha1.CCLGPUQuota) (*v1alpha1.CCLInfraPlane, string, error) {
	var plane v1alpha1.CCLInfraPlane
	err := r.reader().Get(ctx, client.ObjectKey{Namespace: q.Namespace, Name: q.Spec.InfraPlaneRef.Name}, &plane)
	if apierrors.IsNotFound(err) {
		return nil, v1alpha1.CCLGPUQuotaReasonInfraPlaneNotFound, fmt.Errorf("CCLInfraPlane %q was not found", q.Spec.InfraPlaneRef.Name)
	}
	if err != nil {
		return nil, "", err
	}
	if q.DeletionTimestamp.IsZero() && !plane.DeletionTimestamp.IsZero() {
		return nil, v1alpha1.CCLGPUQuotaReasonInfraPlaneUnavailable, fmt.Errorf("CCLInfraPlane %q is being deleted", plane.Name)
	}
	return &plane, "", nil
}

func (r *CCLGPUQuotaReconciler) gpuQuotaRemoteClient(ctx context.Context, plane *v1alpha1.CCLInfraPlane, cleanup bool) (client.Client, error) {
	var secret corev1.Secret
	err := r.reader().Get(ctx, client.ObjectKey{Namespace: plane.Namespace, Name: plane.Spec.ClusterCredentialsRef.Name}, &secret)
	if apierrors.IsNotFound(err) && cleanup {
		// Unregister removes the source Secret immediately. The plane retains its
		// Argo mirror until its quotas have completed remote cleanup.
		if err := r.reader().Get(ctx, client.ObjectKey{Namespace: r.ArgoCDNamespace, Name: argoCDClusterName(plane.Namespace, plane.Name)}, &secret); err != nil {
			if apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("%w: cleanup credentials are missing: %w", errGPUQuotaRemoteCleanup, err)
			}
			return nil, err
		}
		if !infraPlaneOwner.claimedBy(&secret, plane) {
			return nil, errClusterSecretConflict
		}
	} else if err != nil {
		return nil, err
	}
	remoteClient, err := r.RemoteClients.ClientFor(&secret)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errGPUQuotaRemoteCleanup, err)
	}
	return remoteClient, nil
}

func gpuQuotaReadReason(err error) string {
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return v1alpha1.CCLGPUQuotaReasonAccessDenied
	}
	if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) || errors.Is(err, remote.ErrUnsupportedCredentials) || errors.Is(err, remote.ErrInvalidCredentials) {
		return v1alpha1.CCLGPUQuotaReasonDependencyUnavailable
	}
	return v1alpha1.CCLGPUQuotaReasonClusterUnreachable
}

func (r *CCLGPUQuotaReconciler) gpuQuotaStatus(ctx context.Context, q *v1alpha1.CCLGPUQuota, ready bool, reason, message string, additional ...metav1.Condition) (ctrl.Result, error) {
	base := q.DeepCopy()
	q.Status.ObservedGeneration = q.Generation
	q.Status.QueueName = gpuQuotaResourceName(q)
	set := func(kind string, value bool, why, text string) {
		state := metav1.ConditionFalse
		if value {
			state = metav1.ConditionTrue
		}
		meta.SetStatusCondition(&q.Status.Conditions, metav1.Condition{Type: kind, Status: state, Reason: why, Message: text, ObservedGeneration: q.Generation})
	}
	for _, c := range additional {
		c.ObservedGeneration = q.Generation
		meta.SetStatusCondition(&q.Status.Conditions, c)
	}
	set(v1alpha1.CCLGPUQuotaConditionReady, ready, reason, message)
	retired := q.Spec.AcceptingNewWorkloads != nil && !*q.Spec.AcceptingNewWorkloads
	retirementReason := v1alpha1.CCLGPUQuotaReasonActive
	if retired {
		retirementReason = v1alpha1.CCLGPUQuotaReasonRetired
	}
	set(v1alpha1.CCLGPUQuotaConditionRetired, retired, retirementReason, "Retirement preserves the Queue and its GPU limit")
	if !equality.Semantic.DeepEqual(base.Status, q.Status) {
		if err := r.Status().Patch(ctx, q, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}
	if !q.DeletionTimestamp.IsZero() {
		return ctrl.Result{RequeueAfter: teardownRetryInterval}, nil
	}
	return ctrl.Result{}, nil
}

func (r *CCLGPUQuotaReconciler) quotasForInfraPlane(ctx context.Context, obj client.Object) []reconcile.Request {
	var list v1alpha1.CCLGPUQuotaList
	if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list CCLGPUQuotas for CCLInfraPlane")
		return nil
	}
	var result []reconcile.Request
	for i := range list.Items {
		if list.Items[i].Spec.InfraPlaneRef.Name == obj.GetName() {
			result = append(result, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return result
}

// Route by expected name so deleting a conflicting set wakes its quota even
// without ownership annotations. Reconcile checks ownership before any writes.
func (r *CCLGPUQuotaReconciler) quotasForComponentSet(ctx context.Context, obj client.Object) []reconcile.Request {
	if !strings.HasPrefix(obj.GetName(), "cclq-") {
		return nil
	}
	var quotas v1alpha1.CCLGPUQuotaList
	if err := r.List(ctx, &quotas, client.InNamespace(obj.GetNamespace())); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list CCLGPUQuotas for CCLComponentSet", "name", obj.GetName(), "namespace", obj.GetNamespace())
		return nil
	}
	for _, quota := range quotas.Items {
		if gpuQuotaResourceName(&quota) == obj.GetName() {
			return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(&quota)}}
		}
	}
	return nil
}

func (r *CCLInfraPlaneReconciler) infraPlaneForGPUQuota(ctx context.Context, obj client.Object) []reconcile.Request {
	q, ok := obj.(*v1alpha1.CCLGPUQuota)
	if !ok {
		return nil
	}
	var plane v1alpha1.CCLInfraPlane
	if err := r.Get(ctx, client.ObjectKey{Namespace: q.Namespace, Name: q.Spec.InfraPlaneRef.Name}, &plane); err != nil {
		if !apierrors.IsNotFound(err) {
			logf.FromContext(ctx).Error(err, "Failed to read CCLInfraPlane for CCLGPUQuota", "quota", q.Name)
		}
		return nil
	}
	if plane.DeletionTimestamp.IsZero() {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(&plane)}}
}

func (r *CCLGPUQuotaReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&v1alpha1.CCLGPUQuota{}).
		Watches(&v1alpha1.CCLInfraPlane{}, handler.EnqueueRequestsFromMapFunc(r.quotasForInfraPlane)).
		Watches(&v1alpha1.CCLComponentSet{}, handler.EnqueueRequestsFromMapFunc(r.quotasForComponentSet)).
		Named("cclgpuquota").Complete(r)
}

func gpuQuotaDisplayName(q *v1alpha1.CCLGPUQuota) string {
	if name := strings.TrimSpace(q.Spec.DisplayName); name != "" {
		return name
	}
	return q.Name
}

// gpuQuotasByPlane uses direct reads so deletion does not miss a newly created quota.
func (r *CCLInfraPlaneReconciler) gpuQuotasByPlane(ctx context.Context, namespace string) (map[string][]string, error) {
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	var list v1alpha1.CCLGPUQuotaList
	if err := reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	result := make(map[string][]string)
	for _, q := range list.Items {
		result[q.Spec.InfraPlaneRef.Name] = append(result[q.Spec.InfraPlaneRef.Name], q.Name)
	}
	for _, names := range result {
		sort.Strings(names)
	}
	return result, nil
}

// API round trips can reorder values JSON; compare its meaning, not raw bytes.
func gpuQuotaComponentsMatch(components []v1alpha1.ComponentSpec, desired v1alpha1.ComponentSpec) bool {
	actualJSON, err := json.Marshal(components)
	if err != nil {
		return false
	}
	desiredJSON, err := json.Marshal([]v1alpha1.ComponentSpec{desired})
	if err != nil {
		return false
	}
	var actual, expected any
	if json.Unmarshal(actualJSON, &actual) != nil || json.Unmarshal(desiredJSON, &expected) != nil {
		return false
	}
	return equality.Semantic.DeepEqual(actual, expected)
}
