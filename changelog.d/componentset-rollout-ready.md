### Added
- `CCLComponentSet` reports `RolloutReady`. The `Rollout` column in `kubectl get` and
  `ccluster list` shows whether a rollout has finished, is waiting, needs action or is
  terminating. The condition message explains what is blocking it.

### Changed
- **Breaking:** Upgrade the control-plane operator and its CRD before the Go and
  Python clients, CLI and dashboard. Downgrade those consumers first on rollback.
  Older operators do not maintain `RolloutReady`, so it can be missing or still
  report success after a rollout becomes blocked.
