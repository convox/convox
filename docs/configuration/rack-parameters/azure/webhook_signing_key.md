---
title: "webhook_signing_key"
description: "The webhook_signing_key Azure rack parameter sets a per-Rack HMAC secret that signs outbound webhooks with a Convox-Signature header, unset by default."
slug: webhook_signing_key
url: /configuration/rack-parameters/azure/webhook_signing_key
---

# webhook_signing_key

## Description
The `webhook_signing_key` parameter sets a per-Rack HMAC secret that the Rack uses to sign every outbound webhook delivery. With this parameter set, the Rack adds a `Convox-Signature` HTTP header to each webhook POST. The header carries `t=<unix-ts>,v1=<hex>[,v1=<hex>]`, where `t` is the Unix timestamp at emit time and each `v1=<hex>` segment is the HMAC-SHA256 of `<timestamp>.<body>` computed with the hex-decoded bytes of one configured signing key (32 bytes for a 64-character key). Multiple `v1=` segments appear during key rotation; receivers verify against any one. See [Webhook Signing](/console/webhook-signing) for receiver-side verification examples.

When unset (the default), no signature header is emitted, so receivers cannot distinguish authentic Convox webhooks from spoofed payloads. Set this parameter and configure the same secret on your receiver to enable HMAC verification.

The value is treated as a credential. The Rack stores it as a Kubernetes Secret and injects it into the Rack API through that Secret, `convox rack params` masks it in terminal output (pass `--reveal` to show it), and telemetry emits only a salted hash of the value (an HMAC-SHA256 digest keyed per Rack), never the key itself.

## Default Value
The default value for `webhook_signing_key` is `""` (empty string). With an empty value the Rack sends webhooks without a `Convox-Signature` header, so receivers cannot HMAC-verify deliveries.

## Use Cases
- **Webhook authenticity verification**: Enable HMAC verification on receivers so a leaked webhook URL cannot be abused by a third party posting crafted payloads.
- **Compliance**: Signed deliveries help satisfy integrity and authenticity controls in frameworks such as PCI DSS and SOC 2; this parameter is the Rack-side enabler for that control.
- **Replay protection**: The `t=<unix-ts>` segment in `Convox-Signature` lets receivers reject deliveries outside a tolerance window to mitigate replay attacks.
- **Zero-downtime key rotation**: Configuring a comma-separated key list signs each delivery with every key, so receivers keep verifying while they migrate from the old key to the new one.

## Setting Parameters
Each key must be a lowercase hex string of at least 64 characters (32 bytes). Generate one with `openssl rand -hex 32` and set it:
```bash
$ convox rack params set webhook_signing_key=$(openssl rand -hex 32) -r rackName
Updating parameters... OK
```

To rotate to a new secret without disabling signing, set a comma-separated pair (`newkey,oldkey`, up to 4 keys) so receivers continue to verify against either segment during the rotation window:
```bash
$ convox rack params set webhook_signing_key="$NEW_KEY,$OLD_KEY" -r rackName
Updating parameters... OK
```
Then update receivers to the new key and run `convox rack params set webhook_signing_key="$NEW_KEY"` to retire the old segment.

Once set, the parameter cannot be cleared back to empty. The CLI rejects an empty value with `param 'webhook_signing_key' requires an explicit value (omit to keep current)`.

### Key Rules

From CLI 3.26.2, `convox rack params set` checks a `webhook_signing_key` value with the rules the Rack API applies when it loads the key, and refuses a failing value before any Rack update starts, also with `--force`. Each key is checked in turn against these rules, in this order, and the first failure is reported. `#1` is the key's position in the list.

| Value | Error starts with |
|:------|:------------------|
| more than 4 comma-separated keys | `webhook_signing_key: at most 4 keys supported for rotation` |
| an empty entry, such as a trailing comma | `webhook_signing_key: empty key in list` |
| a key longer than 4096 characters | `webhook_signing_key: key #1 exceeds max length` |
| a key of odd length | `webhook_signing_key: key #1 has odd length` |
| a key shorter than 64 characters | `webhook_signing_key: key #1 is too short` |
| a character other than `0`-`9` and lowercase `a`-`f` | `webhook_signing_key: key #1 contains non-hex character` |
| a known placeholder, such as 64 zeros | `webhook_signing_key: key #1 matches a known placeholder value` |
| all-zero bytes, one repeated byte, or too little variation | `webhook_signing_key: key #1 decodes to all-zero bytes`, `decodes to a repeating byte pattern`, or `has low entropy` |

```bash
$ convox rack params set webhook_signing_key=a3f8c2e19b7d -r rackName
ERROR: webhook_signing_key: key #1 is too short (12 chars = 6 bytes); minimum is 32 bytes (64 hex chars). Generate with: openssl rand -hex 32
```

Only the value in the command is checked, so a Rack that already holds a failing key accepts other parameter changes, and setting a valid key replaces it. An older CLI sends the value unchecked: the Rack API then logs a warning when it starts and delivers webhooks unsigned. Run [`sudo convox update`](/reference/cli/update) to get the check, and confirm that your receiver sees the `Convox-Signature` header after setting the parameter. The Webhook Signing section of [Rack Settings](/console/rack-settings#webhook-signing) in the Console applies the same rules.

## Additional Information
- Available since Rack version 3.24.6.
- The value is stored as a Kubernetes Secret on the Rack, not a ConfigMap, and is excluded from plaintext parameter telemetry; only a per-Rack salted hash is emitted off-Rack.
- A key change rolls the Rack API Deployment as part of the parameter update, so deliveries after the update complete are signed with the updated key set.
- The signature is computed over the Unix timestamp, a literal `.`, then the raw request body. One `v1=` segment is emitted per configured key.
- Signing applies to every outbound webhook the Rack sends. Leaving the parameter unset preserves the previous behavior of unsigned deliveries; the feature is purely opt-in.

## See Also
- [Webhooks](/configuration/webhooks) for the webhook event catalog and delivery semantics
- [Webhook Signing](/console/webhook-signing) for header format details and receiver verification code
- [docker_hub_password](/configuration/rack-parameters/azure/docker_hub_password) for another credential parameter stored as a Kubernetes Secret
