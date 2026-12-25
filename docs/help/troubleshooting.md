---
title: "Troubleshooting"
description: "Diagnose Convox problems: install errors, failed deploys, SSL and health check failures, stuck uninstalls, failing Rack updates, lost environment variables."
slug: troubleshooting
url: /help/troubleshooting
---
# Troubleshooting

## I got an error while installing Convox locally

Ensure you have followed the setup instructions for your local OS [here](/installation/development-rack). Memory requirements for running Docker/Kubernetes locally can often catch people out.

If you have an existing DNS service running on port 53 on your machine, that can conflict when trying to set up the local DNS resolution for your development Rack. Disabling the service during installation and forwarding traffic for `*.convox` domains should help.

If you have a process running on port 80 or 443 on your machine, that can conflict when trying to set up the Load Balancer for your development Rack. Disabling the service or using a different port will fix the problem.

## I got an error while installing Convox in my cloud provider

The error message is usually quite informative. If you have existing resources running in your cloud provider and you are near your account limits, a Rack install can sometimes breach those limits, requiring you to request an increase in the appropriate resource (IP addresses, CPU allowances etc). Once your limit has been increased, the Rack should install successfully.

Sometimes the Cloud providers will have internal issues which can prevent certain actions. It's always worth checking the status pages and reporting for your provider and retrying an install once the issue has been resolved.

- [AWS](https://status.aws.amazon.com/)
- [Azure](https://status.azure.com/en-us/status)
- [Digital Ocean](https://status.digitalocean.com/)
- [GCP](https://status.cloud.google.com/)

A failed Rack install should either be able to be continued with, or be uninstalled successfully as required. You can retry the installation by running `convox rack update -r <rackname>`.
If your Rack consistently fails to install into your Cloud provider and there are no relevant issues reported raise a [support ticket](/help/support) for us to investigate.

## I get an error when I deploy my app to Convox

Start with `convox deploy-debug -a myapp` to get pod-level diagnostics with actionable hints. This command inspects your app's Kubernetes pods and maps failure states to plain-language explanations, without requiring kubectl access. See the [deploy-debug](/reference/cli/deploy-debug) reference for full details.

You can also check your Application logs with the `convox logs` command. Use the `--filter` and `--since` flags to help narrow down your output if needed.

You can view the logs from your App build process with `convox builds logs <build>` if you are having issues at that stage.

Finally you can view the underlying Rack logs with `convox rack logs` to look for information around scaling or other external events.

When you know there is an issue and want to stop a deployment, you can run the `convox apps cancel` command. This will trigger an immediate rollback so you can fix the problem and try another deployment.

### SSL Certificate Issues

Convox uses LetsEncrypt to automatically provision SSL certificates for your App's domains if needed. In order for the provisioning to be successful, the DNS records for all the domains you list in your `convox.yml` for your App must resolve to the router address for your Rack. If you get a certificate warning and see the certificate is listed as a "Kubernetes Ingress Controller Fake Certificate" (nginx router) or a "Convox Router Default Certificate" (Envoy Gateway router), the certificate has not been issued, most likely because of DNS resolution issues. Correct the DNS records for those domains.

On a Rack whose traffic runs through Envoy Gateway, the "Convox Router Default Certificate" is also served for a hostname whose certificate has expired or is not valid. `convox rack` lists each hostname served this way on a `warning:` line under `Router Status`, ending in `does not exist yet: served with the default certificate`, `has expired: served with the default certificate` or `is not valid: served with the default certificate`. A certificate with an expired or not yet valid certificate further down its chain is listed as a blocked item instead. See [Ingress Router](/configuration/ingress-router).

A certificate waiting on DNS has not failed, so no retry schedule is running. The Rack holds the challenge open and rechecks it, and the certificate is issued once the records resolve to the router address. Redeploying the App is not required.

When Let's Encrypt rejects a request, the issuance does fail, and the Rack retries it 5 minutes later, then 10, 20, and 40 minutes, doubling to a maximum of 32 hours. Rack version `3.25.7` and later use the 5 minute first retry; earlier Racks wait one hour.

From Rack version `3.26.3`, `convox certs renew` exits with `certificate cert-<service>-domains is missing, promote a new release to create it` when the certificate for a Service's custom domains does not exist. Deploy the App or promote a new Release to create it. On a Rack with `router_type=contour` the command answers `OK` in that case.

### Health Checks

Any Services within your App that expose a port will require a passing [health check](/configuration/health-checks) before receiving traffic. Deploying a Release of your App that does not pass the health checks will result in a rollback to the previous release. If this is your first release of a new App, a failing health check will result in a failed deployment.
Failing health checks will be reported when promoting your Release:
```text
Promoting RABCDEFGHIJ...
2026-03-18T14:16:50Z system/k8s/atom/app Status: Running => Pending
2026-03-18T14:16:53Z system/k8s/atom/app Status: Pending => Updating
2026-03-18T14:16:53Z system/k8s/web-56f5d77d7 Created pod: web-56f5d77d7-6gx8z
2026-03-18T14:16:53Z system/k8s/web Scaled up replica set web-56f5d77d7 to 1
2026-03-18T14:16:53Z system/k8s/web-56f5d77d7-6gx8z Successfully assigned abcde-myapp/web-56f5d77d7-6gx8z to gke-abcde-abcde-nodes-n1-highcpu-8-90530fd3-p77q
2026-03-18T14:16:54Z system/k8s/web-56f5d77d7-6gx8z Pulling image "gcr.io/abcde-123456/myapp:web.BABCDEFGHIJ"
2026-03-18T14:17:06Z system/k8s/web-56f5d77d7-6gx8z Successfully pulled image "gcr.io/abcde-123456/myapp:web.BABCDEFGHIJ"
2026-03-18T14:17:09Z system/k8s/web-56f5d77d7-6gx8z Started container main
2026-03-18T14:17:09Z system/k8s/web-56f5d77d7-6gx8z Created container main
2026-03-18T14:17:17Z system/k8s/web-56f5d77d7-6gx8z Readiness probe failed: HTTP probe failed with statuscode: 404
```
You should ensure that your App is able to respond to the health check probes to facilitate a successful deployment.

### Resource Names That Differ Only in Digits

From Rack version `3.26.3`, a deploy that adds a [Resource](/reference/primitives/app/resource) whose name differs from another Resource of the App only in digits is refused at promote:

```text
resources pg14 and pg16 differ only in digits, which are dropped from the names of the objects behind them, so both would get the same URL.
  If you are adding one of them, give the new one a name that differs in letters. Keep the name of the one already deployed, because renaming it can delete its data.
  If another app already runs this convox.yml, run "convox resources" on that app first, because renaming or removing either one can delete its data.
  To go back to a release that already ran both, use "convox releases rollback <release> --force".
```

Give the Resource you are adding a name that differs in letters, such as `pgnew`, and leave the name of the deployed one as it is. An App whose running Release already has both Resources keeps deploying, with a `WARNING:` in the build output. A name that ends in a dash once its digits are removed, such as `pg-16`, fails the build with `resource name pg-16 invalid, must not end with a dash after digits are removed`. See [Resource Names](/reference/primitives/app/resource#resource-names).

After a refused deploy, `convox env set --promote` is refused the same way, because the new Release uses the newest Build. Deploy again without the pair to clear it.

## My app deployed but I cannot access it

Run `convox services` to find the load balancer endpoints for your application.

Run `convox ps` to determine if your application is booting successfully.

Run `convox logs` to inspect your application logs and cluster events for problems placing your container, starting your app, or registering with the load balancer.

## My app stopped working and I want to restart it

You can perform a remote restart of an entire App (all running processes) from the CLI with:

```sh
$ convox restart -a app1
```

Or alternatively to restart the `web` service processes, you can perform:

```sh
$ convox services restart web -a app1
```

## A rack uninstall is stuck or failed

Uninstalling a Rack runs `terraform destroy` against the Rack's Terraform state. The uninstall fails when the cloud provider refuses to delete a resource, typically because another resource still depends on it, such as a network interface or a security group that is still in use.

| Rack | Run the uninstall | Read the error |
|------|-------------------|----------------|
| Self-managed | `convox rack uninstall <rack_name>` | In the command's output |
| Console-managed | **Uninstall Rack** in the Rack's settings in the Console. Selecting a Rack whose uninstall failed reopens the same dialog | In the uninstall log on the Rack in the Console |

Running `convox rack uninstall` against a Console-managed Rack fails with `console uninstall not yet supported`.

1. **Find the blocking resource.** The Terraform error at the end of the uninstall output names the resource that could not be deleted and the cloud provider's reason.
2. **Delete it in your cloud provider's console.** Detach or delete anything that depends on it first. On AWS, a network interface left in the `available` state in the Rack's VPC can block the uninstall; see [Known Issues](/help/known-issues).
3. **Run the uninstall again.** Terraform deletes the resources that are left. A self-managed Rack keeps its Terraform state until an uninstall completes, so the command can be repeated.

An uninstall of an AWS Rack with [Karpenter](/configuration/scaling/karpenter) that failed on `helm_release.karpenter_crd` with `context deadline exceeded` succeeds when run again with `convox` CLI `3.26.2` or later (`sudo convox update`), on a Rack of any version. That CLI removes the Rack's Karpenter nodes and resources before `terraform destroy`. For a Console-managed Rack, run the uninstall again from the Console once the Console runs that CLI.

From Rack version 3.26.2, an AWS uninstall deletes the network interfaces and the EKS cluster security group that the cluster delete leaves behind. From Rack version 3.26.3 it also deletes the security groups the AWS Load Balancer Controller created for the Rack, which usually have a name starting with `k8s-traffic-`. On a Rack whose VPC Convox created, the uninstall stops with `could not delete <ids> in <vpc id>, delete them and retry the uninstall` when one of them cannot be deleted. See [Leftover Network Interfaces on AWS](/reference/cli/rack#leftover-network-interfaces-on-aws).

A controller security group that cannot be deleted is usually still attached to a load balancer: one created for a [balancer](/configuration/load-balancers) with `awsLoadBalancerController: true` whose App was on the Rack when the uninstall started. Delete that load balancer, then the security group, then run the uninstall again. On a Rack on version 3.26.2 or older, delete the `k8s-traffic-` security group yourself before running the uninstall again. A security group named in [`nlb_security_group`](/configuration/rack-parameters/aws/nlb_security_group) is yours and is never deleted.

`convox rack uninstall` has no force option. In the Console, **Force Remove Rack from Console** removes only the Console's record of the Rack and leaves every cloud resource in place for you to delete yourself.

When the uninstall completes, a Console-managed Rack is removed from the Console.

## A Rack update keeps failing with a Helm "another operation in progress" error

Every attempt at the same `convox rack update` or `convox rack params set` fails on the same resource, naming a `helm_release` and the module file it is declared in:

```text
Error: another operation (install/upgrade/rollback) is in progress
```

This happens when an earlier apply was killed or failed while Helm was in the middle of an operation, for example an update that was cancelled or interrupted while it was running. The release is left in a pending state (`pending-install`, `pending-upgrade`, or `pending-rollback`) and Helm refuses to operate on it again, so every retry fails the same way until that pending revision is removed.

**Resolution:** re-run the same command with a `convox` binary that carries the check:

| Rack | Minimum `convox` version |
|------|--------------------------|
| Public Kubernetes API endpoint | `3.25.3` |
| Private endpoint host | `3.25.5` |

Convox clears the stranded revision first and prints a `NOTICE` naming the release, its status, and its revision:

```text
NOTICE: cleared stuck Helm release karpenter (pending-upgrade, revision 4) before apply
```

The `NOTICE` prints after the revision is gone, so it reports a clear that completed rather than one that was attempted.

Only the pending revision is removed. The revision Helm still considers deployed stays current, and the apply that follows retries the operation.

The check is best effort and never fails the apply. On a Rack reached through a private endpoint host, two more messages report what it could not do:

```text
NOTICE: skipping stuck Helm release check, could not reach the cluster
```

```text
NOTICE: could not confirm clearing of stuck Helm release karpenter (pending-upgrade, revision 4)
```

The first prints when Convox cannot list the cluster's Helm release secrets. The second prints when the delete itself fails. Neither appears on a Rack with a public endpoint, where a failed clear prints nothing.

The scope of this recovery is deliberately narrow:

- AWS Racks only. It does not run on GCP, Azure, Digital Ocean, Equinix Metal, or Local Racks.
- Racks whose Kubernetes API is reached through a private endpoint host are covered from `3.25.5`. Earlier versions skip them.
- Convox-owned releases only, matched on both release name and namespace: `aws-lbc`, `karpenter`, `karpenter-crd`, `keda`, `keda-add-ons-http` (from `convox` `3.26.3`), `vpa`, `dcgm-exporter`, `nvidia-device-plugin`, `contour`, and `contour-internal`. Helm releases you installed yourself are never touched, and neither is a release that shares one of those names in a namespace Convox does not own.
- Only releases that have been stranded for more than fifteen minutes, so an apply that is still working is never interrupted. The clearing after a failed apply, below, is the one exception.
- Only when the `convox` binary running the apply meets the version in the table above. For a self-managed Rack that is the CLI on your machine. For a Console-managed Rack it is the CLI bundled in the Console deploy, which means a Rack version update on its own does not deliver it. See [CLI Rack Management](/management/cli-rack-management) for the full version rule.

### After a failed apply

With `convox` 3.26.1 or later, when an apply fails with an error on one of the Convox-owned Helm releases above, Convox deletes the pending revision that the failed run itself created before the command exits, so the rerun is not blocked. A pending revision that was there before the run started is left to the fifteen-minute check. These lines print on stderr after Terraform's own output, on Racks with a public or a private endpoint:

| Line | Meaning |
|------|---------|
| `NOTICE: cleared Helm release nvidia-device-plugin left pending-upgrade by the failed apply (revision 4)` | The failed run's own pending revision was removed. Rerun the command |
| `NOTICE: retrying for up to 1m0s to clear Helm releases the failed apply may have left pending` | The first attempt to reach the cluster after the failure did not succeed. The command is still running and keeps retrying for up to a minute |
| `NOTICE: could not clear Helm releases the failed apply may have left pending. A rerun can fail on them for up to 15 minutes.` | The cluster could not be reached for a minute after the failure. The check before apply clears such a revision once it is fifteen minutes old |
| `WARNING: Helm release keda is pending-upgrade (revision 7) and under 15 minutes old, so it was not cleared. A rack update that changes it fails until then.` | A pending revision that was already there before this run started and is less than fifteen minutes old. It may belong to an update that is still running elsewhere, so Convox leaves it alone |

The command still exits with the apply's error.

From Rack version 3.26.1, when a Helm release fails during an update on AWS, the router and the Rack API are not updated in that run, so `convox rack` keeps reporting the previous version until a rerun passes.

If a re-run fails the same way, open a [support ticket](/help/support) with the Rack logs.

## A Rack update fails with Error: Cycle

On an AWS Rack, an update from `3.24.x` straight to `3.25.13` or later, or from an earlier `3.25.x` straight to `3.26.0` or later, can fail at the Terraform plan with `Error: Cycle`. Nothing was applied, the Rack keeps running its current version, and retrying the same update fails the same way.

**Resolution:** update through the versions listed in [Required Intermediate Versions on AWS](/management/cli-rack-management#required-intermediate-versions-on-aws), in order, starting each update after the previous one finishes. With `convox` 3.26.1 or later, `convox rack update` refuses the direct jump and prints the versions to go through:

```text
ERROR: cannot update directly from 3.24.9 to 3.26.1, the Terraform plan fails on that jump
  update to each version in order, starting each one after the previous update finishes: 3.25.12, 3.25.14, 3.26.1
```

On a self-managed Rack that already failed a direct jump, the next `convox rack params set`, or `convox rack update` with no version, plans the same jump again. Run `convox rack update` with the first version in the list to clear it.

## A Rack does not switch to Envoy Gateway

After `convox rack params set router_type=envoy-gateway`, `convox rack` keeps showing `nginx (envoy-gateway building)` as its `Router Type`, and traffic stays on nginx. The line under the route counts in `Router Status` says what the Rack is waiting for. These lines need Rack version `3.26.3` and CLI version `3.26.3`. A count of one is written in the singular, such as `1 blocked item`, and a line about the internal router starts with `internal: `.

| `Router Status` line | Meaning | What to do |
|----------------------|---------|------------|
| `envoy-gateway controller not available`, `proxies <ready>/<total> ready`, `<n> ingresses not translated`, `settling` | Envoy Gateway is starting, or routes are still being built or changed in the last 30 seconds | Wait |
| `proxies <n>, need <m> to match nginx` | Envoy Gateway runs at least as many proxies as nginx before it takes traffic | Wait. If the count does not rise, check that the nodes have room for the proxy pods |
| `<n> blocked items` | An item listed below the line would stop working on Envoy Gateway. Each item starts with `<app>/<service>:` or `rack:` | Fix or remove what the item names, or set `router_migration=force` to switch without it |
| `<n> routes not accepted` | Envoy Gateway has not accepted every route yet, or it refused one | Wait. A refused route is listed as an item with Envoy Gateway's reason |
| `live request failed: <error>` | The Rack's own request through Envoy Gateway did not answer as expected. `<error>` says how it failed, for example `status 503` or `dial: connection refused` | The Rack repeats the request on its own. Wait |
| `envoy-gateway install: <error>` | The install stopped, and the Rack stays on nginx and retries it. `crd <name> exists and was not installed by this rack` means something other than the Rack installed the Gateway API CRDs on the cluster | For the CRD case, set `router_type=nginx` to clear the line |

A Rack whose `Router Type` reads `nginx (envoy-gateway on hold)` has `router_migration=hold` and stays on nginx until `router_migration` is set to `auto` or `force`. No waiting line is shown while it is on hold. It is ready to switch when `Router Status` reads `<n>/<n> routes ready` with nothing blocked.

See [Moving to Envoy Gateway](/configuration/ingress-router#moving-to-envoy-gateway) for every status line, the blocked items and the steps.

## Raising a node group minimum fails EKS validation

Increasing `min_size` on an entry in [additional_node_groups_config](/configuration/rack-parameters/aws/additional_node_groups_config) fails the apply with an EKS validation error:

```text
Error: updating EKS Node Group (my-rack:my-rack-additional-0-a1b2c3d4e5f60718) config: operation error EKS: UpdateNodegroupConfig, https response error StatusCode: 400, InvalidParameterException: Minimum capacity 3 can't be greater than desired size 1
```

Convox does not manage the running size of these node groups, so the autoscaler is free to move them. When a group has already scaled below the new floor, the update carries the new minimum on its own, and EKS rejects a minimum that is above the group's current desired size.

The same error appears when raising [build_node_min_count](/configuration/rack-parameters/aws/build_node_min_count), [min_on_demand_count](/configuration/rack-parameters/aws/min_on_demand_count) on a Rack with `node_capacity_type=mixed`, or [karpenter_system_node_min_count_per_az](/configuration/rack-parameters/aws/karpenter_system_node_min_count_per_az) on a Rack with Karpenter enabled, above the number of nodes that group is currently running.

**Resolution:** re-run the same command with a `convox` binary that carries the handling for the group you raised:

| Node group | Minimum `convox` version |
|------------|--------------------------|
| Additional node groups (`additional_node_groups_config`) | `3.25.3` |
| Build node group (`build_node_min_count`) | `3.25.6` |
| On-demand system node group (`min_on_demand_count`, `node_capacity_type=mixed`) | `3.25.6` |
| System node groups (`karpenter_system_node_min_count_per_az`, `karpenter_enabled=true`) | `3.25.7` |

Convox raises the group's desired size to the new minimum first, waits for that scale-up to finish, and then applies, so the command succeeds. It prints a `NOTICE` for each group it raises:

```text
NOTICE: raising node group my-rack-additional-0-a1b2c3d4e5f60718 desired size to 3 before apply
```

Two things follow from this:

- The update takes longer than usual when the minimum jumps by a large amount, because the nodes are added before Terraform runs.
- The same version condition applies as above. The behavior lives in the `convox` binary performing the apply, which for a Console-managed Rack means a Console deploy carrying that CLI version, not a Rack version update.

This handling applies to AWS Racks. With [`karpenter_enabled`](/configuration/rack-parameters/aws/karpenter_enabled) set to `false` it covers `additional_node_groups_config`, the build node group and the on-demand system node group. With it set to `true` it covers `additional_node_groups_config` and, from `3.25.7`, the per-zone system node groups; the build node group and the on-demand system node group are not raised.

## Downgrading a Karpenter Rack fails on a node group maximum

A [Karpenter](/configuration/scaling/karpenter) Rack whose system node groups run more than ten nodes, or whose build node group runs more than one, fails to apply a Rack version before `3.25.7`:

```text
Error: updating EKS Node Group (my-rack:my-rack-us-east-2a-0a1b2c3d4e5f60718) config: operation error EKS: UpdateNodegroupConfig, https response error StatusCode: 400, InvalidParameterException: desired capacity 11 can't be greater than max size 10
```

Versions before `3.25.7` cap each system node group at 10 nodes and the build node group at 1 while Karpenter is enabled, and EKS rejects a maximum below a group's recorded desired size.

The apply can run for half an hour before it fails, and the Rack is left reporting the version it was moving to, with the node group un-updated. `convox rack` showing the older version after this error is not evidence that the downgrade finished. Apply the resolution below and run the downgrade again.

**Resolution:** bring the running counts down first, then downgrade. Lowering [karpenter_system_node_min_count_per_az](/configuration/rack-parameters/aws/karpenter_system_node_min_count_per_az) is not enough on its own, because Convox does not lower a node group's running size. Set it to `10` or less, then change [node_disk](/configuration/rack-parameters/aws/node_disk) or [node_type](/configuration/rack-parameters/aws/node_type) to a different value:

```bash
$ convox rack params set karpenter_system_node_min_count_per_az=1 -r rackName
Updating parameters... OK
```

Wait for that update to finish, then:

```bash
$ convox rack params set node_disk=30 -r rackName
Updating parameters... OK
```

A `node_disk` change replaces the system node groups and the build node group together. A `node_type` change replaces the system node groups, and the build node group as well when [build_node_type](/configuration/rack-parameters/aws/build_node_type) is unset, because the build node group then takes its instance type from `node_type`. Where `build_node_type` is set, change it to a different instance type to replace the build node group; setting it to the type the group already runs leaves it in place.

Convox creates the new groups at the configured count, then drains and deletes every node in the old ones in the same apply, so every Rack component running on a system node is rescheduled. Terraform allows one hour to create the new groups and one hour to delete the old ones. The downgrade then applies. Changing `node_capacity_type` does not clear it, because Karpenter already forces that value to `ON_DEMAND`.

## A Rack update fails with a Terraform error after setting a parameter

`convox rack params set` returns `Updating parameters... OK` and the Rack update then fails before Terraform reaches a plan:

```text
Error: Missing newline after argument

  on main.tf line 89, in module "system":
  89:     user_data = "echo "hello"
```

`Error: Invalid multi-line string` and `Error: Invalid escape sequence` are the same problem. A `convox` binary older than `3.25.7` cannot carry a parameter value containing a double quote, a line break, a backslash or a `${` sequence into the Rack's configuration. [user_data](/configuration/rack-parameters/aws/user_data) is where this comes up most often. It is not specific to AWS: the same limit applies on GCP, Azure and Digital Ocean Racks.

**Resolution:** run [`sudo convox update`](/reference/cli/update) and re-run the command. The version condition is on the `convox` binary performing the apply, not on the Rack. For a Console-managed Rack that binary is the CLI bundled in the Console deploy, so a Rack version update on its own does not deliver it. See [CLI Rack Management](/management/cli-rack-management).

On a self-managed Rack the value is stored before the Rack's configuration is built, so `convox rack params` lists a value that never applied. Once the CLI is updated, the next Rack update applies that value along with whatever you changed in that command.

## A Build stays running and never finishes

`convox builds` shows the Build as `running` long past the time the App normally takes to build. There are two causes:

| Cause | Rack versions | What you see |
|-------|---------------|--------------|
| The build pod cannot be scheduled | Every version | `convox builds logs` prints `waiting for build pod to be scheduled...` every 15 seconds, and after 10 minutes `build pod did not start within 10 minutes -- check cluster resources and node availability` |
| The build pod was lost before the Build reported a result: its node failed, the pod was evicted, or it ran out of memory | Before `3.26.3`. From `3.26.3` only when the pod was lost while no Rack API pod was running | `convox builds logs` returns without printing anything |

A build pod that cannot be scheduled leaves the Build at `running` indefinitely. Nothing on the Rack times it out. The usual cause is a placement constraint no node satisfies: [BuildLabels](/configuration/app-parameters/aws/BuildLabels) naming labels the cluster does not carry, or [BuildArch](/configuration/app-parameters/aws/BuildArch) selecting an architecture with no build node of that architecture on a Rack with [build_node_enabled](/configuration/rack-parameters/aws/build_node_enabled) set to `true`.

**Resolution:** clear the Build with `convox builds cancel`, which works for both causes. For a pod that could not be scheduled, fix the constraint afterwards.

```bash
$ convox builds cancel BABCDEFGHIJ -a myapp
Cancelling build BABCDEFGHIJ... OK
```

Cancelling deletes the build pod and sets the Build to `failed`. From Rack version `3.26.3`, `convox builds logs` on the cancelled Build returns `build failed: cancelled by <user>`. Cancelling does not change the configuration that left the pod unschedulable, so correct `BuildLabels` or `BuildArch` before the next Build. See [builds](/reference/cli/builds#builds-cancel).

`convox builds cancel` requires Rack version `3.25.7` or later. The subcommand ships in the `convox` CLI at `3.25.7`, so run [`sudo convox update`](/reference/cli/update) if your CLI does not recognize it. This is a different command from [apps cancel](/reference/cli/apps#apps-cancel), which cancels a deploy in progress and does not affect Builds.

### A Build fails because its pod was lost

From Rack version `3.26.3`, a Build whose pod is removed before the Build reports a result is marked `failed` with a reason. `convox build` and `convox deploy` end with `ERROR: build failed: <reason>`, `convox builds info` shows the reason as `Reason`, and `convox builds logs` returns `build failed: <reason>` because the Build stored no logs.

| Reason | Cause |
|--------|-------|
| `build pod was deleted before the build reported a result: Taint manager: deleting due to NoExecute taint` | The node running the Build stopped responding, often because the Build used up the node's memory. Kubernetes removes the pod about 5 minutes after the node is lost, and the Build is marked `failed` then |
| `build pod was deleted before the build reported a result: OOMKilled, exit code 137` | The build container was killed for running out of memory |
| `build pod was deleted before the build reported a result: <message>` | The pod was evicted. `<message>` is the text Kubernetes recorded, such as `The node was low on resource: memory` |
| `build pod was deleted before the build reported a result` | The pod was removed and Kubernetes recorded no cause |

When a Build runs out of memory, raise [BuildMem](/configuration/app-parameters/aws/BuildMem) or, on AWS, run Builds on larger nodes with [build_node_type](/configuration/rack-parameters/aws/build_node_type).

Two messages can appear in the output of `convox build` and `convox deploy` while a Build runs:

| Message | Meaning |
|---------|---------|
| `log stream interrupted, retrying...` | The log stream reconnects on its own and the Build is not affected. Before Rack version `3.26.3` the message read `build log stream interrupted, retrying...` and the output stopped there |
| `pod <name> no longer exists` | The build pod was deleted while its output was being followed |

## My environment variables disappear after deploying

Every [Release](/reference/primitives/app/release) carries its own environment. `convox env set` and `convox env unset` create a new Release, which is not promoted unless you pass `--promote`. A Build creates its Release from the environment of the App's newest Release, whether or not that Release was promoted.

A variable disappears from the running App when the newest Release does not have it at the time of the Build:

1. `R1` is active and has `FOO=bar`.
2. `convox env unset FOO` creates `R2` without `FOO`. `R2` is not promoted, so the running Processes still have `FOO`.
3. `convox deploy` creates `R3` from `R2`'s environment and promotes it. `FOO` is no longer set.

The same applies in the other direction: a variable set with `convox env set` and not promoted takes effect with the next deploy, because the Build starts from the Release that has it.

From CLI version `3.25.1`, `convox build`, `convox deploy` and `convox test` check for this before a Build and report the variables that would be dropped. See [Environment Drop Guard](/reference/cli/build#environment-drop-guard).

**To avoid this**, apply each environment change when you make it, with `--promote`:

```bash
$ convox env set FOO=bar --promote -a myapp
Setting FOO... OK
Release: RCDEFGHIJKL
Promoting RCDEFGHIJKL...
...
OK
```

To see what the next Build starts from, list the Releases. The first row is the newest Release, and `active` marks the running one:

```bash
$ convox releases -a myapp
ID           STATUS  BUILD        CREATED        DESCRIPTION
RBCDEFGHIJK          BABCDEFGHIJ  2 minutes ago  env remove:FOO
RABCDEFGHIJ  active  BABCDEFGHIJ  1 hour ago
```

Here the next Build drops `FOO`. Run `convox releases info RBCDEFGHIJK -a myapp` to see the environment it would use.

See [Environment Variables](/configuration/environment) for more details.

## Still Having Trouble?

- Search this site via the search box in the sidebar.
- Community support is available on [Stack Overflow](https://stackoverflow.com/questions/tagged/convox) using the `convox` tag.

## See Also

- [Known Issues](/help/known-issues) for a list of current known issues and workarounds
- [Direct Kubernetes Access](/management/direct-k8s-access) for advanced debugging via kubectl
- Open a ticket via the Support section [in the Convox web console](https://console.convox.com/)
