---
title: "Snapshots and Warm Pools"
description: "Save Convox Sandbox images and files as snapshots, build images on your Racks, and keep sandboxes started in warm pools so creates return at once."
slug: snapshots-and-warm-pools
url: /sandboxes/snapshots-and-warm-pools
---

# Snapshots and Warm Pools

A snapshot is a named starting point for new sandboxes: an image, or an image plus the files of a sandbox's home directory. A warm pool keeps sandboxes from one snapshot started on a target, so a create that matches the pool gets a running sandbox without waiting for a pod.

Snapshots and warm pools belong to the organization, not to the deploy key that created them.

## Snapshots

| Kind | `kind` | Made by | Starts a sandbox with |
|------|--------|---------|-----------------------|
| Built-in | `image` | Convox (`convox-python`, `convox-node`, ...) | a built-in image. See [Sandbox Images](/sandboxes/images) |
| Registered image | `image` | `POST /apis/v1/snapshots` with a registry image | that image, pulled as is |
| Built image | `image` | a Dockerfile build on a target | the image built from it on the sandbox's target |
| File system | `fs` | a snapshot of a started sandbox | the source sandbox's image, with its home directory's files |

A snapshot name is 1 to 63 letters, digits, `.`, `_` or `-`, unique in the organization (409 `snapshot_name_taken`). Names starting with `convox-` are reserved for the built-in snapshots. Every call that takes a snapshot ID also takes its name.

### Registering an Image

A registered snapshot names a registry image with a pinned tag or digest. It is `active` at once and needs no build:

```python
from convox_sandbox import Convox, CreateSnapshotParams

cx = Convox()
cx.snapshot.create(CreateSnapshotParams(name="py312-slim", image="docker.io/library/python:3.12-slim-bookworm"))
```

```bash
$ curl -s -X POST https://console.convox.com/apis/v1/snapshots \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" -H "Content-Type: application/json" \
    -H "Idempotency-Key: $(uuidgen)" \
    -d '{"name":"py312-slim","image":"docker.io/library/python:3.12-slim-bookworm"}'
```

Sandboxes from a registered image run the sandbox agent only when the image is one of the built-in images in `docker.io/convox/sandbox`. To add the agent to another image, build it.

### Building an Image

A built snapshot is a Dockerfile and its files, built on a target. In Python, describe the image with `Image` and the SDK uploads it and waits for the build:

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams, CreateSnapshotParams, Image

image = Image.base("docker.io/convox/sandbox:python-3.12-0.3.2").pip_install("numpy", "pandas")
cx = Convox()
cx.snapshot.create(CreateSnapshotParams(name="data-tools", image=image), on_logs=print)
sandbox = cx.create(CreateSandboxFromSnapshotParams(snapshot="data-tools"))
```

The SDK adds the sandbox agent to every `Image` as a final layer. `cx.create(CreateSandboxFromImageParams(image=image))` builds an `Image` the first time it is used and caches it as a snapshot named `img-` followed by a hash of its contents, so later creates from the same `Image` skip the build. See [Sandbox Images](/sandboxes/images#custom-images) for what an image needs.

Through the API, send a gzipped tar with a `Dockerfile` at its root:

```bash
$ tar czf context.tgz Dockerfile requirements.txt
$ curl -s -X POST "https://console.convox.com/apis/v1/snapshots/build?name=data-tools&agent=true&target=$RACK_ID" \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" -H "Content-Type: application/gzip" \
    --data-binary @context.tgz
```

`agent=true` needs a Dockerfile that ends with the agent's layer; see [Sandbox Images](/sandboxes/images#with-the-agent). Leave it out for an image without the agent.

| Query parameter | Effect |
|-----------------|--------|
| `name` | The snapshot name. Required |
| `target` | The Rack to build on first. Chosen like a sandbox create's target when omitted |
| `agent` | `true` when the image carries the sandbox agent at `/opt/convox/bin/sandboxd`. Sandboxes from the snapshot then run it |

| Build context rule | Limit |
|--------------------|-------|
| Format | a gzipped tar with a `Dockerfile` at its root |
| Size | 100 MiB of files (413 `context_too_large`, or 400 `invalid_context`) |
| `Dockerfile` | at most 1 MiB |
| Entries | files, directories and symlinks, with relative paths only |
| `convox.yml` | ignored; the build uses its own |

The build runs as a Build of the App `convox-snapshots` on the target Rack, and `convox builds -a convox-snapshots -r rackName` lists it. The snapshot is `building` until the first target's build ends, then `active` or `error` with `error_reason`. Each target builds the snapshot the first time a sandbox or warm pool there uses it; a sandbox waiting for that build stays `creating` with an empty `image`. `targets` in the snapshot lists each target's build, image and state. A build that runs longer than 45 minutes fails.

Install packages in the image rather than at run time. A sandbox with `network_block_all` or a `network_allow_list` of CIDRs cannot reach package registries, one with a domain allow-list reaches only the registries on its list (see [Package Registries](/sandboxes/secrets#package-registries)), and anything installed outside the home directory is gone after a stop.

### Build Logs

`GET /apis/v1/snapshots/{id}/logs` streams a build's output until the build ends. `target` picks a target's build; the default is the target the snapshot was first built on. The call waits up to a minute for the build to start, then answers 409 `build_not_started`. Snapshots that were not built answer 400 `no_build`.

```python
cx.snapshot.follow_logs("data-tools", print)
```

```bash
$ curl -sN https://console.convox.com/apis/v1/snapshots/data-tools/logs \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY"
```

### Snapshotting a Sandbox

A file-system snapshot saves a started sandbox's home directory. New sandboxes from it start on the same image, with those files copied into their home directory on their first start:

```python
sandbox.snapshot_fs("trained-model")
clone = cx.create(CreateSandboxFromSnapshotParams(snapshot="trained-model"))
```

```bash
$ curl -s -X POST https://console.convox.com/apis/v1/sandboxes/review-42/snapshot \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" -H "Content-Type: application/json" \
    -H "Idempotency-Key: $(uuidgen)" -d '{"name":"trained-model"}'
```

| Fact | Detail |
|------|--------|
| Source | a `started` sandbox; any other state answers 409 `sandbox_not_started` |
| Saved | the home directory. System packages and files elsewhere are not saved |
| Stored | in the object storage of the source sandbox's Rack. A sandbox on another target fetches the files from that Rack |
| Image | the source sandbox's image. When that image came from a built snapshot, a new target builds it first |
| Warm pools | cannot use file-system snapshots |

### Creating a Sandbox from a Snapshot

```python
sandbox = cx.create(CreateSandboxFromSnapshotParams(snapshot="data-tools"), timeout=600)
```

```javascript
const sandbox = await cx.create({ snapshot: "data-tools" }, { timeout: 600 });
```

A snapshot that is still `building` answers 409 `snapshot_not_ready`, and one in `error` answers 409 `snapshot_failed`. `image` and `snapshot` cannot both be set. The sandbox's `snapshot` field keeps the ID of the organization snapshot it was made from.

### Listing and Deleting Snapshots

```python
for snap in cx.snapshot.list():
    print(snap.name, snap.kind, snap.state, snap.builtin)
cx.snapshot.delete("data-tools")
```

`GET /apis/v1/snapshots` lists the built-in snapshots, then the organization's. `DELETE /apis/v1/snapshots/{id}` removes the build context or saved files from every target that holds a copy, and the snapshot. Images already built stay in the Racks' registries, and sandboxes made from the snapshot keep running. A sandbox from a file-system snapshot copies the files on its first start, so delete the snapshot only after those sandboxes have started. Built-in snapshots cannot be deleted (400 `builtin_snapshot`).

The JavaScript SDK has no snapshot methods. Use the API, or pass `snapshot` to `create`.

## Warm Pools

A warm pool keeps `min` sandboxes started and unclaimed on one target, for one snapshot and one size. A create that matches the pool gets one of them, already `started`, and the pool starts a replacement in the background.

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams, CreateWarmPoolParams

cx = Convox()
pool = cx.warm_pools.create(CreateWarmPoolParams(snapshot="convox-python", min=2))

sandbox = cx.create(CreateSandboxFromSnapshotParams(snapshot="convox-python"))
```

```bash
$ curl -s -X POST https://console.convox.com/apis/v1/warm-pools \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" -H "Content-Type: application/json" \
    -H "Idempotency-Key: $(uuidgen)" \
    -d '{"snapshot":"convox-python","min":2}'
```

| Field | Default | Accepted values | Effect |
|-------|---------|-----------------|--------|
| `target` | chosen like a sandbox create's target | a Rack ID | The target the pool fills |
| `snapshot` | none | an image snapshot, built-in or the organization's | The snapshot kept warm. None keeps the default image warm |
| `resources` | 1 vCPU, 1 GiB, 3 GiB | as for a sandbox create; `gpu` above `0` is refused | The size kept warm |
| `min` | `0` | `0` or more | Sandboxes kept started or starting |
| `max` | `min` | at least `1`, and at least `min` | The most the pool keeps; extra unclaimed sandboxes are removed, oldest first |
| `max_age_minutes` | `1440` | `10` or more | Unclaimed sandboxes older than this are replaced |

The pool reports `warm` (started and ready) and `warming` (starting) counts, and `last_error` when it is below `min`, for example while its snapshot builds on the target. A pool for a built snapshot that is not yet built on its target starts that build.

### Which Creates a Pool Serves

A create is served from a pool when all of these hold:

| Create | Must be |
|--------|---------|
| `target` | the pool's target |
| `snapshot` | the pool's snapshot, or none for a pool without one. A pool for `convox-python` does not serve a create that names no snapshot |
| `resources` | exactly the pool's `cpu`, `memory` and `disk` |
| `image`, `env_vars`, `network_block_all`, `network_allow_list`, `otel_endpoint_override`, `secrets`, `domain_allow_list` | not set |

`name`, `labels` and the timers from the create are applied to the claimed sandbox, and its `created_at` is the claim time. A create that matches no pool, or finds no warm sandbox, starts one the usual way. Creates from the JavaScript SDK and the API are served the same way.

A claimed sandbox has no persistent volume until it is stopped and started once: the first stop saves its home directory to the Rack's object storage, and the next start restores it into a new volume.

### Managing Pools

```python
cx.warm_pools.update(pool.id, min=4, max=6)
for p in cx.warm_pools.list():
    print(p.id, p.snapshot, p.warm, p.warming, p.last_error)
cx.warm_pools.delete(pool.id)
```

| Call | API | Effect |
|------|-----|--------|
| Create | `POST /apis/v1/warm-pools` | Starts filling in the background |
| List, describe | `GET /apis/v1/warm-pools[/{id}]` | Includes the `warm` and `warming` counts |
| Update | `PUT /apis/v1/warm-pools/{id}` | Changes `min`, `max` and `max_age_minutes`, then fills or trims the pool |
| Delete | `DELETE /apis/v1/warm-pools/{id}` | Stops the unclaimed sandboxes. Claimed sandboxes are not affected |

| Limit | Value | Error |
|-------|-------|-------|
| Pools for one target, snapshot and size | 1 | 409 `warm_pool_exists`; update the existing pool |
| Sum of `max` over the organization's pools | 10 | 409 `warm_limit` |

Unclaimed sandboxes are not in the sandbox list and do not count toward the organization's 10 active sandboxes until a create claims them.

The JavaScript SDK has no warm pool methods. Use the Python SDK or the API.

### Cost of a Warm Pool

Warm sandboxes are pods with the pool's CPU and memory, kept running on the target Rack until a create claims them. The Rack keeps nodes for them like any running sandbox, and on a Rack with Karpenter a node that runs a warm sandbox is not consolidated until the sandbox ends. With the default `max_age_minutes`, each unclaimed sandbox is also replaced once a day. [Usage](/sandboxes/lifecycle#usage) reported by the Sandbox API counts a warm sandbox only from the moment a create claims it, while the nodes cost from the moment the pool starts it.

Size `min` to the creates you need served without waiting, and set it to `0` to empty a pool without deleting it.

## See Also

- [Sandboxes](/sandboxes)
- [Sandbox Lifecycle](/sandboxes/lifecycle)
- [Sandbox Images](/sandboxes/images)
- [Running Code in Sandboxes](/sandboxes/running-code)
- [Sandbox Lifetime on Karpenter Nodes](/configuration/rack-parameters/aws/additional_karpenter_nodepools_config#sandbox-lifetime-on-karpenter-nodes)
