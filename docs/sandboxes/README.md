---
title: "Sandboxes"
description: "Convox Sandboxes are isolated Linux containers on your Racks for running code you did not write, created through the Console's Sandbox API."
slug: sandboxes
url: /sandboxes
---

# Sandboxes

A sandbox is an isolated Linux container for running code you did not write: an agent's shell commands, a user's script, generated code. You create sandboxes from your own code with the Convox Sandbox SDK for Python or JavaScript, or with the Sandbox API, and then run commands, move files, open terminals and reach servers inside them.

Sandboxes run on your Racks. A Rack runs sandboxes once an organization admin enables it in the Console, and it needs Rack version 3.26.2 or later.

## How It Works

The SDKs call the Sandbox API in the Convox Console (`https://console.convox.com/apis/v1`) with a [Sandbox key](/sandboxes/authentication). The Console calls the API of the target Rack, as it does for every Rack it manages, and starts the sandbox as a Process of an App named `convox-sandboxes`, which it creates on the Rack the first time. Every later call, including commands, file transfers, terminals and SSH sessions, goes through the Console to the sandbox. Your code needs no network route to the Rack.

The Rack gives every sandbox Process its own pod settings and, with `network_policy_enable` on, its own network policies. See [Sandbox Isolation](/sandboxes/isolation).

Rack operators see sandboxes with `convox ps -a convox-sandboxes`. Do not deploy an App of your own under that name: the Console refuses to create sandboxes on a Rack where `convox-sandboxes` is an App with a Release (`host_app_conflict`).

## Sandbox Targets

A Rack that runs sandboxes is a sandbox target. To enable one:

1. Open the Rack in the Console and click **Rack Settings** in the Rack's menu.
2. On the **Sandboxes** card, turn on **Enable sandboxes on this rack**.
3. Set any of the optional fields below.
4. Click **Save**.

![The Sandboxes card in Rack Settings, with sandboxes enabled and the Rack's isolation level shown as a badge](/images/documentation/sandboxes/overview/rack-sandboxes-card.png)

Only organization admins can change the card; other members see its values read-only. Enabling a Rack below version 3.26.2 is refused with the version in the message:

```text
sandboxes need rack version 3.26.2 or later; this rack runs 3.26.1, so update it first
```

| Field | Effect |
|-------|--------|
| **Enable sandboxes on this rack** | New sandboxes can be created on this Rack. Turning it off refuses new sandboxes and starts of stopped ones; running sandboxes keep running and nothing is deleted |
| **Default target** | Used when a create request names no target. Making a Rack the default clears the organization's previous default |
| **Node labels** | `key=value` pairs separated by commas. Sandboxes schedule only onto nodes that carry all of them, such as `convox.io/nodepool=sandbox`, and tolerate the taint of a `dedicated` node group or pool. The nodes must exist on the Rack. Empty means any node |
| **Maximum concurrent sandboxes** | How many active sandboxes this Rack accepts. `0` means no limit for this Rack; the organization limit still applies |
| **Runtime class** | The Kubernetes RuntimeClass new sandboxes run under, such as `gvisor`. Saving checks that the Rack allows the class. See [Reaching Hardened Isolation](/sandboxes/isolation#reaching-hardened-isolation) |
| **Largest sandbox** | The most vCPU, memory (GiB) and disk (GiB) one sandbox may request. Empty means 4 vCPU, 8 GiB and 10 GiB; the highest values are 16 vCPU, 64 GiB and 100 GiB. A sandbox must fit on a single node |

Saving the card writes a row to the organization's Audit Logs.

### Choosing a Target

A create request picks its Rack in this order:

1. The `target` the request names (`CONVOX_TARGET` in the SDKs), which is the Rack's ID.
2. The organization's default target.
3. The only enabled Rack, when exactly one is enabled.

With several enabled Racks and no default, the create fails with `target_required` and lists the Rack IDs to choose from. With no enabled Rack it fails with `no_target`. List the organization's targets, with their IDs, whether they are enabled and their isolation levels:

```python
from convox_sandbox import Convox

for t in Convox().list_targets():
    print(t.id, t.name, t.enabled, t.isolation)
```

## Isolation

Each target reports an isolation level, shown as a badge on the Rack's **Sandboxes** card and returned by `list_targets()`:

| Level | Meaning |
|-------|---------|
| `none` | The Rack does not isolate sandbox networking. Sandboxes can reach other pods, the Rack API and your network |
| `standard` | Network isolation is on (`network_policy_enable=true` on an AWS Rack). Sandboxes are regular containers that share the node's kernel |
| `hardened` | Network isolation is on and sandboxes run under the target's runtime class, such as gVisor |

> **Warning:** A Rack with `network_policy_enable` off, or a Rack that is not on AWS, still runs sandboxes, at level `none`. Those sandboxes have no network isolation: code in them can connect to your other pods, the Rack API and your VPC. A runtime class does not change this. The Console shows the warning on the Rack's **Sandboxes** card and on the **Sandboxes** page.

See [Sandbox Isolation](/sandboxes/isolation) for what each level enforces and how to reach `standard` and `hardened`.

## Quick Start

Create a [Sandbox key](/sandboxes/authentication#creating-a-sandbox-key). The **Get started** panel on the Console's **Sandboxes** page has a **Create sandbox key** button. Set the key in the environment, and the target too if the organization has several enabled Racks and no default:

```bash
$ export CONVOX_DEPLOY_KEY=<your sandbox key>
$ export CONVOX_TARGET=<rack id>
```

Then install an SDK and run a command in a new sandbox.

### Python

Python 3.10 or newer.

```bash
$ pip install convox-sandbox
```

```python
from convox_sandbox import Convox

cx = Convox()
sandbox = cx.create()

res = sandbox.process.exec("python3 -c 'print(6 * 7)'")
print(res.exit_code, res.result)

sandbox.stop()
```

### JavaScript

Node.js 18.17 or newer. The package has no runtime dependencies and ships TypeScript types.

```bash
$ npm install @convox-dev/sandbox
```

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox();
const sandbox = await cx.create();

const res = await sandbox.process.executeCommand("python3 -c 'print(6 * 7)'");
console.log(res.exitCode, res.result);

await sandbox.stop();
```

Both print `0 42`. A create that names no image gets the built-in `python-3.12` image (see [Sandbox Images](/sandboxes/images)). A stopped sandbox keeps its files and comes back with `start()`; `delete()` removes it and its files. In Python, `with cx.create() as sandbox:` deletes the sandbox when the block exits. [Sandbox Lifecycle](/sandboxes/lifecycle) covers the create options and states.

## Sandboxes in the Console

Open **Sandboxes** from the Console sidebar. The page lists the organization's sandboxes with their state, target Rack, resources, labels and creation time, and refreshes every 10 seconds. Each row has **Stop** (started sandboxes only) and **Delete**. Deleting a sandbox deletes its files. **Get started** opens the key and SDK examples. A target at isolation level `none` gets a red banner with the reason.

![The Sandboxes page listing sandboxes with their ID, state, target, resources, labels and creation time](/images/documentation/sandboxes/overview/sandboxes-page.png)

The page lists the sandboxes your role can read. The role editor has no sandbox resource type, so access comes from a role's **All Resources** policy: Administrator members can see and manage every sandbox, ReadOnly members can only see them, and members with OperatorV2, DeveloperV2 or the legacy Operator and Developer roles, which have no such policy, see an empty page. A custom role needs an **All Resources** policy and Read on the sandbox's Rack. Stopping, deleting and the terminal need write access to sandboxes. Start a stopped sandbox from the SDK or the API.

### Sandbox Detail

Click a sandbox's ID to open its detail page:

| Field | Shows |
|-------|-------|
| **ID** | The sandbox ID, used by the SDKs, the API and `convox sandbox ssh` |
| **Target** | The Rack it runs on |
| **Image** | The image it was created from |
| **Resources** | vCPU, memory and disk |
| **Workspace** | `Persistent volume` for a sandbox with a volume, `Archived on stop` otherwise |
| **Labels** | Its labels |
| **Last activity** | When the sandbox was last used: a command, file or other toolbox call, a snapshot, or traffic in either direction on a terminal or SSH session |

A sandbox in state `error` shows its error reason above the fields. Below them is the **Terminal** card, which opens a shell in a started sandbox. See [SSH and Terminal](/sandboxes/ssh-and-terminal).

![A started sandbox's detail page with its fields and a connected terminal](/images/documentation/sandboxes/overview/sandbox-detail.png)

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

The SDKs wait out a 429 and retry idempotent requests and creates; they never retry a command. Stop or delete a sandbox to free a slot under the concurrency limits.

## Pages in This Section

- [Sandbox Authentication](/sandboxes/authentication): which deploy keys the Sandbox API accepts, Sandbox keys, and the authentication errors
- [Sandbox Isolation](/sandboxes/isolation): what the Rack enforces at each isolation level and how to reach `standard` and `hardened`
- [SSH and Terminal](/sandboxes/ssh-and-terminal): SSH sessions and the browser terminal
- [Sandbox Lifecycle](/sandboxes/lifecycle): create options, states, stop, archive, delete, timers and retries
- [Running Code in Sandboxes](/sandboxes/running-code): commands, code runs, sessions, terminals, files, git and metrics
- [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools): saved images and sandboxes kept ready to claim
- [Sandbox Images](/sandboxes/images): the built-in images, their languages and custom images
- [Secrets and Domain Allow-Lists](/sandboxes/secrets): egress secrets the sandbox never holds, and outbound access limited to named domains
- [Sandbox Webhooks](/sandboxes/webhooks): signed callbacks for sandbox and snapshot events
- [MCP Server](/sandboxes/mcp): sandboxes as tools for MCP clients
- [LangChain Deep Agents](/sandboxes/langchain): the `langchain-convox` backend for Deep Agents
- [Agent Frameworks](/sandboxes/frameworks): the OpenAI Agents SDK, Pydantic AI, Google ADK, CrewAI, Mastra and the Vercel AI SDK
