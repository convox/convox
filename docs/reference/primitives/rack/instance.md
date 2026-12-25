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

Both commands below take the instance ID as `convox instances` lists it in the `ID` column, which is the Kubernetes node name. Any other ID, such as an EC2 instance ID, fails with `instance not found`.

### Connecting to an Instance
```bash
$ convox instances ssh ip-10-1-1-1.ec2.internal --key ~/.ssh/rack/priv.pem
```
`--key` is required and takes the private key file that [`convox instances keyroll`](/reference/cli/instances#instances-keyroll) generates.

### Terminating an Instance
```bash
$ convox instances terminate ip-10-1-1-1.ec2.internal
Terminating instance... OK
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
3. **Terminate cloud VM**: on AWS, the underlying EC2 instance is terminated via `ec2:TerminateInstances`. On other v3 providers, only the Kubernetes node is removed and the cloud VM must be terminated through the provider's own tools
4. **Delete**: removes the Kubernetes node object

Before Rack version `3.26.3`, steps 3 and 4 ran in the opposite order.

On a Rack with `high_availability=false` (AWS, Azure and DigitalOcean), from Rack version 3.26.1, a Ready node that holds a single-replica router, internal router, Rack API or resolver pod is drained without interrupting that pod: the Rack starts a replacement on another node, and the old pod is evicted once the replacement runs, inside the same 5-minute deadline. The Rack starts a replacement only for a node older than five minutes, and only when another node can run the pod. Past the deadline the pod is force-deleted, as with any PDB-blocked eviction.

From Rack version `3.26.3`, with any CLI version, the command returns after at most 45 seconds and the Rack finishes a longer drain on its own:

| Situation | Result |
|-----------|--------|
| The drain ends within 45 seconds | The command prints the result: `OK`, or the error |
| The drain takes longer | The command prints `OK` after 45 seconds and the Rack finishes the drain. A drain is still limited to 5 minutes, after which blocked pods are force-deleted |
| The command is run again while the node is being terminated | It returns within about 5 seconds |
| The drain fails after the command returned | The node stays in `convox instances`, cordoned. Run the command again |
| The Rack API pod that runs the drain is replaced, including when it runs on the node being terminated | Another Rack API pod finishes the terminate within a few minutes |
| The node is uncordoned with `kubectl uncordon` | A terminate that is waiting for another Rack API pod to take it over is cancelled. A drain that is running does not stop |

A terminate is finished when the node no longer appears in `convox instances`. `convox rack logs` shows its progress:

| Log line | Meaning |
|----------|---------|
| `ns=instance at=terminate id=<node> state=draining` | The command returned while the drain was still running |
| `ns=instance at=terminate id=<node> state=resumed from=<pod>` | Another Rack API pod took over the terminate |
| `ns=instance at=terminate id=<node> state=done` | The node is terminated |
| `ns=instance at=terminate id=<node> state=failed error="..."` | The terminate failed |

A script that terminates several nodes in a row no longer waits for each drain beyond 45 seconds, so the drains can overlap. To terminate one node at a time, wait until the node has left `convox instances` before terminating the next one.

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

On an AWS rack this cordons the node, force-deletes any remaining non-DaemonSet/non-mirror pods (since the node is NotReady), terminates the underlying EC2 instance, and deletes the Kubernetes node object. Before Rack version `3.26.3` the node object was deleted before the EC2 instance was terminated. On other v3 providers, the same cordon/drain/node-deletion flow runs and the cloud VM is left in place.
