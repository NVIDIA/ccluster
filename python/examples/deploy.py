# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Serve a small LLM on a registered infra-plane cluster, or remove it.

The model is Qwen2.5-0.5B-Instruct, served by llama.cpp on CPU, so no GPU is needed. It is
deployed in two component sets, each rolled out in order:

1. "dependencies": the infra-plane dependencies the service needs, installed by the
   control plane (auto-mode).
2. "qwen": the model server.

Prerequisites: the cluster is registered, with register.py or `ccluster register`; the
control plane publishes DNS for it; its shared Gateway's load balancer is reachable from
the internet, for the Let's Encrypt certificate; it serves the resource metrics API, which
the autoscalers of istiod and the shared Gateway read; and `pip install ccluster-py`. Then,
with the control plane's kubeconfig context:

    python deploy.py --context <control-plane context> --namespace team-a --infra-plane edge-1

Rollout takes several minutes. When it finishes, the script prints a request to try, with
the bearer token it generated for the model server.
Add --delete to remove the model server, then the dependencies.
"""

import argparse
import secrets
import time

from kubernetes.config import new_client_from_config
from kubernetes.dynamic.exceptions import NotFoundError

from ccluster import catalogs
from ccluster.catalogs.cluster_base import (
    argo_rollouts,
    cert_manager,
    final_stack,
    gateway_api,
    gateway_istio,
    istio,
    keda,
    kube_prometheus_stack,
)
from ccluster.catalogs.deployments import inference_deployment as inference
from ccluster.client import CCLClient, component_set_current_conditions

DEPENDENCIES = "dependencies"
SERVICE = "qwen"
TIMEOUT_SECONDS = 30 * 60


def wait_until(predicate, what: str) -> None:
    deadline = time.monotonic() + TIMEOUT_SECONDS
    while not predicate():
        if time.monotonic() > deadline:
            raise TimeoutError(f"timed out waiting for {what}")
        time.sleep(10)


def wait_finished(client: CCLClient, name: str) -> None:
    print(f"waiting for {name} to roll out")

    def finished() -> bool:
        if client.is_component_set_finished(name=name):
            return True
        component_set = client.get_component_set(name=name)
        conditions = component_set_current_conditions(component_set)
        ready = conditions.get("RolloutReady")
        if getattr(component_set.metadata, "deletionTimestamp", None) is not None and (
            ready is None or ready.reason != "Terminating"
        ):
            print("  Terminating")
        elif ready is not None:
            print(f"  {ready.reason}: {ready.message}")
        return False

    wait_until(finished, f"component set {name}")


def wait_deleted(client: CCLClient, name: str) -> None:
    def deleted() -> bool:
        try:
            client.get_component_set(name=name)
        except NotFoundError:
            return True
        return False

    print(f"waiting for {name} to be removed")
    wait_until(deleted, f"component set {name} to be removed")


def deploy(client: CCLClient, plane: str) -> None:
    # cert-manager with Gateway API support: final-stack's acme-ca issues the model server's
    # certificate through the shared Gateway.
    gateway_support = cert_manager.Values(
        cert_manager=cert_manager.ChartValues(
            config=cert_manager.ControllerConfig(gateway_api=cert_manager.Toggle(enabled=True))
        )
    )
    # The dependencies, in the order and namespaces the catalog expects: Prometheus's CRDs
    # and server, the Gateway API CRDs, Istio's traffic rules and the shared Gateway it
    # serves, cert-manager and the Let's Encrypt issuer in final-stack for TLS, KEDA for
    # autoscaling and Argo Rollouts to run the pods.
    client.apply_component_set(
        name=DEPENDENCIES,
        components=[
            catalogs.component(name, plane, chart, namespace, values)
            for name, chart, namespace, values in [
                ("kube-prometheus-stack", kube_prometheus_stack.CHART, "prometheus", None),
                ("gateway-api", gateway_api.CHART, "gateway-system", None),
                # On GKE, give istio the values istio.Values(istio_cni=istio.IstioCNI(
                #     cni=istio.CNI(cni_bin_dir="/home/kubernetes/bin"))).
                ("istio", istio.CHART, "istio-system", None),
                ("gateway-istio", gateway_istio.CHART, "gateway-system", None),
                ("cert-manager", cert_manager.CHART, "cert-manager", gateway_support),
                ("final-stack", final_stack.CHART, "final-stack", None),
                ("keda", keda.CHART, "keda", None),
                ("argo-rollouts", argo_rollouts.CHART, "argo-rollouts", None),
            ]
        ],
    )
    wait_finished(client, DEPENDENCIES)

    # The cluster's domain, <plane>.<namespace>.<base domain>; the model is served at
    # qwen.gateway.<domain>.
    domain = client.get_infraplane(name=plane).status.domain
    # The Gateway's authorization service rejects every request to the host without this
    # token. Each run sets a new one.
    token = secrets.token_urlsafe(32)
    size = inference.Resources(cpu="2", memory="2Gi")
    client.apply_component_set(
        name=SERVICE,
        components=[
            catalogs.component(
                SERVICE,
                plane,
                inference.CHART,
                SERVICE,
                inference.Values(
                    name=SERVICE,
                    deployment_id=SERVICE,
                    image_url="ghcr.io/ggml-org/llama.cpp:server-b11706",
                    args=[
                        "--hf-repo", "Qwen/Qwen2.5-0.5B-Instruct-GGUF",
                        "--hf-file", "qwen2.5-0.5b-instruct-q4_k_m.gguf",
                        "--host", "0.0.0.0",
                        "--port", "8080",
                    ],
                    container_port=8080,
                    healthcheck="/health",
                    domain=domain,
                    endpoint_bearer_token=token,
                    resources=inference.ResourceRequirements(limits=size, requests=size),
                    # The default scheduler: this example installs no kai-scheduler.
                    scheduler_name="",
                ),
            ),
        ],
    )
    wait_finished(client, SERVICE)

    print(f"\n{SERVICE} is running at https://{SERVICE}.gateway.{domain}. Try:\n")
    print(
        f"  curl https://{SERVICE}.gateway.{domain}/v1/chat/completions"
        f" -H 'Authorization: Bearer {token}' \\\n"
        "    -H 'Content-Type: application/json' \\\n"
        "    -d '{\"messages\": [{\"role\": \"user\","
        " \"content\": \"What is Kubernetes, in one sentence?\"}]}'"
    )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--context", help="control-plane kubeconfig context; default: current")
    parser.add_argument("--namespace", required=True, help="namespace the cluster is registered in")
    parser.add_argument("--infra-plane", help="name the cluster is registered as")
    parser.add_argument(
        "--delete", action="store_true", help="remove the model server and the dependencies"
    )
    args = parser.parse_args()
    if not args.delete and args.infra_plane is None:
        parser.error("--infra-plane is required unless --delete is given")

    client = CCLClient(args.namespace, api_client=new_client_from_config(context=args.context))
    if args.delete:
        # The model server first: removing a set uninstalls its charts, and the server
        # depends on the dependencies.
        for name in (SERVICE, DEPENDENCIES):
            client.delete_component_set(name=name)
            wait_deleted(client, name)
        return
    deploy(client, args.infra_plane)


if __name__ == "__main__":
    main()
