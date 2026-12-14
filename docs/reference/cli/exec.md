---
title: "exec"
description: "The convox exec command runs a command inside a running process, such as a shell to inspect or debug a container, with piped input and error output."
slug: exec
url: /reference/cli/exec
---
# exec

## exec

Execute a command in a running process

### Usage
```bash
    convox exec <pid> <command>
```
### Examples
```bash
    $ convox exec 7b6bccfd9fdf bash
    bash-3.2$
```

From Rack version 3.26.2, `convox exec` is not available on build processes, the `build` entries that `convox ps` lists while a Build runs. The Rack returns `ERROR: exec and file copy are not available on build processes`. On an App with its own Service named `build`, `convox exec build <command>` reaches that Service's Processes.

## Piped Input

`convox exec` forwards piped standard input to the command and signals end of input when the pipe closes, so a command that reads until end of input finishes on its own:

```bash
    $ printf 'hello\n' | convox exec 7b6bccfd9fdf cat
    hello
```

Redirect a file the same way:

```bash
    $ convox exec 7b6bccfd9fdf "psql -1 -f -" < schema.sql
```

Pipes and redirections written to the right of `convox exec` are handled by your local shell. To use shell syntax inside the container, wrap the command in `sh -c`:

```bash
    $ convox exec 7b6bccfd9fdf "sh -c 'cat /etc/hosts | wc -l'"
```

Interactive sessions are unchanged.

### Error output

Output the command writes to standard error comes back with its standard output:

```bash
    $ convox exec 7b6bccfd9fdf "sh -c 'echo working; echo failed >&2'"
    working
    failed
```

Both streams arrive over one connection, so lines from the two can interleave. Do not depend on their order.

### Racks reached through the Console

On a Rack reached through the Console, or on a Convox Cloud machine, a command that reads standard input with nothing piped in receives end of input and finishes, as it does on a Rack reached directly. This requires CLI version `3.25.9` or later and, on a V3 Rack, Rack version `3.25.5` or later. With CLI versions `3.25.5` to `3.25.8` the command keeps waiting for input.

## Losing the Connection

If your connection to the Rack ends while a command is running, by closing the terminal or losing the network, the command keeps running inside the container. Its output has nowhere to go and no exit status is reported.

Nothing stops it on a timer. It runs until it finishes on its own, or until the process you exec'd into is replaced by a deploy, a scale, or a node roll.

Re-running the command may run it a second time while the first is still going. For anything that is not safe to run twice, check the container's state first.

A command that reads standard input may see the end of its input early and act on the part it received.

For work that must survive a lost connection and stay observable, use [`convox run --detach`](/reference/cli/run#detached-runs) instead:

```bash
    $ convox run web bin/migrate --detach --wait -a my-app
```

A detached process keeps running after the connection ends and can be stopped with [`convox ps stop`](/reference/cli/ps). With `--wait`, the CLI holds the command open until the process finishes, prints its output (CLI version `3.25.11` or later), and exits with its status. Without `--wait`, pass `--retain` and read the status later with [`convox ps info`](/reference/cli/ps).

Interrupting an interactive session is not this case. The CLI puts the terminal in raw mode, so Ctrl-C reaches the command inside the container instead of killing the CLI.

## Exit Status

`convox exec` exits with the command's exit code. When the command's output stream ends without one, the CLI prints an error and exits `1`:

```text
ERROR: the rack did not report an exit status for this command, so it may not have finished.
       Check the output above for a reason. The command may still be running in the target process, so retrying could run it twice.
       A command that must gate a deploy should write its own success marker to the output for the caller to check
```

CLI versions before 3.25.5 exited `0` here, so a CI step gated on `convox exec` passed while the command's outcome was unknown.

With CLI 3.26.2 or later, when the Rack refuses the request and its `ERROR:` line is the only output, the CLI prints that line alone and exits `1`:

```text
ERROR: exec and file copy are not available on build processes
```

A stream lost in transit is caught by the CLI on its own and needs no Rack upgrade. An error the Rack raises before the command starts needs Rack 3.25.5 or later; earlier Racks send `0` as the exit status even when the command never ran.

## Version Requirements

- Basic `convox exec` functionality: All versions
- End of input signaled to a command reading piped input: Requires rack version >= 3.25.5. The change is on the rack, so it applies to any CLI version
- End of input signaled to a command with nothing piped in, on a Rack reached through the Console or a Cloud machine: Requires CLI version >= 3.25.9 and, on a V3 Rack, rack version >= 3.25.5
- Error output returned from a command run without a terminal: Requires rack version >= 3.25.5. The change is on the rack, so it applies to any CLI version
- Failing on a missing exit status: The CLI catches a stream lost in transit on its own; an error the rack raises before the command starts requires rack version >= 3.25.5
- A Rack refusal printed alone: Requires CLI version >= 3.26.2, against any rack version
- Build processes refused: Requires rack version >= 3.26.2

## See Also

- [One-off Commands](/management/run) for running commands in containers
- [run](/reference/cli/run) for running a command in a new process
- [ps](/reference/cli/ps) for listing the processes you can exec into
