### Fixed
- The cp operator's `DNSReady` message lists the first ten invalid LoadBalancers and the
  first ten records, and the ip operator's `Verified` message the first ten LoadBalancer
  conflicts and the first ten Services in each, then how many more, so both stay within
  the 32768 characters a condition allows. A longer message failed the whole status
  write, which was then retried without end.
