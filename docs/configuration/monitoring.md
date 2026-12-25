---
title: "Monitoring and Alerting"
description: "Convox provides integrated metrics collection and alerting, with dashboards, custom panels via Smart Queries or PromQL, and configurable threshold alerts."
slug: monitoring-and-alerting
url: /configuration/monitoring
---
# Monitoring and Alerting

Convox provides integrated metrics collection and alerting capabilities that give you comprehensive visibility into your applications and infrastructure. Built directly into the Convox platform, monitoring requires no additional tools or complex configuration.

## Monitoring Capabilities

Convox Monitoring and Alerting offers:

- **Automatic metrics collection** from your racks and applications
- **Pre-configured dashboards** with essential infrastructure metrics
- **Custom panel creation** using Smart Queries or PromQL
- **Intelligent alerting** with configurable thresholds and notifications
- **Integration** with your existing Convox workflow

## Enabling Metrics Collection

Metrics collection is enabled for each Rack on its Rack Settings page. The setting needs a V3 Rack at version 3.24.6 or later. The card is not shown on a self-hosted Enterprise Console.

### Steps to Enable

1. Open **Racks** in the Console sidebar and select your Rack
2. Click **Rack Settings** in the Rack's menu
3. Find the **v3 Metrics Dashboard Settings** card
4. Leave **Create Basic Panels** checked to have a dashboard with the [default panels](#default-dashboards) created for the Rack
5. Turn on the **Enable Metrics Agent** switch

![The v3 Metrics Dashboard Settings card with the status line, the Enable Metrics Agent switch and Create Basic Panels](/images/documentation/configuration/monitoring/metrics-agent.png)

Enabling the Metrics Agent turns on metered billing for metrics. If the organization has no payment card on file, the Console opens the **Billing** page instead. Add a card, then turn the switch on again.

The card's status line reads `Status: Enabling... (1-3 minutes)` while the Metrics Agent installs and `Status: Enabled` when it is installed. Turning the switch on or off applies a Rack update that does not affect running workloads.

Once enabled, the Metrics Agent installs into your Rack and begins collecting performance data from all running Services.

### Disabling Metrics Collection

Turn the **Enable Metrics Agent** switch off and click **Uninstall** in the confirmation dialog. The Metrics Agent is removed from the Rack, metrics collection stops, and the Rack's metrics are no longer available on the Dashboard.

### Setting `prometheus_url` for GPU telemetry

An AWS Rack does not find a Prometheus on its own. It reads GPU telemetry from the endpoint in the [`prometheus_url`](/configuration/rack-parameters/aws/prometheus_url) Rack parameter, and the Console shows that telemetry in the GPU columns of the [Service detail](/console/service-detail) page.

When the Console installs a Prometheus on the Rack, it sets `prometheus_url` to that Prometheus with a Rack update. It never replaces a URL you set yourself. When that Prometheus is removed, the Console clears the parameter.

| Installed by | `prometheus_url` |
|--------------|------------------|
| **Enable Metrics Agent** | `http://convox-kube-prometheus-sta-prometheus.convox-monitoring.svc.cluster.local:9090` |
| **Enable GPU Telemetry Scraper** in [Rack Settings](/console/rack-settings#gpu-telemetry-scraper), with the Metrics Agent off | `http://prometheus-gpu-metrics-server.kube-system.svc.cluster.local:80` |

To point the Rack at a Prometheus you run yourself, or to set the value by hand, run:

```bash
$ convox rack params set prometheus_url=<url> -r <rack-name>
```

The GPU columns show a dash until `prometheus_url` is set, which on a Rack where the Console installed the Prometheus is when that Rack update finishes.

## Default Dashboards

When you enable metrics with **Create Basic Panels** checked, the Console creates a dashboard named after the Rack with these panels:

| Panel | Shows |
|-------|-------|
| **Rack CPU Utilization (%)** | CPU usage as a percentage of total cluster CPU capacity |
| **Rack Memory Utilization (%)** | Memory usage as a percentage of total cluster memory capacity |
| **Pod Status Distribution** | Current distribution of pod phases (Running, Pending, Failed and so on) |
| **Rack CPU Usage vs Requests (%)** | Actual CPU usage compared to requested CPU |
| **Rack Memory Usage vs Requests (%)** | Actual memory usage compared to requested memory |
| **Rack Network I/O (MB/s)** | Network throughput over time |
| **API Server Request Rate (/s)** | Kubernetes API server requests per second |
| **Rack Total Node (Instance) Count** | Number of nodes in the Rack |
| **Rack Application Count** | Number of Apps on the Rack |

## Custom Panels

Create custom panels to track specific metrics that matter to your applications.

### Creating a Panel

1. Open **Dashboard** under **Observability** in the Console sidebar. When the organization has a V2 Rack, the entry reads **V3 Dashboard**.
2. Click **Create Panel** (Administrators only)
3. Configure your panel:
   - **Panel Name**: Descriptive name for your panel
   - **Description**: Optional details about what the panel tracks
   - **Chart Type**: Visualization type (automatically set for Smart Queries)
   - **Time Range**: The window the panel shows

### Adding Queries

Panels can contain multiple queries to compare different metrics or services. Click **Add Query** and choose **Smart Query** or **Custom Query**.

#### Smart Queries

Smart Queries are pre-configured queries that make metric selection intuitive:

1. Select a metric from the **Metrics** menu
2. Select your **Rack** from the dropdown
3. Choose **All Apps** or select a specific application
4. Choose **All Services** or select a specific service
5. Click **Generate Preview** to verify the query

![The Create Dashboard Panel dialog with a Smart Query and its preview](/images/documentation/configuration/monitoring/create-panel.png)

The **Metrics** menu groups the Smart Query metrics under Cluster Overview, CPU, Memory, Storage, Network, Workload Health, and Container Activity.

#### Custom Queries

A Custom Query takes any PromQL query. Select a **Rack** on the query if you want to build alerts on it.

### Panel Management

- **Generate Preview**: View your panel before saving
- **Create Panel**: Save the panel to your dashboard
- **Edit/Delete**: Modify existing panels using the panel controls

## Alerting

Set up intelligent alerts to be notified when your applications exceed defined thresholds.

### Creating Alert Rules

1. Open **Alert Manager** under **Observability** in the Console sidebar
2. Click the plus button (**Create an alert**)
3. Configure your alert in the **Create New Alert** dialog and click **Create**:

![The Create New Alert dialog with a rule filled in](/images/documentation/configuration/monitoring/create-alert.png)

An alert is built on a query of an existing dashboard panel, so the Rack needs the Metrics Agent enabled and at least one panel.

#### Basic Configuration
- **Rule Name**: Descriptive name for the alert
- **Severity**: Critical, Warning, or Info
- **Panel**: Select the panel containing the metric to monitor
- **Query**: Choose the specific query within the panel

#### Conditions
- **Condition**: The comparison against the threshold: greater, less, greater or equal, less or equal, or equal
- **Threshold**: The value that triggers the alert
- **Alert After (seconds)**: How long the condition must persist before triggering
- **Alert Repeat Interval (Seconds)**: How long to keep the alert active once triggered
- **Save Threshold on Dashboard Panel**: Also draws the threshold on the panel

#### Documentation
- **Summary**: Brief description used in alert notifications
- **Description**: Detailed explanation of what the alert monitors
- **Labels**: Key-value pairs for organizing and routing alerts

### Alert Management

The Alert Manager page shows:
- **Active Alerts**: Currently firing alerts
- **Total Alerts**: All configured alert rules
- **Monitoring Status**: `All Systems Normal`, or `Alerts Detected` while an alert is firing
- A table of all alert rules with their **State**, **Name**, **Severity**, **Rack** and **Labels**

## Notifications

Configure notification integrations to receive alerts where your team works.

### Supported Integrations

- **Slack**: Send alerts directly to Slack channels
- **Discord**: Deliver notifications to Discord channels

A notification integration receives `alert:firing` and `alert:resolved` events along with the organization's other events. See [Notifications](/console/notifications).

### Setting Up Notifications

1. Open **Organization > Integrations** in the Console sidebar
2. Select the **Notification** tab
3. Click the **+** button and select **Slack** or **Discord**
4. Complete the OAuth authorization flow

## Best Practices

### Panel Organization
- Create panels that group related metrics for easier analysis
- Use descriptive names and descriptions for panels and queries
- Combine multiple services in a single panel to compare performance

### Alert Configuration
- Set appropriate thresholds based on your application's normal operating ranges
- Use **Alert After (seconds)** to avoid alert noise from temporary spikes
- Include clear summaries and descriptions for faster incident response
- Apply consistent labeling for better alert organization

### Monitoring Strategy
- Start with default panels to understand baseline performance
- Create custom panels for application-specific metrics
- Set up alerts for critical thresholds that require immediate attention
- Review and adjust alert thresholds based on historical data

## Troubleshooting

### Metrics Not Appearing
- Verify the Metrics Agent is enabled in Rack Settings
- Wait a few minutes for the agent to fully initialize
- Check that your applications are running and generating metrics

### Alert Issues
- Ensure alert conditions and thresholds are correctly configured
- Verify notification integrations are properly set up
- Check alert timing settings (**Alert After (seconds)**, **Alert Repeat Interval (Seconds)**)

### Performance Impact
Convox monitoring is designed to have minimal impact on your applications. The Metrics Agent collects data efficiently without affecting application performance.

## Command Line Interface

While monitoring is primarily managed through the Convox Console, you can view application logs using the CLI:

```bash
# View application logs
convox logs -a myapp

# Filter logs by service
convox logs -a myapp --service web

# View logs for a specific time period
convox logs -a myapp --since 1h

# Stream application logs (default behavior)
convox logs -a myapp
```

## Known Limitations

- **Rack-only users (no Convox Console connection)** do not have access to GPU-observability Prometheus charts. The DCGM exporter still installs via `gpu_observability_enable=true`, but no Prometheus chart scrapes it. Connect to Convox Console and enable monitoring to restore full functionality.
- **GPU observability on GCP.** GCP racks also support the DCGM exporter via [`gpu_observability_enable`](/configuration/rack-parameters/gcp/gpu_observability_enable) (GKE manages the NVIDIA device plugin, so no separate device-plugin parameter is required). The exporter exposes metrics on port 9400 through a `dcgm-exporter` ClusterIP Service in `kube-system` and through `prometheus.io/*` pod annotations. `serviceMonitor` is disabled on the chart, so a Prometheus Operator setup needs its own `ServiceMonitor` or annotation-based discovery. Google Managed Prometheus does not read `prometheus.io/*` annotations at all: it collects through a `PodMonitoring` resource that you create yourself, and Convox does not create one. GCP racks do not deploy a Convox-managed Prometheus and do not wire `prometheus_url`, so the Console GPU columns and the Console GPU dashboards are AWS-only for now; on GCP, point your own Prometheus and Grafana at the exporter.
- **`monitoring_metrics_provisioned` has been replaced.** Monitoring is now configured in the Convox Console (Rack Settings, **v3 Metrics Dashboard Settings**, **Enable Metrics Agent**) rather than via rack parameters.
- **Chart-version overrides require a Disable→Enable cycle to take effect.** Setting [`prometheus_gpu_metrics_chart_version`](/configuration/rack-parameters/aws/prometheus_gpu_metrics_chart_version) or [`prometheus_gpu_metrics_retention`](/configuration/rack-parameters/aws/prometheus_gpu_metrics_retention) on a rack with monitoring enabled does not immediately re-deploy. The new value applies on the next Disable→Enable cycle from the Console.
- **The Console GPU columns require `prometheus_url` to be set.** The Rack does not find a Prometheus on its own. The Console sets the parameter when it installs one. See "Setting `prometheus_url`" above.
- **DCGM without monitoring**: setting `gpu_observability_enable=true` on the rack without enabling monitoring in the Console results in DCGM running with no scraper. Dashboards remain empty until monitoring is enabled in the Console.
- **Prometheus-backed autoscaling needs `prometheus_url`.** `scale.autoscale.gpuUtilization` and `scale.autoscale.queueDepth` triggers without a per-trigger `prometheusUrl` read the Rack's `prometheus_url`. The Console sets it when it installs a Prometheus. On any other Rack, set it yourself. CPU-, memory-, and `scale.keda.triggers`-based autoscale (e.g. `aws-sqs-queue`, `kafka`, `cron`) continue to work without a Prometheus URL.
- **Downgrading a 3.24.x Rack to 3.24.5 with monitoring enabled requires preparation.** Console-installed `prometheus-gpu-metrics` chart in `kube-system` conflicts with 3.24.5's rack-managed chart. **Before downgrading:** turn off **Enable GPU Telemetry Scraper** and **Enable Metrics Agent** in Rack Settings, wait ~5 minutes for chart uninstall to complete, then run `convox rack update 3.24.5 -r <rack-name>`.
- **The memory budget of the Prometheus that the GPU Telemetry Scraper installs** is typically <500Mi. Its chart includes the upstream default scrape jobs (kubernetes-pods, kubernetes-service-endpoints, kubernetes-nodes) in addition to the DCGM scrape. Larger clusters may need to reduce retention via [`prometheus_gpu_metrics_retention`](/configuration/rack-parameters/aws/prometheus_gpu_metrics_retention).

## See Also

- [Logging](/configuration/logging) for configuring log collection
- [Datadog Integration](/integrations/monitoring) for detailed Datadog setup instructions
- [`prometheus_url`](/configuration/rack-parameters/aws/prometheus_url) for the Prometheus endpoint behind the GPU columns
- [`gpu_observability_enable`](/configuration/rack-parameters/aws/gpu_observability_enable) for the DCGM exporter rack parameter
