---
title: "nginx_image"
description: "The nginx_image Azure rack parameter sets a custom container image for the nginx ingress controller, defaulting to the built-in ingress-nginx controller image."
slug: nginx_image
url: /configuration/rack-parameters/azure/nginx_image
---

# nginx_image

## Description
The `nginx_image` parameter replaces the container image of the Rack's nginx router with an image you name. A Rack with `nginx_image` set keeps that exact image through every Rack update, so it does not receive the router updates and security fixes that later Rack versions ship.

The parameter applies to the nginx router only. With [`router_type=envoy-gateway`](/configuration/rack-parameters/azure/router_type) it has no effect on the Envoy Gateway proxies, and it sets the image of the nginx router for as long as nginx stays installed beside them.

## Default Value
The default value is an empty string (`""`), which uses the router image that ships with the Rack version:

| Rack version | Default router image |
|:-------------|:---------------------|
| `3.25.13` to `3.26.0` | `convox/ingress-nginx:1.15.1-1` |
| `3.26.1` and later | `convox/ingress-nginx:1.15.1-2` |

Both are Convox builds of ingress-nginx controller v1.15.1. From `3.26.1` the router's nginx also carries security fixes backported from later nginx releases. See [Ingress Router](/configuration/ingress-router#nginx-router-image).

## Use Cases
- **Private registries**: point to a copy of the default image in a registry your nodes can pull from.
- **Custom builds**: use an ingress-nginx controller image with additional modules or patches.

Setting the image to a specific version, including the current default, pins that version. Later Convox builds of the router image never reach the Rack until the parameter is cleared.

## Setting Parameters
The `nginx_image` parameter is managed internally by the Rack and is normally updated through `convox rack update`. Setting it directly without the `--force` flag returns an error:
```bash
$ convox rack params set nginx_image=registry.example.com/ingress-nginx:1.15.1 -r rackName
ERROR: param 'nginx_image' is managed internally — to update it use 'convox rack update'. Use --force to override
```

To set the parameter directly, pass the `--force` flag. The CLI still prints a warning that setting a managed parameter directly may break your Rack:
```bash
$ convox rack params set nginx_image=registry.example.com/ingress-nginx:1.15.1 --force -r rackName
Updating parameters... OK
```

## Returning to the Default Image
Clear the parameter with `--force`. The router returns to the Rack version's default image in the same update:
```bash
$ convox rack params set nginx_image= --force -r rackName
Updating parameters... OK
```

Clearing requires CLI version `3.25.13` or later. An older CLI rejects the empty value with `param 'nginx_image' requires an explicit value (omit to keep current)`.

When the stored image is an ingress-nginx controller image older than v1.13.9, v1.14.5 or v1.15.1, `convox rack update`, `convox rack params set` and `convox rack install` print a warning at the end of the update:
```text
WARNING: nginx_image pins ingress-nginx controller v1.12.0, which is older than the patched v1.13.9, v1.14.5 and v1.15.1 releases. Rack updates keep this image until nginx_image is changed or cleared with 'convox rack params set nginx_image= --force'.
```

On a Rack managed through the Console, the warning appears in the Console's update log.

## Additional Information
The image must be an ingress-nginx controller image. An incompatible image can cause routing failures.

The router's stop hook runs `/bin/sh` and `sleep` inside the router container, so the image must include both. The ingress-nginx controller images do.

From Rack version `3.26.1`, a promote is refused when a Service's `ingressAnnotations` snippet uses `subs_filter` and the router runs the default image or an upstream ingress-nginx controller image of v1.13.0 or later, neither of which supports it. Other images skip this check. On an Envoy Gateway Rack where `router_migration=complete` has removed nginx, such a promote is refused whatever `nginx_image` is set to. On `3.25.13` through `3.26.0` such a deploy succeeds and stops router configuration updates for every App. See [`ingressAnnotations`](/reference/primitives/app/service#ingressannotations).

## See Also
- [Ingress Router](/configuration/ingress-router)
- [nginx_additional_config](/configuration/rack-parameters/azure/nginx_additional_config)
- [router_user_snippets_disable](/configuration/rack-parameters/azure/router_user_snippets_disable)
