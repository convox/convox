---
title: "Autoscale Triggers Override"
description: "Enable, edit, and disable per-Service autoscaling from the Console without editing convox.yml, using CPU, memory, GPU, or queue depth triggers that persist."
slug: autoscale-triggers
url: /console/autoscale-triggers
---
# Autoscale Triggers Override

The Console provides a per-Service autoscale configuration that lets you enable, edit, and disable autoscaling through the UI without editing `convox.yml`. Console-driven autoscale settings persist across deploys.

## Autoscale States

Each Service displays one of three autoscale states under **Autoscale Settings** in its Scaling tab:

| State | Badge | Action |
|---|---|---|
| Not configured | `Not configured` | Enable autoscale |
| From `convox.yml` | `From convox.yml` | Override autoscale |
| Override active | `Override active` | Disable override |

**Not configured:** The Service has no autoscaling defined in `convox.yml` and no Console override. The Service runs at a fixed replica count.

**From convox.yml:** The Service has autoscaling defined in `convox.yml` (via `scale.autoscale`, `scale.targets`, or `scale.count: N-M`). A Service that scales through `scale.keda` triggers shows this state from Rack version 3.26.2, on a Rack with `keda_enable=true`, once its ScaledObject exists. The Console displays the configured thresholds and offers an Override autoscale action. Raw KEDA triggers (`scale.autoscale.custom` or `scale.keda.triggers`) appear as a read-only **Custom KEDA triggers** row that reads `N in convox.yml`; the Console does not edit them, and the row is hidden while an override is active.

**Override active:** A Console-driven autoscaler is managing this Service. The `convox.yml` autoscale configuration is preserved but inactive until the override is disabled.

## Trigger Types

| Type | Requirements |
|---|---|
| CPU utilization | Works on every Rack |
| Memory utilization | Works on every Rack |
| GPU utilization | `keda_enable=true`, [`prometheus_url`](/configuration/rack-parameters/aws/prometheus_url) set on the Rack, and `scale.gpu.count >= 1` in `convox.yml` |
| Inference queue depth | `keda_enable=true` and `prometheus_url` set on the Rack |

CPU and memory triggers work on any Rack. GPU utilization and inference queue depth triggers require [KEDA](/configuration/scaling/keda) and a Prometheus URL on the Rack.

GPU triggers also require the Service to declare GPU resources in `convox.yml`. Without a GPU reservation, the trigger has no metrics to scale on. The dialog disables a trigger whose requirements are not met and names the missing one, for example `Requires KEDA. Enable via the card above.` or `Enable GPU Telemetry on the rack settings page to use this trigger.`

## Enable / Override / Disable

### Enable Autoscale

Click **Enable autoscale** on a Service with no autoscale configuration. The dialog asks for:

- **Min replicas** (defaults to the Service's minimum count, or its current replica count)
- **Max replicas** (defaults to the highest of the Service's maximum count, three times its current replica count, and 5)
- **Trigger checkboxes:** Select the trigger types to enable. Each row has a threshold input with a default value (CPU 70%, Memory 80%, GPU utilization 75%, Inference queue depth 100).

At least one trigger must be selected to save.

### Override Autoscale

Click **Override autoscale** on a Service with existing `convox.yml` autoscale settings. The dialog pre-populates with the current thresholds from the manifest. Uncheck a trigger to remove it from the override, then click **Save override**.

![The Override autoscale dialog with the replica bounds and the four triggers](/images/documentation/console/autoscale-triggers/override-dialog.png)

### Edit Thresholds

When an override is active, each threshold cell in the Scaling tab shows a pencil icon. Click to edit the value inline. Changes take effect without re-enabling the full override.

### Disable Override

Click **Disable override** to remove the Console-driven autoscaler. The Rack then recreates the autoscaler `convox.yml` declares, if any, without a deploy; if it cannot, the next deploy does. If the manifest has no autoscale block, the Service returns to a fixed replica count.

## CLI Commands

The same operations are available from the CLI:

```bash
$ convox services triggers enable web --min 1 --max 5 --cpu 70 -a my-app
$ convox services triggers disable web -a my-app
$ convox services triggers threshold-set web --type cpu --threshold 80 -a my-app
```

The `--type` argument accepts `cpu`, `memory`, `gpu`, or `queue`.

## What Persists Across Deploys

Console-driven autoscale settings persist across deploys. The autoscaler continues running with the same thresholds and replica bounds regardless of new releases.

When the override is disabled, the Console-driven autoscaler is removed and the `convox.yml` autoscale configuration is restored, at the latest by the next deploy (or autoscaling is removed if the manifest has none).

## Limitations

The Console override covers the four trigger types listed above. Advanced autoscale configuration stays in `convox.yml`:

- Cooldown, polling interval, and stabilization window settings
- Custom KEDA triggers (`scale.keda.triggers` block for SQS, Pub/Sub, custom Prometheus queries)
- Vertical Pod Autoscaler (independent of triggers)

**Important for `scale.keda.triggers` users:** Enabling a Console override replaces any custom KEDA triggers with the four Console-managed trigger types. Disabling the override restores them, as described in [Disable Override](#disable-override).

**Services with `scale.autoscale.http`:** From Rack version `3.26.3`, an override that includes a GPU utilization or inference queue depth trigger keeps the Service's [`http` trigger](/configuration/scaling/keda#http-scale-to-zero) running beside the override's triggers. While that override is active, a Release that adds, removes or changes `scale.autoscale.http` on the Service is refused at promote with `service <name>: scale.autoscale.http can not change while a triggers override is active. Turn the override off in the Console, then deploy again`. An override with only CPU or memory triggers does not keep the `http` trigger, so the Service does not scale on requests while that override is on.

## Authorization

Autoscale trigger actions require the Read+Write role on the App, the same permission level as deploy, scale, and environment edits. Each action is recorded in the audit log with the acting user's email.

## Requirements

Requires Rack version 3.24.6 or later. The Console displays an upgrade-required message when targeting an older Rack.

## Operational Notes

- **Scale to zero:** CPU and memory triggers require `min >= 1`. To enable scale-to-zero from an override, use GPU or queue depth triggers (which require KEDA). To scale to zero on HTTP traffic, use [`scale.autoscale.http`](/configuration/scaling/keda#http-scale-to-zero) in `convox.yml`.
- **Threshold propagation:** After editing a threshold, the new value takes effect within 15 to 30 seconds.

## See Also

- [KEDA Autoscaling](/configuration/scaling/keda)
- [Service Detail](/console/service-detail)
- [Scaling](/configuration/scaling)
