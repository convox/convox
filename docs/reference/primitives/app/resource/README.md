---
title: "Resource"
description: "A Resource is a network-accessible backing service such as a database or cache, available containerized, as an AWS managed service, or on Convox Cloud."
slug: resource
url: /reference/primitives/app/resource
---
# Resource

A Resource is a network-accessible external service such as a database or cache. Convox supports three resource deployment models:

- **Containerized**: Runs the resource inside your Rack cluster. Fast to set up, low cost, ideal for development and staging.
- **AWS Managed (RDS/ElastiCache)**: Provisions a fully managed AWS service. Use for production workloads requiring durability, backups, and high availability.
- **Convox Cloud Databases**: Managed databases available on [Convox Cloud](/cloud/databases) with simplified configuration and pricing. They are written as `postgres`, `mysql` or `mariadb` with `provider: aws`. On a Rack, use the `rds-` types: `provider: aws` fails the promote with `resource <name>: provider aws is not supported on this rack`.

## Resource Definition

A Resource is defined in [`convox.yml`](/configuration/convox-yml) and linked to one or more [Services](/reference/primitives/app/service).

```yaml
resources:
  main:
    type: postgres
services:
  web:
    resources:
      - main
```

### Resource Names

A Resource name can contain lowercase letters, digits and dashes, and starts with a letter. It cannot end with a dash. The name of an `rds-*` or `elasticache-*` Resource is also limited to 20 characters.

Give each Resource of an App a name that differs from the others in letters, not only in digits. Convox leaves the digits out of a Resource name when it names the Kubernetes objects behind the Resource, so `pg16` becomes `resource-pg`. Two Resources of one App whose names differ only in digits share those objects and get the same URL. The names of the environment variables keep their digits (`PG16_URL`).

| Names in one App | Result from Rack version 3.26.3 |
|------------------|----------------------------------|
| `pg14` and `pg16`, or `redis` and `redis2` | A promote that adds either one is refused, and so is the first promote of an App |
| The same pair, both already in the running Release | Deploys as before, and the Build prints a `WARNING:` that names the pair |
| `pg14` and `pgnew` | Accepted |
| One Resource with digits, such as `pg14` | Accepted |
| `pg-16`, or any name that ends with a dash once its digits are removed | The Build fails with `resource name pg-16 invalid, must not end with a dash after digits are removed` |

On earlier Rack versions the pair deploys without a message.

The refusal comes at promote, before anything is created:

```text
resources pg14 and pg16 differ only in digits, which are dropped from the names of the objects behind them, so both would get the same URL.
  If you are adding one of them, give the new one a name that differs in letters. Keep the name of the one already deployed, because renaming it can delete its data.
  If another app already runs this convox.yml, run "convox resources" on that app first, because renaming or removing either one can delete its data.
  To go back to a release that already ran both, use "convox releases rollback <release> --force".
```

| Case | Behavior |
|------|----------|
| `convox apps params set`, `convox apps lock`, `convox apps unlock` | Not checked |
| `--force` on `convox deploy`, `convox releases promote` or `convox releases rollback` | Skips the check |
| `convox env set --promote` after a refused deploy | Refused too, because it uses the newest Build. Deploy without the pair, or run `convox releases rollback` to the running Release |
| `convox apps import` of an App that ran a pair | Stops at the promote, after the Build and the environment are imported. Run `convox releases promote <release> --force`, then load each Resource with `convox resources import` |
| `convox build --external` | The Build `WARNING:` and the `pg-16` error need CLI version 3.26.3. The refusal at promote works with any CLI version |

#### Ending a Pair an App Already Runs

Both URLs of a running pair lead to one of the two Resources. Find out which one is in use, keep it, and remove the other.

| Pair | Which one is in use |
|------|---------------------|
| Two RDS Resources, or two ElastiCache Resources | `convox resources` lists both with one URL. The host starts with the name of the one in use (ElastiCache can put `master.` in front) |
| Two containerized Resources | `convox resources` lists only the one in use |
| A containerized Resource and an RDS or ElastiCache Resource | The RDS or ElastiCache one |
| An RDS and an ElastiCache Resource | The ElastiCache one |
| One or both replaced by an environment variable such as `DB2_URL` | Compare the URL with the variables. The name listed can be the other one |

1. When the Resource that is not in use holds nothing you need, remove it from `convox.yml`. A removed RDS Resource is deleted with a final snapshot, unless it has `deletionProtection` or is a read replica.
2. Point the old variable at the Resource that stays, for example `- pg14:PG16_URL` in the Service's `resources`. See [Linking to a Custom Environment Variable Name](#linking-to-a-custom-environment-variable-name).
3. To have two separate databases, add the second one under a name that differs in letters, then move the data with `convox resources export` and `convox resources import`.

> The Resource that is not in use can still hold data: everything written before the other one was added. Removing a containerized Resource deletes its volume, with no snapshot, and `convox resources export` cannot save that data when the other Resource is RDS: it connects to the shared URL, so it exports the RDS database under either name. Renaming does not end a pair either, because a rename removes one Resource and adds an empty one. Two containerized Resources of the same type and version share one volume, and removing either of them keeps the volume and its data.

## Types

### Containerized

- [`mariadb`](/reference/primitives/app/resource/mariadb)
- [`memcached`](/reference/primitives/app/resource/memcached)
- [`mysql`](/reference/primitives/app/resource/mysql)
- [`postgis`](/reference/primitives/app/resource/postgis)
- [`postgres`](/reference/primitives/app/resource/postgres)
- [`redis`](/reference/primitives/app/resource/redis)

> Containerized Resource images are pulled as-is from upstream and carry no architecture selection. Among the default images, only `postgis/postgis` has no arm64 variant, for any tag, so on a Rack whose workload nodes can be arm64 a `postgis` Resource can stay Pending with an image pull error (`no match for platform in manifest`). Existing Resources still on the earlier defaults `memcached:1.4.34` or `mysql:5.7.23` have no arm64 variant either. On those Resources, set a `version` or `image` that publishes arm64.

### AWS Managed (RDS/ElastiCache)

- `rds-mariadb`
- `rds-mysql`
- `rds-postgres`
- `elasticache-redis`
- `elasticache-memcached`

See [AWS RDS Managed Database Resources](#aws-rds-managed-database-resources) and [AWS ElastiCache Redis and Memcached Resources](#aws-elasticache-redis-and-memcached-resources) below for configuration details.

A deploy that adds an AWS managed Resource waits for the instance to become available before it updates the App's Services, which commonly takes 10 to 15 minutes, and the App shows `updating` throughout. An existing Resource that is not available at promote time holds the deploy only for a short lookup, except an imported ElastiCache cache (`import`), which the promote checks every 30 seconds until it is available. From Rack version `3.25.10`, [`convox apps cancel`](/reference/cli/apps#apps-cancel) works during the wait.

## Containerized Versions

A containerized Resource runs the upstream Docker Hub image at the tag set in `options.version`. When `version` is not set, a new Resource gets the default for its type:

| Type | Image | Default from Rack version `3.26.0` | Default before `3.26.0` |
|------|-------|-------------------------------------|-------------------------|
| `mariadb` | `mariadb` | `11.4` | `10.6.0` |
| `memcached` | `memcached` | `1.6` | `1.4.34` |
| `mysql` | `mysql` | `8.4` | `5.7.23` |
| `postgis` | `postgis/postgis` | `16-3.6` | `10-3.2` |
| `postgres` | `postgres` | `16-trixie` | `10.5` |
| `redis` | `redis` | `8` | `4.0.10` |

The default applies only when the Resource is created. An existing Resource without `version` keeps the version it runs: updating the Rack does not change it, and removing `version` from an existing Resource keeps the running version instead of moving to the default. Updating a Rack to `3.26.0` restarts no Resource.

To move an existing Resource to a newer version, set `version`, in quotes. Postgres and PostGIS do not open data written by an older major version (Postgres 16 refuses a 10.x data directory), and MySQL 8.4 does not open data written by 5.7. In those cases, export the data with [`convox resources export`](/reference/cli/resources#resources-export), add a new Resource on the new version, and load the data with [`convox resources import`](/reference/cli/resources#resources-import). Give the new Resource a name that differs from the existing one in letters, such as `pgnew` beside `pg14`: a second Resource named `pg16` is refused, because the two names differ only in digits (see [Resource Names](#resource-names)). MariaDB starts on data written by an older major version and upgrades it in place, after which the older version can no longer open it.

### Quote the Version

Write `version` in quotes on every Resource, containerized, RDS and ElastiCache: `version: "8.0"`. A quoted version reads the same on every Rack version, for new and for existing Resources. Without quotes, YAML reads a decimal such as `8.0` or `16.10` as a number, which loses its trailing zero.

From Rack version `3.26.3`, a new containerized Resource runs an unquoted decimal as written:

| In `convox.yml` | New Resource before `3.26.3` | New Resource from `3.26.3` |
|-----------------|------------------------------|----------------------------|
| `version: 8.0` | `mysql:8` | `mysql:8.0` |
| `version: 7.0` | `redis:7` | `redis:7.0` |
| `version: 10.10` | `mariadb:10.1` | `mariadb:10.10` |
| `version: 16.10` | `postgres:16.1` | `postgres:16.10` |
| `version: "8.0"`, `8`, `8.4`, `8.0.40`, `16-trixie` | as written | as written |

Updating the Rack restarts no Resource and changes no image. For a Resource that already exists, an unquoted decimal is still read the way earlier Rack versions read it:

| `convox.yml` | Existing Resource |
|--------------|-------------------|
| An unquoted decimal, unchanged (`version: 8.0` on a Resource that runs `mysql:8`) | `mysql:8` on every deploy, and the deploy prints the line below |
| An unquoted decimal, changed (`16.9` to `16.10` on a Resource that runs `postgres:16.9`) | Read as `16.1`, so `postgres:16.1`, with the line. `"16.10"` in quotes runs `postgres:16.10` |
| The same version in quotes (`version: "8.0"`) | `mysql:8.0` |
| The shorter version written out (`version: 8`), or any version that is not an unquoted decimal ending in a zero | As written, no line |
| An unquoted decimal on a Resource that already runs exactly that tag | Stays on it, no line |

A `postgres`, `postgis`, `mysql` or `mariadb` Resource whose Deployment was deleted outside Convox while its volume remained counts as existing.

The line appears in the `convox deploy` output and in the App's logs (`convox logs`):

```text
system/k8s/state resource db: version 8.0 without quotes is read as 8 for an existing resource, as on earlier rack versions, and runs mysql:8. Write 8 to keep that, or "8.0" in quotes to run mysql:8.0, which must be able to read the existing data
```

It prints on every promote of an App with such a Resource, `convox apps params set` included. For `redis` and `memcached`, which have no volume, the line ends after the image name. It does not appear on an AWS Rack with [app_cloudwatch_disable](/configuration/rack-parameters/aws/app_cloudwatch_disable) or [cloudwatch_disable](/configuration/rack-parameters/aws/cloudwatch_disable) set to `true`.

| Topic | Behavior |
|-------|----------|
| An existing MySQL Resource that runs `mysql:8` | Write `8` or `"8.4"`. Its data has been opened by MySQL 8.4, and `mysql:8.0` does not open it: with `"8.0"` the database is down until the deploy rolls back or is cancelled with `convox apps cancel` |
| A new App from an existing `convox.yml`, such as a review App | Runs the version as written, which can differ from the image an older App runs from the same file. Write the version the older App runs, such as `8`, to get the same image in both |
| `rds-*` and `elasticache-*` Resources, and Resources with `provider: aws` | Not changed. An unquoted decimal is still read as a number (`16.10` is `16.1`), for new and existing Resources |
| Other options | Not changed. `storage: 10.0` is still `10` |
| `image` | Used as written |
| Downgrade below `3.26.3` | The next promote reads an unquoted decimal as a number again. A Resource created on `3.26.3` from `version: 8.0` moves from `mysql:8.0` to `mysql:8`, which upgrades its data to MySQL 8.4 for good. One from `version: 16.10` moves to `postgres:16.1`. One from `version: 10.10` gets `mariadb:10.1` and does not start. Quote the version before the downgrade |

On Rack version `3.26.0` or later, a deploy fails with this error when Convox cannot tell which version wrote a `postgres`, `postgis`, `mysql` or `mariadb` Resource's data:

```text
resource main has existing data but its running version is unknown, set options.version in convox.yml
```

Nothing is applied when this error appears. Set `version`, in quotes, and deploy again. These Resources count as existing, so an unquoted `10.10` is read as `10.1`:

| Cause | Set `version` to |
|-------|------------------|
| `type` changed between `postgres` and `postgis` | a tag of the new type at the major version that wrote the data, such as `10-3.2` for 10.5 data now typed `postgis` |
| `image` removed from the Resource | a tag of the Resource's type at the major version the custom image ran |
| the Resource's Deployment was deleted outside Convox while its volume remained | the version the Resource ran |

## Containerized Data and Availability Zones

Containerized `postgres`, `postgis`, `mysql` and `mariadb` Resources keep their data on a block volume: EBS on AWS, a zonal disk on GCP and Azure. The volume is created in the zone of the node the Resource first runs on, and it can attach only to nodes in that zone. If the Rack no longer has a node in that zone, the Resource stays Pending.

This happens after any Rack change that leaves no node in the volume's zone. On AWS, one such change is setting [`karpenter_enabled`](/configuration/rack-parameters/aws/karpenter_enabled) to `false` on a Rack with `high_availability=false`: Karpenter nodes run in every zone of the Rack's subnets, and the managed node group runs in one. Before such a change, run `convox resources export` for each containerized database.

To recover a Resource that is stuck Pending:

1. Give the Rack a node in the volume's zone again, for example by undoing the change. The Resource starts with its data.
2. If the data is exported or disposable, remove the Resource from `convox.yml` and deploy, which deletes the volume and its data. Then add the Resource back, deploy, and load the export with `convox resources import`.

Moving an EBS volume to another zone takes an EBS snapshot and restore in AWS, outside Convox.

## Linking

Linking a Resource to a [Service](/reference/primitives/app/service) causes an environment variable to be injected into [Processes](/reference/primitives/app/process) of that [Service](/reference/primitives/app/service) based on the name of the Resource.

The credential details will be stored in the environment variables, and you can use the FQDN (URL) or each credential separately.

For example, a `postgres` resource named `main` (as in the example above) would be injected like this:

```text
MAIN_URL=postgres://username:password@host.name:port/database
MAIN_USER=username
MAIN_PASS=password
MAIN_HOST=host.name
MAIN_PORT=port
MAIN_NAME=database
```

### Linking to a Custom Environment Variable Name

Each entry in a service's `resources:` list accepts two forms:

| Form | Result |
|------|--------|
| `- main` | Injects all six credential variables (`MAIN_URL`, `MAIN_USER`, `MAIN_PASS`, `MAIN_HOST`, `MAIN_PORT`, `MAIN_NAME`) |
| `- main:MY_ENV_NAME` | Injects a single variable named `MY_ENV_NAME` containing one credential of `main` |

Use the aliased form when your application expects a credential under a specific name, such as `DATABASE_URL` or `SPRING_DATASOURCE_URL`. The credential placed in the variable is selected by the last `_`-separated segment of the name you choose:

| Name ends in | Credential injected |
|--------------|---------------------|
| `_URL` | Connection URL |
| `_USER` | Username |
| `_PASS` | Password |
| `_HOST` | Host |
| `_PORT` | Port |
| `_NAME` | Database name |
| anything else | Connection URL |

The suffix match is case-sensitive and matches the entire last segment, so `DB_PASSWORD` does not match `_PASS` and receives the connection URL.

```yaml
services:
  web:
    resources:
      - main:DATABASE_URL        # ends in _URL, gets the URL
      - main:DB_HOST             # ends in _HOST, gets only the host
      - main:POSTGRES_DSN        # _DSN is not a credential suffix, gets the URL
```

The variable is created entirely by the resource link. Do not also list it under `environment:`.

> Write the entry with no space after the colon. `- main:DATABASE_URL` is a YAML string and parses correctly; `- main: DATABASE_URL` is a YAML map and fails to load with `cannot unmarshal !!map into string`.

Both linking forms behave identically for every resource type, including the `rds-*` and `elasticache-*` types, and apply to [Timer](/reference/primitives/app/timer) pods and `convox run` processes as well as Service processes.

Resource credentials are injected into the container at runtime. They do not appear in `convox env` output, and they are not visible to `${}` interpolation in `convox.yml`. See [Environment Variables: Interpolation](/configuration/environment#interpolation).

## Custom Images

You can also pass a compatible custom image for all resource types.

To use a custom image, include the `image` field in your resource configuration:

```yaml
resources:
  main:
    type: postgres
    image: pgvector/pgvector:pg16
services:
  web:
    resources:
      - main
```

Note:

1. Always include the image tag when specifying a custom image. If no tag is provided, the `latest` tag will be used. Ensure that the specified image has a `latest` tag or provide a specific tag to avoid errors.
2. The image field takes precedence over the version field. If both are specified, the version field will be ignored.
3. Removing `image` from a `postgres`, `postgis`, `mysql` or `mariadb` Resource that already has data fails the deploy until `version` is set. See [Containerized Versions](#containerized-versions).
4. On a Rack with [build_registry_scope](/configuration/rack-parameters/aws/build_registry_scope) set to `app` (Rack version 3.26.3 or later), an image in another App's repository of the Rack registry is refused at promote with `resource main: image <image> belongs to another app, which is not allowed while build_registry_scope=app`.

Example:

```yaml
resources:
  my-redis:
    type: redis
    image: custom-redis-image:6.2
    options:
      version: "6.0"
```

In this example, a custom Redis image named `custom-redis-image` with tag `6.2` will be used.

## Overlays

By default, any Resources you define will be satisfied by starting a containerized version on your [Rack](/reference/primitives/rack). This allows you to get up and running as quickly as possible and provides a low-cost solution and more effective usage of your Rack.

In your production environment, or for particular usage requirements, you may wish to replace the containerized Resources with a managed cloud service for durability. For instance, on AWS you may wish to utilize RDS to provide you with a Database, or replace a containerized Redis instance with an ElastiCache-managed resource.

Resource Overlays provide you with a simple and effective way to maintain the cheaper and efficient containerized Resources on the environments you wish, while switching them out for the cloud-provider managed services on those environments that require them.

### Example: Development vs Production Resources

In development, you might use a containerized Postgres resource:

```yaml
resources:
  database:
    type: postgres
services:
  web:
    resources:
      - database
```

For production, you can overlay this with an AWS RDS managed database without changing your application code:

```yaml
resources:
  database:
    type: rds-postgres
    options:
      class: db.m5.large
      storage: 100
      encrypted: true
      durable: true
services:
  web:
    resources:
      - database
```

The environment variable injected into your service (e.g., `DATABASE_URL`) uses the same format in both cases, so your application connects to either resource transparently.

If you wish to replace any of those containerized Resources on a Rack, to stop them being initiated, you can manually set a matching environment variable on your [App](/reference/primitives/app). The corresponding Resource will then not be started by Convox on that Rack.

```bash
$ convox env set MAIN_URL=postgres://username:password@postgres-instance1.123456789012.us-east-1.rds.amazonaws.com:5432/database -r production-rack
Setting MAIN_URL... OK
Release: RABCDEFGHI
```

By doing this, a containerized `main` resource will now no longer be started on the `production-rack` for this app. The service will instead communicate with the managed database.

## AWS RDS Managed Database Resources

In addition to containerized resources, Convox allows the creation of database resources (mariadb, mysql, and postgres) via AWS RDS. This integration provides enhanced durability and managed service benefits. Below are the basic configurations required for using AWS RDS resources.

### Defining AWS RDS Resources

AWS RDS resources are specified with a `rds-` prefix followed by the database type (e.g., `rds-mariadb`, `rds-mysql`, `rds-postgres`). Here is a general example of how to define AWS RDS resources:

```yaml
resources:
  database:
    type: rds-postgres
    options:
      storage: 100
      class: db.t3.large
      version: "16"
services:
  web:
    resources:
      - database
```

For detailed configuration options and defaults for each type of AWS RDS resource, refer to the specific resource documentation pages:

- [MariaDB](/reference/primitives/app/resource/mariadb)
- [MySQL](/reference/primitives/app/resource/mysql)
- [PostgreSQL](/reference/primitives/app/resource/postgres)

From Rack version 3.26.2, the URL of an `rds-postgres` Resource ends in an `sslmode` that follows the RDS instance's engine version and parameter group. See [Connection URL](/reference/primitives/app/resource/postgres#connection-url).

### Advisory

If an application is deleted, it will delete its created RDS databases. We advise enabling `deletionProtection` for any production or critical databases to avoid any accidental removal; with it set, the database and its groups are left in place. If a database is imported, the database will not be removed if the application is deleted and it will need to be manually deleted.

On Rack version `3.26.1` or later, deleting the App or removing an RDS Resource from `convox.yml` also deletes the security group and DB subnet group Convox created for the database, after the database is gone. The App shows `deleting` until the database and both groups are deleted, and [`convox apps delete`](/reference/cli/apps#apps-delete) waits up to 35 minutes for that, then prints `ERROR: timeout` while the delete continues. The delete typically takes 15 to 30 minutes, and longer for a large database because of its final snapshot. A subnet group named with the `dbSubnetGroupName` option and a security group supplied with `vpcSecurityGroups` are never deleted. If something outside the Resource still uses one of the groups, such as a promoted read replica that was kept or a security group rule that references the group, the Rack retries for 6 hours, then finishes the delete and leaves that group in place.

Re-adding a Resource with the same name while its delete is still running fails the deploy with `resource <name> is still being deleted, promote again once it is gone`. Deploy again after the delete finishes.

Racks before `3.26.1` left these groups behind on every delete, and `3.26.1` does not remove the ones already left. Delete them by hand once nothing uses them. Their names start with `db-sg-` and `db-subg-`.

## RDS Features

### Read Replicas

Read replicas allow you to create read-only copies of your database to improve read scalability and reliability.

To configure a read replica, use the `readSourceDB` option to point to another database using the name you've chosen in the `convox.yml`:

```yaml
resources:
  mydb:
    type: rds-postgres
    options:
      storage: 100
      class: db.t3.large
      version: "16"
  dbrr:
    type: rds-postgres
    options:
      readSourceDB: "#convox.resources.mydb"
services:
  web:
    resources:
      - mydb
      - dbrr
```

`readSourceDB` takes one of two forms:

| Form | Source |
|------|--------|
| `#convox.resources.<name>` | an RDS Resource in the same App. Requires Rack version `3.26.1` or later |
| an RDS instance identifier, or an instance ARN for a source in another region | an RDS instance outside the App. Also set `masterUserPassword` to the source's master password |

The replica uses the source's instance class and storage, and for a source in the same App its security group, unless `class`, `storage` or `vpcSecurityGroups` is set on the replica. A replica's `storage` cannot be smaller than the source's. The replica always runs the source's engine version: setting `version`, `encrypted`, `backupRetentionPeriod`, `preferredBackupWindow`, `preferredMaintenanceWindow` or `allowMajorVersionUpgrade` on a replica fails its creation with `param '<name>' is not allowed or supported`, such as `param 'EngineVersion' is not allowed or supported` for `version`.

The source needs automated backups: `backupRetentionPeriod` of `1` or more, which is the default.

Add the source in one deploy and the replica in a later one. When both are added in the same deploy, that deploy fails with `InvalidDBInstanceState` because the source is still being created. Deploy again once the source has finished creating, commonly 10 to 15 minutes later.

From Rack version 3.26.2, a deploy provisions each source before its replica wherever each is declared in `convox.yml`. On Racks before 3.26.2, a replica added in the same deploy as its source must be declared below it.

**Immutable Attributes for Read Replicas**:
- `readSourceDB`, including a switch between an RDS identifier and the `#convox.resources.<name>` form
- Engine version
- Storage type
- Storage encryption
- Storage volume

To promote a read replica to an active primary DB, remove the `readSourceDB` option from the `convox.yml` and redeploy. Promotion cannot be undone: adding `readSourceDB` back to a promoted replica, or rolling back to a Release that still has it, is ignored. Removing the replica Resource from `convox.yml` deletes the replica instead of promoting it.

Resource linking works the same with read replicas, meaning environment variables for both primary and read replica databases will be created based on their respective YAML names.

### Database Import

Database import allows you to integrate any RDS managed database or Elasticache into Convox, whether it was initially created by Convox or not.

```yaml
resources:
  mydb-import:
    type: rds-postgres
    options:
      import: mydb-rtest-rc6-7924r-postgres-rds-check
      masterUserPassword: ${MYDBPASS}
services:
  web:
    resources:
      - mydb-import
```

**Usage**:
- Set the `import` option before deploying. For an RDS database, also set `masterUserPassword`. For an ElastiCache Redis cache with AUTH enabled, also set `password`.
- As long as the `import` option is set, the database will act as a passive linked access database.
- Remove the `import` option and redeploy to manage the database through Convox.
- While `import` is set, no configured options other than these are considered. If `import` is removed, the application will have management control over the RDS database, and the `masterUserPassword` no longer needs to be configured.

You can set the master user password using `convox env set` before deploying:

```bash
$ convox env set MYDBPASS=my_secure_password -a myapp
Setting MYDBPASS... OK
Release: RABCDEFGHI
```

## AWS ElastiCache Redis and Memcached Resources

Convox supports native AWS ElastiCache Redis and Memcached instances for high-performance caching solutions. These managed cache instances can be defined and linked to services similarly to other managed resources.

### Defining AWS ElastiCache Resources

AWS ElastiCache resources are specified with an `elasticache-` prefix followed by the cache type (`redis` or `memcached`). Below are examples of defining both Redis and Memcached resources:

**Redis Example**:
```yaml
resources:
  cache:
    type: elasticache-redis
    options:
      class: cache.t3.micro
      version: "6.2"
services:
  web:
    resources:
      - cache
```

**Memcached Example** (the `nodes` parameter must be set):
```yaml
resources:
  cache:
    type: elasticache-memcached
    options:
      version: "1.6.6"
      class: cache.t4g.micro
      nodes: 1
services:
  web:
    resources:
      - cache
```

> **Note:** The `nodes` option is required for Memcached and must be set to the desired number of nodes for the Memcached cluster.

For detailed configuration options and examples for each type of AWS Elasticache resource, refer to the specific resource documentation pages:

- [Redis](/reference/primitives/app/resource/redis)
- [Memcached](/reference/primitives/app/resource/memcached)

To encrypt connections to an `elasticache-redis` Resource, see [In-Transit Encryption](/reference/primitives/app/resource/redis#in-transit-encryption).

Deleting the App or removing an ElastiCache Resource from `convox.yml` deletes the cache. On Rack version `3.26.1` or later it also deletes the security group and cache subnet group Convox created for it, with the same wait and rules as RDS (see [Advisory](#advisory)). An imported instance is not deleted, and a subnet group named with the `cacheSubnetGroupName` option or a security group supplied with `securityGroupIds` is never deleted. Groups left behind by Racks before `3.26.1` have names starting with `cache-sg-` and `cache-subg-`.

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME  TYPE      URL
main  postgres  postgres://username:password@host.name:port/database
```

### Getting Information about a Resource
```bash
$ convox resources info main -a myapp
Name  main
Type  postgres
URL   postgres://username:password@host.name:port/database
```

### Getting the URL for a Resource
```bash
$ convox resources url main -a myapp
postgres://username:password@host.name:port/database
```

### Launching a Console
```bash
$ convox resources console main -a myapp
psql (16.2 (Debian 16.2-1.pgdg120+2), server 16.2)
Type "help" for help.
database=#
```

### Starting a Proxy to a Resource
```bash
$ convox resources proxy main -a myapp
Proxying localhost:5432 to host.name:port
```
> Proxying allows you to connect tools on your local machine to Resources running inside the Rack.

### Exporting Data from a Resource
```bash
$ convox resources export main -f /tmp/db.sql
Exporting resource data... OK
```

### Importing Data to a Resource
```bash
$ convox resources import main -f /tmp/db.sql
Importing resource data... OK
```

The file must be plain SQL. See [resources import](/reference/cli/resources#resources-import) for the supported types, large dumps and how to check the result of an import.

## See Also

- [Convox Cloud Databases](/cloud/databases) for managed databases with simplified pricing on Convox Cloud
- [Environment Variables](/configuration/environment) for configuring resource connection strings
