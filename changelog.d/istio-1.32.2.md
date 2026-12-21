### Security
- `catalogs/cluster_base/istio` upgrades Istio from 1.32.0 to 1.32.2, which fixes the
  vulnerabilities in
  [ISTIO-SECURITY-2026-010](https://istio.io/latest/news/security/istio-security-2026-010/)
  and
  [ISTIO-SECURITY-2026-011](https://istio.io/latest/news/security/istio-security-2026-011/).
  Two of them affect every installation: CVE-2026-145368 lets an xDS NACK for an unsubscribed
  type crash istiod, and GHSA-9437-hqf7-89h4 lets xDS clients exhaust istiod's memory with
  unique `ISTIO_VERSION` values. istiod 1.32.2 is built against Gateway API v1.7.0;
  `catalogs/cluster_base/gateway_api` keeps the v1.6.1 CRDs, which meet the minimum CRD
  versions istiod 1.32.2 requires.
