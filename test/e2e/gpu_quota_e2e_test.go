//go:build e2e

/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package e2e

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	cclv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	argov1 "github.com/NVIDIA/ccluster/internal/api/argocd/v1alpha1"
	kaiv2 "github.com/NVIDIA/ccluster/internal/api/kai/v2"
	"github.com/NVIDIA/ccluster/test/utils"
)

// gpuQuotaLifecycleSpecs runs inside the full tier, after real Argo CD starts.
// KAI is a Helm-installed dependency fixture; every quota Queue is published and
// removed by CCLGPUQuota and Argo CD. No GPU devices or workloads are simulated.
func gpuQuotaLifecycleSpecs() {
	Context("GPU quota lifecycle", Ordered, func() {
		BeforeAll(func() {
			for _, t := range targets() {
				installClusterBaseChart(t.cluster, "kai_scheduler", "kai-scheduler", "kai-scheduler", "kai-scheduler-kind-values.yaml", 5*time.Minute)
			}
		})
		AfterAll(func() {
			for _, t := range targets() {
				uninstallClusterBaseChart(t.cluster, "kai-scheduler", "kai-scheduler")
			}
		})

		It("should finish local quota cleanup when unregistering an unreachable infra plane", func() {
			t := exCluster()
			const planeName, quotaName = "e2e-quota-lost-plane", "e2e-quota-lost"
			t.register(planeName)
			applyGPUQuota(quotaName, planeName)
			quota := waitForGPUQuota(t, quotaName, 3)

			By("pausing Argo's application controller so it cannot remove the remote Queue")
			setArgoReplicas := func(replicas string) {
				GinkgoHelper()
				_, err := utils.Run(exec.Command("kubectl", "scale", "statefulset", "-n", namespace,
					"-l", "app.kubernetes.io/name=argocd-application-controller", "--replicas="+replicas))
				Expect(err).NotTo(HaveOccurred())
				if replicas == "0" {
					_, err = utils.Run(exec.Command("kubectl", "wait", "pods", "-n", namespace,
						"-l", "app.kubernetes.io/name=argocd-application-controller", "--for=delete", "--timeout=2m"))
				} else {
					_, err = utils.Run(exec.Command("kubectl", "rollout", "status", "statefulset", "-n", namespace,
						"-l", "app.kubernetes.io/name=argocd-application-controller", "--timeout=2m"))
				}
				Expect(err).NotTo(HaveOccurred())
			}
			setArgoReplicas("0")
			DeferCleanup(setArgoReplicas, "1")

			By("making this registration's remote API endpoint unreachable")
			_, err := utils.Run(exec.Command("kubectl", "patch", "secret", credentialsSecretName(planeName), "-n", crNamespace,
				"--type=merge", "-p", `{"stringData":{"server":"https://127.0.0.1:1"}}`))
			Expect(err).NotTo(HaveOccurred())
			Eventually(func() string {
				return mirrorSecretKey(crNamespace+"-"+planeName, "server")
			}).Should(Equal("https://127.0.0.1:1"))
			// Retain a test finalizer long enough to observe the durable handoff.
			_, err = utils.Run(exec.Command("kubectl", "patch", "application", quotaApplicationName(quota), "-n", crNamespace,
				"--type=merge", "-p", `{"metadata":{"finalizers":["resources-finalizer.argocd.argoproj.io","example.com/e2e"]}}`))
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.Run(cclusterCLI("unregister", planeName, "--namespace", crNamespace))
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.Run(exec.Command("kubectl", "delete", "cclgpuquota", quotaName, "-n", crNamespace, "--wait=false"))
			Expect(err).NotTo(HaveOccurred())

			By("retaining protection while the unregister retry window is open")
			Eventually(func(g Gomega) {
				out, err := utils.Run(exec.Command("kubectl", "get", "cclgpuquota", quotaName, "-n", crNamespace, "-o", "json"))
				g.Expect(err).NotTo(HaveOccurred())
				var current cclv1alpha1.CCLGPUQuota
				g.Expect(json.Unmarshal([]byte(out), &current)).To(Succeed())
				c := meta.FindStatusCondition(current.Status.Conditions, cclv1alpha1.CCLGPUQuotaConditionReady)
				g.Expect(c).NotTo(BeNil())
				g.Expect(c.Reason).To(Equal(cclv1alpha1.CCLGPUQuotaReasonCleanupBlocked))
				g.Expect(meta.IsStatusConditionTrue(current.Status.Conditions, cclv1alpha1.CCLGPUQuotaConditionCleanupSkipped)).To(BeFalse())
			}, time.Minute).Should(Succeed())
			By("finishing local cleanup only after the retry window expires")
			Eventually(func(g Gomega) {
				out, err := utils.Run(exec.Command("kubectl", "get", "cclgpuquota", quotaName, "-n", crNamespace, "-o", "json"))
				g.Expect(err).NotTo(HaveOccurred())
				var current cclv1alpha1.CCLGPUQuota
				g.Expect(json.Unmarshal([]byte(out), &current)).To(Succeed())
				c := meta.FindStatusCondition(current.Status.Conditions, cclv1alpha1.CCLGPUQuotaConditionCleanupSkipped)
				g.Expect(c).NotTo(BeNil())
				g.Expect(c.Status).To(Equal(metav1.ConditionTrue))
				g.Expect(c.ObservedGeneration).To(Equal(current.Generation))
				out, err = utils.Run(exec.Command("kubectl", "get", "application", quotaApplicationName(quota), "-n", crNamespace, "-o", "json"))
				g.Expect(err).NotTo(HaveOccurred())
				var app argov1.Application
				g.Expect(json.Unmarshal([]byte(out), &app)).To(Succeed())
				g.Expect(app.Finalizers).To(Equal([]string{"example.com/e2e"}))
				g.Expect(app.Spec.SyncPolicy.Automated).To(BeNil())
			}, 5*time.Minute).Should(Succeed())
			_, err = utils.Run(exec.Command("kubectl", "patch", "application", quotaApplicationName(quota), "-n", crNamespace,
				"--type=merge", "-p", `{"metadata":{"finalizers":[]}}`))
			Expect(err).NotTo(HaveOccurred())
			Eventually(func(g Gomega) {
				for _, object := range []struct{ kind, name string }{
					{"cclgpuquota", quota.Name}, {"cclcomponentset", quota.Status.ComponentSetName},
					{"application", quotaApplicationName(quota)}, {"cclinfraplane", planeName},
				} {
					out, err := utils.Run(exec.Command("kubectl", "get", object.kind, object.name, "-n", crNamespace, "--ignore-not-found", "-o", "name"))
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(strings.TrimSpace(out)).To(BeEmpty())
				}
			}, 5*time.Minute).Should(Succeed())
			Expect(liveGPUQuotaQueue(t, quota.Status.QueueName).Spec.Resources["gpu"].Limit).To(Equal(float64(3)))
			_, _ = fmt.Fprintln(GinkgoWriter, "Unreachable unregister: local quota, ComponentSet, Application and registration removed; remote Queue retained")

			By("cleaning the intentionally orphaned fixtures through the test cluster credentials")
			_, err = utils.Run(t.cluster.Kubectl("delete", "queue", quota.Status.QueueName, "--wait=true", "--timeout=1m"))
			Expect(err).NotTo(HaveOccurred())
			_, err = utils.Run(t.cluster.Kubectl("delete", "cclclusterconfig", cclv1alpha1.CCLClusterConfigName, "--ignore-not-found"))
			Expect(err).NotTo(HaveOccurred())
		})

		for _, t := range targets() {
			It("should publish, update and unregister a quota on the "+t.name+" infra plane", func() {
				planeName, quotaName := "e2e-quota-plane-"+t.name, "e2e-quota-"+t.name
				t.register(planeName)
				applyGPUQuota(quotaName, planeName)
				quota := waitForGPUQuota(t, quotaName, 3)
				queueName := quota.Status.QueueName
				original := liveGPUQuotaQueue(t, queueName)

				By("raising the GPU limit through the quota API")
				_, err := utils.Run(exec.Command("kubectl", "patch", "cclgpuquota", quotaName, "-n", crNamespace,
					"--type=merge", "-p", `{"spec":{"gpuLimit":5}}`))
				Expect(err).NotTo(HaveOccurred())
				updated := waitForGPUQuota(t, quotaName, 5)
				Expect(updated.UID).To(Equal(quota.UID))
				Expect(quotaApplicationName(updated)).To(Equal(quotaApplicationName(quota)))
				Expect(liveGPUQuotaQueue(t, queueName).UID).To(Equal(original.UID))

				By("renaming the display label without changing publication identity")
				_, err = utils.Run(exec.Command("kubectl", "patch", "cclgpuquota", quotaName, "-n", crNamespace,
					"--type=merge", "-p", `{"spec":{"displayName":"Research"}}`))
				Expect(err).NotTo(HaveOccurred())
				renamed := waitForGPUQuota(t, quotaName, 5)
				Expect(renamed.Status.ComponentSetName).To(Equal(quota.Status.ComponentSetName))
				Expect(quotaApplicationName(renamed)).To(Equal(quotaApplicationName(quota)))
				Expect(liveGPUQuotaQueue(t, queueName).UID).To(Equal(original.UID))
				Expect(liveGPUQuotaQueue(t, queueName).Spec.DisplayName).To(Equal("Research"))

				By("requesting unregister through the CLI, which also removes the source credentials")
				_, err = utils.Run(cclusterCLI("unregister", planeName, "--namespace", crNamespace))
				Expect(err).NotTo(HaveOccurred())
				Eventually(func() string {
					return infraPlaneCondition(planeName, cclv1alpha1.CCLInfraPlaneConditionAvailable, "reason")
				}).Should(Equal(cclv1alpha1.CCLInfraPlaneReasonGPUQuotasRemaining))
				out, err := utils.Run(exec.Command("kubectl", "get", "secret", credentialsSecretName(planeName), "-n", crNamespace, "--ignore-not-found", "-o", "name"))
				Expect(err).NotTo(HaveOccurred())
				Expect(strings.TrimSpace(out)).To(BeEmpty())
				Expect(mirrorSecretKey(crNamespace+"-"+planeName, "server")).NotTo(BeEmpty())

				By("deleting the quota using the retained mirrored credentials")
				_, err = utils.Run(exec.Command("kubectl", "delete", "cclgpuquota", quotaName, "-n", crNamespace, "--wait=false"))
				Expect(err).NotTo(HaveOccurred())
				waitForGPUQuotaRemoval(t, quota)
				deleteInfraPlane(planeName)
			})

			It("should report an orphaned quota Queue requiring manual cleanup on the "+t.name+" infra plane", func() {
				planeName, quotaName := "e2e-quota-orphan-plane-"+t.name, "e2e-quota-orphan-"+t.name
				t.register(planeName)
				applyGPUQuota(quotaName, planeName)
				quota := waitForGPUQuota(t, quotaName, 3)

				By("stopping the quota publisher while simulating non-cascading Application removal")
				setQuotaPublisherReplicas(0)
				DeferCleanup(setQuotaPublisherReplicas, 1)
				_, err := utils.Run(exec.Command("kubectl", "patch", "application", quotaApplicationName(quota), "-n", crNamespace,
					"--type=merge", "-p", `{"metadata":{"finalizers":[]}}`))
				Expect(err).NotTo(HaveOccurred())
				_, err = utils.Run(exec.Command("kubectl", "delete", "application", quotaApplicationName(quota), "-n", crNamespace, "--wait=true", "--timeout=1m"))
				Expect(err).NotTo(HaveOccurred())
				// Remove the set as well: an active set normally repairs a lost
				// Application as soon as its controller resumes.
				_, err = utils.Run(exec.Command("kubectl", "patch", "cclcomponentset", quota.Status.ComponentSetName, "-n", crNamespace,
					"--type=merge", "-p", `{"metadata":{"finalizers":[]}}`))
				Expect(err).NotTo(HaveOccurred())
				_, err = utils.Run(exec.Command("kubectl", "delete", "cclcomponentset", quota.Status.ComponentSetName, "-n", crNamespace, "--wait=true", "--timeout=1m"))
				Expect(err).NotTo(HaveOccurred())
				Expect(liveGPUQuotaQueue(t, quota.Status.QueueName).Spec.Resources["gpu"].Limit).To(Equal(float64(3)))
				_, err = utils.Run(exec.Command("kubectl", "patch", "cclgpuquota", quotaName, "-n", crNamespace,
					"--type=merge", "-p", `{"spec":{"gpuLimit":9}}`))
				Expect(err).NotTo(HaveOccurred())
				_, err = utils.Run(exec.Command("kubectl", "delete", "cclgpuquota", quotaName, "-n", crNamespace, "--wait=false"))
				Expect(err).NotTo(HaveOccurred())

				By("resuming the publisher and checking the blocked cleanup message")
				setQuotaPublisherReplicas(1)
				Eventually(func(g Gomega) {
					out, err := utils.Run(exec.Command("kubectl", "get", "cclgpuquota", quotaName, "-n", crNamespace, "-o", "json"))
					g.Expect(err).NotTo(HaveOccurred())
					var current cclv1alpha1.CCLGPUQuota
					g.Expect(json.Unmarshal([]byte(out), &current)).To(Succeed())
					c := meta.FindStatusCondition(current.Status.Conditions, cclv1alpha1.CCLGPUQuotaConditionReady)
					g.Expect(c).NotTo(BeNil())
					g.Expect(c.Reason).To(Equal(cclv1alpha1.CCLGPUQuotaReasonCleanupBlocked))
					g.Expect(c.Message).To(ContainSubstring(quota.Status.QueueName))
				}).Should(Succeed())
				_, err = utils.Run(t.cluster.Kubectl("delete", "queue", quota.Status.QueueName, "--wait=true", "--timeout=1m"))
				Expect(err).NotTo(HaveOccurred())
				waitForGPUQuotaRemoval(t, quota)
				deleteInfraPlane(planeName)
			})
		}
	})
}

func applyGPUQuota(name, planeName string) {
	GinkgoHelper()
	Eventually(func() string {
		return infraPlaneCondition(planeName, cclv1alpha1.CCLInfraPlaneConditionAvailable, "status")
	}).Should(Equal("True"))
	quota := cclv1alpha1.CCLGPUQuota{
		TypeMeta:   metav1.TypeMeta{APIVersion: cclv1alpha1.GroupVersion.String(), Kind: "CCLGPUQuota"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: crNamespace},
		Spec:       cclv1alpha1.CCLGPUQuotaSpec{InfraPlaneRef: cclv1alpha1.LocalObjectReference{Name: planeName}, DisplayName: "Training", GPULimit: 3},
	}
	data, err := json.Marshal(quota)
	Expect(err).NotTo(HaveOccurred())
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(string(data))
	_, err = utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred())
}

func waitForGPUQuota(t target, name string, limit int64) cclv1alpha1.CCLGPUQuota {
	GinkgoHelper()
	var quota cclv1alpha1.CCLGPUQuota
	Eventually(func(g Gomega) {
		out, err := utils.Run(exec.Command("kubectl", "get", "cclgpuquota", name, "-n", crNamespace, "-o", "json"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(json.Unmarshal([]byte(out), &quota)).To(Succeed())
		ready := meta.FindStatusCondition(quota.Status.Conditions, cclv1alpha1.CCLGPUQuotaConditionReady)
		g.Expect(ready).NotTo(BeNil())
		g.Expect(ready.Status).To(Equal(metav1.ConditionTrue), "%+v", ready)
		g.Expect(ready.ObservedGeneration).To(Equal(quota.Generation))
		g.Expect(quota.Spec.GPULimit).To(Equal(limit))
		out, err = utils.Run(exec.Command("kubectl", "get", "application", quotaApplicationName(quota), "-n", crNamespace, "-o", "json"))
		g.Expect(err).NotTo(HaveOccurred())
		var app argov1.Application
		g.Expect(json.Unmarshal([]byte(out), &app)).To(Succeed())
		g.Expect(app.HealthStatus()).To(Equal(argov1.HealthStatusHealthy))
		g.Expect(app.SyncStatus()).To(Equal(argov1.SyncStatusSynced))
		out, err = utils.Run(t.cluster.Kubectl("get", "queue", quota.Status.QueueName, "-o", "json"))
		g.Expect(err).NotTo(HaveOccurred())
		var queue kaiv2.Queue
		g.Expect(json.Unmarshal([]byte(out), &queue)).To(Succeed())
		g.Expect(queue.Spec.ParentQueue).To(BeEmpty())
		g.Expect(queue.Spec.Resources["gpu"].Quota).To(Equal(float64(limit)))
		g.Expect(queue.Spec.Resources["gpu"].Limit).To(Equal(float64(limit)))
	}, 8*time.Minute).Should(Succeed())
	_, _ = fmt.Fprintf(GinkgoWriter, "Quota %s: Ready=True generation=%d, Application Healthy/Synced, Queue GPU quota=limit=%d\n", name, quota.Generation, limit)
	return quota
}

func liveGPUQuotaQueue(t target, name string) kaiv2.Queue {
	GinkgoHelper()
	out, err := utils.Run(t.cluster.Kubectl("get", "queue", name, "-o", "json"))
	Expect(err).NotTo(HaveOccurred())
	var queue kaiv2.Queue
	Expect(json.Unmarshal([]byte(out), &queue)).To(Succeed())
	return queue
}

func waitForGPUQuotaRemoval(t target, quota cclv1alpha1.CCLGPUQuota) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		for _, object := range []struct{ kind, name string }{{"cclgpuquota", quota.Name}, {"application", quotaApplicationName(quota)}} {
			out, err := utils.Run(exec.Command("kubectl", "get", object.kind, object.name, "-n", crNamespace, "--ignore-not-found", "-o", "name"))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(strings.TrimSpace(out)).To(BeEmpty())
		}
		out, err := utils.Run(t.cluster.Kubectl("get", "queue", quota.Status.QueueName, "--ignore-not-found", "-o", "name"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(out)).To(BeEmpty())
		out, err = utils.Run(exec.Command("kubectl", "get", "cclcomponentset", quota.Status.ComponentSetName, "-n", crNamespace, "--ignore-not-found", "-o", "name"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(out)).To(BeEmpty())
	}, 4*time.Minute).Should(Succeed())
	_, _ = fmt.Fprintf(GinkgoWriter, "Quota %s: quota, CCLComponentSet, Application and Queue removed\n", quota.Name)
}

func setQuotaPublisherReplicas(replicas int) {
	GinkgoHelper()
	_, err := utils.Run(exec.Command("kubectl", "scale", "deployment/ccluster-cp-controller-manager", "-n", namespace, fmt.Sprintf("--replicas=%d", replicas)))
	Expect(err).NotTo(HaveOccurred())
	if replicas == 0 {
		_, err = utils.Run(exec.Command("kubectl", "wait", "pod", "-n", namespace, "-l", "control-plane=controller-manager", "--for=delete", "--timeout=2m"))
	} else {
		_, err = utils.Run(exec.Command("kubectl", "rollout", "status", "deployment/ccluster-cp-controller-manager", "-n", namespace, "--timeout=2m"))
	}
	Expect(err).NotTo(HaveOccurred())
}

func quotaApplicationName(quota cclv1alpha1.CCLGPUQuota) string {
	return quota.Status.ComponentSetName + "-queue"
}
