---
title: "Resize a Cloud Machine"
description: "Change the size of a Convox Cloud Machine in place from the Console: which sizes are offered, how the change is billed, and the messages a refused resize shows."
slug: resize
url: /cloud/machines/resize
---

# Resize a Cloud Machine

A resize changes the CPU and memory of a Machine in place. The Machine keeps its name and its Apps, and the Apps keep running. You do not create a second Machine or move anything.

Resizing is done in the Convox Console. The CLI has no command for it: `convox cloud machines` lists Machines and shows the new CPU and memory after a resize.

## Requirements

| Requirement | Detail |
|-------------|--------|
| Access | Write access to the Machine. Administrators, users with the [CloudUser](/management/rbac#clouduser) role and custom roles with write access to **All Resources** have it. |
| Payment method | A card on file for the organization, added under **Organization > Billing**. |

## Resize a Machine

1. In the [Convox Console](https://console.convox.com), open **Cloud Machines** and click the Machine.
2. Open the **Settings** tab.
3. On the **Resize Machine** card, click **Resize Machine**.
4. Under **Select Size**, pick a size. The dialog states the monthly price of the size you picked.
5. Click **Resize to** followed by the size name.

![The Resize Machine dialog, with the Machine's current size and declared usage at the top and a badge on each size: Current, Fits, or Too small for current usage](/images/documentation/cloud/machines/resize/resize-machine.png)

The dialog closes when the resize is done. Each resize is recorded in the organization's audit log as `Resized machine <name> from <old size> to <new size>`.

## Which Sizes You Can Pick

The line at the top of the dialog shows what the Machine has now and what it is using:

```text
<name> currently has <cpu> and <memory> (<size>). Declared usage is <cpu> and <memory>.
```

Every size carries one badge:

| Badge | Meaning |
|-------|---------|
| **Current** | The size the Machine is on. It cannot be picked. |
| **Fits** | The declared CPU and memory usage are both at or below this size. It can be picked. |
| **Too small for current usage** | The declared CPU or memory usage is above this size. It cannot be picked. |

A Machine can move to any size that fits in one step, larger or smaller. To move to a size marked **Too small for current usage**, first lower the `count`, `cpu` or `memory` of the Services on the Machine, or remove an App, until the declared usage fits. See [Sizing and Pricing](/cloud/machines/sizing-and-pricing) for the CPU and memory of each size.

When the Machine's host is not responding, every size except the current one shows **Too small for current usage** and the resize has to wait until the Machine is reachable again.

## Billing

Machines are metered by the hour and invoiced monthly.

| Time | Billed at |
|------|-----------|
| Full hours the Machine ran before the resize | The old size |
| The hour in progress when you resize | The new size |
| Every hour after the resize | The new size |

A resize adds no separate charge and no credit. Cloud Databases are billed separately and a resize does not change them.

### Machines Created During Onboarding

A Machine created by the Console's onboarding has no billable size until onboarding is finished. Its **Resize Machine** card reads:

```text
This Machine is still on the onboarding size and is not billed. Select a plan to start it, or finish setup.
```

Picking a size here starts billing at that size. The hours before that are not billed.

## When a Resize Is Refused

The dialog shows the reason in a red banner and the Machine stays on its current size.

| Message | Cause | What to do |
|---------|-------|------------|
| `current usage <n>m cpu / <n>MB memory exceeds the <size> quota of <n>m cpu / <n>MB memory` | The Machine uses more than the size you picked provides. | Lower Service `count`, `cpu` or `memory`, then resize. |
| `failed to update machine quota: current usage <n>m cpu / <n>MB memory exceeds the requested quota of <n>m cpu / <n>MB memory` | Usage grew above the new size while the resize was running. | Lower usage, then resize again. |
| `organization does not have a payment method configured` | The organization has no card on file. | Add a card under **Organization > Billing**. |
| `failed to read machine usage: <error>` | The Machine's host did not answer. | Try again later. |
| `machine <name> was modified concurrently, please try again` | Another change to the Machine was saved at the same moment. | Resize again. |
| `user is not authorized to perform write action on resource(name/id: '<machine id>') of type: machine` | Your role has no write access to the Machine. | Ask an Administrator to resize it. |

## See Also

- [Machine Management](/cloud/machines) for creating, listing and deleting Machines
- [Sizing and Pricing](/cloud/machines/sizing-and-pricing) for the sizes and their prices
- [Limitations](/cloud/machines/limitations) for what a Machine does not support
- [convox cloud machines](/cloud/cli-reference/machines) for listing Machines from the CLI
