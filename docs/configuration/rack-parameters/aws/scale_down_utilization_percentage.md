---
title: "scale_down_utilization_percentage"
description: "The scale_down_utilization_percentage AWS rack parameter sets the Cluster Autoscaler scale-down utilization threshold, defaulting to 50."
slug: scale_down_utilization_percentage
url: /configuration/rack-parameters/aws/scale_down_utilization_percentage
---

# scale_down_utilization_percentage

## Description
The `scale_down_utilization_percentage` parameter sets the Cluster Autoscaler's scale-down utilization threshold, as a whole percentage. The autoscaler considers removing a node only when the node's utilization is at or below this percentage and its pods can be scheduled elsewhere. Utilization is the higher of two ratios: the CPU and the memory requested by the pods on the node, DaemonSet pods included, over the node's allocatable capacity.

It is passed to Cluster Autoscaler as `--scale-down-utilization-threshold` (for example, `65` becomes `0.65`).

## Default Value
The default value for `scale_down_utilization_percentage` is `50`, the Cluster Autoscaler default. At `50` the flag is not passed, so the autoscaler Deployment is unchanged.

## Use Cases
- **Tighter packing**: the scheduler spreads pods across nodes, so after pod requests are cut, many nodes can sit between 50% and 65% requested. None of them is drained at the default, even when the pods would fit on fewer nodes. Raising the value to `60` or `65` lets the autoscaler remove them.
- **Stability**: lowering the value makes scale-down rarer, which reduces pod moves on Racks with long-running or slow-starting workloads.

## Setting the Parameter
```bash
$ convox rack params set scale_down_utilization_percentage=65 -r rackName
Updating parameters... OK
```

The value must be an integer from 1 to 100. The CLI refuses anything else:

```text
ERROR: scale_down_utilization_percentage: must be an integer between 1 and 100 (got "101")
```

The parameter is not clearable. To return to the Cluster Autoscaler default, set it to `50`:
```bash
$ convox rack params set scale_down_utilization_percentage=50 -r rackName
Updating parameters... OK
```

Changing this parameter restarts the Cluster Autoscaler pod. It does not replace nodes.

## Viewing Current Configuration
```bash
$ convox rack params -r rackName
```

## Nodes the Threshold Applies To

| Nodes | Threshold applies |
|-------|-------------------|
| EKS node groups on a Rack with [`karpenter_enabled`](/configuration/rack-parameters/aws/karpenter_enabled) set to `false` | Yes |
| The EKS build node group and additional node groups on a Rack with `karpenter_enabled` set to `true` | Yes |
| System node groups on a Rack with `karpenter_enabled` set to `true` | No. The autoscaler never removes a system node there |
| [Karpenter](/configuration/scaling/karpenter) NodePools | No. Karpenter's consolidation settings decide |
| GPU nodes, with `nvidia.com/gpu` allocatable | No. The autoscaler judges them on GPU requests against its own GPU threshold, which stays at 50% |
| A node group whose Auto Scaling group carries the `k8s.io/cluster-autoscaler/node-template/autoscaling-options/scaledownutilizationthreshold` tag | No. The tag's value applies to that group |

Set the tag, as a ratio such as `0.65`, through a group's `tags` in [`additional_node_groups_config`](/configuration/rack-parameters/aws/additional_node_groups_config); editing a group's `tags` rolls that group's nodes. The Rack-wide [`tags`](/configuration/rack-parameters/aws/tags) parameter sets it on the system and build node groups only. This parameter sets the threshold for every group without the tag.

## Additional Information
This parameter is available on AWS Racks only and requires Rack version `3.26.2` or later. Setting it also requires a `convox` CLI at `3.26.2` or newer; an older CLI rejects it with `unknown parameter 'scale_down_utilization_percentage' for aws provider`, so run [`sudo convox update`](/reference/cli/update) first.

- A higher value moves pods more often: each scale-down evicts the pods on the removed node. Pod Disruption Budgets still apply; see [pdb_default_min_available_percentage](/configuration/rack-parameters/aws/pdb_default_min_available_percentage).
- **Downgrade:** updating the Rack to a version before `3.26.2` removes the parameter with `NOTICE: removing parameters not supported by version <version>: scale_down_utilization_percentage`, and the autoscaler returns to its default threshold.
- **Parameter group:** listed under the `scaling` group (`convox rack params -g scaling -r rackName`).

## See Also
- [Troubleshooting Cluster Scale-Down](/configuration/scaling/autoscaling#troubleshooting-cluster-scale-down) for other reasons the autoscaler keeps a node
- [Cluster Autoscaler Coexistence](/configuration/scaling/karpenter#cluster-autoscaler-coexistence) for the node groups the autoscaler manages on a Karpenter Rack
- [node_max_unavailable_percentage](/configuration/rack-parameters/aws/node_max_unavailable_percentage) for node group update pacing
- [pdb_default_min_available_percentage](/configuration/rack-parameters/aws/pdb_default_min_available_percentage) for pod-level disruption budgets
