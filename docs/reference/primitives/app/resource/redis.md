---
title: "Redis"
description: "A Redis Resource links to a Service in convox.yml, running as a container by default or as an AWS ElastiCache managed instance with the elasticache-redis type."
slug: redis
url: /reference/primitives/app/resource/redis
---
# Redis

## Definition

A Redis Resource is defined in [`convox.yml`](/configuration/convox-yml) and linked to one or more [Services](/reference/primitives/app/service).

```yaml
resources:
  cache:
    type: redis
services:
  web:
    resources:
      - cache
```

## Containerized Options

By default, Convox runs Redis as a container inside your Rack. Containerized Redis does not use persistent storage. Data is lost if the container restarts.

```yaml
resources:
  cache:
    type: redis
    options:
      version: "8"
```

| Attribute   | Type   | Default  | Description                  |
| ----------- | ------ | -------- | ---------------------------- |
| **version** | string | `8`      | The Redis Docker image tag. The default applies when the Resource is created |
| **cpu**     | int    |          | CPU request and limit for the container, in millicores |
| **mem**     | int    |          | Memory request and limit for the container, in MiB |

> On Rack version `3.26.0` or later, a new Resource without `version` runs `8`. An existing Resource keeps the version it runs, which is `4.0.10` for a Resource created with the earlier default; set `version` to move it. See [Containerized Versions](/reference/primitives/app/resource#containerized-versions).

## AWS ElastiCache Managed Redis Resources

Convox allows the creation of Redis resources via AWS ElastiCache. This provides enhanced durability, automatic failover, and managed service benefits. Use `elasticache-redis` as the resource type:

```yaml
resources:
  cache:
    type: elasticache-redis
    options:
      class: cache.t3.micro
      version: "7.1"
      deletionProtection: true
      durable: true
      encrypted: true
      autoMinorVersionUpgrade: true
services:
  web:
    resources:
      - cache
```

### ElastiCache Features

- **Durable Redis Instances**: Support for creating durable Redis instances with automatic failover using Multi-AZ replication.
- **Import Existing ElastiCache Redis Instance**: Import an existing AWS ElastiCache Redis instance into a Convox rack for management or access via linking.

### ElastiCache Configuration Options

| Attribute                   | Type    | Default      | Description                                                                                         |
| --------------------------- | ------- | ------------ | --------------------------------------------------------------------------------------------------- |
| **class**                   | string  | **Required** | The compute and memory capacity of the cache instance (e.g., `cache.t3.micro`, `cache.m5.large`)   |
| **version**                 | string  | **Required** | The version of the Redis engine (e.g., `7.1`, `6.2`)                                              |
| **deletionProtection**      | boolean | `false`      | Whether to enable deletion protection. Managed by Convox (not an AWS feature). Prevents the resource from being removed if accidentally deleted from `convox.yml` |
| **durable**                 | boolean | `false`      | Whether to enable automatic failover (Multi-AZ)                                                    |
| **encrypted**               | boolean | `false`      | Whether to enable encryption at rest. Immutable after creation                                     |
| **nodes**                   | int     |              | The number of cache clusters (read replicas) in the replication group                              |
| **autoMinorVersionUpgrade** | boolean | `false`      | Whether to allow automatic minor version upgrades                                                  |
| **import**                  | string  |              | The replication group identifier for importing an existing ElastiCache instance. An imported instance is not deleted when the App is deleted |

Deleting the App or removing the Resource deletes the cache and, on Rack version `3.26.1` or later, the security group and cache subnet group Convox created for it. A subnet group named with the `cacheSubnetGroupName` option is never deleted. See [Advisory](/reference/primitives/app/resource#advisory) for the wait and the rules that apply.

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME   TYPE              URL
cache  elasticache-redis redis://hostname:port
```

### Getting Information about a Resource
```bash
$ convox resources info cache -a myapp
Name  cache
Type  elasticache-redis
URL   redis://hostname:port
```

### Getting the URL for a Resource
```bash
$ convox resources url cache -a myapp
redis://hostname:port
```

### Starting a Proxy to a Resource
```bash
$ convox resources proxy cache -a myapp
Proxying localhost:6379 to hostname:port
```
> Proxying allows you to connect tools on your local machine to Resources running inside the Rack.
