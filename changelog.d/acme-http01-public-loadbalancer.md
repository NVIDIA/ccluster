### Changed
- The `final_stack` Verifier now fails while `acme-ca` solves HTTP-01 and the `nginx` or
  `gateway` LoadBalancer reports an address the ACME server cannot reach: private,
  loopback, link-local or in the shared address space `100.64.0.0/10`, such as the LAN
  address k3s's servicelb hands out. `Verified` stays `False` with a message naming the
  LoadBalancer and its address, instead of the plane reporting ready while no certificate
  can be issued. An `acme-ca` without an HTTP-01 solver, and a LoadBalancer that reports
  only a hostname, are not judged.
