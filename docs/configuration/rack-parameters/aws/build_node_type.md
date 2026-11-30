---
title: "build_node_type"
description: "The build_node_type AWS rack parameter sets the instance type for the build node, defaulting to the same value as the node_type parameter."
slug: build_node_type
url: /configuration/rack-parameters/aws/build_node_type
---

# build_node_type

## Description
The `build_node_type` parameter specifies the instance type for the build node. By default, it uses the same value as the `node_type` parameter unless explicitly set otherwise. It takes effect only when [`build_node_enabled=true`](/configuration/rack-parameters/aws/build_node_enabled); without it the Rack has no build node group, and Builds run on workload nodes.

## Default Value
The default value for `build_node_type` is the same as the [node_type](/configuration/rack-parameters/aws/node_type) parameter.

## Use Cases
- **Custom Build Configuration**: Allows you to specify a different instance type for build nodes, optimizing them for build tasks which might have different requirements compared to runtime nodes.
- **Performance Optimization**: You can choose an instance type with higher compute or memory resources to speed up build processes.

## Setting Parameters
To set the `build_node_type` parameter, use the following command:
```bash
$ convox rack params set build_node_type=c5.large -r rackName
Updating parameters... OK
```
This command sets the build node type to `c5.large`.

## Single Instance Type

`build_node_type` takes one instance type. A comma separated list is rejected by the parameter pattern and by `convox rack params set`:

```bash
$ convox rack params set build_node_type=m5.large,m5a.large -r rackName
ERROR: build_node_type takes a single instance type; use node_type for a list
```

Leaving `build_node_type` unset gives the build node group the whole [`node_type`](/configuration/rack-parameters/aws/node_type) value, list included, so the build node group falls back through the same instance types as the primary node groups. Set `build_node_type` and the build node group runs that one type whatever `node_type` holds.

## Architecture Compatibility

On a single-architecture Rack without [Karpenter](/configuration/scaling/karpenter), the `build_node_type` must use the same CPU architecture as the [node_type](/configuration/rack-parameters/aws/node_type) parameter. If your Rack uses x86 instances (e.g. `t3`, `c5`, `m5`), the build node must also be x86. If your Rack uses ARM/Graviton instances (e.g. `t4g`, `c6g`, `m6g`), the build node must also be ARM.

Mixing architectures (for example, `node_type=t3.small` with `build_node_type=t4g.large` and `build_node_enabled=true`) does not fail the Build. The Build succeeds and produces an image for the wrong CPU architecture, and the resulting Processes crash with an exec format error.

When `build_node_type` is not set, it defaults to the value of `node_type`, which avoids this issue.

On Racks with [Karpenter](/configuration/scaling/karpenter) enabled, workload nodes follow [`karpenter_arch`](/configuration/rack-parameters/aws/karpenter_arch) rather than `node_type`. When `karpenter_arch` is a single value, match `build_node_type` to it so Builds run natively. From Rack version `3.25.9` a build node of the other architecture still produces images for `karpenter_arch`, built under emulation, which is slower. Before `3.25.9`, `karpenter_arch=arm64` with an amd64 build node produced images the workload pool could not run. When `karpenter_arch=amd64,arm64`, Builds produce a multi-architecture image index, so `build_node_type` can be either architecture and no pairing is required. With the default `build_node_enabled=false` there is no build pool, Builds run on workload nodes, and `build_node_type` has no effect. See [Architecture Selection and Mixed-Architecture Racks](/configuration/scaling/karpenter#architecture-selection-and-mixed-architecture-racks).

From Rack version `3.26.1`, [`karpenter_build_native_arch_enabled=true`](/configuration/rack-parameters/aws/karpenter_build_native_arch_enabled) adds the architectures of the Rack's Karpenter pools to the build pool. A Build that targets one architecture then runs on a build node of that architecture. A Build that targets both runs its build pod on a build node of the `build_node_type` architecture and builds the other architecture on a second build node. Development Builds on a Rack that targets both architectures run on the `build_node_type` architecture.

## Additional Information
Selecting the appropriate `build_node_type` can significantly impact the performance and cost of your build processes. Consider the resource requirements of your builds when choosing an instance type.
