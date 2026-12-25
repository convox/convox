---
title: "ssl_protocols"
description: "The ssl_protocols AWS rack parameter sets the space-separated SSL protocols the Rack router accepts, defaulting to empty for TLSv1.2 and TLSv1.3."
slug: ssl_protocols
url: /configuration/rack-parameters/aws/ssl_protocols
---

# ssl_protocols

## Description
The `ssl_protocols` parameter specifies the SSL protocols the Rack's router accepts (e.g. **TLSv1.2 TLSv1.3**), on the public router and on the internal router. They must be separated by spaces.

How the value is applied depends on [router_type](/configuration/rack-parameters/aws/router_type):

| `router_type` | `ssl_protocols` |
|:--------------|:----------------|
| `nginx` | passed to [nginx](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_protocols) as its protocol list |
| `envoy-gateway` | the lowest and the highest version in the value become the minimum and maximum TLS version. See [Envoy Gateway](#envoy-gateway) |
| `contour` | not applied: Envoy accepts TLS 1.2 and later. For a value other than `TLSv1.2 TLSv1.3`, the CLI prints `WARNING: custom ssl_protocols are not applied when router_type=contour. Envoy uses TLS 1.2 minimum.` |

## Default Value
The default value for `ssl_protocols` is an empty string. With an empty value the nginx router uses its default protocols, `TLSv1.2 TLSv1.3`, and Envoy Gateway accepts TLS 1.2 and TLS 1.3 as well.

## Use Cases
- **Security Compliance**: Specify custom SSL protocols to comply with organizational security policies or regulatory requirements.
- **Compatibility**: Choose protocols that ensure compatibility with clients and systems interacting with your application.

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
For the protocol names nginx accepts, refer to the [nginx documentation](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_protocols).

### Envoy Gateway

With `router_type=envoy-gateway` (Rack version `3.26.3` or later), Envoy Gateway reads the names `TLSv1`, `TLSv1.1`, `TLSv1.2` and `TLSv1.3`, written exactly as shown.

| Value | Envoy Gateway accepts |
|:------|:----------------------|
| `TLSv1.2 TLSv1.3` | TLS 1.2 and 1.3 |
| `TLSv1.3` | TLS 1.3 only. [ssl_ciphers](/configuration/rack-parameters/aws/ssl_ciphers) is then not applied |
| `TLSv1 TLSv1.3` | TLS 1.0 to 1.3. The value sets a range, so the versions between the lowest and the highest are accepted too |

Any other name is ignored, and `convox rack` shows `warning: rack: ssl_protocols <name> is not supported by envoy-gateway and is ignored` under `Router Status`. The warning does not hold the move to Envoy Gateway. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [ssl_ciphers](/configuration/rack-parameters/aws/ssl_ciphers)
- [router_type](/configuration/rack-parameters/aws/router_type)
- [Ingress Router](/configuration/ingress-router)
