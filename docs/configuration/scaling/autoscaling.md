---
title: "Autoscaling"
description: "Autoscale Convox services on horizontal count, CPU, memory, and GPU with scale.autoscale triggers, and observe how the Cluster Autoscaler adds nodes per zone."
slug: autoscaling
url: /configuration/scaling/autoscaling
---
# Autoscaling

Convox allows you to scale any [Service](/reference/primitives/app/service) on the following dimensions:

- Horizontal concurrency (number of [Processes](/reference/primitives/app/process))
- CPU allocation (in CPU units where 1000 units is one full CPU)
- Memory allocation (in MB)
- GPU allocation (number of GPUs per process)

## Initial Defaults

You can specify the scale for any [Service](/reference/primitives/app/service) in your [convox.yml](/configuration/convox-yml)
```yaml
services:
  web:
    scale:
      count: 2
      cpu: 250
      memory: 512
```
> If you specify a static `count` it will only be used on first deploy. Subsequent changes must be made using the `convox` CLI.

For GPU-accelerated workloads, you can specify the number of GPUs required:
```yaml
services:
  ml-worker:
    scale:
      count: 1
      cpu: 1000
      memory: 2048
      gpu: 1
```

## Choosing an Autoscaler

Convox offers several ways to set the size of a service. Start here to pick the right one, then jump to the matching section below.

- **`scale.autoscale` (recommended):** Preconfigured KEDA-based triggers for CPU, memory, GPU utilization, queue depth, and HTTP requests, including scale-to-zero. Use this when you want event-driven or utilization-driven autoscaling with minimal configuration. Requires `keda_enable=true` on the Rack.
- **KEDA (raw triggers):** Drop down to raw KEDA ScaleTriggers when you need a scaler outside the built-in types (SQS, CloudWatch, Datadog, cron, and 60+ other sources). See [KEDA Autoscaling](/configuration/scaling/keda).
- **Manual replica counts:** Set a fixed `count` and adjust it by hand with `convox scale`. Use this when traffic is steady or predictable and you do not want automatic adjustment.
- **Horizontal Autoscaling (HPA), legacy:** The `scale.targets` block uses native Kubernetes HPA and does not require KEDA. Prefer `scale.autoscale` for new services; use `scale.targets` if you cannot enable KEDA on the rack.

> A [stateful service](/configuration/volumes#per-replica-persistent-volumes) requires a fixed `scale.count` and supports none of these, including VPA. Set its replica count explicitly.

## Event-Driven Autoscaling (scale.autoscale)

The `scale.autoscale` block provides preconfigured KEDA-based autoscaling triggers. Instead of writing raw KEDA trigger definitions, you specify a trigger type and a threshold or target value. Convox handles the KEDA ScaledObject configuration, Prometheus queries, and activation thresholds automatically.

> Requires `keda_enable=true` on the Rack. See [keda_enable](/configuration/rack-parameters/aws/keda_enable). The `http` trigger also requires [keda_http_enable](/configuration/rack-parameters/aws/keda_http_enable) set to `true`.

### Available Triggers

| Trigger | Signal | Use case |
|---------|--------|----------|
| `cpu` | CPU utilization % | Web services, API servers |
| `memory` | Memory utilization % | Cache-heavy services, data processing |
| `gpuUtilization` | GPU utilization % via DCGM | ML inference, GPU-accelerated workloads |
| `queueDepth` | Prometheus metric value | Inference request queues, job queues |
| `http` | HTTP requests in progress, or requests per second, per Process | Web services that scale on traffic or stop when idle. From Rack version 3.26.3 |

### CPU Autoscaling

Scale a web service between 2 and 10 replicas based on CPU utilization:

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 2
      max: 10
      autoscale:
        cpu:
          threshold: 70
```

### Scale to Zero

A Service with `min: 0` scales to zero while every trigger is inactive, and needs a trigger that can wake it again. CPU and memory are measured from the Service's own pods, so with no pods they have nothing to report and never wake it. Use a trigger that reads a signal from outside the pods:

| Triggers at `min: 0` | Build |
|----------------------|-------|
| `cpu` or `memory` only, or `custom` triggers of type `cpu` or `memory` only | Refused |
| `queueDepth`, `gpuUtilization`, or a `custom` trigger other than `cpu`, `memory` or `cron`, such as `prometheus` or `aws-sqs-queue` | Accepted |
| `http`, alone or with `cpu` or `memory` | Accepted from Rack version 3.26.3 |
| A `cron` trigger in `custom`, alone or with `cpu` or `memory` | Accepted from Rack version 3.26.2 |
| `cpu` or `memory`, with a `scale.keda.triggers` entry other than cpu or memory | Accepted from Rack version 3.26.2 |

`cpu` and `memory` can be combined with a trigger that wakes the Service, never used alone. A refused Service fails the Build with:

```text
service worker: scale.min: 0 combined with only always-active autoscale triggers (cpu/memory) will never scale to zero; add scale.autoscale.http, scale.autoscale.queueDepth, scale.autoscale.gpuUtilization, or a scale.autoscale.custom[] trigger such as prometheus or cron, or raise scale.min to 1
```

A Rack before 3.26.3 prints the same error without `scale.autoscale.http, ` in the list.

The [GPU Inference](#gpu-inference-autoscaling) and [Queue Depth](#queue-depth-autoscaling) examples below scale to zero. To run a Service only during business hours, use a `cron` trigger, from Rack version 3.26.2:

```yaml
services:
  worker:
    build: .
    scale:
      min: 0
      max: 3
      autoscale:
        custom:
          - type: cron
            name: business-hours
            metadata:
              timezone: UTC
              start: "0 8 * * 1-5"
              end: "0 18 * * 1-5"
              desiredReplicas: "2"
```

Inside the window the cron trigger asks for `desiredReplicas`; with `cpu` or `memory` also set, the higher count wins. After the window KEDA waits for `cooldownPeriod` (300 seconds by default) and scales the Service to zero.

The Build check runs on the Rack, and also in the CLI for `convox build --external`, `convox deploy --external` and `convox start`. Those commands need CLI version 3.26.2 or later (`sudo convox update`) for the `cron` and `scale.keda.triggers` cases above; an older CLI still refuses them. A Rack before 3.26.2 refuses them at Build, and downgrading below 3.26.2 refuses the next Build of a Service that uses them while its running Release keeps running.

For the `http` trigger and its checks, the same commands need CLI version 3.26.3 or later. A Rack before 3.26.3 does not read the `http` key. See [Other Providers and Older Racks](/configuration/scaling/keda#other-providers-and-older-racks) and [Downgrading Below 3.26.3](/configuration/scaling/keda#downgrading-below-3263).

Scaling on any of these triggers needs KEDA (`keda_enable=true`, AWS). Without it, nothing wakes a Service at `min: 0`. The `http` trigger also needs the KEDA HTTP Add-on (`keda_http_enable=true`), and a Release that has the trigger is refused at promote on a Rack without it, where the other triggers are ignored.

Services at zero replicas show a `COLD` status indicator in `convox scale` output. The first trigger activation incurs a cold-start delay while a replica provisions. A request starts a Service at zero only when the Service has the `http` trigger; see [HTTP Request Autoscaling](#http-request-autoscaling). A Service paused with `convox scale <service> --count 0` shows `paused` instead, is not reported as cold, and stays at zero whatever its triggers report. See [Pausing a KEDA Service](/configuration/scaling/keda#pausing-a-keda-service).

### GPU Inference Autoscaling

Scale a GPU inference service based on GPU utilization, with scale-to-zero when no requests are arriving:

```yaml
services:
  vllm:
    build: .
    port: 8000
    scale:
      min: 0
      max: 10
      gpu:
        count: 1
        vendor: nvidia
      autoscale:
        gpuUtilization:
          threshold: 70
```

> Requires `gpu_observability_enable=true` and `prometheus_url` set on the rack.

### Queue Depth Autoscaling

Scale based on inference request queue depth (or any Prometheus metric):

```yaml
services:
  worker:
    build: .
    scale:
      min: 0
      max: 5
      autoscale:
        queueDepth:
          threshold: 5
          metricName: vllm:num_requests_waiting
```

### HTTP Request Autoscaling

From Rack version 3.26.3, on an AWS Rack with `keda_enable=true` and `keda_http_enable=true`, the `http` trigger scales a Service on its HTTP requests. With `min: 0` the Service stops when it gets no requests and starts again on the next one, which waits until a Process is ready:

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        cooldownPeriod: 600
        http:
          concurrency: 10
```

`concurrency` is the target number of requests in progress per Process, and `requestRate` the target number of requests per second per Process. Set at least one. The KEDA HTTP Add-on behind the trigger is in beta upstream. See [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) for cold starts, which requests start a Service, the limits, and the Build and promote checks.

### Combined Triggers

Multiple triggers can be combined. KEDA scales to whichever trigger demands the most replicas:

```yaml
services:
  inference:
    build: .
    port: 8000
    scale:
      min: 1
      max: 8
      gpu:
        count: 1
        vendor: nvidia
      autoscale:
        cpu:
          threshold: 70
        gpuUtilization:
          threshold: 75
        queueDepth:
          threshold: 3
        cooldownPeriod: 300
        pollingInterval: 15
```

### autoscale Reference

| Attribute | Type | Default | Description |
|-----------|------|---------|-------------|
| **cpu** | map | | CPU utilization trigger. Sub-key: `threshold` (1-100, percent) |
| **memory** | map | | Memory utilization trigger. Sub-key: `threshold` (1-100, percent) |
| **gpuUtilization** | map | | GPU utilization trigger via Prometheus/DCGM. Sub-keys: `threshold` (1-100), optional `metricName`, `prometheusUrl`, `query` |
| **queueDepth** | map | | Queue depth trigger via Prometheus. Sub-keys: `threshold` (> 0), optional `metricName` (default: `vllm:num_requests_waiting`), `prometheusUrl`, `query` |
| **http** | map | | HTTP request trigger, from Rack version 3.26.3. Sub-keys: `concurrency` and `requestRate` (1 to 2147483647), at least one. Also requires `keda_http_enable=true`. See [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) |
| **custom** | list | | Raw KEDA ScaleTriggers for advanced use cases beyond the built-in types. A `cron` trigger here can scale a Service to zero outside its window; see [Scale to Zero](#scale-to-zero) |
| **cooldownPeriod** | number | 300 | Seconds to wait after the last trigger activation before scaling to zero, or to `idleReplicaCount`. No effect when `min` is 1 or more and `idleReplicaCount` is not set |
| **pollingInterval** | number | 30 | Seconds between trigger checks |

A Service can also carry a `scale.keda` block beside `scale.autoscale`, which is how an autoscale Service sets `idleReplicaCount` or `initialCooldownPeriod`. From Rack version 3.26.2, a `cooldownPeriod` or `pollingInterval` set under `scale.keda` wins, and one set only under `scale.autoscale` applies. On earlier Racks any `scale.keda` block replaced both, so a key it did not set fell back to KEDA's default. See [KEDA Autoscaling](/configuration/scaling/keda#keda).

For raw KEDA trigger configuration (SQS, CloudWatch, Datadog, cron, and 60+ other scalers), see [KEDA Autoscaling](/configuration/scaling/keda).

## Manual Scaling

### Determine Current Scale
```bash
    $ convox scale
    SERVICE  DESIRED  RUNNING  CPU  MEMORY  GPU  MIN  MAX  STATUS
    web      2        2        250  512     -    -    -
```

> Columns 1-6 (`SERVICE`, `DESIRED`, `RUNNING`, `CPU`, `MEMORY`, `GPU`) match the 3.24.5 layout exactly. 3.24.6 appends `MIN`, `MAX`, an optional `AUTOSCALE`, and a trailing `STATUS` column. See [`convox scale` output reference](/reference/cli/scale#output-table) for the full column-position contract.
### Scaling Count Horizontally
```bash
    $ convox scale web --count=3
    Scaling web...
    2026-01-15T14:30:00Z system/k8s/web Scaled up replica set web-65f45567d to 2
    2026-01-15T14:30:00Z system/k8s/web-65f45567d Created pod: web-65f45567d-c7sdw
    2026-01-15T14:30:00Z system/k8s/web-65f45567d-c7sdw Successfully assigned dev-convox/web-65f45567d-c7sdw to node
    2026-01-15T14:30:00Z system/k8s/web-65f45567d-c7sdw Container image "registry.dev.convox/convox:web.BABCDEFGHI" already present on machine
    2026-01-15T14:30:01Z system/k8s/web-65f45567d-c7sdw Created container main
    2026-01-15T14:30:01Z system/k8s/web-65f45567d-c7sdw Started container main
    OK
```
> Changes to `cpu`, `memory`, or `gpu` should be done in your `convox.yml`, and a new release of your app deployed.

On a Service that KEDA scales (`scale.keda`, or `scale.autoscale` with a count range, on a Rack with `keda_enable=true`), `--count N` sets the minimum and maximum to N until the next deploy. From Rack version 3.26.1, `--count 0` pauses the Service instead and leaves its minimum and maximum unchanged. Resume it with `convox scale <service> --count N`, with `convox scale <service> --min A --max B`, or with a deploy. See [Pausing a KEDA Service](/configuration/scaling/keda#pausing-a-keda-service).

## Horizontal Autoscaling (HPA)

> For most use cases, the `scale.autoscale` block above is the recommended approach. The `scale.targets` block below uses native Kubernetes HPA and does not require KEDA.

To use autoscaling you must specify a range for allowable [Process](/reference/primitives/app/process) count and
target values for CPU and Memory utilization (in percent):
```yaml
services:
  web:
    scale:
      count: 1-10
      targets:
        cpu: 70
        memory: 90
```
The number of [Processes](/reference/primitives/app/process) will be continually adjusted to maintain your target metrics.

You must consider that the targets for CPU and Memory use the service replicas limits to calculate the utilization percentage. So if you set the target for CPU as `70` and have two replicas, it will trigger the auto-scale only if the utilization percentage sum divided by the replica's count is bigger than 70%. The desired replicas will be calculated to satisfy the percentage. Being the `currentMetricValue` computed by taking the average of the given metric across all service replicas.

```text
desiredReplicas = ceil[currentReplicas * ( currentMetricValue / desiredMetricValue )]
```

## GPU Scaling

For workloads that require GPU acceleration, Convox supports requesting GPU resources at the service level. This is particularly useful for machine learning, video processing, and scientific computing applications.

### Prerequisites for GPU Scaling

Before using GPU scaling:

1. Your rack must be running on GPU-capable instances:
   - **AWS**: EC2 instance families beginning with `g` or `p`, for example g5, g6, p4, or p5
   - **Azure**: NC, ND, or NV series virtual machines
2. The NVIDIA device plugin must be enabled on your rack:
```bash
$ convox rack params set nvidia_device_plugin_enable=true -r rackName
```
See the NVIDIA device plugin rack parameter for your provider: [AWS](/configuration/rack-parameters/aws/nvidia_device_plugin_enable) | [Azure](/configuration/rack-parameters/azure/nvidia_device_plugin_enable).

### Configuring GPU Requirements

You can specify GPU requirements in the `scale` section of your service definition:

```yaml
services:
  ml-trainer:
    build: .
    command: python train.py
    scale:
      count: 1-3
      cpu: 1000
      memory: 4096
      gpu: 1
```

This configuration requests 1 GPU for each process of the `ml-trainer` service.

You can also specify the GPU vendor using the map form:

```yaml
services:
  ml-trainer:
    build: .
    command: python train.py
    scale:
      count: 1-3
      cpu: 1000
      memory: 4096
      gpu:
        count: 1
        vendor: nvidia
```

See the [Service scale.gpu](/reference/primitives/app/service#scalegpu) reference for the full GPU configuration options.

### Important Notes About GPU Scaling

- GPUs are allocated as whole units (you cannot request a fraction of a GPU)
- Services requesting GPUs will only be scheduled on nodes that have available GPUs
- Each process will receive the specified number of GPUs
- If you specify a GPU count without specifying CPU or memory resources, the defaults for those resources will be removed to allow for pure GPU-based scheduling
- When using GPUs, you may need to use a base image that includes the NVIDIA CUDA toolkit
- Changing the GPU vendor of a deployed service requires editing `scale.gpu.vendor` in `convox.yml` and redeploying. Swapping it at runtime with `convox scale --gpu-vendor` or `convox services update --gpu-vendor` is not supported: the new vendor's resource key is added while the previous vendor's key stays in the pod spec, so scheduling stalls
- AWS Neuron (`aws.amazon.com/neuron`) is not mapped. Do not set `scale.gpu.vendor: neuron`; an unrecognized vendor falls back to `nvidia.com/gpu`, so the service requests NVIDIA GPUs instead

### Combining GPU with Autoscaling

GPU-enabled services can be configured with autoscaling:

```yaml
services:
  ml-inference:
    build: .
    command: python serve_model.py
    scale:
      count: 1-5
      cpu: 1000
      memory: 2048
      gpu: 1
      targets:
        cpu: 80
```

The service will scale based on CPU utilization while ensuring that each process has access to a GPU.

## Troubleshooting Cluster Scale-Down

> If you are using [Karpenter](/configuration/scaling/karpenter) for node provisioning, Karpenter consolidates its own nodes based on `karpenter_consolidation_enabled` and `karpenter_consolidate_after`. On a Karpenter Rack the Cluster Autoscaler troubleshooting below applies to the additional node groups and, from Rack version 3.26.2, to the EKS build node group. The autoscaler never removes a system node on a Karpenter Rack.

If your cluster is not scaling down despite low resource usage, the Kubernetes Cluster Autoscaler may be blocked from removing nodes. Common causes:

- **Requested utilization above the threshold**: the autoscaler considers removing a node only when the CPU and the memory requested by its pods are both at or below 50% of the node's allocatable capacity. Nodes above that are not candidates, even when their pods would fit on fewer nodes. From Rack version 3.26.2, raise the threshold with [`scale_down_utilization_percentage`](/configuration/rack-parameters/aws/scale_down_utilization_percentage).

- **Restrictive PodDisruptionBudgets (PDBs)**: Each app Service gets a PDB whose `minAvailable` comes from the [`pdb_default_min_available_percentage`](/configuration/rack-parameters/aws/pdb_default_min_available_percentage) rack parameter, `50` percent by default. A high percentage on a Service with few replicas can leave no pod that may be evicted. From Rack version 3.25.0, a Service with one replica gets `maxUnavailable: 1` instead, so its PDB does not block a drain. Unhealthy pods (CrashLoopBackOff, Error) do not block eviction. Convox PDBs use `unhealthyPodEvictionPolicy: AlwaysAllow` so that stuck pods cannot prevent node scale-down. To opt a specific service out of the Convox-managed PDB entirely, set the `convox.com/pdb-disabled=true` annotation on the service (see [Disabling PDB for a Service](#disabling-pdb-for-a-service) below).
- **System pods**: Pods in the `kube-system` namespace may have rules preventing eviction.
- **Pods without a controller**: Pods not managed by a Deployment or ReplicaSet will not be evicted.
- **Pods with local storage**: Pods using `hostPath` or `emptyDir` volumes cannot be moved.
- **Scheduling constraints**: Node selectors or anti-affinity rules may prevent rescheduling onto other nodes.

To diagnose, inspect the Cluster Autoscaler logs:

```bash
$ kubectl logs -n kube-system deployment/cluster-autoscaler
```

Look for messages like `pod <namespace>/<pod_name> is blocking scale down`. You can also check for restrictive PDBs:

```bash
$ kubectl get pdb -A
```

A PDB with `ALLOWED DISRUPTIONS` of `0` will block evictions on that node.

From Rack version 3.26.1, a Rack with [`high_availability=false`](/configuration/rack-parameters/aws/high_availability) runs its router, internal router, API and resolver as one pod each with a PDB of `minAvailable: 1` in the `<rack>-system` namespace, so the autoscaler does not remove the node that holds them. `kubectl get pdb -A` lists them with `MIN AVAILABLE` of `1` and `ALLOWED DISRUPTIONS` of `0`, and the autoscaler log names those pods as blocking scale-down. `pdb_default_min_available_percentage` does not change these PDBs.

| Provider | System PDBs on a `high_availability=false` Rack |
|----------|------------------------------------------------|
| AWS | `ingress-nginx`, `ingress-nginx-internal` (when [`internal_router=true`](/configuration/rack-parameters/aws/internal_router)), `api`, `resolver` |
| Azure | `ingress-nginx`, `api` |
| DigitalOcean | `ingress-nginx`, `api`, `resolver` |

From Rack version 3.26.3, on a `high_availability=false` Rack with [`router_type=envoy-gateway`](/configuration/rack-parameters/aws/router_type), each Envoy Gateway proxy Deployment has a PDB of the same kind. `kubectl get pdb -A` lists it under the Deployment's name, which starts with `envoy-`. The `ingress-nginx` PDBs go when `router_migration=complete` removes the nginx router.

### Disabling PDB for a Service

Convox creates a PodDisruptionBudget for each service by default. To opt a specific service out, add the `convox.com/pdb-disabled=true` annotation:

```yaml
services:
  web:
    build: .
    port: 3000
    annotations:
      - convox.com/pdb-disabled=true
```

With PDB disabled, the service's pods can be evicted without budget protection during node scale-down, node drain, or maintenance events. Use only on services that tolerate unplanned disruption, for example stateless workers that can be restarted anywhere at any time.

Both `convox.com/pdb-disabled` (canonical) and `convox.com/pdb-disbaled` (legacy spelling, kept for backward compatibility) are accepted. New configurations should use the canonical spelling.

## Observing Cluster Autoscaler Scale-Ups

On AWS Racks, the Kubernetes Cluster Autoscaler adds nodes by raising the desired capacity of an EKS managed node group. Which group it grows depends on the pending pods and on the per-zone layout of the node groups.

> On Racks running [Karpenter](/configuration/scaling/karpenter), from Rack version 3.26.2, the Cluster Autoscaler runs one replica on every Rack and manages the system node groups (adding nodes only), the EKS build node group (removing nodes only) and the additional node groups, so the commands and the status ConfigMap below work. On earlier versions it manages only additional node groups, and a Rack with no additional node groups runs it at zero replicas, so the commands return nothing and the status ConfigMap goes stale. Additional build groups are not managed on any version. See [Cluster Autoscaler Coexistence](/configuration/scaling/karpenter#cluster-autoscaler-coexistence) for the full matrix.

### Node Group Layout

Convox creates three EKS managed node groups for primary nodes with the default [`high_availability=true`](/configuration/rack-parameters/aws/high_availability), one per availability zone. With `high_availability=false` the Rack spans two availability zones and has a single primary node group. The groups share one launch template, and each is pinned to a single subnet. They also share one instance type, or the same list of instance types when [`node_type`](/configuration/rack-parameters/aws/node_type) names more than one, which requires Rack version `3.25.7` or later. The group name carries its zone, followed by an index and a 16-character random suffix with no separator between them:

```text
rackName-us-east-1a-04f7b2c9a1e6d3805
```

Treat that name as illustrative. The index comes from subnet ordering rather than from the zone list, so index `0` is not guaranteed to be the first zone alphabetically. When `node_type` names more than one instance type, an `m` follows the zone (`rackName-us-east-1am-04f7b2c9a1e6d3805`). The [dedicated build node group](/configuration/rack-parameters/aws/build_node_enabled) is not per-zone: there is one group whatever the zone count, always pinned to the first subnet. Its name carries that subnet's zone the same way (`rackName-build-us-east-1a-0...`).

[Additional node groups](/configuration/rack-parameters/aws/additional_node_groups_config) are not per-zone either. One group spans every subnet, and its name (`rackName-additional-<id>-<suffix>`) carries no zone, so you cannot read a zone out of the activity history of an additional group.

### How the Autoscaler Picks a Group

The autoscaler runs with `--expander=least-waste`, so among the groups that can host the pending pods it grows the one that leaves the least unused CPU and memory.

When Karpenter is disabled it also runs with `--balance-similar-node-groups`. That splits each scale-up across the per-zone primary groups, smallest group first, so consecutive scale-ups keep the zones within one node of each other. A group joins the split only if every pod in the batch that fits the main group also fits it. Pods that can only run in one zone, for example a pod bound to an EBS volume that already exists there or a pod carrying a zone node selector, pin their batch to that zone.

Groups are compared by their nodes' resources rather than by their names: the same CPU count, pod capacity and ephemeral storage, and effectively the same memory. From Rack version `3.25.7` a group stays in the split when only the way EKS built its nodes differs, so a group replaced onto a newer AMI keeps its place, and so does a Rack whose [`node_type`](/configuration/rack-parameters/aws/node_type) lists several instance types of the same size. On earlier Racks a group whose AMI or instance type differed from the others dropped out of the split and its zone stopped growing.

Capacity type is compared either way. On a [`node_capacity_type`](/configuration/rack-parameters/aws/node_capacity_type) of `mixed`, the On-Demand group and the two Spot groups do not compare equal, so a scale-up splits across two groups rather than three.

On a Karpenter Rack the discovery arguments are replaced wholesale and `--balance-similar-node-groups` is not passed, so no scale-up is ever split.

### Capacity Errors in One Zone

When EC2 cannot satisfy a launch in one zone, the Auto Scaling group retries on its own. If launches keep failing, the autoscaler puts that zone's group into backoff and sends the next scale-up to the other zones. It never routes a scale-up toward a group that is backed off.

The first backoff lasts 5 minutes. Each subsequent failure doubles it, up to a 30-minute maximum, and the ladder resets after 3 hours with no failure. The doubling only happens once a backoff window has already expired, so several scale-ups failing inside one window keep the same duration.

A primary node group falls back to another instance type when [`node_type`](/configuration/rack-parameters/aws/node_type) names a comma separated list, which requires Rack version `3.25.7` or later. Each group is then created with every listed type. An On-Demand group tries them in the order listed, so the first entry is what normally launches and a later entry launches only when EC2 has no capacity for the earlier ones in that zone. Nothing is rebuilt when that happens: one instance launches on a different type and the next launch tries the first entry again. With a single `node_type` there is no instance type fallback. There is no zone fallback in either case, because each group is pinned to one subnet. [Karpenter](/configuration/scaling/karpenter) selects from a set of instance types and zones on each launch.

### The Scale-Up Metric Carries No Zone

`cluster_autoscaler_scaled_up_nodes_total` is a single cluster-wide counter with no labels. It reports how many nodes the autoscaler added, never which zone, node group, or instance type they landed in. The only related counter is a GPU one, labeled by GPU resource name and GPU name, which also carries no zone, node group, or instance type.

Any `availability-zone`, `host`, or `instance-type` tag on an autoscaler series is added by whatever scrapes the metrics and belongs to the node running the single autoscaler pod, not to the nodes that were added. Grouping the scale-up counter by zone graphs where the autoscaler pod has lived. The same holds for every other autoscaler series: per-host or per-zone grouping of any of them describes the pod's host.

The autoscaler exposes its metrics on the pod through `prometheus.io/scrape` annotations rather than through a Service, so there is no scrape Service to look for.

For series that do carry a node group, see [Per-Node-Group Gauges](#per-node-group-gauges).

### Per-Node-Group Gauges

From Rack version `3.25.7`, the autoscaler emits five per-node-group gauges on the same pod endpoint, port 8085, one series per node group it has discovered. On a default Rack that is three, one per primary node group, plus one for the [build node group](/configuration/rack-parameters/aws/build_node_enabled) and one for each [additional node group](/configuration/rack-parameters/aws/additional_node_groups_config) on a Rack that has them. On a Karpenter Rack the series cover the node groups the autoscaler manages: from Rack version 3.26.2 the system node groups, the build node group and any additional node groups. On earlier versions they cover only the additional node groups, and a Karpenter Rack with none runs the autoscaler at zero replicas and emits nothing.

| Metric | Labels | Reports |
|--------|--------|---------|
| `cluster_autoscaler_node_group_min_count` | `node_group` | The group's minimum size |
| `cluster_autoscaler_node_group_max_count` | `node_group` | The group's maximum size |
| `cluster_autoscaler_node_group_target_count` | `node_group` | The size the autoscaler is currently asking the group for |
| `cluster_autoscaler_node_group_healthiness` | `node_group` | Whether the autoscaler considers the group healthy |
| `cluster_autoscaler_node_group_backoff_status` | `node_group`, `reason` | Whether the group is backed off, and why |

These report node group sizing and health, not scale-up events. `cluster_autoscaler_node_group_target_count` is a target size, not a count of nodes added, and `cluster_autoscaler_scaled_up_nodes_total` stays unlabeled.

Nothing collects the gauges for you. The Datadog Cluster Autoscaler integration does not collect the per-node-group series without configuration, and a Prometheus scrape config has to name them. Map the metric names in your own collector before building a dashboard on them.

A node group that has been replaced keeps its series until the autoscaler pod restarts, so filter dashboards on the node group names that currently exist.

A Rack below `3.25.7` does not emit the gauges. Downgrading below `3.25.7` stops them and any dashboard built on them goes empty, with nothing else to change and nothing to clean up.

### Finding Where Nodes Were Added

Three sources, in order of how far back they reach.

- **Auto Scaling group activity history**, about six weeks. In the EC2 console, open the Auto Scaling group behind each per-zone node group and read its Activity tab. This is the only source that survives an autoscaler restart.
- **The autoscaler log**, for as long as the current pod has been running.
- **The current node list**, for where the surviving nodes are now.

Read the log for the scale-up decisions:

```bash
$ kubectl logs -n kube-system deployment/cluster-autoscaler | grep -E 'Scale-up: setting group|Splitting scale-up between|No similar node groups found'
```

`Scale-up: setting group <group> size to <n>` prints at every verbosity level and names the group, and therefore the zone. `Splitting scale-up between <n> similar node groups: {<names>}` appears only when balancing splits a scale-up and lists the groups it went to; `No similar node groups found` appears when there is nothing to split across.

Read the node list for the current picture:

```bash
$ kubectl get nodes -L topology.kubernetes.io/zone,eks.amazonaws.com/nodegroup --sort-by=.metadata.creationTimestamp
```

### Autoscaler Status per Node Group

The autoscaler writes a status ConfigMap named `cluster-autoscaler-status` in the namespace it runs in, `kube-system` on a Convox Rack. This is the fastest way to see a zone in backoff:

```bash
$ kubectl -n kube-system get configmap cluster-autoscaler-status -o jsonpath='{.data.status}'
```

The single `status` key holds YAML with the top-level fields `time`, `autoscalerStatus`, `message`, `clusterWide`, and `nodeGroups`. Each entry under `nodeGroups` carries `name`, `health`, `scaleUp`, and `scaleDown`. For the backoff behavior above, read `scaleUp.status`, which reads `Backoff` while a group is backed off, and `scaleUp.backoffInfo`, which carries the error code and message from the failed launch. `clusterWide.health.nodeCounts` carries the registered node counts.

### Zone Spread Does Not Steer Scale-Up

The [`spreadAcrossZones`](/reference/primitives/app/service#spreadacrosszones) Service attribute keeps a Service's pods spread across zones and nodes. It shapes where pods land on nodes that already exist and does not choose which node group the autoscaler grows. Both constraints it renders are scheduler preferences rather than requirements, so a skew the scheduler cannot satisfy still places the pod; nothing is left Pending, and the autoscaler has nothing to react to.

[`spreadAcrossNodes`](/reference/primitives/app/service#spreadacrossnodes), from Rack version 3.25.10, is a requirement. A replica it cannot place stays Pending, and the Cluster Autoscaler adds a node for it the same way it does for a pod that does not fit. GKE's autoscaler is the exception for `balanced`; see the table in that section.

## See Also

- [convox.yml](/configuration/convox-yml) for configuring scale defaults
- [VPA](/configuration/scaling/vpa) for automatic resource right-sizing
- [KEDA Autoscaling](/configuration/scaling/keda) for event-driven autoscaling
- [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) for scaling a Service on its HTTP requests (AWS only)
- [Datadog Metrics](/configuration/scaling/datadog-metrics) for Datadog-based autoscaling
- [Karpenter](/configuration/scaling/karpenter) for pod-level node provisioning as an alternative to Cluster Autoscaler (AWS only)
- [Console Autoscale Triggers](/console/autoscale-triggers)
- [node_type](/configuration/rack-parameters/aws/node_type) for listing more than one instance type on the primary node groups (AWS only)
