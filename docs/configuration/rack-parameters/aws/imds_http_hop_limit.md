---
title: "imds_http_hop_limit"
description: "The imds_http_hop_limit AWS rack parameter sets the EC2 Instance Metadata Service (IMDS) response hop limit on all Rack nodes, defaulting to 3."
slug: imds_http_hop_limit
url: /configuration/rack-parameters/aws/imds_http_hop_limit
---

# imds_http_hop_limit

## Description
The `imds_http_hop_limit` parameter sets the EC2 Instance Metadata Service (IMDS) PUT response hop limit (`httpPutResponseHopLimit`) on the EC2 instances the Rack launches. It applies to the launch templates for the system node group, the build node group, and any additional node groups or additional build node groups, and to the `metadataOptions` of the Karpenter `EC2NodeClass` resources for workload, build, and additional NodePools.

The hop limit controls how many network hops an IMDSv2 token response can travel from the instance. A value of `1` keeps token responses on the node itself, so processes inside containers (which sit behind an extra network hop) cannot complete IMDSv2 token acquisition. Values of `2` or higher allow containerized processes, including pods, to obtain IMDSv2 tokens and read instance metadata.

The hop limit affects IMDSv2 token responses only. With [imds_http_tokens](/configuration/rack-parameters/aws/imds_http_tokens) at its default of `optional`, tokenless IMDSv1 requests still succeed from containers regardless of the hop limit. To restrict instance metadata access to node-level processes, set `imds_http_hop_limit=1` together with `imds_http_tokens=required`.

## Default Value
The default value for `imds_http_hop_limit` is `3`. This allows containerized workloads to reach IMDS through the extra hops that container networking introduces, preserving compatibility with applications that read instance metadata, such as AWS SDKs resolving credentials from the node role.

## Use Cases
- **Hardening**: Setting the hop limit to `1` (combined with `imds_http_tokens=required`) prevents App containers from reading node role credentials through IMDS, reducing the impact of a compromised workload. Set [pod_identity_agent_enable](/configuration/rack-parameters/aws/pod_identity_agent_enable) first, as described in [Restricting Metadata Access](#restricting-metadata-access).
- **Compatibility**: Keeping the default allows workloads without IRSA or EKS Pod Identity to keep using the node role credentials exposed through IMDS.

## Setting Parameters
To set the `imds_http_hop_limit` parameter, use the following command:
```bash
$ convox rack params set imds_http_hop_limit=1 -r rackName
Updating parameters... OK
```
Applying the change creates a new launch template version and triggers a rolling replacement of node group instances. When Karpenter is enabled, the updated `EC2NodeClass` resources cause Karpenter to replace nodes through drift, so new nodes carry the new metadata options.

## Restricting Metadata Access

Restricted metadata options here means `imds_http_hop_limit=1` together with `imds_http_tokens=required`. A hop limit of `1` with `imds_http_tokens=optional` needs none of the steps below.

With restricted options, Convox's own volume and load balancer controllers can no longer read the node role credentials:

| Component | Restricted, Rack before `3.26.1` | Restricted, Rack `3.26.1` or later |
|:----------|:---------------------------------|:-----------------------------------|
| EBS volumes, such as those of containerized `postgres`, `mysql` and `mariadb` Resources | New volumes are not provisioned and existing ones do not attach or detach, so a pod with a volume stays in `ContainerCreating` once it moves to another node | Works when `pod_identity_agent_enable=true` |
| Load balancer controller | Deploys fail, and new nodes are not registered with a router NLB | Works |
| EFS volumes, with [efs_csi_driver_enable](/configuration/rack-parameters/aws/efs_csi_driver_enable) set to `true` | `efs-sc`, `efs-sc-775` and `efs-sc-777` volumes are not created; `efs-sc-base` volumes are unaffected | Works when `pod_identity_agent_enable=true` |

On Rack version `3.26.1` or later, enable the Pod Identity Agent first and let that update finish, then restrict the metadata options:

```bash
$ convox rack params set pod_identity_agent_enable=true -r rackName
Updating parameters... OK
```

```bash
$ convox rack params set imds_http_tokens=required imds_http_hop_limit=1 -r rackName
Updating parameters... OK
```

To lift the restriction and turn the agent off, reverse the order, again waiting for the first update to finish:

```bash
$ convox rack params set imds_http_hop_limit=3 -r rackName
Updating parameters... OK
```

```bash
$ convox rack params set pod_identity_agent_enable=false -r rackName
Updating parameters... OK
```

The `convox` CLI at `3.26.1` or later enforces this order:

| Command | Result |
|:--------|:-------|
| `imds_http_tokens=required imds_http_hop_limit=1` while `pod_identity_agent_enable` is not `true` | Refused with a message that begins `imds_http_hop_limit=1 with imds_http_tokens=required requires pod_identity_agent_enable=true` |
| The same command with `pod_identity_agent_enable=true` added | Refused with the same message. Set the agent in an earlier command |
| `pod_identity_agent_enable=true` on a Rack that is already restricted without it | Accepted. Other parameters can still be changed on such a Rack |
| `pod_identity_agent_enable=false` while restricted, or together with any other parameter | Refused with a message that begins `pod_identity_agent_enable=false must be set in a call of its own` |
| `convox rack update <version>` from `3.26.1` or later to an earlier version while restricted | Refused with `cannot downgrade to <version> while imds_http_hop_limit=1 and imds_http_tokens=required are set.` Set `imds_http_hop_limit=3` first |

`--force` skips each of the checks in this table, though not the range check under [Additional Information](#additional-information). The checks read the stored parameters, not the Rack version, so on a Rack earlier than `3.26.1` the CLI accepts restricted options once the agent is set, and the controllers on that Rack still stop working. `convox rack install` does not run the checks.

## Additional Information
This parameter is available on AWS Racks since Rack version `3.13.8`.

Before lowering the value to `1` with `imds_http_tokens=required`, verify that workloads do not depend on IMDS. Pods that rely on the AWS SDK falling back to the node role for credentials, or that read the region or instance identity from IMDS, lose that access, whatever the `pod_identity_agent_enable` setting. Move them to IRSA or EKS Pod Identity ([`accessControl.awsPodIdentity`](/reference/primitives/app/service#accesscontrolawspodidentity)) first. To block pod access to IMDS without changing node-level metadata options, see [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled), and for build pods, [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled).

- **Value range**: EC2 accepts hop limit values from `1` to `64`. From CLI version `3.26.2`, `convox rack params set` refuses any other value, a decimal such as `1.0` included, before the Rack update starts, also with `--force`: `imds_http_hop_limit must be an integer from 1 to 64`. The check is in the CLI; run [`sudo convox update`](/reference/cli/update) to get it.
- **Build node override**: [karpenter_build_imds_hop_limit](/configuration/rack-parameters/aws/karpenter_build_imds_hop_limit) sets a separate hop limit for Karpenter build nodes. At its default of `0`, build nodes inherit the `imds_http_hop_limit` value.
- **Karpenter config override**: a `metadataOptions` block in [karpenter_config](/configuration/rack-parameters/aws/karpenter_config) replaces the default metadata options on the workload `EC2NodeClass`, including this hop limit.
- **Non-HA Racks**: on a Rack with `high_availability=false`, the CLI rejects setting `imds_http_hop_limit` in the same call as `karpenter_enabled=true`. Apply the hop limit change first, wait for the update to complete, then enable Karpenter.
- **Parameter group**: listed under the `security` group (`convox rack params -g security -r rackName`).

## See Also

- [imds_http_tokens](/configuration/rack-parameters/aws/imds_http_tokens)
- [pod_identity_agent_enable](/configuration/rack-parameters/aws/pod_identity_agent_enable)
- [karpenter_build_imds_hop_limit](/configuration/rack-parameters/aws/karpenter_build_imds_hop_limit)
- [karpenter_build_imds_tokens](/configuration/rack-parameters/aws/karpenter_build_imds_tokens)
- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled)
- [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled)
