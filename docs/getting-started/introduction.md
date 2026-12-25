---
title: "Introduction"
description: "Get started with Convox, the open-source PaaS you install on your own infrastructure, from creating an account to installing a Rack and deploying a sample app."
slug: introduction
url: /getting-started/introduction
---

# Introduction

Convox is an open-source Platform as a Service (PaaS) that you can install on your own infrastructure.

## First Steps

The first time you log in, the Console offers two ways to start: **Convox Cloud**, which needs no cloud account of your own, or a Rack in **Your Own Cloud Provider**. This page follows the second. For the first, see [Getting Started with Convox Cloud](/cloud/getting-started) and [Projects](/console/projects).

Here are some helpful tutorials to get started with Convox:

- [Create a Free Convox Account](#create-a-free-convox-account)
- [Install a Runtime Integration for Your Cloud Provider](#install-a-runtime-integration-for-your-cloud-provider)
- [Install a Rack](#install-a-rack)
- [Install the Convox CLI and Log In](#install-the-convox-cli-and-log-in)
- [Deploy a Sample App](#deploy-a-sample-app)
- [Make a Code Change and Redeploy](#make-a-code-change-and-redeploy)
- [Perform a Rollback](#perform-a-rollback)

## Create a Free Convox Account

To create a Convox account, sign up [here](https://console.convox.com/signup). We recommend using your company or organization's email address.

The first time you log in at console.convox.com, an Organization is created for you and onboarding opens. An Organization can have multiple users, such as colleagues or project collaborators, who you can invite to join. The Organization starts with a generated name. You can rename it at any time under **Organization > Settings** in the Console sidebar, with the edit button beside **Name**. On a self-hosted Enterprise Console, you are prompted to create the Organization instead.

Onboarding opens on **Welcome to Convox** and asks where to deploy your applications:

| Choice | What it sets up |
|--------|-----------------|
| **Convox Cloud** | An App on a [Cloud Machine](/cloud/machines), on infrastructure Convox manages. You describe an app for Cortex AI to build, or import a GitHub or GitLab repository. See [Projects](/console/projects) |
| **Your Own Cloud Provider** | A runtime integration and a Rack in your AWS, Google Cloud, Microsoft Azure, or DigitalOcean account |

With **Your Own Cloud Provider**, onboarding takes you through the next two sections: it has a **Create Runtime** step and an **Install Rack** step. The sections below describe the same steps on the Console's own pages. While the Organization has no Rack and no Cloud Machine, **Start Onboarding** in the top bar opens onboarding again.

## Install a Runtime Integration for Your Cloud Provider

Convox currently supports AWS, Google Cloud, DigitalOcean, and Microsoft Azure. To install a Convox Rack, you need a runtime integration. In the web console, open **Organization > Integrations** in the sidebar, select the **Runtimes** tab, then click **Create Runtime** and select your cloud provider. On AWS, the integration is an IAM role that a CloudFormation stack creates for Convox, and you can remove it at any time. The other providers take credentials you create for Convox. Ensure you have an account with sufficient permissions, typically an administrator role, for your cloud provider. See [Integrations](/console/integrations) for the fields each provider asks for.

![The Runtimes tab with the Create Runtime menu open](/images/documentation/console/integrations/create-runtime.png)

## Install a Rack

Each time you install Convox, you create a new [Rack](/reference/primitives/rack).

A Rack is an isolated set of computing resources, network infrastructure, and storage that can contain one or more [Apps](/reference/primitives/app). You can use multiple Racks to isolate different environments, users, or business units.

Many users have two Racks: one for staging and one for production. You can also run a Rack on your local development workstation to develop your app in an environment nearly identical to production.

Once you have set up the runtime integration, create a Rack. Click on the **Racks** link in the web console, then click the **Install** button and select the runtime integration you just created. In the **Install Rack** dialog, give your Rack a name like `dev` under **Rack Name** and select the **Region** you want to install it in. A Rack name has 3 to 18 characters: lowercase letters, numbers, and hyphens.

You can further customize your Rack configurations with [Rack Parameters](/configuration/rack-parameters). To start, you can choose one of our predefined Rack Templates under **Template** or fully customize your Rack to your needs. Most Rack Parameters can be changed later with `convox rack params set`.

Finally, click **Install Rack** to begin creating your infrastructure. Rack installation typically takes between 5-20 minutes depending on the cloud provider. If you click on the Rack as it is being installed, you can follow along with the Rack creation progress.

![The Install Rack dialog with the Rack name, engine, version, region and template list](/images/documentation/getting-started/introduction/rack-install.png)

## Install the Convox CLI and Log In

To install the Convox CLI, follow the instructions for your operating system:

### Linux

#### Linux x86_64 / amd64

```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-linux -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

#### Linux arm64

```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-linux-arm64 -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

### macOS

#### macOS x86_64 / amd64

```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-macos -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

#### macOS arm64

```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-macos-arm64 -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

Once you have installed the CLI, log in with a CLI token from the Convox Console. Click the person icon at the top right of the Console to open **Account Settings**, then click the refresh button on the **CLI Token** row. The Console generates a new token and shows the login command to copy:

```bash
$ convox login console.convox.com -t 0123456789abcdefghijklmnopqrstuvwxyz
```

![The Account Settings dialog with the CLI Token row and its reset button](/images/documentation/getting-started/introduction/account-cli-token.png)

Generating a token replaces your previous one. Use the same button whenever you need to log in to the CLI again and no longer have the token.

Once the Organization has a runtime integration, and until the checklist's Rack, App and CLI steps are complete, the Console opens on **Finish setting up your Rack**, a page with a setup checklist. Its **Connect the CLI** step has a **Generate Token** button that also generates a new token and shows the token on its own. Pass it to `convox login` with `-t`.

![The setup checklist under Finish setting up your Rack, with the Connect the CLI step open on its Generate Token button](/images/documentation/getting-started/introduction/cli-checklist.png)

If you still have your CLI token and do not wish to reset it, pass it with `-t` as above, or run `convox login console.convox.com` on a machine with no saved login and enter it at the `CLI Token:` prompt.

For a quick overview of some commonly used CLI commands, check out this [blog post on common Convox CLI commands](https://www.convox.com/blog/common-convox-cli-commands).

## Deploy a Sample App

A good way to get familiar with Convox is to clone one of our sample apps. For this tutorial, we will use a simple [Node.js app](https://github.com/convox-examples/nodejs) from our [example repository](https://github.com/convox-examples).

### Clone the Example App

```bash
$ git clone https://github.com/convox-examples/nodejs.git
```

### Enter the Directory with the Sample Application

```bash
$ cd nodejs
```

### Take a Look at the convox.yml

```bash
$ cat convox.yml
environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
```

This `convox.yml` defines a global [Environment Variable](/configuration/environment) named `PORT` and one [Service](/reference/primitives/app/service) named `web`. Each [Process](/reference/primitives/app/process) of this Service will listen on the specified port. This app is a simple example, but the options available for [`convox.yml`](/configuration/convox-yml) allow you to specify very complex apps made up of many [Services](/reference/primitives/app/service) and [Resources](/reference/primitives/app/resource).

### Create an App in Your Rack

Before you can deploy for the first time, you need to create an empty [App](/reference/primitives/app) to deploy to.

First, verify that you are logged into your organization and able to connect to your Rack by listing the current Racks with the `convox racks` command:

```bash
$ convox racks
NAME               PROVIDER  STATUS
org/dev            aws       running
```

Then, connect to the Rack you created with `convox switch`:

```bash
$ convox switch dev
```

Now, create an empty app in your Rack with `convox apps create`:

```bash
$ convox apps create
```

By default, the app will be created using the name of the current directory. If you wish to call your app something else, you can specify the name as an argument:

```bash
$ convox apps create [name]
```

> CLI commands specific to an app either take an `-a appname` option or can infer the app name from the name of the local directory; in this case, `nodejs`.

### Deploy Your App

```bash
$ convox deploy
Packaging source... OK
Uploading source... OK
Starting build... OK
#1 [internal] load build definition from Dockerfile
#1 transferring dockerfile: 133B done
#1 DONE 0.2s
...
```

> The first time you deploy a new app into a Rack can take a few minutes depending on the size of the app, but subsequent deploys will be much faster.

Once the deployment has completed, verify the app is running by running the `convox services` command in the terminal to get the URL(s) for all running services:

```bash
$ convox services
SERVICE  DOMAIN                                PORTS     SCALE
web      web.nodejs.0a1b2c3d4e5f.convox.cloud  443:3000  1
```

In your browser, navigate to the hostname shown for the `web` service.

### Make a Code Change and Redeploy

Edit the file [`app.js`](https://github.com/convox-examples/nodejs/blob/master/app.js) in your local directory and modify the line that says:

```javascript
res.end('Hello World!\nI\'m: ' ...
```

to instead say:

```javascript
res.end('Hello Convox!\nI\'m: ' ...
```

Save the file, then re-deploy the app by running the deploy command again:

```bash
$ convox deploy
```

> You should notice that this deploy is much faster.

Once the deployment is complete, wait a few seconds and then reload your browser to see the new message.

### Perform a Rollback

One of the great features of Convox is nearly instantaneous rollbacks. Convox performs a rollback by maintaining the history and state of all previous [Releases](/reference/primitives/app/release). You can view a list of all the releases for your app with the `convox releases` command:

```bash
$ convox releases
ID           STATUS  BUILD        CREATED        DESCRIPTION
RSBSSIPZIEF  active  BUTQJQRIWUZ  2 minutes ago
RYCWZIXLKQT          BVXIJQDCELS  30 minutes ago
```

You can now roll back to your previous release with `convox releases rollback`:

```bash
$ convox releases rollback RYCWZIXLKQT
Rolling back to RYCWZIXLKQT... OK, RSPAOICEBER
Promoting RSPAOICEBER...
...
```

Once the rollback is complete, refresh your browser, and you should see the `Hello Convox!` message has been reverted to `Hello World!`.

As a next step, configure and deploy your first custom app by following the [App Configuration Guide](/tutorials/preparing-an-application).

## Take a Tour of the Convox Console

To get familiar with the Convox Console and some of its additional features, watch our [Convox - Console Tour](https://www.youtube.com/watch?v=p7f_MzAFxSg&t=25s) video on YouTube. This video provides a comprehensive overview of the console, helping you navigate and utilize its various functionalities effectively.

## See Also

- [Preparing an Application](/tutorials/preparing-an-application) for structuring your app for Convox
- [Deploying an Application](/tutorials/deploying-an-application) for a step-by-step deployment walkthrough
- [CLI Reference](/reference/cli) for the full list of CLI commands
