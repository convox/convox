---
title: "Logging"
description: "Convox captures stdout and stderr from every Process across all Services, aggregating timestamped, source-tagged logs viewable through the CLI and Console."
slug: logging
url: /configuration/logging
---
# Logging

## How Logging Works

Convox automatically captures all output from your application's `stdout` and `stderr` streams. Logs from all processes across all services are aggregated and available through the CLI and Console.

In addition to application output, Convox also captures:

- State changes triggered by deployments
- Health check failures

Every log line is prefixed with a timestamp and a source identifier (e.g., `service/web/web-7cd6cc78dd-blvtn`), making it easy to trace activity across services and processes.

## Viewing Logs

You can view logs for any application using the `convox logs` command. By default, this streams real-time logs from all services in the app.

### Basic Usage

```bash
$ convox logs -a myapp
2026-01-15T14:30:00Z service/web/web-7cd6cc78dd-blvtn starting on port 3000
2026-01-15T14:30:01Z service/web/web-7cd6cc78dd-blvtn GET / 200
2026-01-15T14:30:02Z service/web/web-7cd6cc78dd-blvtn GET /other 404
```

### Filtering by Service

Use the `--service` (or `-s`) flag to show logs from a specific service only:

```bash
$ convox logs -a myapp --service web
```

On Rack version `3.25.11` or later, `--service` returns every line each Process wrote in the `--since` window. Earlier Racks return the last 10 lines of each Process unless `--tail` is set. `--tail <n>` limits the output to the last `n` lines of each Process. See [logs](/reference/cli/logs#service-logs).

### Filtering by Content

Use the `--filter` flag to show only the log lines that match a value:

```bash
$ convox logs -a myapp --filter 404 --since 20m --no-follow
2026-01-15T14:30:02Z service/web/web-7cd6cc78dd-blvtn GET /other 404
```

How the value matches depends on where the Rack keeps its logs:

| Provider | `--filter` |
|---|---|
| AWS | a [CloudWatch filter pattern](https://docs.aws.amazon.com/AmazonCloudWatch/latest/logs/FilterAndPatternSyntax.html). It is case-sensitive, and a term with characters other than letters and digits goes in double quotes, such as `--filter '"payment-failed"'` |
| GCP, Azure, DigitalOcean, metal and local | a line matches when its message contains the text, case-sensitive and as plain text, with no pattern syntax. Requires Rack version 3.25.12 or later; earlier Racks print every line |

On every provider the value is matched against the message only, never the timestamp or the `service/...` prefix. To show one Service's lines, use `--service`.

### Setting a Time Window

Use the `--since` flag to limit logs to a specific time window. Values are durations in seconds (`s`), minutes (`m`) or hours (`h`), such as `90s`, `20m` or `48h`. There is no day unit, so one day is `24h`. Without `--since`, the window is the last 2 minutes:

```bash
$ convox logs -a myapp --since 1h
```

### Showing the Last Lines

Without `--service`, `--tail <n>` prints the last `n` lines of the App's log in the `--since` window, counted after `--filter`, then the live stream when following:

```bash
$ convox logs -a myapp --tail 2 --since 1h --no-follow
2026-01-15T14:30:01Z service/web/web-7cd6cc78dd-blvtn GET / 200
2026-01-15T14:30:02Z service/web/web-7cd6cc78dd-blvtn GET /other 404
```

`n` is 0 to 10000. This requires Rack version 3.25.12 or later; earlier Racks print every line of the window. Local Racks ignore `--tail` without `--service`. Nothing prints until the Rack has read the whole window, so a long `--since` on a busy App prints nothing for a while. With `--service`, `--tail` counts lines per Process instead.

### Viewing Historical Logs

By default, `convox logs` streams logs in real-time. Use the `--no-follow` flag to print historical logs and exit instead of continuing to stream:

```bash
$ convox logs -a myapp --since 20m --no-follow
2026-01-15T14:30:00Z service/web/web-7cd6cc78dd-blvtn starting on port 3000
2026-01-15T14:30:01Z service/web/web-7cd6cc78dd-blvtn GET / 200
2026-01-15T14:30:02Z service/web/web-7cd6cc78dd-blvtn GET /other 404
```

With CLI 3.25.12 or later, a `--no-follow` read that ends before the end of its output prints what it received, then `ERROR: log stream ended before the end of output`, and exits 1. A complete read exits 0, so scripts can tell a complete read from a cut one.

### Combining Flags

Flags can be combined for more targeted queries:

```bash
$ convox logs -a myapp --service web --since 2h --no-follow
```

`--filter` is ignored when `--service` is set.

## Log Forwarding

Convox supports forwarding logs to external log aggregation services via syslog. To enable log forwarding, configure the `syslog` rack parameter with a syslog endpoint URL:

```bash
$ convox rack params set syslog=tcp+tls://logs.example.com:1234
```

Fluentd forwards the container output of every App's Services, Timers, `convox run` Processes and Builds, and of the Rack's own system Pods such as the API, router and resolver, one syslog message per line. The URL scheme is `tcp`, `tcp+tls` or `udp`, and with CLI 3.25.12 or later `convox rack params set` refuses any other value, even with `--force`. A value set with an older CLI or through `convox rack install` is not checked, and one with another scheme forwards nothing. Over `tcp` and `tcp+tls`, a line of up to 16,384 bytes arrives whole. Over `udp`, each message, header and tag included, is cut at 1,024 bytes. The syslog tag, `<type>/<name>/<pod>` such as `service/web/<pod>`, is cut at 32 characters. A receiver with a smaller limit, such as rsyslog's default of 8 KiB, cuts or splits long lines on its side.

These lines never reach the endpoint:

| Lines | Why |
|---|---|
| Containerized Resources such as `postgres` or `redis`, Contour and Envoy on a Rack with `router_type=contour`, Kubernetes add-ons such as CoreDNS or the Cluster Autoscaler, and a Service whose name starts with `fluentd` or `cloudwatch-agent` | Fluentd does not collect them, on any provider, so they are not in CloudWatch or Elasticsearch either. The Envoy Gateway proxies and controller on a Rack with `router_type=envoy-gateway` are collected (see [Router Logs](#router-logs)) |
| Builds on a Rack with `pod_security_mode=enforce` ([AWS](/configuration/rack-parameters/aws/pod_security_mode), [GCP](/configuration/rack-parameters/gcp/pod_security_mode), [Azure](/configuration/rack-parameters/azure/pod_security_mode), [DigitalOcean](/configuration/rack-parameters/do/pod_security_mode)) | they run in a separate namespace Fluentd does not collect from; `convox builds logs` still shows their output. The parameter requires Rack version `3.26.3` on GCP, Azure, DigitalOcean and metal |
| Deploy state changes, Kubernetes events and resource provisioning messages | the Rack writes them to CloudWatch or Elasticsearch itself |
| The public router's access logs on AWS, from `ingress-nginx` or from the Envoy Gateway proxies, unless [`syslog_access_logs`](/configuration/rack-parameters/aws/syslog_access_logs) is `true` | they go only to the `/nginx-access-logs` stream of `/convox/<rack>/system`. The internal router's access logs are forwarded either way |
| Lines written while syslog output is paused for 60 seconds after a `tcp` or `tcp+tls` endpoint failure | they are not resent; CloudWatch or Elasticsearch still receives them, except App lines on AWS while `app_cloudwatch_disable` is `true` |
| Lines sent to a `udp` endpoint that is down | UDP returns no error, so they are lost without a warning |

A `tcp+tls` endpoint must present a certificate that verifies against public certificate authorities, unless `syslog_tls_verify` is set to `false` for a self-signed or private-CA endpoint ([AWS](/configuration/rack-parameters/aws/syslog_tls_verify), [GCP](/configuration/rack-parameters/gcp/syslog_tls_verify), [Azure](/configuration/rack-parameters/azure/syslog_tls_verify), [DigitalOcean](/configuration/rack-parameters/do/syslog_tls_verify)). AWS Racks verify from Rack version `3.25.10`, and GCP, Azure, DigitalOcean and metal Racks from `3.25.11`. On those Racks, forwarding to a self-signed or private-CA endpoint stops when the Rack updates to `3.25.11`, until `syslog_tls_verify=false` is set with a `3.25.11` CLI.

`router_log_redact_params` masks query parameter values, such as a token in a password reset link, in the router's access and error lines before Fluentd stores or forwards them ([AWS](/configuration/rack-parameters/aws/router_log_redact_params), [GCP](/configuration/rack-parameters/gcp/router_log_redact_params), [Azure](/configuration/rack-parameters/azure/router_log_redact_params), [DigitalOcean](/configuration/rack-parameters/do/router_log_redact_params)).

See the `syslog` parameter page for each provider: [AWS](/configuration/rack-parameters/aws/syslog), [GCP](/configuration/rack-parameters/gcp/syslog), [Azure](/configuration/rack-parameters/azure/syslog), [DigitalOcean](/configuration/rack-parameters/do/syslog).

Fluentd performs the forwarding, so `syslog` has no effect on a Rack with [fluentd_disable](/configuration/rack-parameters/aws/fluentd_disable) set to `true`. On an AWS Rack, Fluentd also writes container output to CloudWatch whenever it is running, and [cloudwatch_disable](/configuration/rack-parameters/aws/cloudwatch_disable) does not change that. Taking a Rack fully off CloudWatch therefore requires both `fluentd_disable=true` and `cloudwatch_disable=true`. In that configuration Convox does not forward logs anywhere: `convox logs --service <service>` still reads Pod logs directly, and any external collection has to come from an agent you run yourself.

[app_cloudwatch_disable](/configuration/rack-parameters/aws/app_cloudwatch_disable) is the middle option. It takes App logs off CloudWatch while Fluentd keeps running, so syslog forwarding of App output continues and `convox rack logs` still works.

## Fluentd Memory Tuning

Convox runs Fluentd as a DaemonSet on every node at the `system-node-critical` priority, with its memory request and limit both set to `fluentd_memory` (default `200Mi`). On a node with no room for it, the scheduler evicts lower-priority Pods to place it.

Fluentd holds lines it has not yet delivered in a buffer sized from `fluentd_memory`. When CloudWatch or Elasticsearch is slow or unreachable long enough to fill it, Fluentd stops reading container logs until there is room, and syslog forwarding pauses with it. The lines arrive late rather than being lost, unless the node rotates a container's log file before Fluentd reads it. A larger `fluentd_memory` lets Fluentd absorb a longer outage before it pauses:

```bash
$ convox rack params set fluentd_memory=512Mi -r rackName
```

The value is a whole number of `Mi` or `Gi`, and with CLI 3.25.12 or later `convox rack params set` refuses any other form, even with `--force`.

See the provider-specific parameter pages for details:
- [fluentd_memory (AWS)](/configuration/rack-parameters/aws/fluentd_memory)
- [fluentd_memory (Azure)](/configuration/rack-parameters/azure/fluentd_memory)
- [fluentd_memory (GCP)](/configuration/rack-parameters/gcp/fluentd_memory)
- [fluentd_memory (DO)](/configuration/rack-parameters/do/fluentd_memory)

Values below `200Mi` leave Fluentd little room under load. On GCP, Azure, DigitalOcean and metal, the Fluentd in Rack version `3.25.11` uses about 26 MiB more memory at idle than earlier versions, so raise `fluentd_memory` to at least `200Mi` before updating a Rack that runs below it.

On an AWS Rack, [fluentd_disable](/configuration/rack-parameters/aws/fluentd_disable) turns Fluentd off entirely, for example when you run your own log collector.

## CloudWatch on AWS Racks

On AWS, two writers put data into the same CloudWatch log group for an App, `/convox/<rack>/<app>`. Fluentd ships the container output of the App's Services, Timers, Processes and Builds (see [Log Forwarding](#log-forwarding) for the Pods it does not collect), and the Rack controller writes Kubernetes events, deploy state transitions, and AWS resource provisioning messages. The Rack writes its own events to a separate group, `/convox/<rack>/system`, which is what `convox rack logs` reads. Fluentd writes the container output of Rack system Pods to the same group, including the router's Nginx error log and controller output in the `service/ingress-nginx/<pod>` streams and Nginx access logs in the `/nginx-access-logs` stream. On a Rack with `router_type=envoy-gateway`, the Envoy Gateway proxies and controller write to the same group (see [Router Logs](#router-logs)). To reduce the warning-level Nginx lines, add `error-log-level=error` to [nginx_additional_config](/configuration/rack-parameters/aws/nginx_additional_config). A Rack with `nginx_additional_config` set does not move to Envoy Gateway by itself (see [Envoy Gateway](/configuration/rack-parameters/aws/nginx_additional_config#envoy-gateway)).

This is why the whole-App view and the per-Service view show different content. `convox logs -a my-app` reads the CloudWatch group, so it returns container output and Rack-side event lines together. `convox logs -a my-app --service web` reads Pod logs directly through Kubernetes, so it returns container output only. CloudWatch applies the `--filter` pattern, which is why `--filter` narrows the whole-App view and is ignored when `--service` is set.

[cloudwatch_disable](/configuration/rack-parameters/aws/cloudwatch_disable) stops the Rack from creating, writing to, and reading its own CloudWatch log groups. While it is on, `convox logs -a my-app` and `convox rack logs` return empty output, and `convox logs -a my-app --service web` keeps working because it does not read CloudWatch. Fluentd is gated separately by [fluentd_disable](/configuration/rack-parameters/aws/fluentd_disable): with Fluentd still running, it continues to create the log groups and write container output into them.

[app_cloudwatch_disable](/configuration/rack-parameters/aws/app_cloudwatch_disable) stops both writers on the per-App groups and leaves `/convox/<rack>/system` alone, so the App groups stop being created and filled while `convox rack logs` keeps returning Rack events, Rack system Pod output, and router access logs. Neither parameter is a subset of the other: `cloudwatch_disable` stops one writer on both groups, `app_cloudwatch_disable` stops both writers on one group.

### Event Lines for Apps With a Hyphen in the Name

Before Rack version `3.25.5`, the Rack controller wrote Kubernetes events and deploy state transitions for an App whose name contains a hyphen into a group named after the first segment of that name, `/convox/<rack>/my-my-app` for an App called `my-app`. Container output from Fluentd always went to the correct group, so the App's own group was missing only the Rack-side lines.

Updating a Rack to `3.25.5` sends those lines to the App's own group, and `convox logs -a my-app` shows them from that point on. The group created under the wrong name keeps whatever it already holds. Convox never deletes log groups, so remove it in the CloudWatch console once you no longer need its contents.

## Elasticsearch on GCP, Azure, DigitalOcean and Metal Racks

On GCP, Azure, DigitalOcean and metal Racks, logs are stored in an Elasticsearch that runs inside the Rack. Fluentd writes the container output of every App's Services, Timers, Processes and Builds, and of the Rack's system Pods, to it (see [Log Forwarding](#log-forwarding) for the Pods it does not collect), and the Rack writes Kubernetes events and deploy state changes itself. Elasticsearch runs as two Pods, or one on a DigitalOcean Rack with `high_availability` set to `false`, each with its own persistent volume sized by `elasticsearch_disk` ([GCP](/configuration/rack-parameters/gcp/elasticsearch_disk), [Azure](/configuration/rack-parameters/azure/elasticsearch_disk), [DigitalOcean](/configuration/rack-parameters/do/elasticsearch_disk)).

`convox logs -a my-app` and `convox rack logs` read Elasticsearch. `convox logs -a my-app --service web` reads Pod logs directly through Kubernetes, so it returns container output only and keeps working while Elasticsearch is unavailable.

From Rack version `3.25.11`, reads from Elasticsearch behave as follows:

| Case | Behavior |
|---|---|
| `--no-follow` | prints every line from the start of the `--since` window up to the moment the command started, oldest first, then exits |
| Live stream | prints each line once. A line whose timestamp is up to 5 seconds older than the newest line already printed still prints when it arrives, so the output is not strictly in timestamp order |
| A line more than 5 seconds older than the newest line already printed | does not appear in the live stream; `--no-follow` shows it |
| `--filter` | on Rack version 3.25.12 or later, prints the lines whose message contains the text, case-sensitive and as plain text |
| `--tail <n>` | on Rack version 3.25.12 or later, prints the last `n` lines of the window, then the live stream when following. Lines still on their way to Elasticsearch when the window was read can print after them, even if they were written a few seconds before the command started; no line prints twice |

From Rack version `3.25.11`, lines Fluentd has read but not yet written to Elasticsearch wait on each node's disk in `/var/log/fluentd-buffers/elasticsearch`, readable by root only, and the next Fluentd Pod sends them. A Fluentd restart or a Rack update does not drop them, but can show a second or two of lines twice. After a downgrade below `3.25.11`, lines still waiting there arrive after the next update to `3.25.11` or later.

While Elasticsearch refuses writes, for example after its disk fills, Fluentd retries about every 30 seconds, so delivery resumes within about 30 seconds of Elasticsearch accepting writes again. If Fluentd's buffer fills first, it pauses reading container logs, and syslog forwarding pauses with it. Fluentd reconnects after an error, so it recovers on its own when Elasticsearch Pods are replaced.

On a metal Rack whose storage class does not allow volume expansion, raising `elasticsearch_disk` leaves the volumes at their size, and `convox rack logs` shows the refusal as an `ns=elastic at=expand` line with an `error=` field.

## Router Logs

Fluentd collects the nginx router and the Envoy Gateway Pods like other system Pods, so `convox rack logs` shows their lines and `syslog` receives them. Where the lines show depends on the [Ingress Router](/configuration/ingress-router) the Rack uses:

| Router | Collected | On AWS, streams of `/convox/<rack>/system` | On other providers, in `convox rack logs` |
|---|---|---|---|
| nginx | yes | public access lines in `/nginx-access-logs`. Error and controller output in `service/ingress-nginx/<pod>`. The internal router's lines, access lines included, in `service/ingress-nginx-internal/<pod>` | every line under `service/ingress-nginx/<pod>` |
| Envoy Gateway (`router_type=envoy-gateway`, Rack version `3.26.3` or later) | yes, proxies and controller | public access lines in the same `/nginx-access-logs` stream. Other proxy output in `service/envoy-gateway/<pod>`. The internal router's proxies, access lines included, in `service/envoy-gateway-internal/<pod>`. The controller in `service/envoy-gateway-controller/<pod>` | proxy lines, access lines included, under `service/envoy-gateway/<pod>` (GCP, Azure and metal). The controller's lines are there too |
| Contour (`router_type=contour`, AWS only) | no | none. Contour and its Envoy Pods are in neither CloudWatch nor `syslog` | not available |

The public access lines keep the `/nginx-access-logs` stream name on Envoy Gateway, so a saved query on that stream keeps finding them. On AWS, [`syslog_access_logs`](/configuration/rack-parameters/aws/syslog_access_logs) decides whether those lines also reach `syslog`. Every other router line is forwarded without it. `router_log_redact_params` masks query parameter values in the lines of the nginx router and of the Envoy Gateway proxies.

### Access Log Fields

| Router | Access line |
|---|---|
| nginx, the public router on AWS | one JSON object per request |
| nginx, the internal router on AWS and the router on GCP, Azure, DigitalOcean and metal | the ingress-nginx text format, which also carries the upstream address, status and response time |
| Envoy Gateway, public and internal, on every provider | one JSON object per request, with the fields of the AWS nginx line and no upstream fields |

The JSON line has 17 fields: `time`, `remote_addr`, `x_forwarded_for`, `request_id`, `remote_user`, `bytes_sent`, `request_time`, `status`, `vhost`, `request_proto`, `path`, `request_query`, `request_length`, `duration`, `method`, `http_referrer` and `http_user_agent`. `x_forwarded_for` holds the same addresses on both routers: the ones the client sent in `X-Forwarded-For`, followed by the address the router saw.

On an AWS Rack that moves from nginx to Envoy Gateway, these parts of the public access line change:

| Field | nginx | Envoy Gateway |
|---|---|---|
| `remote_addr` | the PROXY protocol source address, and `-` unless [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol) is `true` | the address the connection came from: the PROXY protocol source address with `proxy_protocol=true`, otherwise a node address |
| `remote_user` | the user name of HTTP basic authentication, `-` without one | always `-` |
| `request_time`, `duration` | JSON numbers, such as `0.003` | JSON strings, such as `"0.003"` |
| `http_referrer`, `http_user_agent` on a request without a `Referer` or `User-Agent` header | `"-"` | `null` |
| `request_query` on a request without a query string | `"-"` | `""` |
| `path` on a request for `/a%20b` | `/a b`, decoded | `/a%20b`, as sent |
| `request_proto` on an HTTP/2 request | `HTTP/2.0` | `HTTP/2` |
| `vhost` | the hostname without a port | keeps a port the client sent in `Host` |
| `request_id` when the client sends no `X-Request-ID` | 32 hexadecimal characters | a UUID |
| `x_forwarded_for` when the client sends `X-Forwarded-For` on two header lines | `1.2.3.4, 5.6.7.8, <address>` | `1.2.3.4,5.6.7.8, <address>` |
| Layout | fields in the order listed above, with a space after each colon | fields in alphabetical order, with no space after the colon |

A consumer that parses each line as JSON and reads `request_time` and `duration` as numbers needs a change. A filter that matches the line as text, such as `"status": 500`, no longer matches.

## Log Retention

On an AWS Rack, how long logs survive is a property of each CloudWatch log group. A log group Convox creates starts at 7 days while `cloudwatch_retention_in_days` is unset, and follows that parameter once it is set. A log group Fluentd creates has no retention policy, so it never expires, and neither does the EKS control plane log group.

[cloudwatch_retention_in_days](/configuration/rack-parameters/aws/cloudwatch_retention_in_days) sets a single retention period across the Rack system log group, every App log group, and the EKS control plane log group, or `Never` to stop them expiring. Left unset, Convox does not manage retention and every group keeps the value it already has. It requires Rack version `3.25.7` or later. An App overrides it for its own log group with [appSettings.awsLogs](/configuration/app-settings).

Setting `cloudwatch_retention_in_days`, or lowering it, deletes log data. CloudWatch applies the retention window to the data already in a group, so everything older than it is gone within hours, and raising the value later does not bring it back. A group that never expired until now, which is every group Fluentd created and the EKS control plane group, loses everything older than the window the first time you set a period.

On GCP, Azure, DigitalOcean and metal Racks, logs are kept in the Rack's Elasticsearch, so how much history a Rack keeps depends on how much it logs and on `elasticsearch_disk` ([GCP](/configuration/rack-parameters/gcp/elasticsearch_disk), [Azure](/configuration/rack-parameters/azure/elasticsearch_disk), [DigitalOcean](/configuration/rack-parameters/do/elasticsearch_disk)).

From Rack version `3.25.11`, the Rack checks Elasticsearch disk use every minute, and while any volume is 80% full or more it deletes the oldest day of logs, one day per check, until every volume is back under that mark. It never deletes the current day (UTC). A day of logs written on `3.25.11` or later is deleted once it is more than 365 days old, regardless of disk use. Logs written before the update are deleted only to free disk space. Each deletion writes an `ns=elastic at=retain` line to `convox rack logs`.

Logs written before the Rack updated to `3.25.11` are deleted first, before any day of newer logs, one App's whole pre-update history per check, largest first. On a Rack that updates with a volume already past the mark, these deletions start right after the update.

If Elasticsearch stopped accepting logs because its disk filled, the Rack lifts that block once there is room again, and logging resumes. When the current day's logs alone fill a volume, nothing can be deleted until the next UTC day, and the Rack writes `warning="only today's logs are left to delete"` to `convox rack logs` once an hour. Raise `elasticsearch_disk` on a Rack that reaches this point.

For long-term storage and analysis beyond CloudWatch or the Rack's Elasticsearch, forward logs to an external service with the syslog integration described above, or use [Monitoring and Alerting](/configuration/monitoring).

## See Also

- [Monitoring and Alerting](/configuration/monitoring) for setting up monitoring
- [Datadog Integration](/integrations/monitoring) for forwarding logs to Datadog
- [cloudwatch_retention_in_days](/configuration/rack-parameters/aws/cloudwatch_retention_in_days) for Rack-wide CloudWatch log retention
- [syslog](/configuration/rack-parameters/aws/syslog) and [syslog_tls_verify](/configuration/rack-parameters/aws/syslog_tls_verify) for forwarding logs from an AWS Rack
- [syslog_access_logs](/configuration/rack-parameters/aws/syslog_access_logs) for forwarding public router access logs from an AWS Rack
- [router_log_redact_params](/configuration/rack-parameters/aws/router_log_redact_params) for masking query parameter values in router logs
- [Ingress Router](/configuration/ingress-router) for the routers a Rack can use
- [elasticsearch_disk](/configuration/rack-parameters/gcp/elasticsearch_disk) ([Azure](/configuration/rack-parameters/azure/elasticsearch_disk), [DigitalOcean](/configuration/rack-parameters/do/elasticsearch_disk)) for the size of the Elasticsearch log volumes
