---
title: "node_os_maintenance_window"
description: "The node_os_maintenance_window Azure rack parameter sets the weekly window in which AKS starts automatic node OS image upgrades. Unset by default."
slug: node_os_maintenance_window
url: /configuration/rack-parameters/azure/node_os_maintenance_window
---

# node_os_maintenance_window

## Description

AKS replaces a cluster's nodes when it ships a new node OS image. The `node_os_maintenance_window` parameter sets the weekly window in which AKS starts these automatic upgrades, for every node pool of the Rack, additional and build node pools included.

The window sets when an upgrade starts. An upgrade that is still running when the window ends can finish after it. AKS treats maintenance windows as best effort and can go outside them for urgent maintenance. See [planned maintenance](https://learn.microsoft.com/en-us/azure/aks/planned-maintenance) in the AKS documentation.

## Default Value

The parameter is unset by default, and AKS picks the time.

## Accepted Values

A day, a start time and a length, separated by single spaces, such as `Sunday 06:00 4h`:

| Part | Accepted |
|------|----------|
| Day | `Sunday` to `Saturday`, written in full and capitalized |
| Start time | `00:00` to `23:59`, with two digits for the hour, in UTC |
| Length | `4h` to `24h`, in whole hours. AKS does not accept a window shorter than 4 hours |

The window repeats every week. A Rack has one window. An empty value clears it.

The CLI refuses any other format, also with `--force`:

```text
ERROR: param 'node_os_maintenance_window' must be a day, a start time in UTC and a length from 4h to 24h, such as 'Sunday 06:00 4h'
```

## Use Cases

- **Planned node replacements**: have AKS start node OS upgrades at a time of low traffic.
- **A window that survives Rack updates**: a window set in Azure is removed by the next Rack update, and a window set with the parameter is kept.

## Setting the Parameter

The value contains spaces, so quote it. This starts node OS upgrades on Sundays between 06:00 and 10:00 UTC:

```bash
$ convox rack params set node_os_maintenance_window="Sunday 06:00 4h" -r rackName
Updating parameters... OK
```

Clear the window:

```bash
$ convox rack params set node_os_maintenance_window= -r rackName
Updating parameters... OK
```

The window is in place when the Rack update finishes, not when the command returns. AKS asks for at least 15 minutes between the change and the start of the window.

| Case | Result |
|------|--------|
| The parameter is set, changed or cleared | No node is replaced by the change |
| A window was added in Azure while the parameter is unset | The next Rack update or `convox rack params set` removes it |
| A window was added in Azure, and the parameter is then set | The parameter's window replaces it, and its blocked dates are lost. You do not need to delete it first |
| A Rack with a window added in Azure updates to `3.26.3` | The update removes the window. Set the parameter after the update |

## Viewing Current Configuration

```bash
$ convox rack params -r rackName
```

The parameter is listed only once it is set. `convox rack params -g nodes -r rackName` shows it with the other node parameters.

## Additional Information

- **Kubernetes version upgrades are not covered.** They run during a Rack update. See [k8s_version_pin](/configuration/rack-parameters/azure/k8s_version_pin) for moving a Rack to a Kubernetes patch.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first. Update the Rack to `3.26.3` before you set the parameter: on a Rack below `3.26.3` the value has no effect, and the Rack update removes it with `NOTICE: removing parameters not supported by version <version>: node_os_maintenance_window`.
- **Downgrade:** downgrading below `3.26.3` removes the window.
- **Providers:** Azure only.

## See Also

- [k8s_version_pin](/configuration/rack-parameters/azure/k8s_version_pin) for Kubernetes patch upgrades
- [additional_node_groups_config](/configuration/rack-parameters/azure/additional_node_groups_config) and [additional_build_groups_config](/configuration/rack-parameters/azure/additional_build_groups_config) for the additional and build node pools the window also covers
- [high_availability](/configuration/rack-parameters/azure/high_availability) for how the router and the Rack API behave when a node is drained
