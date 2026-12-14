---
title: "Sandbox Lifecycle"
description: "Create Convox Sandboxes with an image, resources, labels, timers and egress limits, then start, stop, archive and delete them."
slug: sandbox-lifecycle
url: /sandboxes/lifecycle
---

# Sandbox Lifecycle

A sandbox is created through the Sandbox API, runs on one of your organization's sandbox targets, and moves through a fixed set of states until it is deleted. Its home directory survives a stop and a start, and timers stop, archive and delete it when it is no longer used.

The examples use the Python SDK (`convox-sandbox`) and the JavaScript SDK (`@convox-dev/sandbox`). Both read the deploy key from `CONVOX_DEPLOY_KEY` and the default target from `CONVOX_TARGET`. See [Sandbox Authentication](/sandboxes/authentication) for the key.

## How It Works

A sandbox target is a Rack an organization admin enabled on the Rack's **Settings** page, in the **Sandboxes** card. Sandboxes need Rack version 3.26.2 or later; a create against an older Rack answers 503 `target_unavailable`, or `network_limits_unavailable` when it sets an egress limit, and creates nothing.

Each started sandbox is one Process of the App `convox-sandboxes` on its Rack, created the first time a sandbox runs there:

```bash
$ convox ps -a convox-sandboxes -r rackName
ID                      SERVICE  STATUS   RELEASE  STARTED         COMMAND
sbx-d1e3c7eedfc6-4th6m  sbx      running           17 seconds ago  /opt/convox/bin/sandboxd init
```

Sandboxes are created from code. The Console's **Sandboxes** page lists them, shows their state, target and resources, and can stop and delete them.

## Creating a Sandbox

Python:

```python
from convox_sandbox import Convox, CreateSandboxFromSnapshotParams, Resources

cx = Convox()
sandbox = cx.create(
    CreateSandboxFromSnapshotParams(
        name="review-42",
        snapshot="convox-node",
        language="javascript",
        resources=Resources(cpu=2, memory=4, disk=10),
        labels={"agent": "reviewer"},
        auto_stop_interval=30,
    ),
    timeout=300,
)
print(sandbox.id, sandbox.state)
```

JavaScript:

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox();
const sandbox = await cx.create(
  {
    name: "review-42",
    snapshot: "convox-node",
    language: "javascript",
    resources: { cpu: 2, memory: 4, disk: 10 },
    labels: { agent: "reviewer" },
    autoStopInterval: 30,
  },
  { timeout: 300 },
);
console.log(sandbox.id, sandbox.state);
```

The API:

```bash
$ curl -s -X POST https://console.convox.com/apis/v1/sandboxes \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" \
    -H "Idempotency-Key: $(uuidgen)" \
    -H "Content-Type: application/json" \
    -d '{"name":"review-42","snapshot":"convox-node","resources":{"cpu":2,"memory":4,"disk":10}}'
```

The API answers 201 with the sandbox in `creating`, or already `started` when a warm pool served it. The SDKs wait until it is `started`, 60 seconds by default. A create that times out has still made the sandbox: fetch it by name before creating it again. The first sandbox on a node waits for its image to be pulled, so allow more time for large images such as `convox-universal`.

### Create Options

The Python SDK takes these field names. The JavaScript SDK takes them in camelCase (`envVars`, `autoStopInterval`, `networkAllowList`).

| Field | Default | Accepted values | Effect |
|-------|---------|-----------------|--------|
| `name` | the sandbox ID | 1 to 63 letters, digits, `.`, `_` or `-`, starting with a letter or digit | Unique among the organization's sandboxes. Every call that takes a sandbox ID also takes its name |
| `target` | see [Choosing a Target](#choosing-a-target) | a Rack ID from `list_targets()` | The Rack the sandbox runs on |
| `image` | `docker.io/convox/sandbox:python-3.12-0.3.2` | an image with a pinned tag or digest; `latest`, `stable` and `lts` are refused | The container image. Cannot be combined with `snapshot`. See [Sandbox Images](/sandboxes/images) |
| `snapshot` | none | a built-in snapshot (`convox-python`, `convox-node`, ...) or one of the organization's | Starts from a snapshot. See [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools) |
| `language` | `python` | `python`, `javascript`, `typescript` | Tells the SDK which interpreter `code_run` uses. It does not choose an image |
| `resources.cpu` | `1` | `1` to the target's maximum | vCPU |
| `resources.memory` | `1` | `1` to the target's maximum | GiB |
| `resources.disk` | `3` | `1` to the target's maximum | GiB of disk |
| `resources.gpu` | `0` | `0` | A value above `0` is refused with `invalid_resources` |
| `env_vars` | none | names matching `^[A-Za-z_][A-Za-z0-9_]*$` | Environment variables for the first start only. Values are not stored, and a sandbox started again does not have them |
| `labels` | none | at most 64; keys 1 to 128 characters, values up to 256 | Key and value pairs for filtering |
| `auto_stop_interval` | `15` | `0` or more minutes | See [Timers](#timers) |
| `auto_archive_interval` | `10080` (7 days) | `0` or more minutes | See [Timers](#timers) |
| `auto_delete_interval` | `-1` | `-1`, `0` or more minutes | See [Timers](#timers) |
| `ephemeral` | `false` | `true`, `false` | Sets `auto_delete_interval` to `0`: stopping the sandbox deletes it |
| `ttl_minutes` | `0` | `0` or more minutes | See [Timers](#timers) |
| `network_block_all` | `false` | `true`, `false` | No network egress at all. See [Network Egress Limits](#network-egress-limits) |
| `network_allow_list` | none | up to 10 IPv4 CIDRs, separated by commas | Egress only to these networks. See [Network Egress Limits](#network-egress-limits) |
| `otel_endpoint_override` | none | an `http` or `https` URL | Set in the sandbox as `OTEL_EXPORTER_OTLP_ENDPOINT`, with `OTEL_RESOURCE_ATTRIBUTES` carrying `convox.sandbox.id` and `convox.organization.id`. Kept across restarts |
| `secrets` | none | 1 to 50 secret names | See [Secrets and Domain Allow-Lists](/sandboxes/secrets) |
| `domain_allow_list` | none | 1 to 50 domains | See [Secrets and Domain Allow-Lists](/sandboxes/secrets) |

Every sandbox also gets `CONVOX_SANDBOX_ID` and `CONVOX_SANDBOX_DISK_GIB` in its environment.

### Choosing a Target

| `target` in the create | Result |
|------------------------|--------|
| a Rack ID | That Rack. 404 `target_not_found` if the organization has no such Rack, 403 `target_disabled` if sandboxes are not enabled on it |
| omitted, a target is marked **Default target** | The default target |
| omitted, one target is enabled | That target |
| omitted, several targets are enabled | 400 `target_required`, listing the enabled IDs |
| omitted, no target is enabled | 400 `no_target` |

The SDKs send `CONVOX_TARGET` when the create names no target. `list_targets()` in Python and `listTargets()` in JavaScript return each target's ID, name, whether it is enabled, isolation, runtime class, concurrency limit and largest sandbox.

### Resources

A sandbox requests exactly the CPU and memory it is given, with the same values as its limits. `disk` limits the sandbox's ephemeral storage (its writable layer, `/tmp` and other paths outside the home directory) and sizes its persistent volume. A sandbox that writes more than `disk` outside its volume is evicted and moves to `error`.

A target accepts sandboxes up to 4 vCPU, 8 GiB of memory and 10 GiB of disk. An organization admin can raise this on the Rack's **Sandboxes** card, under **Largest sandbox**, up to 16 vCPU, 64 GiB and 100 GiB. A larger request is refused with 400 `invalid_resources`. A sandbox that fits the target's maximum but no node on the Rack stays `creating` until a node with room joins, and moves to `error` if it has not started within 10 minutes.

Under the `gvisor` runtime class, `/tmp` is held in memory and counts against the sandbox's memory limit.

### Runtime Class

A sandbox runs under the runtime class set on its target's **Sandboxes** card when it is created, and keeps it through every stop and start. A create cannot choose one. Sandboxes on a target with a runtime class such as `gvisor` report it in `runtime_class`.

> **Warning:** A runtime class does not isolate a sandbox's network. On a Rack where `network_policy_enable` is not `true`, a sandbox has no network isolation: it can reach other pods, the Rack API and the VPC, and its target reports isolation `none` with or without a runtime class. See [Sandbox Isolation](/sandboxes/isolation) and [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes).

### Persistent Volume

A sandbox created on a Rack gets one persistent volume for its home directory, `/home/convox`. The create has no option for it:

| Property | Value |
|----------|-------|
| Size | the sandbox's `disk` |
| Access mode | `ReadWriteOnce` |
| StorageClass | the Rack's [sandbox_storage_class](/configuration/rack-parameters/aws/sandbox_storage_class), or the cluster's default StorageClass |
| Initial contents | the image's `/home/convox`, copied on the first start |
| Kept | through stops and starts, until the sandbox is archived or deleted |

The sandbox's `volume` field reports whether it has one. A sandbox claimed from a warm pool starts without a volume and gets one at its first start after a stop. A sandbox without a volume saves its home directory to the Rack's object storage when it stops and restores it when it starts.

### Network Egress Limits

`network_block_all` and `network_allow_list` narrow what a sandbox can reach. On a Rack with `network_policy_enable=true`:

| Setting | Egress |
|---------|--------|
| neither | DNS, and the internet except private ranges |
| `network_block_all: true` | none, DNS included. Name lookups time out rather than fail at once |
| `network_allow_list` | DNS and the listed CIDRs only |

A create sets at most one of `network_block_all`, `network_allow_list` and `domain_allow_list`, and `secrets` work only with `domain_allow_list` or with no limit. `network_allow_list` takes at most 10 IPv4 network addresses (`1.1.1.0/24`, not `1.1.1.1/24`). A CIDR inside `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` or `169.254.0.0/16` is refused with `invalid_network`, because sandboxes never reach those ranges.

> **Warning:** Egress limits need a Rack at version 3.26.2 or later with `network_policy_enable=true`. On a Rack without it, a create with a limit is refused with `rack_rejected` (`network egress limits need network_policy_enable on the rack`), and a sandbox created without one has no network isolation at all. See [network_policy_enable](/configuration/rack-parameters/aws/network_policy_enable#sandboxes).

## States

| State | Meaning |
|-------|---------|
| `creating` | The pod is starting, or the sandbox is waiting for its snapshot to build on the target (`image` is empty until it has) |
| `started` | Running. Commands, files and terminals work |
| `stopping` | The home directory is being saved and the pod stopped |
| `stopped` | No pod. The home directory is on the volume, or in the Rack's object storage for a sandbox without a volume |
| `archiving` | The volume's contents are moving to object storage |
| `archived` | No pod and no volume. The home directory is only in object storage |
| `error` | The sandbox did not start, or its pod ended without a stop. `error_reason` says why |
| `destroyed` | Deleted. Only the delete response shows it; later reads answer 404 `sandbox_not_found` |

Allowed transitions:

| From | To |
|------|----|
| `creating` | `started`, `error`, `destroyed` |
| `started` | `stopping`, `error`, `destroyed` |
| `stopping` | `stopped`, `error`, `destroyed` |
| `stopped` | `creating` (start), `archiving`, `destroyed` |
| `archiving` | `archived`, `error`, `destroyed` |
| `archived` | `creating` (start), `destroyed` |
| `error` | `creating` (start), `destroyed` |

## Starting, Stopping, Archiving and Deleting

Python:

```python
sandbox = cx.get("review-42")
sandbox.stop()
sandbox.start(timeout=300)
sandbox.stop()
sandbox.archive()
sandbox.delete()
```

JavaScript:

```javascript
const sandbox = await cx.get("review-42");
await sandbox.stop();
await sandbox.start(300);
await sandbox.delete();
```

The JavaScript SDK has no archive method. Send `POST /apis/v1/sandboxes/{id}/archive` instead.

A sandbox used as a context manager in Python is deleted when the block ends:

```python
with cx.create() as sandbox:
    print(sandbox.process.exec("uname -a").result)
```

| Action | API | From | Result | In another state |
|--------|-----|------|--------|------------------|
| start | `POST /apis/v1/sandboxes/{id}/start` | `stopped`, `archived`, `error` | `creating`, then `started` | `started` or `creating`: 202, nothing changes. `stopping` or `archiving`: 409 `invalid_state` |
| stop | `POST /apis/v1/sandboxes/{id}/stop` | `started` | `stopping`, then `stopped`. A sandbox with `auto_delete_interval` `0` is deleted | `stopping`, `stopped`, `archiving` or `archived`: 202, nothing changes. `creating` or `error`: 409 `invalid_state`; delete it instead |
| archive | `POST /apis/v1/sandboxes/{id}/archive` | `stopped` with a volume | `archiving`, then `archived` | `stopped` without a volume, `archiving` or `archived`: 202, nothing changes. Any other: 409 `invalid_state` |
| delete | `DELETE /apis/v1/sandboxes/{id}` | any | `destroyed`. The pod, the volume and the saved home directory are removed | |

Start, stop and archive answer 202 at once; poll `GET /apis/v1/sandboxes/{id}` for the new state. The SDKs poll for you.

### What a Stop Keeps

A stop keeps the home directory, `/home/convox` in the built-in images. A start runs a new pod from the same image, so packages installed outside the home directory (with `sudo apt-get`, for example) and files under `/tmp` are gone. `env_vars` from the create are not set again. The OTLP endpoint, secrets and egress limits are.

A sandbox in `error` can be started again. A sandbox whose pod ended without a stop (node replaced, Spot interruption, eviction) moves to `error` with `the sandbox pod disappeared`. Started again, a sandbox with a volume keeps its home directory; one without a volume comes back with the files saved at its last stop.

### Start After Archive

Archiving deletes the sandbox's volume, and for a few seconds after it the Rack may still be releasing it. A start in that window answers 503 `volume_busy` with a `Retry-After` header, and the sandbox keeps its state, so the same start can be sent again. The SDKs wait and retry. Starting an archived sandbox restores its home directory into a new volume, which takes longer than starting a stopped one.

## Timers

| Field | Default | Applies to | Effect |
|-------|---------|------------|--------|
| `auto_stop_interval` | `15` | `started` | Stops the sandbox after this many minutes with no activity. `0` disables it |
| `auto_archive_interval` | `10080` | `stopped`, with a volume | Archives the sandbox this many minutes after it stopped. `0` disables it |
| `auto_delete_interval` | `-1` | `stopped`, `archived` | Deletes the sandbox this many minutes after it stopped or was archived. `-1` disables it; `0` deletes it on stop |
| `ttl_minutes` | `0` | `started` | Deletes the sandbox this many minutes after it was created. `0` disables it |

Activity is any command, file, session, terminal, git or metrics call, traffic on a terminal or SSH connection, or a snapshot of the sandbox. It is recorded when a call starts, at most once a minute. A command that runs longer than `auto_stop_interval` with no other calls counts only when it starts, so set a longer interval, or `0`, for long jobs. A timer acts within about a minute of being due.

Change the stop and delete timers on a running sandbox:

```python
sandbox.set_autostop_interval(60)
sandbox.set_auto_delete_interval(1440)
```

```bash
$ curl -s -X PUT https://console.convox.com/apis/v1/sandboxes/review-42/autostop \
    -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" -H "Content-Type: application/json" \
    -d '{"interval":60}'
```

`auto_archive_interval` and `ttl_minutes` are set at create only.

## Labels and Listing

Labels filter the list. Setting labels replaces all of them:

```python
sandbox.set_labels({"agent": "reviewer", "pr": "42"})
for sb in cx.list(labels={"agent": "reviewer"}):
    print(sb.name, sb.state)
```

```javascript
await sandbox.setLabels({ agent: "reviewer", pr: "42" });
for await (const sb of cx.list({ agent: "reviewer" })) {
  console.log(sb.name, sb.state);
}
```

`GET /apis/v1/sandboxes` takes `labels` as a JSON object or as `key=value` pairs separated by commas, and returns pages of 100 (`limit` up to 1000) with a `next_cursor`. The SDKs follow the cursor.

## Idempotency and Retries

These calls take an `Idempotency-Key` header:

| Resource | Calls |
|----------|-------|
| Sandboxes | create, start, stop, archive, delete, snapshot of a sandbox |
| Snapshots | register an image, delete |
| Warm pools | create, delete |
| Secrets | create, delete |
| Webhooks | delete |

A request sent again with the same key returns the first successful response for 24 hours, with the header `Idempotent-Replayed: true`, and does not run again. An error releases the key, so a retry with the same key runs. While the first request is still running, a repeat answers 409 `idempotency_in_progress`. The key covers the deploy key, the method, the path and the request body: the same key with a different body, or on another call, is a separate request.

A webhook create is never replayed, because its response carries the signing secret once. List the organization's webhooks before sending a create again. See [Sandbox Webhooks](/sandboxes/webhooks).

The SDKs send a new key with every create, start, stop, archive and delete, and reuse it on their own retries:

| Response | SDK behavior |
|----------|--------------|
| network error or timeout | Retried |
| 429 `rate_limited`, 503 `volume_busy`, 503 `agent_unavailable` | Retried after `Retry-After` when it is sent |
| 502, 503 or 504 with no error code (an answer from a proxy) | Retried |
| 409 `idempotency_in_progress` | Asks again with the same key after 2, then 4 seconds |
| any other error | Raised at once |

Retries stop after `max_retries` (`maxRetries` in JavaScript), 2 by default. Commands (`exec`, `code_run`, session commands) and other streaming calls are never retried, because a retry could run them twice.

## Limits

| Limit | Value | Answer when exceeded |
|-------|-------|----------------------|
| Active sandboxes per organization (`creating`, `started` and `stopping`, on every target) | 10 | 409 `concurrency_limit` |
| Active sandboxes per Rack | **Maximum concurrent sandboxes** on the Rack's **Sandboxes** card; `0` is no limit | 409 `concurrency_limit` |
| Resources per sandbox | 1 vCPU, 1 GiB memory and 3 GiB disk when the request names none; at most the Rack's **Largest sandbox**, 4 vCPU, 8 GiB and 10 GiB unless raised on the card | 400 `invalid_resources` |
| GPU | A request with `gpu` above `0` is refused | 400 `invalid_resources` |
| Sandbox keys per organization | 3, on every plan, apart from the deploy key limit | the key is not created |
| Toolbox requests per organization (commands, files, sessions, terminals, git, metrics, SSH tunnels) | 1200 a minute | 429 `rate_limited` with `Retry-After` |
| Other API requests per organization (create, get, list, start, stop, archive, delete, labels, timers, targets, usage, SSH access, snapshots, warm pools, webhooks, secrets) | 60 a minute | 429 `rate_limited` with `Retry-After` |

Stopped and archived sandboxes do not count as active. Sandboxes kept warm by a warm pool count once a create claims them.

## Usage

`GET /apis/v1/usage` sums the time the organization's sandboxes ran in a window: the number of sandboxes, vCPU-seconds, and GiB-seconds of memory and of disk, in total and per target. A sandbox's time runs from when it reaches `started`, or a create claims it from a warm pool, until its pod stops. `from` defaults to the start of the current UTC month and `to` to now, both as RFC 3339 times; the window is at most 366 days. The API reports usage only and prices nothing.

```python
from datetime import datetime, timezone

usage = cx.get_usage(from_=datetime(2026, 12, 1, tzinfo=timezone.utc))
print(usage.sandboxes, usage.cpu_seconds, usage.memory_gib_seconds)
for t in usage.by_target:
    print(t.target, t.cpu_seconds)
```

## Errors

Every error has the body `{"error":{"code":"...","message":"...","request_id":"..."}}`. Codes from create and the lifecycle calls:

| Code | Status | Cause |
|------|--------|-------|
| `invalid_name` | 400 | The name does not match the pattern |
| `invalid_image` | 400 | The image has no tag or digest, or uses a floating tag |
| `invalid_request` | 400 | Both `image` and `snapshot`, a negative interval, or an `otel_endpoint_override` that is not an `http` or `https` URL |
| `invalid_resources` | 400 | A resource outside `1` and the target's maximum, or `gpu` above `0` |
| `invalid_labels`, `invalid_env` | 400 | Too many labels, a label too long, or an environment variable name that is not valid |
| `invalid_network` | 400 | A bad CIDR, a private range, more than 10 CIDRs, more than one egress limit, or a CIDR limit with `secrets` |
| `rack_rejected` | 400 | The Rack refused the sandbox; the message is the Rack's. Examples: `pod_security_standard=restricted` with mode `enforce`, a runtime class the Rack does not allow, egress limits without `network_policy_enable`. The sandbox is created and left in `error`; delete it before retrying with the same name |
| `no_target`, `target_required` | 400 | See [Choosing a Target](#choosing-a-target) |
| `target_disabled` | 403 | Sandboxes are not enabled on the target |
| `target_not_found`, `sandbox_not_found`, `snapshot_not_found` | 404 | No such target, sandbox or snapshot in the organization |
| `concurrency_limit` | 409 | See [Limits](#limits) |
| `sandbox_name_taken` | 409 | The organization already has a sandbox with that name |
| `budget_exceeded` | 409 | The target Rack's budget refused the sandbox |
| `snapshot_not_ready`, `snapshot_failed` | 409 | The snapshot is still building, or failed to build |
| `invalid_state` | 409 | The action is not allowed in the sandbox's state |
| `sandbox_not_started` | 409 | A command or file call on a sandbox that is not `started` |
| `idempotency_in_progress` | 409 | See [Idempotency and Retries](#idempotency-and-retries) |
| `rate_limited` | 429 | See [Limits](#limits) |
| `target_unavailable` | 503 | The Rack runs a version older than 3.26.2 |
| `network_limits_unavailable` | 503 | `network_block_all`, `network_allow_list` or `domain_allow_list` on a Rack older than 3.26.2 |
| `volume_busy` | 503 | See [Start After Archive](#start-after-archive) |

A sandbox that does not reach `started` within 10 minutes moves to `error` with the reason, such as `the sandbox did not start within 10m0s: unschedulable: 0/4 nodes are available: ...` or an image pull failure. `recoverable` is `true` when starting it again can work.

## Important Considerations

- On a Rack with Karpenter, a node that runs a sandbox is not consolidated, and not replaced for drift after a Rack update, until the sandbox ends. Each running sandbox, including warm pool sandboxes, keeps its node. Let `auto_stop_interval` stop idle sandboxes, and stop the sandboxes on a node pool before removing that pool or turning Karpenter off. See [Sandbox Lifetime on Karpenter Nodes](/configuration/rack-parameters/aws/additional_karpenter_nodepools_config#sandbox-lifetime-on-karpenter-nodes).
- Spot interruption and node repair still end a sandbox. It moves to `error` and can be started again.
- A Rack with `pod_security_standard=restricted` and `pod_security_mode=enforce` refuses sandbox pods with `rack_rejected`. Set `pod_security_mode=warn` or lower the standard, then delete the App `convox-sandboxes` so it is created again with the new setting. Deleting the App removes any sandbox pods and volumes in it.
- Deleting a sandbox deletes its volume and its saved home directory. Take a snapshot first to keep the files. See [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools).

## See Also

- [Sandboxes](/sandboxes)
- [Sandbox Authentication](/sandboxes/authentication)
- [Sandbox Isolation](/sandboxes/isolation)
- [Running Code in Sandboxes](/sandboxes/running-code)
- [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools)
- [Sandbox Images](/sandboxes/images)
- [sandbox_storage_class](/configuration/rack-parameters/aws/sandbox_storage_class)
