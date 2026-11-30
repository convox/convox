---
title: "imds_http_tokens"
description: "The imds_http_tokens AWS rack parameter controls whether the Instance Metadata Service requires session tokens (IMDSv2), defaulting to optional."
slug: imds_http_tokens
url: /configuration/rack-parameters/aws/imds_http_tokens
---

# imds_http_tokens

## Description
The `imds_http_tokens` parameter determines whether the Instance Metadata Service requires session tokens (IMDSv2). This setting enhances the security of instance metadata by requiring a session token for access.

## Default Value
The default value for `imds_http_tokens` is `optional`.

## Use Cases
- **Enhanced Security**: Requiring IMDSv2 tokens helps protect against unauthorized metadata access.
- **Compliance**: Some security frameworks recommend or require the use of IMDSv2 for accessing instance metadata.

## Setting Parameters
To set the `imds_http_tokens` parameter, use the following command:
```bash
$ convox rack params set imds_http_tokens=required -r rackName
Updating parameters... OK
```
This command sets the IMDSv2 tokens requirement to `required`.

## Additional Information
Instance Metadata Service Version 2 (IMDSv2) improves the security of metadata access by requiring a session token. This mitigates certain types of attacks, such as SSRF (Server-Side Request Forgery). Ensure that your applications and scripts that access instance metadata are updated to use IMDSv2 when this setting is enabled.

The `imds_http_tokens` parameter can be set to:
- `optional`: Allows access to the metadata service with or without a session token.
- `required`: Requires a session token to access the metadata service.

Setting `imds_http_tokens` to `required` ensures that all requests to the Instance Metadata Service are authenticated using a session token, providing an additional layer of security.

`required` at the default [imds_http_hop_limit](/configuration/rack-parameters/aws/imds_http_hop_limit) of `3` has no prerequisite. `required` together with `imds_http_hop_limit=1` needs [pod_identity_agent_enable](/configuration/rack-parameters/aws/pod_identity_agent_enable) set to `true` first, on Rack version `3.26.1` or later; see [Restricting Metadata Access](/configuration/rack-parameters/aws/imds_http_hop_limit#restricting-metadata-access).

On Racks running [Karpenter](/configuration/scaling/karpenter), build nodes inherit this setting unless it is overridden with [karpenter_build_imds_tokens](/configuration/rack-parameters/aws/karpenter_build_imds_tokens). To block App Pod access to the instance metadata service entirely, use [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled). To block build pods, wherever they run, use [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled).

## See Also

- [imds_http_hop_limit](/configuration/rack-parameters/aws/imds_http_hop_limit)
- [karpenter_build_imds_tokens](/configuration/rack-parameters/aws/karpenter_build_imds_tokens)
- [karpenter_build_imds_hop_limit](/configuration/rack-parameters/aws/karpenter_build_imds_hop_limit)
- [pod_identity_agent_enable](/configuration/rack-parameters/aws/pod_identity_agent_enable)
- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled)
- [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled)
