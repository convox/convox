---
name: convox-yml
description: Write, change or review a convox.yml, the file that defines the Services, Resources, Timers, environment, health checks and scaling of a Convox App. Use when asked to create or edit convox.yml, add a database or a scheduled job, change scaling or health checks, or explain a convox.yml validation error.
---

# Write or review a convox.yml

In the commands below, `<org>/<rack>` is the full Rack name and `<app>` is the App name.

| Rule for every command | Why |
|---|---|
| Put flags after the command, and read the output | A flag before the command (`convox -r <org>/<rack> build`) or an unknown command prints the command list and exits 0 |
| Pass `-a <app>` and `-r` with the full `<org>/<rack>` name | Rack names match by substring, and without `-a` the CLI uses the name of the current directory |
| `RACK_URL` is unset, `CONVOX_HOST` and `CONVOX_PASSWORD` are set | `RACK_URL` overrides `-r`. `CONVOX_PASSWORD` holds a deploy key from the user. When it is unset the CLI uses the user's saved login without saying so. Never print the key |
| Do not read secrets | `convox env`, `convox releases info` and `convox resources` print secret values |

## How the Rack reads the file

| Fact | Effect |
|---|---|
| Unknown keys are ignored without a message | A typo does nothing. So does a key that is newer than the Rack version |
| `cpu`, `memory` and the `health` timings must be plain integers | `cpu: "512"` and `memory: 512Mi` are ignored and the default applies |
| `${NAME}` is replaced from the Release environment before the file is parsed | A name that is not set becomes an empty string. `$NAME` without braces is left as it is. Resource variables such as `DATABASE_URL` are not available to `${}` |
| The file is validated at the start of a Build, before any image is built | There is no separate validate command. Use `convox build`, as shown below |
| Some checks run only when a Release is promoted | A Build that passes can still be refused at promote. See the last table |

## A working file

```yaml
environment:
  - LOG_LEVEL=info
resources:
  database:
    type: postgres
    options:
      version: "16"
services:
  web:
    build: .
    command: bin/web
    port: 3000
    health: /health
    environment:
      - SESSION_SECRET
    resources:
      - database
    scale:
      count: 2
      cpu: 250
      memory: 512
  worker:
    build: .
    command: bin/worker
    resources:
      - database
timers:
  cleanup:
    schedule: "0 3 * * *"
    command: bin/cleanup
    service: worker
```

Top-level keys: `services`, `resources`, `timers`, `environment`, `labels`, `configs`, `balancers`, `budget`, `appSettings`. Names of Services, Resources and Timers use lowercase letters, digits and dashes, and start with a letter.

## Service keys

| Key | Form | Default | Notes |
|---|---|---|---|
| `build` | directory, or a map with `path`, `manifest`, `args` | `.` and `Dockerfile` | Use `image` instead to run an existing image |
| `command` | string | the image's own command | |
| `port` | `3000`, or `scheme:port` such as `https:3000` or `grpc:5051` | none | Scheme `http` when not given. A Service without `port` gets no address and no health check |
| `environment` | list of `NAME` or `NAME=default` | | A `NAME` without a default is required. The Build fails with `required env: <names>` until it is set with `convox env set` |
| `resources` | list of Resource names, or `name:VAR` | | `web` linked to `database` gets `DATABASE_URL`, `DATABASE_USER`, `DATABASE_PASS`, `DATABASE_HOST`, `DATABASE_PORT`, `DATABASE_NAME`. `name:VAR` puts the URL in `VAR` |
| `health` | path, or a map with `path`, `grace`, `interval`, `timeout` | path `/`, interval `5`, grace the same as interval, timeout interval minus 1 | Seconds. A Process that fails it gets no traffic, and a new Release whose Processes fail it is rolled back |
| `liveness` | map with `path`, `grace`, `interval`, `timeout`, `failureThreshold` | off | Restarts the container when it fails |
| `scale` | count, a range such as `"1-5"`, or a map | count `1`, cpu `250`, memory `512` | `cpu` in millicores, `memory` in MB. Map keys: `count`, `min`, `max`, `cpu`, `memory`, `limit`, `targets`, `autoscale` |
| `domain` | host name, a comma separated string, or a list | a host name under the Rack's domain | |
| `internal` | bool | `false` | `true` makes the Service reachable only from inside the Rack |
| `deployment` | map with `minimum`, `maximum` | `50` and `200` | Percent of the count kept and allowed during a rollout. `minimum` 0 to 100, `maximum` 100 to 200. The defaults are `0` and `100` for a `singleton` or `agent` Service |
| `termination.grace` | seconds | `30` | Time a Process gets to stop |
| `timeout` | seconds | `60` | Request timeout at the router |
| `singleton`, `sticky`, `agent`, `stateful` | bool | `false` | `stateful` cannot be changed on a Service that already runs |

Autoscaling on CPU or memory with `scale.targets` works on every provider. `scale.autoscale` needs an AWS Rack with the Rack parameter `keda_enable=true`. Without it the block is ignored and the Service runs at its minimum count.

## Resource keys

| Key | Notes |
|---|---|
| `type` | Required. Containers on the Rack: `postgres`, `mysql`, `mariadb`, `postgis`, `redis`, `memcached`. Managed by AWS, on AWS Racks: `rds-postgres`, `rds-mysql`, `rds-mariadb`, `elasticache-redis`, `elasticache-memcached` |
| `options.version` | Always in quotes: `version: "16"`. Defaults for a new container Resource from Rack version `3.26.0`: `postgres` `16-trixie`, `mysql` `8.4`, `mariadb` `11.4`, `postgis` `16-3.6`, `redis` `8`, `memcached` `1.6` |
| `options.storage` | GB, for the types that store data |
| `image` | Replaces the default image of a container Resource |

The name of an RDS or ElastiCache Resource has at most 20 characters. For a database on a Convox Cloud Machine, use the `convox-cloud` skill.

## Timer keys

| Key | Notes |
|---|---|
| `schedule` | Required. Five cron fields, in UTC. Quote it |
| `command` | The command to run |
| `service` | Required. The Service whose image and settings the Timer uses. `timer <name> references a service that does not exist: <service>` when it is missing |
| `concurrency` | `Allow` (default), `Forbid` or `Replace` |

A Service that exists only for Timers sets `scale.count: 0`.

## New in Rack version 3.26.3

An older Rack does not know the two new keys and prints no message about them. Check the `Version` row of `convox rack -r <org>/<rack>` before using them.

| Item | Rule |
|---|---|
| `scale.autoscale.http` | Keys `concurrency` (requests in progress for each Process) and `requestRate` (requests each second for each Process), integers, at least one of them. With `scale.min: 0` the Service scales to zero and starts on the next request. AWS Racks only, with the Rack parameters `keda_enable=true` and `keda_http_enable=true`. The Service needs an `http` `port`, `max` above `min`, and no `sticky`, and the Rack must not use `router_type=contour`. Do not deploy it to a Rack older than `3.26.3` |
| `volumeOptions[].serviceAccountToken` | Mounts a token for signing in to an outside service at `<mountPath>/token`. Keys: `id`, `audience`, `mountPath` (absolute, not `/run`, `/run/secrets` or inside `/var/run/secrets/kubernetes.io`), `expirationSeconds` (600 or more) |
| Resource names that differ only in digits | `pg14` and `pg16` get the same URL, so only one of the two databases is used. A promote that adds such a pair is refused with `resources pg14 and pg16 differ only in digits, ...`. Give the new Resource a name that differs in letters, and keep the name of the one already deployed |
| Resource name ending in a dash once digits are removed | `pg-16` fails the Build: `resource name pg-16 invalid, must not end with a dash after digits are removed` |
| Unquoted `version` | A new container Resource now runs the tag as written, so `8.0` stays `8.0`. RDS and ElastiCache types still read an unquoted `16.10` as `16.1`. Do not add quotes to an unquoted version of a container Resource that already runs: it keeps the tag it read before, such as `mysql:8`, and `"8.0"` would move it to `mysql:8.0`. Ask the user |

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        http:
          concurrency: 50
    volumeOptions:
      - serviceAccountToken:
          id: vault
          audience: https://vault.example.com
          mountPath: /var/run/secrets/tokens
```

## Edits that delete data

Compare the edited file with the one that runs before any Build. Read the running file with the `Release` id from `convox apps info -a <app> -r <org>/<rack>`:

```bash
$ convox releases manifest <release> -a <app> -r <org>/<rack>
```

| Edit | Result on the next deploy |
|---|---|
| Remove or rename a container database | Its volume and data are deleted |
| Remove or rename an `rds-` Resource | The database is deleted after a final snapshot (a read replica gets none), unless `deletionProtection` is set |
| Remove an `elasticache-` Resource | The cache is deleted, unless `deletionProtection` is set |
| Change `type` from `postgres` to `rds-postgres` | A new, empty database. Data is not moved |

If the edit contains one of these, stop, tell the user which Resource is affected, and wait for a yes in the conversation.

## Check the file with a Build

```bash
$ convox build -a <app> -r <org>/<rack>
Packaging source... OK
Uploading source... OK
Starting build... OK
<build log>
Build:   BABCDEFGHIJ
Release: RBCDEFGHIJK
```

The Build validates the file and builds the images. It does not change what runs. Read the build log for `WARNING:` lines. An invalid file fails the Build, and the log lists every problem:

```text
ERROR: validation errors:
service name Web invalid, must contain only lowercase alphanumeric and dashes
service api references a resource that does not exist: db
```

The Build leaves an unpromoted Release that is now the newest one. A later `convox env set --promote`, or `convox releases promote` without an id, promotes it. Tell the user when the Build was only a check. To put the Release into service, get the user's go-ahead, then run `convox releases promote <release> -a <app> -r <org>/<rack>` and confirm as in the `convox-deploy` skill.

| Checked only at promote | Refusal |
|---|---|
| `scale.autoscale.http` on a Rack without the add-on | `scale.autoscale.http needs the KEDA HTTP add-on, which is available on AWS racks: convox rack params set keda_enable=true keda_http_enable=true` |
| Resource names that differ only in digits | `resources <a> and <b> differ only in digits, ...` |
| `stateful` changed on a Service that runs | `changing stateful on an existing service is not supported; create a new service and move the data` |

Do not answer a refusal with `--force`, and do not run `convox rack params set` to satisfy one. Both are the user's decision.

## More

- convox.yml: https://docs.convox.com/configuration/convox-yml.md
- Service: https://docs.convox.com/reference/primitives/app/service.md
- Resource: https://docs.convox.com/reference/primitives/app/resource.md
- Timer: https://docs.convox.com/reference/primitives/app/timer.md
- Health checks: https://docs.convox.com/configuration/health-checks.md
- Scaling: https://docs.convox.com/configuration/scaling.md and https://docs.convox.com/configuration/scaling/keda.md
- Volumes: https://docs.convox.com/configuration/volumes.md
