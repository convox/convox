---
title: "Password Security"
description: "Convox Console enforces password length and complexity requirements and supports GitHub sign-in to help meet security and SOC 2 controls."
slug: password-security
url: /management/password-security
---

# Password Security

Convox Console enforces password complexity requirements to help organizations meet security and compliance standards, including SOC 2 controls.

## Password Requirements

All Convox Console passwords must meet the following criteria:

- **Minimum length**: 12 characters
- **Complexity**: Must contain at least one uppercase letter, one lowercase letter, one number, and one special character

These requirements are enforced across all password flows, including:

- Account creation
- Password reset ("forgot password" flow)
- Password change (from account settings)

Passwords that do not meet these requirements will be rejected with a validation error.

## Third-Party Authentication

As an alternative to password-based authentication, Convox Console supports signing in with **GitHub**. Using GitHub authentication allows your organization to use GitHub's own password and authentication policies, including two-factor authentication (2FA).

If your organization requires stricter password policies than Convox enforces natively, using GitHub SSO can help satisfy those requirements indirectly.

## Rack API Access Record

From Rack version 3.26.1, the Rack API writes a record of every request it receives to the Rack's system logs: the credential used, the actor, the caller's address, and the command for an exec, run or shell. Read the records with [`convox rack audit`](/reference/cli/rack#rack-audit).

Through the Rack API, only the Rack API password and `admin` access tokens can read the records. Through the Console, only organization Administrators can. Anyone who can read the Rack's system logs in CloudWatch or Elasticsearch, or a [`syslog`](/configuration/rack-parameters/aws/syslog) destination, can read them as well.

The records are kept where the Rack itself can write. On AWS, for a copy the Rack cannot alter, set [`eks_log_types`](/configuration/rack-parameters/aws/eks_log_types) to `audit,authenticator` and point `syslog` at a destination outside the Rack.

To replace the Rack API password, see [rotate_api_password](/configuration/rack-parameters/aws/rotate_api_password). A password rotation does not revoke access tokens; `convox rack access key rotate` does.

## Compliance Considerations

For organizations undergoing compliance audits (e.g., SOC 2), the enforced password requirements align with common control frameworks:

- **Length**: Minimum of 12 characters satisfies most baseline length requirements.
- **Complexity**: Requiring an uppercase letter, lowercase letter, number, and special character addresses common complexity controls.

If your auditor requires documentation of Convox's password policy, you can reference this page as evidence of the enforced requirements.

For additional access control features, see [Console RBAC](/management/rbac) for role-based permission management and [Deploy Keys](/management/deploy-keys) for securing CI/CD access.
