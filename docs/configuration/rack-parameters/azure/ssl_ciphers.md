---
title: "ssl_ciphers"
description: "The ssl_ciphers Azure rack parameter sets the SSL/TLS cipher suites the Rack router offers for HTTPS, defaulting to empty so the router applies its own list."
slug: ssl_ciphers
url: /configuration/rack-parameters/azure/ssl_ciphers
---

# ssl_ciphers

## Description
The `ssl_ciphers` parameter specifies the SSL/TLS cipher suites that the Rack's router offers, as names separated by colons. This allows you to control which ciphers are available for HTTPS connections.

How the value is applied depends on [router_type](/configuration/rack-parameters/azure/router_type):

| `router_type` | `ssl_ciphers` |
|:--------------|:--------------|
| `nginx` | passed to the nginx ingress controller as its cipher list |
| `envoy-gateway` | the names Envoy Gateway supports become its cipher list. Other names are left out, and while the value holds one, traffic does not move from nginx to Envoy Gateway by itself. See [Envoy Gateway](#envoy-gateway) |

## Default Value
The default value is an empty string (`""`). With an empty value the nginx router uses the nginx default cipher suite, and Envoy Gateway uses its own default list.

## Use Cases
- **Security Compliance**: Restrict ciphers to meet PCI DSS, HIPAA, or other compliance requirements.
- **Vulnerability Mitigation**: Disable weak ciphers to protect against known attacks.
- **Performance**: Prioritize faster cipher suites for improved TLS handshake performance.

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
On the nginx router the value is passed directly to the nginx `ssl-ciphers` configuration directive. Refer to the [nginx documentation](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_ciphers) for supported cipher strings.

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

Envoy Gateway offers the supported names in the value, and its own default list when the value holds none. The list covers TLS 1.2 and earlier, and it is not applied when [ssl_protocols](/configuration/rack-parameters/azure/ssl_protocols) allows only `TLSv1.3`.

Any other name is left out, the `DHE-` ciphers for example. While the value holds an unsupported name:

| Where | What you see |
|:------|:-------------|
| every `convox rack params set` | `WARNING: ssl_ciphers not supported by envoy-gateway are left out: <names>. Traffic does not switch while any of them is set, unless router_migration=force`, with the names separated by colons |
| `convox rack`, under `Router Status` | one blocked item for each name: `rack: ssl_ciphers <name> is not supported by envoy-gateway` |

To move the Rack to Envoy Gateway, remove the unsupported names from the value, or set [`router_migration=force`](/configuration/rack-parameters/azure/router_migration) to move with the supported names only. See [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway).

## See Also
- [ssl_protocols](/configuration/rack-parameters/azure/ssl_protocols)
- [router_type](/configuration/rack-parameters/azure/router_type)
- [router_migration](/configuration/rack-parameters/azure/router_migration)
- [Ingress Router](/configuration/ingress-router)
