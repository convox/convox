---
title: "Scaling"
description: "Convox scaling approaches for Services, from manual replica counts to autoscaling, VPA, KEDA, Karpenter, GPU nodes with custom AMIs, and workload placement."
slug: scaling
url: /configuration/scaling
---
# Scaling

Convox provides several approaches to scaling your services, from simple manual adjustments to fully automated event-driven scaling.

## Autoscaling

Configure horizontal scaling with preconfigured triggers or manual replica counts.

The simplest path to autoscaling is the `scale.autoscale` block, which provides preconfigured KEDA-based triggers for CPU, memory, GPU utilization, queue depth, and HTTP requests, each set with one threshold or target value:

```yaml
services:
  web:
    scale:
      min: 2
      max: 10
      autoscale:
        cpu:
          threshold: 70
```

This scales the Service between 2 and 10 replicas, targeting 70% CPU utilization. A Service can scale to zero with `min: 0` when one of its triggers reads a signal from outside its pods, such as `queueDepth` or a `cron` schedule; CPU and memory triggers alone cannot wake it ([Scale to Zero](/configuration/scaling/autoscaling#scale-to-zero)). From Rack version 3.26.3, the `http` trigger stops a web Service that gets no requests and starts it again on the next one ([HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero)). See [Autoscaling](/configuration/scaling/autoscaling) for the full trigger reference and examples, or [Observing Cluster Autoscaler Scale-Ups](/configuration/scaling/autoscaling#observing-cluster-autoscaler-scale-ups) for how the default Cluster Autoscaler picks a per-zone node group and how to see where it added nodes.

> `scale.autoscale` requires `keda_enable=true` on the Rack (AWS only), and its `http` trigger also requires `keda_http_enable=true`. CPU and memory autoscaling via `scale.targets` works on all providers without KEDA.

## Vertical Pod Autoscaler (VPA)

Automatically right-size CPU and memory requests for your services based on observed usage. VPA adjusts resource allocation per replica rather than changing the number of replicas.

See [VPA](/configuration/scaling/vpa) for details.
> AWS only

## KEDA Autoscaling (Advanced)

For event sources beyond the built-in `scale.autoscale` triggers (SQS queue depth, cron schedules, Datadog queries, CloudWatch metrics, and 60+ others), use `scale.keda.triggers` with raw KEDA trigger configuration. Supports scale-to-zero.

See [KEDA Autoscaling](/configuration/scaling/keda) for details.
> AWS only

## Datadog Metrics Autoscaling

Scale services based on business-level metrics from Datadog via HPA external metrics. Useful when scaling decisions depend on request rates, queue depths, or other application-specific signals. If you use KEDA, you can also scale on Datadog metrics via the KEDA Datadog scaler. See [KEDA Autoscaling](/configuration/scaling/keda#keda-with-datadog-metrics).

See [Datadog Metrics Autoscaling](/configuration/scaling/datadog-metrics) for details.
> All providers (requires Datadog Cluster Agent)

## Karpenter

Opt-in alternative to Cluster Autoscaler for AWS EKS node provisioning. Karpenter provisions the optimal instance type and size in seconds rather than minutes, supports scale-to-zero builds, automatic node consolidation, and cost-aware instance selection across spot and on-demand capacity.

See [Karpenter](/configuration/scaling/karpenter) for details, or [Observing Cluster Autoscaler Scale-Ups](/configuration/scaling/autoscaling#observing-cluster-autoscaler-scale-ups) for how the default Cluster Autoscaler picks a per-zone node group and how to see where it added nodes.
> AWS only

## GPU Nodes and Custom AMIs

The NVIDIA kernel driver comes from the node's AMI, not from Convox. Pin `ami_id` on a Karpenter node pool to run its GPU nodes on an AL2023 AMI you build with the driver branch you need. See [GPU Nodes and Custom AMIs](/configuration/scaling/gpu-nodes) for details.
> AWS only

## Workload Placement

Control which nodes your services run on using custom node groups, node selectors, and dedicated node pools. Use this to isolate workloads, target GPU nodes, or optimize cost by routing services to specific instance types.

See [Workload Placement](/configuration/scaling/workload-placement) for details.
> AWS, Azure, and GCP

## Console Autoscale Triggers

Enable, disable, and tune autoscaling from the Console without editing convox.yml. Console-driven triggers override the manifest configuration and persist across deploys.

See [Autoscale Triggers](/console/autoscale-triggers) for details.
