---
title: "webhook_signing_key"
description: "The webhook_signing_key Digital Ocean rack parameter sets an HMAC secret that signs outbound webhooks with a Convox-Signature header, unset by default."
slug: webhook_signing_key
url: /configuration/rack-parameters/do/webhook_signing_key
---

# webhook_signing_key

## Description
The `webhook_signing_key` parameter sets a per-Rack HMAC secret that the Rack uses to sign every outbound webhook delivery. With this parameter set, the Rack adds a `Convox-Signature` HTTP header to each webhook POST. The header carries `t=<unix-ts>,v1=<hex1>[,v1=<hex2>]`, where `t` is the Unix timestamp at delivery time and each `v1=<hex>` segment is the HMAC-SHA256 of `<t>.<body>` keyed by the hex-decoded bytes of one of the configured signing keys (32 bytes for a 64-character key). Multiple `v1=` segments appear during key rotation; receivers verify against any one. See [Webhook Signing](/console/webhook-signing) for the receiver-side verification example.

When unset (the default), no signature header is emitted, so receivers cannot distinguish authentic Convox webhooks from spoofed payloads. Set this parameter and configure the same secret on your receiver to enable HMAC verification.

The value is treated as a credential. It is stored as a Kubernetes Secret on the Rack and masked in interactive `convox rack params` output. Piped output and the `--reveal` flag show the plaintext value.

## Default Value
The default value for `webhook_signing_key` is `""` (empty string). When empty, outbound webhooks carry no signature header.

## Use Cases
- **Webhook authenticity verification**: Enable HMAC verification on receivers so a leaked webhook URL cannot be used by a third party to deliver crafted payloads.
- **Compliance requirements**: Frameworks such as PCI and SOC 2 often require signed webhook deliveries; this parameter enables that on the Rack side.
- **Replay protection**: The `t=<unix-ts>` segment in `Convox-Signature` lets receivers reject deliveries outside a tolerance window.
- **Zero-downtime key rotation**: Comma-separated keys each produce their own `v1=` segment, so receivers keep verifying while you move from the old key to the new one.

## Setting Parameters
Each key must be a lowercase hex string of at least 64 characters (32 bytes). Generate one with:
```bash
$ openssl rand -hex 32
```

To set the `webhook_signing_key` parameter, use the following command:
```bash
$ convox rack params set webhook_signing_key=<64-char-hex-key> -r rackName
Updating parameters... OK
```
This command enables HMAC signing on all outbound webhook deliveries from the Rack.

To rotate to a new secret without disabling signing, set a comma-separated list (`newkey,oldkey`) so receivers continue to verify against either key during the rotation window:
```bash
$ convox rack params set webhook_signing_key="$NEW_KEY,$OLD_KEY" -r rackName
Updating parameters... OK
```
Once receivers hold the new key, set the parameter to the new key alone to retire the old one. Up to 4 comma-separated keys are supported.

`webhook_signing_key` cannot be cleared once set. `convox rack params set` refuses an empty value with `param 'webhook_signing_key' requires an explicit value (omit to keep current)`.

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
The value is stored as a Kubernetes Secret in the Rack's namespace, not in a ConfigMap, and changing it rolls the Rack API Process, so the new key signs deliveries once the update completes.

The signature is computed over the Unix timestamp, a literal `.`, then the raw request body. Signing applies to every outbound webhook the Rack sends. See [Webhooks](/configuration/webhooks) for the event catalog and [Webhook Signing](/console/webhook-signing) for receiver-side verification.

This parameter is available since Rack version `3.24.6`. Leaving it unset preserves the earlier behavior (no signature header), so the parameter is purely opt-in.

## See Also
- [Webhooks](/configuration/webhooks) for the webhook event catalog and delivery format
- [Webhook Signing](/console/webhook-signing) for verifying the `Convox-Signature` header on your receiver
- [docker_hub_password](/configuration/rack-parameters/do/docker_hub_password) for another credential-type Rack parameter stored as a Kubernetes Secret
