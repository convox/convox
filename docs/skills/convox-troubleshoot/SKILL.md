---
name: convox-troubleshoot
description: Find out why a Convox Build or deploy failed or why an App is unhealthy, using the convox CLI, and recover by cancelling a rollout or rolling back. Use when convox deploy or convox build fails, a rollout is rolled back, Processes crash or stay unhealthy, or the user asks to roll back an App.
---

# Troubleshoot a Build, a deploy or an App

In the commands below, `<org>/<rack>` is the full Rack name and `<app>` is the App name. For an App on a Convox Cloud Machine, use the `convox-cloud` skill: `convox deploy-debug` does not exist there.

## Rules for every command

| Rule | Why |
|---|---|
| Put flags after the command, and read the output | A flag before the command (`convox -r <org>/<rack> ps`) or an unknown command prints the command list and exits 0 |
| Pass `-a <app>` and `-r` with the full `<org>/<rack>` name | Rack names match by substring, and without `-a` the CLI uses the name of the current directory |
| `RACK_URL` is unset, `CONVOX_HOST` and `CONVOX_PASSWORD` are set | `RACK_URL` overrides `-r`. `CONVOX_PASSWORD` holds a deploy key from the user. When it is unset the CLI uses the user's saved login without saying so. Check with `test -n "$CONVOX_HOST" && test -n "$CONVOX_PASSWORD" && test -z "$RACK_URL" && echo ready`, and never print the key |
| Do not read secrets | `convox env`, `convox env get`, `convox releases info`, `convox resources`, `convox resources info`, `convox resources url` and `convox rack params` print secret values. The `COMMAND` column of `convox ps` can hold one too. Do not repeat any of it in the conversation |
| Do not use `--watch`, and pass `--no-follow` to `convox logs` | `--watch` repeats a command until it is killed. `convox logs` streams until it is interrupted |
| Section 3 needs the user's go-ahead | Section 1 only reads. A fix in section 2 that builds or deploys needs the user's request |

`ERROR: operation not permitted for deploy keys` means the deploy key has no role. Such a key reads `apps info`, `builds`, `builds info`, `builds logs`, `ps info` and `logs` without `--service`. For the other commands, tell the user that the key needs a role. Do not switch to another credential.

## 1. Read the state

```bash
$ convox apps info -a <app> -r <org>/<rack>
Name        myapp
Status      running
Generation  3
Locked      false
Release     RBCDEFGHIJK
```

| `Status` | Meaning |
|---|---|
| `running` | No rollout is in progress. It does not say that the last deploy worked: after a failed rollout the App is `running` on the previous Release. Compare `Release` with the id that was deployed |
| `updating` | A rollout is in progress |
| `rollback` | A rollout failed or was cancelled, and the previous Release is being restored |
| `deleting`, `unknown` | The App is being deleted, or the Rack cannot tell |

```bash
$ convox releases --limit 10 -a <app> -r <org>/<rack>
ID           STATUS  BUILD        CREATED         DESCRIPTION
RCDEFGHIJKL          BBCDEFGHIJK  10 minutes ago
RBCDEFGHIJK  active  BABCDEFGHIJ  2 days ago
```

`active` marks the Release that runs. A newer Release without `active` was never promoted, or its rollout failed.

```bash
$ convox builds --limit 10 -a <app> -r <org>/<rack>
ID           STATUS    RELEASE      STARTED         ELAPSED  DESCRIPTION
BBCDEFGHIJK  complete  RCDEFGHIJKL  12 minutes ago  1m30s
$ convox builds info <build> -a <app> -r <org>/<rack>
$ convox builds logs <build> -a <app> -r <org>/<rack>
```

Build statuses are `created`, `running`, `complete` and `failed`. `builds info` has a `Reason` row when the Rack recorded why the Build failed. `builds logs` prints the whole log, and for a Build that still runs it follows the log until the Build ends.

```bash
$ convox ps -a <app> -r <org>/<rack>
ID                    SERVICE  STATUS    RELEASE      STARTED        COMMAND
web-749dd486d8-8v4ss  web      starting  RCDEFGHIJKL  3 minutes ago  bin/web
```

| Process `STATUS` | Meaning |
|---|---|
| `pending` | Not placed on a node yet, or the image is not pulled yet |
| `starting`, `unhealthy` | Started and not ready. A Process that stays this way is usually failing its health check |
| `crashed` | The container keeps exiting and is restarted |
| `running` | Healthy |
| `complete`, `failed` | A one-off Process that ended |

```bash
$ convox deploy-debug -a <app> -r <org>/<rack> -o json
```

This is the most complete read. It returns at once, and it exits 0 also when the App is unhealthy, so read the JSON.

| Field | Content |
|---|---|
| `overview.services[]` | `name`, `desiredReplicas`, `readyReplicas`, `status` (`running`, `deploying`, `stalled`, `scaled-down`), `stallReason` |
| `overview.events[]` | Warning events of the last 30 minutes, with `reason`, `message`, `hint` |
| `initPods[]` | One entry for each Process whose init container has not finished: `name`, `service`, `phase`, and `initContainers[]` with `name`, `state` and `logs` |
| `pods[]` | One entry for each Process that is not established: `classification` is `unhealthy` (not running), `not-ready` (running, health check not passed) or `new` (ready, started in the last 5 minutes, not a problem). Fields: `name`, `service`, `phase`, `ready`, `restarts`, `classification`, `stateDetail`, `hint`, `logs`, `previousLogs`, `events`. Add `--all` to include `healthy` ones |
| `summary` | Counts: `total`, `unhealthy`, `notReady`, `new`, `healthy` |

`deploy-debug` reads what exists on the Rack now. After a failed rollout the failed Processes are removed, so run it while the App is `updating`, or read the logs:

```bash
$ convox logs -a <app> -r <org>/<rack> --since 30m --no-follow
$ convox logs -s <service> -a <app> -r <org>/<rack> --since 30m --no-follow
```

Without `--since` the window is 2 minutes. The second form reads the current Processes of one Service. For a Process that is `crashed`, run it again with `--allow-previous`, which reads the container before the last restart in place of the current one. It fails when a Process of the Service has not restarted. During a rollout, read `previousLogs` in `deploy-debug` instead. The second form answers `ERROR: no resources found in <namespace> namespace` when the Service has no Process. With `--no-follow`, exit 1 and `ERROR: log stream ended before the end of output` mean the read was cut short.

## 2. Match the cause

A failed Build:

| In the build log or the `Reason` row | Cause | Fix |
|---|---|---|
| `ERROR: required env: A, B` | `convox.yml` lists variables that have no value | Set them, then build again. See the `convox-deploy` skill, step 5 |
| `ERROR: validation errors:` and one line for each problem | `convox.yml` is invalid | See the `convox-yml` skill |
| A failing step of the Dockerfile | The image does not build | Fix the Dockerfile or the source |
| `build pod was deleted before the build reported a result`, sometimes followed by `: OOMKilled, exit code 137` (Rack version `3.26.3` or later) | The Build's own Process was lost, with `OOMKilled` because it ran out of memory | Build again. For `OOMKilled`, propose a higher `BuildMem` app parameter to the user |
| `waiting for build pod to be scheduled...` repeated | The Build is not placed on a node yet | Wait. If `build pod did not start within 10 minutes` follows, tell the user that the Rack lacks capacity for Builds |

A failed rollout (`ERROR: rollout failed for <app>, the previous release was restored`), by the fields of a `pods[]` entry in `deploy-debug`. A container that has stopped reads `Terminated:<reason>`, and changes to `CrashLoopBackOff` while it waits for its next start:

| Fields | Cause | Fix in `convox.yml` or the code |
|---|---|---|
| No `stateDetail`, `classification` `not-ready`, an event with reason `Unhealthy` | The health check fails | Check `port`, `health.path` and `health.grace`. The Service must answer on `port` with a status from 200 to 399 |
| No `stateDetail`, `phase` `Pending`, an event with reason `FailedScheduling` | No node has room for the Process | Lower `scale.cpu` or `scale.memory`, or tell the user that the Rack needs capacity |
| `CrashLoopBackOff`, `Terminated:Error` | The command exits at start | Read `logs` and `previousLogs` |
| `Terminated:OOMKilled` | The Process ran out of memory | Raise `scale.memory` |
| `PodInitializing` | An init container has not finished or keeps failing | Read `state` and `logs` in `initPods[].initContainers[]` |
| `Terminated:Completed` | The command ends by itself | A Service must keep running. Use a Timer for a job |
| `ImagePullBackOff`, `ErrImagePull` | The image cannot be pulled | Check the image name and the registry access |
| `CreateContainerConfigError` | A variable or secret that the container refers to is missing | Check the `environment` list by name |
| `RunContainerError`, `Terminated:ContainerCannotRun`, `Terminated:StartError` | The command cannot start | Check `command` and the Dockerfile |

Events are in `pods[].events` and `overview.events`.

Other deploy errors are in the table "When the deploy fails" of the `convox-deploy` skill.

## 3. Recover

Each command below changes what runs. Name the command and its effect in the conversation and wait for a yes. None of them asks for confirmation, and none is to be run on your own judgment.

| Command | Effect | Good result | Refusal |
|---|---|---|---|
| `convox apps cancel <app> -r <org>/<rack>` | Stops the rollout in progress, returns to the Release that ran before, and adds an unpromoted copy of that Release as the newest one | `Cancelling deployment of <app>...`, `Rewriting last active release...`, `OK`. It waits up to 5 minutes | `ERROR: app is not updating` |
| `convox releases rollback <release> -a <app> -r <org>/<rack>` | Creates a new Release with the Build and the environment of `<release>` and promotes it | `Rolling back to <release>... OK, <new id>`, `Promoting <new id>...`, then `OK` | `ERROR: app is currently updating` |
| `convox releases create-from --build-from <release> --use-active-release-env --promote -a <app> -r <org>/<rack>` | The code of `<release>` with the environment that runs today | `Using build from release: ...`, `Using env from release: ...`, `Created release: ...`, then as a promote | |
| `convox builds cancel <build> -a <app> -r <org>/<rack>` | Marks a running Build `failed` | `Cancelling build <build>... OK` | Needs Rack version `3.25.7` or later |
| `convox restart -a <app> -r <org>/<rack>`, `convox services restart <service> -a <app> -r <org>/<rack>` | Replaces the running Processes | `Restarting <service>... OK`. It returns when the Rack accepts the request and does not wait for the new Processes | |
| `convox apps params set BuildMem=<MB> -a <app> -r <org>/<rack>` | Changes the memory that Builds request. Promotes the current Release again | `Updating parameters...`, then `OK` | |

Facts for the conversation with the user before a rollback:

- Take `<release>` from the `ID` column of `convox releases`. The last Release that ran well is the one to name.
- A rollback restores the variable values of that Release, including a secret that was changed since. Use the `create-from` form to keep today's environment.
- A rollback does not undo database migrations or other changes to data.
- `releases rollback` returns when the App runs the new Release or the rollout has failed, as `convox deploy` does. Confirm with `convox apps info`: `Release` equals the new id.
- `convox releases promote <older id>` is not a rollback. The Rack refuses it with `ERROR: can not promote an older release, try rollback`.

Not part of recovery, and never without the user asking for it: `convox apps delete`, `convox rack params set`, `convox rack update`, `convox rack uninstall`, `convox instances terminate`, and any command with `--force`. `apps delete` and `rack uninstall` have no prompt and no flag that adds one.

## More

- Troubleshooting: https://docs.convox.com/help/troubleshooting.md
- Rollbacks: https://docs.convox.com/deployment/rollbacks.md
- `convox deploy-debug`: https://docs.convox.com/reference/cli/deploy-debug.md
- `convox logs`: https://docs.convox.com/reference/cli/logs.md
- App statuses: https://docs.convox.com/reference/app-statuses.md
- Health checks: https://docs.convox.com/configuration/health-checks.md
- `BuildMem`: https://docs.convox.com/configuration/app-parameters/aws/BuildMem.md
