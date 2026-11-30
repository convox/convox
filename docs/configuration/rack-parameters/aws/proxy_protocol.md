---
title: "proxy_protocol"
description: "The proxy_protocol AWS rack parameter enables PROXY protocol on the router's load balancer so the router sees each client's address, defaulting to false."
slug: proxy_protocol
url: /configuration/rack-parameters/aws/proxy_protocol
---

# proxy_protocol

## Description
The `proxy_protocol` parameter turns on the PROXY protocol between the Rack's public load balancer and the router. The load balancer adds a PROXY protocol header carrying the client's address to each connection, and the router uses that address as the client IP. It checks the address against a Service's `whitelist`, writes it to the router access log, and sends it to Apps in the `X-Real-IP` and `X-Forwarded-For` request headers.

The parameter does not apply to the [internal_router](/configuration/rack-parameters/aws/internal_router).

## Default Value
The default value for `proxy_protocol` is `false`.

## Use Cases
- **Client IP Tracking**: give Apps the original client address instead of an address inside the cluster.
- **IP Whitelisting**: restrict a Service with `whitelist` by the client's real address.
- **Logging and Analytics**: record the client's source address in router and App logs.

## Setting Parameters
Before turning the parameter on, move calls between Services on the Rack off router hostnames. See [Calls Between Services on the Rack](#calls-between-services-on-the-rack).

```bash
$ convox rack params set proxy_protocol=true -r rackName
Updating parameters... OK
```

Changing the parameter interrupts traffic for 5 to 10 minutes while the load balancer configuration is updated.

## Client IP
With `proxy_protocol=true`, the nginx router uses the PROXY protocol source address as the client IP, whether or not `use-forwarded-headers` is set in [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config). Behind a CDN or another proxy that fronts the Rack, that address is the proxy's edge address.

| Configuration | Client IP the router uses |
|:--------------|:--------------------------|
| `proxy_protocol=true` | the PROXY protocol source address |
| `proxy_protocol=true` and `use-forwarded-headers=true` | the PROXY protocol source address. The router still trusts `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Forwarded-Port`, but not `X-Forwarded-For` |
| `proxy_protocol=false` and `use-forwarded-headers=true` | the request's `X-Forwarded-For` |

From Rack version `3.25.13`, with both `proxy_protocol=true` and `use-forwarded-headers=true`, Apps can receive a request header named `proxy_protocol` that carries the client's `X-Forwarded-For`. It is absent when the client sends no `X-Forwarded-For`. Many App servers drop header names that contain underscores. A server configured to reject them, such as Envoy with `headers_with_underscores_action: REJECT_REQUEST` or gunicorn with `header_map=refuse` (neither is a default), answers those requests with 400.

To take the client IP from `X-Forwarded-For` instead, see `forwarded-for-proxy-protocol-header` in [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config#forwarded-headers).

## Calls Between Services on the Rack
With `proxy_protocol=true`, a call from a pod on the Rack to a hostname on the Rack's router fails. That covers the `convox services` domain and the custom `domain:` of any Service that is neither `internal: true` nor `internalRouter: true`. Inside the Rack those hostnames lead straight to the router, so the connection never passes through the load balancer that adds the PROXY protocol header. The router drops it, and on the nginx router `convox rack logs` shows a `broken header` error `while reading PROXY protocol`. Hostnames of `internalRouter: true` Services lead to the internal router, which does not use the PROXY protocol, and keep working.

| Hostname a pod calls | `proxy_protocol=true` | `proxy_protocol=true` and `disable_convox_resolver=true` |
|:---------------------|:----------------------|:---------------------------------------------------------|
| router hostname: the `convox services` domain or custom `domain:` of a Service that is neither `internal: true` nor `internalRouter: true` | fails | works, through public DNS and the load balancer. On a private Rack the call leaves through the NAT gateway, and the called Service sees the NAT gateway address as the client IP |
| `<service>.<app>.<rack>.local`, the `convox services` domain of an `internal: true` Service | works, except from another App on a Rack with `network_policy_enable=true` | does not resolve |
| `<service>.<rack>-<app>.svc.cluster.local:<port>` | works, except from another App on a Rack with `network_policy_enable=true` | works, with the same exception |

Use one of these:

- **Kubernetes Service names (preferred):** point callers at `<service>.<rack>-<app>.svc.cluster.local:<port>`, which reaches the Service on its own port and skips the router. With [`network_policy_enable=true`](/configuration/rack-parameters/aws/network_policy_enable), a call to this name from another App is blocked; use the Kubernetes resolver for those calls. See [Service Discovery](/configuration/service-discovery#kubernetes-service-names).
- **Kubernetes resolver:** set [`disable_convox_resolver=true`](/configuration/rack-parameters/aws/disable_convox_resolver) and redeploy every App before you turn `proxy_protocol` on. Move callers of `<service>.<app>.<rack>.local` names to `svc.cluster.local` names first.

## Additional Information
- With `proxy_protocol=true`, [`convox rack audit`](/reference/cli/rack#rack-audit) records the caller's address in each record's `ip` field.
- The client IP behavior above applies to the nginx router. On a Rack with [`router_type=contour`](/configuration/rack-parameters/aws/router_type), traffic goes through Envoy and the `nginx_additional_config` keys above do not apply.

## See Also
- [disable_convox_resolver](/configuration/rack-parameters/aws/disable_convox_resolver)
- [nginx_additional_config](/configuration/rack-parameters/aws/nginx_additional_config)
- [internal_router](/configuration/rack-parameters/aws/internal_router)
- [Service Discovery](/configuration/service-discovery)
- [Ingress Router](/configuration/ingress-router)
