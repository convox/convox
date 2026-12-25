---
title: "Memcached"
description: "A Memcached Resource links to a Service in convox.yml, running as a container by default or as an AWS ElastiCache managed cluster (elasticache-memcached)."
slug: memcached
url: /reference/primitives/app/resource/memcached
---
# Memcached

## Definition

A Memcached Resource is defined in [`convox.yml`](/configuration/convox-yml) and linked to one or more [Services](/reference/primitives/app/service).

```yaml
resources:
  cache:
    type: memcached
services:
  web:
    resources:
      - cache
```

## Containerized Options

By default, Convox runs Memcached as a container inside your Rack. Containerized Memcached does not use persistent storage. Cached data is lost if the container restarts.

```yaml
resources:
  cache:
    type: memcached
    options:
      version: "1.6"
```

| Attribute   | Type   | Default  | Description                      |
| ----------- | ------ | -------- | -------------------------------- |
| **version** | string | `1.6`    | The Memcached Docker image tag. The default applies when the Resource is created. Write it in quotes, see [Quote the Version](/reference/primitives/app/resource#quote-the-version) |
| **cpu**     | int    |          | CPU request and limit for the container, in millicores |
| **mem**     | int    |          | Memory request and limit for the container, in MiB |

> On Rack version `3.26.0` or later, a new Resource without `version` runs `1.6`. An existing Resource keeps the version it runs, which is `1.4.34` for a Resource created with the earlier default; set `version` to move it. See [Containerized Versions](/reference/primitives/app/resource#containerized-versions). The `1.4.34` image has no arm64 variant, so on a Rack whose workload nodes can be arm64 a Resource still on `1.4.34` crash-loops with an exec format error. Set `version: "1.6"` on those Resources.

## AWS ElastiCache Managed Memcached Resources

Convox allows the creation of Memcached resources via AWS ElastiCache. This provides a managed, scalable caching cluster. Use `elasticache-memcached` as the resource type:

```yaml
resources:
  cache:
    type: elasticache-memcached
    options:
      class: cache.t3.micro
      version: "1.6.22"
      nodes: 2
      deletionProtection: true
services:
  web:
    resources:
      - cache
```

> The `nodes` option is required for Memcached and specifies the number of nodes in the cluster.

### ElastiCache Features

- **Scalable Memcached Clusters**: ElastiCache Memcached supports multiple nodes for improved scalability, making it ideal for distributed caching workloads.
- **Import Existing ElastiCache Memcached Instance**: Import an existing AWS ElastiCache Memcached instance into a Convox rack for management or access via linking.

### ElastiCache Configuration Options

| Attribute                   | Type    | Default      | Description                                                                                         |
| --------------------------- | ------- | ------------ | --------------------------------------------------------------------------------------------------- |
| **nodes**                   | int     | **Required** | The number of nodes in the Memcached cluster                                                        |
| **class**                   | string  | **Required** | The compute and memory capacity of the cache instance (e.g., `cache.t3.micro`, `cache.m5.large`)   |
| **version**                 | string  | **Required** | The version of the Memcached engine (e.g., `1.6.22`, `1.6.6`). Write it in quotes                 |
| **deletionProtection**      | boolean | `false`      | Whether to enable deletion protection. Managed by Convox (not an AWS feature). Prevents the resource from being removed if accidentally deleted from `convox.yml` |
| **autoMinorVersionUpgrade** | boolean | `false`      | Whether to allow automatic minor version upgrades                                                  |
| **import**                  | string  |              | The cache cluster identifier for importing an existing ElastiCache instance. An imported instance is not deleted when the App is deleted |

Deleting the App or removing the Resource deletes the cache cluster and, on Rack version `3.26.1` or later, the security group and cache subnet group Convox created for it. A subnet group named with the `cacheSubnetGroupName` option is never deleted. See [Advisory](/reference/primitives/app/resource#advisory) for the wait and the rules that apply.

An option that Convox does not know is ignored. From Rack version 3.26.3, the deploy output and the App's logs (`convox logs`) name it: `resource <name>: ignored unknown options: <names>`.

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME   TYPE                   URL
cache  elasticache-memcached  memcached://hostname:port
```

### Getting Information about a Resource
```bash
$ convox resources info cache -a myapp
Name  cache
Type  elasticache-memcached
URL   memcached://hostname:port
```

### Getting the URL for a Resource
```bash
$ convox resources url cache -a myapp
memcached://hostname:port
```

### Starting a Proxy to a Resource
```bash
$ convox resources proxy cache -a myapp
Proxying localhost:11211 to hostname:port
```
> Proxying allows you to connect tools on your local machine to Resources running inside the Rack.
