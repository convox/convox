---
title: "karpenter_build_cpu_limit"
description: "The karpenter_build_cpu_limit AWS rack parameter sets the maximum total vCPUs Karpenter can provision across all build nodes, defaulting to 32."
slug: karpenter_build_cpu_limit
url: /configuration/rack-parameters/aws/karpenter_build_cpu_limit
---

# karpenter_build_cpu_limit

## Description

The `karpenter_build_cpu_limit` parameter sets the maximum total vCPUs that [Karpenter](/configuration/scaling/karpenter) can provision across all build nodes.

## Default Value

The default value is `32`.

## Setting the Parameter

```bash
$ convox rack params set karpenter_build_cpu_limit=64 -r rackName
Updating parameters... OK
```

## Additional Information

- **Validation:** Must be a positive integer.
- With [`karpenter_build_native_arch_enabled=true`](/configuration/rack-parameters/aws/karpenter_build_native_arch_enabled), a Build that targets both architectures runs on two build nodes at once, and this limit covers both. A limit that fits only one build node makes every two-architecture Build wait 5 minutes and then build the second architecture under emulation.
- The build NodePool is only created when [`build_node_enabled=true`](/configuration/rack-parameters/aws/build_node_enabled).

## See Also

- [Karpenter](/configuration/scaling/karpenter) for the full Karpenter configuration reference
- [karpenter_cpu_limit](/configuration/rack-parameters/aws/karpenter_cpu_limit)
- [karpenter_build_memory_limit_gb](/configuration/rack-parameters/aws/karpenter_build_memory_limit_gb)
