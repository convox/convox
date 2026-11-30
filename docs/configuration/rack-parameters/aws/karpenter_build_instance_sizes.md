---
title: "karpenter_build_instance_sizes"
description: "The karpenter_build_instance_sizes AWS rack parameter sets which EC2 instance sizes Karpenter uses for build nodes. Empty allows any size."
slug: karpenter_build_instance_sizes
url: /configuration/rack-parameters/aws/karpenter_build_instance_sizes
---

# karpenter_build_instance_sizes

## Description

The `karpenter_build_instance_sizes` parameter specifies which EC2 instance sizes [Karpenter](/configuration/scaling/karpenter) can use when provisioning build nodes.

## Default Value

The default value is empty, which lets Karpenter use any instance size for build nodes. The build NodePool does not inherit [`karpenter_instance_sizes`](/configuration/rack-parameters/aws/karpenter_instance_sizes).

## Setting the Parameter

```bash
$ convox rack params set karpenter_build_instance_sizes=xlarge,2xlarge -r rackName
Updating parameters... OK
```

## Additional Information

- **Validation:** Comma-separated lowercase alphanumeric values.
- The build NodePool is only created when [`build_node_enabled=true`](/configuration/rack-parameters/aws/build_node_enabled).

## See Also

- [Karpenter](/configuration/scaling/karpenter) for the full Karpenter configuration reference
- [karpenter_instance_sizes](/configuration/rack-parameters/aws/karpenter_instance_sizes)
- [karpenter_build_instance_families](/configuration/rack-parameters/aws/karpenter_build_instance_families)
