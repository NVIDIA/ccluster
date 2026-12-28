### Added

- Add the CCLGPUQuota API and control-plane publisher using CCLComponentSets
  for standalone KAI GPU Queues, with name-based registration references,
  optional display names, current publication status, retirement and ordered
  cleanup. Unregister retries inaccessible cleanup for three minutes before
  finishing locally best-effort and reporting that remote Queues may remain.
  Workload assignment remains unsupported.
