---
title: "convox.yml"
description: "convox.yml is the manifest that describes your application and all of its infrastructure needs, including services, resources, environment, and settings."
slug: convox-yml
url: /configuration/convox-yml
---

# convox.yml

`convox.yml` is a manifest used to describe your application and all of its infrastructure needs.
```yaml
environment:
  - COMPANY=Convox
  - DOCS_URL
labels:
  team: platform
configs:
  - id: app-config
appSettings:
  awsLogs:
    cwRetention: 30
    disableRetention: false
resources:
  database:
    type: postgres
    options:
      storage: 200
  queue:
    type: redis
services:
  api:
    annotations:
      - test.annotation.org/value=foobar
    build: .
    command: bin/api
    environment:
      - ENCRYPTION_KEY
    health: /check
    internal: true
    port: 3000
    resources:
      - database
      - queue
    termination:
      grace: 45
    test: make test
    timeout: 120
    deployment:
      minimum: 50
      maximum: 200
      progressDeadline: 600
      crashRestartLimit: 5
  web:
    build: .
    command: bin/web
    environment:
      - SESSION_SECRET
    port: 3000
  worker:
    build: ./worker
    command: bin/worker
    environment:
      - ENCRYPTION_KEY
    resources:
      - database
      - queue
  metrics:
    agent: true
    image: awesome/metrics
  inference:
    image: nvcr.io/nim/meta/llama-3.1-8b-instruct:latest
    imagePullSecrets:
      - registry: nvcr.io
        username: $oauthtoken
        passwordEnv: NGC_API_KEY
timers:
  cleanup:
    schedule: "0 3 * * *"
    command: bin/cleanup
    service: worker
```
## environment

The top-level `environment` section defines [Environment Variables](/configuration/environment) that are available to every
[Service](/reference/primitives/app/service).
```yaml
environment:
  - COMPANY=Convox  # has a default value of "Convox"
  - DOCS_URL        # must be set before deployment
```
With the [`EnvironmentScope`](/configuration/app-parameters/aws/EnvironmentScope) app parameter set to `service`, a Service receives only the variables listed here and in its own `environment` section (Rack version 3.26.2 or later). See [Environment Variables](/configuration/environment) for configuration options.

## app settings

The `appSettings` section defines settings that apply exclusively to a particular app within the rack. These settings are independent of the global rack-level parameters and provide a mechanism for tailoring configuration to individual applications.

```yaml
appSettings:
  awsLogs:
    cwRetention: 30
    disableRetention: false
```
See [App Settings](/configuration/app-settings) for configuration options.

## resources

The `resources` section defines network-accessible [Resources](/reference/primitives/app/resource)
such as databases that can be made available to [Services](/reference/primitives/app/service).
```yaml
resources:
  database:
    type: postgres
    options:
      storage: 200
```
Give each Resource a name that differs from the others in letters: from Rack version 3.26.3, a deploy that adds two Resources whose names differ only in digits, such as `pg14` and `pg16`, is refused. See [Resource Names](/reference/primitives/app/resource#resource-names).

See [Resource](/reference/primitives/app/resource) for configuration options.

## services

The `services` section defines horizontally-scalable [Services](/reference/primitives/app/service)
that can be optionally placed behind a load balancer.
```yaml
services:
  api:
    build: .
    command: bin/api
    environment:
      - ENCRYPTION_KEY
    health: /check
    internal: true
    port: 3000
    resources:
      - database
      - queue
    test: make test
```
See [Service](/reference/primitives/app/service) for configuration options. A Service can also be declared as an [Agent](/configuration/agents) to run one process on every node. The `deployment` block also sets rollout failure detection; see [Rolling Updates: Failure Detection](/deployment/rolling-updates#failure-detection) for `progressDeadline` and `crashRestartLimit`.

## labels

The top-level `labels` section defines labels applied to all [Services](/reference/primitives/app/service) in the app. Service-level labels override top-level labels with the same key.
```yaml
labels:
  team: platform
  cost-center: engineering
```
The following label keys are reserved and cannot be used: `system`, `rack`, `app`, `name`, `service`, `release`, `type`.

From Rack version 3.26.2, the Build and the promote check every top-level and Service label against the [Kubernetes label syntax](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set). An invalid key or value fails the Build, or refuses the promote and leaves the running Release in place, with one line for each invalid key or value after `validation errors:`:

```text
label key "<key>" is not a valid Kubernetes label key: <reason>
label <key> value "<value>" is not a valid Kubernetes label value: <reason>
service <name>: label key "<key>" is not a valid Kubernetes label key: <reason>
service <name>: label <key> value "<value>" is not a valid Kubernetes label value: <reason>
```

The promote check reads a label filled from `${VAR}` with the value set by `convox env set`. `convox build --external`, `convox deploy --external` and `convox start` run the Build check on your machine, which needs CLI 3.26.2; with an older CLI the check runs in the Rack, at Build or at promote.

## configs

The `configs` section defines named configuration objects that can be mounted into service containers as files.
```yaml
configs:
  - id: app-config
```
See [Config Mounts](/configuration/config-mounts) for configuration options.

## timers

The `timers` section defines [Processes](/reference/primitives/app/process)
that run periodically on a set interval.
```yaml
timers:
  cleanup:
    schedule: "0 3 * * *"
    command: bin/cleanup
    service: worker
```
See [Timer](/reference/primitives/app/timer) for configuration options.

## balancers

The `balancers` section defines custom TCP/UDP load balancers for [Services](/reference/primitives/app/service) that need to expose arbitrary ports.
```yaml
balancers:
  custom:
    service: web
    ports:
      5000: 5001
```
See [Balancer](/reference/primitives/app/balancer) and [Load Balancers](/configuration/load-balancers#custom-load-balancers) for configuration options.

## budget

The `budget` section declares the schema for monthly cost caps and the action taken when an app exceeds them. See [Budget Caps](/management/budget-caps) for the operational guide and [Cost Tracking](/management/cost-tracking) for how spend is computed.

The cap fields (`monthlyCapUsd`, `alertThresholdPercent`, `atCapAction`, `pricingAdjustment`) take effect only when set with `convox budget set` or on the Console Budget tab; a deploy never writes the values in this block to the app's budget. The build validates the `budget:` block, and while cost tracking is off a promote is rejected with HTTP 422 if the block sets `monthlyCapUsd`, `alertThresholdPercent` or `atCapAction`. The auto-shutdown fields (`atCapWebhookUrl`, `notifyBeforeMinutes`, `recoveryMode`, `shutdownOrder`, `neverAutoShutdown`) are read from the running Release every 10 minutes and take effect on the next deploy.

```yaml
budget:
  monthlyCapUsd: 250
  alertThresholdPercent: 80
  atCapAction: auto-shutdown
  atCapWebhookUrl: https://hooks.example.com/budget
  notifyBeforeMinutes: 15
  recoveryMode: auto-on-reset
  shutdownOrder: largest-cost
  neverAutoShutdown:
    - api
```

| Field | Description |
|-------|-------------|
| `monthlyCapUsd` | Monthly cap in USD. Reset on the first of each month. |
| `alertThresholdPercent` | Percent of cap at which `app:budget:threshold` fires. Default 80. |
| `atCapAction` | One of `alert-only`, `block-new-deploys`, `auto-shutdown`. |
| `atCapWebhookUrl` | (auto-shutdown only) Optional label for your receiver. Convox sends no request to it; it is copied into the `:armed` and `:fired` event payloads as `webhook_url` (scheme and host only) and shown by `convox budget simulate-shutdown`. Builds of an `auto-shutdown` manifest without it fail on Racks before 3.26.1. Route budget events with a Rack [webhook](/configuration/webhooks) or a Console integration. |
| `pricingAdjustment` | Accepted but not read. Set the spend multiplier with `convox budget set --pricing-adjustment` or in the Console. From Rack version 3.26.1 the build prints `WARNING: budget.pricingAdjustment in convox.yml is not read; set it with convox budget set --pricing-adjustment`. |
| `notifyBeforeMinutes` | (auto-shutdown only) Minutes between `:armed` and `:fired`. |
| `shutdownGracePeriod` | Accepted but has no effect, on any Rack version. At auto-shutdown each Process gets its Service's [`termination.grace`](/reference/primitives/app/service#termination), 30 seconds by default. From Rack version 3.26.3 the build prints `WARNING: budget.shutdownGracePeriod in convox.yml has no effect; auto-shutdown uses each service's termination.grace`. |
| `recoveryMode` | (auto-shutdown only) `auto-on-reset` or `manual`. |
| `shutdownOrder` | (auto-shutdown only) `largest-cost` or `newest`. |
| `neverAutoShutdown` | (auto-shutdown only) List of services that must remain up. |

## See Also

- [App Definition](/configuration/app-definition) for a hub of all app definition configuration topics
- [Networking](/configuration/networking) for network configuration including load balancers, DNS, and custom domains
- [Environment Variables](/configuration/environment) for configuring app settings
- [Health Checks](/configuration/health-checks) for configuring service health checks
- [Scaling](/configuration/scaling) for controlling service scale and autoscaling
- [Config Mounts](/configuration/config-mounts) for mounting configuration files into containers
- [Deploying Changes](/deployment/deploying-changes#external-builds) for the `--external` build flag that bypasses source upload
