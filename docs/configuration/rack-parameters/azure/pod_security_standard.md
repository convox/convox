---
title: "pod_security_standard"
description: "The pod_security_standard Azure rack parameter applies a Kubernetes Pod Security Standard, baseline or restricted, to every App namespace on the Rack."
slug: pod_security_standard
url: /configuration/rack-parameters/azure/pod_security_standard
---

# pod_security_standard

## Description

The `pod_security_standard` parameter applies a Kubernetes [Pod Security Standard](https://kubernetes.io/docs/concepts/security/pod-security-standards/) to every App namespace on the Rack. When a standard is set, the Rack adds the `pod-security.kubernetes.io/<mode>: <standard>` label to each App namespace on that App's next deploy, and Kubernetes evaluates the App's pods against the standard in the mode selected by [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode).

- `baseline`: blocks the most common privilege escalations (privileged containers, host namespaces, host ports, hostPath mounts). A default Convox Service pod passes `baseline`.
- `restricted`: additionally requires pods to run as non-root, set a seccomp profile, disallow privilege escalation, and drop all capabilities. A default Convox Service pod does not meet `restricted`, so every Service needs a conforming [securityContext](/reference/primitives/app/service) in `convox.yml` before `restricted` can be enforced.

The standard is Rack-wide and evaluates every pod in each App namespace, including Services, Timers, and `convox run` processes. There is no per-App override, and Rack system namespaces are not labeled.

## Default Value

The default value is empty. With no standard set, App namespaces carry no Pod Security Admission label and admission behavior is unchanged, so updating an existing Rack to `3.26.3` changes nothing until you opt in.

## Setting the Parameter

```bash
$ convox rack params set pod_security_standard=baseline -r rackName
Updating parameters... OK
```

The Rack update reconfigures the Rack API, then the label reaches each App namespace on that App's next deploy. Roll out gradually: keep [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode) at `warn` (the default), review the admission warnings on deploys, move to `audit`, and set `enforce` only when no workload reports a violation.

Clear the value to disable Pod Security Admission labeling:

```bash
$ convox rack params set pod_security_standard= -r rackName
Updating parameters... OK
```

The label is removed from each App namespace on that App's next deploy.

## Additional Information

- **Validation:** must be `baseline`, `restricted`, or empty. The CLI rejects any other value with `param 'pod_security_standard' must be 'baseline' or 'restricted'`.
- **Version:** requires Rack version `3.26.3` or later and CLI version `3.26.3` or later. An older CLI rejects the parameter as unknown, so run [`sudo convox update`](/reference/cli/update) first. On a Rack below `3.26.3` the parameter has no effect, and the Rack update removes it with `NOTICE: removing parameters not supported by version <version>: pod_security_standard`.
- **Existing Apps:** an App's namespace takes a change at that App's next promote, and a new App gets the label when it is created. `convox apps lock` and `convox apps unlock` each promote the App's active Release again, so either one applies the change without a deploy.
- **What `baseline` refuses:** under `enforce`, a Service with `privileged: true`, a Service that adds Linux capabilities outside the baseline list, and a Service whose `volumes` mount a path of the node (`/var/run/`, `/var/run/docker.sock`, `/var/log/audit/`, `/proc/`, `/cgroup/`, `/sys/fs/cgroup/` or `/sys/kernel/debug/`) fail to deploy.
- **Builds under `enforce`:** Builds run in a dedicated per-App build namespace so the standard does not reject build pods, and `convox build` and `convox deploy` continue to work without changes. See [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode) for details.
- **Leaving `enforce`:** after you revert the mode or clear the standard, each App namespace keeps its `enforce` label until that App's next deploy. Builds detect the remaining label and continue to run in the dedicated build namespace, so `convox build` and `convox deploy` work throughout the transition. `convox run` pods in that namespace follow the previous admission rules until the App deploys again. Running pods and `convox exec` are unaffected, since admission only evaluates new pods.
- **Sandboxes:** a [Convox Sandbox](/sandboxes) pod keeps privilege escalation allowed so `sudo` works in sandbox images. It meets `baseline` but not `restricted`, so with `restricted` and [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode) set to `enforce`, the App namespace refuses sandbox pods. Under `warn` and `audit` they start, and the violation is reported the same way as for any other pod.
- **Downgrade:** downgrading below `3.26.3` removes the parameter with the same `NOTICE`. Each App namespace keeps its label until that App's next promote. After `enforce`, the downgraded Rack prints no log for a running Build of an App until that App's next promote. A Rack managed through the Console keeps the stored value and applies it again on the next update to `3.26.3` or later. A self-managed Rack drops the value, so set it again after upgrading.
- **Providers:** AWS, GCP, Azure, DigitalOcean and metal. See [AWS](/configuration/rack-parameters/aws/pod_security_standard), [GCP](/configuration/rack-parameters/gcp/pod_security_standard) and [DigitalOcean](/configuration/rack-parameters/do/pod_security_standard). On metal Racks, set it through the CLI. Local Racks do not accept it.
- The parameter configures the Rack API and creates no cloud resources.

## See Also

- [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode)
- [Service securityContext](/reference/primitives/app/service)
