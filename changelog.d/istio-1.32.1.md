### Security
- `catalogs/cluster_base/istio` upgrades Istio from 1.32.0 to 1.32.1, which fixes the
  vulnerabilities in
  [ISTIO-SECURITY-2026-010](https://istio.io/latest/news/security/istio-security-2026-010/).
  The most severe, CVE-2026-145368, lets an xDS NACK for an unsubscribed type crash istiod in
  every installation. istiod 1.32.1 is built against Gateway API v1.7.0;
  `catalogs/cluster_base/gateway_api` keeps the v1.6.1 CRDs, which meet the minimum CRD
  versions istiod 1.32.1 requires.
