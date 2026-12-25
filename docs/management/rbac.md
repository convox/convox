---
title: "Console RBAC"
description: "Role-based access control assigns granular roles and permission policies to users across the Console and CLI under a zero-trust model."
slug: rbac
url: /management/rbac
---

# Role-Based Access Control (RBAC)

The RBAC feature allows you to define granular access control by assigning specific roles and permission policies to users in your organization.

Users who have not been assigned a custom role retain a **Legacy Role** that preserves their original Console permissions. Organizations can create, test, and assign new roles at their own pace.

> Custom roles require a Pro plan or higher, and the number of custom roles depends on the plan. See [Plans and Limits](/management/plans-and-limits). On the Free and Basic plans, every Rack user in the organization is an Administrator with full access. Moving an organization to Free or Basic makes every user an Administrator and clears every role assignment.

> RBAC roles apply to both the Console and the CLI, ensuring unified permission management across interfaces.

> Restrict write access to the **Roles** resource. If a user has write access to roles, they could potentially modify or escalate their own permissions, undermining the security of the RBAC configuration. Follow the principle of least privilege to mitigate this risk.

## Creating Roles

Roles can be created or cloned using the **Roles** tab found on the **Users** page of the Console. To create a new role:

1. Go to **Organization > Users**.
2. Select the **Roles** tab.
3. Click **Create** to define a new role, or the clone icon on an existing custom role to start from a copy of it.
4. In the **Create Custom Role** dialog, enter a role name, add the role's policies with **Add Policy**, and click **Create Role**.

A role's name cannot be changed after it is created.

## Assigning Roles to Users

To assign a custom role to a user:

1. Go to **Organization > Users** and select the **Active Users** tab.
2. In the user's row, select the role from the dropdown.

![Active Users tab with a role dropdown for each member](/images/documentation/management/rbac/active-users.png)

## Pre-Created Roles

To make role assignment easier, Convox provides a set of **pre-created roles**. These roles come with pre-configured permissions and are managed by Convox to cover common use cases and best practices for platform access. The managed roles apply to both the Console and CLI, ensuring consistent permissions across interfaces. The Rack roles are listed below from least to most privileged, followed by the role for Convox Cloud members.

### ReadOnly

The **ReadOnly** role has read access to every resource type and write access to none.

### DeveloperV2

The **DeveloperV2** role is focused on application development and deployment. This role grants control over applications while providing read-only visibility into certain organizational resources.

A DeveloperV2 can:
- **Write Applications**: Full control over application deployment and management.
- **Write Jobs**: Full control over jobs.
- **Write Support**: Open support tickets from the Console.
- **Read Racks**: View-only access to rack details. Actions that need Rack write are listed under [Rack Read and Rack Write](#rack-read-and-rack-write).

### OperatorV2

The **OperatorV2** role builds on the **DeveloperV2** role by adding permissions to manage infrastructure and organizational workflows, with read-only access to Jobs. Operators can perform day-to-day management of key systems and settings without having full control over sensitive areas like billing or user management.

An OperatorV2 can:
- **Write Applications**: Full control over application deployment and management.
- **Write Racks**: Full control over infrastructure and rack configurations.
- **Write Integrations**: Full control over external integrations.
- **Write Workflows**: Full control over workflows.
- **Write Support**: Open support tickets from the Console.
- **Read Audit Logs**: View-only access to audit logs for monitoring and compliance.
- **Read Jobs**: View-only access to job statuses and logs.

### Administrator

The **Administrator** role builds on the **OperatorV2** role and provides full access across all resources and permissions within the platform.

An Administrator can:
- **Write All Resources**: Full control over all platform resources, including:
  - Billing
  - Users
  - Audit Logs

### CloudUser

The **CloudUser** role is for members who work only with [Convox Cloud](/cloud). It gives access to Cloud Machines and their Apps, and no access to Racks, Kubectl Access, Organization Settings or Support. Invite a member with this role from **Invite > Cloud Users** on the **Users** page. A Cloud invite always uses the CloudUser role, and the member does not count toward the plan's user seats.

## Defining Role Permissions

Each role can have multiple permission policies. Every policy consists of:
- **Resource Type**: The type of resource the permission applies to.
- **Resource Name**: The specific name of the resource (when applicable).
- **Actions**: Whether the permission grants `read-only` or `write` access.

> Not all resource types take a resource name. For example, a **Billing** policy offers only `allow-all` and `deny-all`.

### Resource Types

Here are the available resource types that can be selected when defining permissions:

- All Resources
- Application Secrets
- Applications
- Audit Logs
- Billing
- Integrations
- Jobs
- Kubectl Access
- Organization Settings
- Racks
- Roles
- Support
- Users
- Workflows

### Relation Between Rack and App Permissions

**Rack** permissions and **App** permissions are related. A user must have access to the **Rack** to make use of **App** permissions. If a user is granted app-level permissions but lacks permissions for the associated rack, the app permissions will not grant access. Rack permissions act as a foundational requirement for app-related actions.

### Rack Read and Rack Write

Read access to a Rack shows the Rack, its parameters without credential values such as `docker_hub_password` and `webhook_signing_key`, its update history, and the status of each install, update and uninstall. These actions need write access to the Rack:

| Action | Access needed |
|--------|---------------|
| View the logs of a Rack install, update or uninstall | Rack write. With read access, the log dialog says the logs need write access to the Rack |
| Read the Rack's stored Terraform state through the CLI, which `convox rack mv` copies when it moves a Rack out of the Console | Rack write |
| Any write action on the App named `system`, which is the Rack's own namespace, such as `convox exec`, `convox run`, `convox scale` or stopping a Process | Rack write, in addition to App write |

| Pre-created role | Rack access |
|------------------|-------------|
| Administrator, OperatorV2, and the legacy Operator and Developer roles | Write |
| DeveloperV2, ReadOnly | Read |

### Resource Name Options

Each policy selects its resources with one of these options:

| Option | Selects | Offered for |
|--------|---------|-------------|
| `resource name` | One resource, picked from a dropdown | Racks, Applications, Application Secrets, Workflows |
| `list` | Several resources, picked from a dropdown | Racks, Applications, Application Secrets, Workflows |
| `regex` | Every resource whose name matches a regular expression | Applications, Application Secrets |
| `allow-all` | Every resource of the type | Every resource type |
| `deny-all` | No resource of the type | Every resource type |

### Actions

Each policy grants either `read-only` or `write` access, and `write` includes read access. **Kubectl Access** offers `write` only, and **Application Secrets** offers `read-only` only. If access is not explicitly defined, it defaults to denial, following a zero-trust approach.

### Zero Trust Model

RBAC operates under a zero-trust model. This means if no permission is granted, the user has no access to the resource. This ensures that only explicitly allowed actions and resource accesses are permitted.

### All Resources Type

Permissions set for the **All Resources** type are evaluated last: they apply only to resource types that have no policy of their own. A resource type with its own policy never falls back to **All Resources**. This allows you to use **All Resources** as a base template (e.g., read access) and then override it with more specific policies like `deny-all` for certain resources.

A custom role grants sandbox actions only through its **All Resources** policy, because the role editor has no sandbox resource type. The role also needs Read on the sandbox's Rack. See [Sandbox Authentication](/sandboxes/authentication).

## Application Secrets

An **Application Secrets** policy limits which Apps a role can read secret values from. The role still reads its Apps, and the Console, the CLI and deploy keys with that role show `****` in place of the secret values of every App the policy does not allow.

The secret environment variables of an App are the keys on its mask list. Edit the list with [`convox env mask set`](/reference/cli/env#env-mask-set), or with **Secret keys** on the App's **Environment** page in the Console.

The policy takes the same Resource Name options as an Applications policy, and `read-only` is its only action.

### Who Sees Secret Values

| Role | Sees the secret values of an App |
|------|----------------------------------|
| No Application Secrets policy, which includes every pre-created role | Yes |
| The policy allows the App | Yes |
| The policy does not allow the App, and the role can write the App | Yes |
| The policy does not allow the App, and the role cannot write the App | No |

- The policy grants access and does not deny by itself. A role with no Application Secrets policy sees every value it can read. A role whose policy names only `web` sees the secrets of the Apps named `web`, on every Rack the role can read, and of no other App. To hide the secrets of every App, use `deny-all`.
- An **All Resources** policy does not count as an Application Secrets policy.
- A role that can write an App always sees its values, whatever the policy says.

### What Is Hidden

| A role that cannot see an App's secrets reads | And gets |
|-----------------------------------------------|----------|
| `convox env`, `convox releases info`, the App's **Environment** page | `****` for the keys on the mask list |
| The **Env** tab of a Service in the Console | `****` for every value |
| `convox config get` | `****` |
| `convox ps` | `****` as the command |
| `convox resources`, `convox rack resources` | `****` as the URL |
| `convox builds export`, `convox resources export`, `docker pull` through the Rack's registry proxy | Refused with `you don't have the Application Secrets permission needed to read <path>` |

With nothing on the mask list, environment values show. Service environment, config contents, Resource URLs and Process commands are hidden whatever is on the list.

### Version Requirements

The policy is a Console feature and works with every Rack version. The mask list has these requirements:

| To | You need |
|----|----------|
| Mark keys with `convox env mask set` | CLI version `3.24.5` or later and Rack version `3.19.7` or later |
| Mark keys on the **Environment** page | Rack version `3.19.7` or later |

A V2 Rack, or a V3 Rack before `3.19.7`, keeps no mask list. On those Racks a role that cannot see an App's secrets gets `****` for every key.

### What the Policy Does Not Cover

- **Kubectl Access**, write access to **Racks** and write access to **Workflows** can still reach the values. Do not give them to a role that must not see secrets.
- Environment set on a Workflow is not covered. It shows to roles with read access to Workflows or Jobs.
- Logs are not filtered. A secret that an App prints shows in its logs.
- On Convox Cloud Machines the policy covers the Console pages and not the CLI.

### Example: Read Access Without Secrets

The role `support-readonly` reads every Rack and App and sees no secret value:

| Resource Type | Resource Name | Actions |
|---------------|---------------|---------|
| Racks | `allow-all` | `read-only` |
| Applications | `allow-all` | `read-only` |
| Application Secrets | `deny-all` | `read-only` |

![Create Custom Role dialog with an Application Secrets policy set to deny-all](/images/documentation/management/rbac/application-secrets.png)

A member with this role opens every App and reads its logs, Processes and Releases, with `****` in place of the values described above. To let the role read the secrets of one App, change the Application Secrets policy from `deny-all` to `resource name` and pick that App. The policy matches the App name on every Rack, although the dropdown shows `rack/app`: picking `staging/api` also shows the secrets of an App named `api` on every other Rack the role can read.

## Common Role Patterns

Below are common patterns for role creation using RBAC, addressing specific use cases within an organization.

### 1. Non-Billing Administrator

This role provides administrative-level write access to all resources except for the **Billing** page, where the user is denied access. Additionally, the role has read-only access to the **Users** and **Roles** resources, which is helpful for auditing and oversight without the ability to modify roles.

| Resource Type | Resource Name | Actions |
|---------------|---------------|---------|
| All Resources | `allow-all` | `write` |
| Billing | `deny-all` | `write` |
| Users | `allow-all` | `read-only` |
| Roles | `allow-all` | `read-only` |

A `deny-all` policy matches no resource, so the action beside it has no effect.

![Create Custom Role dialog for the non-billing-admin role](/images/documentation/management/rbac/non-billing-admin.png)

### 2. Engineer with Limited Write Access

This role gives an engineer write access to manage deployments and jobs across multiple applications but does not allow modifications to **Racks** or **Organization Settings**. This is useful for teams that need to deploy code and manage app-specific jobs but should not alter infrastructure-level settings.

| Resource Type | Resource Name | Actions |
|---------------|---------------|---------|
| Racks | `allow-all` | `read-only` |
| Applications | `allow-all` | `write` |
| Support | `allow-all` | `write` |
| Jobs | `allow-all` | `write` |
| Workflows | `allow-all` | `read-only` |

![Create Custom Role dialog for the engineer-limited role](/images/documentation/management/rbac/engineer-limited.png)

### 3. Read-Only Auditor

This role is designed for compliance or auditing purposes. The user is granted read access to all resources, ensuring they can review configurations, logs, and settings but cannot make any modifications. This is ideal for security audits or compliance checks where full visibility is required without the ability to change anything.

| Resource Type | Resource Name | Actions |
|---------------|---------------|---------|
| All Resources | `allow-all` | `read-only` |

![Create Custom Role dialog for the auditor role](/images/documentation/management/rbac/auditor.png)

This role has no Application Secrets policy, so it reads secret values too. To hide them, add an [Application Secrets](#application-secrets) policy with `deny-all`.

These examples showcase the flexibility of RBAC in managing user access based on common organizational roles and responsibilities.

## Admin-Only Operations

A small set of sensitive operations require an **admin** role, which sits above the standard `Read`/`Write` actions. These checks are enforced by the rack itself, not only the Console UI, so they apply equally to Console users, CLI users authenticating with the rack password, and direct API callers using a JWT.

Only the **Administrator** role satisfies these checks. The pre-created **OperatorV2** and **DeveloperV2** roles do not, and a custom role does not satisfy them even if it grants `Write` access on the **All Resources** type. Administrator is the top-level role for sensitive operations such as billing, budget cap changes, and webhook signing key rotation; `Write` permissions cover day-to-day resource work without granting these.

Admin-only operations include:

- **Budget cap mutations** such as setting a monthly cap, the at-cap action, or a pricing adjustment, and clearing a budget or clearing the auto-restore cooldown. An under-privileged caller receives a `403` response, for example:

  ```
  403 AppBudgetSet: admin role required to set budget cap
  403 AppBudgetClear: admin role required to remove budget config
  ```

  For the full list of which budget operations require admin versus read/write access, see [Budget Caps → Authorization](/management/budget-caps#authorization).

- **Revealing the webhook signing key** in Console under Rack > Settings. Non-admin users see a masked value only. See [Rack Roles](/console/rack-roles) for details.

When a user authenticates with the rack password instead of a Console identity, the request is treated as an admin request. Scripted flows that use the rack password can therefore perform admin-only operations even when the person running them has a narrower RBAC role. If this is a concern, use JWT-based access for scripted flows and keep the rack password tightly scoped.

## Deploy Keys and RBAC

With the RBAC update, you can assign custom roles to [Deploy Keys](/management/deploy-keys), allowing deploy keys to have more flexible permissions. Deploy keys are API keys designed for use in CI environments or other remote systems.

> A deploy key uses its role's **Racks**, **Applications**, **Application Secrets**, **Workflows**, **Integrations** and **Kubectl Access** policies, and reaches Cloud Machines only through an **All Resources** policy. See [A Role That Reaches a Cloud Machine Needs Machine Access](/management/deploy-keys#a-role-that-reaches-a-cloud-machine-needs-machine-access). Policies such as **Users** or **Billing** do not apply to deploy keys.

By assigning a custom role to a deploy key, you can extend its default capabilities to include additional commands beyond the predefined set. This lets you configure deploy keys with specific permissions tailored to your organizational needs.

For more information on how to create and use deploy keys, visit the [Deploy Keys documentation](/management/deploy-keys).

## Summary

With RBAC, you can now:
- Create custom roles with fine-grained permissions.
- Assign roles to users from the **Active Users** tab.
- Define permissions for different resource types, including applications, billing, and Kubernetes access.
- Use the zero-trust model to ensure that only allowed actions are permitted.
- Extend Deploy Key functionality by assigning custom roles for more flexible use cases.

By setting up permissions correctly, your organization can achieve tighter security controls and more flexible user access management.

## See Also

- [Password Security](/management/password-security) for configuring password policies and authentication security
- [Plans and Limits](/management/plans-and-limits) for the number of custom roles on each plan
- [env mask](/reference/cli/env#env-mask) for the list of secret keys an Application Secrets policy hides
- [Rack Roles](/console/rack-roles) for the organization-administrator gate that controls sensitive rack-tier operations (e.g. the `webhook_signing_key` reveal in Console)
