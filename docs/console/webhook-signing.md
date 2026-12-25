---
title: "Webhook Signing"
description: "Sign outbound Rack webhooks with an HMAC-SHA256 key so receivers can verify the Convox-Signature header, covering key rotation and verification code samples."
slug: webhook-signing
url: /console/webhook-signing
---
# Webhook Signing

Outbound webhooks from Convox Racks (budget events, deploy notifications, auto-shutdown lifecycle) are signed when a `webhook_signing_key` is configured on the Rack. Receivers verify the `Convox-Signature` header to confirm the payload originated from your Rack and was not tampered with in transit.

Set the Rack parameter, then give your receivers the same key. [Signing](#signing) describes the header, and [Verifying signatures](#verifying-signatures) has verification code.

## Configuring the Signing Key

Set the Rack parameter:

```bash
$ convox rack params set webhook_signing_key=$(openssl rand -hex 32) -r rackName
Updating parameters... OK
```

The key must be lowercase hex, at least 64 hex characters (32 bytes), such as the output of `openssl rand -hex 32`. From CLI 3.26.2, `convox rack params set` refuses a placeholder, short, non-hex or low-entropy key, or more than 4 keys, before any Rack update starts, also with `--force`. An older CLI lets such a value through, and the Rack then logs a warning and sends webhooks unsigned. [webhook_signing_key](/configuration/rack-parameters/aws/webhook_signing_key#key-rules) lists each rule and its error. To change the key without rejected deliveries, follow [Key Rotation](#key-rotation).

From CLI 3.24.6, `convox rack params` masks the value in terminal output; pass `--reveal` to show it. Piped output is not masked, and an older CLI shows the value in full.

In the Console, the Webhook Signing section on the Rack's **Rack Settings** page generates the first key, reveals the active keys, and rotates with the same overlap: **Rotate** adds a new key ahead of the current one, and **Finish rotation** keeps the key your receivers use and removes the others. See [Rack Settings](/console/rack-settings#webhook-signing). Revealing the key requires the Administrator role; non-admin users see a masked value only (see [Console RBAC](/management/rbac#admin-only-operations)).

## Key Rotation

A Rack signs with up to 4 keys at once, which lets you rotate the key without rejected deliveries:

1. Set the new key ahead of the current one: `convox rack params set webhook_signing_key="$NEW_KEY,$OLD_KEY"`.
2. When the Rack update finishes, the Rack signs outbound webhooks with both keys (one `v1=` segment per key).
3. Update your receivers to the new key.
4. Remove the old key: `convox rack params set webhook_signing_key="$NEW_KEY"`.

During the rotation window, receivers can verify against any of the listed `v1=` signatures, so a receiver holding either key accepts every delivery. Each change is a Rack update that restarts the Rack API, so a new key starts signing within minutes of the update completing. From CLI 3.26.2, `convox rack params set` refuses a fifth key with `webhook_signing_key: at most 4 keys supported for rotation; got 5`. A Rack given more than 4 keys by an older CLI sends webhooks unsigned.

### Downgrade Note

Rack versions before 3.24.6 do not support webhook signing. If you downgrade to a pre-3.24.6 release, the Rack stops sending the `Convox-Signature` header. Update receivers to accept unsigned deliveries before downgrading. On re-upgrade, set a fresh `webhook_signing_key` value.

## Signing

The Rack signs each webhook payload with HMAC-SHA256. The HMAC key is the hex-decoded bytes of a key in `webhook_signing_key`, 32 bytes for a 64-character key, not the characters of the hex string. Both the timestamp and the signature(s) are packed into a single `Convox-Signature` header as comma-separated `key=value` segments:

```text
Convox-Signature: t=<unix-ts>,v1=<hex1>[,v1=<hex2>]
```

- `t=<unix-ts>` is the UTC unix timestamp of dispatch (seconds since epoch).
- `v1=<hex>` is a hex-encoded HMAC-SHA256 signature. The signed input is the timestamp, a literal `.`, then the raw request body bytes (`fmt.Sprintf("%d.%s", t, body)` in Go). Multiple `v1=` segments appear when the Rack is in the middle of a key rotation, one signature per active key (see [Key Rotation](#key-rotation)). Receivers verify against ANY one of the listed `v1=` values.

Example header (an HTTP-handler event where `app:budget:reset` carries the JWT-derived `actor` from the operator who ran `convox budget reset`):

```text
POST /webhooks/budget HTTP/1.1
Content-Type: application/json
Convox-Signature: t=1777285800,v1=4b2c5f7a8b9d6e3a1f0c5e8d7b4a3c2f1e9d8c7b6a5f4e3d2c1b0a9e8d7c6b5a

{"action":"app:budget:reset","status":"success","timestamp":"2026-04-27T10:30:00Z","data":{"app":"myapp","actor":"alice@example.com",...}}
```

## Verifying signatures

Receivers confirm a delivery is authentic by recomputing the HMAC and comparing it against the header. The snippets below show the same check in several languages; pick the one that matches your stack.

To verify, parse the header, hex-decode the signing key to bytes, recompute HMAC-SHA256 over `<t>.<body>` with those bytes as the key, hex-encode the result, and constant-time compare it against each `v1=` segment. Reject if the timestamp is outside your tolerance window (Convox recommends 5 minutes). Each sample takes one key as the hex string set in `webhook_signing_key`.

The signature plus timestamp tolerance authenticates the request but does NOT include a nonce. Within the tolerance window, an attacker with man-in-the-middle access could replay the same signed payload. Receivers that need replay protection should add their own dedupe (e.g. cache `(t, body-hash)` pairs within the tolerance window and reject duplicates). Idempotent receivers, such as Slack notifications, PagerDuty pages, and append-only audit logs, typically do not need replay protection because re-processing the same event is harmless.

Example verification (Python):

```python
import hmac, hashlib, time

def parse_header(header):
    """Return (t, [sigs]) from 't=<n>,v1=<hex>[,v1=<hex>]'."""
    t = None
    sigs = []
    for part in header.split(","):
        k, _, v = part.strip().partition("=")
        if k == "t":
            t = int(v)
        elif k == "v1":
            sigs.append(v)
    return t, sigs

def verify(req, signing_key):
    header = req.headers["Convox-Signature"]
    t, sigs = parse_header(header)
    if t is None or not sigs:
        return False
    if abs(time.time() - t) > 300:
        return False  # too old, reject
    body = req.body  # raw bytes, before any JSON parse
    expected = hmac.new(
        bytes.fromhex(signing_key),  # the hex key decoded to bytes
        f"{t}.".encode("utf-8") + body,
        hashlib.sha256,
    ).hexdigest()
    return any(hmac.compare_digest(s, expected) for s in sigs)
```

Example verification (Go):

```go
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

const maxAgeSeconds = 300

func parseHeader(header string) (int64, []string) {
	var t int64
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			t, _ = strconv.ParseInt(v, 10, 64)
		case "v1":
			sigs = append(sigs, v)
		}
	}
	return t, sigs
}

// Verify returns nil when the signature is valid and the timestamp is within
// the 5-minute tolerance window. Pass signingKey as the hex string set in
// webhook_signing_key and body as the raw (unparsed) request body bytes.
func Verify(header, signingKey string, body []byte) error {
	t, sigs := parseHeader(header)
	if t == 0 || len(sigs) == 0 {
		return errors.New("missing timestamp or signature")
	}
	if abs(time.Now().Unix()-t) > maxAgeSeconds {
		return errors.New("timestamp outside 5-minute tolerance window")
	}
	key, err := hex.DecodeString(signingKey)
	if err != nil {
		return errors.New("signing key is not a hex string")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strconv.FormatInt(t, 10) + "."))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	for _, sig := range sigs {
		if hmac.Equal([]byte(sig), []byte(expected)) {
			return nil
		}
	}
	return errors.New("signature mismatch")
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
```

Example verification (Node.js / TypeScript):

```typescript
import { createHmac, timingSafeEqual } from "crypto";

const MAX_AGE_SECONDS = 300;

function parseHeader(header: string): { t: number; sigs: string[] } {
  let t = 0;
  const sigs: string[] = [];
  for (const part of header.split(",")) {
    const [k, v] = part.trim().split("=");
    if (k === "t") t = parseInt(v, 10);
    else if (k === "v1") sigs.push(v);
  }
  return { t, sigs };
}

/**
 * Returns true when the signature is valid and the timestamp is within the
 * 5-minute tolerance window.
 *
 * @param header  The raw Convox-Signature header value.
 * @param key     The webhook_signing_key value, a hex string.
 * @param body    The raw request body as a Buffer or string.
 */
export function verify(header: string, key: string, body: Buffer | string): boolean {
  const { t, sigs } = parseHeader(header);
  if (!t || sigs.length === 0) return false;
  if (Math.abs(Date.now() / 1000 - t) > MAX_AGE_SECONDS) return false; // 5-minute tolerance

  const mac = createHmac("sha256", Buffer.from(key, "hex"));
  mac.update(`${t}.`);
  mac.update(body);
  const expected = mac.digest("hex");
  const expectedBuf = Buffer.from(expected, "utf8");

  return sigs.some((sig) => {
    try {
      return timingSafeEqual(Buffer.from(sig, "utf8"), expectedBuf);
    } catch {
      return false; // length mismatch, safe to reject
    }
  });
}
```

Example verification (shell / openssl):

```bash
#!/usr/bin/env bash
# Verify a Convox webhook payload from shell.
#
# Usage: CONVOX_KEY=<signing_key> verify_convox_webhook "<header>" "<body>"
#
# Requires: openssl, xxd

MAX_AGE=300  # 5-minute tolerance

verify_convox_webhook() {
  local header="$1" body="$2"
  local t="" sigs=() seg key val now age expected sig

  # Parse t= and every v1= from the header
  for seg in $(echo "$header" | tr ',' '\n'); do
    key="${seg%%=*}"; val="${seg#*=}"
    [[ "$key" == "t"  ]] && t="$val"
    [[ "$key" == "v1" ]] && sigs+=("$val")
  done

  [[ -z "$t" || ${#sigs[@]} -eq 0 ]] && { echo "INVALID: missing fields"; return 1; }

  # 5-minute timestamp tolerance
  now=$(date +%s)
  age=$(( now - t < 0 ? t - now : now - t ))
  (( age > MAX_AGE )) && { echo "INVALID: timestamp too old ($age s)"; return 1; }

  # HMAC-SHA256 of "<t>.<body>", keyed by the hex-decoded $CONVOX_KEY
  expected=$(printf '%s' "${t}.${body}" \
    | openssl dgst -sha256 -mac HMAC -macopt "hexkey:$CONVOX_KEY" -binary \
    | xxd -p -c 256)

  for sig in "${sigs[@]}"; do
    [[ "$sig" == "$expected" ]] && { echo "VALID"; return 0; }
  done
  echo "INVALID: signature mismatch"
  return 1
}
```

During a rotation the Rack sends one `v1=` segment per key. A receiver that holds both the old and the new key can call the verification routine with each key and accept the delivery if either passes. Once the old key is removed from the Rack, the header carries one `v1=` again.

## Cross-Provider Availability

Signing is available on AWS, GCP, Azure, DigitalOcean, metal and local Racks from Rack version 3.24.6.

## Receiver Migration

3.24.6 adds new webhook event types for budget actions, release lifecycle, and scale overrides. See [Webhooks event catalog](/configuration/webhooks#event-catalog) for the full list and payload shapes.

If your receivers reject unknown event types, update them to handle the new types or switch to treating unknown events as informational.

The `actor` field on budget events now contains the email of the user who triggered the action, rather than a fixed string. Update any receivers that filter on the actor field.

Webhooks are best-effort and not retried. Use the `timestamp` field in the JSON body for ordering.

## See Also

- [Webhooks](/configuration/webhooks)
- [webhook_signing_key](/configuration/rack-parameters/aws/webhook_signing_key)
- [Rack Roles](/console/rack-roles)
- [Budget Caps](/management/budget-caps)
