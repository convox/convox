---
title: "Webhooks"
description: "Convox Racks emit signed webhooks for app-level events like build and release lifecycle, budget caps, and auto-shutdown, delivered to receivers you subscribe."
slug: webhooks
url: /configuration/webhooks
---
# Webhooks

Convox racks emit webhooks for app-level events (app create, build/release
lifecycle, budget cap fires, auto-shutdown lifecycle). Receivers (Slack,
Discord, PagerDuty, custom endpoints) subscribe to the relevant events and
act on them.

This page describes how to configure receivers, the event catalog, and
the delivery semantics. For signature verification details see
[Webhook Signing](/console/webhook-signing).

## Configuring receivers

A receiver is a Rack-level webhook. Create one with `convox rack resources create webhook`, passing the receiver's URL as `Url`:

```bash
$ convox rack resources create webhook Url=https://hooks.example.com/convox -r rackName
Creating resource... OK, webhook-1a2b3c
```

Each receiver gets every event from every App on the Rack. A Rack managed through the Console also has a receiver that the Console creates for its own event feed.

Budget events reach the same receivers. On a Rack managed through the Console, Console integrations such as Slack and Discord also receive them. The `budget.atCapWebhookUrl` field in `convox.yml` is a label: Convox sends nothing to it, and copies its scheme and host into the `:armed` and `:fired` payloads as `webhook_url`.

Every webhook is delivered as an HTTP POST with `Content-Type: application/json`. When the Rack's `webhook_signing_key` is set, each delivery carries a `Convox-Signature` header (see [Webhook Signing](/console/webhook-signing)).

### Receiver addresses

The Rack checks a receiver's URL when the receiver is created and again before each event is sent. From Rack version `3.26.3` the rules in the table below apply to every connection the Rack makes for a delivery: the address is checked again when the connection opens, and each redirect the receiver answers with is checked (see [Redirects](#redirects)). The URL must use `http` or `https`, and its host must resolve to public addresses or be a `*.svc.cluster.local` name for a receiver inside the cluster. The check applies to the addresses the host resolves to inside the Rack. The Rack API looks hosts up through the Convox resolver, also on an AWS Rack with [`disable_convox_resolver=true`](/configuration/rack-parameters/aws/disable_convox_resolver).

| Receiver URL | AWS Rack with [`proxy_protocol=true`](/configuration/rack-parameters/aws/proxy_protocol) | Any other Rack |
|:-------------|:-----------------------------|:---------------|
| a host with public addresses, or a `*.svc.cluster.local` name | accepted | accepted |
| `https://` and an App domain on the same Rack | accepted from Rack version 3.26.2 | accepted from Rack version 3.26.1 |
| `http://` and an App domain on the same Rack | accepted from Rack version 3.26.2 | refused |
| the domain of an `internalRouter: true` Service | refused | refused |
| any other private, loopback, link-local or CGNAT address | refused | refused |

On an AWS Rack with `proxy_protocol=true`, from Rack version 3.26.2, an App domain on the same Rack resolves to the load balancer's public addresses, so deliveries to it leave through the NAT gateway and come back in through the load balancer. A Rack `whitelist` or [`nlb_security_group`](/configuration/rack-parameters/aws/nlb_security_group) must admit the NAT gateway addresses on ports 80 and 443. See [Calls Between Services on the Rack](/configuration/rack-parameters/aws/proxy_protocol#calls-between-services-on-the-rack).

Creating a receiver with a refused URL fails with:

```text
ERROR: url: URL resolves to a non-routable address; for an in-cluster target, use a *.svc.cluster.local hostname
```

After a downgrade below the version in the table, a receiver for an App domain on the same Rack stays listed but receives no events.

### Redirects

From Rack version `3.26.3` the Rack follows a redirect only when the receiver answers 307 or 308, and it sends at most ten requests for one event.

| Receiver answers | Result |
|:-----------------|:-------|
| 301, 302 or 303 | Not followed. The event is not delivered. Register the URL the receiver redirects to |
| 307 or 308 to another path or port on the same host | Followed with the same method, body and `Convox-Signature` header |
| 307 or 308 to another host that resolves to public addresses | Followed the same way |
| 307 or 308 from one `*.svc.cluster.local` name to another | Followed the same way |
| 307 or 308 from `https` to `http` | Refused |
| 307 or 308 to another host that resolves to a private, loopback, link-local or CGNAT address | Refused |
| 307 or 308 from a receiver outside the cluster to a `*.svc.cluster.local` name | Refused |
| 307 or 308 from another host to an App domain on the same Rack | Refused. Register the URL the receiver redirects to. On an AWS Rack with `proxy_protocol=true` the App domain resolves to public addresses and the redirect is followed |
| any other 3xx status | Not followed. The event is not delivered |

A receiver that answers 301, 302 or 303 did not get the event on earlier Rack versions either: the Rack followed the redirect with a GET request that carried no event, usually without a log line. Before Rack version `3.26.3` a 307 or 308 redirect from one App domain to a different App domain on the same Rack, such as the apex domain to `www`, was followed.

### Delivery log lines

The Rack API logs every delivery that fails. Read the lines with `convox rack logs`. `<receiver>` is the host of the receiver's URL, with its port when the URL has one.

| Line | Meaning |
|:-----|:--------|
| `ns=event_dispatch at=non2xx url_host=<receiver> status=<code>` | The receiver answered with a status of 300 or higher (400 or higher before Rack version `3.26.3`). A 3xx answer with a `Location` header ends with `location_host="<host>"`, the host the receiver redirects to, without the path. A second line follows: `ns=event_dispatch at=error url_host=<receiver> error="webhook <receiver> returned <code>"` |
| `ns=event_dispatch at=error url_host=<receiver> error="Post <receiver>: redirect from https to http refused: <host>"` | A 307 or 308 from `https` to `http` |
| `ns=event_dispatch at=error url_host=<receiver> error="Post <receiver>: address not allowed: <host> (<address>)"` | The connection or a redirect led to an address the Rack does not connect to. The text ends at `<host>` when the host is an IP address |
| `ns=event_dispatch at=error url_host=<receiver> error="Post <receiver>: stopped after 10 redirects"` | The receiver kept redirecting after ten requests |
| `ns=event_dispatch at=error url_host=<receiver> error="Post <receiver>: context deadline exceeded"` | The receiver did not answer within its [timeout](#webhook-delivery-hardening). Before Rack version `3.26.3` the text continued with `(Client.Timeout exceeded while awaiting headers)` |
| `ns=event_dispatch at=ssrf_blocked url_host=<receiver> reason="..."` | The receiver's URL failed the check made before sending. Each Rack API pod logs it once for each URL, not for every event |

## Event catalog

Each event has a stable string `action` field. Receivers should switch on this
field for routing. The tables below list the events a Rack sends. Receivers
should ignore unknown actions to remain forward-compatible with future Rack
versions.

Webhook events fall into two classes:

- **HTTP-handler events**: emitted synchronously from a request handler in
  response to a user or operator action. The request's authenticated
  identity propagates to `data.actor` (JWT-derived email for Console-driven
  mutations, the rack's audit actor for CLI-driven mutations).
- **Accumulator-tick events**: emitted asynchronously by the in-rack budget
  accumulator or render-time advisory paths, with no HTTP request in scope.
  These hardcode `data.actor: "system"`.

The actor class for each event is noted alongside the action below.

### App lifecycle

| Event | Description |
|---|---|
| `app:create` | Emitted after `convox apps create` succeeds (HTTP-handler; JWT actor). |

### Build / release

| Event | Description |
|---|---|
| `build:create` | Emitted at build start and on build failure (HTTP-handler; JWT actor). The `status` field distinguishes success (`"success"`) from failure (`"error"` with `data.message` carrying the build error). |
| `build:import-image:start`, `build:import-image:done` | Emitted at the start and end of `convox build import-image` (HTTP-handler; JWT actor captured before the async finalize step). |
| `build:cancel` | Emitted after `convox builds cancel` deletes the build pod and marks the Build failed (HTTP-handler; JWT actor). Payload carries `data.app` and `data.id`. Requires rack version 3.25.7 or later. |
| `release:create` | Emitted after a release is created from a successful build (HTTP-handler; JWT actor). |
| `release:promote` | Emitted at promote start (HTTP-handler; JWT actor). `status: "start"` on this event distinguishes it from later release events. |
| `app:promote:completed`, `app:promote:errored`, `app:promote:cancelled` | Terminal-state events from the rack-side rollout watcher (see [release watcher](/configuration/rack-parameters/aws/release_watcher_gc_interval)). The watcher tracks the Argo Atom or Deployment rollout that backs `convox release promote` and emits exactly one of the three events per `(app, release-id)` lifecycle. Payload `data.id` is the release identifier, `data.actor` carries the JWT actor captured at promote start, and `data.message` holds error or supersession detail on the `:errored` and `:cancelled` paths. The pre-existing `release:promote` start event is unchanged, so webhook consumers filtering on `action="release:promote"` continue to work without modification (HTTP-handler-launched watcher; JWT actor). |
| `release:autoscale-disabled` | Emitted when a Release with a Service that uses `scale.autoscale` or `scale.keda` is promoted on a Rack without `keda_enable=true`. From Rack version `3.26.3`, also emitted when the running Release has a Service with a `scale.autoscale.http` trigger and is promoted again on a Rack with `keda_http_enable=false`. `data.reason` names the parameter (accumulator-tick / render-time; `actor: "system"`). |
| `release:manifest-advisory` | Emitted at render time when a service configuration is invalid (e.g., `scale.min: 0` without autoscale) (render-time; `actor: "system"`). |
| `release:prometheus-skipped` | Emitted at render time when KEDA's Prometheus-based trigger creation is skipped because `prometheus_url` is empty and the service's autoscale config requires Prometheus (gpu-utilization or queue-depth without an explicit per-trigger prometheusUrl) (render-time; `actor: "system"`; `Status: "skipped"`). |
| `release:imperative-patch-note` | Emitted when `convox scale` rewrites a KEDA-managed service to patch the ScaledObject instead of the Deployment (HTTP-handler; `actor: "system"`). |

### Budget cap & cost (3.24.6)

| Event | Description |
|---|---|
| `app:budget:set` | Emitted after `convox budget set` or a Console-driven budget config write (HTTP-handler; JWT actor populated from `data.ack_by`). Carries previous and new cap, action, threshold, and pricing-adjustment values. |
| `app:budget:reset` | Emitted after `convox budget reset` clears the circuit breaker (HTTP-handler; JWT actor). |
| `app:budget:clear` | Emitted after `convox budget clear` removes the budget config (HTTP-handler; JWT actor). Carries the prior-state snapshot so an auditor can reconstruct what was destroyed. |
| `app:budget:threshold` | `alertThresholdPercent` crossed (accumulator-tick; `actor: "system"`). |
| `app:budget:cap` | `monthlyCapUsd` crossed; breaker may have tripped depending on `atCapAction` (accumulator-tick; `actor: "system"`). |
| `app:budget:breaker-cleared` | Emitted when a cap raise above both the previous cap and current spend clears the deploy circuit breaker that `block-new-deploys` trips (HTTP-handler; JWT actor populated from `data.ack_by`). NOT a sub-type of `auto-shutdown`; a raise during an auto-shutdown countdown sends `app:budget:auto-shutdown:cancelled` instead. |
| `app:budget:per-service-truncated` | Emitted by the accumulator when the per-service breakdown table exceeds its bounded-cardinality cap and entries are dropped from this month's persisted breakdown (accumulator-tick; `actor: "system"`). Payload `data.dropped` is the count of services dropped this tick and `data.cap` is the per-service-entries cap. |

### Scale override (3.24.6)

| Event | Description |
|---|---|
| `app:scale-override:toggled` | Emitted after the Console-driven scale-override toggle (or a direct API/SDK call to `POST /apps/{app}/services/{service}/scale-override`) flips the per-service scale-override annotation on or off (HTTP-handler; JWT actor populated from `data.ack_by`). Payload carries `data.service` (target service), `data.state` (`"on"` or `"off"`), and `data.actor` / `data.ack_by` for audit. |
| `app:scale-override:honored` | Emitted at deploy time when a service's active scale-override annotation is honored, i.e. the service's yaml scale block was deliberately skipped on this promote so the override is preserved (HTTP-handler-launched render path; `actor: "system"`). Payload carries `data.service`, `data.release` (release id), `data.preserved_count` (the override-pinned replica count), and `data.yaml_count_min` (the yaml scale block's min that was skipped). |

### Triggers override (3.24.6)

| Event | Description |
|---|---|
| `app:triggers-override:toggled` | Emitted after the Console-driven triggers-override surface (or a direct API/SDK call to `POST /apps/{app}/services/{service}/triggers/{enable,disable}`) materializes or removes the per-service autoscaler (HTTP-handler; JWT actor populated from `data.ack_by`). Payload carries `data.service` (target service), `data.state` (`"on"` or `"off"`), `data.crd` (`"hpa"` or `"keda"`, which CRD the override owns), and both `data.actor` and `data.ack_by` for audit-stream consumer back-compat. |
| `app:triggers-override:threshold-set` | Emitted after a pencil-edit on the Console scaling table (or `POST /apps/{app}/services/{service}/triggers/threshold`) patches a single trigger's threshold on the active CRD (HTTP-handler; JWT actor populated from `data.ack_by`). Payload carries `data.service`, `data.type` (canonical trigger type), `data.threshold` (new value, formatted via `%g`), and both `data.actor` / `data.ack_by`. |

### Auto-shutdown lifecycle (3.24.6)

Auto-shutdown is a sub-family of budget events. Most lifecycle events are
accumulator-tick driven and emit `actor: "system"`. Sub-cases driven by
HTTP handlers (a user action that aborts an armed countdown) carry the
JWT-derived actor.

| Event | Description |
|---|---|
| `app:budget:auto-shutdown:armed` | Armed countdown begins (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:fired` | Countdown elapsed; services scaled to zero (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:cancelled` | Emitted when an in-flight armed countdown is cancelled before `:fired`. The payload's `cancel_reason` field carries one of the values in [Cancel reasons](#cancel-reasons). |
| `app:budget:auto-shutdown:restored` | Services restored from the persisted shutdown-state annotation. Tick-driven (`actor: "system"`) unless triggered by `convox budget reset` post-`:fired`, in which case the JWT-derived actor flows through. From Rack version 3.26.1, `paused_services` lists Services left paused by `convox scale --count 0`; they are not counted in `restored_services` or `restored_count`, which can be empty and `0`. |
| `app:budget:auto-shutdown:expired` | Manual-mode month rollover with user absent (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:flap-suppressed` | A cap-fire was suppressed by the 24-hour cooldown after a recent recovery (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:noop` | Reconciler ran and decided no action was needed (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:failed` | Shutdown patch retries exhausted (accumulator-tick; `actor: "system"`). |
| `app:budget:auto-shutdown:simulated` | `convox budget simulate-shutdown <app>` was run (HTTP-handler; JWT actor). |
| `app:budget:auto-shutdown:dismissed` | Emitted when the recovery banner is dismissed via `convox budget dismiss-recovery` or the Console UI (HTTP-handler; JWT actor, falling back to `"system"` if the request was unauthenticated). |

#### Cancel reasons

| `cancel_reason` | Sent by | Actor | When |
|---|---|---|---|
| `reset-during-armed` | HTTP handler | JWT actor | `convox budget reset` ran during the countdown |
| `cap-raised` | HTTP handler | the user who raised the cap | `convox budget set`, `convox budget cap raise` or the Console raised the cap above both the previous cap and current spend during the countdown |
| `cap-raised` | accumulator tick | the user of the last cap change, else `system` | a tick found the countdown armed, with current spend above zero and below the cap |
| `manual-detected` | accumulator tick | `system` | a manual scale-up during the countdown resolved the breach |
| `config-changed` | accumulator tick | `system` | the cap or the set of eligible Services changed during the countdown, and the cap is not above current spend |
| `countdown-lapsed` | accumulator tick | `system` | the countdown ended more than an hour before a tick ran, so it is cancelled instead of firing. The next tick that still sees spend at or above the cap arms a new countdown with a new `:armed`. Requires Rack version `3.25.10` or later |

Receivers should not assume `cap-raised` for every change during the countdown: a cap change that leaves the cap at or below current spend sends `config-changed`. Changing the at-cap action away from `auto-shutdown` during the countdown sends no `:cancelled` event.

### Signing

See [Webhook Signing](/console/webhook-signing) for the full HMAC-SHA256
signing protocol, the single `Convox-Signature` header (format
`t=<unix-ts>,v1=<hex1>[,v1=<hex2>]`, where multiple `v1=` segments may
appear during key rotation; receivers verify against any one), and an
example verification routine.

## Payload shape

Every event payload is a JSON object with `action`, `data`, `status`, and
`timestamp` at the top level. Event-specific fields (including the common
`app`, `rack`, `actor`, and where applicable `tick_id`) live under `data`.

The example below is an HTTP-handler event (`:cancelled` reason
`reset-during-armed`, fired when `convox budget reset` is run during the
armed window). `data.actor` carries the JWT-derived email of the operator
who ran the reset:

```json
{
  "action": "app:budget:auto-shutdown:cancelled",
  "status": "success",
  "timestamp": "2026-04-27T10:30:00Z",
  "data": {
    "app": "myapp",
    "rack": "rack1",
    "actor": "alice@example.com",
    "tick_id": "tick-2026-04-27T10:30:00Z-3a7b4c2d8e9f4a6b8c4d3e2f1a0b9c8d",
    "cancel_reason": "reset-during-armed"
  }
}
```

Event-specific fields appear inside `data` alongside the common fields.
Receivers should ignore unknown fields to remain forward-compatible. The
`data.actor` field is the authenticated identity that triggered the action;
for accumulator-tick events (`:fired`, `:armed`, `:expired`, `:cap`,
`:threshold`, etc.) the value is `"system"` because no HTTP request is in
scope at the trigger point. See the per-event actor classification in the
event catalog above, and [ack_by Derivation](/migration/ack-by-derivation)
for the migration story around the actor field.

## Delivery semantics

Webhooks are best-effort, fire-and-forget, and not retried. Receivers must
handle:

- **Out-of-order arrival**: order events by the `timestamp` field, not by
  receipt order. Two events fired in the same tick (`:set` followed by
  `:breaker-cleared`) are dispatched async and may arrive in either order.
- **Duplicates**: the rack lock prevents in-process duplication, but a
  receiver behind a load balancer or proxy may see the same event twice on
  retry. Idempotency by `data.tick_id` + `action` is recommended.
- **Redirects**: the Rack follows a 307 or 308 answer with the same method,
  body and signature. It does not follow a 301, 302 or 303, so register the
  URL the receiver redirects to. See [Redirects](#redirects).
- **Single-shot**: the rack does not retry on receiver-side 5xx. Persistent
  storage of the audit stream lives in the Console's Events tab; the webhook
  feed is the operator notification channel, not a transactional queue.
- **Authoritative record**: when the Events tab persistence has a gap, the
  Slack/Discord webhook receiver is the authoritative source for the event
  log. Persist webhook payloads if you need replay.

## Webhook delivery hardening

The webhooks configmap (`webhooks` in the rack namespace) maps a receiver
`name` to its dispatch config. Two value forms are supported, both safe for
mixed-version coexistence:

- **Plain URL** (3.24.5-compatible): the configmap value is a URL string
  and the rack dispatches with the package-default 30-second timeout.
- **JSON-encoded** (3.24.6+): the configmap value is a JSON object with
  `url` and optional `timeout` fields. Operators that need a per-receiver
  override of the 30-second default, for example a fast-fail Slack receiver
  at 5s or a slow on-prem audit log at 60s, supply the JSON form. Both forms
  can coexist within the same configmap.

```yaml
# Example: webhooks ConfigMap, Data field (name-keyed map)
data:
  slack_alerts: "https://hooks.slack.com/services/T01/B01/abc"
  audit_internal: '{"url":"https://audit.internal.corp/v1/events","timeout":"60s"}'
  pagerduty_critical: '{"url":"https://events.pagerduty.com/v2/enqueue","timeout":"5s"}'
```

The `timeout` field accepts any Go-format duration string (`5s`, `30s`,
`1m`, `90s`). Invalid or missing timeouts fall back to the 30-second
default. Each receiver has its own deadline, which covers the whole
delivery including redirects, so a slow receiver does not delay delivery
to the others.

### Skip-on-bad-config behavior

The rack parses each configmap value at dispatch time. Entries that
match any of the following are SKIPPED (no event is dispatched for that
receiver), and a structured `ns=webhook_parse at=skip reason=...` line is
emitted to api-pod stdout for operator grep:

| Condition | `reason=` |
|---|---|
| Empty or whitespace-only value | `empty_value` |
| Value starts with `{` but JSON parse fails | `invalid_json` |
| Value parses as JSON but `url` field is empty / missing / whitespace-only | `empty_url_in_json` |

The third case (`empty_url_in_json`) is critical: a JSON object with no
`url` is NOT silently treated as a plain URL. The raw JSON-object string
would not be a valid URL, and the previous behavior would corrupt
dispatch. The skip-on-bad-config rule prevents that mode.

To rotate a receiver to the JSON form:

```bash
$ kubectl -n <rack>-system get configmap webhooks -o yaml > webhooks.yaml
$ # edit webhooks.yaml, change the value for the target receiver from a
$ # plain URL string to a JSON-encoded object with timeout
$ kubectl -n <rack>-system apply -f webhooks.yaml
```

The informer detects the change and the next event dispatched after the
update uses the new timeout.

## Filtering and routing

Some receivers (Slack, Discord) prefer not to be paged on routine events
(`:noop`, `:simulated`). Filter at the receiver:

- `:noop`: the auto-shutdown reconciler ran and decided no action was
  needed. High-volume; usually filtered.
- `:simulated`: `convox budget simulate-shutdown myapp` ran a dry-run.
  Audit only; usually filtered.
- `:flap-suppressed`: a cap-fire was suppressed because the app recently
  recovered. Useful signal for tuning `monthlyCapUsd` but not actionable.

PagerDuty and on-call channels typically subscribe to
`app:budget:auto-shutdown:fired`, `app:budget:auto-shutdown:failed`, and
`app:budget:cap` (when `atCapAction` is `block-new-deploys` or
`auto-shutdown`).

## See Also

- [Webhook Signing](/console/webhook-signing): signature verification
- [Budget Caps](/management/budget-caps): events that fire on cap crossings
- [ack_by Derivation](/migration/ack-by-derivation): actor field migration
