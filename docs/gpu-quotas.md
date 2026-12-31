# GPU quota publisher

Administrators can publish standalone KAI GPU Queues using `CCLGPUQuota`.
Workload quota assignment is not supported yet; do not manually assign workloads
to these Queues. Continue using `kai_gpu_queues` for existing workload deployments.
Quota management uses Kubernetes RBAC and is intended for trusted administrators.

## Create a quota

Install KAI on the infra plane and wait for its Config and SchedulingShard to be
available for their current generations. This publisher supports one unpartitioned
SchedulingShard named `default`. MIG, DRA and cross-shard budgets remain outside
the supported workload scope.

Use the same control-plane namespace as the cluster registration and reference
it by name. Pin a dedicated control-plane kubeconfig before running commands.

```yaml
apiVersion: ccluster.nvidia.com/v1alpha1
kind: CCLGPUQuota
metadata:
  name: quota-training-a1b2c3
  namespace: team-a
spec:
  infraPlaneRef:
    name: gpu-a
  displayName: Training
  gpuLimit: 16
  acceptingNewWorkloads: true
```

`infraPlaneRef.name` is immutable and follows the registration name. Replacing
that registration can deploy the Queue to another cluster; inspect the old cluster
for resources left behind. `displayName` is optional, editable and non-unique;
when blank, the resource name is used.

`gpuLimit` accepts whole numbers from -1 to 2147483647. -1 is unlimited, zero admits
no GPUs, and positive values set both KAI's quota and maximum limit. CPU and memory
are unlimited. This does not reserve GPUs or guarantee free capacity. Configured
limits can exceed cluster capacity. Lowering a limit does not immediately evict Pods.

## Check and change a quota

```bash
kubectl -n team-a get cclgpuquotas
kubectl -n team-a describe cclgpuquota quota-training-a1b2c3
kubectl -n team-a patch cclgpuquota quota-training-a1b2c3 --type=merge -p '{"spec":{"gpuLimit":8}}'
```

`Ready=True` means the current policy was published successfully. It does not
promise scheduler availability or GPU headroom. A changed quota remains not ready
until its current configuration has completed rollout. Failure conditions retain
useful deployment reasons and messages. Inspect the named `status.componentSetName`
for rollout details. Fix dependency or Argo CD sync failures and let reconciliation
retry; previously published resources remain in place.

Setting `acceptingNewWorkloads: false` records retirement as `Retired=True` and
preserves the Queue and limit. It does not yet admit or reject workload assignments.

## Delete and troubleshoot cleanup

Delete quotas before unregistering their plane or uninstalling the operator:

```bash
kubectl -n team-a delete cclgpuquota quota-training-a1b2c3 --wait=true --timeout=5m
```

Keep the operators running until deletion finishes. The registration and its
credentials remain needed while quotas are being cleaned up. A successful
`ccluster unregister` command does not mean all finalizers have completed;
wait for the registration to disappear before uninstalling.

- `CleanupBlocked`: inspect the condition message. Remove known consumer Pods,
  resolve ownership conflicts or restore access. If an Application was manually
  removed but its Queue remains, the message names resources requiring manual
  cleanup; deployment objects are not recreated during deletion.
- Active registration outages keep retrying. During unregister, remote access
  failures retry for three minutes from the registration deletion request before
  local cleanup may finish best-effort. `CleanupSkipped=True` and operator logs
  warn that a remote Queue may remain. Logs name the Queue for later cleanup.
- Known consumers, foreign ownership and unrelated finalizers still block cleanup
  after that window. A forced namespace deletion or manual finalizer removal
  bypasses cleanup protection.

See [installation](installation.md#uninstalling) for complete uninstall ordering
and [design](../DESIGN.md#4a-cclgpuquota--publishing-standalone-gpu-budgets) for
controller responsibilities and lifecycle details.
