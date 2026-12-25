---
title: "Rack Settings"
description: "The Rack Settings page holds a Rack's Console controls: updates, endpoint privacy, metrics, webhook signing, cost tracking, GPU telemetry, and uninstall."
slug: rack-settings
url: /console/rack-settings
---
# Rack Settings

The Rack Settings page in the Console provides configuration controls for Rack-wide features. Open **Racks** in the Console sidebar, select a Rack, and click **Rack Settings** in the Rack's menu.

## Role Badge

A badge in the Rack header shows your effective role on the current Rack:

| Badge | Access Level |
|-------|-------------|
| Read-only | View Rack, Apps, settings, and the Rack's update history. Cannot modify, and cannot open install, update or uninstall logs. |
| Read+Write | Full operational access (deploy, scale, configure). |
| Administrator | All permissions including member management and destructive actions. |

The badge links to the role legend page for your organization. Pre-3.24.6 Racks do not display a role badge.

## General Settings

| Field | Description |
|-------|-------------|
| **Runtime** | The [runtime integration](/console/integrations) the Console uses to manage the Rack. |
| **Automatic Updates** | How often the Console updates the Rack: **Never**, **Hourly**, **Daily** at a chosen hour, or **Weekly** on a chosen day and hour. Hours are UTC. A V3 Rack is updated to the latest patch release of its minor version, and never to a new minor version. **Daily** and **Weekly** need a Pro plan or higher. |

Click **Save Changes** to apply.

## Security Settings

On V3 AWS Racks, **EKS Endpoint Privacy** sets who can reach the cluster's Kubernetes API endpoint. Choose a mode and click **Apply**. The Console starts a Rack update and opens the Rack's **Updates** page. The setting needs a Pro plan or higher. See [Cluster Endpoint Access](/installation/production-rack/aws#cluster-endpoint-access) for the modes.

## v3 Metrics Dashboard Settings

On V3 Racks at version 3.24.6 or later, the **Enable Metrics Agent** switch installs the Metrics Agent, which collects the metrics shown on the Console Dashboard and used by Alert Manager, and turns on metered billing for metrics. The Console also creates a dashboard for the Rack, with a starter set of panels when **Create Basic Panels** is checked. Turning the switch off asks for confirmation and uninstalls the agent. The card is not shown on a self-hosted Enterprise Console. See [Monitoring and Alerting](/configuration/monitoring).

## Webhook Signing

The Webhook Signing section manages the HMAC-SHA256 key the Rack uses to sign outbound webhooks in the `Convox-Signature` header. It appears on Racks running 3.24.6 or later. Key actions require the Administrator role; other users see a message that administrator access is required.

| Action | What it does |
|--------|--------------|
| **Generate first key** | Shown when the Rack has no key. Generates a key and sets it as the `webhook_signing_key` Rack parameter. The dialog shows the full key with **Copy**. |
| **Reveal** | Shows every active key with **Copy**, then clears them after a 30-second countdown. **Extend 30 seconds** adds time, up to three times. Each reveal is recorded in the Console audit log. |
| **Rotate** | Shown when the Rack has one key. Adds a new key ahead of the current one, and the dialog shows the full new key with **Copy** and a link to the Rack's updates. When the Rack update finishes, the Rack signs every webhook with both keys. |
| **Finish rotation** | Shown when the Rack has two or more keys, including keys set with the CLI. Lists each key by its last 4 characters. Choose the key your receivers use; the others are removed. |
| **Replace all keys with a new key** | Inside **Finish rotation**. Writes one new key in place of every current key, with no overlap. Use it for a lost or leaked key. |

![The Webhook Signing card during a rotation, with two masked keys and Finish rotation](/images/documentation/console/rack-settings/webhook-signing-rotation.png)

To rotate, click **Rotate**, give the new key to your receivers, then come back and click **Finish rotation**. While two or more keys are active, a banner shows that a rotation is in progress. Finishing works at any later time, including after the dialog is closed or the page is reloaded.

**Replace all keys with a new key** stops the old keys as soon as the Rack update finishes, so every receiver that verifies with them rejects deliveries until it has the new key. Until that update finishes, the Console also rejects the Rack's events, so events from those minutes do not reach the Console or its integrations.

Every key change is a Rack update. While the Rack is updating, the key actions are disabled with a notice and a link to the Rack's updates. The key cannot be cleared from the Console or the CLI.

See [Webhook Signing](/console/webhook-signing) for receiver verification instructions.

## Cost Tracking

The Cost Tracking card shows whether per-App spend accumulation is enabled on the Rack. Cost tracking powers budget caps, alerts, and auto-shutdown features.

**Current status** is displayed as an Enabled or Disabled badge.

**To toggle**, run the CLI command shown on the card:

```bash
$ convox rack params set cost_tracking_enable=true -r <rack-name>
```

Cost tracking requires Rack version 3.24.6 or later on AWS, 3.25.1 or later on Azure, and 3.25.9 or later on GCP. The card displays a version gate message on older Racks.

See [Cost Tracking](/management/cost-tracking) for setup and usage details.

## DCGM Exporter

The DCGM Exporter card shows whether the DCGM exporter, the source of GPU metrics on GPU nodes, is enabled on the Rack, with an Enabled or Disabled badge.

**To toggle**, run the CLI command shown on the card:

```bash
$ convox rack params set gpu_observability_enable=true -r <rack-name>
```

On an AWS Rack where the NVIDIA device plugin is off, the command on the card also sets `nvidia_device_plugin_enable=true`. The exporter needs Rack version 3.24.6 or later on AWS and 3.25.3 or later on GCP, and is not available on other providers. See [gpu_observability_enable](/configuration/rack-parameters/aws/gpu_observability_enable).

## GPU Telemetry Scraper

The GPU Telemetry Scraper card controls the Prometheus scraper that collects GPU metrics from DCGM exporters on each node.

**Prerequisites:**
- The DCGM Exporter (`gpu_observability_enable`) must be enabled first. The scraper toggle is locked until DCGM is active.
- Rack version 3.24.6 or later.

**Toggle** the scraper on or off directly from the card. The toggle responds immediately and stays interactive during transitions. Status states:

| Status | Meaning |
|--------|---------|
| Enabled | Scraper is running and collecting metrics |
| Enabling... | Rack update in progress to install the scraper |
| Disabled | Scraper is not installed |
| Disabling... | Rack update in progress to remove the scraper |
| Error: ... | Worker failure; admin reset may be available |

**Admin Reset:** When the scraper enters a frozen error state, administrators see a Reset link to clear it. The toggle remains interactive so you can request a new state regardless of the current error.

Toggling applies a non-disruptive Rack update. Running workloads are not affected.

See [GPU Observability](/observability/gpu-metrics) for Rack-side setup and [GPU Dashboard](/console/gpu-dashboard) for the Console monitoring view.

## System Read-only Root Filesystem

The System Read-only Root Filesystem card shows whether the Convox system containers run with a read-only root filesystem, with an Enabled or Disabled badge.

**To toggle**, run the CLI command shown on the card:

```bash
$ convox rack params set system_readonly_rootfs_enabled=true -r <rack-name>
```

The card needs Rack version 3.24.10 or later. See [system_readonly_rootfs_enabled](/configuration/rack-parameters/aws/system_readonly_rootfs_enabled).

## Rack API Password

The Rack API Password card replaces the password that the Console and the CLI use to reach the Rack API. It appears to users with write access to the Rack, on Racks the Console can rotate. Click **Rotate API Password**, then **Rotate** in the dialog. The Console runs a Rack update at the Rack's current version that generates a new password and stores it.

- The Rack API restarts on the new password.
- Anything that uses the current `RACK_URL` stops working. Apps that call the Rack through the system `RACK_URL` need a deploy.
- Access tokens stay valid until you run `convox rack access key rotate`.
- Terraform-managed settings changed by hand outside Convox are put back by the update.

The button is disabled while the Rack is updating. See [rotate_api_password](/configuration/rack-parameters/aws/rotate_api_password) for the same rotation from the CLI.

## Sandboxes

The Sandboxes card makes the Rack a target for [Convox Sandboxes](/sandboxes). An organization admin turns sandboxes on, chooses whether the Rack is the default target, and can set node labels, a limit on sandboxes running at once, a runtime class and the largest sandbox. The card shows the isolation level the Rack gives sandboxes. Sandboxes need Rack version 3.26.2 or later. See [Sandbox Targets](/sandboxes#sandbox-targets).

## Rack Uninstall

The Uninstall Rack card is a destructive action that permanently removes all Apps, resources, and infrastructure associated with the Rack. This action cannot be undone.

Click **Uninstall Rack** to open a confirmation dialog. The uninstall process tears down all Terraform-managed infrastructure for the Rack.

The uninstall log needs write access to the Rack. From Rack version 3.26.2, an AWS uninstall deletes network interfaces and the EKS cluster security group that the cluster delete leaves behind. From Rack version 3.26.3, it also deletes the security groups the AWS Load Balancer Controller created for the Rack. On a Rack whose VPC Convox created, when one of them cannot be deleted, the log ends with `could not delete <ids> in <vpc id>, delete them and retry the uninstall`; delete them in the AWS console, then uninstall again. On a Rack installed with [`vpc_id`](/configuration/rack-parameters/aws/vpc_id), the cleanup does not stop the uninstall, though an interface it could not delete can still hold up the delete of a subnet Convox created. See [Leftover Network Interfaces on AWS](/reference/cli/rack#leftover-network-interfaces-on-aws).

## See Also

- [CLI Rack Management](/management/cli-rack-management) for managing Racks from the command line
- [Console Rack Management](/management/console-rack-management) for moving Racks between CLI and Console
- [RBAC](/management/rbac) for configuring organization access controls
- [Autoscale Triggers](/console/autoscale-triggers) for Console-driven autoscaling
- [Service Detail](/console/service-detail#scaling) for the KEDA card, which is on a Service's Scaling tab
- [GPU Dashboard](/console/gpu-dashboard) for GPU telemetry visualization
- [Budget Management](/console/budget-management) for per-App spend tracking and caps
