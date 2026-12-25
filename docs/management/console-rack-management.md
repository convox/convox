---
title: "Console Rack Management"
description: "Move a CLI-installed rack into a Convox Console organization with convox rack mv so teammates can update and manage it together."
slug: console-rack-management
url: /management/console-rack-management
---
# Console Rack Management

## Console vs Locally Managed Racks

When you install a Rack from your CLI, the Terraform state (and subsequently the ability to update it) is kept locally. If you want your teammates to be able to manage, interact and update the Rack with you, you should move the Rack to be owned by an organization within the Convox Console.

> Create a free Convox account if you don't already have one, sign up [here](https://console.convox.com/signup). We recommend using your company email address if you have one, and using your actual company name as the organization name. Make sure you have logged in to your Convox account from the CLI by copying the login command from the web console.

## Moving your Rack to the Console

A CLI installed Rack will have a Rack name with no organization prefix:
```bash
    $ convox racks
    NAME               PROVIDER  STATUS
    staging            gcp       running
```
You can transfer the Rack state to the Console by using the `rack mv` command. Use the organization name you created in the Console as the prefix before the Rack name you wish to move to:
```bash
    $ convox rack mv staging acme/staging
    moving rack staging to acme/staging... OK

    $ convox racks
    NAME               PROVIDER  STATUS
    acme/staging       gcp       running
```
The Rack now appears in the Convox Console, and teammates logged into the same organization see it from their own CLI. Teammates with write access to the Rack can update it from their CLI or the Console and view its update logs. See [Rack Read and Rack Write](/management/rbac#rack-read-and-rack-write) for what read access allows.

Before the Console can update the Rack, attach a runtime integration to it in **Rack Settings**. See [Attach a Runtime Integration](/management/import-rack#attach-a-runtime-integration).

### Moving an AWS Rack

Due to an underlying issue with the way that AWS manages permissions when installing Racks, AWS-based Racks unfortunately need a further step before being able to be moved effectively. We have a longstanding bug report open with AWS to resolve this.

- First, go to your IAM console within AWS and find and copy the ARN of the ConsoleRole. It will look like `arn:aws:iam::YOURACCOUNTID:role/convox-YOURORGID-ConsoleRole-0000000000`. If there is an additional `convox/` between `role/` and the `convox-YOURORGID-ConsoleRole-0000000000`, you should not include that part.
- On your local machine, point `kubectl` at the EKS cluster with `export KUBECONFIG=~/.kube/config.aws.RACKNAME` (replacing `RACKNAME` with the name of your Rack)
- run `kubectl edit configmap/aws-auth -n kube-system`
- Add a new item to mapRoles that looks like this, replacing the `rolearn` with the full ARN of their ConsoleRole that you noted from the first step.

```yaml
    - rolearn: arn:aws:iam::YOURACCOUNTID:role/convox-YOURORGID-ConsoleRole-0000000000
      username: convox-console
      groups:
      - system:masters
```

## Moving your Rack from the Console

You can move any Console-managed Rack back to being locally managed only with the same command. Moving a Rack out of the Console needs write access to the Rack:
```bash
    $ convox rack mv acme/staging staging
    moving rack acme/staging to staging... OK

    $ convox racks
    NAME               PROVIDER  STATUS
    staging            gcp       running
```
Terraform state will be transferred to your local machine for exclusive management.

The Rack must be a V3 Rack with no Workflows attached, and the CLI must not already have a Rack of that name on your machine. See [Moving a Rack Back to CLI](/management/import-rack#moving-a-rack-back-to-cli) for every requirement and [rack mv Errors](/management/import-rack#rack-mv-errors) for what each refusal means.

## Access rack cluster in the EKS UI (AWS only)
You can view the Kubernetes resources deployed to your cluster with the AWS Management Console.

### Steps:

- Create a Kubernetes clusterrolebinding that is bound to a Kubernetes clusterrole that has the necessary permissions to view the Kubernetes resources. To learn more about Kubernetes roles and role bindings, see [Using RBAC Authorization in the Kubernetes documentation](https://kubernetes.io/docs/reference/access-authn-authz/rbac/). You can apply one of the following manifests to your cluster that create a role and role binding or a cluster role and cluster role binding with the necessary Kubernetes permissions*:
```bash
kubectl apply -f https://s3.us-west-2.amazonaws.com/amazon-eks/docs/eks-console-full-access.yaml
```
- Make sure that the eks:AccessKubernetesApi, and other necessary IAM permissions to view Kubernetes resources, are assigned to either the user that you sign into the AWS Management Console with, or the role that you switch to once you've signed in to the console.
The following example policy includes the necessary permissions for a user or role to view Kubernetes resources for all clusters in your account. Replace `111122223333` with your account ID.
```json
{
    "Version": "2012-10-17",
    "Statement": [
        {
            "Effect": "Allow",
            "Action": [
                "eks:ListFargateProfiles",
                "eks:DescribeNodegroup",
                "eks:ListNodegroups",
                "eks:ListUpdates",
                "eks:AccessKubernetesApi",
                "eks:ListAddons",
                "eks:DescribeCluster",
                "eks:DescribeAddonVersions",
                "eks:ListClusters",
                "eks:ListIdentityProviderConfigs",
                "iam:ListRoles"
            ],
            "Resource": "*"
        },
        {
            "Effect": "Allow",
            "Action": "ssm:GetParameter",
            "Resource": "arn:aws:ssm:*:111122223333:parameter/*"
        }
    ]
}
```
- For more information about adding users or roles to the aws-auth ConfigMap, see [Add IAM users, roles, or AWS accounts to the ConfigMap](https://docs.aws.amazon.com/eks/latest/userguide/add-user-role.html#aws-auth-users).

    1. Open the ConfigMap for editing:  `kubectl edit -n kube-system configmap/aws-auth`
    2. Add the mappings to the aws-auth ConfigMap, but don't replace any of the existing mappings. The following example adds mappings between IAM users and roles with permissions added in the first step and the Kubernetes groups created in the previous step:
    - The `my-console-viewer-role` role and the eks-console-dashboard-full-access-group.
    - The my-user user and the eks-console-dashboard-restricted-access-group.

These examples assume that you attached the IAM permissions in the first step to a role named `my-console-viewer-role` and a user named `my-user`. Replace `111122223333` with your account ID.
```yaml
apiVersion: v1
data:
  mapRoles: |
    - groups:
      - eks-console-dashboard-full-access-group
      rolearn: arn:aws:iam::111122223333:role/my-console-viewer-role
      username: my-console-viewer-role
  mapUsers: |
    - groups:
      - eks-console-dashboard-restricted-access-group
        userarn: arn:aws:iam::111122223333:user/my-user
        username: my-user
```
### Warning
When you edit the `aws-auth` ConfigMap, proceed with caution, if you misconfigure it, you can lock the user out of their rack.

> **Racks on 3.24.7+** can use [`eks_access_entries`](/configuration/rack-parameters/aws/eks_access_entries) to manage cluster access via the AWS API instead of the `aws-auth` ConfigMap. EKS Access Entries are AWS-managed, provide CloudTrail audit logging, and cannot be accidentally deleted through Kubernetes operations.

## Console Rack Metrics

The Console charts each Rack's CPU and memory utilization, as a percentage of the allocatable capacity across the Rack's nodes.

| Provider | Rack charts |
|----------|-------------|
| AWS | Yes |
| GCP, Azure | Rack version 3.26.1 or later |
| Digital Ocean, metal, local | No |

The Rack API keeps the last 3 hours of data. The history starts empty whenever the Rack API restarts, which every Rack update does, and fills again over the next 3 hours.

## See Also

- [CLI Rack Management](/management/cli-rack-management) for managing racks from the command line
- [RBAC](/management/rbac) for configuring access controls
- [Rack Settings](/console/rack-settings)
