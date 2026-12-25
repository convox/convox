---
title: "Convox Cloud"
description: "Convox Cloud is a fully managed multi-tenant platform that runs your apps on Convox-hosted Machines and Cloud Databases with no infrastructure to manage."
slug: cloud
url: /cloud
---

# Convox Cloud

Convox Cloud is a fully-managed, multi-tenant platform built on the same technology as Convox Rack. It provides predictable pricing and instant deployment capabilities without requiring you to manage your own infrastructure.

## What is Convox Cloud?

Convox Cloud introduces **Machines** - dedicated compute resources that host your applications in a managed environment. Unlike traditional Convox Racks that run in your own cloud account, Machines run on Convox-managed infrastructure, eliminating the need for cloud provider setup, Kubernetes management, or infrastructure maintenance.

Convox Cloud also provides **Cloud Databases** - fully managed RDS database instances (PostgreSQL, MySQL, MariaDB) with automated backups and optional high availability.

### Key Benefits

- **Zero Infrastructure Management**: No AWS account, no Kubernetes cluster, no maintenance overhead
- **Instant Setup**: Deploy applications in seconds
- **Predictable Pricing**: Fixed per-machine and per-database pricing with no hidden infrastructure costs
- **Full Convox Compatibility**: Use the same `convox.yml` configuration and deployment workflows
- **Managed Databases**: Fully managed PostgreSQL, MySQL, and MariaDB with automated backups

## Cloud vs Self-Hosted Racks

| Feature | Convox Cloud | Self-Hosted Rack |
|---------|--------------|------------------|
| **Setup Time** | < 1 minute | 10-20 minutes |
| **Cloud Account Required** | No | Yes |
| **Infrastructure Management** | Convox-managed | Self-managed |
| **Pricing Model** | Per machine/database | Infrastructure costs |
| **Kubernetes Access** | Restricted | Full access |
| **Customization** | Limited | Full control |
| **Managed Databases** | Yes (RDS) | Containerized or self-managed |
| **Best For** | Rapid deployment, predictable costs | Complete control, custom requirements |

See [Cloud vs Self-Hosted Rack](/cloud/comparison) for the full comparison.

## Machines

A Machine is a slice of dedicated compute resources (vCPU and RAM) that hosts your applications. Machines come in predefined sizes:

| Size | vCPU | RAM | Monthly Price |
|------|------|-----|---------------|
| **X-Small** | 0.5 | 1 GB | $12 |
| **Small** | 1 | 2 GB | $25 |
| **Medium** | 2 | 4 GB | $75 |
| **Large** | 4 | 8 GB | $150 |

Each machine can host multiple services as long as their combined resource usage doesn't exceed the machine's capacity.

## Cloud Databases

Cloud Databases provide fully managed RDS instances with automated backups. Supported engines:

- **PostgreSQL** - Versions 14.x through 18.x
- **MySQL** - Versions 8.0.x and 8.4.x
- **MariaDB** - Versions 10.6.x through 11.8.x

| Class | vCPU | RAM | Storage | Monthly Price |
|-------|------|-----|---------|---------------|
| **dev** | 1.0 | 1 GB | 20 GB | $19 |
| **small** | 2.0 | 2 GB | 50 GB | $39 |
| **medium** | 2.0 | 4 GB | 100 GB | $99 |
| **large** | 2.0 | 8 GB | 250 GB | $199 |

All database classes include 7-day automated backups. Enable `durable: true` for Multi-AZ failover (doubles cost).

## Quick Start

1. **Install the Convox CLI** (if not already installed):
```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-linux -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

2. **Login to Convox**:
```bash
$ convox login console.convox.com
```

3. **Create a Machine**:
   - Log into the [Convox Console](https://console.convox.com) and add a payment method under **Organization > Billing** if the organization has none
   - Open **Cloud Machines** in the sidebar
   - Click **New Machine**, enter a name, select a size and click **Create Machine**

4. **Deploy an Application**:
```bash
$ convox cloud apps create my-app -i my-machine
$ convox cloud deploy -i my-machine -a my-app
```

## Example Configuration

```yaml
resources:
  database:
    type: postgres
    provider: aws
    options:
      class: small
      version: "17.5"

services:
  web:
    build: .
    port: 3000
    scale:
      count: 1-3
      cpu: 250
      memory: 512
    resources:
      - database
```

`provider: aws` makes the database a managed Cloud Database. Without it, `type: postgres` runs a containerized database on the Machine. See [Cloud Databases](/cloud/databases).

## When to Use Convox Cloud

Convox Cloud is suitable for:

- **Startups**: Deploy quickly without infrastructure overhead
- **Development Teams**: Focus on building features
- **Agencies**: Deploy client applications with predictable pricing
- **Side Projects**: Cost-effective hosting
- **Staging Environments**: Quickly spin up review apps and staging environments

## Next Steps

- [Getting Started](/cloud/getting-started) - Step-by-step guide to deploying your first application
- [Machine Management](/cloud/machines) - Learn how to create and manage machines
- [Resize a Cloud Machine](/cloud/machines/resize) - Change a machine's size in place
- [Cloud Databases](/cloud/databases) - Configure managed databases
- [Projects](/console/projects) - Describe an app in the Console and Cortex AI builds and deploys it to a Machine
- [CLI Reference](/cloud/cli-reference) - Complete reference for `convox cloud` commands
- [Migration Guide](/cloud/migration-guide) - Migrate from other platforms

## Support

- Documentation: [Convox Docs](/getting-started/introduction)
- Community: [community.convox.com](https://community.convox.com)
- Support: cloud-support@convox.com