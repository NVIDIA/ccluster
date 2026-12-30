### Changed
- `network_operator` no longer installs node feature discovery (NFD); `gpu_operator` does. A
  set that installs `network_operator` without `gpu_operator` now has no NFD unless it sets
  `network-operator.nfd.enabled` and `network-operator.nfd.deployNodeFeatureRules` to `true`.

### Fixed
- A first install of every `cluster_base.Components()` component no longer stops partway:
  - `metrics-server` installs before `istio`. Without the resource metrics API, Argo CD
    reported istiod's HorizontalPodAutoscaler as `Degraded`, and the rollout stopped there.
  - `longhorn` turns off `preUpgradeChecker.jobEnabled`. Argo CD ran that Job on the first
    install, before its ServiceAccount existed, and the sync never finished.
  - `network_operator` and `gpu_operator` no longer both install the NFD CRDs, at different
    versions, and overwrite each other's.
