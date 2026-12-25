---
title: "Integrations"
description: "Connect the Console to your cloud providers, source control repositories, and notification channels through the Runtimes, Source, and Notification tabs."
slug: integrations
url: /console/integrations
---
# Integrations

Integrations connect the Console to your cloud providers, source control repositories, and notification channels. Navigate to **Organization > Integrations** in the Console sidebar.

The Integrations page has three tabs: **Runtimes**, **Source**, and **Notification**.

## Runtime Integrations

Runtime integrations allow the Console to create and manage Racks on your cloud infrastructure.

### Supported Providers

| Provider | Setup Method |
|----------|-------------|
| **Amazon Web Services** | CloudFormation stack creates an IAM role for Console |
| **AWS GovCloud** | CloudFormation stack (GovCloud partition). Listed only on a Console that has GovCloud enabled |
| **Google Cloud** | Project and service account credentials (JSON) |
| **Microsoft Azure** | Service principal credentials (Subscription ID, Tenant ID, Client ID, Client Secret) |
| **DigitalOcean** | Access Token, Spaces Access Key, and Spaces Secret Key |

### Adding a Runtime Integration

1. Select the **Runtimes** tab
2. Click **Create Runtime**
3. Select your cloud provider
4. Complete the provider-specific setup:
   - **AWS / AWS GovCloud:** Click **Launch Stack** to create the IAM role via CloudFormation in your AWS account. No billing fees for the role itself.
   - **Azure:** Enter your **Subscription ID**, **Tenant ID**, **Client ID**, and **Client Secret**, then click **Connect Runtime**. The dialog lists the Azure CLI commands that create the service principal.
   - **GCP:** Enter the **Project** and paste the service account key into **Credentials (JSON)**, then click **Connect Runtime**. The dialog lists the `gcloud` commands that create the service account.
   - **DigitalOcean:** Enter your **Access Token**, **Spaces Access Key**, and **Spaces Secret Key**, then click **Connect Runtime**.

![The Runtimes tab with the Create Runtime menu open](/images/documentation/console/integrations/create-runtime.png)

Once connected, the Console can install and manage Racks on that provider account.

## Source Integrations

Source integrations connect your code repositories to the Console, enabling [Workflows](/deployment/workflows) for automated building, testing, and deployment.

### Supported Providers

| Provider | Setup |
|----------|-------|
| **GitHub** | OAuth authorization |
| **GitLab** | OAuth authorization |

A self-hosted Console configured for it also offers **GitHub Enterprise**.

### Adding a Source Integration

1. Select the **Source** tab
2. Click the **+** button and select **GitHub** or **GitLab**
3. Authorize Console access to your repositories through the OAuth flow
4. Your repositories become available when creating Workflows

After connecting, the Console receives webhook events when code is pushed or pull requests are opened or updated. These events trigger any matching [Deployment Workflows](/console/workflows#deployment-workflows) or [Review Workflows](/console/workflows#review-workflows).

[Projects](/console/projects) can also import a repository from GitHub or GitLab. Opening a pull request from a project version works with GitHub only.

## Notification Integrations

Notification integrations forward Rack and Workflow events to your team. See [Notifications](/console/notifications) for the full list of events and configuration details.

### Supported Channels

| Channel | Setup |
|---------|-------|
| **Slack** | OAuth authorization |
| **Discord** | OAuth authorization |

### Adding a Notification Integration

1. Select the **Notification** tab
2. Click the **+** button and select **Slack** or **Discord**
3. Complete the OAuth authorization flow

## Managing Integrations

Each integration appears in its tab with its name and provider icon. The settings button on an integration opens a menu:

| Action | Integrations | What it does |
|--------|--------------|--------------|
| **Sync Token** | AWS, GitLab | On AWS, runs the same stack update as **Update**. On GitLab, refreshes the access token when it has expired |
| **Update** | AWS | Updates the CloudFormation stack that holds the Console's IAM role |
| **Remove** | All | Deletes the integration |

A runtime integration cannot be removed while a Rack uses it, and a source integration cannot be removed while a Workflow uses it. To free a runtime integration, select another one under **Runtime** in each Rack's [Rack Settings](/console/rack-settings#general-settings). Removing a notification integration stops event forwarding immediately.

## See Also

- [Workflows](/console/workflows)
- [Notifications](/console/notifications)
- [Console Overview](/console/overview)
