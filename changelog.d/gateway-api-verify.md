### Added
- The ip operator verifies `gateway_api`: `Verified` stays False until the
  CustomResourceDefinitions `gateways.gateway.networking.k8s.io`,
  `httproutes.gateway.networking.k8s.io` and `listenersets.gateway.networking.k8s.io`
  exist and the cluster serves `gateway.networking.k8s.io/v1`. cert-manager needs that API
  at startup once `cert-manager.config.gatewayAPI.enabled` is on, and each deployment adds
  its HTTPS listener to the shared Gateway in a ListenerSet. The CRDs are found by name, so
  Gateway API CRDs installed by other means pass too; ones without ListenerSet, or older
  than Gateway API v1.0, which serve no v1, do not. A plane on a catalog revision from before `gateway_api` now reports it
  failing. The ip operator's ClusterRole now lists HTTPRoutes, which the operator reads
  from the API server, one object's metadata per pass, and never caches.

### Changed
- The ip operator reads ExternalSecrets from the API server, one object's metadata per
  pass, instead of caching them, so its ClusterRole only lists ExternalSecrets and no
  longer gets or watches them.
