### Added
- `gateway_istio` runs `bearer-authz`, an Envoy HTTP ext_authz service that checks bearer
  tokens at the shared Gateway `gateway-system/ccl-gateway`. A gateway-wide
  `AuthorizationPolicy` with `action: CUSTOM` sends it every request except ACME HTTP-01
  challenges on port 80. A host named in the `ccluster.nvidia.com/host` annotation of a
  Secret labelled `ccluster.nvidia.com/bearer-token: "true"` requires
  `Authorization: Bearer <token>` with the Secret's `token`; a missing or wrong token gets
  401. The token must match exactly, where ingress-nginx matched a case-insensitive
  prefix. Every deployment must set a token: a request to a host that has none gets 403.
  Rotating or deleting the Secret takes effect without a restart.
- A bearer token Secret counts only when its namespace is the one namespace whose
  ListenerSet listener on port 443 for the host `ccl-gateway` accepted, so a tenant cannot
  set or override another tenant's token. Listeners on other ports do not count, so a
  tenant cannot deny another tenant's host by adding a listener for it on a free port.
  Every request to a host gets 403 when no namespace or more than one serves it on port
  443, or when the serving namespace has no such Secret for it, several, or one whose
  `token` is empty or contains whitespace.
- Limitation: `bearer-authz` does not see which port a request arrived on, so a host's
  token applies on every port of `ccl-gateway`. A request to the host on another port,
  which another namespace's listener may route to that namespace's backend, is checked
  against the token of the namespace that serves the host on port 443.
- `bearer-authz` scales on CPU with a HorizontalPodAutoscaler from 2 to 20 replicas (250m
  CPU request each), and a PodDisruptionBudget lets a drain evict one replica at a time.
- `bearer-authz` runs with a ClusterRole that lists and watches every Secret and
  ListenerSet in the cluster: RBAC cannot narrow a list to the bearer token label.
- The `istio` component registers the mesh extension provider `bearer-authz`.
- The `ghcr.io/nvidia/ccluster-bearer-authz` image, published like the other images.
  While no replica is ready, or a check fails or times out after 1s, the Gateway denies
  the request with 503, so clients retry it as an outage.
