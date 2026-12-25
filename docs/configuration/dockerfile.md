---
title: "Dockerfile"
description: "The Dockerfile describes the steps used to create a Build from your application code, with directive reference and tips for optimizing build caching."
slug: dockerfile
url: /configuration/dockerfile
---

# Dockerfile

The `Dockerfile` describes the steps used to create a [Build](/reference/primitives/app/build) from your
application code.
```dockerfile
    FROM ubuntu:24.04
    COPY . .
    RUN ["deps", "install"]
    CMD ["bin/start"]
```
## Common Directives

| Directive | Description                                      |
| --------- | ------------------------------------------------ |
| **FROM**    | defines the base image                           |
| **COPY**    | add files from the local directory tree          |
| **RUN**     | execute a command                                |
| **CMD**     | defines the default command to run on this image |
| **ARG**     | define build variables                           |

## Optimizing Build Times

Each line of a `Dockerfile` will be cached as long as files referenced by it are not changed. This allows you
to cache expensive steps such as dependency installation by selectively copying files before running commands.

The following example selectively copies only the files needed to run `npm` before installing dependencies.
```dockerfile
    FROM node

    COPY package.json package-lock.json .
    RUN ["npm", "install"]

    COPY . .
    CMD ["npm", "start"]
```
The `npm install` will be cached on successive builds unless `package.json` or `package-lock.json` is changed. See [Build Layers Caching](/reference/primitives/app/build#build-layers-caching) for where each Rack keeps the cache.

## .dockerignore

A `.dockerignore` file at the root of your source directory keeps files out of the build context. Convox applies the same pattern rules as `docker build`, including negation with `!` to re-include a path underneath an excluded directory:

```text
    node_modules
    tmp/**
    !tmp/keep-this
    *.log
```

Two details of that matching changed in rack version 3.25.3, in the `convox` CLI rather than on the Rack, so they apply once you update the CLI:

- A wildcard directory exclude combined with a re-include underneath it now excludes everything else under that directory. Earlier CLI versions leaked the other files under it into the build context.
- Patterns containing the regex characters `+`, `(`, `)`, and `|` are now treated literally, matching `docker build`.

## Build Variables

Convox respects the `ARG` directive, allowing you to specify variables at build time.

This is useful for creating dynamic build environments, allowing you to use the same Dockerfile for varying
deployments.

> It is not recommended to use build variables for passing secrets. Values for build variables are embedded
> in the resulting image.

You can declare build variables using the `ARG` directive with an optional default value:
```text
    ARG COPYRIGHT=2026
    ARG RUBY_VERSION
```
Values for these variables will be read from the [Environment](/configuration/environment) at build time:
```bash
    $ convox env set RUBY_VERSION=2.6.4
```
You can also pass build arguments directly via the CLI using the `--build-args` flag (requires rack version 3.22.0+). See [Build Arguments](/reference/primitives/app/build#build-arguments) for the full range of options including Convox-managed build arguments.

## Images of Other Apps

On a Rack with [build_registry_scope](/configuration/rack-parameters/aws/build_registry_scope) set to `app` (Rack version 3.26.3 or later), a Build can use its own App's images, public images and images outside the Rack registry. An image in another App's repository of the Rack registry fails the Build, whether it is named in `FROM`, `COPY --from`, `RUN --mount from=` or a `# syntax=` line:

```text
an image in this build belongs to another app, which is not allowed while build_registry_scope=app: use an image of myapp or one outside the rack registry
```

## Dockerfile Compatibility

From Rack version 3.25.13, Builds use a newer Dockerfile frontend and a stricter `RUN` sandbox. These Dockerfiles build differently:

| Dockerfile | From Rack version 3.25.13 | What to write instead |
|:-----------|:--------------------------|:----------------------|
| `COPY` or `ADD` with `--link`, `--chown=<name>` and `--chmod=<mode>` | Fails with `user and group names can't be resolved when used with --link, use numeric uid[:gid] instead` | A numeric owner such as `--chown=1000:1000`, or drop `--link` |
| `--chown=<user>:` with nothing after the colon | The files get the user's primary group instead of group `0` | Name the group, for example `--chown=app:0` |
| A global `ARG SOURCE_DATE_EPOCH=<default>` before the first `FROM` | Used as the build epoch. A value that is not an integer fails with `invalid SOURCE_DATE_EPOCH: <value>`, and an integer sets the image created time | Remove the default, or use an integer |
| A `RUN` step that opens an `AF_ALG` socket (the kernel crypto API, used by libkcapi and the OpenSSL afalg engine) | Fails with `Operation not permitted` | Use a userspace crypto implementation in the build step |

The first three rows apply to a Dockerfile without a `# syntax=` line, which builds with the frontend in the Rack. A Dockerfile with a `# syntax=` line builds with the frontend that line names on every Rack version, so those rows follow that frontend instead. The `AF_ALG` row applies to every Dockerfile. `convox build --external` builds with Docker on your own machine and is not affected.

## See Also

- [Build Arguments](/reference/primitives/app/build#build-arguments) for CLI-based build arguments and Convox-managed args
- [Dockerfile: Best Practices](https://docs.docker.com/develop/develop-images/dockerfile_best-practices/)
- [Private Registries](/configuration/private-registries)