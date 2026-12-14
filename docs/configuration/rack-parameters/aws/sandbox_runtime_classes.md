---
title: "sandbox_runtime_classes"
description: "The sandbox_runtime_classes AWS rack parameter lists the RuntimeClasses Convox Sandboxes may run under besides gvisor, and is unset by default."
slug: sandbox_runtime_classes
url: /configuration/rack-parameters/aws/sandbox_runtime_classes
---

# sandbox_runtime_classes

## Description

The `sandbox_runtime_classes` parameter lists the Kubernetes RuntimeClasses that [Convox Sandboxes](/sandboxes) on the Rack may run under, besides `gvisor`. A sandbox that asks for a class the Rack does not allow is refused:

```text
runtime class "kata" is not enabled on this rack
```

A node group or Karpenter pool with `"gvisor": true` allows `gvisor` on its own, so `gvisor` does not need to be listed here, and listing it installs nothing. The Rack merges the two lists. See [gVisor for Convox Sandboxes](/configuration/rack-parameters/aws/additional_node_groups_config#gvisor-for-convox-sandboxes).

The parameter is for runtime classes you install in the cluster yourself. The Rack creates no RuntimeClass for them: each class named here must already exist in the cluster, and a sandbox that asks for a class the cluster does not have fails to start.

This parameter is available on AWS Racks and requires Rack version `3.26.2` or later.

## Default Value

The default is unset: sandboxes may use `gvisor` when a gVisor node group or pool exists, and no other runtime class. `convox rack params` lists stored values only, so the parameter does not appear in that output until you set it.

## Use Cases

- **Another sandbox runtime:** Allow a runtime such as Kata Containers that you have installed on your nodes, with its own RuntimeClass.

## Setting the Parameter

```bash
$ convox rack params set sandbox_runtime_classes=kata -r rackName
Updating parameters... OK
```

List several classes separated by commas, with no spaces:

```bash
$ convox rack params set sandbox_runtime_classes=kata,kata-fc -r rackName
Updating parameters... OK
```

The Rack update restarts the Rack API with the new list. Then choose the class in the **Runtime class** field of the **Sandboxes** card on the Rack's **Settings** page in Convox Console.

### Clearing the Parameter

```bash
$ convox rack params set sandbox_runtime_classes= -r rackName
Updating parameters... OK
```

Clearing leaves `gvisor` as the only class sandboxes may use, and only while a gVisor node group or pool exists.

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

## Network Isolation Warning

A runtime class does not isolate a sandbox's network. That comes from [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes). With CLI `3.26.2` or later, `convox rack params set` prints this warning on stderr and applies the change anyway:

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

- **Validation:** RuntimeClass names separated by commas, with no spaces. Each name uses lowercase letters, digits, `-` and `.`, and starts and ends with a letter or digit (`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?(,[a-z0-9]([-a-z0-9.]*[a-z0-9])?)*$`). The CLI rejects any other value:
  ```text
  ERROR: invalid sandbox_runtime_classes 'Kata': use RuntimeClass names separated by commas, such as kata,gvisor
  ```
- **CLI version:** setting the parameter needs CLI `3.26.2` or later. An older CLI rejects the name as an unknown parameter, so run [`sudo convox update`](/reference/cli/update) first.
- **Downgrading below 3.26.2:** the parameter is dropped (the update prints `NOTICE: removing parameters not supported by version <version>: sandbox_runtime_classes`), the `gvisor` RuntimeClass is removed, and gVisor node groups and pools become ordinary ones, with their nodes replaced. Stop running sandboxes before downgrading. See [Pre-Apply Reconciliation](/management/cli-rack-management#pre-apply-reconciliation).
- AWS only. On other providers sandboxes cannot ask for a runtime class.

## See Also

- [sandbox_storage_class](/configuration/rack-parameters/aws/sandbox_storage_class) for the StorageClass of sandbox volumes
- [additional_node_groups_config](/configuration/rack-parameters/aws/additional_node_groups_config#gvisor-for-convox-sandboxes) and [additional_karpenter_nodepools_config](/configuration/rack-parameters/aws/additional_karpenter_nodepools_config#gvisor-for-convox-sandboxes) for gVisor node groups and pools
- [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes) for sandbox network isolation
- [Convox Sandboxes](/sandboxes)
