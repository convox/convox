---
title: "Sandbox Images"
description: "The built-in Convox Sandbox images and their toolchains, how to pick one, and how to run your own image with or without the sandbox agent."
slug: sandbox-images
url: /sandboxes/images
---

# Sandbox Images

Every sandbox runs a container image. Convox publishes built-in images for common languages, each available as a built-in snapshot, and a sandbox can also run any image you name or build.

A create that names no image and no snapshot runs `docker.io/convox/sandbox:python-3.12-0.3.2`, the image of the `convox-python` snapshot.

## Built-in Images

The built-in images are `docker.io/convox/sandbox:<variant>-0.3.2`, built for `amd64` and `arm64`. Name one by its snapshot:

| Snapshot | Variant | Toolchain | Also covers |
|----------|---------|-----------|-------------|
| `convox-python` | `python-3.12` | Python 3.12, pip, venv | |
| `convox-node` | `node-22` | Node 22, npm, Debian's Python 3.11 | JavaScript, TypeScript |
| `convox-base` | `base` | Debian's Python 3.11 | a base for your own image |
| `convox-go` | `go-1.25` | Go 1.25 (`GOPATH=~/go`) | |
| `convox-java` | `java-21` | Temurin JDK 21, Maven, Gradle 8 | Kotlin, Scala, Groovy through Gradle or Maven |
| `convox-dotnet` | `dotnet-8` | .NET SDK 8 | C#, F# |
| `convox-rust` | `rust` | Rust stable, cargo | |
| `convox-ruby` | `ruby-3.3` | Ruby 3.3, gem, bundler | |
| `convox-php` | `php-8.2` | PHP 8.2, composer | |
| `convox-cpp` | `cpp` | gcc, g++, clang, cmake, ninja, gdb, valgrind, lldb | C, C++ |
| `convox-elixir` | `elixir-1.17` | Elixir 1.17, Erlang/OTP 27, mix | Erlang |
| `convox-dart` | `dart-3` | Dart 3 | |
| `convox-r` | `r-4` | R 4 from CRAN, Rscript | |
| `convox-universal` | `universal` | every toolchain above, plus pnpm and yarn | agents that learn the language at run time |

Python:

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams, Resources

cx = Convox()
sandbox = cx.create(
    CreateSandboxFromSnapshotParams(snapshot="convox-go", resources=Resources(cpu=2, memory=4, disk=10)),
    timeout=300,
)
print(sandbox.process.exec("go version").result)
```

JavaScript:

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox();
const sandbox = await cx.create({ snapshot: "convox-go", resources: { cpu: 2, memory: 4, disk: 10 } }, { timeout: 300 });
console.log((await sandbox.process.executeCommand("go version")).result);
```

A built-in image can also be named directly with `image`, by its full tag. Sandboxes from images in `docker.io/convox/sandbox` run the sandbox agent either way.

### What Every Built-in Image Has

| Item | Detail |
|------|--------|
| OS | Debian bookworm |
| User | `convox`, uid and gid 1000, with passwordless `sudo`. Home and working directory `/home/convox` |
| Python | `python3`, a `python` alias, `pip` and `venv`. `pip install` as `convox` installs into `~/.local`, which is on `PATH` |
| Tools | `bash`, coreutils, `curl`, findutils, `git`, `grep`, `gzip`, `less`, `openssh-server`, `procps`, `rsync`, `sudo`, `tar`, `unzip`, `xz-utils`, CA certificates |
| Agent | `sandboxd` at `/opt/convox/bin/sandboxd`, the sandbox's main process |

The language images (every variant except `base`, `python-3.12` and `node-22`) also have:

| Item | Detail |
|------|--------|
| Python | Python 3 with `uv` |
| Build tools | gcc, g++ and make, `pkg-config` and common development libraries, for native extensions in pip, npm, gem and others |
| Utilities | `jq`, `zip`, `sqlite3` |
| `mise` | Installs other languages and versions without `sudo`: `mise use -g node@22`, `mise use -g zig` |

Package installs work as `convox` without `sudo`:

| Tool | Installs into |
|------|---------------|
| `pip install` | `~/.local` |
| `gem install` | `~/.gem` |
| `cargo install` | `/usr/local/cargo`, owned by `convox`. It is outside the home directory, so a stop loses it |
| R `install.packages()` | `~/.local/lib/R` |
| `go install` | `~/go` |

Packages installed into the home directory survive a stop and a start. Packages installed elsewhere, such as with `sudo apt-get install`, do not; build them into an image instead.

## Choosing an Image

| Case | Use |
|------|-----|
| The agent works in one language | That language's snapshot. Language images share their common layers, so a node that pulled one downloads only the toolchain of the next |
| The language is known only at run time | `convox-universal`. It is the largest image, about 7 GB, so the first sandbox on each node waits for a long pull. A [warm pool](/sandboxes/snapshots-and-warm-pools#warm-pools) avoids that wait |
| A language or version not listed | `mise` in a language image, or an image of your own |

JVM, .NET and Rust builds need more than the default 1 vCPU, 1 GiB and 3 GiB: start at 2 vCPU, 4 GiB of memory and 10 GiB of disk. Image layers do not count against `disk`; build output and package caches do.

### The `language` Field

`language` on a create (`python`, `javascript` or `typescript`) tells the SDK which interpreter `code_run` uses: `python3`, or `node` for JavaScript and TypeScript. It does not choose an image. Pair `javascript` or `typescript` with `convox-node` or `convox-universal`, the images that have `node`. See [Running Code in Sandboxes](/sandboxes/running-code#code-runs).

## Custom Images

A sandbox can run an image of your own in three ways:

| Way | How | Sandbox agent |
|-----|-----|---------------|
| Name the image on create | `image` set to a pinned tag or digest | only for images in `docker.io/convox/sandbox` |
| Register it as a snapshot | `POST /apis/v1/snapshots` with the image | only for images in `docker.io/convox/sandbox` |
| Build it as a snapshot | the Python SDK's `Image`, or `POST /apis/v1/snapshots/build?agent=true` | yes |

Image references need a pinned tag or a digest. `latest`, `stable` and `lts` are refused with `invalid_image`, and so is a reference with no tag. The target Rack's nodes pull the image.

### Without the Agent

Any image that has `/bin/sh` can run as a sandbox:

```python
from convox_sandbox import Convox, CreateSandboxFromImageParams

cx = Convox()
sandbox = cx.create(CreateSandboxFromImageParams(image="docker.io/library/golang:1.25-bookworm"), timeout=300)
```

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox();
const sandbox = await cx.create({ image: "docker.io/library/golang:1.25-bookworm" }, { timeout: 300 });
```

| Works | Needs the agent (400 `requires_sandbox_agent`) |
|-------|------------------------------------------------|
| Commands, code runs, the file calls | Sessions, terminals (including the Console terminal), git, metrics, SSH, secrets and domain allow-lists |

Commands and file calls run through shell commands in the image. They need `base64`, `sleep`, `timeout`, `stat`, `head`, `grep`, `find` and `tar`; a call that needs a missing tool answers 422 `image_missing_tools` with its name. `tar` also saves the home directory when a sandbox without a volume stops.

### With the Agent

The Python SDK builds an image with the agent from a short description:

```python
from convox_sandbox import Convox, CreateSandboxFromImageParams, Image

image = (
    Image.base("docker.io/convox/sandbox:python-3.12-0.3.2")
    .pip_install("numpy", "pandas")
    .run_commands("mkdir -p /home/convox/data")
)
cx = Convox()
sandbox = cx.create(CreateSandboxFromImageParams(image=image), timeout=900)
```

| Method | Effect |
|--------|--------|
| `Image.base(image)` | Starts from any image |
| `Image.debian_slim(python_version)` | Starts from Debian slim with Python `3.10` to `3.13`, pip, git and curl |
| `Image.from_dockerfile(path)` | Starts from a Dockerfile, with the local files its `COPY` and `ADD` lines name |
| `pip_install(...)`, `pip_install_from_requirements(path)` | Installs Python packages |
| `run_commands(...)` | Runs shell commands while building |
| `env({...})`, `workdir(path)` | Sets environment variables or the working directory |
| `add_local_file(src, dest)`, `add_local_dir(src, dest)` | Copies local files into the image |
| `entrypoint([...])` | Sets the `ENTRYPOINT`; `[]` clears the base image's |

The first create on a target builds the image there and caches it as a snapshot; later creates from the same `Image` reuse it. `print(image.dockerfile())` shows the Dockerfile the target builds.

To build through the API, end the Dockerfile with the agent's layer and pass `agent=true`. See [Building an Image](/sandboxes/snapshots-and-warm-pools#building-an-image):

```dockerfile
FROM docker.io/library/node:22-bookworm
RUN usermod -l convox -d /home/convox -m node && groupmod -n convox node
RUN npm install -g typescript
COPY --from=convox/sandbox:sandboxd-0.3.2 /sandboxd /opt/convox/bin/sandboxd
USER convox
WORKDIR /home/convox
```

| Requirement | Why |
|-------------|-----|
| `/bin/sh` and `tar` | Commands run through `/bin/sh`. `tar` saves the home directory of a sandbox without a volume when it stops |
| An `ENTRYPOINT` that ends with `exec "$@"`, or none | The sandbox replaces `CMD` with `sandboxd init`, and an `ENTRYPOINT` receives that command as its arguments. Clear a base image's entrypoint with `.entrypoint([])` |
| A user whose home is `/home/convox`, as in the built-in images | A sandbox's persistent volume is mounted at `/home/convox`, and a sandbox without a volume saves `$HOME` when it stops |
| `openssh-server` | SSH access. See [SSH and Terminal](/sandboxes/ssh-and-terminal) |
| `git` | The git calls |

## Important Considerations

- The built-in image version is part of the tag, and a sandbox keeps the image it was created with through every stop and start. Existing sandboxes do not move to a newer image version.
- The first sandbox on a node waits for its image to be pulled. Raise the SDK's create `timeout` for large images, or keep a warm pool.
- A sandbox with `network_block_all` or a `network_allow_list` of CIDRs cannot reach package registries, so install packages in the image. A sandbox with a domain allow-list reaches the registries on its list. See [Package Registries](/sandboxes/secrets#package-registries).

## See Also

- [Sandboxes](/sandboxes)
- [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools)
- [Running Code in Sandboxes](/sandboxes/running-code)
- [Sandbox Lifecycle](/sandboxes/lifecycle)
- [Secrets and Domain Allow-Lists](/sandboxes/secrets)
