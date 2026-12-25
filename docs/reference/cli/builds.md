---
title: "builds"
description: "The convox builds command lists builds and manages build operations such as info, logs, cancelling a running build, and importing or exporting builds."
slug: builds
url: /reference/cli/builds
---
# builds

## builds

List builds

### Usage
```bash
    convox builds
```
### Examples
```bash
    $ convox builds
    ID           STATUS    RELEASE      STARTED       ELAPSED  DESCRIPTION
    BABCDEFGHIJ  complete  RABCDEFGHIJ  1 week ago    17s
    BBCDEFGHIJK  complete  RBCDEFGHIJK  1 week ago    9s       My latest build
    BCDEFGHIJKL  failed                 1 week ago    3s       My latest build
```
## builds cancel

Cancel a running build

> `convox builds cancel` requires rack version 3.25.7 or later. An earlier rack returns `convox builds cancel requires rack version 3.25.7 or later`. The subcommand ships in the `convox` CLI at `3.25.7`; run `sudo convox update` to get it.

### Usage
```bash
    convox builds cancel <build>
```
### Examples
```bash
    $ convox builds cancel BABCDEFGHIJ
    Cancelling build BABCDEFGHIJ... OK
```

Cancelling deletes the Build's pod and sets the Build to `failed`. There is no separate cancelled status. `convox builds info` carries the reason:

```bash
    $ convox builds info BABCDEFGHIJ
    Id           BABCDEFGHIJ
    Status       failed
    Reason       cancelled by user@example.com
    Release
    Started      3 minutes ago
    Elapsed      3m12s
```

The actor is the Console user's email on a Rack reached through Console, and `rack-password` on a direct connection authenticated with the Rack password.

A Build whose pod cannot be scheduled stays `running` until it is cancelled; nothing on the Rack moves it out of that state.

Only a Build the Rack is running in a build pod can be cancelled. A Build that has finished, one already cancelled, and one whose image comes from outside the Rack (`convox build --external`, `convox builds import-image`) are all refused:

```bash
    $ convox builds cancel BABCDEFGHIJ
    Cancelling build BABCDEFGHIJ... ERROR: build BABCDEFGHIJ is not running
```

Cancelling does not change the configuration that left the Build unschedulable. When [`BuildLabels`](/configuration/app-parameters/aws/BuildLabels) or [`BuildArch`](/configuration/app-parameters/aws/BuildArch) selects nodes the Rack does not have, the next Build stays pending the same way until the parameter changes.

[`convox apps cancel`](/reference/cli/apps#apps-cancel) is a different command: it cancels an App deploy in progress and does not affect Builds.

## builds export

Export a build

### Usage
```bash
    convox builds export <build>
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Export to file |

### Examples
```bash
    $ convox builds export BABCDEFGHIJ --file build.tgz
    Exporting build... OK
```

When an image of the Build cannot be exported, the command exits 1. A failure within the first 15 seconds of the image copy prints the error:

```bash
    $ convox builds export BABCDEFGHIJ --file build.tgz
    Exporting build... ERROR: failed to export image for service worker - exit status 1
    <image copy output>
```

| Rack | CLI | Export of a Build whose image cannot be exported |
| ---- | --- | ------------------------------------------------ |
| 3.26.3 or later | any | A failure within the first 15 seconds of the image copy: `ERROR: failed to export image for service <service> - <error>` and the image copy output, exit 1. A later failure: `ERROR: unexpected EOF`, exit 1 |
| 3.26.2 | any | `ERROR: failed to export image for service <service> - <error>` and the image copy output, exit 1 |
| earlier | 3.26.2 or later | `ERROR: invalid build export: <error>`, exit 1 |
| earlier | earlier | `OK`, exit 0, with an incomplete archive. Update the CLI with `sudo convox update` |

With CLI 3.26.2 or later, the file named by `--file` is removed when the export fails. `--file` empties an existing file before the export starts, so a failed export never leaves an earlier archive at that path.

`ERROR: unexpected EOF` is not a network problem here: the Rack closed the connection because an image copy failed. The reason is in [`convox rack logs`](/reference/cli/rack#rack-logs), on the line with `at=BuildExport` and `error="..."`.

### Long Exports and Imports

`convox builds export` and `convox builds import` copy every image of the Build, which can take minutes. The table applies to both commands, with any CLI version:

| Situation | Rack 3.26.3 or later | Earlier Racks |
| --------- | -------------------- | ------------- |
| Through the Console, copying the images takes longer than 55 seconds | The command stays connected until the copy is done | An export prints `could not reach rack api, please retry`. An import prints `rack api did not respond in time and the request may still be running on the rack, check its result before running it again` |
| Ctrl-C, or the connection drops, while the images are copied | The export or import stops on the Rack. An import creates no Build and no Release | An import finishes on the Rack and creates a Build and a Release |

A self-hosted Console needs a version from 2026-11-09 or later for an export that takes longer than 55 seconds.

## builds import

Import a build

### Usage
```bash
    convox builds import
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--file` | `-f` | Import from file. Without it, the command reads the archive from standard input |
| `--id` | | Put the new Release ID alone on standard output and all other output on standard error |

### Examples
```bash
    $ convox builds import --file output.tgz
    Importing build... OK, RFGHIJKLMNOP
```

An import copies each image of the archive into the App's repository, then creates the Build and a Release.

| Case | Behavior from Rack version 3.26.3 |
| ---- | --------------------------------- |
| The image copy fails within its first 15 seconds | `ERROR: failed to push image - <error>` and the image copy output, exit 1. The 15 seconds start when the Rack has read the whole upload |
| The image copy fails later | `ERROR: unexpected EOF`, exit 1. The reason is in `convox rack logs`, on the line with `at=BuildImport` and `error="..."` |
| Ctrl-C, or the connection drops, while the images are copied | The import stops on the Rack and creates no Build and no Release. On earlier Racks the import finishes and creates both |

See [Long Exports and Imports](#long-exports-and-imports) for imports through the Console that take longer than 55 seconds. [`convox resources import`](/reference/cli/resources#resources-import) behaves differently: it keeps running on the Rack after the CLI is interrupted.
## builds info

Get information about a build

### Usage
```bash
    convox builds info <build>
```
### Examples
```bash
    $ convox builds info BABCDEFGHIJ
    Id           BABCDEFGHIJ
    Status       complete
    Release      RABCDEFGHIJ
    Description  My latest build
    Started      1 week ago
    Elapsed      17s
```

A failed Build can carry a `Reason` row. `convox build` and `convox deploy` print the same reason as `ERROR: build failed: <reason>`. From Rack version 3.26.3, a Build whose pod is lost before the Build reports a result is marked `failed` with one of these reasons:

| Reason | Meaning |
| ------ | ------- |
| `build pod was deleted before the build reported a result` | The pod went away before the Build finished |
| `build pod was deleted before the build reported a result: Taint manager: deleting due to NoExecute taint` | The build node stopped responding, usually because the Build used up the node's memory. Raise [BuildMem](/configuration/app-parameters/aws/BuildMem), or on AWS use a larger [build_node_type](/configuration/rack-parameters/aws/build_node_type) |
| `build pod was deleted before the build reported a result: OOMKilled, exit code 137` | The build container was killed for running out of memory |
| `build pod was deleted before the build reported a result: <message>` | Any other text after the colon is the message Kubernetes recorded when it removed the pod, such as `The node was low on resource: memory` |

A Build stopped with [`convox builds cancel`](#builds-cancel) has the reason `cancelled by <user>`, from Rack version 3.25.7.

A Build on a node that stops responding is marked several minutes later: Kubernetes waits about 5 minutes before it removes the pod of an unreachable node. On earlier Rack versions such a Build stays `running` until it is cancelled. From 3.26.3 that still happens to a Build whose pod cannot be scheduled, and to one whose pod is lost while no Rack API pod is running.
## builds logs

Get logs for a build

### Usage
```bash
    convox builds logs <build>
```
### Examples
```bash
    $ convox builds logs BABCDEFGHIJ
    #1 [internal] load build definition from Dockerfile
    #1 transferring dockerfile: 133B done
    #1 DONE 0.2s

    #2 [internal] load metadata for docker.io/library/alpine:3.20
    #2 DONE 0.5s
    ...
    #9 [3/3] COPY . /app
    #9 DONE 0.2s

    #10 exporting to image
    #10 exporting layers 0.5s done
    ...
```

For a running Build, the command streams the Build's output until the Build finishes. A Build that did not finish has no stored logs, because the build pod uploads them when it finishes.

| Build without stored logs | `convox builds logs` returns |
| ------------------------- | ---------------------------- |
| Failed or cancelled, with a reason, on Rack version 3.26.3 or later | `build failed: <reason>`, such as `build failed: cancelled by user@example.com` |
| Failed or cancelled, with no reason recorded or on any Rack before 3.26.3 | `unable to read logs for build: <build>` |
| Still `running`, and its pod is gone | Nothing. The command returns without output. Clear the Build with [`convox builds cancel`](#builds-cancel) |

The live output of `convox build`, `convox deploy` and `convox builds logs` can also carry these lines from the Rack:

| Line | Meaning |
| ---- | ------- |
| `waiting for build pod to be scheduled...` | Printed every 15 seconds while the build pod is not running yet |
| `log stream interrupted, retrying...` | The stream reconnects by itself and the Build is not affected. From Rack version 3.26.3 the output continues with the next line. Earlier Racks print `build log stream interrupted, retrying...` and the output stops there |
| `pod <name> no longer exists` | The pod was deleted while its output was being followed |

With CLI 3.25.12 or later, a read that ends before the end of the Build's output prints what it received, then `ERROR: log stream ended before the end of output`, and exits 1. This applies to every read, including a running Build streamed until it finishes. A complete read exits 0, so scripts can tell a complete read from a cut one.

## See Also

- [Build](/reference/primitives/app/build) for build concepts and build arguments
- [Deploy](/reference/cli/deploy) for building and promoting in one step