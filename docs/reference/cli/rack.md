---
title: "rack"
description: "The convox rack command shows rack info and node pool cost and manages install, update, params, scale, access, audit, Karpenter cleanup, and kubeconfig."
slug: rack
url: /reference/cli/rack
---
# rack

## Command Summary

| Command | Description |
|---------|-------------|
| **Information** | |
| `convox rack` | Display rack info |
| `convox rack ps` | List rack processes |
| `convox rack ps --all` | List all rack processes including system |
| `convox rack logs` | Get logs for the rack |
| `convox rack audit` | Read the Rack API access record |
| `convox rack cost` | Show node pool cost for the rack |
| **Installation** | |
| `convox rack install` | Install a new rack |
| `convox rack uninstall` | Uninstall a rack |
| `convox rack update` | Update rack to a new version |
| `convox rack sync` | Sync v2 rack API URL |
| **Access** | |
| `convox rack access` | Generate rack access credential |
| `convox rack access key rotate` | Rotate rack access key |
| **Runtime** | |
| `convox rack runtimes` | List attachable runtime integrations |
| `convox rack runtime attach` | Attach a runtime integration |
| **Parameters** | |
| `convox rack params` | Display rack parameters |
| `convox rack params set` | Set rack parameters |
| **Scaling** | |
| `convox rack releases` | List rack version history |
| `convox rack scale` | Scale the rack |
| **Karpenter** | |
| `convox rack karpenter cleanup` | Clean up orphaned Karpenter nodes after disabling |
| **Kubernetes** | |
| `convox rack kubeconfig` | Output kubeconfig for the underlying cluster |
| `convox rack mv` | Transfer rack management between user and org |

The subcommand reference below follows the Command Summary grouping above.

## rack

Get information about the rack

### Usage
```bash
    convox rack
```
### Examples
```bash
    $ convox rack
    Name      test
    Provider  aws
    Router    router.0a1b2c3d4e5f.convox.cloud
    Status    running
    Version   3.24.11
```
## rack ps

List rack processes

### Usage
```bash
    convox rack ps
```
### Examples
```bash
    $ convox rack ps
    ID                              APP     SERVICE        STATUS   RELEASE  STARTED     COMMAND
    api-59969ff7bc-dbw4c            system  api            running  3.25.11  2 days ago  api
    api-59969ff7bc-r7xgr            system  api            running  3.25.11  2 days ago  api
    atom-bcf4f5d76-7m4f7            system  atom           running  3.25.11  2 days ago  atom
    ingress-nginx-5946c459d9-6qf2v  system  ingress-nginx  running  3.25.11  2 days ago  /nginx-ingress-controller --watch-ingress-without-class=true ...
    ingress-nginx-5946c459d9-wzsbn  system  ingress-nginx  running  3.25.11  2 days ago  /nginx-ingress-controller --watch-ingress-without-class=true ...
    resolver-554bdb6c98-fwmmn       system  resolver       running  3.25.11  2 days ago  resolver
    resolver-554bdb6c98-tqsc8       system  resolver       running  3.25.11  2 days ago  resolver
```
## rack ps --all

List rack processes as well as essential system ones running on the Rack

### Usage
```bash
    convox rack ps --all
```
### Examples
```bash
    $ convox rack ps --all
    ID                              APP     SERVICE        STATUS   RELEASE      STARTED     COMMAND
    web-7cd6cc78dd-blvtn            myapp   web            running  RABCDEFGHIJ  2 days ago  npm start
    web-7cd6cc78dd-x2kq9            myapp   web            running  RABCDEFGHIJ  2 days ago  npm start
    api-59969ff7bc-dbw4c            system  api            running  3.25.11      2 days ago  api
    api-59969ff7bc-r7xgr            system  api            running  3.25.11      2 days ago  api
    atom-bcf4f5d76-7m4f7            system  atom           running  3.25.11      2 days ago  atom
    fluentd-2vmln                   system  fluentd        running  3.25.11      2 days ago
    fluentd-gqjg4                   system  fluentd        running  3.25.11      2 days ago
    fluentd-mnw9b                   system  fluentd        running  3.25.11      2 days ago
    ingress-nginx-5946c459d9-6qf2v  system  ingress-nginx  running  3.25.11      2 days ago  /nginx-ingress-controller --watch-ingress-without-class=true ...
    ingress-nginx-5946c459d9-wzsbn  system  ingress-nginx  running  3.25.11      2 days ago  /nginx-ingress-controller --watch-ingress-without-class=true ...
    resolver-554bdb6c98-fwmmn       system  resolver       running  3.25.11      2 days ago  resolver
    resolver-554bdb6c98-tqsc8       system  resolver       running  3.25.11      2 days ago  resolver
```

With `--all`, the list also includes the Processes of every App on the Rack, and Rack system Pods that run outside the Rack's own namespace, such as Fluentd on AWS.

## rack logs

Get logs for the rack

### Usage
```bash
    convox rack logs [--since <duration>] [--no-follow] [--filter <string>] [--tail <n>]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--filter` | | Show only matching lines. On AWS the value is a CloudWatch filter pattern; on GCP, Azure, DigitalOcean, metal and local Racks, a line matches when its message contains the text, case-sensitive (Rack version 3.25.12 or later). See [Filtering by Content](/configuration/logging#filtering-by-content) |
| `--no-follow` | | Print logs and exit rather than streaming |
| `--rack` | `-r` | Rack name |
| `--since` | | Time frame for log query (e.g., `24h`, `30m`; default `2m`) |
| `--tail` | | Print the last `n` lines of the `--since` window, counted after `--filter`, then the live stream when following. From 0 to 10000 (Rack version 3.25.12 or later; local Racks ignore it) |

On AWS the command reads the Rack's `/convox/<rack>/system` CloudWatch log group, and on GCP, Azure, DigitalOcean and metal Racks it reads the Rack's Elasticsearch. See [Logging](/configuration/logging).

With `--tail`, nothing prints until the Rack has read the whole `--since` window. A Rack older than 3.25.12 prints every line of the window instead, and a CLI 3.25.12 or later warns about that on stderr:

```text
WARNING: --tail needs rack version 3.25.12 or later; this rack prints every line in the --since window
```

The exit status tells a script whether the read was complete:

| Read | Exit status |
|------|-------------|
| A complete read | 0 |
| A `--no-follow` read that ends before the end of its output (CLI 3.25.12 or later). The command prints what it received, then `ERROR: log stream ended before the end of output` | 1 |
| The Rack answers with a single line that starts with `ERROR: ` or `error: ` instead of logs, such as `error: tail cannot be more than 10000 lines` (CLI 3.26.2 or later) | 1 |
| A `--no-follow` read whose last line starts with `ERROR: ` or `error: ` (CLI 3.26.2 or later) | 1 |
| A followed stream whose last line is an error after log lines | 0 |

The Rack's error line prints on stdout with the logs.

From Rack version 3.26.1, `convox rack logs` leaves out the Rack API access records, for every role. Read them with [`convox rack audit`](/reference/cli/rack#rack-audit).

### Examples
```bash
    $ convox rack logs
    2026-01-15T13:37:22Z service/api/api-6b96cd84c4-jcnv7 id=8d3ec85dc324 ns=api at=SystemGet method="GET" path="/system" response=200 elapsed=0.041
    2026-01-15T13:37:23Z service/resolver/resolver-7ff596c56b-l9btt ns=dns at=question type=A question="logs.us-east-2.amazonaws.com"
    2026-01-15T13:38:04Z service/api/api-6b96cd84c4-w9qql id=f492a0dce931 ns=api at=AppList method="GET" path="/apps" response=200 elapsed=0.156
    2026-01-15T13:38:04Z service/api/api-6b96cd84c4-w9qql id=a437c85a56c9 ns=api at=SystemGet method="GET" path="/system" response=200 elapsed=0.036
    ...

    $ convox rack logs --filter AppList --tail 1 --since 1h --no-follow
    2026-01-15T13:38:04Z service/api/api-6b96cd84c4-w9qql id=f492a0dce931 ns=api at=AppList method="GET" path="/apps" response=200 elapsed=0.156
```

## rack audit

Read the Rack API access record. From Rack version 3.26.1, the Rack API writes one record for every request it receives to the Rack's system logs, and `convox rack audit` prints them, one line per record.

### Usage
```bash
    convox rack audit [--since <duration>] [--follow] [--type <type>] [--actor <actor>] [--ip <address>] [--token <fingerprint>]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--actor` | | Show only records with this exact actor |
| `--follow` | | Keep streaming new records |
| `--ip` | | Show only records whose `ip` or `peer` is this address |
| `--rack` | `-r` | Rack name |
| `--since` | | How far back to read, as a duration such as `30m`, `24h` or `168h` (default `24h`). Days (`7d`) are not accepted |
| `--token` | | Show only records that used or created the access token with this fingerprint |
| `--type` | | Show only records of this type: `api`, `exec`, `kubernetes` or `token` |

### Examples
```bash
    $ convox rack audit --since 1h
    2026-11-20T10:00:01Z exec 101 GET "/apps/myapp/processes/web-7cd6cc78dd-blvtn/exec" auth=password role=rwa actor="user@example.com" (claimed) ip=198.51.100.7 peer=10.0.3.4 command="bash"
    2026-11-20T10:00:02Z token 200 POST "/system/jwt/token" auth=password role=rwa actor="rack-password" ip=198.51.100.7 peer=10.0.3.4 minted=ba9876543210 granted=admin hours=8760
    2026-11-20T10:00:03Z api 200 GET "/apps" auth=jwt role=rwa actor="system-admin" token=ba9876543210 ip=198.51.100.7 peer=10.0.3.4

    $ convox rack audit --token ba9876543210 --since 168h
    2026-11-20T10:00:02Z token 200 POST "/system/jwt/token" auth=password role=rwa actor="rack-password" ip=198.51.100.7 peer=10.0.3.4 minted=ba9876543210 granted=admin hours=8760
    2026-11-20T10:00:03Z api 200 GET "/apps" auth=jwt role=rwa actor="system-admin" token=ba9876543210 ip=198.51.100.7 peer=10.0.3.4
```

### Record Fields

| Field | Meaning |
|-------|---------|
| Type | `token`: access token creation and signing key rotation. `exec`: `convox exec`, `convox run`, `convox instances ssh`, `convox resources console`, `convox proxy`, `convox resources proxy` and `convox cp`. `kubernetes`: calls through the Rack's Kubernetes API proxy, such as `kubectl` with a kubeconfig from `convox rack kubeconfig`. `api`: every other request |
| Status | The HTTP status. `101` when an exec or other session opened. `-` for a Kubernetes proxy call that was let through |
| `auth` | `password` (the Rack API password), `jwt` (an access token from `convox rack access`, or the registry token of an external Build) or `none` |
| `role` | `r`, `rw` or `rwa`: read, write or admin |
| `actor` | For an access token, the token's fixed user: `system-read`, `system-write` or `system-admin`. For the Rack API password, the name the caller sent in the `X-Convox-Actor` header, else `rack-password`. The Console sends the user's email, and the CLI sends the value of `CONVOX_ACTOR` when it is set. For a registry request made with an external Build's token, the actor of the request that created the Build. `(claimed)` marks a name the Rack cannot verify |
| `token` | The fingerprint of the access token used: the first 12 hex characters of its SHA-256 |
| `ip`, `peer` | The caller's address and the direct source of the connection. See below |
| `pid` | On a `convox run` record, the Process ID. An attached `convox run` records `sleep` as its command, and the exec record that follows, whose path carries the same Process ID, has the real command |
| `command` | The full command of an exec, run or instance shell, up to 512 bytes |
| `minted`, `granted`, `hours` | On a token creation: the new token's fingerprint, role and duration in hours. `--token <fingerprint>` shows the creation and every use. From Rack version 3.26.2, also on the `POST "/apps/<app>/builds"` record of an external Build (`convox build --external`, `convox start --external`), with `granted=registry` and `hours=24`; `--token <fingerprint>` then lists the Build and its registry requests. That record has type `api`, so `--type token` does not list it |

To find the fingerprint of a token you hold, for use with `--token`:

```bash
    $ printf %s "$TOKEN" | sha256sum | cut -c1-12
    ba9876543210
```

`ip` is the caller's address only on AWS Racks with [`proxy_protocol`](/configuration/rack-parameters/aws/proxy_protocol) set to `true` or [`router_type`](/configuration/rack-parameters/aws/router_type) set to `contour`. On other AWS Racks, and on GCP, Azure, DigitalOcean and metal Racks, it is a node or load balancer address. The CLI reads the Rack's parameters to decide which warning to print on stderr:

| Rack | stderr |
|------|--------|
| AWS with `proxy_protocol=true` or `router_type=contour` | nothing |
| Other AWS Racks, and GCP, Azure, DigitalOcean and metal Racks | `WARNING: ip is the caller's address only on AWS racks with proxy_protocol=true or router_type=contour, otherwise a node or load balancer address` |
| AWS Rack whose parameters the CLI cannot read: one reached through `RACK_URL`, such as with a token from `convox rack access`, or a Console-managed Rack while it is updating (CLI 3.26.2 or later) | `WARNING: could not read this rack's parameters; ip is the caller's address only on AWS racks with proxy_protocol=true or router_type=contour, otherwise a node or load balancer address` |

An older CLI prints the second line in place of the third. Through `RACK_URL` the third line prints on every AWS Rack, because the Rack API does not report its parameters. Through the Console (`-r <org>/<rack>`), or from the machine that installed a self-managed Rack, the CLI can read the parameters.

Requests made through the Console show the Console's address. `peer` is the direct source of the connection to the Rack API. A call from inside the cluster to the Rack API service shows the calling pod as `peer`, and its `ip` is whatever that caller sent.

### Access and Retention

| Item | Detail |
|------|--------|
| Who can run it | The Rack API password or an `admin` access token. `read` and `write` tokens are refused with `admin role required`. Through the Console, organization Administrators only; deploy keys are refused |
| Version | Rack version 3.26.1 or later and CLI version 3.26.1 or later. An older Rack is refused with `convox rack audit needs rack version 3.26.1 or later` |
| Where the records are | In the Rack's system logs: the `/convox/<rack>/system` CloudWatch log group on AWS, and the Rack's Elasticsearch on GCP, Azure, DigitalOcean and metal Racks. On local Racks the command returns nothing |
| How long they are kept | As long as the system logs. On AWS a log group Convox creates keeps 7 days unless [`cloudwatch_retention_in_days`](/configuration/rack-parameters/aws/cloudwatch_retention_in_days) is set. With [`cloudwatch_disable`](/configuration/rack-parameters/aws/cloudwatch_disable) set to `true`, nothing is readable through the Rack |
| History | Records start with the 3.26.1 Rack API. Earlier requests have no record |

The admin-only rule applies to the Rack API. Anyone who can read the Rack's CloudWatch log group, its Elasticsearch, or a [`syslog`](/configuration/rack-parameters/aws/syslog) destination can read the records as well. The records are stored where the Rack itself can write. For a copy the Rack cannot alter, set [`eks_log_types`](/configuration/rack-parameters/aws/eks_log_types) to `audit,authenticator` and point `syslog` at a destination outside the Rack.

Commands are recorded in full, so a secret typed on a command line ends up in the record.

After a downgrade below 3.26.1, records still within retention appear in `convox rack logs` on the older Rack.

## rack cost

Show what each node pool on the Rack costs, split into what App pods requested, what other pods requested and what no pod requested. Needs Rack version 3.26.2 or later and CLI 3.26.2 or later, on an AWS, Azure or GCP Rack with [`cost_tracking_enable`](/configuration/rack-parameters/aws/cost_tracking_enable) set to `true`. See [Node pool cost](/management/cost-tracking#node-pool-cost) for how each column is computed and how pools are named.

### Usage
```bash
    convox rack cost [--start YYYY-MM-DD] [--end YYYY-MM-DD] [--format table|json]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--end` | | Last UTC day to include, as `YYYY-MM-DD`. Defaults to the current UTC day |
| `--format` | | `table` (default) or `json` |
| `--rack` | `-r` | Rack name |
| `--start` | | First UTC day to include, as `YYYY-MM-DD`. Defaults to the first day stored |

Without `--start` or `--end`, the command shows month-to-date totals. With either flag, `NODE-HOURS` and the dollar columns are summed from the daily history the Rack keeps for [`cost_tracking_history_days`](/configuration/rack-parameters/aws/cost_tracking_history_days) days, `62` by default, and `LABEL`, `INSTANCE`, `CAPACITY` and `NODES` show current values. Both days are included. The CLI refuses a `--start` after `--end`, and any date not in `YYYY-MM-DD` form.

### Examples
```bash
    $ convox rack cost
    POOL            LABEL    INSTANCE   CAPACITY   NODES  NODE-HOURS  SPEND-USD  APPS-USD  OTHER-USD  IDLE-USD
    default                  t3.large   mixed      6      864.00      $61.92     $34.10    $14.62     $13.20
    additional-101  workers  t3.medium  on-demand  2      288.00      $11.98     $6.40     $1.85      $3.73
    TOTAL: $73.90

    $ convox rack cost --start 2026-12-01 --end 2026-12-03
    Range: 2026-12-01 to 2026-12-03 (UTC)
    POOL            LABEL    INSTANCE   CAPACITY   NODES  NODE-HOURS  SPEND-USD  APPS-USD  OTHER-USD  IDLE-USD
    default                  t3.large   mixed      6      432.00      $30.96     $17.05    $7.31      $6.60
    additional-101  workers  t3.medium  on-demand  2      144.00      $5.99      $3.20     $0.93      $1.86
    TOTAL: $36.95
```

Rows are sorted by `SPEND-USD`, highest first. Other lines the command can print:

| Line | When |
|------|------|
| `Range: <start> to <end> (UTC)` | `--start` or `--end` is given |
| `Node pool history starts <date>` | The range starts before the first stored day |
| `No node pool history stored yet` | `--start` or `--end` is given and no daily history is stored |
| `<n> node(s) have no list price for their instance type; their cost shows as $0` | A node's instance type is not in the price table. See [Unpriced instance types](/management/cost-tracking#unpriced-instance-types) |
| `Cost tracking is disabled on this rack. ...` | `cost_tracking_enable` is off. The values are the last stored totals |

`--format json` prints the full response: `month-start`, `as-of`, `spend-usd`, `pricing-source`, `pricing-table-version`, a `pools` array with one object per row (`pool`, `label`, `instance-type`, `capacity-type`, `nodes`, `node-hours`, `spend-usd`, `apps-usd`, `other-usd`, `idle-usd`), `tracking-enabled` while cost tracking runs, `warning-count` when it is above zero, and with a range, `range-start`, `range-end` and `history-start`.

Against a Rack older than 3.26.2, the command exits with `ERROR: node pool cost requires rack version 3.26.2 or later`.

## rack install

Install a new Rack

> note: To install the rack into the console with the specified runtime, region, and optional [parameters](/configuration/rack-parameters): provide orgname/rackname in place of `<name>`

### Usage
```bash
    convox rack install <provider> <name> [option=value]...

    convox rack install <provider> <orgname>/<rackname> region=<region> --runtime=<runtime-id> [option=value]...
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `runtime` | | runtime integration ID |
| `version` | | specify the rack version to install |

> note: To install a rack into an organization with runtime integration, ensure your CLI is updated to the latest version. For detailed instructions on updating CLI, see [CLI Management](/management/cli-rack-management).

> note: Obtain the runtime ID by running `convox runtimes <orgname>`.

### Examples
```bash
    $ convox rack install local dev
    ...

    $ convox rack install aws production region=eu-west-1 node_type=t3.large
    ...

    $ convox rack install aws my-org/staging region=us-east-1 --runtime=20e58437-fab7-4124-aa5a-2e5978f1149e
    ...
```

## rack uninstall

Uninstalls a Rack

### Usage
```bash
    convox rack uninstall <name>
```
### Examples
```bash
    $ convox rack uninstall my-rack
    Upgrading modules...
    Downloading github.com/convox/convox?ref=3.23.3 for system...
    ...
    Destroy complete! Resources: 35 destroyed.
```

With CLI 3.26.2 or later, Terraform's destroy does not read the local kubeconfig, on every provider.

### Karpenter Racks

On an AWS Rack with [`karpenter_enabled`](/configuration/rack-parameters/aws/karpenter_enabled) or [`karpenter_auth_mode`](/configuration/rack-parameters/aws/karpenter_auth_mode) set to `true`, CLI 3.26.2 or later removes the Rack's Karpenter nodes and resources before Terraform's destroy starts, on a Rack of any version. It deletes the NodePools, NodeClaims and EC2NodeClasses, terminates the EC2 instances Karpenter launched for the Rack, and waits up to 5 minutes for a running Karpenter controller to finish. An uninstall that failed on the Karpenter resources with an older CLI completes when run again with this one. A Console-managed Rack gets the same cleanup once the Console runs CLI 3.26.2 or later.

| Output | When |
|--------|------|
| `NOTICE: terminated Karpenter instances before uninstall: i-...` | Instances were terminated |
| `NOTICE: released Karpenter resources the controller did not finalize: ...` | Karpenter resources were left after the wait, and their finalizers were cleared |
| `WARNING: could not terminate Karpenter instances before uninstall: <error>` | Termination failed. Printed after the destroy output; the uninstall continues |
| `WARNING: could not clean up Karpenter before uninstall: <error>` | Any other failure. Printed after the destroy output; the uninstall continues |

### Leftover Network Interfaces on AWS

From Rack version 3.26.2, an AWS uninstall deletes VPC CNI network interfaces left `available` in the Rack's VPC, and the EKS cluster security group, after the cluster is gone and before the subnets and VPC. The security group delete is retried for up to about 15 minutes. When something still cannot be deleted, usually because something else in the VPC references the security group, the uninstall stops with:

```text
could not delete <ids> in <vpc id>, delete them and retry the uninstall
```

Delete the listed interfaces and security groups, then run the uninstall again. On a Rack installed into an existing VPC with [`vpc_id`](/configuration/rack-parameters/aws/vpc_id), the cleanup never stops the uninstall, but an interface it could not delete can still block the delete of a subnet Convox created in that VPC. On a Rack older than 3.26.2, delete the `available` interface, then the `eks-cluster-sg-<rack>-<n>` security group, then retry. See [A rack uninstall is stuck or failed](/help/troubleshooting#a-rack-uninstall-is-stuck-or-failed).

## rack update

Updates a Rack to a new version.

### Usage
```bash
    convox rack update [version]
```
### Examples
```bash
    $ convox rack update
    Upgrading modules...
    Downloading github.com/convox/convox?ref=3.23.3 for system...
    ...
    Apply complete! Resources: 1 added, 4 changed, 1 destroyed.

    Outputs:

    api = https://convox:<redacted>@api.dev.convox
    provider = local
    OK
```

### Update Checks

The CLI refuses these updates before it starts them:

| Update | Refused with |
|--------|--------------|
| An AWS Rack version jump that needs intermediate versions (CLI 3.26.1 or later) | `cannot update directly from <current> to <target>, the Terraform plan fails on that jump`, followed by the versions to update through |
| A downgrade to an earlier minor version | `Downgrade from minor version is not supported for v3 rack. Contact the support.` |
| A downgrade while `router_type=contour` is set | `cannot downgrade to <version> while router_type=contour is set.` |
| A downgrade from 3.26.1 or later to an earlier version while `imds_http_hop_limit=1` and `imds_http_tokens=required` are set (CLI 3.26.1 or later) | `cannot downgrade to <version> while imds_http_hop_limit=1 and imds_http_tokens=required are set.` |

For a refused version jump, update through the listed versions in order, starting each update after the previous one finishes. See [Required Intermediate Versions on AWS](/management/cli-rack-management#required-intermediate-versions-on-aws):

```bash
    $ convox rack update 3.26.1
    ERROR: cannot update directly from 3.24.9 to 3.26.1, the Terraform plan fails on that jump
      update to each version in order, starting each one after the previous update finishes: 3.25.12, 3.25.14, 3.26.1
```

### Terraform Output

On a self-managed Rack, `convox rack install`, `convox rack update`, `convox rack params set` and `convox rack uninstall` print Terraform's output. With CLI 3.26.1 or later, generated passwords and stored credentials in that output are replaced with `<redacted>`: the Rack API password, the registry secret on DigitalOcean, metal and local Racks, `docker_hub_password`, and the DigitalOcean Spaces secret key and API token. Output produced with `TF_LOG` set is not masked. A Console-managed Rack gets the same masking in its update log once the Console runs CLI 3.26.1 or later.

Output saved before the CLI update is not changed. To replace a password that is already in saved logs, rotate it with [rotate_api_password](/configuration/rack-parameters/aws/rotate_api_password). `convox rack kubeconfig` and the Rack's URL still carry the password.

## rack access credential

Generates rack access credential

### Usage
```bash
    convox rack access --role [role] --duration-in-hours [duration]
```
### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `role` | | Access role for the credential. Allowed roles are: `read`, `write`, and `admin`. Requesting an `admin` credential requires the caller to already hold the `admin` role. |
| `duration-in-hours` | | Lifetime of the credential in hours, from `1` to `8760`. |

### Examples
```bash
    $ convox rack access --role read --duration-in-hours 1
    RACK_URL=https://...

    $ export RACK_URL=https://...
    $ convox rack
    Name      v3-rack
    Provider  aws
    Router    router.convox
    Status    running
    Version   ...

```

The output is a `RACK_URL` that carries the access token in place of the Rack API password. Requests made with it appear in [`convox rack audit`](/reference/cli/rack#rack-audit) under the token's fingerprint. Through the Console, `convox rack access` and `convox rack access key rotate` require the organization Administrator role.

## rack access key rotation

Rotates the key that signs access credentials. Every credential created with `convox rack access` stops working once the Rack API restart that the command triggers finishes. The next Rack update restarts the Rack API once more.

From Rack version 3.26.1, the command also replaces a signing key that was changed by hand, for example with `kubectl patch`. Earlier Racks fail in that case with `Apply failed with 1 conflict`.

Rotating the signing key does not change the Rack API password. To replace the password, set [rotate_api_password](/configuration/rack-parameters/aws/rotate_api_password); a password rotation does not revoke access credentials, so after a leak run both.

### Usage
```bash
    convox rack access key rotate
```

### Examples
```bash
    $ convox rack access key rotate
    OK

```

## rack runtimes

List of attachable runtime integrations

### Usage
```bash
    convox rack runtimes
```
### Examples
```bash
    $ convox rack runtimes
    ID                                    TITLE
    20e58437-fab7-4124-aa5a-2e5978f1149e  123456789012
```

## rack runtime attach

Attach runtime integration to the rack

### Usage
```bash
    convox rack runtime attach <runtime_id>
```
### Examples
```bash
    $ convox rack runtime attach 20e58437-fab7-4124-aa5a-2e5978f11
    OK
```

## rack params

Display rack parameters

### Usage
```bash
    convox rack params [--group <name>] [--reveal]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--group` | `-g` | Filter output to a curated logical group. Accepts exact names and unique prefixes |
| `--reveal` | | Show unmasked values for sensitive parameters on a TTY |

### Examples
```bash
    $ convox rack params
    build_node_enabled     true
    high_availability      true
    node_disk              100
    node_type              c5.large
    private                false
```

The listing contains only parameters that have a value stored for the Rack. A parameter left at its default is not returned, so an absent name means it has never been set.

### Masking Sensitive Values

Values for `docker_hub_password`, `secret_key`, `token`, `access_id`, `webhook_signing_key`, and the private EKS connection settings render as `**********` on a TTY to prevent accidental disclosure via terminal output, shell history, screen shares, or captured logs. Empty values display as empty so you can tell whether a sensitive parameter is set. The stored values are unchanged.

Piped and non-TTY output is always unmasked, so backup and automation flows (`convox rack params > rack-state.txt`, `| grep`, `| jq`) continue to return real values. Use `--reveal` on a TTY for one-off inspection when the real value is needed.

```bash
    $ convox rack params | grep docker_hub_password    # pipe: real value
    docker_hub_password    s3cret-t0ken

    $ convox rack params                                # TTY: masked
    docker_hub_password    **********

    $ convox rack params --reveal                       # TTY override: real value
    docker_hub_password    s3cret-t0ken
```

### Group Filter

Pass `-g` / `--group` to narrow the output to one of a curated set of logical groups. Useful when a fully featured rack emits 100+ parameters and you want the handful relevant to a specific task.

| Group | Covers |
|-------|--------|
| `build` | build node config, buildkit, additional build groups |
| `cost` | cost tracking and allocation tags |
| `domain` | rack domain and TLS toggle |
| `gpu` | GPU/NVIDIA device plugin, DCGM exporter, observability, Prometheus metrics |
| `ingress` | router type (NGINX/Contour), idle timeout, TLS cert duration, Envoy resources |
| `karpenter` | Karpenter autoscaling configuration |
| `logging` | syslog, telemetry, fluentd, EKS audit logs, Grafana, Prometheus |
| `network` | VPC, subnets, CIDR, routing, NLB, DNS resolver |
| `nlb` | NLB config: listeners, cross-zone, allow-CIDR, preserve-client-IP, deletion protection (v2 racks) |
| `nodes` | default node-group config, user-data, GPU, kubelet tuning |
| `registry` | Docker Hub, ECR, image caching, storage buckets |
| `retention` | release retention policy |
| `scaling` | capacity counts, HA, HPA/VPA/KEDA, schedules, PDB, disruption budgets |
| `security` | access controls, whitelist, IAM, encryption, private EKS, IMDS, TLS, credentials |
| `storage` | CSI drivers, EBS/EFS/Azure Files, registry and Elasticsearch disks |
| `versions` | K8s and managed component versions |

Exact names and unique prefixes both resolve:

```bash
    $ convox rack params -g karpenter -r prod
    karpenter_arch                    amd64
    karpenter_auth_mode               true
    karpenter_enabled                 true
    ...

    $ convox rack params -g karp -r prod              # prefix match
    ...

    $ convox rack params --group security -r prod     # long form
    access_id                          **********
    docker_hub_password                **********
    ebs_volume_encryption_enabled      true
    eks_control_plane_private_subnets  true
    ...
```

Ambiguous prefixes print a disambiguating hint and the full group list so names are discoverable without leaving the command:

```bash
    $ convox rack params -g s
    ERROR: group 's' matches multiple groups: scaling, security, storage (use 'sca', 'sec', or 'sto')
      available groups:
      build        build node config, buildkit, additional build groups
      domain       rack domain and TLS toggle
      ...
```

Unknown groups print the same list. The filter is applied client-side on top of the rack response, so sensitive-value masking and `--reveal` compose with `--group` (`convox rack params -g security --reveal` shows unmasked credentials).

## rack params set

Set rack parameters

### Usage
```bash
    convox rack params set <Key=Value> [Key=Value]... [--force]
```

### Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--force` | `-f` | Override the unknown-key, managed-parameter, destructive-removal, whitelist-lockout, fast-image-pull throughput, Elasticsearch volume shrink, EKS control-plane subnet, Arm `node_type`, and restricted instance metadata guards |

### Examples
```bash
    $ convox rack params set node_type=t3.large
    Updating parameters... OK
```

### Parameter Validation

The CLI validates parameters before sending them to the Rack. This catches common errors before they reach Terraform:

- **Unknown parameters** are rejected with a suggestion if a close match exists:
  ```
  unknown parameter 'node_tyep' for aws provider
         Did you mean 'node_type'?
         Run 'sudo convox update' to get the latest parameter support, or use --force to override.
  ```
- **Install-only parameters** (`high_availability`, `private`, `cidr`, `vpc_id`, `region`, `availability_zones`, subnet IDs) cannot be changed after rack creation.
- **Managed parameters** (`image`, `release`, `k8s_version`, addon versions) are set automatically by `convox rack update` and cannot be modified directly.
- **Empty values** are rejected for parameters that require explicit values. Parameters that support clearing (labels, taints, schedules, credentials) accept empty strings.
- **Type validation** is enforced for specific parameters (e.g., `karpenter_auth_mode` must be `true` or `false`, `node_capacity_type` must be `on_demand`, `spot`, or `mixed`).
- **Destructive removals** are rejected as of 3.25.4. A change that drops a node pool, node group, or build group identifier from `additional_karpenter_nodepools_config`, `additional_node_groups_config`, or `additional_build_groups_config` reports what it removes and what pins to it:
  ```
  ERROR: destructive change, removes node pools from the rack: batch, gpu
         Their nodes are drained and deleted. Services pinned to convox.io/nodepool=batch or convox.io/nodepool=gpu become unschedulable.
         Re-run with --force to proceed
  ```
- **Router whitelist lockout** is rejected as of 3.25.6. A `whitelist` that does not include `0.0.0.0/0` blocks every client outside those ranges, including Convox Console:
  ```text
  ERROR: param 'whitelist' does not include 0.0.0.0/0
         The rack router serves the rack API, so this blocks every client outside
         these ranges, including Convox Console. A Console-managed rack that blocks
         Console cannot be updated through Convox again without editing the load
         balancer rules in your cloud provider.
         Re-run with --force to proceed
  ```
- **Image pull throughput** is checked as of 3.25.7. Setting [`fast_image_pull_enable`](/configuration/rack-parameters/aws/fast_image_pull_enable) to `true` is refused while a node volume that would receive the feature is below 600 MiB/s, and so is lowering [`node_volume_throughput`](/configuration/rack-parameters/aws/node_volume_throughput) or a Karpenter volume parameter back under that while the feature is on:
  ```text
  ERROR: fast_image_pull_enable requires at least 600 MiB/s of node volume throughput.
         AWS documents image pulls getting SLOWER below that with this feature on.
         Currently: node_volume_throughput=125
         Raise node_volume_throughput to 600 or higher in the same call, or re-run with --force to proceed
  ```
- **Elasticsearch volume size** is checked as of 3.25.11. On GCP, Azure, DigitalOcean and metal Racks, [`elasticsearch_disk`](/configuration/rack-parameters/gcp/elasticsearch_disk) must be a whole number of Gi of at least `5Gi`, and a value below the one currently set is refused because the volumes cannot shrink:
  ```text
  ERROR: param 'elasticsearch_disk' cannot be below the current 10Gi: the volumes can grow but not shrink (use --force to set it anyway)
  ```
- **Syslog endpoints** are checked by CLI 3.25.12 or later. Each comma-separated entry of [`syslog`](/configuration/rack-parameters/aws/syslog) must be `tcp://`, `tcp+tls://` or `udp://`, then a host and an optional port:
  ```text
  ERROR: param 'syslog' must be tcp://, tcp+tls:// or udp:// followed by a host and optional port, such as tcp+tls://logs.example.com:6514 (got "udp+tls://logs.example.com:6514")
  ```
- **Fluentd memory** is checked by CLI 3.25.12 or later. [`fluentd_memory`](/configuration/rack-parameters/aws/fluentd_memory) must be a whole number of `Mi` or `Gi`:
  ```text
  ERROR: param 'fluentd_memory' must be a whole number of Mi or Gi, such as 200Mi or 1Gi
  ```
- **Arm primary node pool** is refused on GCP and Azure by CLI 3.25.12 or later. An Arm [`node_type`](/configuration/rack-parameters/gcp/node_type), such as GCP `t2a-standard-4` or Azure `Standard_D4ps_v5`, is refused; Arm nodes go in `additional_node_groups_config` instead ([GCP](/configuration/rack-parameters/gcp/additional_node_groups_config#arm-node-pools), [Azure](/configuration/rack-parameters/azure/additional_node_groups_config#arm-node-pools)). `--force` sets it anyway, but the Rack does not support an Arm primary node pool:
  ```text
  ERROR: param 'node_type' t2a-standard-4 is an Arm machine type; the primary node pool must stay x86
    Add Arm nodes with additional_node_groups_config instead.
    Re-run with --force to proceed
  ```
- **Hyperdisk boot disks** are required on GCP by CLI 3.25.12 or later. An `additional_node_groups_config` entry with a C4A, N4A or A4X machine type must set `disk_type` to `hyperdisk-balanced` ([GCP Arm node pools](/configuration/rack-parameters/gcp/additional_node_groups_config#arm-node-pools)):
  ```text
  ERROR: node type 'c4a-standard-4' boots only from Hyperdisk; set disk_type to hyperdisk-balanced
  ```
- **Arm node pools on Azure** are accepted with a warning by CLI 3.25.12 or later. An Arm entry in `additional_node_groups_config` without `dedicated: true`, or an Arm entry in `additional_build_groups_config`, prints one of these lines ([Azure Arm node pools](/configuration/rack-parameters/azure/additional_node_groups_config#arm-node-pools)):
  ```text
  WARNING: additional_node_groups_config type Standard_D4ps_v5 is an Arm machine type without dedicated: true. Pods with x86-only images can schedule on it and fail to start.
  WARNING: additional_build_groups_config type Standard_D4ps_v5 is an Arm machine type. Builds of apps without the BuildArch app parameter can run on it and produce Arm-only images.
  ```
- **The router image** can be cleared by CLI 3.25.13 or later. [`nginx_image`](/configuration/rack-parameters/azure/nginx_image) is a managed parameter, so setting or clearing it needs `--force`. `convox rack params set nginx_image= --force` removes the stored value, and the router returns to the Convox default image on that update. A 3.25.12 CLI rejects the empty value with `param 'nginx_image' requires an explicit value (omit to keep current)`. When the stored `nginx_image` pins an ingress-nginx controller older than v1.13.9, v1.14.5 or v1.15.1, `convox rack update`, `convox rack params set` and `convox rack install` end with:
  ```text
  WARNING: nginx_image pins ingress-nginx controller v1.12.0, which is older than the patched v1.13.9, v1.14.5 and v1.15.1 releases. Rack updates keep this image until nginx_image is changed or cleared with 'convox rack params set nginx_image= --force'.
  ```
- **Password rotation** is checked by CLI 3.26.1 or later. [`rotate_api_password`](/configuration/rack-parameters/aws/rotate_api_password) accepts only `true`. Any other value is refused, also with `--force`:
  ```text
  ERROR: param 'rotate_api_password' only accepts true
  ```
- **Native multi-architecture builds** are checked on AWS by CLI 3.26.1 or later, and `--force` does not skip the checks. Setting [`karpenter_build_native_arch_enabled`](/configuration/rack-parameters/aws/karpenter_build_native_arch_enabled) to `true` is refused unless `karpenter_enabled` and `build_node_enabled` are `true`. While it is on, a `karpenter_build_instance_families` list without a family for each architecture the Rack's Karpenter pools run is refused:
  ```text
  ERROR: karpenter_build_native_arch_enabled=true requires karpenter_enabled=true and build_node_enabled=true
  ERROR: karpenter_build_instance_families (c7g) has no amd64 family; with karpenter_build_native_arch_enabled=true the build pool needs a family for each architecture the rack runs
  ```
- **Restricted instance metadata** is checked on AWS by CLI 3.26.1 or later. Setting [`imds_http_hop_limit`](/configuration/rack-parameters/aws/imds_http_hop_limit) to `1` together with `imds_http_tokens=required` is refused until [`pod_identity_agent_enable`](/configuration/rack-parameters/aws/pod_identity_agent_enable) is `true` from an earlier call. Setting all three in one call is refused as well:
  ```text
  ERROR: imds_http_hop_limit=1 with imds_http_tokens=required requires pod_identity_agent_enable=true
    to be set first, on rack version 3.26.1 or later. With those metadata options pods cannot
    read node credentials, and the EBS and EFS volume controllers use EKS Pod Identity instead.
    First run:
      convox rack params set pod_identity_agent_enable=true
    Wait for the update to complete, then set the metadata options. Use --force to override
  ```
  Turning the agent off is refused while those metadata options are set, and in the same call as any other parameter:
  ```text
  ERROR: pod_identity_agent_enable=false must be set in a call of its own, and not while
    imds_http_hop_limit=1 with imds_http_tokens=required is set: the EBS and EFS volume
    controllers take their AWS credentials from EKS Pod Identity. To turn it off, first run:
      convox rack params set imds_http_hop_limit=3
    Wait for the update to complete, then set pod_identity_agent_enable=false alone.
    Use --force to override
  ```
- **App access to the Rack API** prints warnings with CLI 3.26.1 or later, and the change is applied. Setting [`app_rack_url_disable`](/configuration/rack-parameters/aws/app_rack_url_disable) to `true` prints the first line below. Setting [`router_user_snippets_disable`](/configuration/rack-parameters/aws/router_user_snippets_disable) to `true` prints the second, and also the third unless `app_rack_url_disable` is `true` in the same call or already stored:
  ```text
  WARNING: running app processes keep RACK_URL until each app's next deploy. Apps that call the rack API through RACK_URL lose access and need their own, set with 'convox env set'.
  WARNING: apps already using -snippet ingress annotations keep them until their next deploy, which is then refused. Remove the annotations first.
  WARNING: router_user_snippets_disable does not stop apps that call the rack API through RACK_URL. Set app_rack_url_disable=true as well.
  ```
- **Instance metadata hop limits** are range-checked on AWS by CLI 3.26.2 or later, and `--force` does not skip the check. [`imds_http_hop_limit`](/configuration/rack-parameters/aws/imds_http_hop_limit) must be an integer from 1 to 64, and [`karpenter_build_imds_hop_limit`](/configuration/rack-parameters/aws/karpenter_build_imds_hop_limit) an integer from 0 to 64. Only values in the command are checked, except that a command with `karpenter_enabled=true` also checks the stored `karpenter_build_imds_hop_limit`:
  ```text
  ERROR: imds_http_hop_limit must be an integer from 1 to 64
  ERROR: karpenter_build_imds_hop_limit must be an integer from 0 to 64
  ```
- **Webhook signing key** is checked on every provider by CLI 3.26.2 or later, and `--force` does not skip the check. A [`webhook_signing_key`](/configuration/rack-parameters/aws/webhook_signing_key) value the Rack cannot sign webhooks with is refused with the first rule it fails, such as:
  ```text
  ERROR: webhook_signing_key: key #1 is too short (12 chars = 6 bytes); minimum is 32 bytes (64 hex chars). Generate with: openssl rand -hex 32
  ```
  Only the value in the command is checked, so setting a valid key replaces a stored key that fails the check.

The Console applies the hop limit ranges and the `webhook_signing_key` check to a Console-managed Rack for every CLI version.

Use `--force` to bypass the unknown-key, managed-parameter, destructive-removal, whitelist-lockout, fast-image-pull throughput, Elasticsearch volume shrink, EKS control-plane subnet, Arm `node_type` and restricted instance metadata guards. Install-only, empty-value, and type validators, including the `syslog`, `fluentd_memory`, Hyperdisk, `rotate_api_password`, native multi-architecture build, hop limit range and `webhook_signing_key` checks, cannot be overridden.

> The `schedule_rack_scale_down` and `schedule_rack_scale_up` parameters must be set together.

## rack releases

List rack version history

### Usage
```bash
    convox rack releases
```
### Examples
```bash
    $ convox rack releases
    VERSION  UPDATED
    3.23.4   2 days ago
    3.23.3   2 weeks ago
    3.23.2   3 weeks ago
```

## rack scale

Scale the rack

### Usage
```bash
    convox rack scale
```

### Flags

| Flag | Short | Type | Description |
|------|-------|------|-------------|
| `--count` | `-c` | int | Instance count |
| `--type` | `-t` | string | Instance type |

### Examples
```bash
    $ convox rack scale
    Autoscale  Yes
    Count      3
    Status     running
    Type       t3.small

    $ convox rack scale --count 5 --type t3.large
    Scaling rack... OK
```

## rack karpenter cleanup

Clean up orphaned Karpenter nodes after disabling Karpenter. Terminates backing EC2 instances, cordons and drains Kubernetes nodes (respecting PodDisruptionBudgets), strips Karpenter finalizers, and removes stale CRD objects (NodePools, NodeClaims, EC2NodeClasses).

Safe to run multiple times. See [Disabling Karpenter](/configuration/scaling/karpenter#disabling-karpenter) for the full workflow.

### Usage
```bash
    convox rack karpenter cleanup
```

### Examples
```bash
    $ convox rack karpenter cleanup -r rackName
    Cleaning up Karpenter nodes... OK
```

## rack kubeconfig

Output a Kubernetes configuration file for connecting to the underlying cluster

### Usage
```bash
    convox rack kubeconfig
```
### Examples
```bash
    $ convox rack kubeconfig
    apiVersion: v1
    clusters:
    - cluster:
        server: https://api.0a1b2c3d4e5f.convox.cloud/kubernetes/
    name: kubernetes
    contexts:
    - context:
        cluster: kubernetes
        user: proxy
    name: proxy@kubernetes
    current-context: proxy@kubernetes
    kind: Config
    preferences: {}
    users:
    - name: proxy
    user:
        username: convox
        password: abcdefghijklmnopqrstuvwxyz
```
## rack mv

Transfer the management of a Rack from an individual user to an organization or vice versa.
> note: rack name should be same

### Usage
```bash
    convox rack mv <from> <to>
```
### Examples
```bash
    $ convox rack mv dev acme/dev
    moving rack dev to acme/dev... OK

    $ convox rack mv acme/dev dev
    moving rack acme/dev to dev... OK
```

## See Also

- [Rack Parameters](/configuration/rack-parameters) for parameter reference
- [CLI Rack Management](/management/cli-rack-management) for management best practices
