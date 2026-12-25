---
title: "nginx_additional_config"
description: "The nginx_additional_config GCP rack parameter passes extra key-value pairs to the nginx ingress controller ConfigMap of the Rack router."
slug: nginx_additional_config
url: /configuration/rack-parameters/gcp/nginx_additional_config
---

# nginx_additional_config

## Description
The `nginx_additional_config` parameter passes additional key-value configuration pairs to the nginx ingress controller's ConfigMap. GCP Racks route traffic through the nginx ingress controller by default. Available since Rack version 3.23.1.

The parameter applies to the nginx router. With [`router_type=envoy-gateway`](/configuration/rack-parameters/gcp/router_type), Envoy Gateway does not apply it, and while it is set traffic does not move from nginx to Envoy Gateway by itself. See [Envoy Gateway](#envoy-gateway).

## Default Value
The default value is an empty string (`""`).

## Use Cases
- **Custom Timeouts**: Set custom proxy read/write timeouts for slow upstream Services.
- **Rate Limiting**: Configure request rate limiting at the ingress level.
- **Custom Headers**: Add or modify HTTP headers in the nginx configuration.
- **Buffering**: Adjust proxy buffering settings for specific workloads.

## Setting Parameters
The value is a comma-separated list of `key=value` pairs. It can be provided as plain text or base64-encoded:
```bash
$ convox rack params set nginx_additional_config=proxy-read-timeout=300,proxy-send-timeout=300 -r rackName
Updating parameters... OK
```

Each `convox rack params set` replaces the whole value, so include the keys already set when you add one. To remove all custom entries, set the parameter to an empty value:
```bash
$ convox rack params set nginx_additional_config= -r rackName
Updating parameters... OK
```

A value that contains spaces or semicolons needs shell quoting. For example, from Rack version `3.26.1` the nginx router refuses requests with more than 1000 header lines, and an `http-snippet` raises that limit (see [Ingress Router](/configuration/ingress-router#request-header-limit)):
```bash
$ convox rack params set 'nginx_additional_config=http-snippet=max_headers 2000;' -r rackName
Updating parameters... OK
```

## Additional Information
The configuration pairs are merged into the `nginx-configuration` ConfigMap that the nginx ingress controller reads. Because the value is parsed by splitting on commas and equals signs, individual keys and values cannot contain commas or additional equals signs. Refer to the [nginx ingress controller documentation](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/configmap/) for available configuration options.

Pairs you provide take precedence over the ConfigMap entries the Rack manages by default:

| Key | Convox value | Effect |
|:----|:-------------|:-------|
| `proxy-body-size` | `0` | no limit on the request body size |
| `worker-shutdown-timeout` | `540s` | from Rack version `3.26.1`, how long open connections have to finish after a router pod stops or the router reloads its configuration. A value above `580s` gives no extra time, because the router pod is stopped 600 seconds after it is told to stop. See [Ingress Router](/configuration/ingress-router#open-connections-when-a-router-pod-stops) |

### Envoy Gateway

With `router_type=envoy-gateway` (Rack version `3.26.3` or later), Envoy Gateway applies none of the entries in `nginx_additional_config`, the keys described on this page included. While the parameter is set:

| Where | What you see |
|:------|:-------------|
| every `convox rack params set` | `WARNING: nginx_additional_config is not applied by envoy-gateway. Traffic does not switch while it is set, unless router_migration=force` |
| `convox rack`, under `Router Status` | the blocked item `rack: nginx_additional_config is not applied by envoy-gateway` |

A Rack that has not moved yet keeps its traffic on nginx, where the entries still apply. To move it to Envoy Gateway, clear the parameter, or set [`router_migration=force`](/configuration/rack-parameters/gcp/router_migration) to move without the entries. On a Rack that Envoy Gateway already serves, setting the parameter does not return traffic to nginx, and the entries have no effect. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [Rack Parameters](/configuration/rack-parameters)
- [Ingress Router](/configuration/ingress-router)
- [router_type](/configuration/rack-parameters/gcp/router_type)
- [router_migration](/configuration/rack-parameters/gcp/router_migration)
- [nginx_additional_config (Azure)](/configuration/rack-parameters/azure/nginx_additional_config)
