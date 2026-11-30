---
title: "ps"
description: "The convox ps command lists an app's processes, shows one process and its exit status with ps info, and stops a process with ps stop."
slug: ps
url: /reference/cli/ps
---
# ps

## ps

List app processes

### Usage
```bash
    convox ps
```
### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--release` | | Filter by release |
| `--service` | `-s` | Filter by service |
| `--watch` | | Rerun the command every given number of seconds |

### Examples
```bash
    $ convox ps
    ID            SERVICE  STATUS   RELEASE      STARTED     COMMAND
    62942430327e  web      running  RCRLBREFPBX  1 week ago
```

For an App that does not exist, `convox ps` prints `ERROR: app not found: <app>` and exits 1, with CLI `3.25.10` or later. An App with no Processes, or a `--service` or `--release` filter that matches nothing, prints only the header and exits 0. Without `-a`, the App name comes from `.convox/app` or the current directory name, so running `convox ps` in a directory not named after an App also exits 1. With `--watch`, each run prints the error and the command keeps running until interrupted.

While the app's budget breaker is tripped or an auto-shutdown is armed or has fired, `convox ps` appends a per-Service budget token to the `STATUS` cell, with CLI version 3.26.1 or later (`sudo convox update`):

```bash
    $ convox ps
    ID                    SERVICE  STATUS          RELEASE      STARTED         COMMAND
    web-5cc9548797-kn4r2  web      running at-cap  RCRLBREFPBX  11 minutes ago
```

| Value | Meaning |
|:------|:--------|
| `armed-Nm` | Auto-shutdown is armed; `N` minutes remain in the notify-before window. |
| `at-cap-keda` | Process belongs to a KEDA Service that auto-shutdown is scaling to zero. |
| `at-cap-auto` | Process belongs to a Service without KEDA that auto-shutdown is scaling to zero. |
| `at-cap` | Process belongs to an App whose breaker is tripped (cap action `block-new-deploys`); deploys are rejected and existing replicas continue to run. |

A Service at zero has no processes, so `convox ps` shows `at-cap-keda` and `at-cap-auto` only while the pods are still terminating. After the shutdown fires, use [`convox services`](/reference/cli/services) or [`convox scale`](/reference/cli/scale) to see the tokens. Without a token the `STATUS` cell is unchanged. See [Budget Caps](/management/budget-caps#what-you-see-when-a-cap-is-hit) for the full sub-state lifecycle and recovery flow.

A one-off process started with [`convox run --detach --retain`](/reference/cli/run#detached-runs) stays in this listing after its command exits, with a status of `complete` or `failed`, for the length of its retention window. Retention requires rack version 3.25.5 or later; without it, a finished one-off process leaves the listing a few seconds after its command exits.

## ps info

Get information about a process

### Usage
```bash
    convox ps info <pid>
```
### Examples
```bash
    $ convox ps info 62942430327e
    Id        62942430327e
    App       nodejs
    Command
    Instance  i-0cbaa6d2dd1d094c0
    Release   RCRLBREFPBX
    Service   web
    Started   1 week ago
    Status    running
```

A finished process adds an `Exit` row carrying the primary container's exit status:

```bash
    $ convox ps info web-s43xf
    Id        web-s43xf
    App       nodejs
    Command   bin/migrate
    Instance  i-0cbaa6d2dd1d094c0
    Release   RCRLBREFPBX
    Service   web
    Started   2 minutes ago
    Status    complete
    Exit      0
```

The `Exit` row is absent while the process is still running, absent when no container ever started (the process was stopped before its command ran, or it never scheduled), and absent on racks before 3.25.5.

A one-off process is removed a few seconds after it finishes, so pass `--retain` or `--wait` to [`convox run`](/reference/cli/run#detached-runs) to keep its record readable long enough to inspect.

## ps stop

Stop a process

### Usage
```bash
    convox ps stop <pid>
```
### Examples
```bash
    $ convox ps stop 62942430327e
    Stopping 62942430327e... OK
```

## See Also

- [exec](/reference/cli/exec) for running commands in existing processes
- [run](/reference/cli/run) for running commands in new processes
- [scale](/reference/cli/scale) for adjusting process counts and resources
- [Detached Runs](/reference/cli/run#detached-runs) for keeping a finished one-off process readable