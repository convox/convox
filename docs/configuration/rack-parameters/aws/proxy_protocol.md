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
On a Rack before version `3.26.2`, move calls between Services on the Rack off router hostnames before you turn the parameter on. From Rack version `3.26.2` those calls keep working. See [Calls Between Services on the Rack](#calls-between-services-on-the-rack).

```bash
$ convox rack params set proxy_protocol=true -r rackName
Updating parameters... OK
```

Changing the parameter interrupts traffic. For how long depends on [`router_type`](/configuration/rack-parameters/aws/router_type):

| `router_type` | Changing `proxy_protocol` | CLI warning |
|:--------------|:--------------------------|:------------|
| `nginx` | interrupts traffic for 5 to 10 minutes while the load balancer configuration is updated | none |
| `envoy-gateway` | interrupts new connections for up to about a minute, because the load balancer and Envoy Gateway apply the change at different moments | `WARNING: Changing proxy_protocol while router_type=envoy-gateway interrupts new connections briefly: the load balancer and Envoy Gateway apply it at different moments. Plan this change during a maintenance window.` |
| `contour` | interrupts traffic for several minutes while the Envoy pods are replaced. Redeploy every App that uses `whitelist` afterwards | `WARNING: Changing proxy_protocol while router_type=contour causes a traffic interruption of several minutes during the Envoy DaemonSet rollout. Plan this change during a maintenance window.` then `All apps with IP whitelisting must be redeployed after the change.` |

Change `proxy_protocol` in its own `convox rack params set` call, not together with `router_type`, and let that update finish before you change `router_type`. When both change in one call, connections reset while the load balancer and the serving router disagree about the PROXY protocol header.

## Client IP
With `proxy_protocol=true`, the nginx router uses the PROXY protocol source address as the client IP, whether or not `use-forwarded-headers` is set in [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config). Behind a CDN or another proxy that fronts the Rack, that address is the proxy's edge address.

| Configuration | Client IP the router uses |
|:--------------|:--------------------------|
| `proxy_protocol=true` | the PROXY protocol source address |
| `proxy_protocol=true` and `use-forwarded-headers=true` | the PROXY protocol source address. The router still trusts `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Forwarded-Port`, but not `X-Forwarded-For` |
| `proxy_protocol=false` and `use-forwarded-headers=true` | the request's `X-Forwarded-For` |

From Rack version `3.25.13`, with both `proxy_protocol=true` and `use-forwarded-headers=true`, Apps can receive a request header named `proxy_protocol` that carries the client's `X-Forwarded-For`. It is absent when the client sends no `X-Forwarded-For`. Many App servers drop header names that contain underscores. A server configured to reject them, such as Envoy with `headers_with_underscores_action: REJECT_REQUEST` or gunicorn with `header_map=refuse` (neither is a default), answers those requests with 400.

To take the client IP from `X-Forwarded-For` instead, see `forwarded-for-proxy-protocol-header` in [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config#forwarded-headers).

On a Rack with `router_type=envoy-gateway`, the public Envoy Gateway router reads the PROXY protocol header the same way: with `proxy_protocol=true` the client IP is the PROXY protocol source address, and without it a node address. Envoy Gateway does not apply `nginx_additional_config`, so `use-forwarded-headers` and `forwarded-for-proxy-protocol-header` have no effect there.

## Calls Between Services on the Rack
From Rack version `3.26.2`, a pod on a `proxy_protocol=true` Rack can call a Service through its router hostname: the `convox services` domain or the custom `domain:` of a Service that is neither `internal: true` nor `internalRouter: true`. On such a Rack the Convox resolver sends lookups of those hostnames to public DNS instead of answering with the router's address inside the cluster, so the call leaves the cluster and comes back in through the load balancer, which adds the PROXY protocol header. This covers Services, Timers, `convox run` Processes, Builds and the Rack API. It takes effect when the Rack updates to `3.26.2`, with no App redeploy.

Before `3.26.2`, those hostnames lead straight to the router inside the Rack, so the connection never passes through the load balancer. The router drops it, and on the nginx router `convox rack logs` shows a `broken header` error `while reading PROXY protocol`. A downgrade below `3.26.2` brings this back. Hostnames of `internalRouter: true` Services lead to the internal router, which does not use the PROXY protocol, and work on every version.

| Hostname a pod calls, `proxy_protocol=true` | From Rack version `3.26.2` | Before `3.26.2` | `disable_convox_resolver=true` |
|:--------------------------------------------|:---------------------------|:----------------|:-------------------------------|
| router hostname: the `convox services` domain or custom `domain:` of a Service that is neither `internal: true` nor `internalRouter: true` | works, through public DNS and the load balancer | fails | works, through public DNS and the load balancer |
| `<service>.<app>.<rack>.local`, the `convox services` domain of an `internal: true` Service | works, except from another App on a Rack with `network_policy_enable=true` | same as `3.26.2` | does not resolve |
| hostname of an `internalRouter: true` Service | works, through the internal router | works | works |
| `<service>.<rack>-<app>.svc.cluster.local:<port>` | works, except from another App on a Rack with `network_policy_enable=true` | same as `3.26.2` | works, with the same exception |

`disable_convox_resolver` applies to App pods only. The Rack API always uses the Convox resolver.

Calls through router hostnames go out and back in through the load balancer:

- On a private Rack the call leaves through the NAT gateway, so the called Service sees a NAT gateway address as the client IP, and a `whitelist:` on that Service checks that address. If a downstream Service needs the original client address, forward it in a header of your own.
- With a Rack [`whitelist`](/configuration/load-balancers#restricting-access) or [`nlb_security_group`](/configuration/rack-parameters/aws/nlb_security_group) set, the load balancer must admit the NAT gateway addresses on ports 80 and 443, or these calls time out.
- A custom `domain:` is reached wherever its public DNS points. A domain that does not point at this Rack's load balancer does not reach this Rack from inside it.
- An in-Rack client that sends its own PROXY protocol header to a router hostname must stop sending it: the load balancer adds one.
- After `proxy_protocol` is turned on, or the Rack updates to `3.26.2`, a process that caches DNS answers keeps the router's in-cluster address for up to an hour, until it looks the name up again. Restart it.
- These calls share the NAT gateway's limit of 55,000 simultaneous connections to each destination address.

To keep a call inside the cluster, point the caller at `<service>.<rack>-<app>.svc.cluster.local:<port>`, which reaches the Service on its own port and skips the router and the load balancer. With [`network_policy_enable=true`](/configuration/rack-parameters/aws/network_policy_enable), a call to this name from another App is blocked. See [Service Discovery](/configuration/service-discovery#kubernetes-service-names).

### Racks Before 3.26.2

On a `proxy_protocol=true` Rack before version `3.26.2`, calls through router hostnames need one of these:

- **Kubernetes Service names (preferred):** point callers at `<service>.<rack>-<app>.svc.cluster.local:<port>`, as above. For calls from another App on a Rack with `network_policy_enable=true`, use the Kubernetes resolver.
- **Kubernetes resolver:** set [`disable_convox_resolver=true`](/configuration/rack-parameters/aws/disable_convox_resolver) and redeploy every App before you turn `proxy_protocol` on. Move callers of `<service>.<app>.<rack>.local` names to `svc.cluster.local` names first.

## Additional Information
- With `proxy_protocol=true`, [`convox rack audit`](/reference/cli/rack#rack-audit) records the caller's address in each record's `ip` field.
- From Rack version `3.26.2`, a [webhook](/configuration/webhooks#receiver-addresses) receiver on a hostname of the same Rack, other than an `internalRouter: true` Service, passes the Rack's URL check on a `proxy_protocol=true` Rack.
- On a Rack with [`router_type=contour`](/configuration/rack-parameters/aws/router_type), traffic goes through Envoy and the `nginx_additional_config` keys above do not apply.

## See Also
- [disable_convox_resolver](/configuration/rack-parameters/aws/disable_convox_resolver)
- [nginx_additional_config](/configuration/rack-parameters/aws/nginx_additional_config)
- [internal_router](/configuration/rack-parameters/aws/internal_router)
- [router_type](/configuration/rack-parameters/aws/router_type)
- [Service Discovery](/configuration/service-discovery)
- [Ingress Router](/configuration/ingress-router)
