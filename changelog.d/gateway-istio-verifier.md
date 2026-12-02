### Added
- The ip operator verifies `gateway_istio`: `Verified` stays False until the Gateway
  `gateway-system/ccl-gateway` is `Accepted` and `Programmed` for its current generation,
  the Service `gateway-system/ccl-gateway-istio` in front of its pods has a ready
  endpoint, the AuthorizationPolicy `gateway-system/bearer-authz` exists, and the Service
  `gateway-system/bearer-authz` has a ready endpoint. Istio sets `Programmed` only once
  the Gateway's LoadBalancer Service has an address, so a cluster without a LoadBalancer
  provider, such as kind, never verifies `gateway_istio`. It sets `Programmed` without
  waiting for the gateway pods to be ready, hence the endpoint check. The istio
  component's `bearer-authz` extension provider is not checked. The ip operator's
  ClusterRole now reads Gateways and AuthorizationPolicies. It caches both
  cluster-wide, AuthorizationPolicies as metadata only.
