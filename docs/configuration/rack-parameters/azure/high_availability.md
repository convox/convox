---
title: "high_availability"
description: "The high_availability Azure rack parameter runs the router and API with multiple replicas when true, or single replicas when false, defaulting to true."
slug: high_availability
url: /configuration/rack-parameters/azure/high_availability
---

# high_availability

## Description
The `high_availability` parameter determines whether to create a high availability (HA) cluster. When enabled, the router and API components run with multiple replicas for redundancy. When disabled, they run with a single replica, reducing resource consumption.

## Default Value
The default value for `high_availability` is `true`.

## Use Cases
- **Cost Optimization**: Reduce infrastructure costs by running fewer replicas of system components.
- **Development Environments**: Use single-replica mode for non-production clusters where uptime is not critical.
- **Production Resilience**: Keep enabled in production for increased fault tolerance.

## Setting Parameters
The `high_availability` parameter can only be set when the Rack is installed:
```bash
$ convox rack install azure <name> high_availability=false
```
It cannot be changed afterwards. `convox rack params set` rejects it with `param 'high_availability' can only be set during rack installation`.

## Additional Information
When `high_availability` is `true`, the nginx ingress controller runs with 2-10 replicas (autoscaled) and the API runs with 2 replicas. When `false`, both run with a single replica.

On a Rack with [`router_type=envoy-gateway`](/configuration/rack-parameters/azure/router_type), Envoy Gateway follows the same parameter:

| Envoy Gateway component | `true` | `false` |
|:------------------------|:-------|:--------|
| Proxies | 2 to 10 replicas, scaled on CPU. While nginx stays installed, at least as many as nginx has pods | 1 replica |
| Controller | 2 replicas | 1 replica |

With `false`, a node failure interrupts the router and the Rack API until replacement pods run. From Rack version `3.26.1`, a node drain, such as a Kubernetes version upgrade or `convox instances terminate`, replaces the router and API pods first and stops the old pods afterwards, and the cluster autoscaler does not remove a node while it holds either pod. The replacement needs another node that can run the pod. On an Envoy Gateway Rack the single proxy is covered the same way. App Services with one replica are not covered.

## See Also
- [Ingress Router](/configuration/ingress-router#router-replicas-and-placement)
- [pdb_default_min_available_percentage](/configuration/rack-parameters/azure/pdb_default_min_available_percentage)
- [node_os_maintenance_window](/configuration/rack-parameters/azure/node_os_maintenance_window) for when AKS starts the node OS image upgrades that drain nodes
