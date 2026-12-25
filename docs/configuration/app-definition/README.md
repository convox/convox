---
title: "App Definition"
description: "Define an app's runtime behavior in Convox through environment variables, config mounts, volumes, agents, app settings, and private registry credentials."
slug: app-definition
url: /configuration/app-definition
---
# App Definition

Your application's runtime behavior is defined through a combination of configuration sources. Each source serves a different purpose.

## Environment Variables

Environment variables inject runtime configuration into your services. They can be defined at the app level (shared across all services) or at the service level, and managed through the CLI or Console.

See [Environment Variables](/configuration/environment) for details.

## Config Mounts

Config mounts let you inject configuration files into your containers as Kubernetes Secrets. Define file contents in the `configs` section of your `convox.yml` and mount them into services using `configMounts`.

See [Config Mounts](/configuration/config-mounts) for details.

## Volumes

Persistent storage is available through per-replica disks for stateful Services and through shared NFS volumes on AWS EFS, Azure Files and Google Cloud Filestore. emptyDir volumes give ephemeral scratch space, and service account token volumes mount a token for signing in to an outside service. Each one is declared in the `volumeOptions` section of a Service.

See [Volumes](/configuration/volumes) for details.

## Agents

Agents are specialized services that run exactly one process on every node in your Rack, similar to Kubernetes DaemonSets. Use agents for node-level concerns like log collectors, monitoring sidecars, or network proxies.

See [Agents](/configuration/agents) for details.

## App Settings

App-level settings control platform behavior for your application, such as CloudWatch log retention.

See [App Settings](/configuration/app-settings) for details.

## Private Registries

If your application pulls base images from private Docker registries, you can configure authentication so builds can access them.

See [Private Registries](/configuration/private-registries) for details.
