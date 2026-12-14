---
title: "webhook_signing_key"
description: "The webhook_signing_key AWS rack parameter sets a per-Rack HMAC secret that signs outbound webhook deliveries with a Convox-Signature header, unset by default."
slug: webhook_signing_key
url: /configuration/rack-parameters/aws/webhook_signing_key
---

# webhook_signing_key

## Description
The `webhook_signing_key` parameter sets a per-Rack HMAC secret that the Rack uses to sign every outbound webhook delivery. With this parameter set, the Rack adds a `Convox-Signature` HTTP header to each webhook POST. The header carries `t=<unix-ts>,v1=<hex1>[,v1=<hex2>]`, a Stripe-style multi-segment value where `t` is the Unix timestamp at emit time and each `v1=<hex>` segment is the HMAC-SHA256 of `<t>.<body>` keyed by the hex-decoded bytes of the configured signing key (32 bytes for a 64-character key). Multiple `v1=` segments may appear during key rotation; receivers verify against any one. See [Webhook Signing](/console/webhook-signing) for the receiver-side verification example.

When unset (the default), no signature header is emitted, so receivers cannot distinguish authentic Convox webhooks from spoofed payloads. Set this parameter and configure the same secret on your receiver to enable HMAC verification.

The parameter value is treated as a credential. The Rack stores it as a Kubernetes Secret and masks it in interactive `convox rack params` output (pass `--reveal` to show it; piped output is not masked). Convox telemetry receives only a hash of the value, never the key itself.

## Default Value
The default value for `webhook_signing_key` is `""` (empty string). Empty value means "no signature header on outbound webhooks", so receivers cannot HMAC-verify.

## Use Cases
- **Webhook authenticity verification**: Enable HMAC verification on receivers so a leaked webhook URL cannot be replayed by a third party with crafted payloads.
- **Compliance with PCI / SOC 2 webhook requirements**: Many compliance frameworks require signed webhook deliveries; this parameter is the Rack-side enabler for that requirement.
- **Receiver-side replay protection**: The `t=<unix-ts>` segment embedded in `Convox-Signature` lets receivers reject deliveries outside a tolerance window (Convox recommends 5 minutes) to mitigate replay attacks.

## Setting Parameters
The key must be lowercase hex, at least 64 hex characters (32 bytes). Generate one with:
```bash
$ openssl rand -hex 32
a3f8c2e19b7d4e605c1f8a2d7e9b3c640d5a8f172c6e9b48d1f7a3e584b0c9f2
```

To set:
```bash
$ convox rack params set webhook_signing_key=a3f8c2e19b7d4e605c1f8a2d7e9b3c640d5a8f172c6e9b48d1f7a3e584b0c9f2 -r rackName
Updating parameters... OK
```

`webhook_signing_key` cannot be cleared once set. `convox rack params set` refuses an empty value:
```bash
$ convox rack params set webhook_signing_key= -r rackName
ERROR: param 'webhook_signing_key' requires an explicit value (omit to keep current)
```

To rotate to a new secret without disabling signing, set a comma-separated pair (`newkey,oldkey`) so receivers continue to verify against either segment during the rotation window:
```bash
$ convox rack params set webhook_signing_key="$NEW_KEY,$OLD_KEY" -r rackName
Updating parameters... OK
```
Then update receivers to the new key and run `convox rack params set webhook_signing_key="$NEW_KEY"` to retire the old segment. Up to 4 comma-separated keys are supported during rotation.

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
- The value is stored as a Kubernetes Secret, not a ConfigMap, and hashed before it is sent to telemetry.
- Changing the key triggers a rolling restart of the Rack API, so a rotation takes effect within minutes of the parameter update completing. Rotate with the two-key overlap above so no deliveries are rejected.
- The signature is computed over the Unix timestamp, a literal `.`, then the raw request body. The header value `t=<unix-ts>,v1=<hex1>[,v1=<hex2>]` packs the timestamp and one or more hex-encoded HMAC-SHA256 outputs into a single header line; multiple `v1=` segments support zero-downtime key rotation.
- Signing applies to every outbound webhook the Rack sends, including budget, release lifecycle, and scale-override events.
- If your receiver does not yet support HMAC verification, leaving this parameter unset preserves the pre-3.24.6 behavior (no signature header). The parameter is purely opt-in.

## Related Parameters
- [docker_hub_password](/configuration/rack-parameters/aws/docker_hub_password): Another Rack-level credential that is stored in a Kubernetes Secret and SHA-256-hashed before telemetry emission.
- [cost_tracking_enable](/configuration/rack-parameters/aws/cost_tracking_enable): The cost-tracking accumulator emits webhook events; HMAC signing applies to those events when this parameter is set.

## Version Requirements
This parameter requires Rack version `3.24.6` or later.
