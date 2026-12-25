---
title: "Digital Ocean"
description: "Install a Convox production Rack on Digital Ocean via the command line, covering the API token, Spaces access key, environment, and install parameters."
slug: digital-ocean
url: /installation/production-rack/do
---
# Digital Ocean
> These are instructions for installing a Rack via the command line. The recommended way to install a Rack is with the [Convox Web Console](https://console.convox.com)

## Initial Setup

### Terraform

- Install [Terraform](https://developer.hashicorp.com/terraform/install)

### Convox CLI

- [Install the Convox CLI](/installation/cli)

## Environment

The following environment variables are required:

- `DIGITALOCEAN_ACCESS_ID`
- `DIGITALOCEAN_SECRET_KEY`
- `DIGITALOCEAN_TOKEN`

### Create Token

Go to https://cloud.digitalocean.com/account/api/tokens and generate a new Personal Access Token.

- `DIGITALOCEAN_TOKEN` is the token you created

### Create Spaces Access Key

Go to https://cloud.digitalocean.com/account/api/tokens and generate a new Spaces Access Key.

- `DIGITALOCEAN_ACCESS_ID` is the resulting Key
- `DIGITALOCEAN_SECRET_KEY` is the Secret

## Install Rack
```bash
$ convox rack install do <name> [param1=value1]...
```
### Available Parameters

| Name              | Default         | Description                                                             |
| ------------------| ----------------| ----------------------------------------------------------------------- |
| **cert_duration** | **2160h**       | Certificate renewal period                                              |
| **node_type**     | **s-2vcpu-4gb** | [Node instance type](https://slugs.do-api.dev/)                         |
| **region**        | **nyc3**        | [Digital Ocean region](https://slugs.do-api.dev/)                       |
| **registry_disk** | **50Gi**        | Size of the registry volume claim. Images are stored in Spaces. See [registry_disk](/configuration/rack-parameters/do/registry_disk) |
| **syslog**        |                 | Forward logs to a syslog endpoint (e.g. **tcp+tls://example.org:1234**) |

## Post-Installation

After the install completes, verify your rack is running:

```bash
$ convox rack
Name      myrack
Provider  do
Router    router.0a1b2c3d4e5f.convox.cloud
Status    running
Version   3.24.11
```

Installation typically takes 10-20 minutes while DOKS provisions the cluster.

## Rack Registry

From Rack version 3.25.13 the Rack's built-in registry requires authentication. Convox supplies the credential to Builds, App Processes and `convox run`. To move images between Apps or Racks, use [`convox builds export`](/reference/cli/builds#builds-export) and [`convox builds import`](/reference/cli/builds#builds-import), or [`convox builds import-image`](/reference/cli/builds-import-image). From Rack version 3.26.3, on a Rack with [`build_registry_scope=app`](/configuration/rack-parameters/do/build_registry_scope), `convox builds import-image` refuses an image that is in another App's repository on the same Rack.

## See Also

- [CLI Rack Management](/management/cli-rack-management) for managing and updating your Rack
- [Deploying an Application](/tutorials/deploying-an-application) to deploy your first app
- [Rack Parameters: Digital Ocean](/configuration/rack-parameters/do) for a full list of configurable parameters
