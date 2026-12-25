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
| **version** | string | `8`      | The Redis Docker image tag. The default applies when the Resource is created. Write it in quotes, see [Quote the Version](/reference/primitives/app/resource#quote-the-version) |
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
| **version**                 | string  | **Required** | The version of the Redis engine (e.g., `7.1`, `6.2`). Write it in quotes: an unquoted `7.0` is read as `7`  |
| **deletionProtection**      | boolean | `false`      | Whether to enable deletion protection. Managed by Convox (not an AWS feature). Prevents the resource from being removed if accidentally deleted from `convox.yml` |
| **durable**                 | boolean | `false`      | Whether to enable automatic failover (Multi-AZ)                                                    |
| **encrypted**               | boolean | `false`      | Whether to enable encryption at rest. Immutable after creation. In-transit encryption is a separate option |
| **transitEncryptionEnabled** | boolean |             | Whether to encrypt connections to the cache with TLS. See [In-Transit Encryption](#in-transit-encryption) |
| **transitEncryptionMode**   | string  |              | `preferred` or `required`. See [In-Transit Encryption](#in-transit-encryption)                      |
| **password**                | string  |              | The AUTH token of the cache. See [In-Transit Encryption](#in-transit-encryption)                    |
| **nodes**                   | int     |              | The number of cache clusters (read replicas) in the replication group                              |
| **autoMinorVersionUpgrade** | boolean | `false`      | Whether to allow automatic minor version upgrades                                                  |
| **import**                  | string  |              | The replication group identifier for importing an existing ElastiCache instance. An imported instance is not deleted when the App is deleted. When the imported cache has AUTH enabled, also set `password`; without it the deploy fails with `auth token is required, since it is enabled in the replication group` |

Deleting the App or removing the Resource deletes the cache and, on Rack version `3.26.1` or later, the security group and cache subnet group Convox created for it. A subnet group named with the `cacheSubnetGroupName` option is never deleted. See [Advisory](/reference/primitives/app/resource#advisory) for the wait and the rules that apply.

An option that Convox does not know is ignored. From Rack version 3.26.3, the deploy output and the App's logs (`convox logs`) name it: `resource <name>: ignored unknown options: <names>`.

### In-Transit Encryption

> Requires Rack version 3.26.3 or later. The options apply to `elasticache-redis` only: the containerized `redis` type has no TLS option.

| Attribute | Type | Default | Description |
| --------- | ---- | ------- | ----------- |
| **transitEncryptionEnabled** | boolean | unset | Encrypts connections to the cache with TLS. A new Resource is created with it. An existing Resource is changed in place, see [Turning It On for an Existing Resource](#turning-it-on-for-an-existing-resource). `false` turns encryption off. Removing the option does not |
| **transitEncryptionMode** | string | unset | `preferred` accepts plain and TLS connections, `required` accepts only TLS. Unset on a new Resource, AWS chooses `required`. Unset on an existing Resource, turning encryption on uses `preferred`, and a cache that is already encrypted keeps its mode |
| **password** | string | unset | The AUTH token of the cache, 16 to 128 characters. Needs in-transit encryption. Set it when the Resource is created |

`transitEncryptionEnabled` and `transitEncryptionMode` match in any letter case. `password` must be lowercase, and so must the values `preferred` and `required`. `transitEncryption` is not an option.

On earlier Rack versions, a new Resource with `transitEncryptionEnabled: true` also needs `password`.

#### Turning It On for an Existing Resource

AWS supports the change on Redis 7.0.5 or later. On an older engine the deploy fails with the error from AWS, so raise `version` first.

| Step | `convox.yml` | What happens |
| ---- | ------------ | ------------ |
| 1 | Add `transitEncryptionEnabled: true` and deploy | AWS turns encryption on in `preferred` mode. The App keeps its `redis://` URL and keeps working |
| 2 | No change. Deploy again once the cache is available | The URL becomes `rediss://` with a new hostname. `convox resources url <name>` shows it |
| 3, optional | Add `transitEncryptionMode: required` and deploy | The cache refuses plain connections |

After step 1, the deploy output and the App's logs (`convox logs`) carry this line. The cache's status in the AWS ElastiCache console shows when it is available again:

```text
system/k8s/state resource cache: in-transit encryption is being turned on: deploy again once the cache is available to move the app to TLS
```

| Case | Behavior |
| ---- | -------- |
| Step 2 needs a new Release | Use `convox deploy`, or `convox env set` with a promote. `convox apps params set`, `convox apps lock` and `convox apps unlock` do not change the URL |
| Step 2 before the cache is available | The deploy succeeds and keeps the old URL. Deploy again later |
| An encryption option changed while the cache is not available | Refused, with the cache's status: `failed to update redis replication group: replication group is modifying: deploy again once it is available` |
| Step 3 before step 2 | Refused: `failed to update redis replication group: transitEncryptionMode: required would disconnect the running app: set transitEncryptionEnabled: true and transitEncryptionMode: preferred, deploy until the resource URL starts with rediss://, then set required` |
| A client that reads `<NAME>_URL` | Must accept a `rediss://` URL before step 2. Some clients need a setting for it: Celery needs `ssl_cert_reqs` |
| A client that reads `<NAME>_HOST` and `<NAME>_PORT` | Turns TLS on in its own code. Release that change with the deploy of step 2, not step 1: until then the cache has no TLS, or the App still has the old hostname, which is not on the certificate. A client that turns TLS on only when `<NAME>_URL` starts with `rediss://` needs no timing |
| Before step 3 | Every client must use TLS, Timers and `convox run` included. The refusal reads the Resource URL and cannot see a client that takes `<NAME>_HOST` and connects without TLS |

#### Resource URL

| Cache | URL |
| ----- | --- |
| Has a `password` | `rediss://<password>@<host>:<port>/0` |
| `required` mode, no password | `rediss://<host>:<port>/0` |
| `preferred` mode with `transitEncryptionEnabled: true` in `convox.yml`, no password | `rediss://<host>:<port>/0` |
| `preferred` mode turned on in AWS only, or on an imported cache, no password | `redis://<host>:<port>/0` |
| No in-transit encryption | `redis://<host>:<port>/0` |

In `preferred` mode, removing `transitEncryptionEnabled` from `convox.yml`, or `convox releases rollback` to a Release without it, puts the App back on `redis://`, which still works. Use this when a client cannot use a `rediss://` URL. In `required` mode the URL stays `rediss://`.

An App that already sets `transitEncryptionEnabled: true` on a cache in `preferred` mode without a password moves from `redis://` to `rediss://` at its first deploy on Rack version 3.26.3. Check that its Redis client accepts a `rediss://` URL, or remove the option before that deploy.

#### Encryption Turned On in AWS

When in-transit encryption is turned on in AWS and not in `convox.yml`, the cache gets a new hostname, which the App receives at its next deploy. The App's logs then show `resource <name>: primary endpoint changed from <old> to <new>`.

| Mode set in AWS | Next deploy |
| --------------- | ----------- |
| `preferred` | New hostname, URL still `redis://`, until `convox.yml` sets `transitEncryptionEnabled: true` |
| `required` | New hostname, `rediss://`. The App cannot connect between the change in AWS and that deploy |

An imported Resource (`import`) follows the same table. The encryption options in `convox.yml` have no effect on it. Its URL is read from AWS at every promote, including the one that `convox apps params set`, `convox apps lock` and `convox apps unlock` run, and running Processes keep the URL they started with until they restart.

#### Turning It Off

Removing `transitEncryptionEnabled` from `convox.yml` does not turn encryption off in AWS. Set it to `false`, from `preferred` mode:

| Step | `convox.yml` | What happens |
| ---- | ------------ | ------------ |
| 1 | On a cache in `required` mode, set `transitEncryptionMode: preferred` and deploy | The cache accepts plain and TLS connections |
| 2 | Once the cache is available, set `transitEncryptionEnabled: false` and deploy | AWS turns encryption off. When it finishes, the App loses its connection to the cache until the next deploy |
| 3 | Deploy again once the cache is available | The App gets the new hostname in a `redis://` URL |

After step 2 the App's logs show `resource <name>: in-transit encryption is being turned off: deploy again once the cache is available`.

#### Downgrading

Below Rack version 3.26.3, a Resource without a password gets a `redis://` URL at its next deploy, which cannot connect to a cache in `required` mode. Before a downgrade, set `transitEncryptionMode: preferred` on such a cache and deploy. `required` is what AWS chooses for a new cache.

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME   TYPE               URL
cache  elasticache-redis  redis://hostname:port/0
```

### Getting Information about a Resource
```bash
$ convox resources info cache -a myapp
Name  cache
Type  elasticache-redis
URL   redis://hostname:port/0
```

### Getting the URL for a Resource
```bash
$ convox resources url cache -a myapp
redis://hostname:port/0
```

A cache with a `password` or with in-transit encryption can have a `rediss://` URL instead. See [Resource URL](#resource-url).

### Starting a Proxy to a Resource
```bash
$ convox resources proxy cache -a myapp
Proxying localhost:6379 to hostname:port
```
> Proxying allows you to connect tools on your local machine to Resources running inside the Rack.
