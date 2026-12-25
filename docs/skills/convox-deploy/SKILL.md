---
name: convox-deploy
description: Deploy an app to a Convox Rack with the convox CLI, from checking credentials to confirming that the new Release runs. Use when asked to deploy, ship, release or roll out an app on Convox.
---

# Deploy an App to a Rack

In the commands below, `<org>/<rack>` is the full Rack name and `<app>` is the App name. To deploy to a Convox Cloud Machine, use the `convox-cloud` skill.

## Rules for every command

| Rule | Why |
|---|---|
| Put flags after the command: `convox ps -a <app> -r <org>/<rack>` | A flag before the command (`convox -r <org>/<rack> ps`) or an unknown command prints the command list and exits 0 |
| Read the output, not only the exit status | Exit 0 with the command list means nothing ran. A failure exits 1 with `ERROR: <text>` on stderr |
| Pass `-r` with the full `<org>/<rack>` name | Names match by substring. `-r prod` selects `acme/prod-eu` when no other Rack name contains `prod` |
| Pass `-a <app>` | Without it the CLI uses the name of the current directory |
| Do not print or read secrets | `convox env`, `convox env get`, `convox releases info`, `convox resources` and `convox rack params` print secret values |
| Do not add `--force` | It skips checks on the Rack. Only the user decides that |
| Do not run `convox login`, `convox switch` or `convox env edit` | `login` saves a personal login on the machine, `switch` changes the Rack for every shell of the user, and `env edit` opens an editor and waits |

## 1. Check the CLI and the credentials

```bash
$ convox --version
3.26.3
```

If the command is not found, ask the user to install the CLI: https://docs.convox.com/installation/cli.md

```bash
$ test -n "$CONVOX_HOST" && test -n "$CONVOX_PASSWORD" && test -z "$RACK_URL" && echo ready
ready
```

| Variable | Must be | Details |
|---|---|---|
| `CONVOX_HOST` | set | The Console host, for example `console.convox.com` |
| `CONVOX_PASSWORD` | set | A deploy key that the user created in the Console. When it is unset, the CLI uses the user's saved login without saying so, and that login has the user's full access |
| `RACK_URL` | unset | When it is set, every command goes to that Rack and `-r` is ignored. By default Convox sets it inside App Processes |

If `ready` does not print, stop and ask the user to fix the environment the commands run in. Do not ask for the key in the conversation, echo it or write it to a file.

A deploy key with no role runs `rack`, `racks`, `apps info`, `build`, `deploy`, `builds`, `builds info`, `builds logs`, `builds export`, `builds import`, `logs` without `--service`, `run`, `exec`, `ps info`, `ps stop`, `env set --replace` and `releases promote <id>`. Every other command answers `ERROR: operation not permitted for deploy keys`. When a step below is refused this way, skip it or tell the user that the key needs a role. Do not switch to another credential. Deploy keys: https://docs.convox.com/management/deploy-keys.md

## 2. Pick the Rack

```bash
$ convox racks
NAME          PROVIDER  STATUS
acme/staging  aws       running
```

An empty table does not prove that there are no Racks. When the key is refused or the Console cannot be reached, `convox racks` prints the header alone and exits 0. The next command is the login check.

```bash
$ convox rack -r <org>/<rack>
Name      staging
Provider  aws
Router    router.0a1b2c3d4e5f.convox.cloud
Status    running
Version   3.26.3
```

Exit 0 with these rows means the key works on this Rack. `Status` always reads `running` on a V3 Rack, also while the Rack is updating. `ERROR: could not find rack: <name>` means the name is wrong or the key was refused. `ERROR: ambiguous rack name: <name>` means the name matches more than one Rack.

## 3. Check the source directory

| Check | Good result |
|---|---|
| `test -f convox.yml` | The file exists. Without it the Build fails after the upload. To write or review it, use the `convox-yml` skill |
| A Dockerfile for each Service with `build` | The default is `Dockerfile` in the `build` directory, and the default directory is `.` |
| `.dockerignore` | It lists everything that must not be uploaded. The CLI uploads the whole directory except `.dockerignore` matches and does not read `.gitignore`, so `.env` and `.git` are uploaded unless they are listed |

If a file that holds secrets would be uploaded, tell the user before deploying.

## 4. Find or create the App

```bash
$ convox apps info -a <app> -r <org>/<rack>
Name        myapp
Status      running
Generation  3
Locked      false
Release     RABCDEFGHIJ
Router      0a1b2c3d4e5f.convox.cloud
```

`ERROR: app not found: <app>` means the App does not exist on this Rack. If the user expected it to exist, stop and ask, because the Rack or the name may be wrong. Otherwise create it:

```bash
$ convox apps create <app> -r <org>/<rack>
Creating <app>... OK
```

The name is an argument. `apps create` has no `-a` flag, and without the argument it uses the name of the current directory. `OK` prints when the App is ready. A deploy key with no role cannot create an App.

## 5. Set required variables

A name without a default in an `environment` list of `convox.yml` needs a value before the Build. Without one the Build log ends with `ERROR: required env: <names>`. Check by name only:

```bash
$ convox env get DATABASE_KEY -a <app> -r <org>/<rack> >/dev/null
$ convox env set LOG_LEVEL=info -a <app> -r <org>/<rack> </dev/null
Setting LOG_LEVEL... OK
Release: RBCDEFGHIJK
```

- `env get` exits 0 when the variable is set and answers `ERROR: env not found: <name>` when it is not. The value goes to stdout, so keep `>/dev/null`.
- `env set` reads standard input to the end when it is not a terminal and adds each `KEY=value` line to its arguments. An open pipe hangs it, so keep `</dev/null`.
- For a secret, do not put the value on a command line or in the conversation. Ask the user to set it, or to name a file of `KEY=value` lines, and run `convox env set -a <app> -r <org>/<rack> < path/to/file` without reading the file. The output names the keys only.
- The new Release is not promoted. A Build takes the environment of the newest Release, so the deploy in step 6 includes the change.
- Do not add `--promote` before the first Build. It fails with `ERROR: can not promote a release with an empty manifest`.

## 6. Deploy

Before deploying a changed `convox.yml` to an existing App, compare its `resources` with the running ones: `convox releases manifest <release> -a <app> -r <org>/<rack>`, with the `Release` from step 4. A Resource that was removed or renamed is deleted with its data by the deploy. Tell the user and wait for a yes. If the key cannot read Releases, tell the user that the comparison was not made.

```bash
$ export CONVOX_ENV_DROP_GUARD=strict
$ convox deploy -a <app> -r <org>/<rack>
Packaging source... OK
Uploading source... OK
Starting build... OK
<build log>
Promoting RCDEFGHIJKL...
Promoting still in progress...
  web-749dd486d8-8v4ss              web           starting
OK
```

The deploy worked when the last line is `OK` and the exit status is 0. The Release id is on the `Promoting` line. With `--id`, stdout holds the Release id alone and everything else goes to stderr: `release=$(convox deploy -a <app> -r <org>/<rack> --id)`. Stdout stays empty when the deploy fails.

The command returns when the App runs the new Release or the deploy has failed. It sets no limit while the build log streams, waits up to 35 minutes first if another rollout is in progress (`Waiting for app to be ready... OK`), then waits up to 35 minutes for its own rollout. Give it a timeout that allows for this, or run it in the background and wait for it to exit. Do not start a second deploy while it runs.

`CONVOX_ENV_DROP_GUARD=strict` stops the deploy before the Build, with exit 1, when the newest Release lacks variables that the running Release has. Without it the CLI prints a `WARNING:` and continues. The check does not run for a deploy key with no role.

## 7. Confirm

```bash
$ convox apps info -a <app> -r <org>/<rack>
$ convox ps -a <app> -r <org>/<rack>
ID                    SERVICE  STATUS   RELEASE      STARTED        COMMAND
web-749dd486d8-8v4ss  web      running  RCDEFGHIJKL  2 minutes ago  bin/web
$ convox services -a <app> -r <org>/<rack>
SERVICE  DOMAIN                               PORTS     SCALE
web      web.myapp.0a1b2c3d4e5f.convox.cloud  443:3000  1
```

In `apps info`, `Status` reads `running` and `Release` equals the id from step 6. `Status running` alone proves nothing: after a failed rollout the App is `running` on the previous Release. Every Process row shows the new Release and `running`. Other statuses are `pending`, `starting`, `unhealthy` and `crashed`. `DOMAIN` is the address of the Service. A deploy key with no role can run only `apps info` of these three.

## When the deploy fails

| Output | Meaning | Next step |
|---|---|---|
| `ERROR: build failed` or `ERROR: build failed: <reason>` | The Build failed. The cause is in the build log above | Fix it and deploy again |
| Build log ends with `ERROR: required env: A, B` | Required variables have no value | Step 5, then deploy again |
| Build log has `ERROR: validation errors:` and one line for each problem | `convox.yml` is invalid | Fix the file with the `convox-yml` skill |
| `ERROR: rollout failed for <app>, the previous release was restored` | The new Processes did not become healthy. The App runs the previous Release, or nothing when this was the first deploy | Use the `convox-troubleshoot` skill |
| `ERROR: release <id> for <app> was superseded by <id>` | Another promote finished after this one | Tell the user. Do not deploy again |
| `ERROR: release <id> for <app> was not promoted, another rollout failed while it waited` | The Release exists and was never promoted | Look at the other rollout first |
| `ERROR: <app> did not reach a running state within 35m, the rack may still be rolling out` | The CLI stopped waiting. The Rack did not stop | Repeat step 7 later. Do not deploy again |
| `ERROR: budget cap exceeded for app <app>: ...` | A spend cap blocks deploys | Ask the user |
| `ERROR: this build will drop env var(s) that are set in your running release ...` | The drop guard stopped the deploy | Give the user the variable names and ask |

## Build, run a command, then promote

Use this when a command such as a migration must run on the new code before it takes traffic. `--wait` needs Rack version `3.25.5` or later.

Do not use it for the first deploy of an App, or for a Release that adds a Resource, when the Service is linked to that Resource. The promote creates the Resource, so before it the command's Process stays `pending` until `--timeout`. Deploy first, then run the command.

```bash
$ release=$(convox build -a <app> -r <org>/<rack> --id)
$ convox run <service> "<command>" --release "$release" --detach --wait -a <app> -r <org>/<rack>
$ convox releases promote "$release" -a <app> -r <org>/<rack>
```

- `convox build --id` prints the Release id on stdout, not the Build id. The Build does not change the running App.
- Quote the command as one argument. `run --detach --wait` prints the command's output and exits with its exit status. With a key that has no role it prints a `WARNING:` in place of the output. `--timeout <seconds>` (default 3600) ends the wait, not the Process.
- Pass the id to `releases promote`. Without an id it promotes the newest Release, which can be another person's unpromoted change. The output and the errors are those of step 6.

## Commands that need the user's go-ahead

Run none of these on your own judgment. Name the command and what it changes in the conversation, and wait for a yes. None of them asks for confirmation.

| Command | What it does |
|---|---|
| `convox apps delete <app>` | Deletes the App, its Resources and their data at once. There is no prompt and no flag that adds one |
| `convox rack uninstall <name>` | Destroys the Rack. No prompt, no flag, and the name matches by substring |
| `convox rack params set`, `convox rack update` | Change the Rack's infrastructure or version. On a Rack managed by the Console they print `OK` when the request is accepted, before the update has run |
| `convox releases rollback <release>` | Replaces the running code and environment with those of an older Release |
| `convox releases promote`, `convox deploy` to a Rack or App the user did not name | Replace the running Release |
| `convox env unset`, `convox env set --replace` | Remove variables. `--replace` removes every variable not named in the command |
| `convox apps cancel`, `convox restart`, `convox ps stop`, `convox scale` | Stop a rollout, or replace or stop running Processes |
| Any command with `--force` | Skips a refusal |

The user's request to deploy covers `convox deploy` for the App and the Rack that the user named, and nothing else in this table.

## More

- Deploying changes: https://docs.convox.com/deployment/deploying-changes.md
- Environment variables: https://docs.convox.com/configuration/environment.md
- `convox deploy`: https://docs.convox.com/reference/cli/deploy.md
