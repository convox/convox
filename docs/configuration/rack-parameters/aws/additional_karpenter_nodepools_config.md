---
title: "additional_karpenter_nodepools_config"
description: "The additional_karpenter_nodepools_config AWS rack parameter creates custom Karpenter NodePools beyond the built-in workload and build pools."
slug: additional_karpenter_nodepools_config
url: /configuration/rack-parameters/aws/additional_karpenter_nodepools_config
---

# additional_karpenter_nodepools_config

## Description

The `additional_karpenter_nodepools_config` parameter creates custom [Karpenter](/configuration/scaling/karpenter) NodePools beyond the built-in workload and build pools. Each entry in the JSON array produces its own NodePool + EC2NodeClass pair with the same infrastructure settings (subnet discovery, security groups, IAM role) as the workload pool.

Use this for dedicated GPU pools, tenant isolation, specialized instance requirements, batch processing pools, or gVisor pools for Convox Sandboxes.

## Default Value

The default value is empty (no custom NodePools).

## Setting the Parameter

**Using a JSON string:**

```bash
$ convox rack params set additional_karpenter_nodepools_config='[{"name":"gpu","instance_families":"g5,g6","capacity_types":"on-demand","cpu_limit":64,"memory_limit_gb":256,"taints":"nvidia.com/gpu=true:NoSchedule","disk":200,"volume_iops":4000,"volume_throughput":600}]' -r rackName
Updating parameters... OK
```

`volume_iops` and `volume_throughput` need Rack version `3.25.7`. Omit them to inherit the Rack-wide Karpenter values.

Target Services to the GPU pool using `nodeSelectorLabels` and `scale.gpu` in `convox.yml`:

```yaml
services:
  ml-worker:
    build: .
    scale:
      gpu:
        count: 1
        vendor: nvidia
    nodeSelectorLabels:
      convox.io/nodepool: gpu
```

**Using a JSON file:**

```bash
$ convox rack params set additional_karpenter_nodepools_config=/path/to/nodepools.json -r rackName
Updating parameters... OK
```

## Removing a Pool

The parameter holds the full list, so you remove a pool by submitting the list without it. Because that drains and deletes the pool's nodes, the CLI refuses the change unless you pass `--force`:

```bash
$ convox rack params set additional_karpenter_nodepools_config='[{"name":"batch","instance_families":"c5"}]' -r rackName
ERROR: destructive change, removes node pools from the rack: analytics
  Their nodes are drained and deleted. Services pinned to convox.io/nodepool=analytics become unschedulable.
  Re-run with --force to proceed
```

```bash
$ convox rack params set additional_karpenter_nodepools_config='[{"name":"batch","instance_families":"c5"}]' --force -r rackName
Updating parameters... OK
```

`--force` also accepts the short form `-f`.

The guard triggers on any change that drops a pool name, which includes renaming a pool and clearing the parameter. Adding a pool, and editing one in place such as raising its `cpu_limit`, are accepted with no flag.

This check runs in the `convox` CLI as of `3.25.4` and returns before any Terraform apply, so it arrives with an updated CLI rather than with a Rack update, and it does not cover a parameter change made through Console. Services left pinned to a pool that no longer exists cannot schedule, and a deploy that targets a missing pool is rejected up front. See [Node Pool Validation](/configuration/scaling/karpenter#node-pool-validation).

Stop any Convox Sandboxes running on a pool before you remove it. Karpenter does not remove a node while a sandbox runs on it, so the node and the sandbox stay until the sandbox ends. See [Sandbox Lifetime on Karpenter Nodes](#sandbox-lifetime-on-karpenter-nodes).

## gVisor for Convox Sandboxes

Set `"gvisor": true` on a pool to run [Convox Sandboxes](/sandboxes) on it under [gVisor](https://gvisor.dev), which gives each sandbox its own user-space kernel in place of the node's.

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `gvisor` | bool | `false` | When `true`, installs gVisor on the pool's nodes so sandboxes can run under it. Cannot be combined with `ami_id`. Needs Rack version `3.26.2` or later |

```json
[{"name": "sandbox", "dedicated": true, "gvisor": true, "cpu_limit": 64, "memory_limit_gb": 256}]
```

Then set **Runtime class** to `gvisor` on the **Sandboxes** card of the Rack's **Settings** page in Convox Console. The RuntimeClass places sandboxes on the gVisor nodes, so the card needs no node labels for this.

| What | Detail |
|------|--------|
| Install | Each node downloads a pinned gVisor release from `storage.googleapis.com` at boot, checks its SHA-512 checksum, and registers the `runsc` runtime with containerd. x86 and Arm instance types both work |
| Failed install | The node still joins the cluster. Sandboxes that ask for `gvisor` do not start on it, and never run there without gVisor. A node with no route to `storage.googleapis.com` ends up in this state |
| Node label | `convox.io/sandbox-runtime=gvisor` |
| RuntimeClass | The Rack creates a RuntimeClass named `gvisor` (handler `runsc`) that schedules only onto nodes with that label and tolerates the `dedicated-node` taint. The Rack allows `gvisor` for sandboxes on its own, with no entry in [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes) |
| Other pods | Pods that do not ask for the runtime class run as standard containers and can still schedule onto the pool. Set `dedicated` to keep the nodes for sandboxes |
| Node OS | A gVisor pool works on a Rack with [karpenter_node_os](/configuration/rack-parameters/aws/karpenter_node_os) set to `bottlerocket`, because additional pools always run Amazon Linux 2023 |

gVisor is a kernel boundary only. Network isolation for sandboxes comes from [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) set to `true`; without it, a sandbox on a gVisor node can still reach other pods, the Rack API, and the VPC.

Under gVisor, `/tmp` is held in memory and counts against the sandbox's memory limit, not its disk. A gVisor sandbox started with no memory limit gets one from the Rack: its memory request, or `1Gi` when it has no request.

`gvisor` cannot be combined with `ami_id`, because the Rack installs gVisor only on the default AMI. The CLI refuses the combination:

```text
ERROR: karpenter nodepool 'sandbox': gvisor needs the default AL2023 AMI; remove ami_id
```

Turning `gvisor` on or off for an existing pool changes its EC2NodeClass, and Karpenter replaces the pool's nodes as drifted. A node that holds a running sandbox is replaced after the sandbox ends, as described below.

Edit this list with CLI `3.26.2` or later once `gvisor` is in use. An older CLI decodes the list, re-encodes it, and writes back the parameter without the field.

### Sandbox Lifetime on Karpenter Nodes

From Rack version `3.26.2`, every sandbox pod carries the annotation `karpenter.sh/do-not-disrupt: "true"`, on gVisor pools and on every other pool. A sandbox run that sends its own `karpenter.sh/do-not-disrupt` annotation keeps its value in place of the Rack's.

| Value | Karpenter treats the sandbox as |
|-------|---------------------------------|
| `"true"` (the Rack's value) | protected for as long as it runs |
| a duration, such as `"30m"` | protected for that long after the pod starts |
| anything else, `"false"` included | an invalid value: Karpenter records an event on the pod and ignores the annotation |

While a protected sandbox runs on a node:

| Event | What happens |
|-------|--------------|
| Consolidation | Karpenter does not consolidate the node |
| Drift, such as after a Rack update that changes the pool | Karpenter does not replace the node until the sandbox ends |
| Expiry (`node_expiry`, or [karpenter_node_expiry](/configuration/rack-parameters/aws/karpenter_node_expiry)) | The node stops taking new pods and is removed once its sandboxes end. Additional pools set no `terminationGracePeriod`, so nothing cuts the wait short |
| Spot interruption, node repair | The sandbox ends with the node |

On the workload pool, a `terminationGracePeriod` set through [karpenter_config](/configuration/rack-parameters/aws/karpenter_config) limits this wait: once it passes, drift and expiry end the sandbox.

A node stays up, and is billed, as long as one sandbox runs on it, warm pool sandboxes included.

Stop the sandboxes on a pool before an update that removes the pool or sets [karpenter_enabled](/configuration/rack-parameters/aws/karpenter_enabled) to `false`. Karpenter does not remove a node while a sandbox runs on it, so those nodes and their sandboxes stay until the sandboxes end. Uninstalling the Rack is not affected.

## Additional Information

- **Input formats:** Raw JSON string, base64-encoded JSON, or a `.json` file path.
- Every custom pool automatically gets a `convox.io/nodepool={name}` label. Target Services to a custom pool using `nodeSelectorLabels` in `convox.yml`.
- **Pool name validation:** Lowercase alphanumeric with dashes, max 63 chars. Reserved names: `workload`, `build`, `default`, `system`. Duplicate names are rejected.
- **Custom AMIs:** Set `"ami_id": "ami-..."` on a pool to run its nodes on your own AL2023-based AMI, which a GPU pool needs to run an NVIDIA driver newer than the one AWS ships. See [GPU Nodes and Custom AMIs](/configuration/scaling/gpu-nodes).
- **CLI version for `ami_id`:** Editing this pool list needs `convox` CLI `3.25.5` or newer once the field is in use. An older CLI rewrites the parameter without it.
- **Per-pool volume performance:** from Rack version `3.25.7`, `"volume_iops"` and `"volume_throughput"` set provisioned IOPS and MiB/s on that pool's root volume, overriding [`karpenter_node_volume_iops`](/configuration/rack-parameters/aws/karpenter_node_volume_iops) and [`karpenter_node_volume_throughput`](/configuration/rack-parameters/aws/karpenter_node_volume_throughput). A pool that sets neither inherits the Rack-wide values. Both keys are gp3 only, and a pool is judged against its own `volume_type`, which defaults to `gp3`. A pool whose `volume_type` is `gp2`, `io1` or `io2` is rejected:
  ```text
  ERROR: karpenter nodepool 'gpu': volume_iops requires volume_type gp3 (currently io2)
  ```
- **CLI version for `volume_iops` and `volume_throughput`:** as with `ami_id`, editing this pool list needs a `convox` CLI at `3.25.7` or newer once either field is in use. An older CLI decodes the list into its own structure, re-encodes it, and writes back a parameter with the fields it does not know dropped. This is not a Rack version requirement, so run [`sudo convox update`](/reference/cli/update) before editing the list.
- **Pool isolation:** Set `"dedicated": true` on a pool entry to automatically add a `dedicated-node={name}:NoSchedule` taint. Convox auto-injects the matching toleration for Services targeting the pool via `nodeSelectorLabels`. This is the simplest way to isolate a pool without manual taint configuration.
- For pools with custom taints beyond `dedicated`, see [Using Taints to Protect Nodes](/configuration/scaling/karpenter#using-taints-to-protect-nodes) for how tolerations are handled (GPU taints are auto-tolerated via `scale.gpu`; `convox.yml` does not have a `tolerations` field).
- **Node expiry:** from Rack version `3.25.6`, a pool with no `node_expiry` field inherits the Rack's [`karpenter_node_expiry`](/configuration/rack-parameters/aws/karpenter_node_expiry) instead of a fixed `720h`. A per-pool `node_expiry` still overrides it.
- The disruption window set by [`karpenter_disruption_block_schedule`](/configuration/rack-parameters/aws/karpenter_disruption_block_schedule) and [`karpenter_disruption_block_duration`](/configuration/rack-parameters/aws/karpenter_disruption_block_duration) applies to every pool declared here.
- See the [Karpenter](/configuration/scaling/karpenter#additional_karpenter_nodepools_config-custom-nodepools) feature page for the full per-pool field reference and examples.

## See Also

- [Karpenter](/configuration/scaling/karpenter) for the full Karpenter configuration reference
- [karpenter_config](/configuration/rack-parameters/aws/karpenter_config) for overriding the workload NodePool
- [additional_node_groups_config](/configuration/rack-parameters/aws/additional_node_groups_config) for custom EKS managed node groups
- [Workload Placement](/configuration/scaling/workload-placement) for node targeting with `nodeSelectorLabels`
- [GPU Nodes and Custom AMIs](/configuration/scaling/gpu-nodes) for the `ami_id` field and the NVIDIA driver it carries
- [karpenter_node_volume_iops](/configuration/rack-parameters/aws/karpenter_node_volume_iops) and [karpenter_node_volume_throughput](/configuration/rack-parameters/aws/karpenter_node_volume_throughput) for the Rack-wide values a pool inherits
- [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes) and [sandbox_storage_class](/configuration/rack-parameters/aws/sandbox_storage_class) for the other Rack settings Convox Sandboxes use
