---
title: "KEDA Autoscaling"
description: "KEDA extends Convox autoscaling on AWS with event-driven triggers and scale to zero, on queue depth, cron, Prometheus, HTTP requests, and 60+ scalers."
slug: keda
url: /configuration/scaling/keda
---

# KEDA Autoscaling

> KEDA autoscaling is available on AWS racks.

> **Looking for the simple path?** For CPU, memory, GPU utilization, queue depth, and HTTP request autoscaling, the [`scale.autoscale`](/configuration/scaling/autoscaling#event-driven-autoscaling-scaleautoscale) block provides preconfigured KEDA triggers that take one threshold or target value. No raw trigger configuration needed. Use `scale.keda.triggers` (this page) when you need SQS, CloudWatch, Datadog, cron, or any of KEDA's 60+ other scalers.

KEDA (Kubernetes Event-Driven Autoscaling) extends Convox autoscaling with event-driven triggers. Standard Convox autoscaling targets CPU and memory utilization, which works well for request-driven services. KEDA goes further by enabling two capabilities that standard autoscaling cannot provide:

- **Scale to zero**: Services can scale down to zero replicas when idle, eliminating compute costs for workloads that are not actively processing. When new events arrive (e.g. messages in a queue), KEDA spins up replicas automatically.
- **Scale from external signals**: Instead of reacting to pod-level CPU or memory, KEDA scales based on external event sources: queue depth, cron schedules, Prometheus queries, or any of 60+ supported scalers. This means your services scale in response to actual demand signals rather than lagging resource utilization.

From Rack version 3.26.3, a web Service can also scale on its HTTP requests, down to zero and back on the next request. See [HTTP Scale to Zero](#http-scale-to-zero).

Any scaler listed in the [KEDA Scalers documentation](https://keda.sh/docs/2.21/scalers/) can be configured via the `scale.keda.triggers` block in `convox.yml`.

## Prerequisites

Enable KEDA on your rack:

```bash
$ convox rack params set keda_enable=true -r rackName
Updating parameters... OK
```

Racks on version 3.25.13 or later install KEDA 2.21.0.

## Defining KEDA Triggers in convox.yml

Define KEDA triggers in the `scale.keda` section of your service in `convox.yml`:

```yaml
services:
  worker:
    build: .
    command: bin/worker
    scale:
      count: 1-10
      keda:
        pollingInterval: 30
        cooldownPeriod: 300
        triggers:
          - type: aws-sqs-queue
            metadata:
              queueURL: https://sqs.us-east-1.amazonaws.com/123456789/my-queue
              queueLength: "5"
              awsRegion: "us-east-1"
```

The `count` range defines the minimum and maximum replicas. KEDA scales within this range based on trigger activity.

A `scale.keda` block needs a `count` range. With a fixed count, or no count at all (the default is 1), KEDA does not scale the Service, and from Rack version 3.26.1 the build prints:

```text
WARNING: service "worker": scale.keda triggers are ignored because scale.count is fixed at 1; set a range such as 0-10 to let KEDA scale this service.
```

The Rack creates the Service's ScaledObject when it promotes a Release in which the Service has a count range, on a Rack with `keda_enable=true`. From Rack version 3.26.2, once the ScaledObject exists, the Service reports autoscale like a `scale.autoscale` Service:

| Surface | Shows |
|---------|-------|
| `convox scale`, `convox services` | `custom=N` in the AUTOSCALE column, N being the number of `scale.keda` triggers |
| `convox scale <service> --min 0 --max N` | accepted; see [Pausing a KEDA Service](#pausing-a-keda-service) |
| Console Scaling panel | `From convox.yml`, with a read-only **Custom KEDA triggers** row that reads `N in convox.yml`, the **Range (min-max)** scale mode, and **Pause** |

The Console does not edit `scale.keda` triggers. Overriding autoscale in the Console replaces them until the override is disabled; see [Autoscale Triggers Override](/console/autoscale-triggers).

### keda

| Attribute | Type | Default | Description |
| --------- | ---- | ------- | ----------- |
| **triggers** | list | | **Required.** List of KEDA trigger definitions (see below) |
| **pollingInterval** | number | 30 | How often KEDA checks the triggers (seconds). It drives scaling only when the minimum count is 0 or `idleReplicaCount` is set; between the minimum and the maximum, the HPA that KEDA creates reads the trigger metrics on its own schedule |
| **cooldownPeriod** | number | 300 | Time to wait after the last trigger activation before scaling back to zero or to `idleReplicaCount` (seconds). It has no effect when the minimum count is 1 or more and `idleReplicaCount` is not set |
| **initialCooldownPeriod** | number | 0 | Seconds after the Service's ScaledObject is created during which KEDA does not scale the Service to 0 or to `idleReplicaCount`. It holds only until a trigger first becomes active. Applied from Rack version 3.26.2; earlier Racks ignore it. On a Service with a [`scale.autoscale.http`](#http-scale-to-zero) trigger the default is the Service's `cooldownPeriod`, or 300 when that is not set |
| **idleReplicaCount** | number | | Number of replicas when no triggers are active. Must be lower than the minimum count, and `0` when the minimum is 0 or 1. Set to `0` to scale to zero |
| **advanced** | map | | Advanced KEDA ScaledObject configuration |
| **fallback** | map | | Fallback behavior when metrics are unavailable |

KEDA counts `initialCooldownPeriod` from the creation of the ScaledObject, not from each deploy. A deploy updates an existing ScaledObject in place, so the value takes effect on the deploy that creates one: a new Service, a Service that moves from a fixed count to a range, or a Service whose scaling block was removed and added back. A Service whose range starts at 0 starts with no Processes, so the value matters for a range starting at 1 or more with `idleReplicaCount` set.

A Service can have both `scale.autoscale` and a `scale.keda` block. This is how an autoscale Service sets `idleReplicaCount` or `initialCooldownPeriod`, which have no `scale.autoscale` key. From Rack version 3.26.2, a `cooldownPeriod` or `pollingInterval` set under `scale.keda` wins, and one set only under `scale.autoscale` applies. On earlier Racks any `scale.keda` block replaced both, so a key it did not set fell back to KEDA's default.

### Trigger Definition

Each trigger requires a `type` and a `metadata` map. The available trigger types and their metadata fields are defined in the [KEDA Scalers documentation](https://keda.sh/docs/2.21/scalers/).

| Attribute | Type | Description |
| --------- | ---- | ----------- |
| **type** | string | The KEDA scaler type (e.g. `aws-sqs-queue`, `prometheus`, `cron`) |
| **metadata** | map | Scaler-specific configuration key-value pairs |
| **authenticationRef** | map | Optional reference to a TriggerAuthentication resource |

### Validation Rules

From Rack version 3.25.13, KEDA checks each ScaledObject when Convox writes it. A `convox.yml` that breaks one of these rules fails at promote and the release rolls back, except where the build catches it first:

| Field | Rule | Checked |
|-------|------|---------|
| `scale.keda.idleReplicaCount` | lower than the minimum count, and `0` when the minimum is 0 or 1 | at build from Rack version 3.26.1, on every provider; at promote on Racks 3.25.13 to 3.26.0 |
| `scale.keda.initialCooldownPeriod` | not negative | at build from Rack version 3.26.2, on every provider |
| `scale.keda.pollingInterval`, `scale.autoscale.pollingInterval` | at least 1 | at promote, when the Service's ScaledObject is created |
| `scale.keda.cooldownPeriod`, `scale.autoscale.cooldownPeriod`, `scale.keda.fallback.replicas`, `scale.keda.fallback.failureThreshold` | not negative | at promote |

The build errors read:

```text
service worker: scale.keda.idleReplicaCount must be lower than scale.min, and 0 when scale.min is 0 or 1
service worker: scale.keda.initialCooldownPeriod must be >= 0
```

The build checks apply to every Service with a count range and `scale.keda` triggers or a `scale.autoscale` block, including on Racks with `keda_enable=false`, where the values used to be ignored. Fix or remove the value before deploying to a Rack on version 3.26.1 or later, or 3.26.2 or later for `initialCooldownPeriod`. `convox build --external`, `convox deploy --external` and `convox start` also run the checks in the CLI, at the CLI's version.

From Rack version 3.26.2, a `scale.autoscale` `pollingInterval` below 1 or a negative `scale.autoscale` `cooldownPeriod` reaches KEDA even when the Service also has a `scale.keda` block, and fails at promote as it does for a Service without one.

The `scale.autoscale.http` trigger has its own build and promote checks. See [Build Checks](#build-checks) and [Promote Checks](#promote-checks).

## Examples

### SQS Queue Worker

A common pattern for queue-driven architectures: scale a worker service based on the number of messages in an SQS queue. With `idleReplicaCount: 0`, the service runs zero replicas when the queue is empty, saving compute costs entirely during idle periods.

```yaml
services:
  worker:
    build: .
    command: bin/process-queue
    scale:
      count: 0-10
      keda:
        pollingInterval: 15
        cooldownPeriod: 120
        idleReplicaCount: 0
        triggers:
          - type: aws-sqs-queue
            metadata:
              queueURL: https://sqs.us-east-1.amazonaws.com/123456789/jobs
              queueLength: "5"
              awsRegion: "us-east-1"
```

KEDA checks the queue every 15 seconds. When messages appear, it scales up so that each replica handles roughly 5 messages. When the queue empties and stays empty for the 120-second cooldown, the service scales back to zero.

### Cron-Based Scaling

Scale services on a predictable schedule. This is useful for services that experience consistent traffic patterns, such as higher load during business hours:

```yaml
services:
  api:
    build: .
    port: 3000
    scale:
      count: 2-20
      keda:
        triggers:
          - type: cron
            metadata:
              timezone: America/New_York
              start: "0 8 * * 1-5"
              end: "0 18 * * 1-5"
              desiredReplicas: "10"
```

This scales the API to 10 replicas during weekday business hours (8 AM to 6 PM ET) and back to the minimum of 2 outside those windows.

With a range starting at 0, such as `count: 0-20`, a cron trigger scales the Service to zero outside the window, after `cooldownPeriod`. A Service that also has a `scale.autoscale` block with `scale.min: 0` builds with a cron trigger from Rack version 3.26.2. See [Scale to Zero](/configuration/scaling/autoscaling#scale-to-zero).

### AWS CloudWatch Metrics

Scale based on any AWS CloudWatch metric. This is useful for scaling on ALB request counts, custom application metrics published to CloudWatch, or any other AWS-native signal. No additional infrastructure is required since all AWS racks have CloudWatch, and KEDA authenticates automatically via the rack's IAM role.

```yaml
services:
  api:
    build: .
    port: 3000
    scale:
      count: 2-15
      keda:
        pollingInterval: 60
        triggers:
          - type: aws-cloudwatch
            metadata:
              namespace: AWS/ApplicationELB
              dimensionName: LoadBalancer
              dimensionValue: app/my-alb/1234567890abcdef
              metricName: RequestCountPerTarget
              targetMetricValue: "500"
              metricStatPeriod: "60"
              metricStatType: Sum
              awsRegion: us-east-1
```

This scales the API based on the request count hitting the Application Load Balancer. When traffic exceeds 500 requests per target per minute, KEDA adds replicas.

### Fallback Configuration

Define fallback behavior when KEDA cannot retrieve metrics from the trigger source, ensuring your service maintains a safe replica count:

```yaml
services:
  worker:
    build: .
    command: bin/worker
    scale:
      count: 1-10
      keda:
        fallback:
          failureThreshold: 3
          replicas: 5
        triggers:
          - type: aws-sqs-queue
            metadata:
              queueURL: https://sqs.us-east-1.amazonaws.com/123456789/jobs
              queueLength: "5"
              awsRegion: "us-east-1"
```

If KEDA fails to read metrics after 3 consecutive attempts, the service scales to the fallback replica count of 5.

## HTTP Scale to Zero

From Rack version 3.26.3, a Service on an AWS Rack can scale on its HTTP requests. With `min: 0` it stops when it gets no requests and starts again on the next one. The Rack installs the [KEDA HTTP Add-on](https://github.com/kedacore/http-add-on), and the router sends the requests for a Service that has a `scale.autoscale.http` trigger through it. A request that arrives while the Service is at zero waits until a Process is ready, and that Process answers it.

> The KEDA HTTP Add-on is in beta upstream. Rack version 3.26.3 installs add-on version 0.16.1.

The trigger works with the nginx router and with Envoy Gateway. It does not work with `router_type=contour`. See [Ingress Router](/configuration/ingress-router).

### Enabling the Add-on

```bash
$ convox rack params set keda_enable=true keda_http_enable=true -r rackName
Updating parameters... OK
```

[`keda_http_enable`](/configuration/rack-parameters/aws/keda_http_enable) needs `keda_enable=true`, Rack version 3.26.3 or later and CLI version 3.26.3 or later. The trigger does not need Prometheus.

### Configuring a Service

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        cooldownPeriod: 600
        http:
          concurrency: 10
```

| Attribute | Type | Accepted | Description |
| --------- | ---- | -------- | ----------- |
| **concurrency** | number | 1 to 2147483647 | Target number of requests in progress per Process |
| **requestRate** | number | 1 to 2147483647 | Target number of requests per second per Process, averaged over 1 minute |

Set at least one of the two. Both are targets for adding Processes. They do not limit how many requests one Process receives.

| Setting | Effect |
|---------|--------|
| `min: 0` | The Service stops when it has had no requests for `cooldownPeriod` |
| `min` of 1 or more | The trigger only scales the Service between `min` and `max` |
| `max` | Must be above `min`. See [Build Checks](#build-checks) |
| `cooldownPeriod` under `autoscale` | The idle time before the Service stops, 300 seconds when unset. A `cooldownPeriod` under `scale.keda` wins when both are set. A running Service that gets the trigger in a deploy also keeps running for this long before it can stop |
| `cpu`, `memory` and the other `scale.autoscale` triggers | Can be combined with `http`. The trigger that asks for the most Processes wins |

`convox scale` and `convox services` show the targets in the AUTOSCALE column as `http-concurrency>10` and `http-rate>50`, with CLI version 3.26.3 or later.

Convox writes the add-on's routing for each Service from `convox.yml`. Do not create an `HTTPScaledObject`, which most upstream guides use.

### What Starts a Service

Only requests that go through the add-on are counted and can start a Service that is at zero:

| Request to | Starts a Service at zero | Counted for scaling |
|------------|--------------------------|---------------------|
| The hostname `convox services` reports, or a custom `domain`, through the public or the internal router | Yes | Yes |
| `http://<service>-http.<rack>-<app>.svc.cluster.local:8080`, from another Service on the Rack | Yes, except on a Rack with [`network_policy_enable=true`](/configuration/rack-parameters/aws/network_policy_enable), where no App Process can reach this address | Yes |
| The Service's own internal addresses, `<service>.<app>.<rack>.local:<port>` and `<service>.<rack>-<app>.svc.cluster.local:<port>` | No. The request fails while the Service is at zero | No |
| A [`balancers`](/configuration/load-balancers) entry that points at the Service | No. The request fails while the Service is at zero | No |

A Service that is called only on its own internal address or through a balancer scales down while it is in use, because those requests are not counted. Call it on its `-http` address instead.

An `internal: true` Service has no router hostname, so only its `-http` address starts it. On a Rack with `network_policy_enable=true` nothing can reach that address, and a Release that puts the trigger on an `internal: true` Service is refused at promote.

Uptime monitors and health checks from outside the Rack are requests, and they keep a Service running. An open WebSocket or a long download also keeps it running, with either key.

### Cold Starts

| Case | Behavior |
|------|----------|
| A request arrives while the Service is at zero | It waits for the first Process to become ready. The wait ends 1 second before the Service's [`timeout`](/reference/primitives/app/service) (60 seconds by default) with a 504. Raise `timeout` for an App that starts slowly |
| Many requests arrive during a start | Each of the add-on's proxy processes holds up to 1,000 waiting requests per Service and answers the rest with a 503. The Rack runs at least two proxy processes, or at least one with [`high_availability=false`](/configuration/rack-parameters/aws/high_availability) |
| First deploy of a Service with `min: 0` | No Process starts until the first request, so an image that fails to start shows up on that request and not in the deploy |

### Build Checks

A `convox.yml` that breaks one of these rules fails the Build:

| Rule | Build error |
|------|-------------|
| `concurrency` or `requestRate` is set | `service web: scale.autoscale.http requires concurrency or requestRate` |
| Neither value is negative or above 2147483647 | `service web: scale.autoscale.http.concurrency and requestRate must be between 1 and 2147483647` |
| The Service has a `port` | `service web: scale.autoscale.http requires port` |
| The port is plain `http`, not `https`, `grpc` or `grpcs` | `service web: scale.autoscale.http requires an http port, got https` |
| No `sticky: true` | `service web: scale.autoscale.http can not be used with sticky` |
| No `server-alias` or `upstream-vhost` key in `ingressAnnotations` | `service web: scale.autoscale.http can not be used with ingressAnnotations nginx.ingress.kubernetes.io/server-alias` |
| The Service name has 58 characters or fewer | `service web: the name of a service with scale.autoscale.http must be 58 characters or fewer` |
| No other Service is named `<service>-http` | `service web: generated service name web-http conflicts with another service` |
| `max` is above `min` | `service web: scale.max must be > scale.min when autoscale is enabled (ScaledObject would be a no-op)` |
| The Service is not `stateful: true` | `service web: stateful services require a fixed scale count` |

An `agent: true` Service ignores the trigger, and the Build prints a `WARNING:` line that says so.

The checks run on the Rack, and in the CLI for `convox build --external`, `convox deploy --external` and `convox start`, which need CLI version 3.26.3 or later for them.

### Promote Checks

A Release other than the current one is refused at promote in these cases. `--force` does not skip the checks:

| Case | Error |
|------|-------|
| The add-on is off, or the Rack is not on AWS | `service web: scale.autoscale.http needs the KEDA HTTP add-on, which is available on AWS racks: convox rack params set keda_enable=true keda_http_enable=true` |
| `router_type=contour` | `service web: scale.autoscale.http is not supported on a rack with router_type=contour` |
| An `internal: true` Service on a Rack with `network_policy_enable=true` | `service web: scale.autoscale.http is not supported on an internal service on a rack with network_policy_enable=true, no app could send the request that starts it` |
| A hostname that a Service of another App already uses with the trigger | `service web: www.example.org is already used by service api in namespace rack1-app2, a hostname can only be used by one service with scale.autoscale.http` |
| The `http` block is added, removed or changed while a Console triggers override with a GPU or queue depth trigger is on for the Service | `service web: scale.autoscale.http can not change while a triggers override is active. Turn the override off in the Console, then deploy again` |

A Console [triggers override](/console/autoscale-triggers) with a GPU or queue depth trigger keeps the `http` trigger running beside its own. An override with only CPU or memory triggers does not, so the Service does not scale on requests while that override is on.

### Other Providers and Older Racks

| Rack | A Release with `scale.autoscale.http` |
|------|----------------------------------------|
| AWS, 3.26.3 or later, add-on on | Scales on requests |
| GCP, Azure, DigitalOcean, metal and local, 3.26.3 or later | Refused at promote with the first error under [Promote Checks](#promote-checks) |
| Any Rack below 3.26.3 | The Rack does not read the `http` key. With `min` of 1 or more it ignores the key without an error. With `min: 0` the Release fails unless another trigger can start the Service: at Build when the other triggers are only `cpu` or `memory`, and at promote when `http` is the only trigger. Keep `min` at 1 or more until the Rack is on 3.26.3 |

### Turning the Add-on Off

| Change | Result |
|--------|--------|
| `keda_http_enable=false`, or `router_type=contour`, while a Service uses the trigger | Refused by the CLI, which names the Services. Remove the trigger and deploy each App first. See [rack params set](/reference/cli/rack#rack-params-set) |
| `keda_http_enable=false` with `--force` | Services that still use the trigger stop answering on their hostnames until their App is deployed without it |
| `router_type=contour` with `--force` | From its next promote, a Service with the trigger keeps at least one Process and does not scale on requests. An `internal: true` Service still stops and starts. A new Release that has the trigger is refused |

### Downgrading Below 3.26.3

A downgrade is not refused while a Service still uses the trigger, and that Service stops answering after it. Before a downgrade below 3.26.3:

1. Remove the `http` block from each Service. Where the Service has no other trigger that can start it from zero, also set `min` to 1 or more.
2. Deploy each App twice. After the first deploy the router sends requests straight to the Service again, and the second deploy removes the rest of the add-on's routing for it.
3. Set `keda_http_enable=false` and let the update finish.
4. Downgrade the Rack.

## Pausing a KEDA Service

From Rack version 3.26.1, `convox scale <service> --count 0` pauses a Service that KEDA scales (`scale.keda`, or `scale.autoscale` with a count range). The Service goes to 0 replicas within seconds and stays there whatever its triggers report. Its minimum and maximum count are not changed. A request does not start a paused Service that has a `scale.autoscale.http` trigger: it waits and is answered with a 504, as when a [cold start](#cold-starts) takes too long.

```bash
$ convox scale worker --count 0
Scaling worker...
2026-01-15T14:30:00Z system/k8s/worker-6fb598f455 Deleted pod: worker-6fb598f455-crjm5
OK

$ convox scale worker
SERVICE  DESIRED  RUNNING  CPU  MEMORY  GPU  MIN  MAX  STATUS
worker   0        0        250  512     -    1    10   paused
```

`convox scale` shows `paused` in the STATUS column with CLI version 3.26.1 or later (`sudo convox update`), for a Service paused with `--count 0` and for a KEDA Service stopped by a [budget auto-shutdown](/management/budget-caps). A budget token follows it when there is one, for example `paused at-cap-keda`.

What happens to a Service paused with `convox scale <service> --count 0`:

| Action | Result |
|--------|--------|
| `convox scale <service> --count N` | resumes at N replicas; the minimum and maximum are both N until the next deploy |
| `convox scale <service> --min A --max B` | resumes, and KEDA scales between A and B. A of 0 works for `scale.autoscale` Services, and for `scale.keda` Services from Rack version 3.26.2, except a Service whose only triggers are cpu or memory: KEDA refuses a minimum of 0 for those, so the command fails and changes nothing |
| A deploy of another Release (`convox deploy`, `convox releases promote`, `convox releases rollback`, `convox env set --promote`) | resumes once the Release is applied, and the Service follows its `convox.yml` scale again. A deploy refused before it is applied leaves the Service paused; a deploy that is applied and then rolls back has already resumed it |
| A deploy while a Console scale override is on for the Service | stays paused |
| `convox apps params set`, `convox apps lock`, `convox apps unlock`, promoting the Release that is already current | stays paused |
| Console triggers enable or disable | resumes, because the ScaledObject is recreated |
| `convox budget reset` | stays paused |

A KEDA Service stopped by a budget auto-shutdown stays at 0 through a deploy and is restored by `convox budget reset`. See [Budget Caps](/management/budget-caps#reset-and-force-clear-cooldown).

While a budget auto-shutdown is pending or in force for the App, `--count N` and `--min`/`--max` on a paused KEDA Service are refused:

```bash
$ convox scale worker --count 2
Scaling worker... ERROR: cannot scale service worker: a budget auto-shutdown is pending or in force for app myapp. Run 'convox budget reset myapp' to release it, then scale again
```

`--count 0` is accepted during a shutdown, and a Service paused that way stays paused after `convox budget reset`. After a shutdown with `recoveryMode: manual` expires at the month rollover, `convox scale <service> --count N` resumes the Service.

A Service that KEDA does not scale (a fixed `count`, or any Service on a Rack with `keda_enable=false`) is not paused: `--count 0` sets its replicas to 0 as before, and STATUS does not show `paused`.

| Rack version | `convox scale <service> --count 0` on a KEDA Service |
|--------------|-----------------------------------------------------|
| 3.26.1 or later | pauses the Service |
| 3.25.13 to 3.26.0 | refused with an error naming `maxReplicaCount`; the Service keeps running. The Console's Set count 0, and a Range with max 0, are refused the same way |
| before 3.25.13 | accepted; an idle Service goes to 0 only until the KEDA operator restarts |

A Service scaled with `--count 0` on a Rack before 3.25.13 stays at its current count after the Rack updates to 3.25.13 or later. A deploy, or `convox scale <service> --min A --max B`, makes it scale again.

Before downgrading a Rack below 3.26.1, resume paused Services with `convox scale <service> --count N`. On 3.26.0 a paused Service stays at 0 and `convox scale` reports OK without resuming it; updating back to 3.26.1 and scaling again resumes it.

## AWS Authentication

On AWS racks, KEDA automatically uses the rack's IAM role for authentication with AWS services (SQS, CloudWatch, etc.) via IRSA. No additional authentication configuration is required for AWS-native triggers.

## KEDA with Datadog Metrics

KEDA supports a [Datadog scaler](https://keda.sh/docs/2.21/scalers/datadog/) that can drive autoscaling from Datadog queries. This is an alternative to the HPA-based [Datadog Metrics Autoscaling](/configuration/scaling/datadog-metrics) approach.

To use the KEDA Datadog scaler:

1. The Datadog Cluster Agent must be deployed with external metrics enabled. Follow the [Datadog Cluster Agent setup](https://docs.datadoghq.com/containers/guide/cluster_agent_autoscaling_metrics/?tab=daemonset) instructions.
2. Set `keda_enable=true` on your rack. If Datadog is already installed but the Cluster Agent does not have external metrics enabled, the KEDA Datadog scaler will fail to retrieve metrics.
3. Configure a `datadog` trigger in the `scale.keda.triggers` block:

```yaml
services:
  api:
    build: .
    port: 3000
    scale:
      count: 1-10
      keda:
        triggers:
          - type: datadog
            metadata:
              query: "avg:my.custom.metric{service:api}.rollup(avg, 60)"
              queryValue: "100"
              age: "120"
            authenticationRef:
              name: datadog-auth
```

When KEDA is configured for a service, Convox uses a KEDA ScaledObject instead of a native HPA. Any `scale.targets.external` entries for that service are not applied.

## Monitoring KEDA

From Rack version 3.26.1, the KEDA operator serves Prometheus metrics at:

```text
http://keda-operator.keda.svc.cluster.local:8080/metrics
```

| Item | Detail |
|------|--------|
| Protocol | plain HTTP, no authentication |
| Reach | in-cluster only, through the `keda-operator` ClusterIP Service in the `keda` namespace, port `metrics`. Any pod in the cluster can read it. Convox adds no route to it from outside the cluster |
| Discovery | the Service carries `prometheus.io/scrape: "true"`, `prometheus.io/port: "8080"` and `prometheus.io/path: "/metrics"`, so a scraper that discovers Services by these annotations, such as the Prometheus `kubernetes-service-endpoints` job, finds it without configuration |
| Prometheus Operator | Convox creates no `ServiceMonitor` or `PodMonitor`. Add your own that selects the `keda-operator` Service, port `metrics` |

Point scrapers at `keda-operator`. The `keda-operator-metrics-apiserver` Service does not serve these metrics.

Metrics from KEDA 2.21.0:

| Metric | Labels | Reports |
|--------|--------|---------|
| `keda_scaler_metrics_value` | `namespace`, `scaledObject`, `scaler`, `triggerIndex`, `metric`, `type` | the current value of each trigger's metric, the value the HPA sees |
| `keda_scaler_active` | `namespace`, `scaledObject`, `scaler`, `triggerIndex`, `metric`, `type` | `1` while the trigger is active, `0` when not |
| `keda_scaler_detail_errors_total` | `namespace`, `scaledObject`, `scaler`, `triggerIndex`, `metric`, `type` | errors per trigger |
| `keda_scaled_object_errors_total` | `namespace`, `scaledObject` | errors per ScaledObject |
| `keda_scaled_object_paused` | `namespace`, `scaledObject` | `1` while the ScaledObject is paused, which includes a [paused Service](#pausing-a-keda-service) |
| `keda_internal_scale_loop_latency_seconds` | `namespace`, `type`, `resource` | how far the scaling loop runs behind its schedule, in seconds |

On a Convox Rack, `scaledObject` is the Service name and `namespace` is `<rack>-<app>`.

Updating a Rack with `keda_enable=true` to 3.26.1 restarts the KEDA operator once; Services keep their current process counts. A Rack below 3.26.1 does not serve the endpoint.

## Scaler Changes in KEDA 2.19 to 2.21

Rack version 3.25.13 updated KEDA from 2.18.3 to 2.21.0. A trigger that uses one of these removed fields fails until it is changed:

| KEDA version | Trigger `type` | Removed | Use instead |
|--------------|----------------|---------|-------------|
| 2.19 | `stan` (NATS Streaming) | the scaler | `nats-jetstream` |
| 2.20 | `gcp-pubsub` | `subscriptionSize` | `mode` and `value` |
| 2.20 | `influxdb` | `authToken` in `metadata` | `authToken` from a TriggerAuthentication |
| 2.20 | `huawei-cloudeye` | `minMetricValue` | `activationTargetMetricValue` |
| 2.20 | `azure-data-explorer` | `clientSecretFromEnv` | `clientSecret` from a TriggerAuthentication |
| 2.21 | `temporal` | `buildId`, `selectAllActive`, `selectUnversioned` | `workerDeploymentName` and `workerDeploymentBuildId` |

From 2.21, `azure-pipelines` defaults `scaleOnInFlight` to `true`, so the queue length it reports includes assigned jobs that have not finished. A TriggerAuthentication of your own that uses Vault Kubernetes authentication works when the Vault role accepts the audience `vault` and the TriggerAuthentication omits `credential`; `boundServiceAccountToken` needs an audience setting in the KEDA chart values that Convox does not expose. See the [KEDA migration guide](https://keda.sh/docs/2.21/migration/) and the [KEDA changelog](https://github.com/kedacore/keda/blob/main/CHANGELOG.md) for the full list of changes.

## See Also

- [Autoscaling](/configuration/scaling/autoscaling) for standard CPU/memory autoscaling
- [Datadog Metrics Autoscaling](/configuration/scaling/datadog-metrics) for HPA-based Datadog scaling (without KEDA)
- [VPA](/configuration/scaling/vpa) for automatic resource right-sizing
- [keda_enable](/configuration/rack-parameters/aws/keda_enable) rack parameter
- [keda_http_enable](/configuration/rack-parameters/aws/keda_http_enable) rack parameter, for the `scale.autoscale.http` trigger
- [KEDA Scalers documentation](https://keda.sh/docs/2.21/scalers/) for all available trigger types and configuration
- [scale](/reference/cli/scale) for the `convox scale` command, including pausing with `--count 0`
- [Budget Caps](/management/budget-caps) for how auto-shutdown stops KEDA Services
- [Autoscale Triggers Override](/console/autoscale-triggers) for Console-driven trigger management without convox.yml edits (3.24.6+)
