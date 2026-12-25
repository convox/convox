---
title: "MariaDB"
description: "A MariaDB Resource links to a Service in convox.yml, running as a container by default or as an AWS RDS managed instance with the rds-mariadb type."
slug: mariadb
url: /reference/primitives/app/resource/mariadb
---
# MariaDB

## Definition

A MariaDB Resource is defined in [`convox.yml`](/configuration/convox-yml) and linked to one or more [Services](/reference/primitives/app/service).

```yaml
resources:
  database:
    type: mariadb
services:
  web:
    resources:
      - database
```

## Containerized Options

By default, Convox runs MariaDB as a container inside your Rack. This is fast to set up and ideal for development and staging environments.

```yaml
resources:
  database:
    type: mariadb
    options:
      version: "11.4"
      storage: 20
```

| Attribute   | Type   | Default  | Description                              |
| ----------- | ------ | -------- | ---------------------------------------- |
| **version** | string | `11.4`   | The MariaDB Docker image tag. The default applies when the Resource is created. Write it in quotes, see [Quote the Version](/reference/primitives/app/resource#quote-the-version) |
| **storage** | int    | `10`     | The amount of persistent storage (in GB) |
| **cpu**     | int    |          | CPU request and limit for the container, in millicores |
| **mem**     | int    |          | Memory request and limit for the container, in MiB |

> On Rack version `3.26.0` or later, a new Resource without `version` runs `11.4`. An existing Resource keeps the version it runs, which is `10.6.0` for a Resource created with the earlier default. See [Containerized Versions](/reference/primitives/app/resource#containerized-versions) to move to a newer version.

MariaDB starts on data written by an older major version and upgrades it in place. After that, the older version can no longer open the data, so export it with [`convox resources export`](/reference/cli/resources#resources-export) before raising `version`.

## AWS RDS Managed MariaDB Resources

Convox allows the creation of MariaDB resources via AWS RDS. This provides enhanced durability, automated backups, and managed service benefits. Use `rds-mariadb` as the resource type:

```yaml
resources:
  database:
    type: rds-mariadb
    options:
      class: db.m5.large
      storage: 100
      version: "10.11"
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
| **version**                   | string  | **Required**     | The version of the database engine (e.g., `10.11`, `10.6`). Write it in quotes: an unquoted `10.10` is read as `10.1`. Not accepted on a read replica, which runs the source's version |
| **storage**                   | int     | `20`             | The amount of storage (in GB) to allocate for the DB instance. A read replica defaults to the source's storage and cannot be smaller |
| **encrypted**                 | boolean | `false`          | Whether to enable storage encryption. Immutable after creation                                                |
| **deletionProtection**        | boolean | `false`          | Whether to enable deletion protection for the DB instance                                                    |
| **durable**                   | boolean | `false`          | Whether to create a Multi-AZ DB instance for high availability                                               |
| **backupRetentionPeriod**     | int     | `1`              | The number of days for which automated backups are retained. Set to `0` to disable automated backups         |
| **preferredBackupWindow**     | string  | AWS managed      | The daily time range for automated backups in UTC (format: `hh24:mi-hh24:mi`, at least 30 minutes)          |
| **preferredMaintenanceWindow**| string  | AWS managed      | The weekly time range for system maintenance in UTC (format: `ddd:hh24:mi-ddd:hh24:mi`)                     |
| **iops**                      | int     |                  | The amount of provisioned IOPS                                                                               |
| **port**                      | int     | `3306`           | The port on which the database accepts connections. Immutable after creation                                  |
| **masterUserPassword**        | string  | Convox generated | The password for the master user. Set as an environment variable to avoid hardcoding                         |
| **allowMajorVersionUpgrade**  | boolean | `true`           | Whether major version upgrades are allowed                                                                   |
| **autoMinorVersionUpgrade**   | boolean | `true`           | Whether minor version upgrades are applied automatically                                                     |
| **readSourceDB**              | string  |                  | Makes this Resource a read replica of `#convox.resources.<name>` (an RDS Resource in the same App, Rack version `3.26.1` or later) or of an RDS instance identifier or ARN. See [Read Replicas](/reference/primitives/app/resource#read-replicas) |
| **import**                    | string  |                  | The database identifier for importing an existing RDS instance. Requires `masterUserPassword`                |

## Command Line Interface

### Listing Resources
```bash
$ convox resources -a myapp
NAME      TYPE         URL
database  rds-mariadb  mysql://username:password@host.name:port/database
```

### Getting Information about a Resource
```bash
$ convox resources info database -a myapp
Name  database
Type  rds-mariadb
URL   mysql://username:password@host.name:port/database
```

### Getting the URL for a Resource
```bash
$ convox resources url database -a myapp
mysql://username:password@host.name:port/database
```

The URL of a `mariadb` or `rds-mariadb` Resource uses the `mysql://` scheme.

### Launching a Console
```bash
$ convox resources console database -a myapp
Welcome to the MariaDB monitor.  Commands end with ; or \g.
Your MariaDB connection id is 1
Server version: 10.11.6-MariaDB MariaDB Server
Type 'help;' or '\h' for help. Type '\c' to clear the current input statement.
```

The console is available for the containerized `mariadb` type. On an `rds-mariadb` Resource the command returns `console not available for resources of type: rds-mariadb`; use [`convox resources proxy`](/reference/cli/resources#resources-proxy) and a local client.

### Starting a Proxy to a Resource
```bash
$ convox resources proxy database -a myapp
Proxying localhost:3306 to host.name:port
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

The file must be plain SQL. See [resources import](/reference/cli/resources#resources-import) for large dumps and how to check the result of an import.

Importing into an `rds-mariadb` Resource requires Rack version `3.26.0` or later; earlier Racks return `import not available for resources of type: rds-mariadb`.

A file exported on a Rack before `3.26.0` starts with the line `mysqldump: [Warning] Using a password on the command line interface can be insecure.`, and importing it fails at that line. Delete the line before importing. Files exported on Rack version `3.26.0` or later import as they are.
