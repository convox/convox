---
title: "router_user_snippets_disable"
description: "The router_user_snippets_disable AWS rack parameter refuses deploys whose ingressAnnotations add nginx snippets to the router, false by default."
slug: router_user_snippets_disable
url: /configuration/rack-parameters/aws/router_user_snippets_disable
---

# router_user_snippets_disable

## Description

The `router_user_snippets_disable` parameter refuses a deploy when a Service's [`ingressAnnotations`](/reference/primitives/app/service#ingressannotations) include an nginx snippet annotation. A snippet annotation adds raw nginx configuration to the router, and every App on the Rack shares that router.

A snippet annotation is a key that starts with `nginx.ingress.kubernetes.io/` and ends in `-snippet`, such as `configuration-snippet` or `auth-snippet`. Keys match in any case and with surrounding spaces.

The check runs when a Release is promoted. The Build still runs, the promote fails, and the running Release keeps serving. The error names each refused annotation on its own line:

```text
ERROR: service web: ingress annotation nginx.ingress.kubernetes.io/configuration-snippet is not allowed while router_user_snippets_disable=true
```

| Command | Checked |
|:--------|:--------|
| `convox deploy`, `convox releases promote`, `convox releases rollback`, `convox env set --promote`, `convox apps import` | yes, with or without `--force` |
| `convox apps params set`, `convox apps lock`, `convox apps unlock` | no |

| Annotation | Refused |
|:-----------|:--------|
| a snippet key on a Service with a public route or `internalRouter: true` | yes |
| the exact key `nginx.ingress.kubernetes.io/server-snippet` | no: it is a reserved key, and Convox replaces any value you set with its own |
| any annotation on a Service with `internal: true` and no `internalRouter: true` | no: those Services have no route on the router |
| keys under another prefix, such as `example.com/x-snippet` | no: the router ignores them |

The parameter has no effect on [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config) or on the router settings Convox manages.

## Default Value

The default value is `false`. Snippet annotations deploy as before.

## Use Cases

- **Shared Racks**: keep App deploys from adding raw configuration to a router that serves every App on the Rack.
- **Router stability**: a snippet the router cannot load can stop router configuration updates for every App. Refusing snippets at promote keeps such configuration off the router. From Rack version `3.26.3` a promote also tests each `configuration-snippet` against the nginx router, which catches some invalid snippets and not all of them.

## Setting the Parameter

Remove snippet annotations from your Apps first. An App that already runs with snippet annotations keeps them until its next deploy, and that deploy is then refused.

```bash
$ convox rack params set router_user_snippets_disable=true -r rackName
Updating parameters... OK
```

Also set [`app_rack_url_disable`](/configuration/rack-parameters/aws/app_rack_url_disable): Apps that call the Rack API are not restricted by this parameter.

```bash
$ convox rack params set router_user_snippets_disable=true app_rack_url_disable=true -r rackName
Updating parameters... OK
```

Setting the parameter to `true` prints these warnings:

| When | Warning |
|:-----|:--------|
| always | `WARNING: apps already using -snippet ingress annotations keep them until their next deploy, which is then refused. Remove the annotations first.` |
| `app_rack_url_disable` is not `true`, already or in the same command | `WARNING: router_user_snippets_disable does not stop apps that call the rack API through RACK_URL. Set app_rack_url_disable=true as well.` |

To allow snippet annotations again:

```bash
$ convox rack params set router_user_snippets_disable=false -r rackName
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

## Additional Information

- **Validation:** the CLI stores `true` or `false` and rejects any other value with `param 'router_user_snippets_disable' must be 'true' or 'false' (got "<value>")`.
- **Contour:** with [`router_type=contour`](/configuration/rack-parameters/aws/router_type), snippet annotations are refused the same way, so a Release stays valid if the Rack returns to nginx.
- **Envoy Gateway:** with [`router_type=envoy-gateway`](/configuration/rack-parameters/aws/router_type), snippet annotations are refused the same way. With the parameter `false`, Envoy Gateway applies no snippet annotation: each one shows in `convox rack` as a blocked item, such as `myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported`, and holds the automatic move to Envoy Gateway. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).
- **`subs_filter`:** whatever this parameter is set to, a promote is refused when a snippet uses `subs_filter` on a `router_type=nginx` or `router_type=envoy-gateway` Rack running the default router image, and on an Envoy Gateway Rack after `router_migration=complete` has removed nginx. See [`ingressAnnotations`](/reference/primitives/app/service#ingressannotations).
- **Snippets the router rejects:** from Rack version `3.26.3`, with this parameter `false`, a promote tests each `configuration-snippet` against the Rack's nginx router and is refused for a snippet nginx does not accept. Not every invalid snippet is caught. `--force` skips that check, which does not run on a `router_type=contour` Rack, or on an Envoy Gateway Rack once nginx is removed. See [nginx Snippets](/reference/primitives/app/service#nginx-snippets).
- **Version:** requires Rack version `3.26.1` or later and CLI version `3.26.1` or later. An older CLI rejects the parameter with `unknown parameter 'router_user_snippets_disable' for aws provider`.
- **Downgrade:** downgrading below `3.26.1` stops the check and removes the parameter with `NOTICE: removing parameters not supported by version <version>: router_user_snippets_disable` on stderr. A Rack managed through the Console keeps the stored value and applies it again on the next update to `3.26.1` or later. A self-managed Rack drops the value, so set it again after upgrading.
- **Providers:** AWS, GCP, Azure, DigitalOcean and metal. See [GCP](/configuration/rack-parameters/gcp/router_user_snippets_disable), [Azure](/configuration/rack-parameters/azure/router_user_snippets_disable) and [DigitalOcean](/configuration/rack-parameters/do/router_user_snippets_disable). On metal Racks, set it through the CLI. Local Racks do not support it.

## See Also

- [app_rack_url_disable](/configuration/rack-parameters/aws/app_rack_url_disable) for keeping the Rack API password out of App environments
- [ingressAnnotations](/reference/primitives/app/service#ingressannotations) for the annotations a Service can set
- [Ingress Router](/configuration/ingress-router) for how the router serves every App on the Rack
- [router_type](/configuration/rack-parameters/aws/router_type)
