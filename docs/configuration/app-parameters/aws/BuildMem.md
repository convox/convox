---
title: "BuildMem"
description: "The BuildMem app parameter sets the memory request for build pods in megabytes, controlling build memory and preventing out-of-memory failures."
slug: buildmem
url: /configuration/app-parameters/aws/BuildMem
---

# BuildMem

## What BuildMem Controls
The `BuildMem` app parameter allows you to specify the memory request for build pods in megabytes. This parameter enables you to control the amount of memory resources allocated to build processes, helping you optimize build performance and prevent out-of-memory errors during complex builds.

When used in conjunction with [`BuildCpu`](/configuration/app-parameters/aws/BuildCpu) and [`BuildLabels`](/configuration/app-parameters/aws/BuildLabels), this parameter provides comprehensive control over build resource allocation and placement.

## Default Value
By default, build pods use the standard memory allocation defined at the rack level.

## Use Cases
- **Memory-Intensive Builds**: Allocate more memory for builds involving large dependencies, asset compilation, or memory-intensive operations.
- **Out-of-Memory Prevention**: Prevent build failures caused by insufficient memory allocation.
- **Resource Management**: Ensure build processes have adequate memory resources without overprovisioning.
- **Docker Build Optimization**: Provide sufficient memory for Docker layer caching and image building operations.

## Setting the Parameter
To set the memory request for build pods:

```bash
$ convox apps params set BuildMem=2048 -a <app>
Updating parameters... OK
```

This configuration allocates 2048MB (2GB) of memory to build pods for the specified application.

## Viewing Current Configuration
To view the current BuildMem setting:

```bash
$ convox apps params -a <app>
BuildMem     2048
```

## Related Parameters

### BuildCpu
Sets the CPU request for build pods:

```bash
$ convox apps params set BuildCpu=500 -a <app>
Updating parameters... OK
```

### BuildLabels
Directs build pods to specific node groups:

```bash
$ convox apps params set BuildLabels=convox.io/label=app-build -a <app>
Updating parameters... OK
```

## Sizing Guidance
- The `BuildMem` value is specified in megabytes (MB).
- Common values include:

| Value | Size | When to use |
|-------|------|-------------|
| `512` | | Suitable for simple builds |
| `1024` | 1GB | Balanced for most builds |
| `2048` | 2GB | Good for builds with moderate dependencies |
| `4096` | 4GB | Recommended for memory-intensive builds |
| `8192` | 8GB | For very large or complex builds |

- Setting an appropriate memory allocation is critical for successful builds:
  - Too low: Builds may fail with out-of-memory errors
  - Too high: May waste resources or prevent builds from being scheduled if nodes don't have sufficient capacity
- On a Rack, `BuildMem` sets a memory request, not a limit. The build pod is scheduled onto a node with at least that much memory unreserved, and the Build can use more than the request when the node has it free.
- A Build that uses more memory than its node has can be killed, or can make the node stop responding, which fails the Build with one of the reasons listed under [builds info](/reference/cli/builds#builds-info). Raising `BuildMem` places the build pod on a node with more room.
- Common symptoms of insufficient build memory include:
  - Build failures during dependency installation
  - Node.js or Yarn reporting heap out-of-memory errors
  - Compilation or asset processing failures
  - Docker build errors during large image creation
- For optimal build performance, consider setting both `BuildMem` and `BuildCpu` appropriately based on your application's build requirements.
- When using custom build node groups with [`additional_build_groups_config`](/configuration/rack-parameters/aws/additional_build_groups_config), ensure the node groups have sufficient memory capacity to accommodate your `BuildMem` settings.
