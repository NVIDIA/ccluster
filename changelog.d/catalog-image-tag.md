### Added
- The cp operator's `--catalog-image-tag` (`CCLUSTER_CATALOG_IMAGE_TAG`): the tag of the
  images built with the catalog revision, which it passes to every chart as the Helm
  parameter `global.ccluster.imageTag`. The packaged cp chart sets it to the release
  version, or to the commit hash for a development build.

### Changed
- **Breaking:** `compute_deployment` pulls the `ccluster-compute-ssh` launcher at
  `global.ccluster.imageTag` instead of a version written into its `values.yaml`, so a
  development catalog runs the launcher built from the same commit. Rendered without that
  value, as with `helm template` or by an operator without `--catalog-image-tag`, it fails
  unless `sshInjectorImage` is set.
- **Breaking:** `gateway_istio` takes the tag of its `ccluster-bearer-authz` image from
  `global.ccluster.imageTag` the same way. Without that value it fails to render unless
  `bearerAuthz.image` is set, and every later `cluster_base` component waits for it.
