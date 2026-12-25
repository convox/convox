---
title: "Import a Rack into Console"
description: "Import a locally managed rack into the Console with convox rack mv so any organization member can update and manage it, including the AWS IAM step."
slug: import-rack
url: /management/import-rack
---
# Import a Rack into Console

A Rack installed from the CLI is managed locally. Terraform state lives on the machine that created it, and only that machine can update it. Importing the Rack into the Console transfers state management to your organization so any team member with access can manage, update, and interact with the Rack.

## Prerequisites

- A Convox Console account. [Sign up](https://console.convox.com/signup) if you do not have one.
- An organization in the Console. Use your company name as the organization name.
- The CLI logged in to your Console account (`convox login`).
- A locally installed Rack in `running` status.
- For AWS Racks: access to the AWS IAM console for the target account.

## Check Current Rack Status

Verify the Rack is locally managed (no organization prefix) and running:

```bash
$ convox racks
```

Output for a locally managed Rack:

```text
NAME               PROVIDER  STATUS
staging            aws       running
```

## Move the Rack to Console

Use `convox rack mv` to transfer the Rack. The destination uses the format `<organization>/<rack-name>`:

```bash
$ convox rack mv staging acme/staging
moving rack staging to acme/staging... OK
```

The Rack name must remain the same. Only the organization prefix changes. Your role in the organization needs `write` access to all Racks.

After the move completes, verify:

```bash
$ convox racks
```

```text
NAME               PROVIDER  STATUS
acme/staging       aws       running
```

The Rack now appears in the Console under the `acme` organization. Team members with access to the organization can see and manage the Rack from their own CLI or from the Console.

## Attach a Runtime Integration

A Rack moved into the Console has no runtime integration attached, and the Console needs one to update the Rack or change its parameters. Until one is attached, an update is refused with `rack not associated with runtime`.

1. In the Console, open the Rack and select **Rack Settings**.
2. In **General Settings**, choose the integration for the Rack's cloud account under **Runtime**.
3. Click **Save Changes**.

You can also attach it from the CLI. Both commands act on the Rack selected with `convox switch`:

```bash
$ convox switch acme/staging
Switched to acme/staging
$ convox rack runtimes
ID                                    TITLE
20e58437-fab7-4124-aa5a-2e5978f1149e  123456789012
$ convox rack runtime attach 20e58437-fab7-4124-aa5a-2e5978f1149e
OK
```

If the organization has no runtime integration for that cloud account yet, create one first. See [Integrations](/console/integrations).

## AWS Racks: Additional IAM Step

AWS Racks require an additional step to grant the Console role access to the EKS cluster. This is due to how AWS manages Kubernetes authentication through the `aws-auth` ConfigMap.

1. In the AWS IAM console, find the ConsoleRole ARN. It looks like:
   ```text
   arn:aws:iam::ACCOUNT_ID:role/convox-ORG_ID-ConsoleRole-XXXXXXXXXX
   ```
   If the ARN contains an extra `convox/` path prefix between `role/` and the role name, omit that prefix.

2. Get `kubectl` access to the Rack:
   ```bash
   $ convox rack kubeconfig -r rackName > ~/.kube/config
   ```

3. Save a backup of the current ConfigMap:
   ```bash
   $ kubectl get configmap/aws-auth -n kube-system -o yaml > aws-auth-backup.yaml
   ```

4. Edit the `aws-auth` ConfigMap:
   ```bash
   $ kubectl edit configmap/aws-auth -n kube-system
   ```

5. Add a new entry to `mapRoles`:
   ```yaml
   - rolearn: arn:aws:iam::ACCOUNT_ID:role/convox-ORG_ID-ConsoleRole-XXXXXXXXXX
     username: convox-console
     groups:
     - system:masters
   ```

**Warning:** Editing the `aws-auth` ConfigMap incorrectly can lock users out of the cluster. Proceed with caution and verify the existing entries before saving.

GCP, Azure, and DigitalOcean Racks do not require this step.

## What Changes After Import

| Aspect | Before (CLI-managed) | After (Console-managed) |
|--------|---------------------|------------------------|
| Terraform state | Stored locally on your machine | Stored in the Console |
| Updates | Only the installing machine can update | Any team member with access can update |
| Visibility | Only visible to the local CLI user | Visible to all organization members |
| Console features | Not available | Full Console access: deploy workflows, RBAC, audit logs, metrics dashboard, GPU telemetry, cost tracking |

## Moving a Rack Back to CLI

Transfer a Console-managed Rack back to local management:

```bash
$ convox rack mv acme/staging staging
moving rack acme/staging to staging... OK
```

Terraform state transfers to your local machine for exclusive management.

| Requirement | Detail |
|-------------|--------|
| Write access to the Rack | The Console gives the Rack's Terraform state only to a role with Rack write. See [Rack Read and Rack Write](/management/rbac#rack-read-and-rack-write) |
| A V3 Rack | A V2 Rack has no Terraform state to move |
| No Workflows attached | Remove the Rack from its Workflows first |
| A free Rack name on this machine | The CLI must not already have a Rack named `staging` |
| Terraform installed on this machine | Without it the command fails with `terraform required` |

## rack mv Errors

| Error | Cause |
|-------|-------|
| `rack name must remain same` | The Rack name differs between the two arguments |
| `no such organization: <organization>` | Moving to the Console: you are not a member of an organization with that name |
| `rack name taken: <name>` | Moving to the Console: the organization already has a Rack with that name |
| `rack <from> has dependencies and can not be moved` | Moving out of the Console: the Rack has Workflows attached |
| `state is locked for rack: <organization>/<rack> reason: rack is updating` | Moving out of the Console: the Rack is updating. The reason reads `rack is installing` or `rack is uninstalling` in those states. Wait for it to finish |
| `rack <from> has no terraform state to move; a rack in the Console must be a V3 rack you have write access to` | Moving out of the Console: your role has read access to the Rack and not write access, the Rack is a V2 Rack, the Rack was added to the Console by host and password, or its install failed before any state was saved. Nothing was created on your machine. CLI version `3.26.3` or later |
| `rack name in use: <name>` | Moving out of the Console: a Rack with that name already exists on this machine. With CLI version `3.26.3` or later the existing Rack is kept as it is |
| `rack <to> was created but <from> could not be removed: <cause>` | The Rack now exists on both sides, and both manage the same infrastructure. Remove one of the two before you update the Rack from either side. CLI version `3.26.3` or later |

## Limitations

- The Rack name cannot change during the move. `convox rack mv staging acme/production` is not supported.
- A Rack in the Console that has Workflows attached cannot be moved out of the Console until it is removed from those Workflows.
- A Rack in the Console cannot be moved while it is installing, updating or uninstalling.
- After importing a Rack, attach a runtime integration before the Console can update it. For an AWS Rack, also complete the IAM step above.

## See Also

- [Console Rack Management](/management/console-rack-management) for full details on Console vs. CLI management
- [CLI Rack Management](/management/cli-rack-management) for managing Racks from the command line
- [RBAC](/management/rbac) for configuring team access controls
