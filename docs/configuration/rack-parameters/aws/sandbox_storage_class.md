---
title: "sandbox_storage_class"
description: "The sandbox_storage_class AWS rack parameter names the StorageClass for Convox Sandbox volumes, and is unset by default, which uses the cluster default."
slug: sandbox_storage_class
url: /configuration/rack-parameters/aws/sandbox_storage_class
---

# sandbox_storage_class

## Description

The `sandbox_storage_class` parameter names the Kubernetes StorageClass for the persistent volumes of [Convox Sandboxes](/sandboxes) on the Rack, used when the sandbox's own request names no class.

| The sandbox request | StorageClass of a new volume |
|---------------------|------------------------------|
| names a class | that class |
| names none, and `sandbox_storage_class` is set | the class in this parameter |
| names none, and `sandbox_storage_class` is unset | the cluster's default StorageClass, `gp3` on AWS Racks |

The class must exist in the cluster. A volume on a class the cluster does not have stays unbound, and its sandbox does not start.

This parameter is available on AWS Racks and requires Rack version `3.26.2` or later.

## Sandbox Volumes

| Property | Value |
|----------|-------|
| Volumes per sandbox | at most one |
| Access mode | `ReadWriteOnce` |
| Size | up to `100Gi` |
| Lifetime | kept when the sandbox stops, and mounted again when it starts |

The class applies when a volume is created. Changing the parameter does not move existing volumes: a sandbox's volume keeps the class it was created with. An EBS volume, such as one on `gp3`, stays in the Availability Zone it was created in, so its sandbox runs in that zone afterwards.

## Default Value

The default is unset, which uses the cluster's default StorageClass. On an AWS Rack that is `gp3`, which the Rack creates. `convox rack params` lists stored values only, so the parameter does not appear in that output until you set it.

## Use Cases

- **Different volume settings:** Point sandbox volumes at a StorageClass you manage, with its own EBS volume type, encryption key, or reclaim policy, without changing the cluster default that App volumes use.

## Setting the Parameter

```bash
$ convox rack params set sandbox_storage_class=gp2 -r rackName
Updating parameters... OK
```

### Clearing the Parameter

```bash
$ convox rack params set sandbox_storage_class= -r rackName
Updating parameters... OK
```

Clearing returns new sandbox volumes to the cluster's default StorageClass.

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

## Network Isolation Warning

A volume setting does not isolate a sandbox's network. That comes from [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes). With CLI `3.26.2` or later, `convox rack params set` prints this warning on stderr and applies the change anyway:

```text
WARNING: network_policy_enable is off. Sandboxes on this rack run with no network isolation and can reach other pods, the rack API and the VPC.
```

It prints when all three hold:

| Condition | Detail |
|-----------|--------|
| The command sets one of these | `network_policy_enable`, `sandbox_runtime_classes`, `sandbox_storage_class`, `additional_node_groups_config`, `additional_karpenter_nodepools_config` |
| After the command, the Rack has a sandbox setting | `sandbox_runtime_classes` or `sandbox_storage_class` set, or a node group or Karpenter pool with `"gvisor": true` |
| After the command, `network_policy_enable` is not `true` | the value in the command, else the stored value |

## Additional Information

- **Validation:** one StorageClass name, using lowercase letters, digits, `-` and `.`, starting and ending with a letter or digit (`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`). The CLI rejects any other value:
  ```text
  ERROR: invalid sandbox_storage_class 'GP3': use the name of a StorageClass
  ```
- **CLI version:** setting the parameter needs CLI `3.26.2` or later. An older CLI rejects the name as an unknown parameter, so run [`sudo convox update`](/reference/cli/update) first.
- **Downgrading below 3.26.2:** the parameter is dropped (the update prints `NOTICE: removing parameters not supported by version <version>: sandbox_storage_class`), the `gvisor` RuntimeClass is removed, and gVisor node groups and pools become ordinary ones, with their nodes replaced. Stop running sandboxes before downgrading. See [Pre-Apply Reconciliation](/management/cli-rack-management#pre-apply-reconciliation).
- AWS only. On other providers, a sandbox volume uses the class its request names, else the cluster's default StorageClass.

## See Also

- [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes) for the runtime classes sandboxes may use
- [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) for sandbox network isolation
- [Volumes](/configuration/volumes) for App volumes
- [Convox Sandboxes](/sandboxes)
