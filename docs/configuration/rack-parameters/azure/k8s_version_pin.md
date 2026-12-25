---
title: "k8s_version_pin"
description: "The k8s_version_pin Azure rack parameter moves the AKS control plane and every node pool to the Kubernetes patch version you name. Unset by default."
slug: k8s_version_pin
url: /configuration/rack-parameters/azure/k8s_version_pin
---

# k8s_version_pin

## Description

The `k8s_version_pin` parameter moves an Azure Rack to a Kubernetes patch version you choose, such as `1.36.6`. The control plane moves first, then the default node pool, then the additional and build node pools. Moving to a newer patch replaces the nodes of every pool.

From Rack version `3.26.3`, an Azure Rack stays on the Kubernetes patch it runs. A Rack update or a parameter change no longer moves it to the newest patch AKS offers:

| Event | Before `3.26.3` | From `3.26.3` |
|-------|-----------------|---------------|
| `convox rack update` or `convox rack params set` while AKS offers a newer patch of the Rack's Kubernetes minor version | The control plane is upgraded and the nodes of every pool are replaced | The Rack stays on its patch |
| A new Rack | The newest patch of the minor version | The same |
| An update to a Rack version with a newer Kubernetes minor version | The newest patch of that minor version | The same |
| A new or replaced node pool | The newest patch | The patch the control plane runs |

So from `3.26.3` a Rack gets a newer Kubernetes patch in two ways: with the next Kubernetes minor version, which comes with a Rack minor version, or with `k8s_version_pin`.

## Default Value

The parameter is unset by default. An unset pin moves nothing: the Rack keeps the patch it runs.

## Accepted Values

A full Kubernetes version in the form `major.minor.patch`, such as `1.36.6`, of the Kubernetes minor version the Rack runs, and not below the patch it runs. An empty value clears the pin.

To list the versions AKS offers in the Rack's region:

```bash
$ az aks get-versions --location <region> --output table
```

To see the version the Rack runs, read the `Server Version` line of `kubectl version` with the Rack's kubeconfig. See [Direct Kubernetes Access](/management/direct-k8s-access).

`convox rack params set` checks the value before it starts the update:

| Value | Refused with |
|-------|--------------|
| Not a full version, such as `1.36` or `v1.36.6` | `param 'k8s_version_pin' must be a full Kubernetes version, such as 1.36.6` |
| Any value, on a Rack below `3.26.3` | `param 'k8s_version_pin' requires rack version 3.26.3 or later, this rack runs 3.26.2` |
| Another minor version than the Rack runs | `param 'k8s_version_pin' must be a 1.36 version, this rack runs Kubernetes 1.36.4` |
| Below the patch the Rack runs | `param 'k8s_version_pin' cannot be below 1.36.4, the version this rack runs: AKS does not downgrade a cluster` |

`--force` skips every check except the first. When the CLI cannot read the Kubernetes version the Rack runs, it prints this line and applies the change:

```text
WARNING: could not read the versions this rack runs, k8s_version_pin was not checked against them
```

The CLI does not compare the value with the versions AKS offers. A version AKS does not have in the region passes the check and fails in the update.

## Use Cases

- **Take a Kubernetes patch at a time you choose**: move the control plane and every node pool to a patch with one parameter.
- **Keep parameter changes free of node replacements**: leave the pin unset, and a Rack update or parameter change leaves the Kubernetes patch alone.

## Setting the Parameter

Move the Rack to a patch:

```bash
$ convox rack params set k8s_version_pin=1.36.6 -r rackName
Updating parameters... OK
```

Clear the pin:

```bash
$ convox rack params set k8s_version_pin= -r rackName
Updating parameters... OK
```

| Action | Result |
|--------|--------|
| Set to a newer patch | The control plane, then the default node pool, then the additional and build node pools move to it. Their nodes are replaced |
| Set to the patch the Rack runs | Nothing moves |
| Clear the pin | Nothing moves. The Rack stays on its patch |
| Update to a Rack version with a newer Kubernetes minor version | The pin no longer applies, and the Rack gets the newest patch of the new minor version. Clear the pin or set a new one |

An upgrade of a large cluster can take longer than the default update timeout. See [terraform_update_timeout](/configuration/rack-parameters/azure/terraform_update_timeout).

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

The parameter is listed only once it is set. `convox rack params -g versions -r rackName` shows it with the other version parameters.

## Additional Information

- **The pin does not choose the Kubernetes minor version.** The Rack version does. A pin of another minor version than the Rack's has no effect.
- **The pin cannot take a Rack back to an older patch.** AKS does not downgrade a cluster.
- **Node OS image upgrades are separate.** AKS keeps replacing nodes for new node OS images whatever the pin is. [node_os_maintenance_window](/configuration/rack-parameters/azure/node_os_maintenance_window) sets when those upgrades start.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first.
- **Downgrade:** clear the pin before downgrading below `3.26.3`. A Rack below `3.26.3` moves to the newest patch of its Kubernetes minor version on the downgrade and on every later update, and replaces its nodes when AKS has a newer one. A Rack managed through the Console keeps a stored pin and sends it again on the update back to `3.26.3`, where AKS refuses a pin below the patch the cluster then runs.
- **Providers:** Azure only.

| Problem | Cause | Fix |
|---------|-------|-----|
| Every Rack update fails with `Downgrading Kubernetes version ... is not allowed` | The cluster was upgraded outside Convox, or by a Rack version below `3.26.3`, to a patch above the pin | Raise the pin to the version the cluster runs, or clear it |
| An update fails with `NodePoolMcVersionIncompatible` | A node pool was asked for a Kubernetes version above the control plane's | Set the pin to the version the control plane runs. If `convox rack` still shows a version below `3.26.3`, run `convox rack update 3.26.2` and then update to `3.26.3` |

## See Also

- [node_os_maintenance_window](/configuration/rack-parameters/azure/node_os_maintenance_window) for when AKS starts node OS image upgrades
- [additional_node_groups_config](/configuration/rack-parameters/azure/additional_node_groups_config#kubernetes-version) and [additional_build_groups_config](/configuration/rack-parameters/azure/additional_build_groups_config#kubernetes-version) for the Kubernetes version of additional and build node pools
- [terraform_update_timeout](/configuration/rack-parameters/azure/terraform_update_timeout) for how long an update waits for the cluster and its node pools
- [CLI Rack Management](/management/cli-rack-management) for updating a Rack
