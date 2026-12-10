### Changed
- `CCLClusterConfig` `status.loadBalancers` holds at most 256 entries
  (`v1alpha1.MaxLoadBalancers`). Past that the ip operator keeps the 256 oldest labelled
  LoadBalancer Services, still listed by label value, and reports
  `Verified=False/LoadBalancerLimitExceeded` with the count and the first of those left
  out. A new LoadBalancer never pushes out one whose record is already published.

### Fixed
- The ip operator's `Verified` message and the cp operator's `DNSReady` message list at
  most ten conflicts, left-out LoadBalancers, invalid LoadBalancers or records, then how
  many more, so they stay within the 32768 characters a condition allows. A longer message
  failed the whole status write, which then retried forever.
- The cp operator leaves out of `CCLInfraPlane` `status.clusterConfig` and its DNS records
  any `loadBalancers` entry that field's schema rejects, such as a duplicate name or one
  past the limit, from an infra-plane cluster on an older CRD or operator. It reports them
  in `DNSReady` instead of failing the whole status write.
