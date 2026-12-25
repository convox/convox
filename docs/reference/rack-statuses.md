---
title: "Rack Statuses"
description: "Rack statuses report each Rack's lifecycle state, from installing through running, updating and uninstalling, with where to read it and what you can do in each."
slug: rack-statuses
url: /reference/rack-statuses
---
# Rack Statuses

Every Rack has a status that reflects its infrastructure lifecycle state. The status is shown on the Console **Racks** page and by the CLI with `convox racks`.

`convox rack` is not the place to read it: on a V3 Rack its `Status` line always reads `running`, including while an update is in progress.

## Status Reference

| Status | Description | Available Actions |
|--------|-------------|-------------------|
| `installing` | The Rack is being installed. Terraform is provisioning cloud infrastructure (VPC, EKS/GKE/AKS cluster, load balancers, etc.). | Wait for installation to complete. The Console card is non-interactive during this state. |
| `incomplete` | The installation failed. The Console runs an uninstall of the partly provisioned resources after a failed install. | Uninstall the Rack, then install it again. The Console opens the uninstall dialog on click. |
| `running` | The Rack is installed and no install, update or uninstall is in progress. | Full access: deploy Apps, manage parameters, update the Rack version, view metrics, configure settings. |
| `updating` | A parameter change or version update is in progress. Terraform is applying infrastructure changes. | View the Rack, Apps, and settings. Wait for the update to complete. Do not submit additional parameter changes until the update finishes (state lock will reject them). |
| `uninstalling` | The Rack is being uninstalled. Terraform is destroying all cloud infrastructure. | Wait for the uninstall to complete. The Console opens the uninstall progress dialog on click. |
| `failed` | An uninstall did not complete. | Retry the uninstall to clean up remaining resources. The Console opens the uninstall dialog on click. See [A rack uninstall is stuck or failed](/help/troubleshooting#a-rack-uninstall-is-stuck-or-failed). |
| `unknown` | The Console cannot reach the Rack API to determine the Rack's status. | The Console shows cached data with a stale-data banner. Navigate into the Rack to access cached App lists, settings, update history, and the Uninstall action. |

A V2 Rack in the same Console reports its own status and can also show `converging`, `rollback` and `deleting`. A V3 Rack never has these three.

## Status Transitions

```text
installing ──► running ──► updating ──► running
    │              │
    │              └──► uninstalling ──► (removed)
    │                        │
    │                        └──► failed ──► uninstalling
    │
    └──► incomplete ──► uninstalling ──► (removed)
```

An update that fails returns the Rack to `running`. The failure is in the Rack's update history in the Console, or in the output of the command for a self-managed Rack.

## Console Behavior by Status

The Console adjusts its behavior based on Rack status:

- **Polling frequency**: 5 seconds for `installing`, `updating` and `uninstalling`. 30 seconds for every other status.
- **Card interactivity**:
  - `running`, `updating` and `unknown`: click navigates into the Rack detail view
  - `uninstalling`, `incomplete`, `failed`: click opens the uninstall dialog
  - `installing`: card is non-interactive
- **Stale-data handling**: when a Rack probe fails, the Console marks the status as `unknown` and displays a banner on all sub-pages indicating that data may be out of date.

## CLI Commands

List your Racks with their statuses:

```bash
$ convox racks
NAME             PROVIDER  STATUS
acme/production  aws       updating
acme/staging     aws       running
```

| Rack | What `STATUS` shows |
|------|---------------------|
| Console-managed | The status the Console holds for the Rack, from the table above |
| Self-managed | `updating` while a Terraform run on this machine holds the Rack's state lock, `running` otherwise, and `unknown` for a Rack with no API endpoint yet |

View Rack parameters, which also tells you whether an update of a Console-managed Rack is still in progress:

```bash
$ convox rack params
```

While a Console-managed Rack is updating, `convox rack params` fails with:

```text
ERROR: state is locked for rack: acme/production reason: rack is updating
```

Wait and retry.

## Waiting for Updates

| Rack | How an update runs | How to tell that it finished |
|------|--------------------|------------------------------|
| Console-managed | `convox rack params set` and `convox rack update` return as soon as the Console accepts the change, before the infrastructure change has started | `convox racks` shows `running` again, and `convox rack params` lists the parameters without the state-lock error |
| Self-managed | The command runs Terraform on your machine and prints its output | The command returns |

Do not use `convox rack` to wait for an update. Its `Status` line reads `running` throughout.

Typical update times:
- Simple parameter changes: 2-8 minutes
- Node type or architecture changes: 10-30 minutes
- KEDA, Karpenter, or GPU feature toggles: 10-30 minutes

## See Also

- [App Statuses](/reference/app-statuses) for the App lifecycle
- [Console Rack Management](/management/console-rack-management) for moving Racks between CLI and Console
- [CLI Rack Management](/management/cli-rack-management) for managing Racks from the command line
