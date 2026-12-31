### Fixed
- `inference_deployment` scaled to zero wakes on the first request a Gateway pod answers
  for it, not only on a later one. `rate()` misses the request that creates an
  `istio_requests_total` series, and the first request to a deployment at zero replicas
  often creates one (503 with response flag `UH`). The scale-from-zero trigger now also
  counts a series that appeared within the last 5 minutes, but only on a Gateway pod that
  Prometheus already saw 5 minutes ago or that started within that time, so lost
  Prometheus history or a failed scrape does not wake every deployment scaled to zero.
