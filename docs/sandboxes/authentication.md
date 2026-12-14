---
title: "Sandbox Authentication"
description: "Which deploy keys the Convox Sandbox API accepts, how to create and send a Sandbox key, and what each authentication error means."
slug: sandbox-authentication
url: /sandboxes/authentication
---

# Sandbox Authentication

Every Sandbox API request carries a Convox deploy key in the `X-Deploy-Token` header, and the key's role decides what the request may do. The key to use with the SDKs, `convox sandbox ssh` and agent frameworks is a **Sandbox key**: a deploy key with the built-in Sandbox role.

If a request was refused, find its `code` in [Authentication Errors](#authentication-errors).

## Which Key You Need

| Key | Sandbox API | Rack and App commands |
|-----|-------------|-----------------------|
| Sandbox key | Everything: sandboxes, snapshots, warm pools, egress secrets and webhooks, on every Rack enabled as a target | Refused |
| Deploy key with any other role | Only through the role's **All Resources** policy, because the role editor has no sandbox resource type. Read allows read requests, such as listing sandboxes and reading their files; Write allows the rest. Of the [pre-created roles](/management/rbac#pre-created-roles), Administrator allows everything and ReadOnly allows read requests only; OperatorV2, DeveloperV2 and the legacy Operator and Developer roles have no All Resources policy. A role with no All Resources policy is refused with 403 `forbidden`. A [custom role](/management/rbac) also needs Read on the sandbox's Rack | What the role allows |
| Deploy key with no role | Refused with 403 `roleless_deploy_key` | The commands listed in [Deploy Keys](/management/deploy-keys#what-a-deploy-key-can-do) |

A Sandbox key needs no Rack policy. The Racks it can use are the ones an organization admin enabled for sandboxes (see [Sandbox Targets](/sandboxes#sandbox-targets)).

## Creating a Sandbox Key

Creating a key needs an organization admin. Either:

- On the Console's **Sandboxes** page, open **Get started** and click **Create sandbox key**, or
- Open **Deploy Keys** from the Console sidebar, set **Key type** to **Sandbox**, and click **Create Key**.

Give the key a name and, optionally, an expiration in hours. The key is shown once; copy it into your secret store.

![The Create Sandbox Key dialog with the Name and Expiration fields](/images/documentation/sandboxes/authentication/sandbox-key-create.png)

An organization can hold 3 Sandbox keys, on every plan. They do not count against the plan's deploy key limit. The **Deploy Keys** list shows a Sandbox key's role fixed to **Sandbox**: a key cannot be switched between the Sandbox role and any other role, so create a new key instead. Creating and deleting keys is recorded in the organization's Audit Logs.

## Using the Key

The SDKs and the `convox sandbox` commands read the key and the Console address from the environment:

| Variable | Read by | Default |
|----------|---------|---------|
| `CONVOX_DEPLOY_KEY` | Python SDK, JavaScript SDK, `convox sandbox ssh`, `convox sandbox ssh-config` | none; required |
| `CONVOX_API_URL` | the same | `https://console.convox.com` |
| `CONVOX_TARGET` | Python SDK, JavaScript SDK | the organization's default target, or its only enabled Rack |

```bash
$ export CONVOX_DEPLOY_KEY=<your sandbox key>
```

Arguments to the client override the environment:

```python
from convox_sandbox import Convox

cx = Convox(deploy_key="<your sandbox key>", target="<rack id>")
```

```javascript
import { Convox } from "@convox-dev/sandbox";

const cx = new Convox({ deployKey: "<your sandbox key>", target: "<rack id>" });
```

With no key anywhere, the client raises `ConvoxAuthError` with the code `missing_deploy_key` before it sends a request.

### Calling the API Directly

Send the key in the `X-Deploy-Token` header:

```bash
$ curl -s -H "X-Deploy-Token: $CONVOX_DEPLOY_KEY" https://console.convox.com/apis/v1/targets
{"items":[{"id":"<rack id>","kind":"rack","name":"production","enabled":true,"default":true,"isolation":"standard","max_concurrent":0,"max_resources":{"cpu":4,"memory":8,"disk":10}}]}
```

Every error has the same body, and its `request_id` matches the response's `X-Request-Id` header:

```json
{"error": {"code": "unauthorized", "message": "authentication failed", "request_id": "<request id>"}}
```

The OpenAPI document for the API is at `https://console.convox.com/apis/v1/openapi.json` and needs no key.

## What a Sandbox Key Cannot Do

| Use | Result |
|-----|--------|
| Rack and App commands with the key as `CONVOX_PASSWORD` | The Console answers `sandbox keys work only with the sandbox API`. A 3.26.2 CLI prints `WARNING: console.convox.com did not list its racks: sandbox keys work only with the sandbox API` and finds no Racks |
| Connecting the key to Convox Cortex | Refused with `Sandbox keys work only with the Sandbox API. Paste a deploy key from Console -> Deploy Keys.` |
| Giving the Sandbox role to a member | Refused: the role is for deploy keys only |

## Authentication Errors

| Status | `code` | Message | Fix |
|--------|--------|---------|-----|
| 401 | `unauthorized` | `missing X-Deploy-Token header: set CONVOX_DEPLOY_KEY to a Convox deploy key` | Send the key in the `X-Deploy-Token` header, or set `CONVOX_DEPLOY_KEY` |
| 401 | `unauthorized` | `authentication failed` | The key does not exist or was deleted. Create a new one |
| 401 | `unauthorized` | `your deploy key is expired, please create a new one` | Create a new key |
| 403 | `roleless_deploy_key` | `this deploy key has no role, so it cannot use sandboxes. ...` | Use a Sandbox key, or give the key a custom role with an All Resources policy |
| 403 | `forbidden` | `user is not authorized to perform write action on resource(name/id: '<id>') of type: sandbox` | The key's role does not allow that action on sandboxes (a Read-only policy, or no All Resources policy). Use a Sandbox key |
| 403 | `forbidden` | `user is not authorized to perform read action on resource(name/id: '<rack id>') of type: rack` | The key's custom role has no Read on the sandbox's Rack. Widen the role, or use a Sandbox key |
| 403 | `forbidden` | `could not load the deploy key's role` | The key's custom role no longer exists. Give the key another role, or use a Sandbox key |
| 403 | `organization_locked` | `this organization is locked` | Sandbox requests are refused while the organization is locked |
| 403 | `target_disabled` | `sandboxes are not enabled on rack "<rack id>"; an organization admin can enable them in the console` | An organization admin enables the Rack on its **Sandboxes** card |
| 403 | `target_disabled` | `sandboxes are no longer enabled on this target` | The sandbox's Rack was disabled after the sandbox was created. Running sandboxes keep running; a stopped one can be started once the Rack is enabled again |

Both SDKs raise `ConvoxAuthError` for a 401 or 403, with the `code`, the status and the request ID on the error.

## See Also

- [Sandboxes](/sandboxes) for enabling a Rack and the quick start
- [Deploy Keys](/management/deploy-keys) for deploy keys used with the Convox CLI
- [Role-Based Access Control](/management/rbac) for custom roles
- [SSH and Terminal](/sandboxes/ssh-and-terminal) for `convox sandbox ssh`
- [sandbox](/reference/cli/sandbox) for the `convox sandbox` commands
