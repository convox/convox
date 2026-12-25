---
title: "Console"
description: "The Convox Console is the web interface for managing Racks, Cloud Machines, Apps, Projects, deployments, team access, and integrations."
slug: overview
url: /console/overview
---
# Console

The Convox Console is the web management interface for the Convox platform. It provides a centralized dashboard to manage Racks, Cloud Machines, Apps, Projects, deployments, team access, and integrations across all your cloud providers.

Access the Console at [console.convox.com](https://console.convox.com).

## Sidebar Navigation

The Console sidebar groups its pages under Observability, Infrastructure, Development, CI/CD and Organization, with Support at the bottom. An entry is shown only when your role can read that part of the organization, and a group with no entry to show is hidden.

![The Console with the sidebar groups and the Racks page](/images/documentation/console/overview/console-racks.png)

### Observability

| Page | Description |
|------|-------------|
| **Dashboard** | Metrics dashboards built from panels, for V3 Racks with the Metrics Agent enabled. See [Monitoring and Alerting](/configuration/monitoring). When the organization has a V2 Rack, this entry reads **V3 Dashboard** and a **V2 Dashboard** entry above it shows CPU and memory utilization for each V2 Rack. |
| **Alert Manager** | Alert rules built on dashboard panel queries. Each rule has a condition, a threshold and a severity of Critical, Warning or Info, and the page lists every rule with its current state. See [Monitoring and Alerting](/configuration/monitoring#alerting). |

### Infrastructure

| Page | Description |
|------|-------------|
| **Racks** | Install, update, and manage Racks across AWS, GCP, Azure, and DigitalOcean. Select a Rack to open its Apps, Instances, Logs, Processes, Resources, Deploy Model (V3 Racks), Updates, and [Rack Settings](/console/rack-settings) pages. |
| **Cloud Machines** | Create and manage [Cloud Machines](/cloud/machines) and the Apps on them. See [Resize a Cloud Machine](/cloud/machines/resize) to change a Machine's size. |
| **Cost Overview** | Organization-wide cost tracking. View month-to-date spend across all Apps and Racks, or spend for a range of UTC days on Racks at version 3.25.10 or later, see the cost of each node pool on Racks at version 3.26.2 or later, and export to CSV. See [Cost Tracking](/management/cost-tracking). |

### Development

| Page | Description |
|------|-------------|
| **Projects** | Describe an App and Cortex AI builds it, then keep building from the project. See [Projects](/console/projects). |
| **Sandboxes** | The organization's Sandboxes, with the state, target, resources, and labels of each. See [Sandboxes](/sandboxes). |
| **Convox Cortex** | The Cortex assistant. It answers questions about Convox and, with a deploy key connected, about your own Racks and Apps. See [Cortex AI](/console/cortex-ai). |

### CI/CD

| Page | Description |
|------|-------------|
| **Workflows** | Automated Build and Deploy pipelines triggered by repository events. Supports Deployment Workflows (push-to-deploy) and Review Workflows (PR preview environments). See [Workflows](/console/workflows). |
| **Jobs** | History and status of every Workflow run, with its steps and logs. A job can be rerun or cancelled from its details. |
| **Deploy Keys** | API keys for CLI-based and headless deployments. Used by CI systems and automation scripts that deploy without a user session. See [Deploy Keys](/management/deploy-keys). |

### Organization

| Page | Description |
|------|-------------|
| **Users** | Invite and manage team members, assign organization roles, and control access to Racks and Apps. See [RBAC](/management/rbac). |
| **Integrations** | Connect cloud providers (runtime), code repositories (source), and notification channels (Slack, Discord). See [Integrations](/console/integrations). |
| **Audit Logs** | History of the changes and interactive sessions made through the Console. Each entry shows the user, the deploy key, the Rack, the event, and the time. Not available on the Free plan. |
| **Billing** | Manage your subscription plan, payment method, and invoices. See [Plans and Limits](/management/plans-and-limits). |
| **Referrals** | Your referral link, email invitations, and the status and credit of each team you referred. Shown while the referral program is active or the organization has referrals, and not for organizations billed through the AWS or GCP Marketplace. |
| **Settings** | The organization name, its user and Rack counts, the **User Enforced MFA** and **User CLI Token TTL (24h)** switches (Pro plans and higher), and organization deletion. |

**Support** sits below the groups and opens the organization's support tickets. See [Support](/help/support).

### Self-Hosted Enterprise Console

A self-hosted Enterprise Console does not show Cloud Machines, Projects, Sandboxes, Convox Cortex, Billing, or Referrals.

## App Pages

Open **Racks**, select a Rack, then select an App to access the following pages:

| Page | Description |
|------|-------------|
| **Services** | Running Services with their domains, status, replica counts, autoscale state, and CPU and memory allocation. Click a Service name to open its [detail view](/console/service-detail). |
| **Processes** | Running Process list showing the Service, status, Release, CPU, memory, and start time of each Process. |
| **Builds** | Build history. Each Build shows its description, start time, elapsed time, Release, and status, with a button that opens the manifest used. |
| **Releases** | Release history with **Promote** and **Rollback** controls. Each Release shows its description, Build, and creation time, and the current Release is marked **Active**. |
| **Environment** | View and edit environment variables for the App. Saving creates a Release and promotes it. **Secret keys** marks the keys whose values are hidden from roles with an [Application Secrets](/management/rbac#application-secrets) policy. |
| **GPU** | GPU utilization, memory, tensor core activity, and power draw for accelerated Services. V3 Racks only. See [GPU Dashboard](/console/gpu-dashboard). |
| **Budget** | Per-App spend tracking with configurable caps, alert thresholds, and auto-shutdown enforcement. V3 Racks only. See [Budget Management](/console/budget-management). |
| **Events** | Timeline of lifecycle events including deploys, promotes, rollbacks, scale changes, and budget events. |

## Getting Started

1. Sign up or log in at [console.convox.com](https://console.convox.com). An organization is created for you and onboarding opens.
2. In onboarding, choose **Your Own Cloud Provider**. To deploy without a cloud account of your own, choose **Convox Cloud** instead and see [Getting Started with Convox Cloud](/cloud/getting-started).
3. Add a [runtime integration](/console/integrations) to connect your cloud provider
4. Install a Rack on your cloud account
5. Add a [source integration](/console/integrations) to connect GitHub or GitLab
6. Create a [Workflow](/deployment/workflows) to automate deployments

Onboarding covers steps 3 and 4. See [Introduction](/getting-started/introduction) for the full walkthrough.

## See Also

- [Projects](/console/projects)
- [Cortex AI](/console/cortex-ai)
- [Workflows](/console/workflows)
- [Integrations](/console/integrations)
- [Notifications](/console/notifications)
- [Rack Roles](/console/rack-roles)
- [Webhook Signing](/console/webhook-signing)
- [GPU Dashboard](/console/gpu-dashboard)
- [Budget Management](/console/budget-management)
- [Model Deploy Wizard](/console/deploy-wizard)
- [Service Detail](/console/service-detail)
- [Autoscale Triggers](/console/autoscale-triggers)
- [Rack Settings](/console/rack-settings)
