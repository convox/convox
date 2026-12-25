---
title: "Application Commands"
description: "The convox cloud apps commands list, create, delete, export, import, and inspect applications on a machine, plus view and set app parameters."
slug: apps
url: /cloud/cli-reference/apps
---

# Application Commands

### apps

List applications on a machine.

```bash
$ convox cloud apps -i <machine>
APP       STATUS   RELEASE
web-app   running  RABCDEFGHI
api       running  RBCDEFGHIJ
```

### apps cancel

Cancel an in-progress app update.

```bash
$ convox cloud apps cancel [app] -i <machine>
```

**Example:**
```bash
$ convox cloud apps cancel -a myapp -i production
Cancelling deployment of myapp...
Rewriting last active release...
OK
```

After the cancel, the CLI creates a new Release that copies the Release the App rolls back to, without promoting it, so the next `convox cloud env set` builds on the code the App runs. This requires CLI 3.26.2 or later. See [apps cancel](/reference/cli/apps#apps-cancel) for the full reference.

### apps create

Create a new application on a machine.

```bash
$ convox cloud apps create [name] -i <machine>
```

**Options:**
- `--generation`: App generation (defaults to 3)
- `--timeout`: Creation timeout

**Example:**
```bash
$ convox cloud apps create myapp -i production
Creating myapp... OK
```

### apps delete

Delete an application from a machine.

```bash
$ convox cloud apps delete <app> -i <machine>
```

**Example:**
```bash
$ convox cloud apps delete oldapp -i production
Deleting oldapp... OK
```

The command deletes the application at once, with no confirmation prompt.

### apps export

Export an application configuration and data.

```bash
$ convox cloud apps export [app] -i <machine>
```

**Options:**
- `--file`: Output file path

**Example:**
```bash
$ convox cloud apps export -a myapp -i production --file myapp-backup.tgz
Exporting app myapp... OK
```

With CLI 3.26.1 or later, if a Resource's data cannot be exported, the command stops with the dump tool's error and exits 1 before packaging. With `--file`, the file is left empty, and an archive that was already at that path is overwritten.

If the App's Build cannot be exported, the command stops with the export error and exits 1 before packaging, and with `--file` the file is left empty. See [builds export](/reference/cli/builds#builds-export).

### apps import

Import an application from an export file.

```bash
$ convox cloud apps import [app] -i <machine>
```

**Options:**
- `--file`: Input file path

**Example:**
```bash
$ convox cloud apps import -a myapp -i staging --file myapp-backup.tgz
Creating app myapp... OK
Importing build... OK, RIHGFEDCBA
Importing env... OK, RJIHGFEDCB
Promoting RJIHGFEDCB... OK
```

The import also loads the data of each database Resource in the archive. Do not run `convox cloud resources import` for the same database afterwards: that loads the data a second time.

### apps info

Get detailed information about an application.

```bash
$ convox cloud apps info [app] -i <machine>
```

**Example:**
```bash
$ convox cloud apps info -a myapp -i production
Name        myapp
Status      running
Generation  3
Locked      false
Release     RABCDEFGHI
```

### apps params

View application parameters.

```bash
$ convox cloud apps params [app] -i <machine>
```

Requires CLI 3.25.12 or later.

### apps params set

Set application parameters.

```bash
$ convox cloud apps params set <Key=Value> [Key=Value]... -a <app> -i <machine>
```

**Example:**
```bash
$ convox cloud apps params set BuildMem=2048 -a myapp -i production
Updating parameters... OK
```

Requires CLI 3.25.12 or later.
