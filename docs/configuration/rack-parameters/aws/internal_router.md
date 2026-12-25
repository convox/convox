---
title: "internal_router"
description: "The internal_router AWS rack parameter installs an internal VPC load balancer for private traffic routing, not exposed to the internet, defaulting to false."
slug: internal_router
url: /configuration/rack-parameters/aws/internal_router
---

# internal_router

## Description
The `internal_router` parameter installs an internal load balancer within the VPC. This load balancer is not exposed to the public internet. Services with [`internalRouter: true`](/reference/primitives/app/service) are reached through it instead of the Rack's public load balancer.

On a Rack whose subnets Convox created, `internal_router` requires [`private=true`](/configuration/rack-parameters/aws/private), the default. The internal load balancer is placed only in subnets tagged `kubernetes.io/role/internal-elb`, Convox puts that tag on private subnets only, and with `private=false` Convox creates no private subnets. On such a Rack, `convox rack params set internal_router=true` is accepted, and the Rack update then fails while it creates the internal router Service.

## Default Value
The default value for `internal_router` is `false`.

## Use Cases
- **Rack-to-Rack Communication**: Facilitates communication between different racks via VPC peering and routing. See [Rack-to-Rack Communication](/configuration/rack-to-rack).
- **Internal AWS Services**: Enables routing and data flows to other AWS services that are within the same VPC or connected through AWS backbone network.

## Setting Parameters
To enable the internal router, use the following command:
```bash
$ convox rack params set internal_router=true -r rackName
Updating parameters... OK
```
This command installs an internal load balancer within the VPC.

## Additional Information
- The internal load balancer is a Network Load Balancer listening on ports 80 and 443.
- [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol) does not apply to the internal load balancer.
- Inside the Rack, the Convox resolver answers the hostnames of `internalRouter: true` Services with the internal load balancer's addresses.
- On a Rack with [`router_type=envoy-gateway`](/configuration/rack-parameters/aws/router_type), a second set of Envoy Gateway proxies serves the internal load balancer. `convox rack ps` lists them as `envoy-gateway-internal` in its `SERVICE` column. The public and the internal router move from nginx to Envoy Gateway separately, each when it is ready. In `convox rack`, the reason the internal router has not moved yet starts with `internal: `, and while only one of them has moved, `Router Type` reads `mixed`, for example `mixed (public envoy-gateway, internal nginx)`. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [private](/configuration/rack-parameters/aws/private)
- [proxy_protocol](/configuration/rack-parameters/aws/proxy_protocol)
- [Ingress Router](/configuration/ingress-router)
- [Rack-to-Rack Communication](/configuration/rack-to-rack)
- [Service](/reference/primitives/app/service)
