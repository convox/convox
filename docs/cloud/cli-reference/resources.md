---
title: "Resource Management (Cloud Databases)"
description: "The convox cloud resources commands list, inspect, open a console, export, and import data for managed Cloud Databases defined in convox.yml."
slug: resources
url: /cloud/cli-reference/resources
---

# Resource Management (Cloud Databases)

Cloud Databases are defined in your `convox.yml` using a managed resource type. The CLI provides commands to interact with these managed databases.

### resources

List resources for an application.

```bash
$ convox cloud resources -a <app> -i <machine>
```

**Options:**
- `--watch`: Watch for updates

**Example:**
```bash
$ convox cloud resources -a myapp -i production
NAME      TYPE      URL
database  postgres  postgres://user:pass@host:5432/db
```

### resources console

Open a console for a resource.

```bash
$ convox cloud resources console <resource> -a <app> -i <machine>
```

**Example:**
```bash
$ convox cloud resources console database -a myapp -i production
psql (17.5)
Type "help" for help.
db=#
```

### resources export

Export data from a resource.

```bash
$ convox cloud resources export <resource> -a <app> -i <machine>
```

**Options:**
- `--file`: Output file path

**Example:**
```bash
$ convox cloud resources export database -a myapp -i production --file backup.sql
Exporting resource data... OK
```

With CLI 3.26.1 or later, when the database dump fails the command prints the dump tool's error, exits 1, and removes the `--file` output. Earlier CLIs print `OK` and exit 0 with the error text in the output. `--file` empties an existing file before the export starts, so write each backup to a new file name when the previous one must survive a failure.

### resources import

Import data to a resource.

```bash
$ convox cloud resources import <resource> -a <app> -i <machine>
```

**Options:**
- `--file`: Input file path

**Example:**
```bash
$ convox cloud resources import database -a myapp -i staging --file backup.sql
Importing resource data... OK
```

### resources info

Get information about a resource.

```bash
$ convox cloud resources info <resource> -a <app> -i <machine>
```

### resources url

Get the connection URL for a resource.

```bash
$ convox cloud resources url <resource> -a <app> -i <machine>
```

**Example:**
```bash
$ convox cloud resources url database -a myapp -i production
postgres://user:pass@host:5432/db
```
