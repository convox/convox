---
title: "Process Management"
description: "The convox cloud process commands exec into, list, inspect and stop running processes, and run one-off commands in a new process, detached or waited on."
slug: processes
url: /cloud/cli-reference/processes
---

# Process Management

### exec

Execute a command in a running process.

```bash
$ convox cloud exec <pid> <command> -a <app> -i <machine>
```

**Example:**
```bash
$ convox cloud exec web-abc123 bash -a myapp -i production
/app #
```

Piped standard input is forwarded to the command, and the end of the pipe signals end of input:

```bash
$ printf 'hello\n' | convox cloud exec web-abc123 cat -a myapp -i production
hello
```

Output the command writes to standard error comes back with its standard output over the same connection, so lines from the two can interleave.

Piped input and error output require machine version 3.25.5 or later. A Cloud machine is reached through the Console, and a command that reads standard input with nothing piped in receives end of input and finishes with CLI version 3.25.9 or later. With CLI versions 3.25.5 to 3.25.8 it keeps waiting for input.

`convox cloud exec` exits with the command's exit code. When the output ends without one, the CLI prints an error saying the command may not have finished, and exits 1. With CLI 3.26.2 or later, when the machine refuses the request and its `ERROR:` line is the only output, the CLI prints that line alone and exits 1. See [exec](/reference/cli/exec#exit-status).

### ps

List running processes.

```bash
$ convox cloud ps -a <app> -i <machine>
```

**Options:**
- `--release`: Specific release
- `--service`: Filter by service
- `--watch`: Rerun the command every given number of seconds

**Example:**
```bash
$ convox cloud ps -a myapp -i production
ID            SERVICE  STATUS   RELEASE      STARTED     COMMAND
web-abc123    web      running  RABCDEFGHI   1 hour ago  npm start
worker-def456 worker   running  RABCDEFGHI   1 hour ago  npm run worker
```

### ps info

Get information about a specific process.

```bash
$ convox cloud ps info <pid> -a <app> -i <machine>
```

A finished process adds an `Exit` row carrying its exit status. The row is absent while the process is still running, absent when no container ever started, and absent on machines before 3.25.5.

### ps stop

Stop a running process.

```bash
$ convox cloud ps stop <pid> -a <app> -i <machine>
```

**Example:**
```bash
$ convox cloud ps stop web-abc123 -a myapp -i production
Stopping web-abc123... OK
```

### run

Run a one-off command in a new process.

```bash
$ convox cloud run <service> <command> -a <app> -i <machine>
```

**Options:**
- `--cpu`: CPU request in millicores. Without `--cpu-limit`, also the CPU limit
- `--cpu-limit`: CPU limit in millicores. Without `--cpu`, also the CPU request
- `--memory`: Memory request in MB. Without `--memory-limit`, also the memory limit
- `--memory-limit`: Memory limit in MB. Without `--memory`, also the memory request
- `--detach`: Run in background
- `--entrypoint`: Set to `false` to run the command without the image's entrypoint (default `true`)
- `--id`: With `--detach`, put the process id alone on stdout and all other output on stderr
- `--release`: Specific release
- `--retain`: With `--detach`, seconds to keep the finished process readable by `ps info`
- `--timeout`: Seconds before an attached run is abandoned, or before `--wait` gives up (default `3600`)
- `--wait`: With `--detach`, wait for the process to finish, print its output, and exit with its status

An attached run streams the command's own output and exits with its status.

The Process gets its Service's CPU and memory from the `convox.yml` of the Release it runs, so neither `--cpu` nor `--memory` is needed. The flags replace those values for CPU and memory separately:

| Flags given for the resource | Request | Limit |
|------------------------------|---------|-------|
| none | `scale.cpu` / `scale.memory` | `scale.limit.cpu` / `scale.limit.memory` |
| `--cpu` / `--memory` | flag | flag |
| `--cpu-limit` / `--memory-limit` | same as the limit | flag |
| both | flag | flag |

When the Service sets no `scale.limit`, the limit equals the request. A Service that sets no `scale` values gets 250 millicores of CPU and 512 MB of memory, the same as the Service's own Processes. With `--release`, the Process takes that Release's values. The same sizing applies to `convox cloud test`, with any CLI version.

A run Process counts against the machine's capacity at that size for as long as it exists. On a machine close to its capacity, pass smaller `--cpu` and `--memory` values; a machine with no capacity left refuses the run.

**Example:**
```bash
$ convox cloud run web "rake db:migrate" -a myapp -i production

$ convox cloud run web bash -a myapp -i production
/app #
```

`--wait` prints the command's output while it waits, reads the process record every 5 seconds until it reports `complete` or `failed`, then exits with the process's own exit code, so a pipeline step fails when the command does:

```bash
$ convox cloud run web "bin/migrate" --detach --wait -a myapp -i production
Running detached process... OK, web-s43xf
Migrating users... done
```

`--retain` keeps the finished process readable by `convox cloud ps info` after its command exits. The machine caps retention at 600 seconds, and `--wait` raises it to 60 seconds when the run asks for less. Retention is best effort, so a process the pipeline can no longer find is an unknown outcome and the step must treat it as a failure.

```bash
$ pid=$(convox cloud run web "bin/backfill" --detach --id --retain 600 -a myapp -i production)
$ convox cloud ps info "$pid" -a myapp -i production
```

`--wait` and `--retain` require machine version 3.25.5 or later. The output under `--wait` requires CLI version 3.25.11 or later. `--id` is handled by the CLI and works against any version. See [run](/reference/cli/run#detached-runs) for the full detached-run reference.
