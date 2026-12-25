---
name: convox-cloud
description: Deploy and operate an app on a Convox Cloud Machine with the convox cloud commands, including a managed Cloud Database. Use when asked to deploy to Convox Cloud or to a Machine, or when a command names a Machine and not a Rack.
---

# Deploy an App to a Convox Cloud Machine

In the commands below, `<org>/<machine>` is the full Machine name and `<app>` is the App name. A Machine is created, resized and deleted in the Console. `convox cloud machines` is the only Machine command of the CLI.

## How Cloud commands differ from Rack commands

Each `convox cloud` command is the Rack command of the same name with `-i <org>/<machine>` (`--machine`) in place of `-r`.

| Rule | Why |
|---|---|
| Start every command with `convox cloud` | The same command without `cloud` goes to a Rack: the one in `RACK_URL`, `CONVOX_RACK` or the user's saved choice. `RACK_URL` and `CONVOX_RACK` have no effect on a `convox cloud` command, and `-r` is refused with `ERROR: unknown flag: -r` |
| Pass `-i` with the full `<org>/<machine>` name, after the command | Names match by substring. Without `-i` the CLI reads `CONVOX_MACHINE`, and without both it answers `ERROR: machine not specified` |
| Pass `-a <app>` | Without it the CLI uses the name of the current directory |
| Read the output, not only the exit status | A flag before the command, or a command that does not exist under `convox cloud`, prints the command list and exits 0. A failure exits 1 with `ERROR: <text>` on stderr |
| Do not print or read secrets | `convox cloud env`, `convox cloud env get`, `convox cloud releases info` and `convox cloud resources` print secret values |
| Do not add `--force` | It skips checks. Only the user decides that |
| Do not run `convox login` or `convox cloud env edit` | `login` saves a personal login on the machine, and `env edit` opens an editor and waits |

Not available under `convox cloud`: `deploy-debug`, `apps lock`, `apps unlock`, `certs`, `proxy`, `instances`, `registries`, and every `rack` command. If the CLI answers `multiple machines match for '<name>'` to a full name, stop and report it to the user.

## 1. Check the CLI and the credentials

```bash
$ convox --version
3.26.3
$ test -n "$CONVOX_HOST" && test -n "$CONVOX_PASSWORD" && echo ready
ready
```

`CONVOX_HOST` is the Console host, for example `console.convox.com`. `CONVOX_PASSWORD` is a deploy key that the user created in the Console. When it is unset, the CLI uses the user's saved login without saying so, and that login has the user's full access. If `ready` does not print, stop and ask the user to fix the environment the commands run in. Do not ask for the key in the conversation, echo it or write it to a file.

```bash
$ convox cloud machines
NAME          CPU   MEMORY  AGE
acme/staging  1000  2048    80h3m55s
```

This is the login check: a refused key exits 1 with an `ERROR:` line. `CPU` is in millicores and `MEMORY` in MB. All Services on the Machine together cannot use more than that.

| Deploy key | What it runs on a Machine |
|---|---|
| No role | `cloud machines`, `cloud apps info`, `cloud build`, `cloud deploy`, `cloud builds`, `cloud builds info`, `cloud builds logs`, `cloud builds export`, `cloud builds import`, `cloud logs`, `cloud run`, `cloud exec`, `cloud ps info`, `cloud ps stop`, `cloud env set --replace`, `cloud releases promote <id>`. Every other command answers `ERROR: operation not permitted for deploy keys` |
| Custom role | What the role's **All Resources** policy allows: Read for the commands that read, Write for a deploy and every other change. The role editor has no Machine resource type, and App policies do not apply to Machines |

When a step below is refused, skip it or tell the user what the key needs. Do not switch to another credential.

## 2. Check the source directory

The checks are those of a Rack: `convox.yml` exists, each Service with `build` has its Dockerfile, and `.dockerignore` lists everything that must not be uploaded. The CLI uploads the whole directory except `.dockerignore` matches and does not read `.gitignore`. Use the `convox-yml` skill to write the file. What a Machine does not support is listed at https://docs.convox.com/cloud/machines/limitations.md

## 3. Declare a database

Skip this step when the App needs no database.

```yaml
resources:
  database:
    type: postgres
    provider: aws
    options:
      class: dev
      version: "17.5"
      durable: false
services:
  web:
    build: .
    port: 3000
    resources:
      - database
```

| Form | Result on a Machine |
|---|---|
| `type: postgres` with `provider: aws` | A managed Cloud Database. `type: rds-postgres` without `provider` means the same. Also `mysql` and `mariadb` |
| `type: postgres` alone | A database container on the Machine. No message points out the difference |

- A Cloud Database takes the options `class` (`dev`, `small`, `medium`, `large`), `version` (in quotes) and `durable`. Any other option key is dropped without a message. A value that is not allowed fails the promote with `db options <option>: value '<value>' is not allowed`.
- A Cloud Database is billed by the hour. Add one, or change its `class` or `durable`, only when the user asked for it.
- The linked Service gets `DATABASE_URL`, `DATABASE_USER`, `DATABASE_PASS`, `DATABASE_HOST`, `DATABASE_PORT` and `DATABASE_NAME`, named after the Resource.
- Removing or renaming a Resource in `convox.yml` deletes it on the next deploy. Tell the user and wait for a yes.

Cloud Databases: https://docs.convox.com/cloud/databases.md

## 4. Find or create the App

```bash
$ convox cloud apps info -a <app> -i <org>/<machine>
Name        myapp
Status      running
Generation  3
Locked      false
Release     RABCDEFGHIJ
```

`ERROR: app not found: <app>` means the App does not exist on this Machine. If the user expected it to exist, stop and ask. Otherwise create it. The name is an argument, and `apps create` has no `-a` flag:

```bash
$ convox cloud apps create <app> -i <org>/<machine>
Creating <app>... OK
```

## 5. Set required variables

A name without a default in an `environment` list of `convox.yml` needs a value before the Build, or the Build log ends with `ERROR: required env: <names>`.

```bash
$ convox cloud env get DATABASE_KEY -a <app> -i <org>/<machine> >/dev/null
$ convox cloud env set LOG_LEVEL=info -a <app> -i <org>/<machine> </dev/null
Setting LOG_LEVEL... OK
Release: RBCDEFGHIJK
```

- `env get` exits 0 when the variable is set and answers `ERROR: env not found: <name>` when it is not. The value goes to stdout, so keep `>/dev/null`.
- `env set` reads standard input to the end when it is not a terminal, so keep `</dev/null`. For a secret, ask the user to set it, or to name a file of `KEY=value` lines, and run `convox cloud env set -a <app> -i <org>/<machine> < path/to/file` without reading the file.
- The new Release is not promoted. The deploy in step 6 includes the change. Do not add `--promote` before the first Build.

## 6. Deploy

```bash
$ export CONVOX_ENV_DROP_GUARD=strict
$ convox cloud deploy -a <app> -i <org>/<machine>
Packaging source... OK
Uploading source... OK
Starting build... OK
<build log>
Promoting RCDEFGHIJKL...
Promoting still in progress...
  web-749dd486d8-8v4ss              web           starting
OK
```

The deploy worked when the last line is `OK` and the exit status is 0. The Release id is on the `Promoting` line. With `--id`, stdout holds the Release id alone. The command returns when the App runs the new Release or the deploy has failed. It sets no limit while the build log streams and then waits up to 35 minutes for the rollout, so give it a timeout that allows for this, and do not start a second deploy while it runs.

`CONVOX_ENV_DROP_GUARD=strict` stops the deploy before the Build when the newest Release lacks variables that the running Release has. The error starts with `this build will drop env var(s)`. Give the user the variable names and ask.

## 7. Confirm

```bash
$ convox cloud apps info -a <app> -i <org>/<machine>
$ convox cloud ps -a <app> -i <org>/<machine>
ID                    SERVICE  STATUS   RELEASE      STARTED        COMMAND
web-749dd486d8-8v4ss  web      running  RCDEFGHIJKL  2 minutes ago  bin/web
$ convox cloud services -a <app> -i <org>/<machine>
```

`Status` reads `running` and `Release` equals the id from step 6. `Status running` alone proves nothing: after a failed rollout the App is `running` on the previous Release. Every Process row shows the new Release and `running`. The `DOMAIN` column of `cloud services` is the address of the Service.

## When the deploy fails

| Output | Meaning | Next step |
|---|---|---|
| `ERROR: build failed` or `ERROR: build failed: <reason>` | The Build failed. The cause is in the build log above | Fix it and deploy again |
| Build log has `ERROR: validation errors:` or `ERROR: required env: A, B` | `convox.yml` is invalid, or variables have no value | The `convox-yml` skill, or step 5 |
| `ERROR: rollout failed for <app>, the previous release was restored` | The new Processes did not become healthy. The App runs the previous Release, or nothing when this was the first deploy | The failed Processes are removed with the rollback, so read them while a rollout runs: see below |
| `ERROR: <app> did not reach a running state within 35m, it may still be rolling out` | The CLI stopped waiting | Repeat step 7 later. Do not deploy again |

The commands below read the Processes that exist now. After a failed rollout those belong to the previous Release. To see why the new Release fails, fix what the build log and `convox.yml` show, then deploy in the background and run `cloud ps` and `cloud logs` while `cloud apps info` reads `updating`.

```bash
$ convox cloud ps -a <app> -i <org>/<machine>
$ convox cloud logs -s <service> -a <app> -i <org>/<machine> --since 30m --no-follow
$ convox cloud builds logs <build> -a <app> -i <org>/<machine>
```

- `cloud logs` needs `-s`. Without it the CLI answers `ERROR: logs must specify --service`. Without `--no-follow` it streams until it is interrupted.
- A Process that stays `starting` or `unhealthy` is usually failing its health check: check `port` and `health` in `convox.yml`. `crashed` means the command keeps exiting: read the logs. `--allow-previous` reads the container before the last restart in place of the current one, and fails while the Service also has a Process that has not restarted, such as one of the previous Release. `pending` means the Process is not placed yet: compare the `scale` of all Services with the `CPU` and `MEMORY` of the Machine.

## Commands that need the user's go-ahead

Run none of these on your own judgment. Name the command and what it changes in the conversation, and wait for a yes. None of them asks for confirmation.

| Command | What it does |
|---|---|
| `convox cloud apps delete <app> -i <org>/<machine>` | Deletes the App, its Resources and their data at once. No prompt and no flag that adds one, and an App on a Machine cannot be locked against it |
| `convox cloud releases rollback <release>` | Replaces the running code and environment with those of an older Release |
| `convox cloud apps cancel`, `convox cloud restart`, `convox cloud ps stop`, `convox cloud scale` | Stop a rollout, or replace or stop running Processes |
| `convox cloud env unset`, `convox cloud env set --replace` | Remove variables. `--replace` removes every variable not named in the command |
| `convox cloud resources import` | Loads a dump into the live database |
| A deploy that adds, removes or renames a Resource, or any command with `--force` | Adds cost, deletes data, or skips a refusal |

## More

- Getting started: https://docs.convox.com/cloud/getting-started.md
- Cloud CLI reference: https://docs.convox.com/cloud/cli-reference.md
- Machines: https://docs.convox.com/cloud/machines.md
- Resizing a Machine: https://docs.convox.com/cloud/machines/resize.md
