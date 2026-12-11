### Added

- Inference and Dynamo deployments accept `deploymentPaused` to scale serving
  replicas to zero while retaining the route, endpoint and configuration. A paused
  deployment answers HTTP 503, or gRPC UNAVAILABLE, after the Gateway's bearer token
  check. Clearing the flag resumes the configured replica counts.
  The HTTPRoute carries the annotation `platform.centml.ai/deployment-pause-version: "1"`,
  which the Platform API reads to pause by scaling instead of deleting.
  After a resume, a failing KEDA Prometheus query can leave the autoscaled workload at zero.
