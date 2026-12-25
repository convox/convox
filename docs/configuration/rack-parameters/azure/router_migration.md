---
title: "router_migration"
description: "The router_migration Azure rack parameter controls how a Rack with router_type=envoy-gateway moves its traffic from nginx to Envoy Gateway."
slug: router_migration
url: /configuration/rack-parameters/azure/router_migration
---

# router_migration

## Description

The `router_migration` parameter controls how a Rack moves its traffic from nginx to Envoy Gateway. It has an effect only while [`router_type=envoy-gateway`](/configuration/rack-parameters/azure/router_type).

| Value | Effect |
|:------|:-------|
| `auto` | The Rack installs Envoy Gateway beside nginx and builds every route. Traffic moves when every route is ready and nothing is blocked. nginx stays installed as a standby |
| `hold` | As `auto`, but traffic stays on nginx. Use it to read `convox rack` before the move. Set after the move, it moves nothing back |
| `force` | Traffic moves even with blocked items or routes Envoy Gateway has not accepted. The Rack still waits for the controller and the proxies to run, for every route to be built, and for a successful test request through Envoy Gateway |
| `complete` | Removes the nginx router. Accepted only once Envoy Gateway serves all traffic, and only on its own |

See [Moving to Envoy Gateway](/configuration/ingress-router#moving-to-envoy-gateway) for the steps, the `convox rack` lines that show progress, and what blocks a move.

## Default Value

The default value is `auto`. A Rack that does not set `router_type=envoy-gateway` is not affected by this parameter.

## Use Cases

- **Inspect before moving**: set `hold` together with `router_type=envoy-gateway`, read the blocked items and warnings in `convox rack`, then set `auto`.
- **Move with blocked items**: set `force` when the blocked items are ones you accept losing, such as an nginx annotation Envoy Gateway does not apply.
- **Remove nginx**: set `complete` once the Rack serves on Envoy Gateway and you no longer want the nginx standby.

## Setting the Parameter

To build the routes without moving traffic, set both parameters in one command:

```bash
$ convox rack params set router_type=envoy-gateway router_migration=hold -r rackName
Updating parameters... OK
NOTICE: Envoy Gateway installs beside nginx. Traffic stays on nginx while router_migration=hold. Run convox rack to follow progress
```

To let a held Rack move:

```bash
$ convox rack params set router_migration=auto -r rackName
Updating parameters... OK
```

To remove nginx, once `convox rack` shows `Router Type  envoy-gateway (nginx standby)`:

```bash
$ convox rack params set router_migration=complete -r rackName
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

## Additional Information

This parameter requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. A Rack older than `3.26.3` answers `router_migration requires rack version 3.26.3 or later; this rack runs <version>`. A CLI older than `3.26.3` reports it as an unknown parameter. Do not pass `--force` to an older CLI to set it: the checks on `complete` do not run there, and nginx is removed even when Envoy Gateway does not serve traffic yet.

| Rule | Detail |
|:-----|:-------|
| Accepted values | `auto`, `hold`, `force`, `complete`, matched without regard to case or surrounding spaces. Any other value answers `param 'router_migration' must be 'auto', 'hold', 'force' or 'complete'` |
| `router_type` changes | A command that changes `router_type` resets a stored `hold`, `force` or `complete` to `auto`, unless it sets `router_migration` itself, and prints `NOTICE: router_migration was <value>, set to auto for this router_type change`. To start in `hold`, set both in one command |
| `complete` with another parameter | Refused: `router_migration=complete must be set on its own: convox rack params set router_migration=complete` |
| `complete` before Envoy Gateway serves all traffic | Refused: `router_migration=complete requires Envoy Gateway to serve every router Service.` `--force` does not skip this check |
| `complete` during a later Rack update | When Envoy Gateway does not serve all traffic at that moment, or the Rack API does not answer, the update applies `auto`: nginx is installed again as a standby, and the update ends with `NOTICE: router_migration=complete was applied as auto: <reason>. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)`. Set `complete` again |
| After the move | The Rack never returns traffic to nginx by itself. `router_type=nginx` returns it |
| Downgrades | A self-managed Rack that downgrades below `3.26.3` drops this parameter and `router_type` with `NOTICE: removing parameters not supported by version ...` |

## See Also

- [Ingress Router](/configuration/ingress-router#moving-to-envoy-gateway)
- [router_type](/configuration/rack-parameters/azure/router_type)
- [CLI Rack Management](/management/cli-rack-management#downgrading-and-rolling-back)
