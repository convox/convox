---
title: "nginx_additional_config"
description: "The nginx_additional_config AWS rack parameter passes extra key-value pairs to the nginx ingress controller ConfigMap of the Rack router."
slug: nginx_additional_config
url: /configuration/rack-parameters/aws/nginx_additional_config
---

# nginx_additional_config

## Description
The `nginx_additional_config` parameter passes additional key-value configuration pairs to the nginx ingress controller's ConfigMap. This provides fine-grained control over nginx behavior beyond the standard Rack parameters.

This parameter applies to the nginx router, the default for AWS Racks. What it does depends on [router_type](/configuration/rack-parameters/aws/router_type):

| `router_type` | `nginx_additional_config` |
|:--------------|:--------------------------|
| `nginx` | applied to the public router |
| `envoy-gateway` | not applied by Envoy Gateway. While it is set, traffic does not move from nginx to Envoy Gateway by itself. See [Envoy Gateway](#envoy-gateway) |
| `contour` | no effect. The CLI prints `WARNING: nginx_additional_config has no effect when router_type=contour` |

## Default Value
The default value is an empty string (`""`).

## Use Cases
- **Custom Timeouts**: Set custom proxy read/write timeouts.
- **Rate Limiting**: Configure request rate limiting at the ingress level.
- **Custom Headers**: Add or modify HTTP headers in the nginx configuration.
- **Buffering**: Adjust proxy buffering settings for specific workloads.

## Setting Parameters
The value is a comma-separated list of `key=value` pairs. It can be provided as plain text or base64-encoded. Base64 encoding avoids shell quoting issues when the configuration string contains special characters.

```bash
$ convox rack params set nginx_additional_config=proxy-read-timeout=300,proxy-send-timeout=300 -r rackName
Updating parameters... OK
```

Keys and values must not themselves contain commas or equals signs, because the Rack splits the string on those characters. Base64 encoding does not lift this restriction since the value is decoded before it is split.

To remove all custom entries and return to the default nginx configuration, set the parameter to an empty value:

```bash
$ convox rack params set nginx_additional_config= -r rackName
Updating parameters... OK
```

Each `convox rack params set` replaces the whole value, so include the keys already set when you add one.

A value that contains spaces or semicolons needs shell quoting. For example, from Rack version `3.26.1` the nginx router refuses requests with more than 1000 header lines, and an `http-snippet` raises that limit (see [Ingress Router](/configuration/ingress-router#request-header-limit)):

```bash
$ convox rack params set 'nginx_additional_config=http-snippet=max_headers 2000;' -r rackName
Updating parameters... OK
```

## Additional Information
This parameter is available since Rack version `3.23.1`.

The configuration pairs are merged into the `nginx-configuration` ConfigMap consumed by the nginx ingress controller. If a supplied key matches a setting Convox already manages, the supplied value takes precedence, so override managed keys with care. Managed keys include:

| Key | Convox value | Effect |
|:----|:-------------|:-------|
| `proxy-body-size` | `0` | no limit on the request body size |
| `worker-shutdown-timeout` | `540s` | from Rack version `3.26.1`, how long open connections have to finish after a router pod stops or the router reloads its configuration. A value above `580s` gives no extra time, because the router pod is stopped 600 seconds after it is told to stop. See [Ingress Router](/configuration/ingress-router#open-connections-when-a-router-pod-stops) |
| `forwarded-for-proxy-protocol-header` | `proxy_protocol` | from Rack version `3.25.13`, keeps the PROXY protocol address as the client IP. See below |

The entries apply to the public router only. The internal router reads a separate ConfigMap (`nginx-internal-configuration`) that does not receive these entries; it always uses `worker-shutdown-timeout` `540s`.

### Forwarded Headers

`use-forwarded-headers=true` makes the router trust the `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Forwarded-Port` headers a request carries, the usual setting behind a proxy or CDN that terminates TLS in front of the Rack. Without [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol), the request's `X-Forwarded-For` also decides the client IP. With `proxy_protocol=true`, the client IP stays the PROXY protocol source address and `X-Forwarded-For` is not used for it. See [proxy_protocol](/configuration/rack-parameters/aws/proxy_protocol#client-ip).

Convox sets `forwarded-for-proxy-protocol-header` to `proxy_protocol`. The value is not a request header name: it tells nginx to take the client IP from the PROXY protocol header that the load balancer adds to each connection. A value for the key in `nginx_additional_config`, such as `forwarded-for-proxy-protocol-header=X-Forwarded-For-Proxy-Protocol`, replaces Convox's and gives ingress-nginx's own behavior when `proxy_protocol` and `use-forwarded-headers` are both on: when the PROXY address is inside `proxy-real-ip-cidr` (default `0.0.0.0/0`, so always), the client IP comes from the request's `X-Forwarded-For`, which a client can set, and a request without one shows as a node address. Set it only on a Rack behind a proxy that always sets `X-Forwarded-For`.

From Rack version `3.25.13`, when a request carries an `X-Forwarded-Host` header and `use-forwarded-headers` is not set, the App also receives that client-supplied value in `X-Original-Forwarded-Host`.

Refer to the [nginx ingress controller documentation](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/configmap/) for available configuration options.

### Envoy Gateway

With `router_type=envoy-gateway` (Rack version `3.26.3` or later), Envoy Gateway applies none of the entries in `nginx_additional_config`, the keys described on this page included. While the parameter is set:

| Where | What you see |
|:------|:-------------|
| every `convox rack params set` | `WARNING: nginx_additional_config is not applied by envoy-gateway. Traffic does not switch while it is set, unless router_migration=force` |
| `convox rack`, under `Router Status` | the blocked item `rack: nginx_additional_config is not applied by envoy-gateway` |

A Rack that has not moved yet keeps its traffic on nginx, where the entries still apply. To move it to Envoy Gateway, clear the parameter, or set [`router_migration=force`](/configuration/rack-parameters/aws/router_migration) to move without the entries. On a Rack that Envoy Gateway already serves, setting the parameter does not return traffic to nginx, and the entries have no effect. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [router_type](/configuration/rack-parameters/aws/router_type)
- [router_migration](/configuration/rack-parameters/aws/router_migration)
- [proxy_protocol](/configuration/rack-parameters/aws/proxy_protocol)
- [Ingress Router](/configuration/ingress-router)
- [ssl_ciphers](/configuration/rack-parameters/aws/ssl_ciphers)
- [ssl_protocols](/configuration/rack-parameters/aws/ssl_protocols)
