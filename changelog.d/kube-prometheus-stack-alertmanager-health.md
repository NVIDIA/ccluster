### Fixed
- The `kube_prometheus_stack` component no longer reports `Healthy` while its Alertmanager
  fails to reconcile, such as when its config routes to an undefined receiver. Its health
  now reads the Alertmanager's `Reconciled` and `Available` conditions: `Degraded`, with
  prometheus-operator's reason and message, when `Reconciled` is `False`, and `Progressing`
  until both are `True`. A `CCLComponentSet` no longer reaches `RolloutComplete` without a
  running Alertmanager.
