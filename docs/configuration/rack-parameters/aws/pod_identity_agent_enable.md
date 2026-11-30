---
title: "pod_identity_agent_enable"
description: "The pod_identity_agent_enable AWS rack parameter installs the EKS Pod Identity Agent so pods can assume IAM roles directly, defaulting to false."
slug: pod_identity_agent_enable
url: /configuration/rack-parameters/aws/pod_identity_agent_enable
---

# pod_identity_agent_enable

## Description
The `pod_identity_agent_enable` parameter enables the AWS Pod Identity Agent in your EKS cluster. This feature allows Kubernetes pods to assume IAM roles directly, providing a more secure way to grant AWS permissions to your applications without using long-lived credentials or environment variables.

When enabled, this parameter installs the EKS Pod Identity Agent add-on, which serves pods the credentials of the IAM role associated with their Kubernetes service account.

From Rack version `3.26.1`, the Rack also uses EKS Pod Identity for its own EBS volume controller, and for its EFS volume controller when [efs_csi_driver_enable](/configuration/rack-parameters/aws/efs_csi_driver_enable) is `true`. See [Volume Controllers](#volume-controllers).

## Default Value
The default value for `pod_identity_agent_enable` is `false`.

## Use Cases
- **Enhanced Security**: Replace AWS access keys with IAM roles for pods, reducing the risk associated with long-lived credentials.
- **Fine-grained Access Control**: Apply precise IAM policies to specific services or components within your application.
- **Regulatory Compliance**: Meet security requirements by implementing the principle of least privilege for AWS resource access.
- **Simplified Credential Management**: Eliminate the need to manage and rotate AWS credentials within your applications.
- **Restricted instance metadata**: Keep volumes working with `imds_http_hop_limit=1` and `imds_http_tokens=required`. See [Restricting Metadata Access](/configuration/rack-parameters/aws/imds_http_hop_limit#restricting-metadata-access).

## Setting Parameters
To enable the AWS Pod Identity Agent, use the following command:
```bash
$ convox rack params set pod_identity_agent_enable=true -r rackName
Updating parameters... OK
```

To turn the agent off, set `false` in a command of its own:

```bash
$ convox rack params set pod_identity_agent_enable=false -r rackName
Updating parameters... OK
```

The `convox` CLI at `3.26.1` or later refuses `pod_identity_agent_enable=false` together with any other parameter, and while `imds_http_hop_limit=1` with `imds_http_tokens=required` is set. Set `imds_http_hop_limit=3` and let that update finish first. `--force` skips the check.

## Using with Applications
Once enabled at the rack level, you can configure services in your `convox.yml` file to use specific IAM policies:

```yaml
services:
  web:
    build: .
    port: 3000
    accessControl:
      awsPodIdentity:
        policyArns:
          - "arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryReadOnly"
          - "arn:aws:iam::aws:policy/AmazonS3ReadOnlyAccess"
          - "arn:aws:iam::123456789012:policy/MyCustomPolicy"
```

In this example, the `web` service is granted permissions defined in three AWS IAM policies:
1. Read-only access to ECR repositories
2. Read-only access to S3 buckets
3. A custom policy you've defined in your AWS account

See [accessControl.awsPodIdentity](/reference/primitives/app/service#accesscontrolawspodidentity) for the full syntax.

## Volume Controllers

On Rack version `3.26.1` or later with the agent on, the Rack's volume controllers use their own IAM roles instead of the node role:

| Controller | IAM role | Created when |
|:-----------|:---------|:-------------|
| EBS | `<rack>-ebs-csi`, IAM path `/convox/` | `pod_identity_agent_enable=true` |
| EFS | `<rack>-efs-csi`, IAM path `/convox/` | `pod_identity_agent_enable=true` and `efs_csi_driver_enable=true` |

The node role keeps its EBS and EFS permissions. Turning the agent off deletes these roles, and the controllers return to the node role.

Turning the agent on, or updating to `3.26.1` with the agent already on, restarts the EBS controller (and the EFS controller, when enabled) once.

- **Customer managed KMS keys:** the EBS controller signs its requests as `/convox/<rack>-ebs-csi` instead of `/convox/<rack>-nodes`. If your volumes are encrypted with a customer managed KMS key (the account's default EBS key, or `kmsKeyId` on a StorageClass), and you granted `<rack>-nodes` access to that key in an IAM policy or in the key policy, give `<rack>-ebs-csi` the same access. Until then new volumes are not created and encrypted volumes do not attach to a new node. Volumes on the AWS managed `aws/ebs` key need nothing. When the agent is turned off and the role is deleted, a managed policy you attached to `<rack>-ebs-csi` by hand is detached, and an inline policy is deleted.
- **Pod identity associations created by hand:** an update to `3.26.1` or later fails at the EBS or EFS add-on while a pod identity association created outside Convox exists for the `kube-system` service account `ebs-csi-controller-sa` or `efs-csi-controller-sa`. List them with `aws eks list-pod-identity-associations --cluster-name <rack> --namespace kube-system`, delete them with `aws eks delete-pod-identity-association`, and run the update again.

## Additional Information
- Convox creates one IAM role for each Service that sets `awsPodIdentity`, and one for each Timer that runs on such a Service, when the Release is promoted. The Pod Identity Agent serves the role's credentials; it does not create roles.
- The role is named `<rack>-<app>-<service>-<16 hex characters>`, cut to 62 characters when longer than 63, under IAM path `/convox/`. A Timer's role uses `timer-<timer>` in place of the service name.
- The first Release that adds `awsPodIdentity` to a Service, or adds a Timer on such a Service, waits about 90 seconds before its rollout starts, while AWS propagates the pod identity association. See [accessControl.awsPodIdentity](/reference/primitives/app/service#accesscontrolawspodidentity).
- Applications using Pod Identity don't need to include AWS credentials in their environment variables.
- When a pod starts, EKS adds environment variables that point the AWS SDK at the Pod Identity Agent, which serves temporary credentials for the role.
- This implementation uses EKS Pod Identity, which is the AWS-recommended approach for pod IAM access.
- A Service can still use IAM Roles for Service Accounts (IRSA) through an `eks.amazonaws.com/role-arn` entry in its [annotations](/reference/primitives/app/service#annotations).
- Each service can have different IAM policies attached, allowing for precise access control.

## See Also

- [accessControl.awsPodIdentity](/reference/primitives/app/service#accesscontrolawspodidentity) for granting IAM policies to a Service
- [imds_http_hop_limit](/configuration/rack-parameters/aws/imds_http_hop_limit) for restricting instance metadata access
- [imds_http_tokens](/configuration/rack-parameters/aws/imds_http_tokens)
- [efs_csi_driver_enable](/configuration/rack-parameters/aws/efs_csi_driver_enable)
- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled)
