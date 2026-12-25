---
title: "router_type"
description: "The router_type AWS rack parameter selects the router that serves the Rack's traffic: nginx (the default), envoy-gateway or contour."
slug: router_type
url: /configuration/rack-parameters/aws/router_type
---

# router_type

## Description

The `router_type` parameter selects the router that serves the Rack's HTTP and HTTPS traffic.

| Value | Router | Changing to it on a Rack with running Apps |
|:------|:-------|:-------------------------------------------|
| `nginx` | ingress-nginx, the default | From `envoy-gateway`: no redeploy. From `contour`: every App is offline until it is redeployed |
| `envoy-gateway` | Envoy Gateway, from Rack version `3.26.3` | No redeploy. The Rack installs Envoy Gateway beside nginx and moves traffic once every route is ready. [`router_migration`](/configuration/rack-parameters/aws/router_migration) controls the move |
| `contour` | Contour with Envoy proxies | Every App is offline until it is redeployed |

nginx stays installed on a Contour Rack. On an Envoy Gateway Rack it stays installed as a standby until `router_migration=complete` removes it.

Changing `router_type` to or from `contour` on a Rack that already has running Apps takes every App offline until each one is redeployed. Your existing Apps do not carry over automatically: they stop serving public traffic the moment the switch applies, and each App stays unreachable externally until you run a deploy for it. Run a separate deploy per App. There is no zero-downtime change to or from Contour. Switching back from `contour` to `nginx` has the same cost: every App must be redeployed again.

Because of this, use `contour` only on brand-new Racks (set it before deploying any Apps, so there is nothing to migrate) or on staging and test Racks where you can take the Apps down and redeploy them. Do not flip a production Rack to `contour` expecting a quick, low-risk trial.

See [Ingress Router](/configuration/ingress-router) for both changes in full: [Moving to Envoy Gateway](/configuration/ingress-router#moving-to-envoy-gateway) and [Switching an existing rack](/configuration/ingress-router#switching-an-existing-rack) for Contour.

## Default Value

The default value is `nginx`. This default preserves existing behavior: a Rack that does not set `router_type` continues to use the nginx ingress controller exactly as before, with no change to running Apps.

## Use Cases

- Move a Rack from nginx to Envoy Gateway in place, with no App redeploy, and keep nginx as a standby to return to.
- Provision a brand-new Rack on the Contour (Envoy) ingress controller by setting `router_type=contour` before deploying any Apps.
- Evaluate Contour on a staging or test Rack where a full redeploy of every App is acceptable.

## Setting the Parameter

To move a Rack to Envoy Gateway:

```bash
$ convox rack params set router_type=envoy-gateway -r rackName
Updating parameters... OK
NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress
```

To use Contour:

```bash
$ convox rack params set router_type=contour -r rackName
Updating parameters... OK
```

To return to nginx from either:

```bash
$ convox rack params set router_type=nginx -r rackName
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

`convox rack` shows the router that serves traffic in its `Router Type` line while the Rack uses, or is changing to or from, a router other than nginx. See [What convox rack shows](/configuration/ingress-router#what-convox-rack-shows).

## Additional Information

| Value | Requires |
|:------|:---------|
| `nginx`, `contour` | Rack version `3.24.8` or later. `contour` is available on AWS Racks only |
| `envoy-gateway` | Rack version `3.26.3` or later and CLI version `3.26.3` or later |

The value is matched without regard to case or surrounding spaces. Any other value answers `param 'router_type' must be 'nginx', 'contour' or 'envoy-gateway'`. A CLI older than `3.26.3` answers `param 'router_type' must be 'nginx' or 'contour'` for `envoy-gateway`, and a Rack older than `3.26.3` answers `router_type=envoy-gateway requires rack version 3.26.3 or later; this rack runs <version>`.

`convox rack params set` applies these rules when `router_type` changes:

| Change | Result |
|:-------|:-------|
| Into or out of `contour` | Prints `WARNING: Changing router_type requires redeploying all apps.` and `Apps will lose connectivity until their next deployment.` Until an App is redeployed it has no route on the new controller and is unreachable externally |
| Between `contour` and `envoy-gateway` | Refused: `cannot change router_type from contour to envoy-gateway directly.` Set `router_type=nginx` first and redeploy every App. See [From a Contour Rack](/configuration/ingress-router#from-a-contour-rack) |
| To `contour` while a Service uses `scale.autoscale.http`, with CLI version `3.26.3` or later | Refused: `services still use scale.autoscale.http: <app>/<service>`. The trigger does not work on Contour. Remove it and deploy each App first. With `--force` the router changes, and from their next promote those Services keep at least one Process and do not scale on requests |
| Any change while a `router_migration` other than `auto` is stored, unless the same command sets `router_migration` | `router_migration` is reset to `auto`, with `NOTICE: router_migration was <value>, set to auto for this router_type change` |

A downgrade is refused while `router_type=contour` is set, and a downgrade below `3.26.3` is refused while `router_type=envoy-gateway` is set. See [Downgrading and rolling back](/management/cli-rack-management#downgrading-and-rolling-back).

When `router_type=contour`, Contour and Envoy handle both external ingress (the NLB points at the Envoy Pods) and `internalRouter` services behind the private internal NLB. The related Contour and Envoy parameters (`contour_internal_tls`, `contour_cpu_request`, `contour_memory_request`, `envoy_cpu_request`, `envoy_memory_request`) take effect only when `router_type=contour`. They have no effect while the Rack uses `nginx` or `envoy-gateway`.

Contour is configured to return uncompressed responses, matching nginx behavior. Apps that want compression handle it themselves.

On GCP and Azure Racks the parameter exists from Rack version `3.26.3` with the values `nginx` and `envoy-gateway`: see [GCP](/configuration/rack-parameters/gcp/router_type) and [Azure](/configuration/rack-parameters/azure/router_type).

## See Also

- [Ingress Router](/configuration/ingress-router)
- [router_migration](/configuration/rack-parameters/aws/router_migration)
- [contour_internal_tls](/configuration/rack-parameters/aws/contour_internal_tls)
- [contour_memory_request](/configuration/rack-parameters/aws/contour_memory_request)
- [envoy_memory_request](/configuration/rack-parameters/aws/envoy_memory_request)
