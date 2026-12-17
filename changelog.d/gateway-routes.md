### Added
- `inference_deployment` and `dynamo_deployment` take `gatewayImplementation`, the Gateway
  API implementation behind the shared Gateway. It selects the implementation's
  templates in the new library chart `catalogs/deployments/edge`: the Service's
  `appProtocol` in both charts, and `inference_deployment`'s DestinationRule and
  scale-from-zero query. `istio` is the default, also for a null value, and the only value
  supported; any other fails `Validate` and the render.
- `inference_deployment` and `dynamo_deployment` health reports `Degraded` with reason
  `HostnameConflict` when another ListenerSet on the shared Gateway claimed the host
  first. The Gateway does not serve the later deployment, and Argo CD alone keeps it
  `Progressing` with no reason.

### Changed
- **Breaking:** `inference_deployment` and `dynamo_deployment` serve through the cluster's
  shared Gateway `gateway-system/ccl-gateway` instead of an nginx Ingress. Each renders a
  Certificate `<name>-tls` from the `acme-ca` ClusterIssuer, a ListenerSet `<name>` that
  adds an HTTPS listener for its host to the Gateway, and an HTTPRoute `<name>` on that
  listener to its Service. The default host is `<name>.gateway.<domain>` instead of
  `<name>.nginx.<domain>`; `deploymentUrl` still overrides it. The infra plane needs the
  Gateway API CRDs, the shared Gateway, and cert-manager with Gateway API support.
- **Breaking:** A host that `deploymentUrl` sets outside `*.gateway.<domain>` needs a DNS
  record that leads to the shared Gateway's LoadBalancer, not to nginx's. Otherwise the
  Certificate's HTTP-01 challenge fails, and each failure counts against Let's Encrypt's
  limit of 5 failed validations per host per hour.
- **Breaking:** `inference_deployment` and `dynamo_deployment` depend on
  `catalogs/deployments/edge` through `file://../edge`. Argo CD builds the dependency
  itself; rendering a chart with Helm directly needs `helm dependency build` first.
- **Breaking:** The certificate counts toward the component's health. The charts render
  the Certificate themselves, where cert-manager used to create it for the Ingress, so an
  `inference_deployment` or `dynamo_deployment` is `Progressing` until its certificate is
  issued and `Degraded` while an issuance has failed. Without DNS for the host, its set
  does not reach `RolloutComplete`.
- On an upgrade in place, the Certificate cert-manager created for the old Ingress is also
  named `<name>-tls` and has the Ingress as its owner. Kubernetes deletes it when Argo CD
  prunes the Ingress, and Argo CD's self-heal then creates it again from the chart.
- **Breaking:** In Go, the `inference_deployment` and `dynamo_deployment` `Values` embed
  `deployments.Endpoint`, which holds `Domain`, `DeploymentURL`,
  `EndpointCertificateAuthority`, `EndpointBearerToken` and `GatewayImplementation`. A
  struct literal sets them through `Endpoint`. `EndpointBearerToken` is a `string`, no
  longer a `*string`.
- **Breaking:** Without the nginx Ingress, the edge no longer rejects request bodies over
  15 MiB, no longer closes a connection after 900 seconds without upstream data (Istio
  sets no route timeout), and sends no `Strict-Transport-Security` header. For
  `inference_deployment` it no longer rewrites the Host header to
  `<name>.<namespace>.svc.cluster.local`: the container sees the client's Host. A plain-HTTP
  request to the host is no longer redirected to HTTPS. Without a valid bearer token the
  Gateway's authorization service answers it with 401; with one it gets 404, since the
  host's only listener is HTTPS and the Gateway's port 80 listener serves only ACME
  challenges.
- **Breaking:** `inference_deployment` and `dynamo_deployment` require
  `endpointBearerToken`: `Validate` rejects a deployment without one, or with a space,
  tab, CR or LF in it, and the chart fails to render, since the Gateway's authorization
  service denies every request to a host without one. The values schema lists it as
  required, so the Python `Values` models need `endpoint_bearer_token`. The token is
  stored in a Secret `<name>-bearer-token`, labelled `ccluster.nvidia.com/bearer-token:
  "true"` and annotated `ccluster.nvidia.com/host` with the deployment's host, for that
  service to enforce. No other rendered object carries the token; the CCLComponentSet and
  its Argo CD Applications hold it in their values. The quickstarts generate a token
  and send it.
- **Breaking:** The Service the HTTPRoute targets declares `backendProtocol` as its
  `appProtocol`, `http` or `grpc`; Istio cannot route gRPC without it.
  `inference_deployment` drops its `<name>-istio-friendly` ExternalName Service.
  `dynamo_deployment` replaces it with a ClusterIP Service `<name>` on the Frontend pods,
  since the Dynamo operator's `<name>-frontend` Service declares its port as HTTP.
- **Breaking:** `inference_deployment`'s scale-from-zero trigger reads
  `istio_requests_total` that the Gateway reports for the Service, keyed on
  `destination_service_name` and `destination_service_namespace`, instead of
  `nginx_ingress_controller_requests`. It counts only series with `reporter="source"`
  from `source_workload_namespace="gateway-system"`, so requests from a meshed client in
  the cluster do not wake the deployment, as before. Requests the Gateway's authorization service
  denies (`response_flags` `UAEX`) do not count, so a client without the bearer token can
  neither wake a deployment scaled to zero nor keep it running.
- **Breaking:** `final_stack`'s `acme-ca` ClusterIssuer solves HTTP-01 through the shared
  Gateway's `http` listener for a Certificate labelled
  `ccluster.nvidia.com/acme-solver: gateway`, as `inference_deployment` and
  `dynamo_deployment` now render. Any other Certificate, such as one cert-manager creates
  for an Ingress, still solves through the nginx ingress class. The Gateway solver needs
  cert-manager's Gateway API support, which `cluster_base.Components` now turns on; a
  plane that installs `cert_manager` another way must set
  `cert-manager.config.gatewayAPI.enabled` itself.
- The quickstarts install `gateway_api` before `istio`, `gateway_istio` after it, and
  `cert_manager` with Gateway API support, as `cluster_base.Components` does, and no
  longer install `ingress_nginx`. The README's Python example generates a bearer token
  and sends it.

### Removed
- **Breaking:** Client-certificate authentication. `inference_deployment` and
  `dynamo_deployment` no longer make the edge verify client certificates or render the
  `<name>-ca-secret` Secret. A non-empty `endpointCertificateAuthority` fails `Validate`
  and makes the chart fail to render, so a deployment that set one is not served without
  the check; use `endpointBearerToken` instead.
