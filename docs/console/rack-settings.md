---
title: "Rack Settings"
description: "The Rack Settings page provides Console controls for Rack-wide features including cost tracking, GPU telemetry, KEDA, webhook signing keys, and Rack uninstall."
slug: rack-settings
url: /console/rack-settings
---
# Rack Settings

The Rack Settings page in the Console provides configuration controls for Rack-wide features. Navigate to it from the sidebar by selecting a Rack and clicking **Settings**.

## Role Badge

A badge in the Rack header shows your effective role on the current Rack:

| Badge | Access Level |
|-------|-------------|
| Read-only | View Rack, Apps, settings, and the Rack's update history. Cannot modify, and cannot open install, update or uninstall logs. |
| Read+Write | Full operational access (deploy, scale, configure). |
| Administrator | All permissions including member management and destructive actions. |

The badge links to the role legend page for your organization. Pre-3.24.6 Racks do not display a role badge.

## Cost Tracking

The Cost Tracking card shows whether per-App spend accumulation is enabled on the Rack. Cost tracking powers budget caps, alerts, and auto-shutdown features.

**Current status** is displayed as an Enabled or Disabled badge.

**To toggle**, run the CLI command shown on the card:

```bash
$ convox rack params set cost_tracking_enable=true -r <rack-name>
```

Cost tracking requires Rack version 3.24.6 or later on AWS, 3.25.1 or later on Azure, and 3.25.9 or later on GCP. The card displays a version gate message on older Racks.

See [Cost Tracking](/management/cost-tracking) for setup and usage details.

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

See [GPU Metrics](/observability/gpu-metrics) for Rack-side setup and [GPU Dashboard](/console/gpu-dashboard) for the Console monitoring view.

## KEDA Status

The KEDA card shows whether Kubernetes Event-Driven Autoscaling is enabled on the Rack. KEDA enables GPU utilization, inference queue depth, custom Prometheus, and message-queue autoscale triggers. CPU and memory autoscaling works without KEDA.

**To toggle**, run the CLI command shown on the card:

```bash
$ convox rack params set keda_enable=true -r <rack-name>
```

The card includes expandable examples for:
- Classic autoscale (CPU/memory targets, no KEDA required)
- KEDA-based autoscale (GPU, queue depth, CPU thresholds)
- Direct KEDA scaler (raw KEDA trigger config in convox.yml)

See [KEDA Autoscaling](/configuration/scaling/keda) for full documentation.

## Webhook Signing

The Webhook Signing section manages the HMAC-SHA256 key the Rack uses to sign outbound webhooks in the `Convox-Signature` header. It appears on Racks running 3.24.6 or later. Key actions require the Administrator role; other users see a message that administrator access is required.

| Action | What it does |
|--------|--------------|
| **Generate first key** | Shown when the Rack has no key. Generates a key and sets it as the `webhook_signing_key` Rack parameter. The dialog shows the full key with **Copy**. |
| **Reveal** | Shows every active key with **Copy**, then clears them after a 30-second countdown. **Extend 30 seconds** adds time, up to three times. Each reveal is recorded in the Console audit log. |
| **Rotate** | Shown when the Rack has one key. Adds a new key ahead of the current one, and the dialog shows the full new key with **Copy** and a link to the Rack's updates. When the Rack update finishes, the Rack signs every webhook with both keys. |
| **Finish rotation** | Shown when the Rack has two or more keys, including keys set with the CLI. Lists each key by its last 4 characters. Choose the key your receivers use; the others are removed. |
| **Replace all keys with a new key** | Inside **Finish rotation**. Writes one new key in place of every current key, with no overlap. Use it for a lost or leaked key. |

To rotate, click **Rotate**, give the new key to your receivers, then come back and click **Finish rotation**. While two or more keys are active, a banner shows that a rotation is in progress. Finishing works at any later time, including after the dialog is closed or the page is reloaded.

**Replace all keys with a new key** stops the old keys as soon as the Rack update finishes, so every receiver that verifies with them rejects deliveries until it has the new key. Until that update finishes, the Console also rejects the Rack's events, so events from those minutes do not reach the Console or its integrations.

Every key change is a Rack update. While the Rack is updating, the key actions are disabled with a notice and a link to the Rack's updates. The key cannot be cleared from the Console or the CLI.

See [Webhook Signing](/console/webhook-signing) for receiver verification instructions.

## Sandboxes

The Sandboxes card makes the Rack a target for [Convox Sandboxes](/sandboxes). An organization admin turns sandboxes on, chooses whether the Rack is the default target, and can set node labels, a limit on sandboxes running at once, a runtime class and the largest sandbox. The card shows the isolation level the Rack gives sandboxes. Sandboxes need Rack version 3.26.2 or later. See [Sandbox Targets](/sandboxes#sandbox-targets).

## Rack API Password

The Rack API Password card replaces the password that the Console and the CLI use to reach the Rack API. It appears to users with write access to the Rack, on Racks the Console can rotate. Click **Rotate API Password**, then **Rotate** in the dialog. The Console runs a Rack update at the Rack's current version that generates a new password and stores it.

- The Rack API restarts on the new password.
- Anything that uses the current `RACK_URL` stops working. Apps that call the Rack through the system `RACK_URL` need a deploy.
- Access tokens stay valid until you run `convox rack access key rotate`.
- Terraform-managed settings changed by hand outside Convox are put back by the update.

The button is disabled while the Rack is updating. See [rotate_api_password](/configuration/rack-parameters/aws/rotate_api_password) for the same rotation from the CLI.

## Rack Uninstall

The Uninstall Rack card is a destructive action that permanently removes all Apps, resources, and infrastructure associated with the Rack. This action cannot be undone.

Click **Uninstall Rack** to open a confirmation dialog. The uninstall process tears down all Terraform-managed infrastructure for the Rack.

The uninstall log needs write access to the Rack. From Rack version 3.26.2, an AWS uninstall deletes network interfaces and the EKS cluster security group that the cluster delete leaves behind. On a Rack whose VPC Convox created, when one of them cannot be deleted, the log ends with `could not delete <ids> in <vpc id>, delete them and retry the uninstall`; delete them in the AWS console, then uninstall again. On a Rack installed with [`vpc_id`](/configuration/rack-parameters/aws/vpc_id), the cleanup does not stop the uninstall, though an interface it could not delete can still hold up the delete of a subnet Convox created. See [Leftover Network Interfaces on AWS](/reference/cli/rack#leftover-network-interfaces-on-aws).

## See Also

- [CLI Rack Management](/management/cli-rack-management) for managing Racks from the command line
- [Console Rack Management](/management/console-rack-management) for moving Racks between CLI and Console
- [RBAC](/management/rbac) for configuring organization access controls
- [Autoscale Triggers](/console/autoscale-triggers) for Console-driven autoscaling
- [GPU Dashboard](/console/gpu-dashboard) for GPU telemetry visualization
- [Budget Management](/console/budget-management) for per-App spend tracking and caps
