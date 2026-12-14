---
title: "Sandbox Webhooks"
description: "Receive signed sandbox and snapshot events at your own HTTPS endpoints, verify each delivery, and inspect or retry deliveries."
slug: sandbox-webhooks
url: /sandboxes/webhooks
---

# Sandbox Webhooks

The Convox Console posts sandbox and snapshot events to HTTPS endpoints you register. Each delivery is signed with the webhook's own secret. An organization can have up to 10 webhooks.

Sandbox webhooks are separate from the webhooks a Rack sends for budget, deploy and shutdown events. Those are signed with the Rack's `webhook_signing_key` and carry a different header, as described in [Webhook Signing](/console/webhook-signing).

You register and manage webhooks with the Python SDK or the Sandbox API. Both SDKs verify deliveries.

## Registering a Webhook

```python
from convox_sandbox import Convox

cx = Convox()
hook = cx.webhooks.create("https://example.com/convox", events=["sandbox.state.updated"])
webhook_secret = hook.secret
print(cx.webhooks.test(hook.id).state)
```

`hook.secret` is returned only by the create. Store it where your receiver can read it. `test` sends a `webhook.test` event at once and returns the delivery, which is `delivered` when the endpoint answered with a 2xx status.

| Field | Rule |
|-------|------|
| `url` | `https`, with no credentials in it, on a public host. Private IP addresses, `localhost`, and names under `.localhost` and `.internal` are refused at create. A name that resolves to a private address fails at delivery |
| `events` | Event types to receive. Omitted or empty means every event |
| `description` | At most 200 characters |
| `enabled` | `true` on create. A disabled webhook receives nothing |

A new, changed or deleted webhook applies to events within about 30 seconds.

A create is never replayed for a repeated `Idempotency-Key`, because its response carries the secret. The Python SDK sends it once. If a create times out, list the webhooks and delete any for that URL before creating it again.

A webhook's secret cannot be changed. To rotate it, register a second webhook for the same URL, have the receiver accept both secrets, then delete the old webhook. The receiver gets each event from both webhooks in the meantime, with the same event `id`.

## Events

| Event | Sent when | `data` fields |
|-------|-----------|---------------|
| `sandbox.created` | A sandbox is created, or claimed from a warm pool | `id`, `name`, `state`, `target`, `target_kind`, `labels` |
| `sandbox.state.updated` | A sandbox changes state | The `sandbox.created` fields, plus `old_state`, and `error_reason` when the sandbox failed |
| `snapshot.created` | A snapshot is created | `id`, `name`, `kind` (`image` or `fs`), `state`, and `error_reason` when set |
| `snapshot.state.updated` | A snapshot changes state | The `snapshot.created` fields, plus `old_state` |
| `snapshot.removed` | A snapshot is deleted | The `snapshot.created` fields |
| `webhook.test` | The test endpoint is called | `webhook_id` |

`target` is the ID of the Rack the sandbox runs on, and `target_kind` is `rack`. Sandboxes kept warm in a [warm pool](/sandboxes/snapshots-and-warm-pools) send no events until a create claims one. A test reaches the webhook whatever its `events`, and `webhook.test` cannot be listed in `events`. See [Sandbox Lifecycle](/sandboxes/lifecycle) for the sandbox states.

Every delivery body has the same envelope:

```json
{
  "id": "0b6f4c1e-7d2a-4e59-9a43-2f8c1d7e5b90",
  "type": "sandbox.state.updated",
  "organization_id": "5c2d8e4f-1a3b-4c6d-8e9f-0a1b2c3d4e5f",
  "created_at": "2026-12-14T15:04:05.123456789Z",
  "data": {
    "id": "9e0fa7c8-3b1d-4f2a-8c6e-5d4b3a291f07",
    "name": "agent-run-42",
    "state": "stopped",
    "old_state": "stopping",
    "target": "7a3e9c1b-2d4f-4e6a-9b8c-1d2e3f4a5b6c",
    "target_kind": "rack",
    "labels": {
      "team": "research"
    }
  }
}
```

## Delivery

Each delivery is a `POST` with these headers:

| Header | Value |
|--------|-------|
| `Content-Type` | `application/json` |
| `User-Agent` | `Convox-Webhooks/1` |
| `X-Convox-Event` | The event type |
| `X-Convox-Webhook-Id` | The webhook's ID |
| `X-Convox-Delivery-Id` | The delivery's ID, the same on every attempt |
| `X-Convox-Signature` | `t=<unix seconds>,v1=<hex HMAC-SHA256>` |

Any 2xx status marks the delivery `delivered`. Any other status, a connection error, or no answer within 10 seconds schedules another attempt after 30 seconds, 2 minutes, 10 minutes, 1 hour, 6 hours and 24 hours. A delivery that fails all seven attempts is marked `failed`. Redirects are not followed. When a webhook is disabled or deleted, its pending deliveries fail at their next attempt.

The event `id` is the same in every attempt and in every webhook that receives the event. Use it to drop duplicates.

## Verifying a Delivery

`X-Convox-Signature` is `t=<unix seconds>,v1=<hex>`, where `<hex>` is the HMAC-SHA256 of `<t>.<raw body>`. The HMAC key is the webhook's secret exactly as the create returned it, `whsec_` prefix included, taken as bytes. It is not decoded. `t` is the time of the attempt, so each retry carries a new timestamp and signature.

Check the signature against the raw request body before parsing it.

```python
import os

from convox_sandbox.webhooks import WebhookSignatureError, verify_signature

SECRET = os.environ["CONVOX_WEBHOOK_SECRET"]


def handle(body: bytes, signature: str) -> int:
    try:
        event = verify_signature(body, signature, SECRET)
    except WebhookSignatureError:
        return 400
    print(event["type"], event["data"])
    return 204
```

```typescript
import { verifySignature, WebhookSignatureError } from "@convox-dev/sandbox";

export async function handle(request: Request): Promise<Response> {
  const body = await request.text();
  try {
    const event = verifySignature(body, request.headers.get("X-Convox-Signature"), process.env.CONVOX_WEBHOOK_SECRET!);
    console.log(event.type, event.data);
    return new Response(null, { status: 204 });
  } catch (err) {
    if (err instanceof WebhookSignatureError) return new Response(null, { status: 400 });
    throw err;
  }
}
```

Both SDKs refuse a signature whose timestamp is more than 300 seconds from now. Pass `tolerance` (`tolerance=` in Python, `{ tolerance }` in JavaScript) to change it, or `0` to skip the check.

A receiver without the SDK can check the signature with the standard library:

```python
import hashlib
import hmac
import time


def verify(body: bytes, header: str, secret: str, tolerance: int = 300) -> bool:
    fields = dict(part.split("=", 1) for part in header.split(",") if "=" in part)
    t, signature = fields.get("t", ""), fields.get("v1", "")
    if not t.isdigit() or abs(time.time() - int(t)) > tolerance:
        return False
    expected = hmac.new(secret.encode(), f"{t}.".encode() + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, signature)
```

## Managing Webhooks

Send these requests to the Console with a Sandbox key, as described in [Authentication](/sandboxes/authentication).

| Method | Path | Python SDK | Effect |
|--------|------|------------|--------|
| `POST` | `/apis/v1/webhooks` | `cx.webhooks.create(url, events=None, description=None)` | Registers a webhook. The response carries the secret |
| `GET` | `/apis/v1/webhooks` | `cx.webhooks.list()` | Lists webhooks, without secrets |
| `GET` | `/apis/v1/webhooks/{id}` | `cx.webhooks.get(id)` | Returns one webhook, without its secret |
| `PATCH` | `/apis/v1/webhooks/{id}` | `cx.webhooks.update(id, url=..., events=..., description=..., enabled=...)` | Changes the fields given. `events=[]` subscribes to every event |
| `DELETE` | `/apis/v1/webhooks/{id}` | `cx.webhooks.delete(id)` | Deletes a webhook. Its pending deliveries fail |
| `POST` | `/apis/v1/webhooks/{id}/test` | `cx.webhooks.test(id)` | Sends `webhook.test` now and returns the delivery. A failed test is retried like any delivery |
| `GET` | `/apis/v1/webhooks/{id}/deliveries` | `cx.webhooks.deliveries(id)` | Lists the latest 100 deliveries, newest first. Deliveries are kept for 30 days |
| `POST` | `/apis/v1/webhooks/{id}/deliveries/{did}/retry` | `cx.webhooks.retry(id, delivery_id)` | Sends a delivery again now, whatever its state |

A delivery has these fields:

| Field | Value |
|-------|-------|
| `id` | The delivery's ID, sent as `X-Convox-Delivery-Id` |
| `webhook_id` | The webhook |
| `event_id`, `event_type` | The event's `id` and `type` |
| `state` | `pending`, `delivered` or `failed` |
| `attempts` | Attempts made so far |
| `last_status` | The HTTP status of the last attempt, `0` when there was no response |
| `last_error` | Why the last attempt failed |
| `next_attempt_at` | When the next attempt runs. Set only while `pending` |
| `payload` | The event body |

Errors these endpoints return:

| Code | Status | Cause |
|------|--------|-------|
| `invalid_url` | `400` | The URL is missing, not `https`, or not on a public host |
| `invalid_request` | `400` | An unknown or repeated event type, or a description over 200 characters |
| `webhook_limit` | `409` | The organization has 10 webhooks |
| `webhook_disabled` | `409` | A test of a disabled webhook. Enable it first |
| `webhook_not_found` | `404` | No webhook with that ID in the organization |
| `delivery_not_found` | `404` | No delivery with that ID for the webhook |

## See Also

- [Sandbox Lifecycle](/sandboxes/lifecycle)
- [Snapshots and Warm Pools](/sandboxes/snapshots-and-warm-pools)
- [Authentication](/sandboxes/authentication)
- [Webhook Signing](/console/webhook-signing)
