---
title: "ssl_protocols"
description: "The ssl_protocols Azure rack parameter sets which SSL/TLS protocol versions the Rack router accepts, defaulting to empty so the router applies its defaults."
slug: ssl_protocols
url: /configuration/rack-parameters/azure/ssl_protocols
---

# ssl_protocols

## Description
The `ssl_protocols` parameter specifies which SSL/TLS protocol versions the Rack's router should accept. This allows you to control the minimum and maximum TLS versions for HTTPS connections.

How the value is applied depends on [router_type](/configuration/rack-parameters/azure/router_type):

| `router_type` | `ssl_protocols` |
|:--------------|:----------------|
| `nginx` | passed to the nginx ingress controller as its protocol list |
| `envoy-gateway` | the lowest and the highest version in the value become the minimum and maximum TLS version. See [Envoy Gateway](#envoy-gateway) |

## Default Value
The default value is an empty string (`""`). With an empty value the nginx router uses the nginx default protocols, `TLSv1.2 TLSv1.3`, and Envoy Gateway accepts TLS 1.2 and TLS 1.3 as well.

## Use Cases
- **Security Compliance**: Enforce TLS 1.2+ to meet compliance standards.
- **Legacy Support**: Allow older TLS versions if needed for backward compatibility.
- **Hardening**: Disable older protocols like TLS 1.0 and 1.1 to reduce attack surface.

## Setting Parameters
To set the `ssl_protocols` parameter, use the following command:
```bash
$ convox rack params set ssl_protocols='TLSv1.2 TLSv1.3' -r rackName
Updating parameters... OK
```

To return to the router's default protocols, clear the value:
```bash
$ convox rack params set ssl_protocols= -r rackName
Updating parameters... OK
```

## Additional Information
On the nginx router the value is passed directly to the nginx `ssl-protocols` configuration directive. Common values include `TLSv1.2`, `TLSv1.3`, or `TLSv1.2 TLSv1.3`. They must be separated by spaces.

### Envoy Gateway

With `router_type=envoy-gateway` (Rack version `3.26.3` or later), Envoy Gateway reads the names `TLSv1`, `TLSv1.1`, `TLSv1.2` and `TLSv1.3`, written exactly as shown.

| Value | Envoy Gateway accepts |
|:------|:----------------------|
| `TLSv1.2 TLSv1.3` | TLS 1.2 and 1.3 |
| `TLSv1.3` | TLS 1.3 only. [ssl_ciphers](/configuration/rack-parameters/azure/ssl_ciphers) is then not applied |
| `TLSv1 TLSv1.3` | TLS 1.0 to 1.3. The value sets a range, so the versions between the lowest and the highest are accepted too |

Any other name is ignored, and `convox rack` shows `warning: rack: ssl_protocols <name> is not supported by envoy-gateway and is ignored` under `Router Status`. The warning does not hold the move to Envoy Gateway. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [ssl_ciphers](/configuration/rack-parameters/azure/ssl_ciphers)
- [router_type](/configuration/rack-parameters/azure/router_type)
- [Ingress Router](/configuration/ingress-router)
