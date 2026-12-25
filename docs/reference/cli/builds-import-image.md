---
title: "builds import-image"
description: "The convox builds import-image command imports a prebuilt container image into a new Build, pulling it from a source registry and creating a Release."
slug: builds-import-image
url: /reference/cli/builds-import-image
---
# builds import-image

Import a prebuilt container image into a new Build. The Rack pulls the image from the source registry (using [skopeo](https://github.com/containers/skopeo)) and pushes it to the Rack's internal registry. A Release is created automatically on success.

This command requires a `convox.yml` manifest to define the App's Services. By default it reads `convox.yml` from the current directory.

On a Rack with [build_registry_scope](/configuration/rack-parameters/aws/build_registry_scope) set to `app` (Rack version 3.26.3 or later), a source image in another App's repository of the Rack registry is refused. So is a Service `image` in the manifest that names one. The error names the Build or the Service:

```text
build BABCDEFGHIJ: image <image> belongs to another app, which is not allowed while build_registry_scope=app
```

When the source image is a multi-architecture index, the platform the Rack copies depends on the Rack and the App. The first matching row applies:

| Rack and App | Platform copied |
|--------------|-----------------|
| AWS Rack with Karpenter enabled that builds multi-architecture images, or, from Rack version `3.25.9`, whose `node_type` (or `build_node_type` with `build_node_enabled=true`) is a different architecture from `karpenter_arch` | Every platform the index publishes, whatever [`BuildArch`](/configuration/app-parameters/aws/BuildArch) is |
| App with `BuildArch` set, on Rack version `3.25.12` or later | `linux/<BuildArch>` |
| Any other App | The architecture of the node running the Rack API |

A source image published for a single platform is copied as it is, whatever `BuildArch` is, and its Processes fail with an exec format error on nodes of another architecture. A multi-architecture source that does not publish the `BuildArch` platform fails the import. An invalid `BuildArch` value fails the import before any image is copied, with `invalid BuildArch: x86, must be amd64 or arm64`. See [Architecture Selection and Mixed-Architecture Racks](/configuration/scaling/karpenter#architecture-selection-and-mixed-architecture-racks).

### Usage
```bash
    convox builds import-image <source-image>
```

### Flags

| Flag | Short | Description |
| ---- | ----- | ----------- |
| `--rack` | `-r` | Rack name |
| `--app` | `-a` | App name |
| `--manifest` | `-m` | Path to convox.yml manifest (default: `convox.yml`) |
| `--src-creds-user` | | Source registry username |
| `--src-creds-pass` | | Source registry password (deprecated; use `--src-creds-pass-env` or `--src-creds-pass-stdin`) |
| `--src-creds-pass-env` | | Read source registry password from the named environment variable |
| `--src-creds-pass-stdin` | | Read source registry password from stdin (single line) |

Only one of `--src-creds-pass`, `--src-creds-pass-env`, or `--src-creds-pass-stdin` may be specified. The `--src-creds-pass` flag is deprecated because it exposes credentials in process listings. It still works and prints a warning; use `--src-creds-pass-env` or `--src-creds-pass-stdin` instead.

### Examples

Import a public image:
```bash
    $ convox builds import-image registry.example.com/myapp:v1.2.3 -a myapp
    Creating build... OK, BABCDEFGHIJ
    Relaying image registry.example.com/myapp:v1.2.3... OK
    Waiting for import to complete... OK
    Creating release... OK, RABCDEFGHIJ
    Build:   BABCDEFGHIJ
    Release: RABCDEFGHIJ
```

Import from a private registry using an environment variable for credentials:
```bash
    $ export REGISTRY_PASS=my-secret-token
    $ convox builds import-image registry.example.com/myapp:v1.2.3 -a myapp \
        --src-creds-user myuser \
        --src-creds-pass-env REGISTRY_PASS
    Creating build... OK, BABCDEFGHIJ
    Relaying image registry.example.com/myapp:v1.2.3... OK
    Waiting for import to complete... OK
    Creating release... OK, RABCDEFGHIJ
    Build:   BABCDEFGHIJ
    Release: RABCDEFGHIJ
```

Import from a private registry using stdin for credentials:
```bash
    $ echo "$REGISTRY_PASS" | convox builds import-image registry.example.com/myapp:v1.2.3 -a myapp \
        --src-creds-user myuser \
        --src-creds-pass-stdin
```

Use a custom manifest path:
```bash
    $ convox builds import-image registry.example.com/myapp:v1.2.3 -a myapp -m deploy/convox.yml
```

## See Also

- [builds](/reference/cli/builds) for listing, exporting, and inspecting Builds
- [Build](/reference/primitives/app/build) for Build concepts and build arguments
- [deploy](/reference/cli/deploy) for building and promoting in one step
- [registries](/reference/cli/registries) for managing external registry credentials
