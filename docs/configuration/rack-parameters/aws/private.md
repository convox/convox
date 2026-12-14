---
title: "private"
description: "The private AWS rack parameter places nodes in private subnets behind NAT gateways, an immutable setting that defaults to true."
slug: private
url: /configuration/rack-parameters/aws/private
---

# private

## Description
The `private` parameter specifies whether to place nodes in private subnets behind NAT gateways. This is a security best practice as it limits direct exposure to the internet, protecting the nodes from external threats.

**Note**: The `private` parameter is immutable and cannot be changed once a rack has been created. Ensure you set this parameter correctly during the initial rack setup based on your security and network requirements.

## Default Value
The default value for `private` is `true`.

## Use Cases
- **Enhanced Security**: By placing nodes in private subnets, you reduce the attack surface area as the nodes are not directly accessible from the internet.
- **Compliance Requirements**: Certain compliance standards may require that sensitive workloads run in private subnets.

## Setting Parameters
The `private` parameter must be configured at rack installation. Example:

| Key                    | Value                                         |
|------------------------|-----------------------------------------------|
| `private`  | `true` |

## Additional Information
When the `private` parameter is set to `true`, nodes are placed in private subnets, which enhances security by preventing direct access from the internet.

With `private=false`, Convox creates no private subnets, so a Rack whose subnets Convox created cannot use [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets) or [internal_router](/configuration/rack-parameters/aws/internal_router). The internal router's load balancer needs a subnet tagged `kubernetes.io/role/internal-elb`, which Convox puts on private subnets only, so the Rack update that turns `internal_router` on fails.

## See Also
- [internal_router](/configuration/rack-parameters/aws/internal_router)
- [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets)
- [private_subnets_ids](/configuration/rack-parameters/aws/private_subnets_ids)
