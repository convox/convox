---
title: "pod_security_mode"
description: "The pod_security_mode Azure rack parameter sets how Kubernetes applies the standard chosen by pod_security_standard: warn (default), audit or enforce."
slug: pod_security_mode
url: /configuration/rack-parameters/azure/pod_security_mode
---

# pod_security_mode

## Description

The `pod_security_mode` parameter selects how Kubernetes applies the Pod Security Standard chosen by [pod_security_standard](/configuration/rack-parameters/azure/pod_security_standard) to App namespaces.

When a standard is set, the Rack labels each App namespace `pod-security.kubernetes.io/<mode>: <standard>` on that App's next deploy, and Kubernetes evaluates the App's pods against the standard in the selected mode:

- `warn` (default): the Kubernetes API returns warnings for non-conforming pods. Never blocks a deploy.
- `audit`: violations are recorded as annotations in the cluster audit log. Never blocks a deploy.
- `enforce`: non-conforming pods are rejected at admission. A deploy whose pods violate the standard fails.

This parameter has no effect while `pod_security_standard` is empty. The mode is Rack-wide; there is no per-App override.

## Default Value

The default value is `warn`. Because `pod_security_standard` defaults to empty, Racks that do not opt in apply no namespace label and see no change in behavior. Once a standard is set, `warn` surfaces violations without blocking any deploy.

## Setting the Parameter

```bash
$ convox rack params set pod_security_mode=audit -r rackName
Updating parameters... OK
```

Changing the value triggers a Rack update that reconfigures the Rack API. The new mode applies to each App namespace on that App's next deploy.

Move to `enforce` gradually: start at `warn`, review the admission warnings, move to `audit`, and set `enforce` only when no workload reports a violation. Setting `enforce` while a standard is active prints a CLI warning describing the impact.

If `enforce` blocks deploys, set `pod_security_mode=warn` to recover. The standard remains applied in warn mode, so it no longer rejects pods and Apps deploy again.

## Additional Information

- **Validation:** must be `warn`, `audit`, or `enforce`. The CLI rejects any other value with `param 'pod_security_mode' must be 'warn', 'audit', or 'enforce'`. The parameter is not clearable: an empty value is rejected with `param 'pod_security_mode' requires an explicit value (omit to keep current)`.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first. On a Rack below `3.26.3` the parameter has no effect, and the Rack update removes it with `NOTICE: removing parameters not supported by version <version>: pod_security_mode`.
- **Existing Apps:** an App's namespace takes a new mode at that App's next promote. `convox apps lock` and `convox apps unlock` each promote the App's active Release again, so either one applies the mode without a deploy.
- **Builds under enforce:** each App's Builds run in a dedicated per-App build namespace, so `convox build` and `convox deploy` continue to work without changes. While a Build runs, its build pod does not appear in `convox ps` for the App; Build output and logs are unaffected. In `warn` and `audit` modes, Builds run in the App namespace as before. Builds also route to the build namespace while an App namespace still carries an `enforce` label after leaving `enforce` mode, so Builds keep working through the transition.
- **`restricted` with `enforce`** rejects a default Convox Service pod. Every Service must set a conforming [securityContext](/reference/primitives/app/service) in `convox.yml` before enforcing `restricted`. `baseline` with `enforce` passes a default Service.
- **Downgrade:** downgrading below `3.26.3` removes the parameter with the same `NOTICE`. Each App namespace keeps its label until that App's next promote. After `enforce`, the downgraded Rack prints no log for a running Build of an App until that App's next promote. A Rack managed through the Console keeps the stored value and applies it again on the next update to `3.26.3` or later. A self-managed Rack drops the value, so set it again after upgrading.
- **Providers:** AWS, GCP, Azure, DigitalOcean and metal. See [AWS](/configuration/rack-parameters/aws/pod_security_mode), [GCP](/configuration/rack-parameters/gcp/pod_security_mode) and [DigitalOcean](/configuration/rack-parameters/do/pod_security_mode). On metal Racks, set it through the CLI. Local Racks do not accept it.
- The parameter configures the Rack API and creates no cloud resources.

## See Also

- [pod_security_standard](/configuration/rack-parameters/azure/pod_security_standard)
- [Service securityContext](/reference/primitives/app/service)
