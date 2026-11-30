---
title: "private_subnets_ids"
description: "The private_subnets_ids AWS rack parameter sets the private subnet IDs used to create the Rack, defaulting to empty so Convox creates its own."
slug: private_subnets_ids
url: /configuration/rack-parameters/aws/private_subnets_ids
---

# private_subnets_ids

## Description
The `private_subnets_ids` parameter specifies the IDs of private subnets to use for creating the Rack. This is an advanced configuration parameter intended for edge use cases where the cluster needs to be installed into existing subnets.

## Default Value
The default value for `private_subnets_ids` is an empty string. When set to an empty string, Convox will automatically create private subnets within the VPC.

## Use Cases
- **Existing VPC Integration**: Use this parameter to integrate your Convox rack with existing private subnets in a VPC.
- **Custom Network Configuration**: Specify custom subnet IDs to meet specific network requirements and configurations.

## Setting Parameters
The `private_subnets_ids` parameter must be configured at rack installation. Example:

| Key                    | Value                                         |
|------------------------|-----------------------------------------------|
| `private_subnets_ids`  | `subnet-12345678,subnet-87654321,subnet-11223344` |

## Additional Information
When configuring `private_subnets_ids`, ensure that you also set the [vpc_id](/configuration/rack-parameters/aws/vpc_id) parameter and properly configure the VPC with a NAT gateway and route table. Additionally, configure the [public_subnets_ids](/configuration/rack-parameters/aws/public_subnets_ids) parameter, as the load balancer will use public subnets. With [high_availability](/configuration/rack-parameters/aws/high_availability) set to `true` (the default), pass exactly three subnets; any other count fails the install.

With [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets) set to `true`, the EKS control-plane network interfaces go in these subnets. That needs 2 or more of them, with at least one in every availability zone of `public_subnets_ids` and none in another zone.

On a [`private=true`](/configuration/rack-parameters/aws/private) Rack with [Karpenter](/configuration/scaling/karpenter), from Rack version `3.26.1` Karpenter launches nodes only in these subnets, so Karpenter nodes run only in the zones they cover. A zone with a public subnet and no private subnet gets no Karpenter nodes, and a `high_availability=false` Rack with one private subnet runs every Karpenter node in that subnet's zone. When a zone's private subnet runs out of addresses, launches in that zone fail instead of falling back to the public subnet. See [Subnet Selection](/configuration/scaling/karpenter#subnet-selection).

Using this parameter lets you place rack workloads into private subnets you already manage rather than having Convox create new ones. This advanced configuration is suitable when your internal services must run inside an existing private network layout.
