---
title: "EnvironmentScope"
description: "The EnvironmentScope app parameter limits each Service to the environment variables that its own or the top-level convox.yml environment section declares."
slug: environmentscope
url: /configuration/app-parameters/aws/EnvironmentScope
---

# EnvironmentScope

## What EnvironmentScope Controls

The `EnvironmentScope` app parameter decides which variables set with `convox env set` each Service of the App receives. With `service`, a Service receives only the variables listed in its own `environment` section or the top-level `environment` section of [`convox.yml`](/configuration/convox-yml).

The parameter works on Racks for every provider. Requires Rack version 3.26.2 or later. An older Rack does not store it, and `convox apps params set` reports `failed to set params`.

## Default Value

The parameter is unset by default, which behaves the same as `app`: every Service receives every variable set with `convox env set`.

## Supported Values

| Value | Each Service receives |
|-------|-----------------------|
| `app` | every variable set with `convox env set` |
| `service` | only the variables its own `environment` section or the top-level `environment` section declares, as `KEY` or `KEY=default`. `*` in the list keeps every variable |

Values are case-sensitive. Any other value is refused with `invalid EnvironmentScope: <value> (allowed: app, service)`.

## What Each Process Receives

With `EnvironmentScope=service`:

| Process or variable | Behavior |
|---------------------|----------|
| Services, [Agents](/configuration/agents), stateful Services and their [init containers](/reference/primitives/app/service#initcontainer) | the declared variables only |
| [Timers](/reference/primitives/app/timer) | the variables declared by the Service the Timer names in `service` |
| [`convox run`](/reference/cli/run) | the variables declared by the Service it runs |
| a Service with no `environment` section and no top-level `environment` section | none of the variables set with `convox env set` |
| `APP`, `BUILD`, `BUILD_DESCRIPTION`, `BUILD_GIT_SHA`, `PORT`, `RACK`, `RACK_URL`, `RELEASE`, `SERVICE` | set the same way as with `app`. A `PORT` or `RACK_URL` set with `convox env set` replaces the system value only in a Service that declares it |
| `KEY=default` values | applied the same way as with `app` |
| [Resource](/reference/primitives/app/resource) variables, such as `<NAME>_URL` | set the same way as with `app` |
| [`imagePullSecrets[].passwordEnv`](/reference/primitives/app/service#imagepullsecrets) | resolved from the full App environment. The variable reaches the container only when the Service declares it |
| [KEDA](/configuration/scaling/keda) triggers that read a variable through a `*FromEnv` field | the Service must declare that variable |

## Use Cases

- **Credentials for one Service:** a database password or API token set with `convox env set` reaches only the Services that declare it.
- **Auditing what a Service reads:** the `environment` sections of `convox.yml` list every variable from `convox env set` that each Service receives.

## Setting the Parameter

Declare what each Service needs:

```yaml
environment:
  - LOG_LEVEL
services:
  web:
    build: .
    port: 3000
    environment:
      - DATABASE_PASSWORD
  worker:
    build: .
    environment:
      - QUEUE_TOKEN
  admin:
    build: .
    environment:
      - "*"
```

Then set the parameter:

```bash
$ convox apps params set EnvironmentScope=service -a myapp
Updating parameters... OK
```

With `LOG_LEVEL`, `DATABASE_PASSWORD` and `QUEUE_TOKEN` set with `convox env set`, `web` receives `LOG_LEVEL` and `DATABASE_PASSWORD`, `worker` receives `LOG_LEVEL` and `QUEUE_TOKEN`, and `admin` receives all three.

Changing the value to or from `service` re-promotes the current Release and rolls the App's Processes once, and the command waits for that rollout. If the rollout fails or is cancelled with [`convox apps cancel`](/reference/cli/apps#apps-cancel), the previous Release is restored together with the previous `EnvironmentScope` value.

To give every Service the full environment again, set `app` or clear the parameter:

```bash
$ convox apps params set EnvironmentScope=app -a myapp
Updating parameters... OK
```

```bash
$ convox apps params set EnvironmentScope= -a myapp
Updating parameters... OK
```

## Viewing Current Configuration

```bash
$ convox apps params -a myapp
EnvironmentScope  service
```

`convox apps params` lists the parameter only while it has a value.

## Additional Information

- `convox env` lists every variable, whatever the scope.
- Build arguments resolve against the full App environment, so a Dockerfile `ARG` receives a variable whether or not a Service declares it.
- `RACK_URL` carries the Rack API password, and the Rack API returns the App's full environment. To keep undeclared variables out of a Service's Processes, also set the [`app_rack_url_disable`](/configuration/rack-parameters/aws/app_rack_url_disable) Rack parameter to `true`.
- Review Apps created by a Console [review workflow](/deployment/workflows) do not inherit `EnvironmentScope` from the source App. Set it on the review App if it needs it.
- After a downgrade below 3.26.2, the App's next deploy gives every Service the full environment and removes the parameter. Set it again after updating the Rack back to 3.26.2 or later.

## See Also

- [Environment Variables](/configuration/environment)
- [convox.yml](/configuration/convox-yml)
- [App Parameters](/configuration/app-parameters/aws)
- [app_rack_url_disable](/configuration/rack-parameters/aws/app_rack_url_disable)
