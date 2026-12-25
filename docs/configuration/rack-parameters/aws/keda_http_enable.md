---
title: "keda_http_enable"
description: "The keda_http_enable AWS rack parameter installs the KEDA HTTP Add-on, which lets a Service scale to zero and start on the next HTTP request. Default false."
slug: keda_http_enable
url: /configuration/rack-parameters/aws/keda_http_enable
---

# keda_http_enable

## Description

The `keda_http_enable` parameter installs the [KEDA HTTP Add-on](https://github.com/kedacore/http-add-on) on the Rack. With the add-on installed, a Service with a `scale.autoscale.http` trigger in `convox.yml` scales on its HTTP requests: with `scale.min: 0` it stops when it gets no requests and starts again on the next one. See [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) for the trigger and its behavior.

The add-on needs KEDA, so the parameter takes effect only together with [`keda_enable=true`](/configuration/rack-parameters/aws/keda_enable).

> The KEDA HTTP Add-on is in beta upstream. Rack version 3.26.3 installs add-on version 0.16.1.

## Default Value

The default value is `false`. With the default the add-on is not installed, and updating a Rack to 3.26.3 changes nothing for its Services.

## Use Cases

- **Review Apps and staging environments**: stop Services nobody is calling, and start them again on the next request without any action.
- **Internal tools**: run a Service only while it is in use.
- **Scaling on requests**: add Processes by requests in progress or by request rate instead of CPU or memory.

## Setting the Parameter

Turn on KEDA and the add-on in one call:

```bash
$ convox rack params set keda_enable=true keda_http_enable=true -r rackName
Updating parameters... OK
```

On a Rack that already has `keda_enable=true`, set `keda_http_enable=true` alone. The update installs the add-on in the `keda` namespace, beside KEDA. Then add the trigger to a Service and deploy:

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        http:
          concurrency: 10
```

To turn the add-on off, remove the trigger from every Service, deploy each App, and then set the parameter to `false`:

```bash
$ convox rack params set keda_http_enable=false -r rackName
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

`convox rack params` lists stored values only, so `keda_http_enable` does not appear until you set it. `convox rack params -g scaling -r rackName` shows it with the other scaling parameters.

## Additional Information

The CLI checks a change before it starts the update:

| Change | Result |
|--------|--------|
| `keda_http_enable=true` while `keda_enable` is not `true` | Refused: `keda_http_enable=true requires keda_enable=true. Set both: convox rack params set keda_enable=true keda_http_enable=true` |
| `keda_enable=false` while `keda_http_enable` stays `true` | Refused: `keda_enable=false also turns off the KEDA HTTP add-on. Set both: convox rack params set keda_enable=false keda_http_enable=false` |
| `keda_http_enable=false`, or `router_type=contour`, while a Service still uses `scale.autoscale.http` | Refused with `services still use scale.autoscale.http: app1/web, app2/api` and what to do first. `--force` applies the change anyway |

`--force` does not skip the first two checks. After a forced `keda_http_enable=false`, Services that still use the trigger stop answering on their hostnames until their App is deployed without it. See [Turning the Add-on Off](/configuration/scaling/keda#turning-the-add-on-off).

- **Validation:** must be `true` or `false`. The parameter is not clearable: an empty value is rejected with `param 'keda_http_enable' requires an explicit value (omit to keep current)`.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first. On a Rack below `3.26.3` the parameter has no effect, and the Rack update removes it with `NOTICE: removing parameters not supported by version <version>: keda_http_enable`.
- **Console:** the Console applies the `keda_enable` check to a Console-managed Rack. The check for Services that still use the trigger runs in the CLI only, so remove the trigger from every Service before you turn the parameter off in the Console.
- **Router:** the trigger works with `router_type=nginx` and `router_type=envoy-gateway`, not with `router_type=contour`.
- **Karpenter:** on a Rack with [`karpenter_enabled=true`](/configuration/rack-parameters/aws/karpenter_enabled) the add-on runs on the system nodes, as KEDA does.
- **High availability:** the add-on's proxy runs at least two processes, or at least one on a Rack with [`high_availability=false`](/configuration/rack-parameters/aws/high_availability).
- **Downgrade:** before downgrading below `3.26.3`, follow [Downgrading Below 3.26.3](/configuration/scaling/keda#downgrading-below-3263). The downgrade removes the add-on, and a Service that still uses the trigger stops answering.
- **Providers:** AWS only. On GCP, Azure, DigitalOcean, metal and local Racks the CLI rejects the name as an unknown parameter, and a Release with `scale.autoscale.http` is refused at promote.

## See Also

- [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) for the `scale.autoscale.http` trigger
- [keda_enable](/configuration/rack-parameters/aws/keda_enable) for installing KEDA
- [Autoscaling](/configuration/scaling/autoscaling) for the other `scale.autoscale` triggers
- [router_type](/configuration/rack-parameters/aws/router_type) for the routers the trigger works with
- [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable) for how network isolation affects the trigger
