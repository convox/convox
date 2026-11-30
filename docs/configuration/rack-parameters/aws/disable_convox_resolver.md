---
title: "disable_convox_resolver"
description: "The disable_convox_resolver AWS rack parameter turns off the Convox resolver and uses the Kubernetes resolver instead, often needed with proxy_protocol."
slug: disable_convox_resolver
url: /configuration/rack-parameters/aws/disable_convox_resolver
---

# disable_convox_resolver

## Description
The `disable_convox_resolver` parameter stops pointing App pods at the Convox resolver. Pods use the cluster's Kubernetes DNS (CoreDNS) instead.

The Convox resolver answers the Rack's own hostnames from inside the Rack: router hostnames lead straight to the router, and `<service>.<app>.<rack>.local` names lead to `internal: true` Services. On a Rack with [`proxy_protocol=true`](/configuration/rack-parameters/aws/proxy_protocol), calls that reach the router this way carry no PROXY protocol header, because they never pass through the load balancer that adds it, and the router drops them. With the Kubernetes resolver, router hostnames resolve through public DNS, so those calls go through the load balancer.

| Hostname a pod calls | Convox resolver (default) | `disable_convox_resolver=true` |
|:---------------------|:--------------------------|:-------------------------------|
| router hostname: the `convox services` domain or custom `domain:` of a Service that is neither `internal: true` nor `internalRouter: true` | leads straight to the router inside the Rack | public DNS, then the load balancer. On a private Rack the call leaves through the NAT gateway, and the called Service sees the NAT gateway address as the client IP |
| `<service>.<app>.<rack>.local`, the `convox services` domain of an `internal: true` Service | resolves | **does not resolve** |
| `<service>.<rack>-<app>.svc.cluster.local` | resolves | resolves |

> Switch callers of `<service>.<app>.<rack>.local` names to `<service>.<rack>-<app>.svc.cluster.local:<port>` before you set this parameter. See [Service Discovery](/configuration/service-discovery#kubernetes-service-names).

## Default Value
The default value for `disable_convox_resolver` is `false`, meaning the Convox resolver is enabled by default.

## Use Cases
- **Proxy Protocol**: let Services on a `proxy_protocol=true` Rack call each other through router hostnames.
- **Kubernetes-Native DNS**: resolve every name through the cluster's standard DNS.

## Setting Parameters
To use the Kubernetes resolver:
```bash
$ convox rack params set disable_convox_resolver=true -r rackName
Updating parameters... OK
```

To return to the Convox resolver (default behavior):
```bash
$ convox rack params set disable_convox_resolver=false -r rackName
Updating parameters... OK
```

Either change reaches an App's Services and Timers at its next `convox deploy` or `convox releases promote`. `convox restart` keeps the earlier DNS settings. Processes started with `convox run` use the current setting. The Convox resolver keeps running, so no App loses DNS while you redeploy.

## Using It With proxy_protocol
Set the resolver first, then turn on `proxy_protocol`, as two separate updates:

1. Switch callers of `<service>.<app>.<rack>.local` names to `svc.cluster.local` names.
2. Set `disable_convox_resolver=true` and wait for the Rack update to finish:
   ```bash
   $ convox rack params set disable_convox_resolver=true -r rackName
   Updating parameters... OK
   ```
3. Run `convox deploy` or `convox releases promote` for every App on the Rack.
4. Confirm that calls between Services on the Rack still work.
5. Set `proxy_protocol=true`:
   ```bash
   $ convox rack params set proxy_protocol=true -r rackName
   Updating parameters... OK
   ```

Calling Services by their `<service>.<rack>-<app>.svc.cluster.local:<port>` names works with either resolver, with or without `proxy_protocol`, and skips the router. On a `proxy_protocol=true` Rack it is an alternative to this parameter, except for calls from another App on a Rack with [`network_policy_enable=true`](/configuration/rack-parameters/aws/network_policy_enable), which blocks them.

## Additional Information
- The parameter applies to App pods. Builds have their own setting, [build_disable_convox_resolver](/configuration/rack-parameters/aws/build_disable_convox_resolver).
- This feature requires at least Convox rack version `3.21.4`.

## See Also
- [proxy_protocol](/configuration/rack-parameters/aws/proxy_protocol)
- [build_disable_convox_resolver](/configuration/rack-parameters/aws/build_disable_convox_resolver)
- [Service Discovery](/configuration/service-discovery)
