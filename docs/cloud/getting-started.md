---
title: "Getting Started with Convox Cloud"
description: "Set up Convox Cloud and deploy your first application, from installing the CLI and creating a Machine through deploying, scaling, and adding a database."
slug: getting-started
url: /cloud/getting-started
---

# Getting Started with Convox Cloud

This guide walks you through setting up Convox Cloud and deploying your first application with the CLI.

The [Convox Console](https://console.convox.com/signup) also has a guided path. When you first log in, onboarding asks where to deploy: choose **Convox Cloud**, then describe the app you want or import a GitHub or GitLab repository. Onboarding creates the Machine, builds and deploys the app, and asks for a Machine size and a payment method at the end. See [Projects](/console/projects).

## Prerequisites

Before you begin, ensure you have:

- A Convox account (sign up at [console.convox.com](https://console.convox.com/signup))
- A payment method on file for the organization, under **Organization > Billing**. Without one, **New Machine** opens the Billing page instead of the Create Machine dialog
- The latest Convox CLI installed
- An application with a `Dockerfile` ready to deploy

## Step 1: Install the Convox CLI

If you haven't installed the CLI yet, follow these instructions for your operating system:

### macOS
```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-macos -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

### Linux
```bash
$ curl -L https://github.com/convox/convox/releases/latest/download/convox-linux -o /tmp/convox
$ sudo mv /tmp/convox /usr/local/bin/convox
$ sudo chmod 755 /usr/local/bin/convox
```

Verify the installation:
```bash
$ convox version
client: 3.26.3
server: none
```

## Step 2: Login to Convox

In the Console, click the account button (the person icon) at the right of the top bar to open **Account Settings**. On the **CLI Token** row, click the refresh button. The Console generates a new token and shows the login command with the token filled in:

![The Account Settings dialog with the CLI Token row and its refresh button](/images/documentation/getting-started/introduction/account-cli-token.png)

```bash
$ convox login console.convox.com -t <CLI Token>
Authenticating with console.convox.com... OK
```

Generating a new token replaces the previous one.

## Step 3: Create Your First Machine

To create a machine:

1. Log into the [Convox Console](https://console.convox.com)
2. Open **Cloud Machines** in the sidebar
3. Click **New Machine**
4. Configure your machine:
   - **Machine name**: Lowercase letters, digits and hyphens (e.g., `my-first-machine`)
   - **Size**: Select the appropriate size (start with Small for production apps)
5. Click **Create Machine**

![The Create Machine dialog with the Machine name field and the four sizes](/images/documentation/cloud/machines/create-machine.png)

Once created, verify your machine is available:

```bash
$ convox cloud machines
NAME                        CPU   MEMORY  AGE
mycompany/my-first-machine  1000  2048    2m15s
```

`NAME` is the organization and the machine name. `CPU` is in millicores and `MEMORY` in MB. The `-i` flag of the other commands accepts the machine name alone or the full `organization/machine` form.

## Step 4: Prepare Your Application

Clone the Convox Node.js example application:

```bash
$ git clone https://github.com/convox-examples/nodejs.git
$ cd nodejs
```

This example includes:
- A simple Express.js application (`app.js`)
- Package configuration (`package.json`)
- Docker configuration (`Dockerfile`)
- Convox deployment configuration (`convox.yml`)

## Step 5: Create & Deploy Your Application

Create your application on the machine:

```bash
$ convox cloud apps create my-app -i my-first-machine
Creating my-app... OK
```

Deploy your application:

```bash
$ convox cloud deploy -a my-app -i my-first-machine
Packaging source... OK
Uploading source... OK
Starting build... OK
Building: .
...
Promoting RABCDEFGHI...
...
OK
```

## Step 6: Access Your Application

Get the URL for your deployed application:

```bash
$ convox cloud services -a my-app -i my-first-machine
SERVICE  DOMAIN                       PORTS     SCALE
web      web.my-app.cloud.convox.com  443:3000  1
```

Visit the URL in your browser to see your running application.

## Step 7: View Logs

Monitor your application logs:

```bash
$ convox cloud logs -s web -a my-app -i my-first-machine
[pod/web-7cd6cc78dd-blvtn/my-app] 2026-01-15T10:30:00.123456789Z App listening on port 3000
[pod/web-7cd6cc78dd-blvtn/my-app] 2026-01-15T10:30:15.482913004Z GET / 200
```

The command follows the log until you stop it with Ctrl+C. Add `--no-follow` to print the current lines and exit.

## Step 8: Scale Your Application

Adjust the number of running processes:

```bash
$ convox cloud scale web --count 2 -a my-app -i my-first-machine
Scaling web...
...
OK
```

Or enable autoscaling in your `convox.yml`:

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      count: 1-3
      cpu: 250
      memory: 512
      targets:
        cpu: 70
```

Then redeploy:
```bash
$ convox cloud deploy -a my-app -i my-first-machine
```

## Adding a Database

To add a managed database to your application, update your `convox.yml`. `provider: aws` makes the resource a managed Cloud Database. Without that line, `type: postgres` runs a containerized database on the machine:

```yaml
resources:
  database:
    type: postgres
    provider: aws
    options:
      class: dev
      version: "17.5"

services:
  web:
    build: .
    port: 3000
    resources:
      - database
```

Deploy the updated configuration:

```bash
$ convox cloud deploy -a my-app -i my-first-machine
```

The database connection URL is automatically injected as environment variables:

```text
DATABASE_URL=postgres://username:password@host.name:5432/database
DATABASE_USER=username
DATABASE_PASS=password
DATABASE_HOST=host.name
DATABASE_PORT=5432
DATABASE_NAME=database
```

### Production Database

For production workloads, use a larger class with Multi-AZ failover:

```yaml
resources:
  database:
    type: postgres
    provider: aws
    options:
      class: small
      version: "17.5"
      durable: true

services:
  web:
    build: .
    port: 3000
    resources:
      - database
```

## Common Workflows

### Setting Environment Variables

```bash
$ convox cloud env set API_KEY=secret LOG_LEVEL=info -a my-app -i my-first-machine
Setting API_KEY, LOG_LEVEL... OK
Release: RCDEFGHIJK
```

The new Release is not running yet. Add `--promote` to the command, or promote it with `convox cloud releases promote`.

### Running One-Off Commands

```bash
$ convox cloud run web "npm run migrate" -a my-app -i my-first-machine
```

The command prints the output of `npm run migrate` and exits with its exit code.

### Viewing Releases

```bash
$ convox cloud releases -a my-app -i my-first-machine
ID           STATUS  BUILD        CREATED        DESCRIPTION
RCDEFGHIJK           BABCDEFGHI   1 minute ago   env add:API_KEY
RABCDEFGHI   active  BABCDEFGHI   5 minutes ago
```

### Rolling Back

```bash
$ convox cloud releases rollback RABCDEFGHI -a my-app -i my-first-machine
Rolling back to RABCDEFGHI... OK, RDEFGHIJKL
Promoting RDEFGHIJKL...
...
OK
```

### Database Console

```bash
$ convox cloud resources console database -a my-app -i my-first-machine
psql (17.5)
Type "help" for help.
database=#
```

## Best Practices

1. **Start Small**: Begin with an X-Small or Small machine and [resize it](/cloud/machines/resize) as needed
2. **Use Environment Variables**: Never hardcode secrets in your code
3. **Monitor Resources**: Keep an eye on CPU and memory usage to right-size your machine
4. **Enable Autoscaling**: Let Convox automatically adjust capacity based on load
5. **Use Cloud Databases for Production**: Enable `durable: true` for high availability

## Troubleshooting

### Build Failures

If your build fails, check the build logs:
```bash
$ convox cloud builds logs BUILD_ID -a my-app -i my-first-machine
```

### Application Won't Start

Verify your application processes are up:
```bash
$ convox cloud ps -a my-app -i my-first-machine
```

Check service logs:
```bash
$ convox cloud logs -s my-service -a my-app -i my-first-machine
```

### Out of Resources

If you see resource errors, move the machine to a larger size. The machine keeps its name and its applications keep running:
1. In the Convox Console, open **Cloud Machines** and click the machine
2. Open the **Settings** tab
3. On the **Resize Machine** card, click **Resize Machine**
4. Under **Select Size**, pick a larger size and click **Resize to** followed by the size name

See [Resize a Cloud Machine](/cloud/machines/resize) for how the change is billed.

### Database Connection Issues

Verify the database is linked:
```bash
$ convox cloud resources -a my-app -i my-first-machine
```

Check environment variables:
```bash
$ convox cloud env -a my-app -i my-first-machine
```

## Next Steps

- [Machine Management](/cloud/machines) - Detailed guide to machine configuration
- [Resize a Cloud Machine](/cloud/machines/resize) - Change a machine's size in place
- [Cloud Databases](/cloud/databases) - Database configuration and options
- [CLI Reference](/cloud/cli-reference) - Complete command documentation
- [Sizing and Pricing](/cloud/machines/sizing-and-pricing) - Optimize your costs
- [Limitations](/cloud/machines/limitations) - Understand platform constraints

## See Also

- [Projects](/console/projects) for describing an app in the Console and having Cortex AI build and deploy it to a machine

## Getting Help

If you encounter issues:

- Check the [documentation](/getting-started/introduction)
- Visit the [community forum](https://community.convox.com)
- Contact support at cloud-support@convox.com