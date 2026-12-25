---
title: "network_policy_enable"
description: "The network_policy_enable AWS rack parameter restricts which pods can open inbound connections to an App's pods, defaulting to false."
slug: network_policy_enable
url: /configuration/rack-parameters/aws/network_policy_enable
---

# network_policy_enable

## Description

The `network_policy_enable` parameter restricts which pods can open inbound connections to an App's pods. When enabled, the Rack maintains a Kubernetes NetworkPolicy named `convox-network-isolation` in every App namespace and turns on the AWS VPC CNI network policy engine so the policy is enforced. On Rack version `3.25.14` or later, an App that defines `balancers:` also gets one `convox-balancer-<name>` policy for each balancer. From Rack version `3.26.2`, a namespace that runs [Convox Sandboxes](/sandboxes) also gets the sandbox policies described under [Sandboxes](#sandboxes).

The policy is ingress only and selects every pod in the namespace. Egress is untouched, so DNS, calls to third-party APIs, internet egress, and the egress policies that [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) and [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled) install all behave as before. Sandbox pods are the exception: they get their own ingress and egress policies, and the namespace-wide policy leaves them out.

What the parameter closes is the direct pod-to-pod path between App namespaces. Traffic that reaches an App through the Rack router is unaffected, because the router is an allowed source. That distinction decides which of your existing calls keep working, so read [How Apps Reach Each Other](#how-apps-reach-each-other) before enabling on a Rack that runs more than one App.

This parameter is available on AWS Racks only and requires Rack version `3.25.4` or later.

## Default Value

The default value is `false`. With the default no policy is created and the VPC CNI addon configuration is unchanged, so a Rack sees no change in behavior after updating.

## What the Policy Allows

An App pod accepts inbound connections from:

| Source | What runs there |
|--------|-----------------|
| Any pod in the App's own namespace | The App's Services, one-off Processes, Timers, and containerized Resources |
| `<rack>-system` | The Rack router, the Rack API, and the resolver |
| `kube-system` | Cluster DNS |
| `convox-monitoring` | Metrics scraping |
| Namespaces on the same Rack sharing the App namespace's tenant label | Apps grouped under that label |
| Any source, on a balancer's target ports only | Clients of a [balancer](/configuration/load-balancers), reaching the pods of the Service the balancer points at (Rack version `3.25.14` or later) |
| The KEDA HTTP Add-on's proxy in the `keda` namespace, on a Rack with [`keda_http_enable=true`](/configuration/rack-parameters/aws/keda_http_enable) | Requests the router sends to a Service with a `scale.autoscale.http` trigger (Rack version `3.26.3` or later) |

Everything else is denied. The tenant-label source applies only where the App namespace carries the label, which an ordinary Rack does not set.

A balancer's target ports are reachable by anyone who can reach its load balancer, so its policy admits any source on those ports, including pods in other Apps. Every other port on those pods, and every other pod in the namespace, stays isolated. For an IP-target balancer (`awsLoadBalancerController: true`, or the `service.beta.kubernetes.io/aws-load-balancer-type: nlb-ip` annotation), the load balancer health check port is admitted the same way. A balancer's `whitelist` is enforced at the load balancer, not by this policy.

If the balancers pointing at one Service carry more than 23 distinct port entries between them (a `TCP_UDP` port counts twice), that Service's pods accept connections from any source on every port, because the VPC CNI cannot store more entries. The rest of the namespace stays isolated.

## How Apps Reach Each Other

Whether a cross-App call survives depends on the hostname it uses, because the two names Convox publishes for a Service resolve to different places.

| The caller uses | Resolves to | With the parameter on |
|-----------------|-------------|-----------------------|
| The hostname `convox services` reports for a Service that is not `internal: true`, such as `web.myapp.0a1b2c3d4e5f.convox.cloud`, or a custom `domain:` | The Rack router | **Works.** The connection arrives from `<rack>-system`, an allowed source |
| `<service>.<app>.<rack>.local` (the hostname `convox services` reports for an `internal: true` Service), or a pod IP directly | The target Service's ClusterIP, or the pod itself | **Blocked.** The connection arrives carrying the calling pod's own IP, from a namespace that is not an allowed source |
| `<service>.<rack>-<app>.svc.cluster.local:<port>` | The target Service's ClusterIP | **Blocked**, for the same reason |
| `<service>-http.<rack>-<app>.svc.cluster.local:8080`, the address that starts a Service with a `scale.autoscale.http` trigger | The KEDA HTTP Add-on's proxy | **Blocked**, also from the Service's own App. No App Process can open a connection to the proxy while the parameter is on |

For a Service that is not `internal: true`, rewriting a blocked call to use the hostname `convox services` reports for that Service is usually the smallest change. On a Rack with [`proxy_protocol=true`](/configuration/rack-parameters/aws/proxy_protocol), the hostname of a Service that is not `internalRouter: true` works from inside the Rack with the Convox resolver on from Rack version `3.26.2`, through the load balancer. Before `3.26.2` it works only with [`disable_convox_resolver=true`](/configuration/rack-parameters/aws/disable_convox_resolver). An `internal: true` Service has no router hostname, so calls to it from other Apps are blocked. See [Service Discovery](/configuration/service-discovery).

Blocked traffic is **dropped, not refused**. A caller waits until its own timeout rather than receiving a connection refused, so a client configured without a timeout stalls instead of failing fast.

## What Is Not Affected

- **Builds and deploys.** The policy is ingress only, so a build pod's outbound traffic is never restricted. A build normally runs in its App's namespace, where it can reach that App's pods like any other pod there. On a Rack with [pod_security_mode](/configuration/rack-parameters/aws/pod_security_mode) set to `enforce`, builds run in a separate build namespace, which receives no policy and is not an allowed source, so a build pod there cannot open a connection into an App pod.
- **Certificate issuance.** The ACME HTTP solver pod is created inside the App's own namespace, so it is an allowed source even though `cert-manager` is not.
- **Containerized Resources.** A Postgres, MySQL, or Redis [Resource](/reference/primitives/app/resource) renders into its App's namespace and is addressed by same-namespace DNS, so it keeps working unchanged.
- **Egress of every kind**, including calls to the internet, to AWS APIs, and to other Racks. Sandbox pods are the exception; see [Sandboxes](#sandboxes).
- **`convox exec`, `convox logs`, `convox ps`**, and every other command served by the Rack API.

## Sandboxes

> **Warning:** [Convox Sandboxes](/sandboxes) get network isolation only on a Rack with `network_policy_enable=true`. With the parameter off, sandboxes still start, and each one can reach other pods, the Rack API, and the VPC. gVisor does not change this: it isolates the kernel, not the network. With CLI `3.26.2` or later, `convox rack params set` warns when it leaves a Rack configured for sandboxes with the parameter off, and applies the change anyway. See [Network Isolation Warning](/configuration/rack-parameters/aws/sandbox_runtime_classes#network-isolation-warning).

From Rack version `3.26.2`, the first sandbox in an App labels the App's namespace `convox.com/sandbox=true`. With the parameter on, the Rack adds two policies to that namespace before the sandbox's pod is created:

| Policy | Selects | Allows |
|--------|---------|--------|
| `convox-sandbox-ingress` | every sandbox pod | no inbound connections, from any pod |
| `convox-sandbox-egress` | sandbox pods with no egress limit | DNS to the cluster DNS and the Rack resolver, and every address except `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, and `169.254.0.0/16` |

Names resolve from a sandbox, and connections to private addresses are blocked, which covers other pods, the VPC, and the instance metadata service. Public addresses stay reachable. In that namespace, `convox-network-isolation` and the [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) policy `convox-imds-block` select every pod except sandboxes.

The blocked ranges are a fixed list, not the Rack's VPC CIDR. A Rack whose VPC uses a range outside the list, such as a public range or `198.18.0.0/15`, leaves that range reachable from sandboxes.

A sandbox can also carry its own egress limit, set when the sandbox is created. It replaces `convox-sandbox-egress` for that sandbox:

| Egress limit | Allows |
|--------------|--------|
| No egress | nothing, DNS included |
| Up to 10 IPv4 CIDRs | DNS and those CIDRs. A CIDR inside one of the blocked ranges is refused, and a CIDR that contains one has that range excluded |

Egress limits need the parameter on. On a Rack with it off, a sandbox with an egress limit is refused with `network egress limits need network_policy_enable on the rack`.

Changing the parameter while sandboxes run:

| Change | Running sandboxes |
|--------|-------------------|
| `true` to `false` | The sandbox policies are removed, and the sandboxes lose network isolation at once |
| `false` back to `true` | The policies return. A sandbox with no egress limit is restricted again. A sandbox started with an egress limit has no egress at all, DNS included, until it is started again, when it gets its limit back |

Stop sandboxes before turning the parameter off.

For a few seconds after any pod starts, the VPC CNI has not yet applied its policies to it. For sandboxes that run images you do not control, set [imds_http_tokens](/configuration/rack-parameters/aws/imds_http_tokens) to `required` and [imds_http_hop_limit](/configuration/rack-parameters/aws/imds_http_hop_limit) to `1`, so the instance metadata service is unreachable from pods whatever the policy timing. Those two settings have prerequisites; see [Restricting Metadata Access](/configuration/rack-parameters/aws/imds_http_hop_limit#restricting-metadata-access).

A Rack that pins `vpc_cni_version` below `v1.22.4` should move to `v1.22.4` or later before it hosts sandboxes. The default on Rack version `3.26.2` is `v1.23.2-eksbuild.8`.

## Setting the Parameter

```bash
$ convox rack params set network_policy_enable=true -r rackName
Updating parameters... OK
```

The Rack runs a full reconcile pass when its API pod starts, so policies appear across every App namespace as soon as that pod restarts with the new setting. Namespaces for Apps created later are picked up on the next pass, at most two minutes on.

**The first enable is node-level churn, not a configuration-only change.** On a Rack not already running [pod_imds_block_enabled=true](/configuration/rack-parameters/aws/pod_imds_block_enabled) or [build_imds_block_enabled=true](/configuration/rack-parameters/aws/build_imds_block_enabled), enabling this parameter changes the VPC CNI addon configuration, which updates the addon and rolls the `aws-node` DaemonSet on every node. Allow several minutes for the update. A Rack already running either of those has that configuration in place, so it sees no addon change and no roll.

Enforcement lags the policy object slightly: a freshly started pod is briefly reachable before its policy is programmed.

## Before You Enable It

- **A balancer's target ports accept connections from any source.** On Rack version `3.25.14` or later, an App that defines [balancers](/configuration/load-balancers) keeps the policy, and each balancer opens only its own target ports, on the pods of the Service it points at, to every source (see [What the Policy Allows](#what-the-policy-allows)). A cross-App call into such an App on any other port is blocked like a call into any other App.
- **On Rack versions `3.25.4` through `3.25.13`, an App that defines `balancers:` loses isolation across its whole namespace.** Those versions delete the policy from any namespace holding a balancer Service, so adding a `balancers:` block removes isolation from every Service in that App, not only from the balanced one.
- **Hand-written KEDA triggers that dial an in-cluster App endpoint stop working.** The KEDA operator is not an allowed source. This applies to a trigger written under [`scale.autoscale.custom`](/configuration/scaling/autoscaling); the `cpu`, `memory`, `gpuUtilization` and `queueDepth` triggers Convox generates read CPU or memory metrics or a Prometheus endpoint, so they are unaffected.
- **A Service with a `scale.autoscale.http` trigger can be started through the router only.** Its hostname keeps working, because the router and the KEDA HTTP Add-on's proxy are allowed sources. Its `-http` address is blocked for every App, so other Services cannot start it from inside the Rack. An `internal: true` Service has no router hostname, and a Release that puts the trigger on one is refused at promote with `service <name>: scale.autoscale.http is not supported on an internal service on a rack with network_policy_enable=true, no app could send the request that starts it`. See [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero).
- **A Service running as an agent is covered like any other pod.** `agent: true` runs the Service as a DaemonSet and binds its ports on the node. The policy selects every pod in the namespace, agents included, so confirm what needs to reach an agent's host port first.

## Disabling

```bash
$ convox rack params set network_policy_enable=false -r rackName
Updating parameters... OK
```

Setting the parameter to `false` restores blocked traffic. The Rack deletes `convox-network-isolation` from every App namespace, and the sandbox policies from namespaces that run sandboxes, when its API pod restarts with the new setting. Enforcement can lag the deletion by a moment, so the first call after the revert may still fail where the next one succeeds.

Disabling does not roll `aws-node` a second time. The VPC CNI network policy engine stays enabled, which has no effect with no policies to enforce, and it stays enabled regardless while `pod_imds_block_enabled` or `build_imds_block_enabled` is `true`.

## Downgrading Below 3.25.4

Set `network_policy_enable=false`, confirm traffic is restored, and let that update finish **before** downgrading a Rack below `3.25.4`.

Releases earlier than `3.25.4` do not manage these policies. A Rack that downgrades with the parameter still on leaves a `convox-network-isolation` policy in every App namespace, and from `3.25.14` a `convox-balancer-<name>` policy for each balancer. Nothing maintains them, and the VPC CNI keeps enforcing them. In that state enforcement no longer matches what the policy document permits: same-namespace traffic the policy explicitly admits can be blocked. Apps keep serving, because the router remains an allowed source, so the symptom is unexplained internal connectivity failures against a policy that reads as correct.

To recover, update the Rack back to `3.25.4` or later, set `network_policy_enable=false`, and let that apply finish. Setting `pod_imds_block_enabled=false` on the older version does not clear it: Terraform sends a null addon configuration, and EKS treats a null configuration as unmanaged rather than disabled, so the policy engine stays on.

A downgrade from `3.25.14` or later to a version from `3.25.4` through `3.25.13` needs no action: those versions remove the policies from every namespace that holds a balancer, which leaves those namespaces unpoliced again.

## Additional Information

- **Validation:** must be `true` or `false`. Any other value is rejected.
- AWS only. On GCP, Azure, DigitalOcean, Metal, and Local Racks the CLI rejects the name as an unknown parameter.
- Setting it requires a `convox` CLI at `3.25.4` or newer. An older CLI rejects the name, so run [`sudo convox update`](/reference/cli/update) first.
- On a Rack earlier than `3.25.4` the value is accepted and then removed by parameter reconciliation before the apply runs, so no policy is created. See [Pre-Apply Reconciliation](/management/cli-rack-management#pre-apply-reconciliation).
- `convox rack params` lists stored values only, so `network_policy_enable` does not appear in its output until you set it.
- The parameter belongs to the `security` parameter group, so `convox rack params -g security` surfaces it once set.
- It shares one VPC CNI addon configuration with [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) and [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled). The three are independent and can be set together in a single command.
- Edits made by hand to a `convox-network-isolation` policy are reverted on the next reconcile pass.

## See Also

- [pod_imds_block_enabled](/configuration/rack-parameters/aws/pod_imds_block_enabled) for blocking App pod egress to IMDS
- [build_imds_block_enabled](/configuration/rack-parameters/aws/build_imds_block_enabled) for blocking build pod egress to IMDS
- [Service Discovery](/configuration/service-discovery) for the hostnames Convox publishes for a Service
- [Load Balancers](/configuration/load-balancers) for the `balancers:` block and dedicated load balancers
- [Autoscaling](/configuration/scaling/autoscaling) for KEDA triggers, including `scale.autoscale.custom`
- [HTTP Scale to Zero](/configuration/scaling/keda#http-scale-to-zero) for the `scale.autoscale.http` trigger and the requests that start a Service
- [pod_security_standard](/configuration/rack-parameters/aws/pod_security_standard) for Pod Security Admission on App namespaces
- [Sandbox Isolation](/sandboxes/isolation) for what a sandbox gets at each isolation level
- [sandbox_runtime_classes](/configuration/rack-parameters/aws/sandbox_runtime_classes) and [sandbox_storage_class](/configuration/rack-parameters/aws/sandbox_storage_class) for the other Rack settings Convox Sandboxes use
