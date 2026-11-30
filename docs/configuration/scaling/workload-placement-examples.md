---
title: "Workload Placement Examples"
description: "Copy-ready Convox workload placement configurations for node groups, node selectors, and dedicated pools to optimize cost and isolate workloads."
slug: workload-placement-examples
url: /configuration/scaling/workload-placement-examples
---

# Workload Placement Examples

These worked examples give you copy-ready configurations once you know what you want. For the concepts, configuration components, and field options, see [Workload Placement](/configuration/scaling/workload-placement).

## Implementation Examples

### Optimizing for Cost and Performance

This example creates a cost-optimized infrastructure with dedicated node pools for different workload types.

1. **Rack Configuration**:
   ```bash
   $ convox rack params set additional_node_groups_config=/path/to/node-groups.json additional_build_groups_config=/path/to/build-groups.json -r production
   ```

   Set both parameters in one command. A second `convox rack params set` issued while the first update is still applying is rejected.

   Node groups config (AWS):
   ```json
   [
     {
       "id": 101,
       "type": "t3.medium",
       "capacity_type": "ON_DEMAND",
       "min_size": 1,
       "max_size": 5,
       "label": "critical-services",
       "tags": "department=frontend,environment=production,cost-center=web"
     },
     {
       "id": 102,
       "type": "c5.large",
       "capacity_type": "SPOT",
       "min_size": 0,
       "max_size": 10,
       "label": "batch-workers",
       "tags": "department=data,environment=production,cost-center=analytics"
     }
   ]
   ```

   Node groups config (Azure):
   ```json
   [
     {
       "id": 101,
       "type": "Standard_D4s_v3",
       "capacity_type": "ON_DEMAND",
       "min_size": 1,
       "max_size": 5,
       "label": "critical-services",
       "tags": "department=frontend,environment=production,cost-center=web"
     },
     {
       "id": 102,
       "type": "Standard_E4s_v3",
       "capacity_type": "SPOT",
       "min_size": 0,
       "max_size": 10,
       "label": "batch-workers",
       "tags": "department=data,environment=production,cost-center=analytics"
     }
   ]
   ```

   On Azure, the `batch-workers` Spot pool runs the pinned `worker` Service on Rack version 3.26.1 or later. Earlier Racks leave the Service's Pods Pending on the Spot taint.

   Build groups config (AWS):
   ```json
   [
     {
       "type": "c5.xlarge",
       "capacity_type": "SPOT",
       "min_size": 0,
       "max_size": 5,
       "label": "app-build"
     }
   ]
   ```

   Build groups config (Azure):
   ```json
   [
     {
       "type": "Standard_D8s_v3",
       "capacity_type": "SPOT",
       "min_size": 0,
       "max_size": 5,
       "label": "app-build"
     }
   ]
   ```

   On Azure, Builds reach the `app-build` Spot pool through `BuildLabels` on Rack version 3.26.1 or later.

2. **Application Configuration**:
   ```bash
   $ convox apps params set BuildLabels=convox.io/label=app-build -a myapp
   $ convox apps params set BuildCpu=1000 BuildMem=4096 -a myapp
   ```

3. **Service Configuration** (in `convox.yml`):
   ```yaml
   services:
     web:
       build: .
       port: 3000
       nodeSelectorLabels:
         convox.io/label: critical-services
     worker:
       build: ./worker
       nodeSelectorLabels:
         convox.io/label: batch-workers
   ```

This configuration creates:
- On-demand nodes for critical services like web frontends
- Spot instance nodes for batch processing workloads
- Separate spot instance nodes optimized for build processes
- Provider tags for accurate cost attribution across teams and environments

### Isolating High-Priority Workloads

To create dedicated node groups that exclusively run specific services:

1. **Create a JSON file for your node group configuration**:

   AWS:
   ```json
   [
     {
       "id": 103,
       "type": "m5.large",
       "capacity_type": "ON_DEMAND",
       "min_size": 2,
       "max_size": 5,
       "label": "database-workers",
       "dedicated": true,
       "tags": "environment=production,team=datastore,criticality=high"
     }
   ]
   ```

   Azure:
   ```json
   [
     {
       "id": 103,
       "type": "Standard_E4s_v3",
       "capacity_type": "ON_DEMAND",
       "min_size": 2,
       "max_size": 5,
       "label": "database-workers",
       "dedicated": true,
       "tags": "environment=production,team=datastore,criticality=high"
     }
   ]
   ```

2. **Apply the configuration**:
   ```bash
   $ convox rack params set additional_node_groups_config=/path/to/dedicated-nodes.json -r production
   ```

3. **Service Configuration** (in `convox.yml`):
   ```yaml
   services:
     db-processor:
       build: ./processor
       nodeSelectorLabels:
         convox.io/label: database-workers
   ```

With `dedicated:true`, only services that explicitly select the node group will run on it, ensuring isolation for sensitive workloads.

### Mixed ARM/x86 Architecture on AWS

This example sets up an x86 primary rack with ARM worker nodes and ARM build nodes, allowing cost-optimized Graviton instances for selected apps while keeping x86 available for compatibility-sensitive workloads.

> The `BuildArch` app parameter takes effect on AWS Racks running 3.25.3 or later. On earlier Racks the CLI accepted the value and the Rack discarded it, so step 2 below had no effect and `convox apps params` never listed it.

1. **Add ARM worker nodes, ARM build nodes, and dedicated build nodes in one call.**

   ARM worker nodes, dedicated so only targeted apps land on them, in `arm-nodes.json`:

   ```json
   [
     {
       "id": 104,
       "type": "t4g.medium",
       "capacity_type": "ON_DEMAND",
       "min_size": 1,
       "max_size": 5,
       "label": "arm-workers",
       "dedicated": true,
       "tags": "architecture=arm64,environment=production"
     }
   ]
   ```

   ARM build nodes, so ARM apps build natively without emulation, in `arm-build-nodes.json`:

   ```json
   [
     {
       "id": 201,
       "type": "t4g.medium",
       "capacity_type": "ON_DEMAND",
       "min_size": 1,
       "max_size": 2
     }
   ]
   ```

   ```bash
   $ convox rack params set additional_node_groups_config=/path/to/arm-nodes.json additional_build_groups_config=/path/to/arm-build-nodes.json build_node_enabled=true -r production
   ```

   Batch the parameters into one command. A Rack update holds a Terraform state lock, so a second `convox rack params set` issued before the first finishes is rejected. Wait for `convox rack params` to return the parameter list before moving on.

   The `kubernetes.io/arch` node affinity that `BuildArch` applies is only added when [`build_node_enabled`](/configuration/rack-parameters/aws/build_node_enabled) is `true`. The default is `false`, which leaves the build Pod free to schedule on any node.

2. **Configure each ARM app** to build on the correct architecture:

   ```bash
   $ convox apps params set BuildArch=arm64 -a myapp
   ```

3. **Target the app to ARM workers** in `convox.yml`:

   ```yaml
   services:
     web:
       build: .
       port: 3000
       nodeSelectorLabels:
         convox.io/label: arm-workers
   ```

4. **Deploy**:

   ```bash
   $ convox deploy -a myapp
   ```

With `build_node_enabled=true`, the build runs on an ARM build node (via `BuildArch=arm64`), producing a native ARM image. Without dedicated build nodes the build Pod is unconstrained, but `BuildArch` still pins the produced image to arm64, so a Build that lands on an x86 node is emulated rather than native. The resulting Pods run on the dedicated ARM worker nodes (via `nodeSelectorLabels`).

An App without `BuildArch` gets no architecture constraint on its build Pod, so its Build can land on an ARM build node and produce an arm64-only image that fails on x86 nodes. Once the Rack has build nodes of both architectures, set `BuildArch` on every App.

**Reverse direction** works the same way: if your primary rack uses ARM (e.g., `node_type=t4g.medium`), add x86 additional groups and set `BuildArch=amd64` on apps that need Intel/AMD compatibility.

**Key considerations:**
- This walkthrough covers managed node groups. On a Karpenter Rack with `karpenter_arch=amd64,arm64`, builds produce a multi-architecture image index and no per-App pinning is needed. See [Architecture Selection and Mixed-Architecture Racks](/configuration/scaling/karpenter#architecture-selection-and-mixed-architecture-racks).
- `BuildArch` is per-app, not per-service. Apps with services targeting different architectures should be split into separate apps.
- Fluentd runs on every node of either architecture.

For full `BuildArch` parameter details, see [BuildArch](/configuration/app-parameters/aws/BuildArch).

### Mixed Arm/x86 Architecture on GCP and Azure

Arm node groups on GCP and Azure need Rack version 3.25.12 or later, and the setup differs from AWS. `build_node_enabled` does not exist on either provider, so `BuildArch` sets only the image platform and `BuildLabels` places the Build.

| Setting | GCP | Azure |
|---------|-----|-------|
| `node_type` | x86 only | x86 only |
| Arm node group | T2A, C4A, N4A or A4X in `additional_node_groups_config`, with `zones` set. C4A, N4A and A4X need `disk_type: hyperdisk-balanced` | A size with a `p` after the vCPU count, such as `Standard_D4ps_v5`, with `dedicated: true` and a `label` |
| Service `nodeSelectorLabels` | `convox.io/label` and `kubernetes.io/arch: arm64` | `convox.io/label` |
| Native Arm Build | `BuildLabels=convox.io/label=<label>,kubernetes.io/arch=arm64` | `BuildLabels=convox.io/label=<label>` |
| Build node groups | None | An Arm build group can take any App's Build, so set `BuildArch` on every App first |

The full setup for each provider is in Arm Node Pools on [GCP](/configuration/rack-parameters/gcp/additional_node_groups_config#arm-node-pools) and [Azure](/configuration/rack-parameters/azure/additional_node_groups_config#arm-node-pools).

### Flexible Configuration Options

Convox allows you to implement different levels of customization based on your needs:

1. **Build Isolation Only**: Configure only `additional_build_groups_config` to isolate build processes while keeping services on standard nodes:
   ```bash
   $ convox rack params set additional_build_groups_config=/path/to/build-groups.json -r production
   $ convox apps params set BuildLabels=convox.io/label=app-build -a myapp
   ```

2. **Service Placement Only**: Configure only `additional_node_groups_config` to customize service placement while letting builds run on standard nodes:
   ```bash
   $ convox rack params set additional_node_groups_config=/path/to/node-groups.json -r production
   ```
   In your `convox.yml`:
   ```yaml
   services:
     web:
       nodeSelectorLabels:
         convox.io/label: critical-services
   ```

3. **Complete Workload Management**: Implement both configurations for full control over placement of both services and build processes.
