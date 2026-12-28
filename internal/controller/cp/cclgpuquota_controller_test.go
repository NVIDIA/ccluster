/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

import (
	"context"
	"errors"
	"time"

	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	v1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	kaigpuquota "github.com/NVIDIA/ccluster/catalogs/resources/kai_gpu_quota"
	argov1 "github.com/NVIDIA/ccluster/internal/api/argocd/v1alpha1"
	kaiv1 "github.com/NVIDIA/ccluster/internal/api/kai/v1"
	kaiv2 "github.com/NVIDIA/ccluster/internal/api/kai/v2"
	"github.com/NVIDIA/ccluster/internal/remote"
)

var _ = Describe("CCLGPUQuota publisher", func() {
	var namespace string
	var plane *v1alpha1.CCLInfraPlane
	var quota *v1alpha1.CCLGPUQuota
	var remoteClient client.WithWatch
	var reconciler *CCLGPUQuotaReconciler
	var setReconciler *CCLComponentSetReconciler
	var request ctrl.Request

	current := func() metav1.Condition {
		return metav1.Condition{Type: kaiv1.ConditionAvailable, Status: metav1.ConditionTrue, Reason: "Available", ObservedGeneration: 1, LastTransitionTime: metav1.Now()}
	}
	load := func() *v1alpha1.CCLGPUQuota {
		q := &v1alpha1.CCLGPUQuota{}
		Expect(k8sClient.Get(ctx, request.NamespacedName, q)).To(Succeed())
		return q
	}
	run := func() {
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		var set v1alpha1.CCLComponentSet
		key := client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}
		if err := k8sClient.Get(ctx, key, &set); err == nil {
			for range 2 {
				_, err := setReconciler.Reconcile(ctx, ctrl.Request{NamespacedName: key})
				Expect(err).NotTo(HaveOccurred())
			}
		}
		_, err = reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
	}
	publish := func() { run(); run(); run() }
	application := func() *argov1.Application {
		a := &argov1.Application{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: applicationName(gpuQuotaResourceName(quota), gpuQuotaComponentName)}, a)).To(Succeed())
		return a
	}
	readyReason := func() string {
		c := meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)
		Expect(c).NotTo(BeNil())
		return c.Reason
	}
	queueObject := func(q *v1alpha1.CCLGPUQuota) *kaiv2.Queue {
		resources := map[string]kaiv2.ResourceQuota{}
		for _, name := range []string{"cpu", "memory", "gpu"} {
			value := float64(-1)
			if name == "gpu" {
				value = float64(q.Spec.GPULimit)
			}
			resources[name] = kaiv2.ResourceQuota{Quota: value, Limit: value, OverQuotaWeight: 1}
		}
		return &kaiv2.Queue{ObjectMeta: metav1.ObjectMeta{Name: gpuQuotaResourceName(q), Annotations: map[string]string{annotationGPUQuotaUID: string(q.UID)}}, Spec: kaiv2.QueueSpec{DisplayName: gpuQuotaDisplayName(q), Resources: resources}}
	}
	syncApplication := func() {
		a := application()
		a.Status = &argov1.ApplicationStatus{Health: argov1.ApplicationHealthStatus{Status: argov1.HealthStatusHealthy}, Sync: argov1.ApplicationSyncStatus{Status: argov1.SyncStatusSynced, ComparedTo: argov1.ComparedTo{Source: a.Spec.Source, Destination: a.Spec.Destination, IgnoreDifferences: a.Spec.IgnoreDifferences}}}
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
	}
	makeReady := func() {
		publish()
		syncApplication()
		Expect(remoteClient.Create(ctx, queueObject(load()))).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
	}
	BeforeEach(func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "quota-test-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		plane = &v1alpha1.CCLInfraPlane{ObjectMeta: metav1.ObjectMeta{Name: "gpu-a", Namespace: namespace}, Spec: v1alpha1.CCLInfraPlaneSpec{ClusterCredentialsRef: v1alpha1.LocalObjectReference{Name: "credentials"}}}
		Expect(k8sClient.Create(ctx, plane)).To(Succeed())
		plane.Status.ObservedGeneration = plane.Generation
		plane.Status.Conditions = []metav1.Condition{{Type: v1alpha1.CCLInfraPlaneConditionAvailable, Status: metav1.ConditionTrue, Reason: "Registered", ObservedGeneration: plane.Generation, LastTransitionTime: metav1.Now()}}
		Expect(k8sClient.Status().Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: plane.Spec.ClusterCredentialsRef.Name}})).To(Succeed())
		remoteClient = fake.NewClientBuilder().WithScheme(k8sClient.Scheme()).WithObjects(
			&kaiv1.Config{ObjectMeta: metav1.ObjectMeta{Name: kaiv1.ConfigName, Generation: 1}, Status: kaiv1.ConfigStatus{Conditions: []metav1.Condition{current()}}},
			&kaiv1.SchedulingShard{ObjectMeta: metav1.ObjectMeta{Name: kaiv1.DefaultSchedulingShardName, Generation: 1}, Status: kaiv1.SchedulingShardStatus{Conditions: []metav1.Condition{current()}}},
		).Build()
		reconciler = &CCLGPUQuotaReconciler{Client: k8sClient, APIReader: k8sClient, ArgoCDNamespace: namespace, RemoteClients: remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return remoteClient, nil })}
		setReconciler = &CCLComponentSetReconciler{Client: k8sClient, CatalogRepoURL: "https://github.com/NVIDIA/ccluster", CatalogRevision: "test-sha"}
		quota = &v1alpha1.CCLGPUQuota{ObjectMeta: metav1.ObjectMeta{Name: "quota-training", Namespace: namespace}, Spec: v1alpha1.CCLGPUQuotaSpec{InfraPlaneRef: v1alpha1.LocalObjectReference{Name: plane.Name}, DisplayName: "Training", GPULimit: 3}}
		Expect(k8sClient.Create(ctx, quota)).To(Succeed())
		request = ctrl.Request{NamespacedName: client.ObjectKeyFromObject(quota)}
		DeferCleanup(func() {
			var apps argov1.ApplicationList
			Expect(k8sClient.List(ctx, &apps, client.InNamespace(namespace))).To(Succeed())
			for i := range apps.Items {
				a := &apps.Items[i]
				a.Finalizers = nil
				Expect(k8sClient.Update(ctx, a)).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, a))).To(Succeed())
			}
			var sets v1alpha1.CCLComponentSetList
			Expect(k8sClient.List(ctx, &sets, client.InNamespace(namespace))).To(Succeed())
			for i := range sets.Items {
				set := &sets.Items[i]
				set.Finalizers = nil
				Expect(k8sClient.Update(ctx, set)).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, set))).To(Succeed())
			}
			var qs v1alpha1.CCLGPUQuotaList
			Expect(k8sClient.List(ctx, &qs, client.InNamespace(namespace))).To(Succeed())
			for i := range qs.Items {
				q := &qs.Items[i]
				q.Finalizers = nil
				Expect(k8sClient.Update(ctx, q)).To(Succeed())
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, q))).To(Succeed())
			}
		})
	})

	It("publishes exactly one standalone Queue chart beside its quota", func() {
		publish()
		a := application()
		Expect(a.OwnerReferences).To(BeEmpty())
		Expect(a.Annotations[annotationGPUQuotaUID]).To(BeEmpty())
		set := &v1alpha1.CCLComponentSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}, set)).To(Succeed())
		Expect(gpuQuotaOwned(set, quota)).To(BeTrue())
		Expect(set.OwnerReferences).To(BeEmpty())
		Expect(a.Finalizers).To(ContainElement(argov1.ResourcesFinalizer))
		Expect(a.Spec.Source.Path).To(Equal(kaigpuquota.Chart))
		Expect(a.Spec.Destination.Name).To(Equal(argoCDClusterName(namespace, plane.Name)))
		Expect(a.Spec.Project).To(Equal(namespace))
		var values kaigpuquota.Values
		Expect(json.Unmarshal(set.Spec.Components[0].Values.Raw, &values)).To(Succeed())
		Expect(values.Name).To(Equal(gpuQuotaResourceName(quota)))
		Expect(values.GPULimit).To(Equal(int64(3)))
		Expect(readyReason()).To(Equal(v1alpha1.CCLComponentSetReasonWaveSyncing))
	})

	It("requires current ComponentSet status and propagates failed sync details without remote polling", func() {
		makeReady()
		q := load()
		q.Spec.GPULimit = 5
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonPublishing))
		var set v1alpha1.CCLComponentSet
		key := client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}
		Expect(k8sClient.Get(ctx, key, &set)).To(Succeed())
		Expect(set.Status.ObservedGeneration).NotTo(Equal(set.Generation))
		// A failed remote dependency must not obstruct observing an existing set.
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) {
			Fail("unexpected remote call during status reporting")
			return nil, nil
		})
		_, err = reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonPublishing))
		set.Status.ObservedGeneration = set.Generation
		for i := range set.Status.Conditions {
			set.Status.Conditions[i].ObservedGeneration = set.Generation
		}
		meta.SetStatusCondition(&set.Status.Conditions, metav1.Condition{Type: v1alpha1.CCLComponentSetConditionProgressing,
			Status: metav1.ConditionTrue, ObservedGeneration: set.Generation, Reason: v1alpha1.CCLComponentSetReasonWaveSyncFailed,
			Message: "Queue sync failed: admission rejected gpu quota", LastTransitionTime: metav1.Now()})
		Expect(k8sClient.Status().Update(ctx, &set)).To(Succeed())
		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeZero())
		ready := meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(v1alpha1.CCLComponentSetReasonWaveSyncFailed))
		Expect(ready.Message).To(Equal("Queue sync failed: admission rejected gpu quota"))
		Expect(ready.ObservedGeneration).To(Equal(load().Generation))
		meta.SetStatusCondition(&set.Status.Conditions, metav1.Condition{Type: v1alpha1.CCLComponentSetConditionProgressing,
			Status: metav1.ConditionFalse, ObservedGeneration: set.Generation, Reason: v1alpha1.CCLComponentSetReasonRolloutComplete,
			Message: "Completed", LastTransitionTime: metav1.Now()})
		Expect(k8sClient.Status().Update(ctx, &set)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
		version := load().ResourceVersion
		_, err = reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(load().ResourceVersion).To(Equal(version))
	})

	It("reports an Argo CD sync failure through the ordinary ComponentSet controller", func() {
		makeReady()
		a := application()
		a.Status.OperationState = &argov1.OperationState{Phase: argov1.OperationFailed,
			Message:    "admission rejected Queue configuration",
			SyncResult: &argov1.SyncOperationResult{Source: a.Spec.Source}}
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		c := meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)
		Expect(c.Status).To(Equal(metav1.ConditionFalse))
		Expect(c.Reason).To(Equal(v1alpha1.CCLComponentSetReasonWaveSyncFailed))
		Expect(c.Message).To(ContainSubstring("admission rejected Queue configuration"))
		syncApplication()
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
	})

	It("follows a replaced registration by name while retaining quota resource identity", func() {
		makeReady()
		appUID := application().UID
		q := load()
		q.Spec.InfraPlaneRef.Name = "different"
		Expect(apierrors.IsInvalid(k8sClient.Update(ctx, q))).To(BeTrue())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		replacement := &v1alpha1.CCLInfraPlane{ObjectMeta: metav1.ObjectMeta{Name: plane.Name, Namespace: namespace}, Spec: plane.Spec}
		Expect(k8sClient.Create(ctx, replacement)).To(Succeed())
		Expect(replacement.UID).NotTo(Equal(plane.UID))
		replacement.Status = plane.Status
		Expect(k8sClient.Status().Update(ctx, replacement)).To(Succeed())
		q = load()
		q.Spec.GPULimit = 5
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		run()
		syncApplication()
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
		Expect(application().UID).To(Equal(appUID))
		Expect(application().Spec.Destination.Name).To(Equal(argoCDClusterName(namespace, replacement.Name)))
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		run()
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
	})

	It("does not publish if publication intent could not be persisted", func() {
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		writer, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		reconciler.Client = interceptor.NewClient(writer, interceptor.Funcs{
			SubResourcePatch: func(ctx context.Context, c client.Client, subresource string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				if subresource == "status" {
					return apierrors.NewConflict(v1alpha1.GroupVersion.WithResource("cclgpuquotas").GroupResource(), quota.Name, errors.New("concurrent status update"))
				}
				return c.SubResource(subresource).Patch(ctx, obj, patch, opts...)
			},
		})
		_, err = reconciler.Reconcile(ctx, request)
		Expect(apierrors.IsConflict(err)).To(BeTrue())
		var sets v1alpha1.CCLComponentSetList
		Expect(k8sClient.List(ctx, &sets, client.InNamespace(namespace))).To(Succeed())
		Expect(sets.Items).To(BeEmpty())
		Expect(load().Status.ComponentSetName).To(BeEmpty())
	})

	It("uses normal ComponentSet ownership and refuses another set's Application", func() {
		a := &argov1.Application{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: applicationName(gpuQuotaResourceName(quota), gpuQuotaComponentName)}}
		componentSetOwner.stamp(a, &v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: namespace}})
		a.Spec = setReconciler.applicationSpec(&v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Name: gpuQuotaResourceName(quota), Namespace: namespace}}, gpuQuotaComponent(quota))
		Expect(k8sClient.Create(ctx, a)).To(Succeed())
		before := application().DeepCopy()
		publish()
		Expect(readyReason()).To(Equal(v1alpha1.CCLComponentSetReasonApplicationConflict))
		Expect(application()).To(Equal(before))
	})

	DescribeTable("returns control-plane read failures for backoff without blaming the remote cluster", func(secretRead bool) {
		reconciler.APIReader = interceptor.NewClient(remoteClient, interceptor.Funcs{
			Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				_, planeRead := obj.(*v1alpha1.CCLInfraPlane)
				_, credentialsRead := obj.(*corev1.Secret)
				if (!secretRead && planeRead) || (secretRead && credentialsRead) {
					return apierrors.NewTimeoutError("control-plane API timed out", 1)
				}
				return k8sClient.Get(ctx, key, obj, opts...)
			},
		})
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		_, err = reconciler.Reconcile(ctx, request)
		Expect(apierrors.IsTimeout(err)).To(BeTrue())
		Expect(meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)).To(BeNil())
	}, Entry("registration read", false), Entry("credentials read", true))

	DescribeTable("refuses conflicting ComponentSets and recovers after their removal", func(claimed bool) {
		set := &v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Name: gpuQuotaResourceName(quota), Namespace: namespace}, Spec: v1alpha1.CCLComponentSetSpec{Components: []v1alpha1.ComponentSpec{gpuQuotaComponent(quota)}}}
		if claimed {
			stampGPUQuota(set, quota)
			set.Annotations[annotationGPUQuotaUID] = "other-uid"
			set.Annotations[annotationGPUQuotaName] = "different-quota"
		}
		Expect(k8sClient.Create(ctx, set)).To(Succeed())
		before := set.DeepCopy()
		for range 4 {
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonComponentSetConflict))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(set), set)).To(Succeed())
		Expect(set).To(Equal(before))
		mapped := reconciler.quotasForComponentSet(ctx, set)
		Expect(mapped).To(Equal([]ctrl.Request{request}))
		elsewhere := set.DeepCopy()
		elsewhere.Namespace = defaultNamespace
		Expect(reconciler.quotasForComponentSet(ctx, elsewhere)).To(BeEmpty())
		Expect(k8sClient.Delete(ctx, set)).To(Succeed())
		// Route the delete event after conflict status has already settled.
		for _, next := range mapped {
			_, err := reconciler.Reconcile(ctx, next)
			Expect(err).NotTo(HaveOccurred())
		}
		publish()
		var replacement v1alpha1.CCLComponentSet
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(set), &replacement)).To(Succeed())
		Expect(replacement.UID).NotTo(Equal(set.UID))
		Expect(gpuQuotaOwned(&replacement, load())).To(BeTrue())
	}, Entry("unclaimed", false), Entry("owned by another quota", true))

	It("does not republish during a scheduler outage but checks dependencies before an update", func() {
		makeReady()
		before := application().DeepCopy()
		Expect(remoteClient.Delete(ctx, &kaiv1.Config{ObjectMeta: metav1.ObjectMeta{Name: kaiv1.ConfigName}})).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
		q := load()
		q.Spec.GPULimit = 5
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonDependencyUnavailable))
		Expect(application().Spec).To(Equal(before.Spec))
	})

	for _, listShards := range []bool{false, true} {
		read := "Config"
		resource := kaiv1.GroupVersion.WithResource("configs").GroupResource()
		if listShards {
			read = "SchedulingShards"
			resource.Resource = "schedulingshards"
		}
		DescribeTable("classifies failed KAI "+read+" reads", func(readErr error, wantReason string) {
			remoteClient = interceptor.NewClient(remoteClient, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if !listShards {
						return readErr
					}
					return c.Get(ctx, key, obj, opts...)
				},
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if listShards {
						return readErr
					}
					return c.List(ctx, list, opts...)
				},
			})
			run()
			run()
			Expect(readyReason()).To(Equal(wantReason))
			q := load()
			ready := meta.FindStatusCondition(q.Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.ObservedGeneration).To(Equal(q.Generation))
			var apps argov1.ApplicationList
			Expect(k8sClient.List(ctx, &apps, client.InNamespace(namespace))).To(Succeed())
			Expect(apps.Items).To(BeEmpty())
		},
			Entry("forbidden", apierrors.NewForbidden(resource, "", errors.New("read denied")), v1alpha1.CCLGPUQuotaReasonAccessDenied),
			Entry("unauthorized", apierrors.NewUnauthorized("invalid credentials"), v1alpha1.CCLGPUQuotaReasonAccessDenied),
			Entry("unreachable", errors.New("connection refused"), v1alpha1.CCLGPUQuotaReasonClusterUnreachable),
			Entry("timed out", context.DeadlineExceeded, v1alpha1.CCLGPUQuotaReasonClusterUnreachable),
		)
	}

	It("allows duplicate display names and preserves identity across a rename", func() {
		makeReady()
		original := application().UID
		other := &v1alpha1.CCLGPUQuota{ObjectMeta: metav1.ObjectMeta{Name: "second", Namespace: namespace}, Spec: quota.Spec}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		for range 4 {
			_, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(other)})
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(other), other)).To(Succeed())
		Expect(other.Status.ComponentSetName).NotTo(BeEmpty())
		Expect(other.Status.ComponentSetName).NotTo(Equal(load().Status.ComponentSetName))
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: other.Status.ComponentSetName}, &v1alpha1.CCLComponentSet{})).To(Succeed())
		q := load()
		q.Spec.DisplayName = "Research"
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		run()
		Expect(application().UID).To(Equal(original))
	})

	It("uses the resource name when the display name is omitted", func() {
		q := load()
		q.Spec.DisplayName = ""
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		publish()
		set := &v1alpha1.CCLComponentSet{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}, set)).To(Succeed())
		var values kaigpuquota.Values
		Expect(json.Unmarshal(set.Spec.Components[0].Values.Raw, &values)).To(Succeed())
		Expect(values.DisplayName).To(Equal(q.Name))
	})

	It("records retirement without reducing or removing the Queue", func() {
		makeReady()
		before := application().DeepCopy()
		q := load()
		q.Spec.AcceptingNewWorkloads = new(false)
		Expect(k8sClient.Update(ctx, q)).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonReady))
		Expect(application().Spec).To(Equal(before.Spec))
		Expect(meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionRetired).Status).To(Equal(metav1.ConditionTrue))
	})

	It("retains consumer protection until the component set and live Queue are gone", func() {
		makeReady()
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		consumer := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "manual-consumer", Namespace: defaultNamespace, Labels: map[string]string{"kai.scheduler/queue": gpuQuotaResourceName(quota)}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "hold", Image: "pause"}}}}
		Expect(remoteClient.Create(ctx, consumer)).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		Expect(remoteClient.Delete(ctx, consumer)).To(Succeed())
		run()
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
	})

	DescribeTable("blocks orphan cleanup without recreating deployment objects", func(removeSet bool) {
		makeReady()
		original := application()
		original.Finalizers = nil
		Expect(k8sClient.Update(ctx, original)).To(Succeed())
		Expect(k8sClient.Delete(ctx, original)).To(Succeed())
		if removeSet {
			var set v1alpha1.CCLComponentSet
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}, &set)).To(Succeed())
			set.Finalizers = nil
			Expect(k8sClient.Update(ctx, &set)).To(Succeed())
			Expect(k8sClient.Delete(ctx, &set)).To(Succeed())
		}
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		for range 3 {
			run()
		}
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		c := meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionReady)
		Expect(c.Message).To(ContainSubstring(gpuQuotaResourceName(quota)))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(original), &argov1.Application{}))).To(BeTrue())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
	}, Entry("missing Application", false), Entry("missing ComponentSet and Application", true))

	It("uses the retained mirror to finish quota cleanup after CLI unregister", func() {
		makeReady()
		mirror := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: argoCDClusterName(namespace, plane.Name)}}
		infraPlaneOwner.stamp(mirror, plane)
		Expect(k8sClient.Create(ctx, mirror)).To(Succeed())
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		// DeleteInfraPlane requests plane deletion, then immediately removes its source Secret.
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: plane.Spec.ClusterCredentialsRef.Name}})).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLComponentSetReasonInfraPlaneNotReady))
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonDeleting))
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(mirror), mirror)).To(Succeed())
	})

	It("refuses unclaimed and foreign mirrored credentials during quota cleanup", func() {
		makeReady()
		mirror := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: argoCDClusterName(namespace, plane.Name)}}
		Expect(k8sClient.Create(ctx, mirror)).To(Succeed())
		Expect(k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: plane.Spec.ClusterCredentialsRef.Name}})).To(Succeed())
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		infraPlaneOwner.stamp(mirror, plane)
		mirror.Annotations[annotationInfraPlaneName] = "other-plane"
		Expect(k8sClient.Update(ctx, mirror)).To(Succeed())
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
	})

	It("retains the shared project while another terminating plane has a quota", func() {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		other := &v1alpha1.CCLInfraPlane{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "other-plane", Finalizers: []string{finalizerName}}, Spec: plane.Spec}
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		p := &CCLInfraPlaneReconciler{Client: k8sClient, APIReader: k8sClient, ArgoCDNamespace: namespace, DNSEndpointNamespace: namespace, BaseDomain: "example.com", CatalogRepoURL: setReconciler.CatalogRepoURL, RemoteClients: reconciler.RemoteClients, RemoteWatches: remote.NewRegistry(nil)}
		_, err := p.createOrPatchProject(ctx, plane)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, other)).To(Succeed())
		_, err = p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(plane)})
		Expect(err).NotTo(HaveOccurred())
		_, err = p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(other)})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(other), other))).To(BeTrue())
		project := &argov1.AppProject{}
		projectKey := client.ObjectKey{Namespace: namespace, Name: namespace}
		Expect(k8sClient.Get(ctx, projectKey, project)).To(Succeed())
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		run()
		a := application()
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		_, err = p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(plane)})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, projectKey, project))).To(BeTrue())
	})

	DescribeTable("returns local credential read errors during cleanup for backoff", func(mirrorRead bool) {
		makeReady()
		if mirrorRead {
			Expect(k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: plane.Spec.ClusterCredentialsRef.Name}})).To(Succeed())
		}
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		failedName := plane.Spec.ClusterCredentialsRef.Name
		if mirrorRead {
			failedName = argoCDClusterName(namespace, plane.Name)
		}
		reconciler.APIReader = interceptor.NewClient(remoteClient, interceptor.Funcs{
			Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*corev1.Secret); ok && key.Name == failedName {
					return apierrors.NewTimeoutError("cleanup credentials read timed out", 1)
				}
				return k8sClient.Get(ctx, key, obj, opts...)
			},
		})
		_, err := reconciler.Reconcile(ctx, request)
		Expect(apierrors.IsTimeout(err)).To(BeTrue())
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		var set v1alpha1.CCLComponentSet
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}, &set)).To(Succeed())
		Expect(set.DeletionTimestamp.IsZero()).To(BeTrue())
		Expect(controllerutil.ContainsFinalizer(load(), gpuQuotaFinalizer)).To(BeTrue())
		Expect(meta.IsStatusConditionTrue(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeFalse())
	}, Entry("source Secret", false), Entry("mirrored Secret", true))

	It("returns a failed cleanup-decision write before removing any children", func() {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		reconciler.Now = func() time.Time { return time.Now().Add(gpuQuotaCleanupRetryWindow) }
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		writer, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		reconciler.Client = interceptor.NewClient(writer, interceptor.Funcs{
			SubResourcePatch: func(ctx context.Context, c client.Client, subresource string, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
				if subresource == "status" {
					return apierrors.NewConflict(v1alpha1.GroupVersion.WithResource("cclgpuquotas").GroupResource(), quota.Name, errors.New("cleanup decision conflict"))
				}
				return c.SubResource(subresource).Patch(ctx, obj, patch, opts...)
			},
		})
		_, err = reconciler.Reconcile(ctx, request)
		Expect(apierrors.IsConflict(err)).To(BeTrue())
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		Expect(meta.IsStatusConditionTrue(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeFalse())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	})

	It("retains cleanup protection during an active registration outage and recovers on retry", func() {
		makeReady()
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(controllerutil.ContainsFinalizer(load(), gpuQuotaFinalizer)).To(BeTrue())
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return remoteClient, nil })
		run()
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
	})

	DescribeTable("finishes local cleanup while unregistering an inaccessible cluster", func(failure string) {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		reconciler.Now = func() time.Time { return time.Now().Add(gpuQuotaCleanupRetryWindow) }
		a := application()
		switch failure {
		case "terminating":
			Expect(k8sClient.Delete(ctx, a)).To(Succeed())
		case "missing-app":
			a.Finalizers = nil
			Expect(k8sClient.Update(ctx, a)).To(Succeed())
			Expect(k8sClient.Delete(ctx, a)).To(Succeed())

		}
		switch failure {
		case "credentials":
			Expect(k8sClient.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: plane.Spec.ClusterCredentialsRef.Name}})).To(Succeed())
		case "read":
			remoteClient = interceptor.NewClient(remoteClient, interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					return errors.New("connection lost")
				},
			})
		default:
			reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		}
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		// The decision must survive a new reconciler/remote connection, before
		// any local children are deleted.
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		c := meta.FindStatusCondition(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)
		Expect(c).NotTo(BeNil())
		Expect(c.Status).To(Equal(metav1.ConditionTrue))
		Expect(c.ObservedGeneration).To(Equal(load().Generation))
		Expect(c.Message).To(ContainSubstring("remote resources may remain"))
		replacement := *reconciler
		replacement.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return remoteClient, nil })
		reconciler = &replacement
		for range 5 {
			run()
		}
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(a), &argov1.Application{}))).To(BeTrue())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}, &v1alpha1.CCLComponentSet{}))).To(BeTrue())
		var remaining kaiv2.Queue
		Expect(remoteClient.Get(ctx, client.ObjectKey{Name: gpuQuotaResourceName(quota)}, &remaining)).To(Succeed())
		p := &CCLInfraPlaneReconciler{Client: k8sClient, APIReader: k8sClient, ArgoCDNamespace: namespace,
			DNSEndpointNamespace: namespace, BaseDomain: "quota.example.com", RemoteClients: reconciler.RemoteClients, RemoteWatches: remote.NewRegistry(nil)}
		_, err = p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(plane)})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), &v1alpha1.CCLInfraPlane{}))).To(BeTrue())
	}, Entry("when remote client creation fails", "client"), Entry("when remote reads fail", "read"),
		Entry("when cleanup credentials are gone", "credentials"), Entry("after Argo cascade has already started", "terminating"),
		Entry("when the Application is missing", "missing-app"))

	DescribeTable("reads the persisted cleanup decision before Application teardown", func(readFails bool) {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		reconciler.Now = func() time.Time { return time.Now().Add(gpuQuotaCleanupRetryWindow) }
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		stale := load()
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(meta.IsStatusConditionTrue(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeTrue())

		cached, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		setReconciler.Client = interceptor.NewClient(cached, interceptor.Funcs{
			Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if q, ok := obj.(*v1alpha1.CCLGPUQuota); ok {
					stale.DeepCopyInto(q)
					return nil
				}
				return k8sClient.Get(ctx, key, obj, opts...)
			},
		})
		setReconciler.APIReader = k8sClient
		if readFails {
			setReconciler.APIReader = interceptor.NewClient(cached, interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return apierrors.NewTimeoutError("cleanup decision read timed out", 1)
				},
			})
		}
		_, err = setReconciler.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: namespace, Name: gpuQuotaResourceName(quota)}})
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeTrue())
		if readFails {
			Expect(apierrors.IsTimeout(err)).To(BeTrue())
			Expect(controllerutil.ContainsFinalizer(a, argov1.ResourcesFinalizer)).To(BeTrue())
			Expect(a.Spec.SyncPolicy.Automated).NotTo(BeNil())
		} else {
			Expect(err).NotTo(HaveOccurred())
			Expect(controllerutil.ContainsFinalizer(a, argov1.ResourcesFinalizer)).To(BeFalse())
			Expect(a.Spec.SyncPolicy.Automated).To(BeNil())
		}
		Expect(remoteClient.Get(ctx, client.ObjectKey{Name: gpuQuotaResourceName(quota)}, &kaiv2.Queue{})).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	}, Entry("when the cache has not observed the skip decision", false), Entry("when the direct read fails", true))

	It("preserves unrelated Application finalizers during best-effort unregister", func() {
		makeReady()
		a := application()
		controllerutil.AddFinalizer(a, "example.com/cleanup")
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		reconciler.Now = func() time.Time { return time.Now().Add(gpuQuotaCleanupRetryWindow) }
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		for range 4 {
			run()
		}
		a = application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(a.Finalizers).To(Equal([]string{"example.com/cleanup"}))
		Expect(a.Spec.SyncPolicy.Automated).To(BeNil())
		Expect(controllerutil.ContainsFinalizer(load(), gpuQuotaFinalizer)).To(BeTrue())
		controllerutil.RemoveFinalizer(a, "example.com/cleanup")
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		for range 3 {
			run()
		}
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	})

	DescribeTable("does not treat known cleanup conflicts as cluster unreachability", func(conflict string) {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		reconciler.Now = func() time.Time { return time.Now().Add(gpuQuotaCleanupRetryWindow) }
		switch conflict {
		case "consumer":
			Expect(remoteClient.Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "consumer", Namespace: corev1.NamespaceDefault,
				Labels: map[string]string{"kai.scheduler/queue": gpuQuotaResourceName(quota)}}})).To(Succeed())
		case "queue":
			q := queueObject(load())
			Expect(remoteClient.Get(ctx, client.ObjectKeyFromObject(q), q)).To(Succeed())
			q.Annotations[annotationGPUQuotaUID] = "another-quota"
			Expect(remoteClient.Update(ctx, q)).To(Succeed())
		case "application":
			a := application()
			componentSetOwner.stamp(a, &v1alpha1.CCLComponentSet{ObjectMeta: metav1.ObjectMeta{Name: "foreign", Namespace: namespace}})
			Expect(k8sClient.Update(ctx, a)).To(Succeed())
			reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return nil, errors.New("offline") })
		}
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(meta.IsStatusConditionTrue(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeFalse())
		Expect(application().Finalizers).To(ContainElement(argov1.ResourcesFinalizer))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	}, Entry("for a live consumer", "consumer"), Entry("for a foreign Queue", "queue"), Entry("for a foreign Application", "application"))
	It("retries transient unregister failures against the original deadline across restarts", func() {
		makeReady()
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, load())).To(Succeed())
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) {
			return nil, apierrors.NewInternalError(errors.New("temporary server error"))
		})
		reconciler.Now = func() time.Time { return plane.DeletionTimestamp.Add(time.Minute) }
		run()
		Expect(readyReason()).To(Equal(v1alpha1.CCLGPUQuotaReasonCleanupBlocked))
		Expect(application().DeletionTimestamp.IsZero()).To(BeTrue())
		replacement := *reconciler
		replacement.Now = func() time.Time { return plane.DeletionTimestamp.Add(2 * time.Minute) }
		reconciler = &replacement
		run()
		Expect(meta.IsStatusConditionTrue(load().Status.Conditions, v1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeFalse())
		reconciler.RemoteClients = remote.ClientFactoryFunc(func(*corev1.Secret) (client.Client, error) { return remoteClient, nil })
		run()
		a := application()
		Expect(a.DeletionTimestamp.IsZero()).To(BeFalse())
		Expect(remoteClient.Delete(ctx, queueObject(load()))).To(Succeed())
		a.Finalizers = nil
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		run()
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, request.NamespacedName, &v1alpha1.CCLGPUQuota{}))).To(BeTrue())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	})

	It("enqueues only deleting registrations and reports their blocking quota names", func() {
		p := &CCLInfraPlaneReconciler{Client: k8sClient, DNSEndpointNamespace: namespace}
		Expect(p.infraPlaneForGPUQuota(ctx, quota)).To(BeEmpty())
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		Expect(p.infraPlaneForGPUQuota(ctx, quota)).To(Equal([]ctrl.Request{{NamespacedName: client.ObjectKeyFromObject(plane)}}))
		_, err := p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(plane)})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		Expect(meta.FindStatusCondition(plane.Status.Conditions, v1alpha1.CCLInfraPlaneConditionAvailable).Message).To(ContainSubstring(quota.Name))
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	})

	It("retains the infra-plane registration while a quota references its name", func() {
		for range 2 {
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
		}
		controllerutil.AddFinalizer(plane, finalizerName)
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
		Expect(k8sClient.Delete(ctx, plane)).To(Succeed())
		p := &CCLInfraPlaneReconciler{Client: k8sClient, APIReader: k8sClient, DNSEndpointNamespace: namespace, BaseDomain: "example.com"}
		result, err := p.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(plane)})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(teardownRetryInterval))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		Expect(controllerutil.ContainsFinalizer(plane, finalizerName)).To(BeTrue())
		Expect(meta.FindStatusCondition(plane.Status.Conditions, v1alpha1.CCLInfraPlaneConditionAvailable).Reason).To(Equal(v1alpha1.CCLInfraPlaneReasonGPUQuotasRemaining))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(plane), plane)).To(Succeed())
		plane.Finalizers = nil
		Expect(k8sClient.Update(ctx, plane)).To(Succeed())
	})
})
