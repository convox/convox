---
title: "Ingress Router"
description: "Every V3 Rack runs an ingress router: nginx by default, Envoy Gateway on AWS, GCP, Azure and metal, or Contour on AWS, selected with router_type."
slug: ingress-router
url: /configuration/ingress-router
---

# Ingress Router

Every V3 Rack runs an ingress router that accepts external traffic and routes it to your Services. The router is `nginx` (ingress-nginx) by default, and it handles ingress for every App on the Rack without any configuration on your part. Local Racks use the Minikube ingress instead.

Two other routers are available, selected with the `router_type` Rack parameter:

- **Envoy Gateway**, on AWS, GCP, Azure and metal Racks from Rack version `3.26.3`. The Rack installs Envoy Gateway beside nginx, builds a route for every hostname nginx serves, and moves traffic once every route is ready. Apps, `convox.yml`, certificates, hostnames, the load balancer and DNS stay as they are, and no App is redeployed. See [Moving to Envoy Gateway](#moving-to-envoy-gateway).
- **Contour**, on AWS Racks. An NLB points at Envoy pods, and Contour handles both external ingress and `internalRouter` Services. Changing a Rack to or from Contour takes every App offline until it is redeployed. See [Switching an existing rack](#switching-an-existing-rack).

`nginx` stays installed on a Contour Rack. On an Envoy Gateway Rack it stays installed as a standby until you remove it with `router_migration=complete`.

## Choosing a router

| `router_type` | Router | Providers | Rack version |
|:--------------|:-------|:----------|:-------------|
| `nginx` (default) | ingress-nginx | AWS, GCP, Azure, DigitalOcean, metal | every version |
| `envoy-gateway` | Envoy Gateway v1.10.1 with Envoy v1.40.2 proxies | AWS, GCP, Azure, metal | `3.26.3` and later |
| `contour` | Contour with Envoy proxies | AWS | `3.24.8` and later |

Envoy Gateway is not available on DigitalOcean Racks. DigitalOcean installs and manages its own version of the Gateway API on every cluster, and it is older than the version Envoy Gateway needs. `convox rack params set router_type=envoy-gateway` answers `ERROR: param 'router_type' value 'envoy-gateway' is not available on DigitalOcean racks` there. Local Racks have no `router_type` parameter.

| | `envoy-gateway` | `contour` |
|:--|:----------------|:----------|
| Changing a Rack that has running Apps | no redeploy, and no request is dropped | every App is offline until it is redeployed |
| nginx after the change | a standby until `router_migration=complete` removes it | stays installed |
| Going back to `nginx` | no redeploy | every App is redeployed again |
| Router logs | collected, as for nginx | not collected |
| [HTTP scale to zero](/configuration/scaling/keda#http-scale-to-zero) | works, as on nginx | not supported |

To move a Rack to Envoy Gateway:

```bash
$ convox rack params set router_type=envoy-gateway -r rackName
Updating parameters... OK
NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress
```

For a NEW Rack on Contour, set `router_type=contour` before you deploy any Apps. Every App then comes up on Contour from the start, with nothing to migrate and no downtime.

```bash
$ convox rack params set router_type=contour -r rackName
```

## Moving to Envoy Gateway

From Rack version `3.26.3`, an AWS, GCP, Azure or metal Rack on `nginx` moves to Envoy Gateway in place. Both the Rack and the CLI must be on `3.26.3` or later (run [`sudo convox update`](/reference/cli/update) for the CLI).

When you set `router_type=envoy-gateway`, the Rack installs Envoy Gateway beside nginx and builds a route for every hostname nginx serves. With the default `router_migration=auto`, traffic moves by itself once every route is ready and nothing is blocked. New connections go to Envoy Gateway and open connections finish on nginx, so no request is dropped. nginx stays installed as a standby until you remove it.

| Step | Command | Result |
|:-----|:--------|:-------|
| Move | `convox rack params set router_type=envoy-gateway` | Envoy Gateway installs, routes build, and traffic moves by itself. `convox rack` shows progress and anything blocked |
| Inspect first | `convox rack params set router_type=envoy-gateway router_migration=hold`, later `convox rack params set router_migration=auto` | Routes build while traffic stays on nginx. `auto` then moves traffic |
| Finish | `convox rack params set router_migration=complete` | nginx is removed |
| Go back | `convox rack params set router_type=nginx` | Traffic returns to nginx. Envoy Gateway is removed about 15 minutes later |

Before you start:

| Topic | Detail |
|:------|:-------|
| Capacity | While nginx is installed, Envoy Gateway runs at least as many proxies as nginx has replicas. The Envoy container of each proxy requests 100m CPU and 128Mi, and each Envoy Gateway controller replica requests 100m CPU and 256Mi. A proxy that cannot be scheduled stays pending, and the Rack does not move traffic until it runs. With [`karpenter_enabled=true`](/configuration/rack-parameters/aws/karpenter_enabled), nginx and Envoy Gateway both run on the system nodes |
| Images | The Envoy Gateway and Envoy images are pulled from Docker Hub, with `docker_hub_username` and `docker_hub_password` when they are set |
| [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol) | Change it in its own `convox rack params set` call and let that update finish before you change `router_type` |
| [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config) | Not applied by Envoy Gateway. While it is set, traffic does not move under `auto` |
| Contour Racks | There is no direct change between `contour` and `envoy-gateway`. See [From a Contour Rack](#from-a-contour-rack) |

### What convox rack shows

`convox rack` prints a `Router Type` line, and a `Router Status` line when there is something to report, while the Rack is moving to Envoy Gateway, serving on it, or removing it. A Rack that has always been on `nginx` shows neither line.

```bash
$ convox rack -r rackName
Name           rackName
Provider       aws
Router         router.0a1b2c3d4e5f.convox.cloud
Router Type    nginx (envoy-gateway building)
Router Status  8/8 routes ready, 1 blocked
               1 blocked item
               myapp/web: annotation nginx.ingress.kubernetes.io/proxy-body-size is not supported
Status         running
Version        3.26.3
```

| `Router Type` | State |
|:--------------|:------|
| `nginx (envoy-gateway building)` | Envoy Gateway is installing or building routes. Traffic is on nginx |
| `nginx (envoy-gateway on hold)` | The same, with `router_migration=hold` |
| `envoy-gateway (nginx standby)` | Traffic is on Envoy Gateway. nginx is still installed |
| `envoy-gateway` | Traffic is on Envoy Gateway and `router_migration=complete` is set |
| `envoy-gateway (switching to nginx)` | `router_type=nginx` is set and traffic has not returned to nginx yet |
| `nginx (removing envoy-gateway)` | Traffic is back on nginx. Envoy Gateway is not removed yet |
| `mixed (public envoy-gateway, internal nginx)` | The public router and the internal router are on different routers. Each moves when its own routes are ready |
| `contour`, `nginx (switching to contour)`, `contour (switching to nginx)` | A Contour Rack, from Rack version `3.26.3` with CLI version `3.26.3` or later, or a Rack changing to or from Contour |
| `unknown` | The Rack could not read its router state. `Router Status` reads `router status unavailable: <error>` |

`Router Status` has up to four parts, in this order:

| Part | Content |
|:-----|:--------|
| Summary | `<ready>/<total> routes ready, <n> blocked, <n> warnings`. A part that is zero is left out. A route is what the Rack builds for Envoy Gateway, and one Service can have one or two, so the total is not a count of Services |
| Reason | What the Rack is waiting for before it moves traffic, or an install or removal step. See the next table. With `router_migration=hold`, and once traffic is on Envoy Gateway, only install and removal steps show |
| Items | [Blocked items](#blocked-items), then [warnings](#warnings) with the prefix `warning: `. Each starts with where it comes from: `<app>/<service>: ` for a Service (`<app>/<service>-internal: ` on the internal router), `rack: ` for a Rack parameter, `system/api-ing-v1: ` for the Rack API's own hostname |
| Overflow | After 20 items, `<n> more, see convox api get /system`. The `router` object in that output holds up to 500 blocked items and 500 warnings |

| Reason | Meaning |
|:-------|:--------|
| `envoy-gateway controller not available` | The Envoy Gateway controller is starting |
| `proxies <ready>/<replicas> ready` | The Envoy proxies are starting |
| `proxies <n>, need <m> to match nginx` | Envoy Gateway takes traffic only with at least as many proxies as nginx has replicas |
| `<n> ingresses not translated` (`1 ingress not translated`) | Routes are still being built |
| `<n> routes not accepted` (`1 route not accepted`) | Envoy Gateway has not accepted every route yet, or refused one. `force` skips this check |
| `<n> blocked items` (`1 blocked item`) | An item listed below it would stop working on Envoy Gateway. `force` skips this check |
| `settling` | A route changed in the last 30 seconds, or the Rack API started in the last 30 seconds |
| `live request failed: <error>` | The Rack's own test request through Envoy Gateway did not answer as expected, for example `live request failed: status 503` |
| `envoy-gateway install: <error>` | The install stopped. The Rack stays on nginx and tries again |
| `envoy-gateway uninstall pending` | Removal is waiting: for traffic to return to nginx, for 15 minutes after that, then for the proxies and the controller to stop |
| `envoy-gateway uninstall: <error>` | A removal step failed. The Rack tries again |

A reason for the internal router starts with `internal: `. Several reasons are joined with `; `.

On a cluster where something other than the Rack installed the Gateway API, such as a metal cluster with its own gateway controller, `router_type=envoy-gateway` is accepted and traffic stays on nginx. `convox rack` shows `Router Status  envoy-gateway install: crd <name> exists and was not installed by this rack`. Set `router_type=nginx` to clear it.

### Blocked items

A blocked item is something nginx does today that would stop working on Envoy Gateway. Blocked items stop the move under `auto`. With `router_migration=force` traffic moves anyway, and the annotation or parameter behind the item is not applied.

| Blocked item | Cause |
|:-------------|:------|
| `annotation <key> is not supported` | An `nginx.ingress.kubernetes.io/*` key in a Service's [`ingressAnnotations`](/reference/primitives/app/service#ingressannotations) that Envoy Gateway does not apply: every snippet, `limit-*`, `proxy-body-size`, `auth-*`, `rewrite-target`, `enable-access-log` and others. `use-regex` is the one such key that is applied |
| `annotation nginx.ingress.kubernetes.io/backend-protocol value fcgi is not supported` | A Service `port:` with the `fcgi` scheme |
| `annotation <key> entry <entry> is not a CIDR` | A Service `whitelist` entry that is neither an IP address nor a CIDR range |
| `hostname <host> is served by <app>/<service>` | The hostname already belongs to an older Service of another App. The Rack API's hostnames read `system/<name>` |
| `hostname <host> is not a hostname envoy-gateway can serve` | An IP address or an invalid name as a hostname |
| `hostname <host> needs more than 16 backends or 64 paths` | More Services or paths share the hostname than the Gateway API allows |
| `hostname <host> is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2` | A gRPC Service on a hostname that Envoy Gateway serves over HTTP/1.1 only. See [Shared certificates](#shared-certificates) |
| `certificate <secret> for <host> has an expired certificate in its chain`, `certificate <secret> for <host> has a certificate in its chain that is not yet valid` | The certificate is within its dates and covers the hostname, and a later certificate in its chain file, an intermediate or a root, is expired or not yet valid. nginx serves the chain as written. On Envoy Gateway the hostname gets the router's default certificate. Replace the chain file to clear it |
| `<Kind> <name> was rejected: <error>`, `<Kind> <name> was not accepted: <reason>: <message>` | The cluster or Envoy Gateway refused a route the Rack built. The rest of the line is the reason it gave |
| `rack: Gateway <name> was not accepted: <reason>: <message>` | A [shared certificate](#shared-certificates) was deleted, with its App or by hand. The other certificates keep serving, and hostnames only that certificate covered get the default certificate |
| `rack: nginx_additional_config is not applied by envoy-gateway` | `nginx_additional_config` is set |
| `rack: ssl_ciphers <name> is not supported by envoy-gateway` | [`ssl_ciphers`](/configuration/rack-parameters/aws/ssl_ciphers) holds a cipher name Envoy does not support, such as a `DHE-` suite |
| `spec.defaultBackend is not supported`, `a rule without host is not supported`, `tls block <secret> without hosts is not supported`, `path type <type> is not supported`, `backend <service> port <name> must be a port number`, `backend resource <kind> <name> is not supported`, `a path without a backend service is not supported`, `path <path> is not supported with backend-protocol <protocol>`, `annotation <key> value <value> is not supported` for an `affinity` other than `cookie` | An Ingress created outside Convox. Convox does not render any of these |

`convox rack params set` also prints a `WARNING:` on every call while `router_type=envoy-gateway` and `nginx_additional_config` or an unsupported `ssl_ciphers` name is set. See [rack params set](/reference/cli/rack#parameter-validation).

After the move, a deploy that adds a blocked annotation is not refused. The item shows in `convox rack` and the annotation has no effect.

### Warnings

Warnings never stop the move.

| Warning | Cause |
|:--------|:------|
| `certificate <secret> for <host> does not exist yet: served with the default certificate` | The certificate is not issued yet. HTTPS answers with the router's default certificate until it is, and HTTP still redirects to HTTPS, as on nginx |
| `certificate <secret> for <host> has expired: served with the default certificate` | The certificate covers the hostname and its end date has passed. The App still answers, with the default certificate. Clears within about 10 seconds of the renewal |
| `certificate <secret> for <host> is not valid: served with the default certificate` | The certificate cannot be served: its start date is in the future, the certificate or the key does not parse, or the key does not match the certificate |
| `hostname <host> is served over HTTP/1.1: its certificate also covers another hostname on this router` | See [Shared certificates](#shared-certificates) |
| `rack: ssl_protocols <name> is not supported by envoy-gateway and is ignored` | [`ssl_protocols`](/configuration/rack-parameters/aws/ssl_protocols) holds a name other than `TLSv1`, `TLSv1.1`, `TLSv1.2` or `TLSv1.3` |
| `path <path> of <host> is served by <app>/<service>` | Two Services of one App have the same hostname, for example the same `domain:`. The older one serves it, as on nginx, and the line is on the newer one |

### hold, force and complete

[`router_migration`](/configuration/rack-parameters/aws/router_migration) has an effect only while `router_type=envoy-gateway`.

| `router_migration` | What it does | What it does not do |
|:-------------------|:-------------|:--------------------|
| `auto` (default) | Moves traffic when every route is ready and nothing is blocked | Move traffic back. After the move the Rack never returns traffic to nginx by itself, even when a route later becomes blocked |
| `hold` | Installs Envoy Gateway and builds every route while traffic stays on nginx, so you can read `convox rack` first | Print a reason line. A held Rack is ready when `Router Status` reads `<n>/<n> routes ready` with nothing blocked. Set after the move, `hold` moves nothing back |
| `force` | Moves traffic even with blocked items or routes Envoy Gateway has not accepted | Skip the other checks. The Rack still waits for the controller and the proxies to run, for every route to be built, for 30 seconds without a route change, and for a successful test request through Envoy Gateway |
| `complete` | Removes nginx | Apply before Envoy Gateway serves all traffic, or together with another parameter. `--force` skips neither check |

To start in `hold`, set both parameters in one command. A command that changes `router_type` resets a stored `router_migration` to `auto` unless it sets `router_migration` itself, and prints `NOTICE: router_migration was hold, set to auto for this router_type change`. `hold` set first and `router_type` second therefore builds and moves.

```bash
$ convox rack params set router_type=envoy-gateway router_migration=hold -r rackName
Updating parameters... OK
NOTICE: Envoy Gateway installs beside nginx. Traffic stays on nginx while router_migration=hold. Run convox rack to follow progress
```

Set `complete` on its own, once `convox rack` shows `Router Type  envoy-gateway (nginx standby)`:

```bash
$ convox rack params set router_migration=complete -r rackName
Updating parameters... OK
```

| Case | Result |
|:------------------|:-------|
| `complete` with another parameter in the same command | `ERROR: router_migration=complete must be set on its own: convox rack params set router_migration=complete` |
| `complete` before Envoy Gateway serves all traffic | `ERROR: router_migration=complete requires Envoy Gateway to serve every router Service.`, then `Run convox rack and wait for Router Type envoy-gateway (nginx standby)` |
| `complete` is stored, and a later Rack update runs while Envoy Gateway does not serve all traffic or while the Rack API does not answer | The update applies `auto` in its place: nginx is installed again as a standby, and the update ends with `NOTICE: router_migration=complete was applied as auto: <reason>. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)`. Set `complete` again |

### Going back to nginx

```bash
$ convox rack params set router_type=nginx -r rackName
Updating parameters... OK
```

Traffic returns to nginx as soon as nginx is ready: within about 10 seconds of the update when nginx is still the standby, and once the update has installed nginx again when `complete` had removed it. Until then traffic stays on Envoy Gateway and `convox rack` shows `Router Type  envoy-gateway (switching to nginx)`. No App is redeployed and no request is dropped.

Envoy Gateway is removed about 15 minutes after traffic returns to nginx. `convox rack` shows `Router Type  nginx (removing envoy-gateway)` with `Router Status  envoy-gateway uninstall pending` while it waits, and both lines disappear when the removal is done. The Gateway API and Envoy Gateway CRDs stay on the cluster, because other software on the cluster may use the Gateway API.

Nothing moves traffic back to the nginx standby by itself. To go back, set `router_type=nginx`. It works after `complete` too.

On a metal Rack, set `router_type=nginx` and wait for the `Router Type` line to disappear before you run `convox rack uninstall`. An uninstall while Envoy Gateway is installed leaves cluster-wide Envoy Gateway objects on the cluster.

### Downgrading below 3.26.3

`convox rack update` with a version below `3.26.3` checks the router first. The check needs CLI version `3.26.3` or later.

| Rack state | Downgrade below `3.26.3` |
|:-----------|:-------------------------|
| `router_type=envoy-gateway` is set | Refused with `cannot downgrade to <version> while router_type=envoy-gateway is set.` `--force` does not override it. Set `router_type=nginx` first |
| `router_type=nginx` is set, and `convox rack` still shows a `Router Type` line | Refused with `cannot downgrade to <version> while Envoy Gateway is installed or serving.` Wait until the `Router Type` line disappears, about 15 minutes after traffic returns to nginx. When the line reads `unknown`, the CLI prints `WARNING: could not read the rack router before the downgrade: <error>` and checks only the stored `router_type` |
| The same, with `--force`, while `convox rack` shows `Router Type  nginx (removing envoy-gateway)` | Allowed. All traffic is on nginx, so the downgrade moves none. `--force` while the line reads anything else is refused |
| `convox rack` shows no `Router Type` line | Allowed |

A forced downgrade prints `WARNING: Envoy Gateway stays installed and nothing below 3.26.3 manages or removes it. Update to 3.26.3 or later to remove it`. Envoy Gateway stays on the cluster, serving nothing, and `convox rack ps` fails with `ERROR: no containers found` until the Rack is back on `3.26.3` or later. An update to `3.26.3` or later with `router_type=nginx` then removes it.

A self-managed Rack that downgrades drops `router_migration`, and `router_type` on GCP, Azure and metal, with `NOTICE: removing parameters not supported by version ...`. See [Downgrading and rolling back](/management/cli-rack-management#downgrading-and-rolling-back).

### From a Contour Rack

`convox rack params set` refuses a direct change between `contour` and `envoy-gateway`:

```text
ERROR: cannot change router_type from contour to envoy-gateway directly.
  Set router_type=nginx first: convox rack params set router_type=nginx
```

A Contour Rack reaches Envoy Gateway in three steps:

1. Set `router_type=nginx`. Every App is offline until its next deploy, as described in [Switching an existing rack](#switching-an-existing-rack).
2. Redeploy every App. Envoy Gateway builds its routes from what nginx serves, and an App has nothing on nginx until this deploy.
3. Set `router_type=envoy-gateway`.

## nginx features on Envoy Gateway

What you configure in `convox.yml` works the same on Envoy Gateway, with the exceptions in the right column.

| `convox.yml` | On Envoy Gateway | Not carried over |
|:-------------|:-----------------|:-----------------|
| Service hostnames and `domain:`, wildcards included | The same hostnames. Two Services of one App with the same `domain:`: the older one serves it, as on nginx | A hostname an older Service of another App already serves is a blocked item |
| Certificates: the ones Convox issues for a Service, and `certificate.id` | The same certificates. Issuance and renewal do not change, Let's Encrypt certificates from `convox certs generate --issuer letsencrypt` included. `convox certs` lists the same certificates | |
| `timeout` | The connect timeout, and the idle time between bytes of a request or response. No limit on total request time, as on nginx | An idle client connection is closed after 60 seconds, whatever the Service's `timeout` |
| `sticky: true` | Cookie `CONVOXSESSION` for the browser session, with `Path=/`, `HttpOnly`, and `Secure` on HTTPS, as on nginx | The cookie value has another format |
| `tls.redirect` | HTTP answers `308` to HTTPS. Let's Encrypt HTTP challenges are exempt | |
| `whitelist` | Checked against the same client address nginx sees. A bare address reads as `/32` | An entry that is not an address or a CIDR range is a blocked item |
| `port: https:<port>` | TLS to the Service without checking its certificate | |
| `port: grpc:<port>`, `port: grpcs:<port>` | gRPC over HTTPS, and over cleartext HTTP/2 on port 80 for a hostname that is not redirected | A gRPC Service on a hostname served over HTTP/1.1 is a blocked item. See [Shared certificates](#shared-certificates) |
| `internalRouter: true` | Served by a second Envoy Gateway router when [`internal_router=true`](/configuration/rack-parameters/aws/internal_router) | |
| WebSockets and `convox exec` | The same | |
| Uploads | No size limit. The body is streamed to the App | |
| `ingressAnnotations` under `nginx.ingress.kubernetes.io/` | `use-regex` is applied | Every other key is a blocked item and is not applied, except the [reserved keys](/reference/primitives/app/service#ingressannotations), which are ignored on every router. Keys under other prefixes are ignored, as before |

Apps and clients see the same request handling on both routers:

| Behavior | nginx and Envoy Gateway |
|:---------|:------------------------|
| `X-Forwarded-For` | Holds one address. The header the client sent moves to `X-Original-Forwarded-For` |
| `X-Real-IP`, `X-Forwarded-Host`, `X-Forwarded-Port`, `X-Forwarded-Proto`, `X-Forwarded-Scheme`, `X-Scheme`, `X-Original-Forwarded-Host` | The same values |
| Request headers with underscores, and the client's `Proxy` header | Removed before the request reaches the App |
| HTTPS responses | `Strict-Transport-Security: max-age=31536000; includeSubDomains`, no `Server` header, no compression |
| Client connections | Closed after 1000 requests. The client opens a new one |
| HTTP/1.0 requests, header case, `%2F` and double slashes in a path | Passed through unchanged |

Rack parameters:

| Parameter | On Envoy Gateway |
|:----------|:-----------------|
| `internal_router` (AWS) | A second Envoy Gateway router for `internalRouter` Services |
| `proxy_protocol` (AWS) | Applied on the public router. Changing it interrupts new connections for up to about a minute, so change it in its own `convox rack params set` call, during a maintenance window |
| `ssl_protocols` (AWS, Azure) | The lowest and the highest version listed become the TLS minimum and maximum, so a list with a gap also allows the versions in between |
| `ssl_ciphers` (AWS, Azure) | The names Envoy supports are applied, unless `ssl_protocols` allows only TLS 1.3. Other names are left out and are blocked items |
| `high_availability` (AWS, Azure) | The Envoy proxies use the nginx minimum and maximum. See [Router replicas and placement](#router-replicas-and-placement) |
| `whitelist`, `idle_timeout`, `nlb_security_group`, `tags` | Unchanged. They configure the load balancer, which stays |
| `syslog`, `syslog_access_logs`, `router_log_redact_params` | Apply to Envoy Gateway's lines. See [Router logs](#router-logs) |
| `router_user_snippets_disable` | Unchanged. See [Restricting nginx snippets](#restricting-nginx-snippets) |
| `cert_duration`, `convox_domain_tls_cert_disable` | Unchanged |
| `nginx_additional_config` (AWS, GCP, Azure) | Not applied, and a blocked item |
| `nginx_image` (AWS, Azure) | No effect on Envoy Gateway |
| `contour_cpu_request`, `contour_memory_request`, `contour_internal_tls`, `envoy_cpu_request`, `envoy_memory_request` (AWS) | Contour only. No effect on Envoy Gateway |

## Differences between nginx and Envoy Gateway

| Case | nginx | Envoy Gateway |
|:-----|:------|:--------------|
| HTTPS from a client that sends no SNI, or an SNI that differs from its `Host` header, such as a client that connects by IP address or a proxy in front of the Rack | Routed by `Host`. The App answers | `404` with the default certificate. A hostname that shares its certificate or has none of its own is routed by `Host`, as on nginx, when the client sends no SNI or an SNI the Rack does not serve. A proxy in front of the Rack has to send the App's hostname as SNI |
| Default certificate, for an unknown hostname or a hostname whose certificate does not cover it | `Kubernetes Ingress Controller Fake Certificate` | `Convox Router Default Certificate`, which the Rack generates |
| A certificate past its end date | Served as it is. Clients see an expired certificate | The default certificate, and the App answers. `convox rack` shows a warning |
| A certificate before its start date | Served as it is | The default certificate, and the App answers. `convox rack` shows a warning |
| A chain file with an expired or not yet valid certificate after a good first one | Served as written | A blocked item. While Envoy Gateway serves the Rack, the hostname gets the default certificate |
| A refused or reset connection to the App | `502` with an HTML page | `503` with a plain-text body |
| Retries | An idempotent request whose connection fails after it was sent is retried on another Process | A connection that cannot be opened is retried twice. A connection reset after the request was sent answers `503`. This can show during the deploy of an App that closes connections without a graceful shutdown |
| Request headers | Up to 1000 header lines and 32 KB of headers | More than 100 headers answers `431`. Up to 60 KiB of headers |
| Request body | Buffered before the App receives it. A chunked body reaches the App with `Content-Length` | Streamed as it arrives, so a slow upload holds an App worker for its whole length. A chunked body reaches the App with `Transfer-Encoding: chunked` |
| Idle client connections | Closed after the Service's `timeout` | Closed after 60 seconds, for every Service |
| `Upgrade` with a token other than `websocket`, `spdy/3.1` or `h2c` | Forwarded to the App | `403`. The App receives nothing |
| `TRACE` requests | `405` from the router | Forwarded to the App |
| `X-Accel-Redirect`, `X-Accel-Buffering` and `X-Accel-Limit-Rate` response headers from the App | Acted on | Passed to the client unchanged |
| TLS to an `https` or `grpcs` Service port | Sent without SNI | SNI is the request's `Host`. An App server that picks its certificate or site by SNI sees it |
| `Host` with a trailing dot, as the App sees it | `Host` and `X-Forwarded-Host` keep the dot | Both without the dot |
| A path with dot segments or an encoded unreserved character | Passed as sent: `/a/../b`, `/%7Euser` | Normalized: `/b`, `/~user` |
| `X-Request-ID` generated when the client sends none | 32 hex characters | A UUID |
| HTTP to HTTPS redirect for `/` | `Location: https://<host>` | `Location: https://<host>/` |
| A change to `ssl_protocols`, `ssl_ciphers` or `proxy_protocol` | nginx reloads. Open connections get 540 seconds | HTTP connections are closed gracefully and reconnect. WebSockets are cut about 500 seconds later |
| A hostname without a certificate of its own, under a wildcard hostname whose certificate is not shared | HTTPS is answered by the hostname's own Service | HTTPS is answered by the wildcard hostname's Service, or `404` |
| AWS public router access log: `duration`, `request_time`, and `http_referrer` when the request has none | JSON numbers, and `"-"` | JSON strings such as `"90.06"`, and `null` |
| AWS public router access log: `vhost`, `request_proto` | The hostname without a port, `HTTP/2.0` | Keeps a port the client sent in `Host`, `HTTP/2` |
| AWS public router access log: `remote_addr`, `remote_user` | The PROXY protocol source address, which reads `-` unless `proxy_protocol=true`. The basic auth user, or `-` | The PROXY protocol source address with `proxy_protocol=true`, otherwise a node address. Always `-` |
| Access log on GCP, Azure, metal and the AWS internal router | ingress-nginx text format, with the upstream address, status and time | JSON with the 17 keys of the AWS public router's access log, and no upstream fields |

[Access Log Fields](/configuration/logging#access-log-fields) lists every access log field that differs.

These rows apply only to an Ingress you create yourself, outside Convox:

| Case | nginx | Envoy Gateway |
|:-----|:------|:--------------|
| A backend Service that does not exist | `503` | `500`, and a blocked item |
| An `ImplementationSpecific` path `/api` | A string prefix: `/apiv2` matches | A path element prefix: `/apiv2` does not match |
| `use-regex` on one Ingress of a hostname | Every path of that hostname becomes a case-insensitive regular expression | Only that Ingress's paths |
| A rule host outside the TLS entries of its Ingress, covered by the certificate of another TLS entry | Served with that certificate | Served with the default certificate |
| A hostname in an Ingress with no TLS entry, one label below a wildcard hostname that has a certificate | The wildcard certificate, and `308` from HTTP | Plain HTTP, no redirect |

## Shared certificates

Envoy Gateway cannot serve HTTP/2 on two hostnames that are each set up with their own certificate when those certificates cover a DNS name in common, which includes two hostnames that use the same certificate. The Rack serves such certificates together instead: one set per router, from which Envoy picks the certificate by the client's SNI. HTTP/2 and gRPC keep working, and there is nothing to configure.

| Topic | Behavior |
|:------|:---------|
| Which hostnames are served together | Per router, public and internal separately. A hostname whose certificate is also used by another hostname on that router, or shares a DNS name with a certificate another hostname there uses. Sharing a name means the same name, or a wildcard and a name one label below it: `*.example.com` and `api.example.com`, not `a.b.example.com` |
| Typical cases | A Service with two or more custom domains, one `certificate.id` on several Services or Apps, a wildcard certificate and an exact certificate under it |
| Copies | Identical copies of one certificate across Apps count once. Different certificates with exactly the same list of names take one place too, and the one that expires last is served |
| Limit | 63 certificates per router. Certificates already served together keep their place. A newer group that does not fit is served over HTTP/1.1 with the warning below |
| Partly shared names | Two different certificates that both name one DNS name, with name lists that differ (`example.com` with `www.example.com` on one App, `example.com` with `api.example.com` on another), cannot be served together. Their hostnames are served over HTTP/1.1 with the warning below |
| Certificate presented | Picked by SNI among all the certificates served together, and an exact name wins over a wildcard. A hostname configured with a wildcard certificate is presented another App's certificate when that one names the hostname exactly. Both are valid for the name |
| A hostname whose own certificate cannot be used | A hostname whose certificate is not issued yet, expired, not valid or does not cover it is presented a shared certificate that covers its name when there is one, otherwise the default certificate |
| Clients without SNI | Hostnames served together are routed by `Host` with the default certificate, as on nginx. Hostnames with a certificate of their own are not |
| When the set changes | Adding or removing a certificate reconnects every client of every hostname served together, once, with no failed request: HTTP/1.1 gets `Connection: close` and HTTP/2 a `GOAWAY`. WebSockets and gRPC streams are cut within 540 seconds. A certificate renewed in place, or an App that starts or stops using a certificate already there, reconnects nothing |
| A certificate that has to leave | When a hostname keeps its certificate but the certificate can no longer be served with the others, because its group grew past the limit or gained a partly shared name, the first request on each connection already open to that hostname fails (`404`, gRPC `Unimplemented`). New connections do not fail |

A hostname served over HTTP/1.1 shows the warning `hostname <host> is served over HTTP/1.1: its certificate also covers another hostname on this router` in `convox rack`. A gRPC Service on such a hostname is a blocked item, `hostname <host> is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2`.

## Switching an existing rack

This section applies to a change into or out of `contour`. A change between `nginx` and `envoy-gateway` needs no redeploy: see [Moving to Envoy Gateway](#moving-to-envoy-gateway).

> **Read this before switching `router_type` to or from `contour` on a Rack that already has running Apps.**
>
> Switching `router_type` to or from `contour` on a Rack with running Apps takes EVERY App offline until you redeploy it. The instant the switch completes, your Apps stop serving external traffic.
>
> The switch does not move your existing Apps to the new controller automatically. Each App has no route on the new controller until its next deploy, so each App stays unreachable until you redeploy it. Redeploy each App from its source directory with `convox deploy -a <app> -r rackName`.
>
> On a Rack with several Apps, or where deploys are slow, this can be a lengthy outage. There is no zero-downtime change to or from Contour.
>
> Switching back from `contour` to `nginx` costs the same: every App must be redeployed again.

Because of the outage described above, use `router_type=contour` only for brand-new Racks, or for staging and test Racks you can afford to take down and redeploy. Do NOT flip a production Rack to Contour expecting a quick, low-risk trial.

`convox rack params set` prints this warning for a change into or out of `contour`:

```text
WARNING: Changing router_type requires redeploying all apps.
Apps will lose connectivity until their next deployment.
```

| Topic | Contour Racks |
|:------|:--------------|
| Certificates | From Rack version `3.26.3`, the first Release of an App on Contour keeps the App's certificates. Certificates of public Services are not issued again and keep their expiry date. On an earlier version they are deleted, and the App needs a second promote to get them back |
| A Rack that changed to Contour before `3.26.3` | After the update to `3.26.3`, promote every App once with `convox releases promote <release> -a <app>`. The current Release is enough. The Rack update does not restore certificates by itself |
| `internalRouter` Services with `contour_internal_tls=true` | The certificate for a custom domain comes from the Rack's own CA from the first Release on Contour. On nginx it comes from Let's Encrypt |
| Services with `certificate.id` | Not affected |
| `convox_domain_tls_cert_disable=true` | On Contour a Service gets no certificate for its custom domains either. nginx keeps issuing those |
| HTTP scale to zero | With CLI version `3.26.3` or later, `router_type=contour` is refused while a Service uses `scale.autoscale.http` |
| `convox rack` | From Rack version `3.26.3`, with CLI version `3.26.3` or later, it shows `Router Type  contour` |
| Envoy Gateway | A Contour Rack goes through `nginx` first. See [From a Contour Rack](#from-a-contour-rack) |

## Internal router TLS

When `router_type=contour`, `internalRouter` Services serve HTTPS using a certificate from the Rack's own self-signed CA by default. This behavior is controlled by the `contour_internal_tls` parameter, which is on by default.

This is skip-verify HTTPS: it provides encryption in transit, with a certificate that is not signed by a public CA. The nginx internal router serves HTTPS the same way. In-cluster callers either skip verification or trust the Rack CA.

To serve plain HTTP on the internal router and skip the CA and certificate resources entirely, set `contour_internal_tls=false`.

```bash
$ convox rack params set contour_internal_tls=false -r rackName
```

`contour_internal_tls` has no effect on `nginx` or `envoy-gateway` Racks.

## Tuning Contour and Envoy resources

These parameters apply to `router_type=contour` only. They have no effect on an Envoy Gateway Rack, where the Envoy container of each proxy requests a fixed 100m CPU and 128Mi.

Contour runs as a control plane, and Envoy runs as the data plane. Each has its own CPU and memory requests that you can tune independently.

Control-plane requests (Contour):

- [`contour_cpu_request`](/configuration/rack-parameters/aws/contour_cpu_request): CPU request for Contour control-plane pods.
- [`contour_memory_request`](/configuration/rack-parameters/aws/contour_memory_request): memory request for Contour control-plane pods. Worth raising on Racks with many routes.

Data-plane requests (Envoy):

- [`envoy_cpu_request`](/configuration/rack-parameters/aws/envoy_cpu_request): CPU request for Envoy data-plane pods.
- [`envoy_memory_request`](/configuration/rack-parameters/aws/envoy_memory_request): memory request for Envoy data-plane pods.

```bash
$ convox rack params set envoy_cpu_request=200m envoy_memory_request=512Mi -r rackName
```

From Rack version `3.26.3`, the Contour and Envoy pods run with the `system-cluster-critical` priority class, as the nginx router does. On a full node, Kubernetes evicts App Processes to make room for them, and those Processes start again on another node.

| Topic | Detail |
|:------|:-------|
| Where Envoy runs | One pod on every node without a taint, so not on build nodes or on additional node groups with `dedicated: true`. Those nodes need room for it |
| With `internal_router=true` | Two Envoy pods on each of those nodes |
| With `karpenter_enabled=true` | Contour and Envoy run on the system nodes only, where no App Process runs. The system nodes need room for them |
| A Process that fits a node only without Envoy | It stays pending after it is evicted. Lower its request or use a larger `node_type` |
| The update to `3.26.3` | Replaces the Contour and Envoy pods once. On a Rack with a single node, Apps are unreachable for up to about 5 minutes |
| Before `3.26.3` | No priority class. An Envoy pod on a full node stays pending until something on that node stops |

The priority class does not reserve room on a node, and it does not let Envoy evict the Rack API, the nginx router, the resolver or Fluentd, which have the same or a higher priority.

## nginx router image

The nginx router runs a Convox build of ingress-nginx controller v1.15.1 on AWS, GCP, Azure, DigitalOcean and metal Racks. The AWS internal router ([`internal_router`](/configuration/rack-parameters/aws/internal_router)) uses the same image. Local Racks use Minikube's own ingress controller. An Envoy Gateway Rack with `router_migration=complete` runs no nginx router.

| Rack version | Default router image |
|:-------------|:---------------------|
| `3.25.13` to `3.26.0` | `convox/ingress-nginx:1.15.1-1` |
| `3.26.1` and later | `convox/ingress-nginx:1.15.1-2`, whose nginx carries security fixes backported from later nginx releases |

The fixes are backports, so `nginx -V` still reports nginx 1.27.1. A Rack update that changes the image replaces the router pods once.

A Rack with `nginx_image` set (AWS and Azure) keeps the image it names through every Rack update, and does not get router fixes until the parameter is cleared. See [`nginx_image`](/configuration/rack-parameters/azure/nginx_image).

```bash
$ convox rack params set nginx_image= --force -r rackName
Updating parameters... OK
```

## Request header limit

From Rack version `3.26.1`, the nginx router answers a request with more than 1000 header lines with `400 Bad Request`, page title `400 Request Header Or Cookie Too Large`. The router's 32 KB limit on the request header block is unchanged, so only a request with many small headers, such as one that passed through a chain of proxies that each add headers, can reach the new limit.

| Protocol | Counted toward the limit |
|:---------|:-------------------------|
| HTTP/1.1 | every header line, `Host` and `Cookie` included |
| HTTP/2 | every regular header field. Pseudo-headers (`:method`, `:path`, `:authority`, `:scheme`) and cookie fields are not counted |

Trailers and the headers the router adds before it passes the request to the App, such as `X-Forwarded-For` and `X-Request-ID`, are not counted. The limit applies to each request, not to a connection. A refused request shows as a 400 in the router access log.

To raise the limit on AWS, GCP or Azure, add an `http-snippet` to `nginx_additional_config` ([AWS](/configuration/rack-parameters/aws/nginx_additional_config), [GCP](/configuration/rack-parameters/gcp/nginx_additional_config), [Azure](/configuration/rack-parameters/azure/nginx_additional_config)). Quote the argument, since the value contains a space and a semicolon:

```bash
$ convox rack params set 'nginx_additional_config=http-snippet=max_headers 2000;' -r rackName
Updating parameters... OK
```

`nginx_additional_config` holds every key in one comma-separated value. Include the keys already set, or the update removes them.

These limits are the nginx router's. Envoy Gateway answers a request with more than 100 headers with `431` and accepts up to 60 KiB of headers. `nginx_additional_config` is not applied there.

## Open connections when a router pod stops

From Rack version `3.26.1`, the nginx router gives open connections more time to finish when a router pod stops or the router reloads its configuration. This applies on AWS, GCP, Azure, DigitalOcean and metal, and to the AWS internal router. On a `router_type=contour` Rack, traffic goes through Envoy and these settings do not apply.

| Event | Open connections from `3.26.1` | Before `3.26.1` |
|:------|:-------------------------------|:----------------|
| A router pod stops: a Rack update that changes the router, router autoscaling, a cluster autoscaler scale-down or a drain of its node | the pod keeps accepting new connections for 10 seconds, then gives open connections up to 540 seconds to finish. A connection still open after that is closed, 550 seconds after the pod was told to stop | closed 240 seconds after the pod was told to stop |
| The router reloads its configuration: the first deploy of an App with a routed Service, deleting one, or a change to a Service's domains, timeout, whitelist or annotations | connections opened before the reload have up to 540 seconds to finish | 240 seconds |

The limits apply to downloads, uploads, websockets, and the `convox logs` and `convox exec` sessions that pass through the router. A session that never ends is still closed when the limit is reached. The router pods that the update to `3.26.1` itself replaces stop with the earlier 240 second limit.

A connection also ends when the node it entered through is removed: the router's load balancer sends each connection to one node, which forwards it to a router pod. Replacing nodes (a Kubernetes version update, a node image update or a `node_type` change) closes every open connection, and removing one node closes the connections that entered through it.

On the public router, `worker-shutdown-timeout` in `nginx_additional_config` replaces the 540 second window. The router pod is stopped 600 seconds after it is told to stop, so a value above `580s` gives no extra time.

An Envoy Gateway proxy that stops gives open connections the same 540 seconds to finish. `worker-shutdown-timeout` does not apply to it.

## Router replicas and placement

| Provider | Router replicas | Placement from `3.26.1` |
|:---------|:----------------|:------------------------|
| AWS | 2 to 10, scaled on CPU. 1 with [`high_availability=false`](/configuration/rack-parameters/aws/high_availability) | spread across availability zones, then across nodes |
| GCP | 2 to 10, scaled on CPU | spread across zones, then across nodes |
| Azure | 2 to 10, scaled on CPU. 1 with [`high_availability=false`](/configuration/rack-parameters/azure/high_availability) | spread across nodes. Across availability zones only where additional node pools are zonal |
| DigitalOcean | 2 to 10, scaled on CPU. 1 with [`high_availability=false`](/configuration/rack-parameters/do/high_availability) | Kubernetes scheduler default |
| metal | 2 to 10, scaled on CPU | Kubernetes scheduler default |

The spread is a preference applied when a pod is scheduled. When no other zone has a node with room, a replica is still placed in the same zone, and after the router scales back down the remaining replicas can share a zone until the next router roll. The AWS internal router follows the same rule. The placement is not configurable.

With a single router pod, from Rack version `3.26.1` a node drain starts a replacement router pod on another node before the old one stops. A node failure still interrupts traffic until a new router pod runs.

The table describes the nginx router. The other routers differ as follows:

| Router | Replicas and placement |
|:-------|:-----------------------|
| Envoy Gateway proxies | The same replica counts and the same placement as nginx on AWS, GCP, Azure and metal. While nginx is installed, the minimum is raised to nginx's current replica count. A single proxy is replaced on another node before a node drain evicts it, as a single nginx pod is |
| Envoy Gateway controller | 2 replicas, or 1 where the router runs a single replica. While a single controller restarts, a new proxy does not become ready and changes to an App's Processes wait |
| Contour | Envoy runs as one pod on every node without a taint, not as 2 to 10 replicas. See [Tuning Contour and Envoy resources](#tuning-contour-and-envoy-resources) |

With `karpenter_enabled=true`, the pods of every router run on the system nodes only.

`convox rack ps` lists the Envoy Gateway proxies with SERVICE `envoy-gateway`, or `envoy-gateway-internal` for the internal router, and the controller with SERVICE `envoy-gateway-controller`.

## Restricting nginx snippets

[`router_user_snippets_disable`](/configuration/rack-parameters/aws/router_user_snippets_disable) refuses deploys whose [`ingressAnnotations`](/reference/primitives/app/service#ingressannotations) include nginx snippet annotations, which add raw configuration to the router that every App on the Rack shares. It is available on AWS, GCP, Azure, DigitalOcean and metal from Rack version `3.26.1`.

From Rack version `3.26.3`, with the parameter off, a promote is still refused when the Rack's nginx router cannot load a Service's `configuration-snippet`, for example because of a syntax error. `--force` skips that check. See [nginx Snippets](/reference/primitives/app/service#nginx-snippets).

On an Envoy Gateway Rack, snippet annotations are not applied and each one is a [blocked item](#blocked-items). `router_user_snippets_disable` still refuses them at promote.

## Router logs

On an `nginx` Rack, Fluentd writes the router's lines to the Rack system log group `/convox/<rack>/system`, which `convox rack logs` reads. The public router's access lines go to the `/nginx-access-logs` stream, its error and controller output to `service/ingress-nginx/<pod>` streams, and the internal router's lines to `service/ingress-nginx-internal/<pod>` streams.

- [`syslog_access_logs`](/configuration/rack-parameters/aws/syslog_access_logs) also forwards the public router's access lines to the [`syslog`](/configuration/rack-parameters/aws/syslog) endpoint. The router's other lines are forwarded without it.
- [`router_log_redact_params`](/configuration/rack-parameters/aws/router_log_redact_params) masks query parameter values in every router line before it is stored or forwarded.

On an Envoy Gateway Rack, Fluentd collects the lines of the proxies and of the controller the same way, and all of them reach `convox rack logs`. Both parameters apply to the proxies' lines.

| Envoy Gateway lines on AWS | Stream in `/convox/<rack>/system` |
|:---------------------------|:----------------------------------|
| Access lines of the public router | `/nginx-access-logs`, the stream nginx uses, so saved queries keep working |
| Other lines of the public router's proxies | `service/envoy-gateway/<pod>` |
| The internal router's proxies, access lines included | `service/envoy-gateway-internal/<pod>` |
| The Envoy Gateway controller | `service/envoy-gateway-controller/<pod>` |

Envoy Gateway's access lines are JSON with the same 17 keys as the nginx public router's access lines on AWS. A few values differ: see [Access Log Fields](/configuration/logging#access-log-fields) for every field.

On a `contour` Rack, Convox does not collect Envoy's access or error logs, so they reach neither CloudWatch nor `syslog`, and neither parameter has any effect.

## See Also

- `router_type` ([AWS](/configuration/rack-parameters/aws/router_type), [GCP](/configuration/rack-parameters/gcp/router_type), [Azure](/configuration/rack-parameters/azure/router_type))
- `router_migration` ([AWS](/configuration/rack-parameters/aws/router_migration), [GCP](/configuration/rack-parameters/gcp/router_migration), [Azure](/configuration/rack-parameters/azure/router_migration))
- [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol)
- [`ssl_ciphers`](/configuration/rack-parameters/aws/ssl_ciphers)
- [`ssl_protocols`](/configuration/rack-parameters/aws/ssl_protocols)
- [`internal_router`](/configuration/rack-parameters/aws/internal_router)
- [`contour_internal_tls`](/configuration/rack-parameters/aws/contour_internal_tls)
- [`contour_cpu_request`](/configuration/rack-parameters/aws/contour_cpu_request)
- [`contour_memory_request`](/configuration/rack-parameters/aws/contour_memory_request)
- [`envoy_cpu_request`](/configuration/rack-parameters/aws/envoy_cpu_request)
- [`envoy_memory_request`](/configuration/rack-parameters/aws/envoy_memory_request)
- [`syslog_access_logs`](/configuration/rack-parameters/aws/syslog_access_logs)
- [`router_log_redact_params`](/configuration/rack-parameters/aws/router_log_redact_params)
- [`router_user_snippets_disable`](/configuration/rack-parameters/aws/router_user_snippets_disable)
- [`nginx_additional_config`](/configuration/rack-parameters/aws/nginx_additional_config)
- [`high_availability`](/configuration/rack-parameters/aws/high_availability)
- [Load Balancers](/configuration/load-balancers)
- [Rack to Rack](/configuration/rack-to-rack)
