---
title: "Postgres"
description: "A Postgres Resource links to a Service in convox.yml, running as a container by default or as an AWS RDS managed instance with the rds-postgres type."
slug: postgres
url: /reference/primitives/app/resource/postgres
---
# Postgres

## Definition

A Postgres Resource is defined in [`convox.yml`](/configuration/convox-yml) and linked to one or more [Services](/reference/primitives/app/service).

```yaml
resources:
  database:
    type: postgres
services:
  web:
    resources:
      - database
```

## Containerized Options

By default, Convox runs Postgres as a container inside your Rack. This is fast to set up and ideal for development and staging environments.

```yaml
resources:
  database:
    type: postgres
    options:
      version: "16-trixie"
      storage: 20
```

| Attribute   | Type   | Default     | Description                                     |
| ----------- | ------ | ----------- | ----------------------------------------------- |
| **version** | string | `16-trixie` | The `postgres` Docker image tag. The default applies when the Resource is created. Write it in quotes, see [Quote the Version](/reference/primitives/app/resource#quote-the-version) |
| **storage** | int    | `10`        | The amount of persistent storage (in GB)        |
| **cpu**     | int    |             | CPU request and limit for the container, in millicores |
| **mem**     | int    |             | Memory request and limit for the container, in MiB |

> On Rack version `3.26.0` or later, a new Resource without `version` runs `16-trixie`. An existing Resource keeps the version it runs, which is `10.5` for a Resource created with the earlier default. See [Containerized Versions](/reference/primitives/app/resource#containerized-versions) to move to a newer version.

- `16-trixie` pins the Debian base of the image as well as the Postgres major version.
- New Resources use `scram-sha-256` password authentication, where `10.5` used `md5`. Client libraries too old to support SCRAM cannot connect.
- A `version` above 16 runs, but [`convox resources export`](/reference/cli/resources#resources-export) cannot dump it: the Rack runs `pg_dump` 16, which refuses a newer server. `convox resources console` and `convox resources import` still work.

## AWS RDS Managed Postgres Resources

Convox allows the creation of Postgres resources via AWS RDS. This provides enhanced durability, automated backups, and managed service benefits. Use `rds-postgres` as the resource type:

```yaml
resources:
  database:
    type: rds-postgres
    options:
      class: db.m5.large
      storage: 100
      version: "16"
      deletionProtection: true
      durable: true
      encrypted: true
      backupRetentionPeriod: 7
      preferredBackupWindow: 02:00-03:00
      preferredMaintenanceWindow: sun:05:00-sun:06:00
services:
  web:
    resources:
      - database
```

### RDS Features

- **Read Replica Support**: Configure read replicas for improved read scalability and reliability. Read replicas can be promoted to active primaries if needed.
- **Import Existing RDS Database**: Import existing AWS RDS databases into a Convox rack for management or access via linking.

### RDS Configuration Options

| Attribute                     | Type    | Default          | Description                                                                                                   |
| ----------------------------- | ------- | ---------------- | ------------------------------------------------------------------------------------------------------------- |
| **class**                     | string  | **Required**     | The compute and memory capacity of the DB instance (e.g., `db.t3.micro`, `db.m5.large`). Required for a primary; a read replica defaults to the source's class |
| **version**                   | string  | **Required**     | The version of the database engine (e.g., `16`, `15`, `14`). Write it in quotes: an unquoted `16.10` is read as `16.1`. Not accepted on a read replica, which runs the source's version |
| **storage**                   | int     | `20`             | The amount of storage (in GB) to allocate for the DB instance. A read replica defaults to the source's storage and cannot be smaller |
| **encrypted**                 | boolean | `false`          | Whether to enable storage encryption. Immutable after creation                                                |
| **deletionProtection**        | boolean | `false`          | Whether to enable deletion protection for the DB instance                                                    |
| **durable**                   | boolean | `false`          | Whether to create a Multi-AZ DB instance for high availability                                               |
| **backupRetentionPeriod**     | int     | `1`              | The number of days for which automated backups are retained. Set to `0` to disable automated backups         |
| **preferredBackupWindow**     | string  | AWS managed      | The daily time range for automated backups in UTC (format: `hh24:mi-hh24:mi`, at least 30 minutes)          |
| **preferredMaintenanceWindow**| string  | AWS managed      | The weekly time range for system maintenance in UTC (format: `ddd:hh24:mi-ddd:hh24:mi`)                     |
| **iops**                      | int     |                  | The amount of provisioned IOPS                                                                               |
| **port**                      | int     | `5432`           | The port on which the database accepts connections. Immutable after creation                                  |
| **masterUserPassword**        | string  | Convox generated | The password for the master user. Set as an environment variable to avoid hardcoding                         |
| **allowMajorVersionUpgrade**  | boolean | `true`           | Whether major version upgrades are allowed                                                                   |
| **autoMinorVersionUpgrade**   | boolean | `true`           | Whether minor version upgrades are applied automatically                                                     |
| **dbParameterGroupName**      | string  | AWS default      | The name of an existing DB parameter group for the instance. See [Connection URL](#connection-url) for the `sslmode` a custom group gives|
| **readSourceDB**              | string  |                  | Makes this Resource a read replica of `#convox.resources.<name>` (an RDS Resource in the same App, Rack version `3.26.1` or later) or of an RDS instance identifier or ARN. See [Read Replicas](/reference/primitives/app/resource#read-replicas) |
| **import**                    | string  |                  | The database identifier for importing an existing RDS instance. Requires `masterUserPassword`                |

### Connection URL

From Rack version 3.26.2, the `sslmode` at the end of an `rds-postgres` Resource's URL follows the running RDS instance:

| RDS instance | URL ends in |
|--------------|-------------|
| PostgreSQL 15 or later on an AWS default parameter group (`default.*`) | `?sslmode=require` |
| PostgreSQL 14 or earlier | `?sslmode=disable` |
| any version on a custom DB parameter group, set with the `dbParameterGroupName` option or carried by an instance brought in with `import` | `?sslmode=disable` |

The URL is the `<NAME>_URL` variable in linked Services, the URL `convox resources` and `convox resources url` show, and the connection `convox resources export` and `convox resources import` use. The engine version and parameter group are read from the instance, not from the `version` option, so read replicas, snapshot restores and imported instances follow the database they run. An existing Resource's URL changes at the App's next deploy or promote, including the re-promote that `convox apps params set`, `convox apps lock` and `convox apps unlock` run. A Rack update alone does not change it. The `<NAME>_USER`, `<NAME>_PASS`, `<NAME>_HOST`, `<NAME>_PORT` and `<NAME>_NAME` variables carry no TLS setting.

Convox does not read the settings of a custom parameter group. If yours sets `rds.force_ssl=1`, or the Rack runs a version before 3.26.2 and the instance runs PostgreSQL 15 or later on a default parameter group, the server refuses `sslmode=disable` with `no pg_hba.conf entry ... no encryption`. Replace `sslmode=disable` with `sslmode=require` in the application, or build the connection from the `<NAME>_USER`, `<NAME>_PASS`, `<NAME>_HOST`, `<NAME>_PORT` and `<NAME>_NAME` variables.

`sslmode=require` encrypts the connection without verifying the server certificate in libpq-based clients (`psql`, Ruby `pg`, psycopg), Go pgx and lib/pq, and asyncpg. node-postgres (`pg`) treats `require` as `verify-full`, so a Node.js App fails with `self-signed certificate in certificate chain` until it trusts the RDS certificate bundle. Add the bundle from `https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem` to the image and set `NODE_EXTRA_CA_CERTS` to its path. An `ssl` object passed in code does not help, because `pg` applies the URL's `sslmode` over it. Libraries that connect through `pg` with the URL behave the same.

[`convox resources export`](/reference/cli/resources#resources-export) cannot dump an instance running PostgreSQL 17 or later: the Rack runs `pg_dump` 16, which refuses a newer server.

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME      TYPE          URL
database  rds-postgres  postgres://username:password@host.name:port/database?sslmode=require
```

### Getting Information about a Resource
```bash
$ convox resources info database -a myapp
Name  database
Type  rds-postgres
URL   postgres://username:password@host.name:port/database?sslmode=require
```

### Getting the URL for a Resource
```bash
$ convox resources url database -a myapp
postgres://username:password@host.name:port/database?sslmode=require
```

### Launching a Console
```bash
$ convox resources console database -a myapp
psql (16.2 (Debian 16.2-1.pgdg120+2), server 16.2)
Type "help" for help.
database=#
```

The console is available for the containerized `postgres` type. On an `rds-postgres` Resource the command returns `console not available for resources of type: rds-postgres`; use [`convox resources proxy`](/reference/cli/resources#resources-proxy) and a local client.

### Starting a Proxy to a Resource
```bash
$ convox resources proxy database -a myapp
Proxying localhost:5432 to host.name:port
```
> Proxying allows you to connect tools on your local machine to Resources running inside the Rack.

### Exporting Data from a Resource
```bash
$ convox resources export database -f /tmp/db.sql
Exporting resource data... OK
```

### Importing Data to a Resource
```bash
$ convox resources import database -f /tmp/db.sql
Importing resource data... OK
```

The file must be plain SQL, not a `pg_dump` custom-format archive. See [resources import](/reference/cli/resources#resources-import) for large dumps and how to check the result of an import.
