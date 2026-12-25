---
title: "envoy_memory_request"
description: "The envoy_memory_request AWS rack parameter sets the memory request for the Envoy data-plane pods when router_type=contour, defaulting to 256Mi."
slug: envoy_memory_request
url: /configuration/rack-parameters/aws/envoy_memory_request
---

# envoy_memory_request

## Description

The `envoy_memory_request` parameter sets the memory request for the Envoy data-plane pods. These pods carry every request that enters the Rack through the ingress router, so the memory they reserve affects how much in-flight traffic and response data they can buffer.

The parameter sets the request of the Envoy container in each pod. Each pod has a second container that requests 128Mi and that no parameter changes, so a pod requests 128Mi more than the value: 384Mi at the default.

This parameter applies only when `router_type` is set to `contour`. On Racks running the default nginx router or Envoy Gateway (`router_type=envoy-gateway`) it has no effect. It does not size the Envoy Gateway proxies, whose Envoy container requests a fixed 128Mi. It is available on AWS Racks.

## Default Value

The default value is `256Mi`. This default preserves existing behavior, so Racks that do not set it run the Envoy data plane with the same memory request as before.

## Use Cases

- Raise the value for high-traffic Racks where the Envoy pods handle a large volume of concurrent connections.
- Raise the value for Racks serving large responses, so the data plane has headroom to buffer response bodies.

## Setting the Parameter

```bash
$ convox rack params set envoy_memory_request=512Mi -r rackName
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

## Additional Information

The value uses Kubernetes resource quantity notation, such as `256Mi` or `1Gi`. The scheduler places each Envoy pod on a node with room for the value plus the second container's 128Mi.

This parameter is clearable. Clearing it returns the Envoy data plane to the `256Mi` default:

```bash
$ convox rack params set envoy_memory_request= -r rackName
Updating parameters... OK
```

Because this parameter only takes effect when `router_type=contour`, setting it on a Rack running nginx or Envoy Gateway records the value but does not change any running pods until you switch the Rack to Contour.

Envoy runs one pod on every node that has no taint, and two when [`internal_router`](/configuration/rack-parameters/aws/internal_router) is `true`, so each of those nodes needs 384Mi free at the default, or 768Mi with the internal router. With [`karpenter_enabled=true`](/configuration/rack-parameters/aws/karpenter_enabled), Envoy runs on the system nodes only. From Rack version `3.26.3`, the Envoy pods run with the `system-cluster-critical` priority class, as the nginx router does: on a full node they evict App Processes, which start again on another node. See [Ingress Router](/configuration/ingress-router).

## See Also

- [Ingress Router](/configuration/ingress-router)
- [router_type](/configuration/rack-parameters/aws/router_type)
- [envoy_cpu_request](/configuration/rack-parameters/aws/envoy_cpu_request)
- [contour_memory_request](/configuration/rack-parameters/aws/contour_memory_request)
