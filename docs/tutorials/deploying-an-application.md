---
title: "Deploying an Application"
description: "Walk through deploying an app to a production Rack, from cloning an example through deploy, viewing services and logs, scaling, and promoting a release."
slug: deploying-an-application
url: /tutorials/deploying-an-application
---

# Deploying an Application

This tutorial will take you through the process of deploying an App to a production Rack.

## Installation

Before we begin you will need to install a production Rack:

We recommend following the [getting started guide](/getting-started/introduction) and installing a Rack via the web console but you can optionally install a Rack using the [command line Rack install instructions](/installation/production-rack)

## Verify installation

Verify that your production Rack is running with `convox rack`:
```bash
$ convox rack
Name      production
Provider  aws
Router    router.0a1b2c3d4e5f.convox.cloud
Status    running
Version   3.26.3
```
## Get an example application

### Clone the NodeJS example
```bash
$ git clone https://github.com/convox-examples/nodejs.git
```
### Enter the directory with the example application
```bash
$ cd nodejs
```
### Look at the convox.yml
```bash
$ cat convox.yml

environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
```
This `convox.yml` defines one [Service](/reference/primitives/app/service) named `web` that will be built from the [Dockerfile](https://github.com/convox-examples/nodejs/blob/master/Dockerfile) in the repo. Each
[Process](/reference/primitives/app/process) of this Service will listen on port `3000`.

## Deploy the application

First you will need to create an App:
```bash
$ convox apps create nodejs
Creating nodejs... OK
```
Once this completes, you can deploy the code:
```bash
$ convox deploy
Packaging source... OK
Uploading source... OK
Starting build... OK
#1 [internal] load build definition from Dockerfile
#1 transferring dockerfile: 133B done
#1 DONE 0.2s
...
#6 [1/3] FROM docker.io/library/node:20-alpine
#6 DONE 4.1s

#7 [2/3] WORKDIR /usr/src/app
#7 DONE 0.1s

#8 [3/3] COPY . /usr/src/app
#8 DONE 0.2s

#9 exporting to image
#9 DONE 1.3s
...

Promoting RBCDEFGHIJ...
2026-03-18T14:22:13Z system/k8s/atom/app Status: Running => Pending
2026-03-18T14:22:14Z system/k8s/web-749dd486d8 Created pod: web-749dd486d8-8v4ss
2026-03-18T14:22:14Z system/k8s/web-749dd486d8-8v4ss Successfully assigned nodejs/web-749dd486d8-8v4ss to production-node-3n6m6
2026-03-18T14:22:14Z system/k8s/web Scaled up replica set web-749dd486d8 to 1
2026-03-18T14:22:15Z system/k8s/atom/app Status: Pending => Updating
2026-03-18T14:22:16Z system/k8s/web-749dd486d8-8v4ss Pulling image "123456789012.dkr.ecr.us-east-1.amazonaws.com/production/nodejs:web.BABCDEFGHI"
2026-03-18T14:22:22Z system/k8s/web-749dd486d8-8v4ss Successfully pulled image "123456789012.dkr.ecr.us-east-1.amazonaws.com/production/nodejs:web.BABCDEFGHI"
2026-03-18T14:22:22Z system/k8s/web-749dd486d8-8v4ss Created container main
2026-03-18T14:22:22Z system/k8s/web-749dd486d8-8v4ss Started container main
2026-03-18T14:22:27Z system/k8s/atom/app Status: Updating => Running
OK
```

> CLI commands that are specific to an app either take an `-a appname` option or can infer the app
> name from the name of the local directory; in this case `nodejs`

## View the application in a browser

You can get the URL for your running services with the `convox services` command:
```bash
$ convox services
SERVICE  DOMAIN                                PORTS     SCALE
web      web.nodejs.0a1b2c3d4e5f.convox.cloud  443:3000  1
```
In your browser navigate to the hostname shown for the `web` service. (i.e. `https://web.nodejs.0a1b2c3d4e5f.convox.cloud/`)

## List the processes of the application
```bash
$ convox ps
ID                    SERVICE  STATUS   RELEASE     STARTED       COMMAND
web-0123456789-abcde  web      running  RBCDEFGHIJ  1 minute ago
```
## View the application logs
```bash
$ convox logs
2026-03-18T14:22:30Z service/web/web-0123456789-abcde Node.js app listening on port 3000
2026-03-18T14:22:35Z service/web/web-0123456789-abcde GET / 200 3.241 ms
2026-03-18T14:22:36Z service/web/web-0123456789-abcde GET /favicon.ico 404 1.027 ms
2026-03-18T14:22:40Z service/web/web-0123456789-abcde GET / 200 0.892 ms
```
Notice that the prefix of each log line contains the time that it was received along with the name
of the Service and the ID of the Process that produced it.

Use Ctrl-C to stop following the logs.

## Scale the application
```bash
$ convox scale web --count=2
Scaling web...
2026-03-18T14:25:00Z system/k8s/web-0123456789-zwxwv Pulling image "123456789012.dkr.ecr.us-east-1.amazonaws.com/production/nodejs:web.BABCDEFGHI"
2026-03-18T14:25:03Z system/k8s/web-0123456789-zwxwv Successfully pulled image "123456789012.dkr.ecr.us-east-1.amazonaws.com/production/nodejs:web.BABCDEFGHI"
2026-03-18T14:25:03Z system/k8s/web-0123456789-zwxwv Created container main
2026-03-18T14:25:03Z system/k8s/web-0123456789-zwxwv Started container main
OK
```
Now try listing the processes again:
```text
ID                    SERVICE  STATUS   RELEASE     STARTED        COMMAND
web-0123456789-abcde  web      running  RBCDEFGHIJ  2 minutes ago
web-0123456789-zwxwv  web      running  RBCDEFGHIJ  1 minute ago
```
## Set an environment variable
```bash
$ convox env set TEST=hello
Setting TEST... OK
Release: RCDEFGHIJK
```
List the Releases to see your change:
```bash
$ convox releases
ID          STATUS  BUILD       CREATED         DESCRIPTION
RCDEFGHIJK          BABCDEFGHI  1 minute ago    env add:TEST
RBCDEFGHIJ  active  BABCDEFGHI  10 minutes ago  build 0a1b2c3d4e commit message
```
## Promote the new release

Promoting a Release starts a rolling deployment:
```bash
$ convox releases promote
Promoting RCDEFGHIJK...
2026-03-18T14:30:00Z system/k8s/atom/app Status: Running => Pending
2026-03-18T14:30:01Z system/k8s/atom/app Status: Pending => Updating
2026-03-18T14:30:02Z system/k8s/web Scaled up replica set web-9876543210 to 2
2026-03-18T14:30:04Z system/k8s/web-9876543210-hijkl Started container main
2026-03-18T14:30:05Z system/k8s/web-9876542210-qrstu Started container main
2026-03-18T14:30:10Z system/k8s/web Scaled down replica set web-0123456789 to 0
2026-03-18T14:30:10Z system/k8s/web-0123456789 Deleted pod: web-0123456789-abcde
2026-03-18T14:30:10Z system/k8s/web-0123456789 Deleted pod: web-0123456789-zwxwv
2026-03-18T14:30:15Z system/k8s/atom/app Status: Updating => Running
OK
```
> Running `convox releases promote` takes an optional release ID. Running without an
> ID will promote the latest Release.

## Next steps

- Learn more about [deploying changes](/deployment/deploying-changes)
- Learn more about [scaling](/configuration/scaling)
- Create a [review workflow](/deployment/workflows#review-workflows) to automatically create a review app every time you open a pull request
- Create a [deployment workflow](/deployment/workflows#deployment-workflows) to automatically deploy your app every time you merge to master
- Browse [Example Apps](/example-apps) for ready-to-deploy sample applications in various languages and frameworks
