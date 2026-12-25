---
title: "router_type"
description: "The router_type Azure rack parameter selects the router that serves the Rack's traffic: nginx (the default) or envoy-gateway."
slug: router_type
url: /configuration/rack-parameters/azure/router_type
---

# router_type

## Description

The `router_type` parameter selects the router that serves the Rack's HTTP and HTTPS traffic.

| Value | Router |
|:------|:-------|
| `nginx` | ingress-nginx, the default |
| `envoy-gateway` | Envoy Gateway. The Rack installs it beside nginx, builds a route for every hostname nginx serves, and moves traffic once every route is ready |

A change between the two values redeploys no App and drops no request. Apps, `convox.yml`, certificates, hostnames, the load balancer and DNS stay as they are. On an Envoy Gateway Rack, nginx stays installed as a standby until [`router_migration=complete`](/configuration/rack-parameters/azure/router_migration) removes it.

See [Moving to Envoy Gateway](/configuration/ingress-router#moving-to-envoy-gateway) for the steps, the `convox rack` lines that show progress, what blocks a move, and the [differences between the two routers](/configuration/ingress-router#differences-between-nginx-and-envoy-gateway).

## Default Value

The default value is `nginx`. A Rack that does not set `router_type` keeps the nginx router, with no change to running Apps.

## Use Cases

- **Move to Envoy Gateway in place**: change the router of a Rack with running Apps without redeploying them.
- **Return to nginx**: set `router_type=nginx` to move traffic back, also after nginx was removed with `router_migration=complete`.

## Setting the Parameter

```bash
$ convox rack params set router_type=envoy-gateway -r rackName
Updating parameters... OK
NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress
```

To return to nginx:

```bash
$ convox rack params set router_type=nginx -r rackName
Updating parameters... OK
```

Traffic returns to nginx as soon as nginx is ready, and Envoy Gateway is removed about 15 minutes later.

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

`convox rack` shows the router that serves traffic in its `Router Type` line while the Rack is moving to Envoy Gateway, serving on it, or removing it. See [What convox rack shows](/configuration/ingress-router#what-convox-rack-shows).

## Additional Information

This parameter requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. A CLI older than `3.26.3` reports it as an unknown parameter, and a Rack older than `3.26.3` answers `router_type=envoy-gateway requires rack version 3.26.3 or later; this rack runs <version>`.

| Rule | Detail |
|:-----|:-------|
| Accepted values | `nginx` and `envoy-gateway`, matched without regard to case or surrounding spaces. Any other value answers `param 'router_type' must be 'nginx' or 'envoy-gateway'`. `contour` is available on AWS Racks only |
| `router_migration` | A command that changes `router_type` resets a stored `router_migration` other than `auto` to `auto`, unless it sets `router_migration` itself, and prints `NOTICE: router_migration was <value>, set to auto for this router_type change` |
| Other router parameters | [`nginx_additional_config`](/configuration/rack-parameters/azure/nginx_additional_config) is not applied by Envoy Gateway, and while it is set traffic does not move under `router_migration=auto`. [`ssl_protocols`](/configuration/rack-parameters/azure/ssl_protocols) and [`ssl_ciphers`](/configuration/rack-parameters/azure/ssl_ciphers) are applied, and a cipher name Envoy does not support also holds the move. [`nginx_image`](/configuration/rack-parameters/azure/nginx_image) has no effect on Envoy Gateway. See [nginx features on Envoy Gateway](/configuration/ingress-router#nginx-features-on-envoy-gateway) |
| Downgrades | A downgrade below `3.26.3` is refused while `router_type=envoy-gateway` is set, and until Envoy Gateway is removed after `router_type=nginx`. See [Downgrading below 3.26.3](/configuration/ingress-router#downgrading-below-3263) |

## See Also

- [Ingress Router](/configuration/ingress-router)
- [router_migration](/configuration/rack-parameters/azure/router_migration)
- [nginx_additional_config](/configuration/rack-parameters/azure/nginx_additional_config)
