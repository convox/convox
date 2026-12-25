---
title: "Release"
description: "A Release is the atomic unit of deployment pairing a Build with a set of environment variables, and promoting one begins a rolling deployment."
slug: release
url: /reference/primitives/app/release
---
# Release

A Release is the atomic unit of deployment consisting of a [Build](/reference/primitives/app/build) and a set of
[Environment Variables](/configuration/environment).

A Release is created every time you create a new [Build](/reference/primitives/app/build) or
change the [App](/reference/primitives/app)'s [Environment](/configuration/environment).

Promoting a Release will begin a [rolling deployment](/deployment/rolling-updates) that will continue
until the new Release is active on all [Processes](/reference/primitives/app/process) or
has been completely rolled back.

## Command Line Interface

### Creating a Release

#### On Build Creation
```bash
    $ convox build -a myapp
    Packaging source... OK
    Uploading source... OK
    Starting build... OK
    ...
    Build:   BABCDEFGHI
    Release: RBCDEFGHIJ
```
#### On Environment Change
```bash
    $ convox env set FOO=bar -a myapp
    Setting FOO... OK
    Release: RCDEFGHIJK
```
### Listing Releases
```bash
    $ convox releases -a myapp
    ID          STATUS  BUILD       CREATED        DESCRIPTION
    RCDEFGHIJK          BABCDEFGHI  1 minute ago   env add:FOO
    RBCDEFGHIJ  active  BABCDEFGHI  5 minutes ago  build 0a1b2c3d4e5f my commit message
```
### Getting Information about a Release
```bash
    $ convox releases info RCDEFGHIJK -a myapp
    Id           RCDEFGHIJK
    Build        BABCDEFGHI
    Created      2026-01-15T14:30:00Z
    Description  env add:FOO
    Env          FOO=bar
```
### Creating a Custom Release

The `convox releases create-from` command allows you to create a new release by combining the build from one release with the environment variables from another release. This provides flexibility in managing deployments by letting you mix and match builds and environments from different releases.

The `create-from` command is useful for pairing a known-good build with a newer environment, or the reverse. Both source Releases must belong to the App the command targets, so it cannot copy a Release from one App to another.

#### Basic Usage
Create a new release using build from one release and environment from another:
```bash
    $ convox releases create-from --build-from=RABCDEFGHI --env-from=RCDEFGHIJK -a myapp
    Using build from release: RABCDEFGHI
    Using env from release: RCDEFGHIJK
    Created release: RDEFGHIJKL
    OK
```

#### With Auto-Promotion
Create and automatically promote the new release:
```bash
    $ convox releases create-from --build-from=RABCDEFGHI --env-from=RCDEFGHIJK -a myapp --promote
    Using build from release: RABCDEFGHI
    Using env from release: RCDEFGHIJK
    Created release: RDEFGHIJKL
    Promoting RDEFGHIJKL...
    ...
    OK
```

#### Using Active Release Components
Use the currently active release's build with environment from a specific release:
```bash
    $ convox releases create-from --use-active-release-build --env-from=RCDEFGHIJK -a myapp
    Using build from release: RBCDEFGHIJ
    Using env from release: RCDEFGHIJK
    Created release: RDEFGHIJKL
    OK
```

Use the currently active release's environment with build from a specific release:
```bash
    $ convox releases create-from --build-from=RABCDEFGHI --use-active-release-env -a myapp
    Using build from release: RABCDEFGHI
    Using env from release: RBCDEFGHIJ
    Created release: RDEFGHIJKL
    OK
```

Each command needs one build source (`--build-from` or `--use-active-release-build`) and one environment source (`--env-from` or `--use-active-release-env`). Without one the command fails with `must specify either --build-from or --use-active-release-build` or `must specify either --env-from or --use-active-release-env`.

#### Available Flags for create-from

| Flag | Description |
|------|-------------|
| `--app` / `-a` | Specify the target application |
| `--build-from` | Release ID to use as the build source |
| `--env-from` | Release ID to use as the environment source |
| `--promote` | Automatically promote the new release after creation |
| `--rack` / `-r` | Specify the target rack |
| `--use-active-release-build` | Use the currently active release's build |
| `--use-active-release-env` | Use the currently active release's environment |

#### Common Use Cases

- **Rollback with updated environment**: Use a previous stable build with current environment variables
- **Environment reuse**: Apply the environment of one Release of the App to the build of another
- **Selective updates**: Update only the build or only the environment without affecting the other
- **Release composition**: Create custom release combinations for testing or deployment strategies

#### Example Workflow

1. List available releases to identify source releases:
```bash
    $ convox releases -a myapp
    ID          STATUS  BUILD       CREATED        DESCRIPTION
    RCDEFGHIJK          BABCDEFGHI  1 minute ago   env add:FOO
    RBCDEFGHIJ  active  BABCDEFGHI  5 minutes ago  build 0a1b2c3d4e5f
    RABCDEFGHI          AABCDEFGHI  1 hour ago     build 1b2c3d4e5f60
```

2. Create a new release combining specific build and environment:
```bash
    $ convox releases create-from --build-from=RABCDEFGHI --env-from=RCDEFGHIJK -a myapp
    Using build from release: RABCDEFGHI
    Using env from release: RCDEFGHIJK
    Created release: RDEFGHIJKL
    OK
```

3. Verify the new release was created:
```bash
    $ convox releases -a myapp
    ID          STATUS  BUILD       CREATED        DESCRIPTION
    RDEFGHIJKL          AABCDEFGHI  5 seconds ago  Created from build release: RABCDEFGHI and environment release: RCDEFGHIJK
    RCDEFGHIJK          BABCDEFGHI  2 minutes ago  env add:FOO
    RBCDEFGHIJ  active  BABCDEFGHI  6 minutes ago  build 0a1b2c3d4e5f
    RABCDEFGHI          AABCDEFGHI  1 hour ago     build 1b2c3d4e5f60
```

4. Promote if not using the `--promote` flag:
```bash
    $ convox releases promote RDEFGHIJKL -a myapp
```

### Promoting a Release
```bash
    $ convox releases promote RCDEFGHIJK -a myapp
    Promoting RCDEFGHIJK...
    2026-01-15T14:30:49Z system/k8s/atom/app Status: Running => Pending
    2026-01-15T14:30:51Z system/k8s/web Scaled up replica set web-745f845dc to 1
    2026-01-15T14:30:51Z system/k8s/web-745f845dc Created pod: web-745f845dc-rzl2q
    2026-01-15T14:30:51Z system/k8s/web-745f845dc-rzl2q Successfully assigned convox-myapp/web-745f845dc-rzl2q to instance-0a1b2c3d4e5f
    2026-01-15T14:30:51Z system/k8s/web-745f845dc-rzl2q Pulling image "registry.host/convox/myapp:web.BABCDEFGHI"
    2026-01-15T14:30:53Z system/k8s/atom/app Status: Pending => Updating
    2026-01-15T14:30:55Z system/k8s/web-745f845dc-rzl2q Successfully pulled image "registry.host/convox/myapp:web.BABCDEFGHI"
    2026-01-15T14:30:56Z system/k8s/web-745f845dc-rzl2q Created container main
    2026-01-15T14:30:56Z system/k8s/web-745f845dc-rzl2q Started container main
    OK
```
### Getting the Manifest for a Release
```bash
    $ convox releases manifest RCDEFGHIJK -a myapp
    services:
      web:
        build: .
        command: bin/web
        port: 5000
```
### Rolling Back to a Previous Release
```bash
    $ convox releases rollback RBCDEFGHIJ -a myapp
    Rolling back to RBCDEFGHIJ... OK, RDEFGHIJKL
    Promoting RDEFGHIJKL...
    2026-01-15T14:30:49Z system/k8s/atom/app Status: Running => Pending
    2026-01-15T14:30:51Z system/k8s/web Scaled up replica set web-32f41a279 to 1
    2026-01-15T14:30:51Z system/k8s/web-32f41a279 Created pod: web-32f41a279-rzl2q
    2026-01-15T14:30:51Z system/k8s/web-32f41a279-rzl2q Successfully assigned convox-myapp/web-32f41a279-rzl2q to instance-0a1b2c3d4e5f
    2026-01-15T14:30:51Z system/k8s/web-32f41a279-rzl2q Pulling image "registry.host/convox/myapp:web.BABCDEFGHI"
    2026-01-15T14:30:53Z system/k8s/atom/app Status: Pending => Updating
    2026-01-15T14:30:55Z system/k8s/web-32f41a279-rzl2q Successfully pulled image "registry.host/convox/myapp:web.BABCDEFGHI"
    2026-01-15T14:30:56Z system/k8s/web-32f41a279-rzl2q Created container main
    2026-01-15T14:30:56Z system/k8s/web-745f845dc-rzl2q Started container main
    OK
```
> Rolling back to a previous Release makes a copy of that Release and promotes the copy.