---
title: "Rack Roles"
description: "Rack Roles control who can perform sensitive Rack-level operations in the Console, separate from the per-App RBAC roles that govern who can deploy an App."
slug: rack-roles
url: /console/rack-roles
---
# Rack Roles

Rack Roles control who can perform sensitive Rack-level operations in the Console. This is separate from the per-App RBAC roles documented at [Console RBAC](/management/rbac). Rack Roles answer "who can manage this Rack" while App roles answer "who can deploy this App."

## Organization Administrator vs. Member

Each Convox organization has two levels of access at the Rack tier:

| Role | Capabilities |
|------|-------------|
| **Organization Administrator** | Install Racks, transfer ownership, manage org-level integrations, reveal sensitive Rack-level secrets (e.g. `webhook_signing_key` plaintext). Full access to all Rack operations. |
| **Organization Member** | View Rack parameters with sensitive values masked. Deploy and manage Apps according to their per-App RBAC role. Cannot reveal Rack-level secrets. |

Non-administrators who attempt to reveal a sensitive value receive an access denied error. The reveal control is hidden in the Console UI for non-administrators, and the server enforces the restriction independently.

## What the Administrator Gate Covers

The organization administrator gate covers:

- **Revealing `webhook_signing_key` plaintext** in the Webhook Signing section of the Rack's [Rack Settings](/console/rack-settings#webhook-signing) page in the Console, and changing the key there. Members see a masked value only.
- **Setting, clearing or raising the cap of an App budget** in the Console.
- **Resetting the monitoring and GPU telemetry circuit breakers.**
- **`convox rack audit`, `convox rack access` and `convox rack access key rotate`** through the Console. Deploy keys are refused.

App-level operations (deploy, scale, env, Releases) use the RBAC roles (`Administrator`, `OperatorV2`, `DeveloperV2`, `ReadOnly`, the legacy `Operator` and `Developer`, and custom roles) documented at [Console RBAC](/management/rbac). The organization administrator gate is in addition to those roles, not a replacement.

## Read and Write Access to a Rack

A member's role gives read or write access to each Rack. Read access shows the Rack, its parameters with credential values withheld, its update history and the status of each install, update and uninstall. These need write access to the Rack:

| Action | Access needed |
|--------|---------------|
| View the logs of a Rack install, update or uninstall | Rack write. With read access, the log dialog says the logs need write access to the Rack |
| Read the Rack's stored Terraform state through the CLI, which `convox rack mv` copies when it moves a Rack out of the Console | Rack write |
| Any write action on the App named `system`, which is the Rack's own namespace, such as `convox exec`, `convox run`, `convox scale` or stopping a Process | Rack write, in addition to App write |

Administrator and OperatorV2 have write access to Racks. DeveloperV2 and ReadOnly have read access. See [Console RBAC](/management/rbac#rack-read-and-rack-write).

## Audit

Every Rack-tier action emits an audit event. As of 3.24.6, the `actor` field on Rack events contains the email of the user who performed the action. Webhook receivers that previously relied on a fixed actor string should update to handle per-user actor values.

## See Also

- [Console RBAC](/management/rbac)
- [Webhook Signing](/console/webhook-signing)
- [ack_by Derivation](/migration/ack-by-derivation)
