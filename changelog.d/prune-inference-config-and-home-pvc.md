### Fixed
- `catalogs/deployments/inference_deployment` no longer has Argo CD delete the previous
  revision's config ConfigMap while that revision's pods still mount it. The ConfigMap
  carries `PruneLast=true`, so a revision change prunes it only after the Rollout is
  Healthy, and not by a sync whose Rollout ends Degraded.
- `catalogs/deployments/compute_deployment` no longer deletes its home PVC, and the data
  on it, when `homePvcName` is set to a separately managed claim. The chart's claim
  carries `Prune=false` and `IgnoreExtraneous`: it stays, without holding the component
  OutOfSync, until it is deleted by hand or the component is deleted.
