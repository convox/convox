---
title: "Sandbox Isolation"
description: "What a Rack enforces on sandboxes at each isolation level, how the level is set, and how to reach standard and hardened isolation."
slug: sandbox-isolation
url: /sandboxes/isolation
---

# Sandbox Isolation

Sandboxes run code you did not write. Each Rack enabled as a sandbox target reports one of three isolation levels:

| Level | Network isolation | Runtime | When |
|-------|-------------------|---------|------|
| `none` | None. Sandboxes can reach other pods, the Rack API and your network | Any | The Rack is not on AWS, `network_policy_enable` is not `true`, or the Console holds no parameters for the Rack |
| `standard` | On | Regular containers that share the node's kernel | Network isolation is on and the target has no runtime class |
| `hardened` | On | The target's runtime class, such as gVisor | Network isolation is on and the target has a runtime class |

> **Warning:** A sandbox on a Rack at level `none` has no network isolation. It still starts, and code in it can connect to your other pods, the Rack API, your VPC and, unless `pod_imds_block_enabled` is on, the instance metadata service. Use such a Rack only for code you trust. A runtime class such as gVisor does not change `none`, because gVisor does not isolate the network.

The level shows as a badge on the Rack's **Sandboxes** card in Rack Settings (**Standard isolation**, **Hardened isolation** or **No network isolation**), and as `isolation` in `list_targets()` and `GET /apis/v1/targets`. For a target at `none`, the card and the Console's **Sandboxes** page show the reason in red, for example:

```text
Network isolation is off on this rack. Sandboxes here can reach other pods, the rack API and your VPC. Set network_policy_enable=true on the rack to isolate them.
```

## What Every Sandbox Gets

These apply at every level, on every provider:

| Protection | Effect |
|------------|--------|
| No Kubernetes API token | The pod does not mount the default service account token, so code cannot call the cluster API. From Rack version 3.26.3, a sandbox run started with `convox run --use-service-volume` on a Service that declares a [`serviceAccountToken`](/configuration/volumes#service-account-token-volumes) volume mounts that token |
| `RuntimeDefault` seccomp profile | The container runtime's default syscall filter |
| `NET_RAW` dropped | No raw sockets, so no packet crafting or spoofing |
| CPU and memory limits | Equal to the sandbox's requested resources |
| Disk limit | The sandbox's disk is its ephemeral storage limit. A sandbox that exceeds it is evicted and moves to state `error` |

Privilege escalation stays allowed so that `sudo` works. The built-in images run as the user `convox` (uid 1000) with passwordless `sudo`, so code in a sandbox can become root inside its container. The protections above, network isolation and the runtime class still apply to it as root.

## Network Isolation

On an AWS Rack with `network_policy_enable=true`, the Rack adds two NetworkPolicies to the namespace of the `convox-sandboxes` App before the first sandbox pod starts:

| Policy | Effect on sandbox pods |
|--------|------------------------|
| `convox-sandbox-ingress` | No inbound connections from any pod, other sandboxes included |
| `convox-sandbox-egress` | Outbound DNS to the cluster DNS and the Rack's resolver, and the internet except `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` and `169.254.0.0/16` |

Names resolve, but connections to private addresses are blocked: other pods, cluster Services, the Rack API, internal load balancers, the VPC and the instance metadata service. Public endpoints, including your Apps' public load balancers, are internet addresses and stay reachable.

Commands, terminals and SSH reach a sandbox through the Rack's API rather than by connecting to its pod, so they work with inbound traffic blocked.

A sandbox can be limited further when it is created: no egress at all, DNS included, or DNS and up to 10 IPv4 CIDRs, or a list of domains through the Console's egress proxy. See [Sandbox Lifecycle](/sandboxes/lifecycle) and [Secrets and Domain Allow-Lists](/sandboxes/secrets). These limits need network isolation on the Rack. Elsewhere the create is refused:

```text
the target refused the sandbox: network egress limits need network_policy_enable on the rack
```

Access to the instance metadata service depends on two Rack parameters:

| `network_policy_enable` | `pod_imds_block_enabled` | Sandbox access to the instance metadata service |
|-------------------------|--------------------------|--------------------------------------------------|
| `true` | either | Blocked by the sandbox egress policies |
| `false` | `true` | Blocked by `convox-imds-block` |
| `false` | `false` | Not blocked |

See [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) for the exact policies and the metadata service settings for images you do not control.

## Reaching Standard Isolation

Turn on network policies on the AWS Rack:

```bash
$ convox rack params set network_policy_enable=true -r rackName
Updating parameters... OK
```

Once the Rack update finishes, the Rack's **Sandboxes** card shows **Standard isolation**.

Sandboxes at `standard` share the node's kernel with whatever else runs on the node. To keep them off the nodes your Apps use, add a node group or Karpenter pool with `"dedicated": true` and set **Node labels** on the Rack's **Sandboxes** card to `convox.io/label=<label>` for a node group or `convox.io/nodepool=<name>` for a Karpenter pool. Sandboxes then schedule only onto those nodes and tolerate their taint, and your Apps stay off them. See [additional_node_groups_config](/configuration/rack-parameters/aws/additional_node_groups_config) and [additional_karpenter_nodepools_config](/configuration/rack-parameters/aws/additional_karpenter_nodepools_config).

## Reaching Hardened Isolation

A runtime class gives sandboxes a boundary of their own below the container. gVisor runs each sandbox against its own user-space kernel, so code never talks to the node's kernel directly. The Rack installs gVisor on node groups and Karpenter pools that set `"gvisor": true`.

First turn on network isolation and add a gVisor node group, with a `3.26.2` CLI:

```bash
$ convox rack params set network_policy_enable=true additional_node_groups_config='[{"id":201,"type":"t3.large","min_size":1,"max_size":2,"label":"sandbox","dedicated":true,"gvisor":true}]' -r rackName
Updating parameters... OK
```

On a Karpenter Rack, add a pool instead:

```bash
$ convox rack params set network_policy_enable=true additional_karpenter_nodepools_config='[{"name":"sandbox","dedicated":true,"gvisor":true,"cpu_limit":64,"memory_limit_gb":256}]' -r rackName
Updating parameters... OK
```

Each parameter replaces the whole list, so include the Rack's existing entries. An older CLI drops `gvisor` from the entries it sends.

Once the Rack update finishes, open the Rack's **Sandboxes** card, set **Runtime class** to `gvisor` and click **Save**. The card then shows **Hardened isolation**.

The Rack allows `gvisor` on its own once a gVisor group or pool exists, and the `gvisor` RuntimeClass schedules sandboxes onto those nodes, so no node labels are needed. Saving checks that the Rack allows the class:

| Message | Cause |
|---------|-------|
| `the rack has no gVisor nodes: add a node group with "gvisor": true to additional_node_groups_config (or a Karpenter pool to additional_karpenter_nodepools_config)` | No group or pool sets `"gvisor": true`, or the only gVisor pool is on a Rack with Karpenter off |
| `the rack doesn't allow runtime class "kata": install it, then run convox rack params set sandbox_runtime_classes=kata` | A class other than `gvisor` that `sandbox_runtime_classes` does not list |
| `runtime classes need rack version 3.26.2 or later; this rack runs 3.26.1` | The Rack is older than 3.26.2 |

To use another runtime class, install its RuntimeClass and runtime in the cluster yourself, list it in [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes), and set it on the card. The Rack creates only the `gvisor` RuntimeClass.

Sandboxes created after the save run under the new runtime class. Running sandboxes keep their current runtime.

### gVisor Behavior

| Topic | Behavior |
|-------|----------|
| `/tmp` | Held in memory. Files written there count against the sandbox's memory limit, not its disk |
| Installation | Each node of a gVisor group or pool downloads a pinned gVisor release from `storage.googleapis.com` at boot, checks its SHA-512 checksum, and carries the label `convox.io/sandbox-runtime=gvisor` |
| A failed install | The node still joins the Rack. gVisor sandboxes do not start on it and never fall back to regular containers |
| Architecture | x86 and Arm instance types both work |
| Other pods | Pods without the runtime class can schedule onto a gVisor group or pool unless it sets `"dedicated": true` |
| Changing the flag | Turning `gvisor` on or off for an existing group or pool replaces its nodes |

See [gVisor for node groups](/configuration/rack-parameters/aws/additional_node_groups_config#gvisor-for-convox-sandboxes) and [gVisor for Karpenter pools](/configuration/rack-parameters/aws/additional_karpenter_nodepools_config#gvisor-for-convox-sandboxes) for the full rules.

## Sandboxes and Node Changes

A running sandbox stays on one node. On Racks with Karpenter, the Rack marks every sandbox pod with `karpenter.sh/do-not-disrupt: "true"`:

| Event | Effect on a running sandbox |
|-------|-----------------------------|
| Karpenter consolidation | The node is kept until its sandboxes end |
| Drift after a Rack update | The node is kept until its sandboxes end |
| Node expiry ([karpenter_node_expiry](/configuration/rack-parameters/aws/karpenter_node_expiry)) | The node takes no new pods and is removed once its sandboxes end |
| Spot interruption or node repair | The sandbox ends |
| Node replacement in an EKS node group, such as turning `gvisor` on or off | The sandboxes on the replaced nodes end |

A sandbox whose node goes away moves to state `error` with the reason `the sandbox pod disappeared`. Start it again to bring it back on another node.

A node stays up as long as one sandbox runs on it, warm pool sandboxes included. Stopped sandboxes hold no node.

> **Stop the sandboxes on a Karpenter pool before a Rack update that removes the pool or sets `karpenter_enabled=false`.** Karpenter does not remove a node while a sandbox runs on it, so those nodes and their sandboxes stay until the sandboxes end.

## Turning Network Isolation Off

Setting `network_policy_enable=false` removes the sandbox policies at once, and running sandboxes lose their network isolation. With CLI `3.26.2` or later, `convox rack params set` prints this warning on stderr and applies the change anyway:

```text
WARNING: network_policy_enable is off. Sandboxes on this rack run with no network isolation and can reach other pods, the rack API and the VPC.
```

[Network Isolation Warning](/configuration/rack-parameters/aws/sandbox_runtime_classes#network-isolation-warning) lists when it prints.

Turning it back on restores the policies for running sandboxes. A sandbox that was started with an egress limit then has no egress at all, DNS included, until it is started again. Stop sandboxes before turning the parameter off.

## Important Considerations

- On a Rack with `pod_security_standard=restricted` and `pod_security_mode=enforce`, sandbox pods are refused, because they allow privilege escalation. The create fails with 400 `rack_rejected` and `the target refused the sandbox: the rack enforces pod_security_standard=restricted on the app convox-sandboxes, which sandbox pods do not meet; lower pod_security_standard or set pod_security_mode to warn, then delete the app convox-sandboxes so it is created with the new setting`. See [pod_security_standard](/configuration/rack-parameters/aws/pod_security_standard).
- The egress policy blocks the fixed list of private ranges above, not the Rack's VPC CIDR. A VPC that uses a range outside that list stays reachable from sandboxes.
- On GCP, Azure, DigitalOcean, metal and local Racks, sandboxes get the protections in [What Every Sandbox Gets](#what-every-sandbox-gets) and report `none`. Runtime classes and egress limits are refused there.
- The level describes new sandboxes on the target. Check it with `list_targets()` before you send untrusted code to a Rack.

## See Also

- [Sandboxes](/sandboxes) for enabling a Rack as a target
- [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) for the sandbox network policies
- [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes) for runtime classes other than `gvisor`
- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) for metadata service access on Racks without network policies
- [Sandbox Lifecycle](/sandboxes/lifecycle) for egress limits on a single sandbox
