---
title: "Environment Variables"
description: "Declare environment variables in convox.yml, set their values with convox env, and control which Services receive them."
slug: environment-variables
url: /configuration/environment
---
# Environment Variables

Convox encourages the use of environment variables for managing application secrets. Using environment
variables allows you to keep secrets out of your codebase and to have different configuration values
for different deployments (i.e. staging and production).

## Defining Environment Variables

Environment variables that can be used by the application are defined in [`convox.yml`](/configuration/convox-yml):

### Application Level

Environment variables defined at the top level affect every service in the application.
```yaml
environment:
  - ENCRYPTION_KEY
services:
  web:
    environment:
      - ALLOWED_IPS
      - COOKIE_SECRET
  worker:
    environment:
      - QUEUE
```
This application would require four environment variables to be set: `ALLOWED_IPS`, `COOKIE_SECRET`, `ENCRYPTION_KEY`, and `QUEUE`.

The `ENCRYPTION_KEY` variable will be available to both services.

### Service Level

Environment variables can be defined for each [Service](/reference/primitives/app/service).
```yaml
services:
  web:
    environment:
      - ALLOWED_IPS
      - COOKIE_SECRET
  worker:
    environment:
      - QUEUE
```
This application would require three environment variables to be set: `ALLOWED_IPS`, `COOKIE_SECRET`, and `QUEUE`.

> By default every Service receives every variable set with `convox env set`, whether or not its `environment` section lists it. In the example above, `web` also receives `QUEUE`. The `environment` sections decide which variables must be set and which defaults apply. To limit each Service to the variables it declares, see [Service-Scoped Environment](#service-scoped-environment).

### Default Values

You can set a default value for any environment variable in the manifest:
```yaml
environment:
  - QUEUE=main
```

### Service-Scoped Environment

With the [`EnvironmentScope`](/configuration/app-parameters/aws/EnvironmentScope) app parameter set to `service`, each Service receives only the variables that its own `environment` section or the top-level `environment` section declares. Requires Rack version 3.26.2 or later.

```bash
$ convox apps params set EnvironmentScope=service -a myapp
Updating parameters... OK
```

In the [Application Level](#application-level) example, `web` then receives `ENCRYPTION_KEY`, `ALLOWED_IPS` and `COOKIE_SECRET`, and `worker` receives `ENCRYPTION_KEY` and `QUEUE`. List `*` in a Service's `environment` to give it every variable. [System Variables](#system-variables), defaults and [Resource](/reference/primitives/app/resource) variables are not affected. See [EnvironmentScope](/configuration/app-parameters/aws/EnvironmentScope) for timers, `convox run` and the other cases.

### Interpolation

You can also use environment variables to add dynamic configuration to your `convox.yml`:
```yaml
services:
  web:
    health: ${HEALTH_CHECK_PATH}
```

`${VAR}` interpolation is resolved at release time and only sees variables in the release environment (set with `convox env set` or through the Console). Credentials injected by [Resource](/reference/primitives/app/resource) links (`METADB_URL`, `METADB_USER`, and so on) are added to the container at runtime and are not visible to interpolation, so referencing them resolves to an empty string:

```yaml
# Does NOT work: METADB_URL is not in the release environment,
# so this resolves to an empty string at release time.
environment:
  - SOME_VAR=${METADB_URL}
```

To place a resource credential into an environment variable name of your choosing, use the resource link alias form instead. See [Resource Linking](/reference/primitives/app/resource#linking):

```yaml
services:
  web:
    resources:
      - metadb:SOME_VAR
```

## Setting Environment Variables

You can set values for your environment variables using `convox env set`:
```bash
$ convox env set ALLOWED_IPS=1.2.3.4 COOKIE_SECRET=foo QUEUE=main
Setting ALLOWED_IPS, COOKIE_SECRET, QUEUE... OK
Release: RABCDEFGHI
```
Setting environment variables will cause a new [Release](/reference/primitives/app/release) to be created. In order to deploy
your changes you will need to promote this release.
```bash
$ convox releases promote RABCDEFGHI
Promoting RABCDEFGHI... OK
```

> Environment variables can be set using the CLI or through the Console and their values will be available to the
> [Service](/reference/primitives/app/service).

> Starting with CLI version 3.25.1, if environment changes staged with `convox env set` or `convox env unset` (without `--promote`) would cause the next build to drop variables that are set in the running release, `convox build`, `convox deploy`, and `convox test` report the pending drop before building. Since CLI version 3.25.2 this is a warning and the build continues; set `CONVOX_ENV_DROP_GUARD=strict` to make it blocking. See [Environment Drop Guard](/reference/cli/build#environment-drop-guard).

### Release-Based Environment Management

You can work from a specific Release by using the `--release` flag with any `convox env` command. `convox env` and `convox env get` read that Release's environment. `convox env set`, `convox env unset` and `convox env edit` create a new Release that has the named Release's Build and its environment with your change applied. The named Release itself is not changed. Without `--release`, the new Release starts from the App's newest Release.

This is useful in workflows where multiple builds may occur between promotions, allowing you to base an environment change on a specific Release instead of the latest one.

View environment variables for a specific release:
```bash
$ convox env -a myapp --release RXYZ123
ALLOWED_IPS=1.2.3.4
COOKIE_SECRET=foo
QUEUE=main
```

Set environment variables starting from a specific release. The `Release:` line is the ID of the new Release:
```bash
$ convox env set FEATURE_FLAG=true -a myapp --release RXYZ123
Setting FEATURE_FLAG... OK
Release: RABCDEFGHI
```

Unset environment variables starting from a specific release:
```bash
$ convox env unset LEGACY_MODE -a myapp --release RXYZ123
Unsetting LEGACY_MODE... OK
Release: RBCDEFGHIJ
```

Edit environment variables interactively starting from a specific release:
```bash
$ convox env edit -a myapp --release RXYZ123
Setting ... OK
Release: RCDEFGHIJK
```

Promote the new Release to deploy the change.

### Secret Keys

Each App keeps a list of the environment variable keys whose values are secret. `convox env` and `convox releases info` print `****` for those keys on a terminal, and an [Application Secrets](/management/rbac#application-secrets) policy can hide their values from a role.

Edit the list with [`convox env mask set` and `convox env mask unset`](/reference/cli/env#env-mask-set), or in the Console: open the App's **Environment** page, pick the keys under **Secret keys** and click **Save**. The picker shows to users who can write the App. Saving changes the list at once and creates no Release.

![Secret keys picker on an App's Environment page](/images/documentation/configuration/environment/secret-keys.png)

The list requires Rack version `3.19.7` or later.

## System Variables

The following environment variables are automatically set by Convox.

| Name                | Description                                                                                   |
| ------------------- | --------------------------------------------------------------------------------------------- |
| **APP**               | Name of the [App](/reference/primitives/app)                                                |
| **BUILD**             | ID of the currently-promoted [Build](/reference/primitives/app/build)                    |
| **BUILD_DESCRIPTION** | Description of the currently-promoted [Build](/reference/primitives/app/build)           |
| **BUILD_GIT_SHA**     | Git commit of the currently-promoted [Build](/reference/primitives/app/build), when it was built from a Git checkout |
| **PORT**              | The value of the **port:** attribute for this [Service](/reference/primitives/app/service) |
| **RACK**              | The name of the [Rack](/reference/primitives/rack)                                       |
| **RACK_URL**          | URL of the Rack API from inside the cluster, including the Rack API password. Not set when [app_rack_url_disable](/configuration/rack-parameters/aws/app_rack_url_disable) is `true` (Rack version 3.26.1 or later). A `RACK_URL` set with `convox env set` takes precedence; with `EnvironmentScope=service`, only in a Service that declares `RACK_URL` |
| **RELEASE**           | ID of the currently-promoted [Release](/reference/primitives/app/release)                |
| **SERVICE**           | Name of the [Service](/reference/primitives/app/service)                                 |

## See Also

- [convox.yml](/configuration/convox-yml) for the full configuration reference
- [Deploying Changes](/deployment/deploying-changes) for how environment changes create new releases
- [App Settings](/configuration/app-settings) for app-level configuration
- [EnvironmentScope](/configuration/app-parameters/aws/EnvironmentScope) for limiting each Service to the variables it declares
- [env mask](/reference/cli/env#env-mask) for marking keys as secret, which masks them in terminal output
- [Application Secrets](/management/rbac#application-secrets) for hiding secret values from a role
