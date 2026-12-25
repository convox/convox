---
title: "apps"
description: "The convox apps command lists, creates, and deletes apps and manages app-specific operations such as locks, parameters, and import or export."
slug: apps
url: /reference/cli/apps
---
# apps

## apps

List apps

### Usage
```bash
    convox apps
```
### Examples
```bash
    $ convox apps
    APP          STATUS   RELEASE
    myapp        running  RABCDEFGHI
    myapp2       running  RIHGFEDCBA
```
## apps cancel

Cancel an app update

### Usage
```bash
    convox apps cancel [app]
```
### Examples
```bash
    $ convox apps cancel
    Cancelling deployment of myapp...
    Rewriting last active release...
    OK
```

`convox apps cancel` cancels a deploy that is in progress and rolls the App back to the Release it was running before. On AWS that includes a deploy still waiting for a new RDS or ElastiCache resource to become available, on Rack version `3.25.10` or later; an earlier Rack returns `not currently updating` during that wait. It returns `app is not updating` when no deploy is running, including while a failed deploy is already rolling back. It does not affect Builds. To cancel a Build the Rack is still running, use [`convox builds cancel`](/reference/cli/builds#builds-cancel).

After the cancel, the CLI creates a new Release with the same build, environment and description as the Release the App rolls back to, without promoting it, so the next `convox env set` or other new Release builds on the code the App runs. This requires CLI 3.26.2 or later, on any Rack version. Earlier CLIs copy the App's most recent Release, which is the cancelled one; after a cancel with an earlier CLI, check `convox releases` and promote the Release you want. A cancel from the Console also leaves a copy of the running Release as the latest Release.

| Case on a V3 Rack | Result |
| ----------------- | ------ |
| Cancel during a promote | `OK` after about 10 seconds, once the rollback starts |
| Cancel of a promote of the Release that is already active, such as the one `convox apps params set` runs | `OK` once the rollback finishes, typically 30 to 60 seconds |
| Cancel of the App's first deploy | `OK`, and no Release is created, because the App has no earlier Release |
| Rollback not seen within 5 minutes | `ERROR: <app> is still rolling back after 5m, the last active release was not rewritten`, exit 1. The cancel itself has gone through |

A cancel does not remove an RDS or ElastiCache resource the cancelled deploy added. The instance keeps provisioning and is billed, `convox resources` does not list it, and the next promote whose `convox.yml` omits it deletes it, including the re-promote that `convox apps params set`, `convox apps lock` and `convox apps unlock` run. A resource the cancelled deploy removed from `convox.yml` is still deleted.

## apps create

Create an app

### Usage
```bash
    convox apps create [app]
```
### Examples
```bash
    $ convox apps create myapp
    Creating myapp... OK
```
## apps delete

Delete an app

### Usage
```bash
    convox apps delete <app>
```
### Examples
```bash
    $ convox apps delete myapp
    Deleting myapp... OK
```

On an AWS Rack at version 3.26.1 or later, an App with RDS or ElastiCache Resources stays `deleting` until those instances, and the security and subnet groups Convox created for them, are deleted. This typically takes 15 to 30 minutes. The command waits up to 35 minutes and then prints `ERROR: timeout`; the delete continues, and the App disappears from `convox apps` when it finishes. Running the command again is safe and waits again. The App's name can be used for a new App only after the delete finishes. See [Advisory](/reference/primitives/app/resource#advisory) for which groups are kept.

## apps export

Export an app

### Usage
```bash
    convox apps export [app]
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Export to file |

### Examples
```bash
    $ convox apps export --file myapp.tgz
    Exporting app myapp... OK
    Exporting env... OK
    Exporting build BABCDEFGHI... OK
    Exporting resource database... OK
    Packaging export... OK
```

With CLI 3.26.1 or later:

- If a Resource's data cannot be exported, the command stops with the dump tool's error and exits 1 before packaging. With `--file`, the file is left empty, and an archive that was already at that path is overwritten.
- Resource data is exported from V3 Racks and Cloud machines only. For a V2 App with Resources, the command prints `WARNING: resource data is not exported from V2 racks` and writes the archive with the App, its environment and its Build. Earlier CLIs fail on a V2 App that has Resources.

With Rack version 3.26.2 or later, or with CLI 3.26.2 or later, if the App's Build cannot be exported, the command stops with the export error and exits 1 before packaging, and with `--file` the file is left empty. See [builds export](/reference/cli/builds#builds-export) for the error each combination prints.

The Build step follows the rules of `convox builds export`. From Rack version 3.26.3 it stays connected through the Console until the images are copied. See [Long Exports and Imports](/reference/cli/builds#long-exports-and-imports).

## apps import

Import an app

### Usage
```bash
    convox apps import [app]
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Import from file |

### Examples
```bash
    $ convox apps import myapp2 --file myapp.tgz
    Creating app myapp2... OK
    Importing build... OK, RIHGFEDCBA
    Importing env... OK, RJIHGFEDCB
    Promoting RJIHGFEDCB... OK
    Importing resource database... OK
```

The import runs its steps in the order shown and stops at the first one that fails. Later Resources and the App's parameters are then not applied.

| Step | Behavior |
| ---- | -------- |
| Build | Follows the rules of [`convox builds import`](/reference/cli/builds#builds-import). From Rack version 3.26.3 it stays connected through the Console while the images are copied, and an interrupted import creates no Build and no Release |
| Promote | Has no `--force`. From Rack version 3.26.3, an App whose `convox.yml` has two Resources with names that differ only in digits stops here, after the Build and the environment are imported. Run `convox releases promote <release> --force`, then load each Resource with `convox resources import`. See [Resource Names](/reference/primitives/app/resource#resource-names) |
| Resources | Each one follows the rules of [`convox resources import`](/reference/cli/resources#resources-import). A Resource that takes longer than 55 seconds to load through the Console stops the command with `rack api did not respond in time and the request may still be running on the rack, check its result before running it again`, while that Resource's import finishes on the Rack. Load a large Resource on its own with `convox resources import` to avoid that |
## apps info

Get information about an app

### Usage
```bash
    convox apps info [app]
```
### Examples
```bash
    $ convox apps info
    Name        myapp
    Status      running
    Generation  3
    Locked      false
    Release     RABCDEFGHI
    Router      0a1b2c3d4e5f.convox.cloud
```
## apps lock

Enable termination protection

### Usage
```bash
    convox apps lock [app]
```
### Examples
```bash
    $ convox apps lock
    Locking myapp... OK
```
## apps params

Display app parameters

### Usage
```bash
    convox apps params [app]
```
### Examples
```bash
    $ convox apps params -a myapp
    BuildCpu     1000
    BuildMem     4096
```

Only parameters that are set are listed. A parameter you have not set does not appear.

## apps params set

Set app parameters

### Usage
```bash
    convox apps params set <Key=Value> [Key=Value]...
```
### Examples
```bash
    $ convox apps params set BuildCpu=1000 BuildMem=4096 -a myapp
    Updating parameters...
    ...
    OK
```

The App is selected with `-a`. Setting a parameter re-promotes the App's current Release, so the command streams that rollout and prints `OK` once the App is running again.

To give each Service only the environment variables its own or the top-level `environment:` list declares, set [`EnvironmentScope`](/configuration/app-parameters/aws/EnvironmentScope) to `service` (Rack version 3.26.2 or later):

```bash
    $ convox apps params set EnvironmentScope=service -a myapp
    Updating parameters...
    ...
    OK
```

## apps unlock

Disable termination protection

### Usage
```bash
    convox apps unlock [app]
```
### Examples
```bash
    $ convox apps unlock
    Unlocking myapp... OK
```

## See Also

- [App](/reference/primitives/app) for app primitives
- [App Parameters](/configuration/app-parameters) for available app parameters
- [Deploy](/reference/cli/deploy) for deploying apps