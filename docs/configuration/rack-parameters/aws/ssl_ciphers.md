---
title: "ssl_ciphers"
description: "The ssl_ciphers AWS rack parameter sets the colon-separated SSL ciphers the Rack router offers, defaulting to empty so the router applies its own list."
slug: ssl_ciphers
url: /configuration/rack-parameters/aws/ssl_ciphers
---

# ssl_ciphers

## Description
The `ssl_ciphers` parameter specifies the SSL ciphers the Rack's router offers to clients, on the public router and on the internal router. They must be separated by colons.

How the value is applied depends on [router_type](/configuration/rack-parameters/aws/router_type):

| `router_type` | `ssl_ciphers` |
|:--------------|:--------------|
| `nginx` | passed to [nginx](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_ciphers) as its cipher list |
| `envoy-gateway` | the names Envoy Gateway supports become its cipher list. Other names are left out, and while the value holds one, traffic does not move from nginx to Envoy Gateway by itself. See [Envoy Gateway](#envoy-gateway) |
| `contour` | not applied. The CLI prints `WARNING: custom ssl_ciphers are not applied when router_type=contour. Envoy uses its built-in cipher suite.` |

## Default Value
The default value for `ssl_ciphers` is an empty string. With an empty value the nginx router uses its default ciphers:
```text
ECDHE-ECDSA-AES128-GCM-SHA256
ECDHE-RSA-AES128-GCM-SHA256
ECDHE-ECDSA-AES256-GCM-SHA384
ECDHE-RSA-AES256-GCM-SHA384
ECDHE-ECDSA-CHACHA20-POLY1305
ECDHE-RSA-CHACHA20-POLY1305
DHE-RSA-AES128-GCM-SHA256
DHE-RSA-AES256-GCM-SHA384
```
With an empty value Envoy Gateway uses its own default list.

## Use Cases
- **Security Compliance**: Specify custom SSL ciphers to comply with organizational security policies or regulatory requirements.
- **Performance Optimization**: Choose ciphers that provide the best performance for your specific use case.

## Setting Parameters
To set the `ssl_ciphers` parameter, use the following command:
```bash
$ convox rack params set ssl_ciphers=ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384 -r rackName
Updating parameters... OK
```

To return to the router's default list, clear the value:
```bash
$ convox rack params set ssl_ciphers= -r rackName
Updating parameters... OK
```

## Additional Information
For the cipher strings nginx accepts, refer to the [nginx documentation](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_ciphers).

### Envoy Gateway

With `router_type=envoy-gateway` (Rack version `3.26.3` or later), Envoy Gateway supports these names, written exactly as shown:
```text
ECDHE-ECDSA-AES128-GCM-SHA256
ECDHE-RSA-AES128-GCM-SHA256
ECDHE-ECDSA-AES256-GCM-SHA384
ECDHE-RSA-AES256-GCM-SHA384
ECDHE-ECDSA-CHACHA20-POLY1305
ECDHE-RSA-CHACHA20-POLY1305
ECDHE-ECDSA-AES128-SHA
ECDHE-RSA-AES128-SHA
AES128-GCM-SHA256
AES128-SHA
ECDHE-ECDSA-AES256-SHA
ECDHE-RSA-AES256-SHA
AES256-GCM-SHA384
AES256-SHA
```

Envoy Gateway offers the supported names in the value, and its own default list when the value holds none. The list covers TLS 1.2 and earlier, and it is not applied when [ssl_protocols](/configuration/rack-parameters/aws/ssl_protocols) allows only `TLSv1.3`.

Any other name is left out, including the two `DHE-` ciphers in the nginx default list above. While the value holds an unsupported name:

| Where | What you see |
|:------|:-------------|
| every `convox rack params set` | `WARNING: ssl_ciphers not supported by envoy-gateway are left out: <names>. Traffic does not switch while any of them is set, unless router_migration=force`, with the names separated by colons |
| `convox rack`, under `Router Status` | one blocked item for each name: `rack: ssl_ciphers <name> is not supported by envoy-gateway` |

To move the Rack to Envoy Gateway, remove the unsupported names from the value, or set [`router_migration=force`](/configuration/rack-parameters/aws/router_migration) to move with the supported names only. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [ssl_protocols](/configuration/rack-parameters/aws/ssl_protocols)
- [router_type](/configuration/rack-parameters/aws/router_type)
- [router_migration](/configuration/rack-parameters/aws/router_migration)
- [Ingress Router](/configuration/ingress-router)
