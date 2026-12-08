//go:build e2e
// +build e2e

/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package e2e

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/NVIDIA/ccluster/test/utils"
)

// bearerAuthzImage is the bearer-authz image the Gateway specs build from this commit and
// load into kind, so they check this commit's code, as they do its charts, rather than the
// release the gateway_istio chart's default names.
const bearerAuthzImage = "example.com/ccluster-bearer-authz:v0.0.1"

const (
	// gatewayTenantNamespace holds the deployment the Gateway specs serve. namespace_base
	// sets it up, as it does every tenant namespace.
	gatewayTenantNamespace = "e2e-gateway-tenant"
	// gatewayHost is the deployment's host. Nothing resolves it: the client connects to
	// the Gateway's Service and sends the host as SNI and Host.
	gatewayHost = "echo.gateway.e2e.example.com"
	// gatewayToken is the deployment's bearer token.
	gatewayToken = "e2e-gateway-token"
	// gatewayClientNamespace holds the client Pod, outside the mesh and every tenant's
	// policies, as a client outside the cluster is.
	gatewayClientNamespace = "e2e-gateway-client"
	gatewayClientPod       = "client"
	// gatewayService is the Service istiod deploys for gateway-system/ccl-gateway.
	gatewayService = "ccl-gateway-istio.gateway-system.svc.cluster.local"
)

// This container tests the shared Gateway and its bearer token check on the infra-plane
// cluster: gateway_api, istio, gateway_istio and cert_manager, then a tenant namespace
// from namespace_base. The charts are installed from this commit with Helm, not through
// Argo CD, which would clone the catalog at the revision the cp operator pins. Ginkgo runs
// the containers in random order and others use this cluster too, so AfterAll removes
// what it installed and checks that istio-cni has left the node's CNI configuration.
var _ = Describe("Gateway", Ordered, func() {
	ip := utils.IP()
	// namespaceBase is the namespace_base manifest applied for gatewayTenantNamespace.
	var namespaceBase string

	BeforeAll(func() {
		By("building the bearer-authz image")
		_, err := utils.Run(exec.Command("make", "docker-build-bearer-authz", "IMG_BEARER_AUTHZ="+bearerAuthzImage))
		Expect(err).NotTo(HaveOccurred(), "Failed to build the bearer-authz image")

		By("loading the bearer-authz image on " + ip.Name)
		Expect(utils.LoadImageToKindClusterWithName(bearerAuthzImage, ip)).To(Succeed())

		// In cluster_base's order: the Gateway API CRDs before istiod, which creates the
		// istio GatewayClass, and istiod before the Gateway it deploys.
		installClusterBaseChart(ip, "gateway_api", "gateway-api", "gateway-system", "", 3*time.Minute)
		installClusterBaseChart(ip, "istio", "istio", "istio-system", "istio-kind-values.yaml", 5*time.Minute)
		// AfterAll checks that istio-cni has left the node's CNI configuration, which
		// proves something only if it was there.
		By("checking that istio-cni is in the node's CNI configuration")
		Eventually(func(g Gomega) {
			g.Expect(nodeCNIConfig(ip)).To(ContainSubstring("istio-cni"))
		}, time.Minute, 2*time.Second).Should(Succeed())
		installClusterBaseChart(ip, "gateway_istio", "gateway-istio", "gateway-system", "", 3*time.Minute,
			"--set-string", "bearerAuthz.image="+bearerAuthzImage)
		installClusterBaseChart(ip, "cert_manager", "cert-manager", "cert-manager",
			"cert-manager-kind-values.yaml", 5*time.Minute)

		// helm --wait covers bearer-authz, not the gateway Deployment istiod creates for
		// the Gateway once it accepts it.
		By("waiting for istiod to accept the Gateway and deploy its gateway pods")
		Eventually(func(g Gomega) {
			out, err := utils.Run(ip.Kubectl("get", "gateway", "ccl-gateway", "-n", "gateway-system",
				"-o", `jsonpath={.status.conditions[?(@.type=="Accepted")].status}`))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(out).To(Equal("True"))
			_, err = utils.Run(ip.Kubectl("wait", "deployment/ccl-gateway-istio", "-n", "gateway-system",
				"--for=condition=Available", "--timeout=30s"))
			g.Expect(err).NotTo(HaveOccurred())
		}, 5*time.Minute, 5*time.Second).Should(Succeed())

		By("setting up the tenant namespace with namespace_base")
		namespaceBase = namespaceBaseManifest(gatewayTenantNamespace)
		apply := ip.Kubectl("apply", "-f", "-")
		apply.Stdin = strings.NewReader(namespaceBase)
		_, err = utils.Run(apply)
		Expect(err).NotTo(HaveOccurred(), "Failed to apply namespace_base")

		By("starting the client Pod")
		_, err = utils.Run(ip.Kubectl("create", "namespace", gatewayClientNamespace))
		Expect(err).NotTo(HaveOccurred())
		_, err = utils.Run(ip.Kubectl("run", gatewayClientPod, "-n", gatewayClientNamespace,
			"--image=curlimages/curl:8.11.1", "--restart=Never", "--command", "--", "sleep", "86400"))
		Expect(err).NotTo(HaveOccurred())
		_, err = utils.Run(ip.Kubectl("wait", "pod/"+gatewayClientPod, "-n", gatewayClientNamespace,
			"--for=condition=Ready", "--timeout=3m"))
		Expect(err).NotTo(HaveOccurred())
	})

	AfterAll(func() {
		By("removing the client and tenant namespaces")
		_, _ = utils.Run(ip.Kubectl("delete", "namespace", gatewayClientNamespace,
			"--ignore-not-found", "--wait=true", "--timeout=2m"))
		if namespaceBase != "" {
			// The manifest's PersistentVolumes are cluster-scoped and outlive the namespace.
			cmd := ip.Kubectl("delete", "-f", "-", "--ignore-not-found", "--wait=true", "--timeout=3m")
			cmd.Stdin = strings.NewReader(namespaceBase)
			_, _ = utils.Run(cmd)
		}

		uninstallClusterBaseChart(ip, "cert-manager", "cert-manager")
		uninstallClusterBaseChart(ip, "gateway-istio", "gateway-system")
		uninstallClusterBaseChart(ip, "istio", "istio-system")
		// istio-cni-node removes istio-cni from the node's CNI configuration as it stops.
		// Every Pod the other containers start on this cluster goes through that
		// configuration.
		By("checking that istio-cni has left the node's CNI configuration on " + ip.Name)
		Eventually(func(g Gomega) {
			g.Expect(nodeCNIConfig(ip)).NotTo(ContainSubstring("istio-cni"))
		}, 2*time.Minute, 2*time.Second).Should(Succeed())
		uninstallClusterBaseChart(ip, "gateway-api", "gateway-system")

		By("deleting the namespaces the releases were installed into")
		_, _ = utils.Run(ip.Kubectl("delete", "namespace", "cert-manager", "gateway-system", "istio-system",
			"--ignore-not-found", "--wait=true", "--timeout=2m"))
	})

	AfterEach(func() {
		if !CurrentSpecReport().Failed() {
			return
		}
		for _, namespace := range []string{"gateway-system", "istio-system", gatewayTenantNamespace} {
			dumpNamespace(ip, namespace)
		}
		out, err := utils.Run(ip.Kubectl("get", "gateways,listenersets,httproutes,certificates", "-A", "-o", "yaml"))
		if err != nil {
			out = err.Error()
		}
		_, _ = fmt.Fprintf(GinkgoWriter, "Gateway API objects and Certificates:\n%s\n", out)
	})

	// bearer-authz is running before the tenant's objects exist, so its watches, not its
	// initial lists, bring them in. Its RBAC must allow both.
	It("should let a request to a tenant's host through only with the host's bearer token", func() {
		By("creating the tenant's backend, certificate, ListenerSet, HTTPRoute and token Secret")
		applyManifestOn(ip, "gateway_tenant.yaml", map[string]string{
			"Namespace": gatewayTenantNamespace, "Host": gatewayHost, "Token": gatewayToken,
		})

		By("waiting for the backend to roll out")
		_, err := utils.Run(ip.Kubectl("rollout", "status", "deployment/echo", "-n", gatewayTenantNamespace,
			"--timeout=3m"))
		Expect(err).NotTo(HaveOccurred())

		// namespace_base enforces the baseline Pod Security level, which admits the sidecar
		// only because istio-cni, not an init container with NET_ADMIN, redirects its
		// traffic. Without the sidecar the checks below still pass, as nothing applies
		// namespace_base's mesh policies.
		By("verifying the backend runs istio-proxy as a native sidecar")
		out, err := utils.Run(ip.Kubectl("get", "pods", "-n", gatewayTenantNamespace, "-l", "app=echo", "-o",
			`jsonpath={.items[*].spec.initContainers[?(@.name=="istio-proxy")].restartPolicy}`))
		Expect(err).NotTo(HaveOccurred())
		Expect(strings.Fields(out)).To(ContainElement("Always"))

		By("waiting for the Gateway to accept the tenant's ListenerSet")
		Eventually(func(g Gomega) {
			out, err := utils.Run(ip.Kubectl("get", "listenerset", "echo", "-n", gatewayTenantNamespace,
				"-o", `jsonpath={.status.conditions[?(@.type=="Accepted")].status}`))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(out).To(Equal("True"))
		}, 3*time.Minute, 2*time.Second).Should(Succeed())

		By("answering 200 with the token")
		expectGatewayStatus(ip, "Bearer "+gatewayToken, "200")

		By("answering 401 without a token or with a wrong one")
		expectGatewayStatus(ip, "", "401")
		expectGatewayStatus(ip, "Bearer wrong-"+gatewayToken, "401")
	})

	// New bearer-authz Pods find the tenant's ListenerSet and Secret in their initial
	// lists, which client-go streams from a real API server as a watch-list. The fake
	// clients of the unit tests take another path.
	It("should go on checking the token after bearer-authz restarts", func() {
		oldPods, err := utils.Run(ip.Kubectl("get", "pods", "-n", "gateway-system",
			"-l", "app.kubernetes.io/name=bearer-authz", "-o", "name"))
		Expect(err).NotTo(HaveOccurred())
		Expect(oldPods).NotTo(BeEmpty())

		By("restarting bearer-authz")
		_, err = utils.Run(ip.Kubectl("rollout", "restart", "deployment/bearer-authz", "-n", "gateway-system"))
		Expect(err).NotTo(HaveOccurred())
		_, err = utils.Run(ip.Kubectl("rollout", "status", "deployment/bearer-authz", "-n", "gateway-system",
			"--timeout=3m"))
		Expect(err).NotTo(HaveOccurred())

		// rollout status returns while the old Pods still answer checks through their
		// shutdown delay. Once they are gone, every answer comes from a new Pod.
		By("waiting for the old bearer-authz Pods to go")
		_, err = utils.Run(ip.Kubectl(append([]string{"wait", "--for=delete", "-n", "gateway-system",
			"--timeout=2m"}, strings.Fields(oldPods)...)...))
		Expect(err).NotTo(HaveOccurred())

		By("answering 200 with the token and 401 with a wrong one")
		expectGatewayStatus(ip, "Bearer "+gatewayToken, "200")
		expectGatewayStatus(ip, "Bearer wrong-"+gatewayToken, "401")
	})

	It("should deny every request to a served host once its token Secret is deleted", func() {
		By("deleting the token Secret")
		_, err := utils.Run(ip.Kubectl("delete", "secret", "echo-bearer-token", "-n", gatewayTenantNamespace))
		Expect(err).NotTo(HaveOccurred())

		By("answering 403 with the old token and without one")
		expectGatewayStatus(ip, "Bearer "+gatewayToken, "403")
		expectGatewayStatus(ip, "", "403")
	})
})

// namespaceBaseManifest renders catalogs/namespace_base for namespace, as Argo CD would,
// without its ServiceMonitor: the Gateway specs install no Prometheus Operator, whose CRD
// serves that kind.
func namespaceBaseManifest(namespace string) string {
	GinkgoHelper()

	projectDir, err := utils.GetProjectDir()
	Expect(err).NotTo(HaveOccurred())
	// Output, not utils.Run: Helm's warnings on stderr would corrupt the manifest.
	cmd := exec.Command("helm", "template", "namespace-base", filepath.Join("catalogs", "namespace_base"),
		"--namespace", namespace)
	cmd.Dir = projectDir
	out, err := cmd.Output()
	Expect(err).NotTo(HaveOccurred(), "Failed to render namespace_base")

	docs := slices.DeleteFunc(strings.Split(string(out), "\n---\n"), func(doc string) bool {
		return strings.Contains(doc, "\nkind: ServiceMonitor\n")
	})
	return strings.Join(docs, "\n---\n")
}

// expectGatewayStatus waits until a request to gatewayHost through the Gateway's Service,
// with authorization as its Authorization header, gets the status code want. Waiting
// covers what converges after a change: a gateway pod without the host's listener yet
// fails the TLS handshake, and bearer-authz sees an object change after the API server.
func expectGatewayStatus(c utils.Cluster, authorization, want string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		g.Expect(gatewayStatus(c, authorization)).To(Equal(want))
	}, 3*time.Minute, 2*time.Second).Should(Succeed())
}

// nodeCNIConfig returns the file names and contents of the CNI configuration directory on
// c's node, where istio-cni adds itself to the kind network plugin's configuration.
func nodeCNIConfig(c utils.Cluster) (string, error) {
	return utils.Run(exec.Command("docker", "exec", c.NodeContainer(),
		"sh", "-c", "ls /etc/cni/net.d && cat /etc/cni/net.d/*"))
}

// gatewayStatus sends GET https://<gatewayHost>/ from the client Pod to the Gateway's
// Service, with authorization as the Authorization header unless it is empty, and returns
// the response's status code. The certificate is self-signed, so curl does not verify it.
func gatewayStatus(c utils.Cluster, authorization string) (string, error) {
	args := []string{"exec", gatewayClientPod, "-n", gatewayClientNamespace, "--",
		"curl", "--silent", "--insecure", "--max-time", "10",
		"--output", "/dev/null", "--write-out", "%{http_code}",
		"--connect-to", "::" + gatewayService + ":443"}
	if authorization != "" {
		args = append(args, "--header", "Authorization: "+authorization)
	}
	out, err := utils.Run(c.Kubectl(append(args, "https://"+gatewayHost+"/")...))
	return strings.TrimSpace(out), err
}
