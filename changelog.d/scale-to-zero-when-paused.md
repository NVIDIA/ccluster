### Added

- Inference and Dynamo deployments accept `deploymentPaused` to scale serving
  replicas to zero while retaining the route, endpoint and configuration. A paused
  deployment answers HTTP 503, or gRPC UNAVAILABLE, after the Gateway's bearer token
  check. Clearing the flag resumes the configured replica counts.
  After a resume, a failing KEDA Prometheus query can leave the autoscaled workload at zero.
