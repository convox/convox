---
title: "Plans and Limits"
description: "What each Convox Console plan allows, what happens when an organization reaches a limit, and how plan changes, billing, promo codes and invoices work."
slug: plans-and-limits
url: /management/plans-and-limits
---

# Plans and Limits

Every Console organization is on one plan: Free, Basic, Pro, Plus or Enterprise. The plan sets how many users, Racks, Workflows and deploy keys the organization can have and which Console features are available.

Prices are on the [pricing page](https://www.convox.com/pricing). Convox Cloud Machines and Cloud Databases are billed by usage on top of the plan: see [Machine Sizing and Pricing](/cloud/machines/sizing-and-pricing) and [Database Sizing and Pricing](/cloud/databases/sizing-and-pricing).

## Limits by Plan

| Limit | Free | Basic | Pro | Plus |
|-------|------|-------|-----|------|
| Included users | 1 | 2 | 5 | 10 |
| Racks | 1 | 5 | 20 | 100 |
| Workflows | 2 | 10 | 50 | 250 |
| Concurrent jobs | 1 | 1 | 3 | 5 |
| Deploy keys | 0 | 2 | 5 | 10 |
| Custom roles | 0 | 0 | 20 | 100 |
| Quick Apps | 1 | 3 | 10 | 50 |
| Audit logs | Not included | Stored for 24 hours | Stored for 30 days | Stored for 90 days |

The monthly and annual versions of a plan have the same limits. Enterprise is arranged with Convox and is not in the list of plans. To ask about it, click **Contact Us** in the **Self-Hosted Console (PCI/HIPAA Compliance)** row of the plan table.

## What Happens at a Limit

| Limit | At the limit |
|-------|--------------|
| Included users | On Basic, Pro and Plus, each user beyond the included number is billed as an additional user. On Free, Rack users cannot be invited: the **Invite** menu shows `You must first upgrade your plan to invite additional users.` |
| Racks | Installing another Rack from the Console fails with `you have reached the maximum racks limit for your organization <plan> plan`. |
| Workflows | Creating another Workflow fails with `You have reached the maximum number of workflows for your current plan`. Deployment and Review Workflows count together. |
| Concurrent jobs | Additional jobs wait until a running job finishes. They do not fail. |
| Deploy keys | Creating another key fails with `you have reached the maximum deploy keys limit for your organization <plan> plan`. Sandbox keys have their own limit and do not count. |
| Custom roles | Creating another role fails with `you have reached the maximum role limit for your organization <plan> plan`. On Free and Basic the **Create** button on the Roles tab is disabled. |
| Quick Apps | Creating another Quick App fails with `You have reached the maximum number of quick apps for your current plan`. |

Cloud users, invited from **Invite > Cloud Users**, do not count toward the plan's included users. They can work with Cloud Machines and their Apps and have no access to Racks, Organization Settings or Support. See [CloudUser](/management/rbac#clouduser).

## Features by Plan

| Feature | Free | Basic | Pro | Plus |
|---------|------|-------|-----|------|
| [Roles](/management/rbac) | Every Rack user is an Administrator | Every Rack user is an Administrator | Built-in and custom roles | Built-in and custom roles |
| [Support tickets in the Console](/help/support) | No | No | Yes | Yes |
| Audit Logs page | No | Yes | Yes | Yes |
| Audit log filters, downloads and export links | No | No | Yes | Yes |
| Organization Security settings (**User Enforced MFA**, **User CLI Token TTL (24h)**) | No | No | Yes | Yes |
| Automatic Rack updates | **Never** or **Hourly** | **Never** or **Hourly** | **Never**, **Hourly**, **Daily** or **Weekly** | **Never**, **Hourly**, **Daily** or **Weekly** |

Enterprise organizations have every feature in the Pro and Plus columns.

## The Billing Page

Open **Organization > Billing** in the Console sidebar. The page needs read access to Billing, and changing the plan needs write access.

| Area | Shows |
|------|-------|
| **Current Plan** | The plan name, what it includes, and the button that opens the plan dialog: **Upgrade** on Free, **Change** on a paid plan. |
| **Next Invoice** | The amount and due date of the next invoice, with any credit applied. |
| **Payment & Billing** | The card on file with **Add Card** or **Update Card**, and the **Billing Email**. |
| **Rack Plans** tab | The plan table, with a **Monthly** and **Annual** switch. |
| **Cloud** tab | Cloud Machine and Cloud Database usage for the current period, and their sizes and rates. |
| **Invoices** | Past invoices with the columns **Created**, **Amount** and **Paid**, and a PDF link for each. |

## Changing Plans

1. On the **Current Plan** card, click **Upgrade** or **Change**. The **Select a Plan** dialog lists Free, Basic, Pro and Plus.
2. Click **Change Plan** under the plan you want.
3. The **Confirm Plan Change** dialog shows the base plan, additional users, tax and the total due today. Enter card details, or check the card on file.
4. Click **Subscribe** when you entered a card, or **Update Subscription** when a card was already on file.

A plan change applies at once, for an upgrade and for a downgrade. The difference for the rest of the billing period is prorated and invoiced right away.

### Moving to a Smaller Plan

A move to a smaller plan is refused while the organization uses more than the smaller plan allows. The dialog lists each resource that is over, with its current count and the new limit:

```text
You are not able to downgrade to <plan> because your current usage exceeds the plan's limits:
```

Users, Racks, Workflows, Quick Apps (listed as **Custom Apps**) and deploy keys are checked. Remove resources until each is within the limit, then change the plan again.

### Moving to Free or Basic

Free and Basic have no roles, so two things change when an organization moves to either plan:

| Change | Effect |
|--------|--------|
| Every user becomes an Administrator and every role assignment is cleared | A user who was limited by a role on Pro or Plus has full access after the move. |
| Racks set to update **Daily** or **Weekly** switch to **Hourly** | A Rack set to **Never** stays on **Never**. |

Moving back to Pro or Plus does not restore the earlier role assignments. Assign roles again on the **Users** page.

### Enterprise

The plan of an Enterprise organization cannot be changed in the Console. The Console answers `Your plan can not be changed. Please contact support@convox.com for assistance.`

## Monthly and Annual Billing

Basic, Pro and Plus are available with monthly or annual billing. Switch between the two on the **Rack Plans** tab, in the **Select a Plan** dialog, or in the **Confirm Plan Change** dialog. An annual plan is charged once a year.

## Promo Codes

The **Confirm Plan Change** dialog has the field **Have a Promo Code? Enter it here:**. Enter the code and click **Apply**. The dialog answers `Coupon <code> applied!` or `Invalid coupon code!`.

| Rule | Detail |
|------|--------|
| Monthly plans only | The field is shown for monthly paid plans. Switching to annual billing removes an applied code. |
| One use per organization | A code the organization has used before is refused with `promo code already used by this organization`. |
| Plan specific | A code issued for another plan is refused with `promo code not applicable to <plan> plan`. |
| No stacking with a referral discount | Refused with `A referral discount is already applied to this organization and promo codes do not stack with it.` |

## Payment Method and Invoices

**Add Card** and **Update Card** on the **Payment & Billing** card set the card that is charged. A card that is on file and is not the default shows the tag **Not set as default** and is not charged: add a card to fix billing. The pencil next to **Billing Email** changes the billing email.

The **Invoices** panel appears once the organization has an invoice. Click the PDF icon on a row to open that invoice.

A card on file is also required to create or resize a [Cloud Machine](/cloud/machines).

## Marketplace Organizations

An organization billed through AWS Marketplace or GCP Marketplace has the same limits as the plan of the same name, and its plan is changed in the marketplace: the **Current Plan** card shows **Manage in AWS Marketplace** or **Manage in GCP Marketplace**.

## Older Plans

An organization on a plan that is no longer offered keeps that plan's limits, which may differ from the table above. The Billing page shows what your plan includes. The plan dialog warns that downgrading from such a plan gives up its pricing.

## See Also

- [RBAC](/management/rbac) for built-in and custom roles
- [Deploy Keys](/management/deploy-keys) for what a deploy key can do
- [Workflows](/deployment/workflows) for Deployment and Review Workflows
- [Support](/help/support) for the support options of each plan
- [Console Overview](/console/overview) for the rest of the Console sidebar
