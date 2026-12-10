### Fixed
- `catalogs/cluster_base/gpu_operator` no longer points the MIG manager at
  `custom-mig-parted-config`, a ConfigMap it rendered only when `gpu-operator.enabled`
  was set, which no default does, and then only into the `gpu-operator` namespace. The
  MIG manager waited in Init without it. It now reads the operator's own
  `default-mig-parted-config`, which carries NVIDIA's layouts for every supported GPU.

### Removed
- **Breaking:** the `h200-mixed` MIG layout. Its profile counts were all zero and one of
  its profiles was named for GH200, so mig-parted rejected it and
  `nvidia.com/mig.config.state` became `failed`. Label H200 nodes
  `nvidia.com/mig.config=all-balanced` for the same mix of two 1g.18gb, one 2g.35gb and
  one 3g.71gb, or bring a ConfigMap of your own through `migManager.config`.
