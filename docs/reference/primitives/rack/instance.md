---
title: "Instance"
description: "An Instance is a compute node that provides CPU and memory capacity for running Processes, managed through node_type and scaling Rack Parameters."
slug: instance
url: /reference/primitives/rack/instance
---
# Instance

An Instance provides capacity for running [Processes](/reference/primitives/app/process)

## List Instances
```bash
    $ convox instances
    ID                            STATUS   STARTED         PS  CPU    MEM    PUBLIC         PRIVATE   TYPE
    ip-10-1-1-1.ec2.internal      running  10 minutes ago  8   0.00%  0.00%  18.200.200.99  10.1.1.1  m5.large
    ip-10-1-2-2.ec2.internal      running  10 minutes ago  6   0.00%  0.00%  3.80.240.200   10.1.2.2  m5.large
    ip-10-1-3-3.ec2.internal      running  10 minutes ago  8   0.00%  0.00%  3.90.90.200    10.1.3.3  m5.large
```

## Attributes

| Attribute  | Description                                                                                                                    |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------ |
| **id**     | The unique identifier of the instance                                                                                          |
| **status** | The current status of the instance (`pending`, `running`)                                                                      |
| **type**   | The cloud instance type, read from the node's `node.kubernetes.io/instance-type` label. Empty when the node has no such label. |

## Management

Instance types and counts are managed through [Rack Parameters](/configuration/rack-parameters). Use `node_type` to change the instance size and scaling parameters to control the number of instances in your cluster.

### Connecting to an Instance
```bash
$ convox instances ssh i-0a1b2c3d4e5f
```

### Terminating an Instance
```bash
$ convox instances terminate i-0a1b2c3d4e5f
```
Terminated instances are automatically replaced by the cluster autoscaler.

### Termination Behavior

> On Kubernetes-based (v3) racks, `convox instances terminate` is implemented in rack version 3.24.4 and later. Earlier v3 rack versions return `ERROR: unimplemented`.

On Kubernetes-based (v3) racks, `convox instances terminate` performs a safe, drain-aware sequence:

1. **Cordon**: marks the node `Unschedulable` so new pods are not scheduled onto it
2. **Drain**: removes pods from the node according to the node's readiness state:
   - **Ready nodes** use the Kubernetes Eviction API (`policy/v1`), which respects PodDisruptionBudgets. PDB-blocked evictions retry every 5 seconds for up to a 5-minute deadline, then fall back to force-delete
   - **NotReady nodes** force-delete pods immediately, since kubelet on a NotReady node cannot process evictions
   - DaemonSet-managed pods and mirror pods are skipped during drain, matching `kubectl drain` semantics
3. **Delete**: removes the Kubernetes node object
4. **Terminate cloud VM**: on AWS, the underlying EC2 instance is terminated via `ec2:TerminateInstances`. On other v3 providers, only the Kubernetes node is removed and the cloud VM must be terminated through the provider's own tools

On a Rack with `high_availability=false` (AWS, Azure and DigitalOcean), from Rack version 3.26.1, a Ready node that holds a single-replica router, internal router, Rack API or resolver pod is drained without interrupting that pod: the Rack starts a replacement on another node, and the old pod is evicted once the replacement runs, inside the same 5-minute deadline. The Rack starts a replacement only for a node older than five minutes, and only when another node can run the pod. Past the deadline the pod is force-deleted, as with any PDB-blocked eviction.

**Per-provider cloud VM reclamation:**

| Provider     | Cordon + Drain | K8s Node Deletion | Cloud VM Termination |
|--------------|----------------|-------------------|----------------------|
| AWS          | Yes            | Yes               | Yes (EC2)            |
| GCP          | Yes            | Yes               | No (manual)          |
| Azure        | Yes            | Yes               | No (manual)          |
| DigitalOcean | Yes            | Yes               | No (manual)          |
| Metal        | Yes            | Yes               | No (manual)          |
| Local        | Yes            | Yes               | N/A                  |

### Cleaning Up a Stuck or NotReady Node

Use `convox instances terminate` to clean up a node left behind after an EKS upgrade that could not drain, for example a node running an older kubelet version that failed during a rolling upgrade. Stuck `NotReady` nodes can also cause subsequent rack updates to fail.

Identify the stuck node. A NotReady node shows status `pending` in the instance list, even when it started long ago:

```bash
$ convox instances -r rackName
ID                         STATUS   STARTED      PS  CPU     MEM     PUBLIC       PRIVATE    TYPE
ip-10-0-1-42.ec2.internal  pending  2 days ago   0   0.00%   0.00%   3.92.14.106  10.0.1.42  t3.large
ip-10-0-1-87.ec2.internal  running  3 hours ago  8   12.40%  34.10%  3.92.18.220  10.0.1.87  t3.large
```

Terminate it:

```bash
$ convox instances terminate ip-10-0-1-42.ec2.internal -r rackName
Terminating instance... OK
```

On an AWS rack this cordons the node, force-deletes any remaining non-DaemonSet/non-mirror pods (since the node is NotReady), deletes the Kubernetes node object, and terminates the underlying EC2 instance. On other v3 providers, the same cordon/drain/node-deletion flow runs and the cloud VM is left in place.
