### Changed
- **Breaking:** `network_operator` no longer installs node feature discovery (NFD);
  `gpu_operator` does. A set without `gpu_operator`, or with its `gpu-operator.nfd.enabled`
  set to `false`, now has no NFD, and nothing labels its nodes with `pci-15b3.present`. To
  keep it, set `network-operator.nfd.enabled` and
  `network-operator.nfd.deployNodeFeatureRules` to `true`. The Go and Python
  `network_operator` values now model both.

### Fixed
- A first install of every `cluster_base.Components()` component no longer stops partway:
  - `metrics-server` installs before `istio`. Without the resource metrics API, Argo CD
    reported istiod's HorizontalPodAutoscaler as `Degraded`, and the rollout stopped there.
  - `longhorn` turns off `preUpgradeChecker.jobEnabled`. Argo CD ran that Job on the first
    install, before its ServiceAccount existed, so the Job and the sync failed.
  - `network_operator` and `gpu_operator` no longer both install the NFD CRDs, at different
    versions, and overwrite each other's.
