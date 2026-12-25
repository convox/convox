---
title: "Service"
description: "A Service is a horizontally-scalable collection of durable Processes that can run at a static count or autoscale in a range based on metrics."
slug: service
url: /reference/primitives/app/service
---
# Service

A Service is a horizontally-scalable collection of durable [Processes](/reference/primitives/app/process).

[Processes](/reference/primitives/app/process) that belong to a Service are automatically restarted upon termination.

Services can be scaled to a static count or autoscaled in a range based on metrics.

## Service Definition

```yaml
services:
  web:
    build: .
    health: /check
    port: 5000
    scale: 3
```

```yaml
services:
  grpc:
    build: .
    port: grpc:5551
    grpcHealthEnabled: true
```

```yaml
services:
  web:
    agent: false
    annotations:
      - test.annotation.org/value=foobar
    build:
      manifest: Dockerfile
      path: .
    certificate:
      duration: 2160h
    command: bin/web
    deployment:
      minimum: 25
      maximum: 100
    domain: ${WEB_HOST}
    dnsConfig:
      ndots: 5
    environment:
      - FOO
      - BAR=qux
    health:
      grace: 10
      interval: 5
      path: /check
      timeout: 3
    liveness:
      path: /liveness/check
      grace: 15
      interval: 5
      timeout: 3
      successThreshold: 1
      failureThreshold: 3
    internal: false
    initContainer:
      command: "bin/migrate"
    ingressAnnotations:
      - nginx.ingress.kubernetes.io/limit-rpm=10
    labels:
      convox.com/test: true
    lifecycle:
      preStop: "sleep 10"
      postStart: "sleep 10"
    port: 5000
    ports:
      - 5001
      - port: 5002
        protocol: udp
    privileged: false
    scale:
      count: 1-3
      limit:
        cpu: 500
        memory: 1024
      cpu: 250
      memory: 512
      targets:
        cpu: 50
        memory: 80
        external:
          - name: "datadogmetric@default:web-requests"
            averageValue: 200
    securityContext:
      runAsNonRoot: true
      readOnlyRootFilesystem: true
      allowPrivilegeEscalation: false
      capabilities:
        drop:
          - ALL
      seccompProfile: RuntimeDefault
    singleton: false
    sticky: true
    termination:
      grace: 45
    test: make test
    timeout: 180
    tls:
      redirect: true
    whitelist: 10.0.0.128/16,192.168.0.1/32
```

| Attribute     | Type       | Default             | Description                                                                                                                                |
| ------------- | ---------- | ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| **agent**       | boolean    | false               | Set to **true** to declare this Service as an [Agent](/configuration/agents)                                                      |
| **annotations** | list       |                     | A list of annotation keys and values to populate the metadata for the deployed pods and their serviceaccounts                              |
| **accessControl** | map       |                     | Specification of the pod access control management. Currently only IAM using AWS pod identity is supported |
| **build**       | string/map | .                   | Build definition (see below)                                                                                                                                            |
| **certificate**| map         |                     | Define certificate parameters                                                                       |
| **command**     | string     | **CMD** of Dockerfile | The command to run to start a [Process](/reference/primitives/app/process) for this Service                                                                       |
| **deployment**  | map        |                     | Manual control over deployment parameters                                                                                                  |
| **domain**      | string     |                     | A custom domain(s) (comma separated) to route to this Service                                                                              |
| **dnsConfig**      | map     |                     | DNS configuration for the service |
| **environment** | list       |                     | A list of environment variables from the [Release](/reference/primitives/app/release) environment, each `KEY` (must be set) or `KEY=default`. See [Environment Variables](/configuration/environment) |
| **grpcHealthEnabled** | boolean   |      false          | Enables gRPC health checking (configures both readiness and liveness probes). Must follow the [gRPC health protocol](https://github.com/grpc/grpc/blob/master/doc/health-checking.md). See [Health Checks](/configuration/health-checks#grpc-health-checks). |
| **health**      | string/map | /                   | Health check definition (see below)                                                                                                        |
| **liveness** | map |      | Liveness check definition (see below). By default it is disabled. If it fails then service will restart |
| **startupProbe** | map |  | Startup probe definition. Set `path` (HTTP) or `tcpSocketPort` (TCP) to enable. Timing parameters default to the **liveness** check values when left unset, and you can set them explicitly on `startupProbe` to override. See [Health Checks](/configuration/health-checks#startup-probes) |
| **image**       | string     |                     | An external Docker image to use for this Service (supersedes **build**). On a Rack with [build_registry_scope](/configuration/rack-parameters/aws/build_registry_scope) set to `app` (Rack version 3.26.3 or later), the Build fails when the image is in another App's repository of the Rack registry |
| **imagePullSecrets** | list  |                     | Credentials for pulling container images from private registries at runtime (see [imagePullSecrets](#imagepullsecrets) below). Distinct from [Private Registries](/configuration/private-registries) which apply at build time |
| **ingressAnnotations** | list       |                     | A list of annotation keys and values to add in ingress resource. Check below for reserved annotation keys |
| **initContainer** | map       |                     | Runs a container to completion before the main service container starts. Use for migrations, dependency checks, or setup tasks (see [initContainer](#initcontainer) below) |
| **internal**    | boolean    | false               | Set to **true** to make this Service only accessible inside the Rack                                                                         |
| **internalRouter** | boolean    | false               | Set to **true** to make this Service only accessible using the internal load balancer. Requires the rack parameter [internal_router](/configuration/rack-parameters/aws/internal_router) to also be **true**. |
| **init**        | boolean    | true                | Set to **false** to disable the init process for this Service. When enabled, an init process runs as PID 1 and handles signal forwarding and zombie process reaping |
| **labels** |  map  |       | Custom labels for k8s resources. See here for [syntax and character set](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set). The following keys are reserved: `system`, `rack`, `app`, `name`, `service`, `release`, `type`. From Rack version 3.26.2, a key or value that breaks the Kubernetes label syntax fails the Build and the promote with an error naming the label and the reason. `convox build --external`, `convox deploy --external` and `convox start` run the Build check on your machine, which needs CLI 3.26.2; with an older CLI the check runs in the Rack, at Build or at promote |
| **lifecycle** |  map  |       | The prestop and poststart hooks enable running commands before terminating and after starting the container, respectively |
| **configMounts** | list |     | Mount configuration files into the container filesystem. See [Config Mounts](/configuration/config-mounts) |
| **nodeAffinityLabels** | map |  | Node affinity rules for workload placement. See [Workload Placement](/configuration/scaling/workload-placement) |
| **nodeSelectorLabels** | map |  | Node selector labels for workload placement. See [Workload Placement](/configuration/scaling/workload-placement) |
| **port**        | string     |                     | The port that the default Rack balancer will use to [route incoming traffic](/configuration/load-balancers). For grpc service specify the scheme: `grpc:5051`|
| **ports**       | list       |                     | A list of ports available for internal [service discovery](/configuration/service-discovery) or custom [Balancers](/reference/primitives/app/balancer). Supports TCP (default) and UDP protocols |
| **podManagementPolicy** | string | `OrderedReady` | StatefulSet pod start and scale policy. Use `OrderedReady` or `Parallel`; requires `stateful: true`. Requires rack version 3.25.4 or later |
| **privileged**  | boolean    | false               | Set to **true** to allow [Processes](/reference/primitives/app/process) of this Service to run as root inside their container. Use with caution as this grants elevated permissions |
| **resources**   | list       |                     | A list of [Resources](/reference/primitives/app/resource) to make available to this Service (e.g. databases) |
| **scale**       | map        | 1                   | Define scaling parameters (see below)                                                                                                      |
| **securityContext** | map   |                     | Container security settings including capabilities, read-only filesystem, and seccomp profiles (see below)                               |
| **singleton**   | boolean    | false               | Set to **true** to prevent extra [Processes](/reference/primitives/app/process) of this Service from being started during deployments                               |
| **spreadAcrossNodes** | string |                  | Set to `balanced` or `one-per-node` to require this Service's replicas to run on more than one node (see [spreadAcrossNodes](#spreadacrossnodes) below). Requires Rack version 3.25.10 or later |
| **spreadAcrossZones** | boolean | false            | Set to **true** to spread this Service's pods across availability zones (see [spreadAcrossZones](#spreadacrosszones) below). Requires rack version 3.25.4 or later |
| **stateful**    | boolean    | false               | Set to **true** to give each replica stable identity and its own PersistentVolumeClaim. Requires rack version 3.25.4 or later. See [Volumes](/configuration/volumes#per-replica-persistent-volumes) |
| **sticky**      | boolean    | false               | Set to **true** to enable sticky sessions. Cannot be combined with `scale.autoscale.http`                                                    |
| **termination** | map        |                     | Termination related configuration                                                                                                          |
| **test**        | string     |                     | A command to run to test this Service when running **convox test**                                                                           |
| **timeout**     | number     | 60                  | Timeout period (in seconds) for reading/writing requests to/from your service. It also limits how long a request waits for a Service with `scale.autoscale.http` to start from zero. See [HTTP scale to zero](/configuration/scaling/keda#http-scale-to-zero) |
| **tls**         | map        |                     | TLS-related configuration                                                                                                                  |
| **volumes**        | list    |                     | List of [Volumes](/configuration/volumes) to mount (short-form string syntax, e.g. `/data`) |
| **volumeOptions**  | list    |                     | List of volumes to attach with service (advanced configuration, see below) |
| **whitelist**   | string     |                     | Comma delimited list of CIDRs, e.g. `10.0.0.0/24,172.10.0.1`, to allow access to the service                                                                                                                  |

> By default a Service receives every variable set with `convox env set`. The [EnvironmentScope](/configuration/app-parameters/aws/EnvironmentScope) app parameter limits each Service to the variables its own `environment` and the top-level `environment` declare (Rack version 3.26.2 or later).

> The `drain` attribute is deprecated. Use `termination.grace` instead.

### annotations
You can use annotations to attach arbitrary non-identifying metadata to objects. Clients such as tools and libraries can retrieve this metadata. On Convox, annotations will reflect in pods and service accounts.

Convox also recognizes `convox.com/pdb-disabled=true` as a way to opt a service out of its Convox-managed PodDisruptionBudget. See [Disabling PDB for a Service](/configuration/scaling/autoscaling#disabling-pdb-for-a-service) for details.

Here are some examples of information that can be recorded in annotations:
- Build, release, or image information like timestamps, release IDs, git branch, PR numbers, image hashes, and registry address.
- Fields managed by a declarative configuration layer. Attaching these fields as annotations distinguishes them from default values set by clients or servers, and from auto-generated fields and fields set by auto-sizing or auto-scaling systems.
- User or tool/system provenance information, such as URLs of related objects from other ecosystem components.
- Configure a service to assume an AWS IAM Role via IRSA. For example:

```yaml
environment:
  - PORT=3000
services:
  web:
    annotations:
      - eks.amazonaws.com/role-arn=arn:aws:iam::accountID:role/yourOwnIAMRole
    domain: ${HOST}
    build: .
    port: 3000
```
### accessControl

| Attribute  | Type   | Default    | Description                                                   |
| ---------- | ------ | ---------- | ------------------------------------------------------------- |
| **awsPodIdentity** | map |  | The specification for IAM Role for AWS Pod Identity. AWS only. Requires [pod_identity_agent_enable](/configuration/rack-parameters/aws/pod_identity_agent_enable) set to `true` on the Rack. |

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
```

### accessControl.awsPodIdentity

| Attribute  | Type   | Default    | Description                                                   |
| ---------- | ------ | ---------- | ------------------------------------------------------------- |
| **policyArns** | list |  | The IAM policy ARNs to attach to the Service's IAM role, AWS managed (`arn:aws:iam::aws:policy/<name>`) or your own (`arn:aws:iam::<account>:policy/<path/name>`). From Rack version 3.26.1, any other value, such as a role ARN, a bare policy name or an empty entry, fails the promote with `service <name>: accessControl.awsPodIdentity.policyArns: "<value>" is not an IAM policy ARN` |

> Pod identity must be enabled on rack before specifying this.

`awsPodIdentity` is for AWS APIs. To sign in to a service outside AWS that trusts the cluster's OIDC issuer, mount a [service account token volume](/configuration/volumes#service-account-token-volumes).

The first Release that adds `awsPodIdentity` to a Service, or adds a [Timer](/reference/primitives/app/timer) that runs on such a Service, waits about 90 seconds before its rollout starts, while AWS propagates the pod identity association. The App shows `updating` during the wait, and the deploy output shows a line such as `Waiting 1m30s for pod identity association to propagate` (except on Racks with [app_cloudwatch_disable](/configuration/rack-parameters/aws/app_cloudwatch_disable) or [cloudwatch_disable](/configuration/rack-parameters/aws/cloudwatch_disable) set to `true`). Several new Services in one Release share one wait. Later Releases of the same Services do not wait, and neither does a change to `policyArns` on a Service that already has them. This applies to Rack version 3.26.1 or later; on earlier versions the promote request itself waits about 90 seconds for each new association, one after another.

### build

| Attribute  | Type   | Default    | Description                                                   |
| ---------- | ------ | ---------- | ------------------------------------------------------------- |
| **args**     | list   |            | Build arguments to pass during the build. See [Build Arguments](/reference/primitives/app/build#build-arguments) |
| **manifest** | string | Dockerfile | The filename of the Dockerfile                                |
| **path**     | string | .          | The path to build for this Service, relative to the root of the uploaded source directory (not to the directory of the file passed with `--manifest`). From Rack version 3.25.14 the path must stay inside the source directory; a path such as `../..` fails the Build with `build path is outside the source: <path>` |

> Specifying **build** as a string will set the **path** and leave the other values as defaults.

### certificate

| Attribute  | Type   | Default    | Description                                                   |
| ---------- | ------ | ---------- | ------------------------------------------------------------- |
| **duration** | string | 2160h | Certificate renew frequency period                                |
| **id** | string |  | ID of the generated certificate to use instead of creating a new certificate. If specified, the `duration` value will not have any effect, since the certificate is already generated |

### deployment

| Attribute | Type   | Default | Description                                                                      |
| --------- | ------ | ------- | -------------------------------------------------------------------------------- |
| **maximum** | number | 200     | The maximum percentage of Processes to allow during rolling deploys. Defaults to 100 for agents and singletons. |
| **minimum** | number | 50      | The minimum percentage of healthy Processes to keep alive during rolling deploys. Defaults to 0 for agents and singletons. |
| **progressDeadline** | number |         | Seconds a rollout of this Service may go without progress before it is failed and rolled back. Unset by default. Accepts `30` to `21600`. Requires rack version 3.25.5 or later. See [Rolling Updates](/deployment/rolling-updates#failure-detection). |
| **crashRestartLimit** | number | 0 | Container restarts this Service may accumulate during a rollout before the deploy is aborted and rolled back. `0` inherits the Rack default, `-1` disables the check, a positive number arms it. Requires rack version 3.25.5 or later. See [Rolling Updates](/deployment/rolling-updates#failure-detection). |

Agent Services run as DaemonSets and stateful Services run as StatefulSets. Neither carries a rollout progress deadline, so `progressDeadline` renders no deadline on those workloads, and `crashRestartLimit` is the only failure detection available for them. A stateful Service's `progressDeadline` still counts toward the App's overall rollout timeout.

A `progressDeadline` of `3000` or above arms no failure detection. It only raises the App's rollout timeout.

`crashRestartLimit: -1` opts a Service out of a Rack-wide [deploy_crash_restart_limit](/configuration/rack-parameters/aws/deploy_crash_restart_limit). There is no matching per-Service opt-out for [deploy_progress_deadline](/configuration/rack-parameters/aws/deploy_progress_deadline).

### dnsConfig

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **ndots**     | int |         | The ndots option for the dns config |



### ingressAnnotations

This accepts list of strings where in each string annotation key and value is separated by `=` sign:

```yaml
services:
  web:
    build: .
    port: 3000
    ingressAnnotations:
      - nginx.ingress.kubernetes.io/limit-rpm=10
      - nginx.ingress.kubernetes.io/enable-access-log=false
```

Reserved annotation keys:
- `alb.ingress.kubernetes.io/scheme`
- `cert-manager.io/cluster-issuer`
- `cert-manager.io/duration`
- `nginx.ingress.kubernetes.io/backend-protocol`
- `nginx.ingress.kubernetes.io/proxy-connect-timeout`
- `nginx.ingress.kubernetes.io/proxy-read-timeout`
- `nginx.ingress.kubernetes.io/proxy-send-timeout`
- `nginx.ingress.kubernetes.io/server-snippet`
- `nginx.ingress.kubernetes.io/affinity`
- `nginx.ingress.kubernetes.io/session-cookie-name`
- `nginx.ingress.kubernetes.io/ssl-redirect`
- `nginx.ingress.kubernetes.io/whitelist-source-range`

What a `nginx.ingress.kubernetes.io/*` key does depends on the Rack's [router](/configuration/ingress-router):

| Router | `nginx.ingress.kubernetes.io/*` keys |
| ------ | ------------------------------------ |
| nginx | Applied to the Service's Ingress |
| Contour | `limit-rps` is applied. Keys with no Contour equivalent, such as snippets, `proxy-body-size` and `rewrite-target`, are not applied, and the Rack log names them in a `WARNING:` line |
| Envoy Gateway (Rack version 3.26.3 or later) | Not applied, except `use-regex`, which has no effect on a Service because its Ingress has no path. While the Rack is moving from nginx, every other key is a [blocked item](/configuration/ingress-router#blocked-items): `convox rack` lists `annotation <key> is not supported`, and traffic stays on nginx until the annotation is removed or `router_migration=force` is set. After the switch, a deploy that adds one succeeds and the annotation has no effect. See [Moving to Envoy Gateway](/configuration/ingress-router#moving-to-envoy-gateway) |

#### nginx Snippets

An annotation whose key starts with `nginx.ingress.kubernetes.io/` and ends in `-snippet`, such as `configuration-snippet` or `auth-snippet`, adds raw nginx configuration to the router that every App on the Rack shares.

- On a Rack with [router_user_snippets_disable](/configuration/rack-parameters/aws/router_user_snippets_disable) set to `true` (Rack version 3.26.1 or later), a deploy whose Services carry a snippet annotation is refused at promote with `service <name>: ingress annotation <key> is not allowed while router_user_snippets_disable=true`. The Build still runs, and `--force` does not bypass the check.
- The refusal covers `convox deploy`, `convox releases promote`, `convox releases rollback`, `convox env set --promote` and `convox apps import`. An App that already runs snippets keeps them until its next deploy, which is then refused, so remove the annotations first. `convox apps params set`, `convox apps lock` and `convox apps unlock` keep working for such an App.

From Rack version 3.26.3, a promote also tests each Service's `configuration-snippet` against the Rack's running nginx router. When nginx cannot load the snippet, the promote is refused with the nginx error, after the Build and before anything is applied:

```text
service web: ingress annotation nginx.ingress.kubernetes.io/configuration-snippet is not valid for this rack's router: unknown directive "more_set_headerz"
```

| Case | Behavior |
| ---- | -------- |
| Checked | `convox deploy`, `convox releases promote`, `convox releases rollback`, `convox env set --promote`, `convox apps import`, and a promote from the Console |
| Not checked | `convox apps params set`, `convox apps lock` and `convox apps unlock` |
| `--force` | Skips this check on `convox deploy`, `convox releases promote` and `convox releases rollback`. After `convox env set --promote` or `convox apps import`, run `convox releases promote <release> --force`. A snippet that nginx cannot load then stops the router from applying changes for every App. `--force` does not skip the `router_user_snippets_disable` or `subs_filter` refusals |
| Routers | The nginx router on every provider. Not checked on a Rack with `router_type=contour` or on a local Rack. With `router_type=envoy-gateway`, checked while the nginx router is still installed |
| Other snippet annotations | `auth-snippet`, `modsecurity-snippet` and `stream-snippet` are not checked |
| Before 3.26.3 | The deploy succeeds, and the router applies no change for any App until the snippet is fixed or removed |

The check does not catch every snippet nginx rejects: a duplicate directive in a Service that has other nginx annotations, a host name that does not resolve and a missing `include` file all pass. The most common duplicates are `proxy_read_timeout`, `proxy_send_timeout` and `proxy_connect_timeout`, which the Service's `timeout` attribute already sets. Set `timeout` instead of repeating them in a snippet.

Updating a Rack to 3.26.3 changes no running App. An App that already runs a snippet nginx cannot load is refused at its next deploy.

> **`subs_filter` does not work in snippets.** From Rack version 3.25.13 the router has no substitutions module, so `subs_filter` and `subs_filter_types` are unknown directives.
>
> - A Rack update from 3.25.12 or earlier to 3.25.13 or later fails while any App uses `subs_filter`: the rollout wait times out, the new router pods crash-loop, and the previous router keeps serving every App. Remove the snippet, deploy the App, and run the update again.
> - On Rack versions 3.25.13 through 3.26.0, a deploy with such a snippet succeeds, and the router then applies no Ingress change for any App on the Rack. An App deployed afterwards can answer 502 while `convox ps` shows it running. Removing the snippet restores routing.
> - From Rack version 3.26.1, a deploy with such a snippet is refused at promote on the default router image with `service <name>: ingress annotation <key> uses subs_filter, which this rack's router does not support`. Apps that already run the directive keep running and must remove it before their next deploy.
>
> Racks that pin `nginx_image` to an upstream ingress-nginx controller earlier than v1.13.0 are not affected.

### initContainer

An init container runs to completion before the main service container starts. Use init containers to perform setup tasks such as database migrations, waiting for upstream dependencies, or preparing configuration. If the init container exits with a non-zero status, the pod will restart and retry it.

The init container automatically receives:
- All service [environment variables](/configuration/environment)
- All service [resource](/reference/primitives/app/resource) connections (e.g. `DATABASE_URL`)
- An `INIT_CONTAINER=true` environment variable

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **image**     | string | service image | An external Docker image to run. If not set, uses the service image |
| **command**  | string | **CMD** of the image | The command to run. Optional: without it the init container runs the image's default command |
| **configMounts** | list |      | Mount configuration files into the init container. See [Config Mounts](/configuration/config-mounts) |
| **volumeOptions**  | list |         | List of volumes to attach (see [volumeOptions](#volumeoptions)) |

On a Rack with [build_registry_scope](/configuration/rack-parameters/aws/build_registry_scope) set to `app` (Rack version 3.26.3 or later), an `image` in another App's repository of the Rack registry is refused at promote:

```text
service web: initContainer: image <image> belongs to another app, which is not allowed while build_registry_scope=app
```

An init container mounts only the volumes listed in its own `volumeOptions`. To mount a [service account token](#volumeoptionsserviceaccounttoken) the Service declares, add a `serviceAccountToken` entry with the same `id` and a `mountPath`. `audience` and `expirationSeconds` come from the Service's entry.

#### Database Migrations

Run migrations before the application starts:

```yaml
services:
  web:
    build: .
    port: 3000
    resources:
      - database
    initContainer:
      command: "bin/migrate"
```

The init container connects to the database using the same resource credentials as the main service.

#### Waiting for Dependencies

Use a lightweight image to block startup until upstream services are ready:

```yaml
services:
  api:
    build: .
    port: 3000
    initContainer:
      image: busybox:1.36
      command: |
        sh -c '
        echo "Waiting for service-a...";
        until wget -qO /dev/null http://service-a:8080/healthz 2>/dev/null; do sleep 5; done;
        echo "service-a ready";
        echo "Waiting for service-b...";
        until wget -qO /dev/null http://service-b:9000/health 2>/dev/null; do sleep 5; done;
        echo "service-b ready";
        echo "All dependencies ready!"'
```

This ensures the main container only starts after its dependencies are healthy. Specifying a minimal `image` like `busybox` avoids building dependency-checking logic into your application image.

### imagePullSecrets

Runtime credentials for pulling a Service's container image from a private registry. Use this when the `image` field references a registry that requires authentication (e.g. NVIDIA NGC, GitHub Container Registry, a self-hosted Harbor instance).

For build-time registry authentication (pulling base images in a Dockerfile), use [`convox registries`](/configuration/private-registries) instead.

Each entry specifies a single registry. Multiple entries are supported for Services that pull from more than one private registry.

| Attribute      | Type   | Required | Description                                                                                     |
| -------------- | ------ | -------- | ----------------------------------------------------------------------------------------------- |
| **registry**   | string | yes      | Registry hostname (lowercase, no scheme, no path). Examples: `nvcr.io`, `ghcr.io`, `harbor.corp:5000` |
| **username**   | string | yes      | Registry username                                                                               |
| **passwordEnv** | string | one of `passwordEnv` or `password` | Name of an App environment variable that holds the registry password. Recommended |
| **password**   | string | one of `passwordEnv` or `password` | Literal registry password. Use `passwordEnv` instead when possible to avoid credentials in source control |

```yaml
services:
  nim:
    image: nvcr.io/nim/meta/llama-3.1-8b-instruct:latest
    imagePullSecrets:
      - registry: nvcr.io
        username: $oauthtoken
        passwordEnv: NGC_API_KEY
```

Set the referenced environment variable before promoting:

```bash
$ convox env set NGC_API_KEY=your-key -a myapp
```

Multiple registries:

```yaml
services:
  web:
    image: harbor.corp:5000/team/app:latest
    imagePullSecrets:
      - registry: harbor.corp:5000
        username: robot-account
        passwordEnv: HARBOR_PASSWORD
      - registry: ghcr.io
        username: deploy-bot
        passwordEnv: GHCR_TOKEN
```

Validation rules:
- `registry` must be a valid lowercase DNS hostname with an optional port. Do not include `http://`, `https://`, or a path.
- Exactly one of `password` or `passwordEnv` must be set, not both.
- Each registry may appear at most once per Service.
- When using `passwordEnv`, the referenced environment variable must be set (via `convox env set`) before promoting. If it is missing, the Release promote fails with an error identifying the missing variable.

### lifecycle

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **preStop**     | string |         | Command to run before the container is terminated |
| **postStart**  | string |         | Command to run immediately after the container starts |

Use lifecycle hooks to manage graceful shutdown and post-start initialization:

```yaml
services:
  web:
    build: .
    port: 3000
    lifecycle:
      preStop: "sleep 10"
      postStart: "/bin/sh -c 'echo started > /tmp/ready'"
```

The `preStop` hook runs before a container receives the SIGTERM signal during shutdown. A common pattern is to add a brief sleep to allow in-flight requests to complete and load balancers to deregister the pod:

```yaml
lifecycle:
  preStop: "sleep 10"
```

The `postStart` hook runs immediately after the container starts, in parallel with the main process. Use it for tasks like cache warming or service registration.

See [Health Checks](/configuration/health-checks) for configuring readiness, liveness, and startup probes that work alongside lifecycle hooks.



### health

| Attribute  | Type   | Default | Description                                                                                      |
| ---------- | ------ | ------- | ------------------------------------------------------------------------------------------------ |
| **grace**    | number | `interval` | The number of seconds to wait for a [Process](/reference/primitives/app/process) to start before starting health checks. Defaults to the value of `interval` |
| **grpcService** | string |      | The gRPC health service name placed in the `HealthCheckRequest`, for services using `grpcHealthEnabled`. Empty means overall server health. Affects the readiness probe only. Requires rack version 3.25.4 or later. See [gRPC Health Checks](/configuration/health-checks#grpc-health-checks) |
| **interval** | number | 5       | The number of seconds between health checks                                                      |
| **path**     | string | /       | The path to request for health checks. Has no effect on a gRPC service; use `grpcService`         |
| **port**     | number or map | Main service port | The port the readiness probe connects to. Accepts a scalar (`port: 8080`) or a map (`port: { port: 8080, scheme: https }`). Scheme inherits from the main service port when omitted. See [Separate Health Port](/configuration/health-checks#separate-health-port) |
| **timeout**  | number | `interval - 1` | The number of seconds to wait for a successful response. Defaults to `interval` minus one |
| **disable**  | bool | false       | Set to `true` to disable the readiness probe. A liveness probe configured with `liveness.path` is unaffected. On a gRPC service this disables both the readiness and the liveness probe, and requires rack version 3.25.4 or later |

> Specifying **health** as a string will set the **path** and leave the other values as defaults.



### liveness

| Attribute  | Type   | Default | Description                                                                                      |
| ---------- | ------ | ------- | ------------------------------------------------------------------------------------------------ |
| **grace**    | number | 10       | The number of seconds to wait for a [Process](/reference/primitives/app/process) to start before starting liveness checks |
| **grpcService** | string |      | The gRPC health service name placed in the liveness probe's `HealthCheckRequest`, for services using `grpcHealthEnabled`. Empty means overall server health. Ignored unless the gRPC probes are active. Requires rack version 3.25.5 or later. See [gRPC Health Checks](/configuration/health-checks#grpc-health-checks) |
| **interval** | number | 5       | The number of seconds between health checks                                                      |
| **path**     | string |        | The path to request for health checks                                                            |
| **port**     | number or map | Main service port | The port the liveness probe connects to. Same form as `health.port`. Unlike readiness, liveness does **not** auto-inherit the main service scheme. Set `scheme` explicitly when the probe needs HTTPS. See [Separate Health Port](/configuration/health-checks#separate-health-port) |
| **timeout**  | number | 5      | The number of seconds to wait for a successful response                                          |
| **successThreshold**  | number | 1      | The number of consecutive successful checks required to consider the probe successful             |
| **failureThreshold**  | number | 3      | The number of consecutive failed checks required before restarting the container                  |

On an HTTP Service you have to specify **path** to enable the liveness check, and the others are optional.

A gRPC Service using `grpcHealthEnabled` gets a liveness probe without **path**, unless `health.disable` is set. Only **port** and **grpcService** change that probe. The gRPC probes take their timings from `health.grace`, `health.interval` and `health.timeout`, and restart the container after 5 consecutive failures rather than the 3 above. The `liveness` timing fields still apply to a `startupProbe`. See [gRPC Health Checks](/configuration/health-checks#grpc-health-checks).

### scale

| Attribute | Type   | Default | Description                                                                                                   |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------------------------- |
| **count**   | number | 1       | The number of [Processes](/reference/primitives/app/process) to run for this Service. For autoscaling use a range, e.g. **1-5**        |
| **min**     | number |         | Minimum replica count. Used with `autoscale` or `keda` blocks. Set to `0` for scale-to-zero. |
| **max**     | number |         | Maximum replica count. Used with `autoscale` or `keda` blocks. |
| **cpu**     | number | 250     | The number of CPU units to reserve for [Processes](/reference/primitives/app/process) of this Service where 1000 units is a full CPU |
| **gpu**     | map    |         | The number/type of GPUs to reserve for [Processes](/reference/primitives/app/process) of this Service  |
| **memory**  | number | 512     | The number of MB of RAM to reserve for [Processes](/reference/primitives/app/process) of this Service                                |
| **targets** | map    |         | Target metrics to trigger autoscaling (native HPA, no KEDA required) |
| **autoscale** | map  |         | Preconfigured autoscale triggers: `cpu`, `memory`, `gpuUtilization`, `queueDepth` (each with a `threshold` value) and `http` (see [scale.autoscale.http](#scaleautoscalehttp) below), plus optional `cooldownPeriod` / `pollingInterval`. Requires `keda_enable=true`. See [Autoscaling](/configuration/scaling/autoscaling#event-driven-autoscaling-scaleautoscale). |
| **keda** | map    |         | KEDA event-driven autoscaling configuration. See [KEDA](/configuration/scaling/keda) |
| **vpa** | map    |         | Vertical Pod Autoscaler configuration. See [VPA](/configuration/scaling/vpa) |
| **limit** | map    |         | The maximum cpu or memory usage limit |

> Specifying **scale** as a number will set the **count** and leave the other values as defaults.

### scale.autoscale.http

Scales a Service on its HTTP requests. With `scale.min: 0` the Service stops when it gets no requests and starts again on the next one.

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **concurrency** | number |    | Target number of requests in progress per [Process](/reference/primitives/app/process). `1` to `2147483647` |
| **requestRate** | number |    | Target number of requests per second per [Process](/reference/primitives/app/process). `1` to `2147483647` |

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        http:
          concurrency: 10
```

Set at least one of the two keys. The trigger is available on AWS Racks from Rack version 3.26.3 and needs both [keda_enable](/configuration/rack-parameters/aws/keda_enable) and [keda_http_enable](/configuration/rack-parameters/aws/keda_http_enable) set to `true`. The Service must have a plain `http` `port`. See [HTTP scale to zero](/configuration/scaling/keda#http-scale-to-zero) for cold starts, what starts a stopped Service, the limits and the behavior on older Racks.

### scale.gpu

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **count**  | number |        | The number of GPUs to reserve for [Processes](/reference/primitives/app/process) of this Service    |
| **vendor** | string | nvidia | The GPU vendor to target for [Processes](/reference/primitives/app/process) of this Service |

> Specifying **gpu** as a number will set the **count** and leave the vendor as default.
> Specifying a **gpu** value and not specifying the cpu or memory to reserve will remove their defaults to purely reserve based on GPU.
> You should ensure that your Rack is running on GPU enabled instances (of the correct vendor) before specifying the **gpu** section in your convox.yml

### scale.targets

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **cpu**     | number |         | The percentage of CPU utilization to target for [Processes](/reference/primitives/app/process) of this Service    |
| **memory**  | number |         | The percentage of memory utilization to target for [Processes](/reference/primitives/app/process) of this Service |
| **external**  | map |         | The array of the external metrics based on which it will scale the Service |

### scale.limit

| Attribute  | Type   | Default       | Description                                                                                           |
| ---------- | ------ | ------------- | ----------------------------------------------------------------------------------------------------- |
| **cpu**    | number |               | The number of CPU units to limit for [Processes](/reference/primitives/app/process) of this Service where 1000 units is a full CPU |
| **memory** | number | <scale.memory> | The number of MB of RAM to limit for [Processes](/reference/primitives/app/process) of this Service     |

### scale.targets.[]external

| Attribute | Type   | Default | Description                                                                                |
| --------- | ------ | ------- | ------------------------------------------------------------------------------------------ |
| **name**     | string |         | The name of the metric |
| **matchLabels**  | map |         | Key-value labels for the metrics |
| **averageValue**  | number |         | The target value of the average of the metric across all relevant pods |
| **value**  | number |         | The target value of the metric |

```yaml
services:
  web:
    build: .
    port: 3000
    scale:
      count: 1-3
      targets:
        external:
          - name: "datadogmetric@default:web-requests"
            averageValue: 200
```



### securityContext

Container-level security settings. These settings control Linux security features for the container. Any field left unset is omitted from the rendered pod spec, leaving the Kubernetes default in effect.

| Attribute                    | Type    | Default | Description                                                                                                 |
| ---------------------------- | ------- | ------- | ----------------------------------------------------------------------------------------------------------- |
| **runAsNonRoot**             | boolean |         | Require the container to run as a non-root user                                                             |
| **runAsUser**                | number  |         | The UID to run the container as                                                                             |
| **runAsGroup**               | number  |         | The GID to run the container as                                                                             |
| **fsGroup**                  | number  |         | The GID that owns mounted volumes. Applies to the whole pod, not only the container. See [Volumes](/configuration/volumes#volume-ownership-for-non-root-images) |
| **readOnlyRootFilesystem**   | boolean |         | Mount the root filesystem as read-only                                                                      |
| **allowPrivilegeEscalation** | boolean |         | Whether a process can gain more privileges than its parent process. Set to **false** for security hardening |
| **capabilities**             | map     |         | Linux capabilities to add or drop (see below)                                                               |
| **seccompProfile**           | string  |         | The seccomp profile to apply. Allowed values: `RuntimeDefault`, `Unconfined`                                |

```yaml
services:
  web:
    build: .
    port: 3000
    securityContext:
      runAsNonRoot: true
      runAsUser: 1000
      runAsGroup: 1000
      readOnlyRootFilesystem: true
      allowPrivilegeEscalation: false
      capabilities:
        drop:
          - ALL
      seccompProfile: RuntimeDefault
```

Notes:

- These settings apply to the service's Deployment pods, its Timer CronJob pods, and one-off containers created by `convox run <service>`. Build containers retain Convox's existing build-time security context (unconfined seccomp, optionally privileged) regardless of manifest configuration.
- The legacy top-level `privileged: true` flag still renders as `privileged: true` in the pod's security context. When `privileged: true` is set, Kubernetes grants the container all Linux capabilities at runtime; `capabilities.drop` has no effect in that mode. Do not mix `privileged: true` with `securityContext` hardening unless you understand that precedence.
- `seccompProfile: Localhost` is not currently supported because Convox does not expose the required `localhostProfile` path field.
- Namespaces with restrictive Kubernetes [Pod Security Admission](https://kubernetes.io/docs/concepts/security/pod-security-admission/) labels may reject pods that use `privileged: true` or that omit `runAsNonRoot` / `seccompProfile`. Configure `securityContext` to match the namespace's enforced profile. These labels can be applied to every App namespace with the [pod_security_standard](/configuration/rack-parameters/aws/pod_security_standard) and [pod_security_mode](/configuration/rack-parameters/aws/pod_security_mode) rack parameters, on AWS Racks from Rack version 3.24.10 and on GCP, Azure and DigitalOcean Racks from 3.26.3; under `enforce`, `securityContext` must satisfy the selected standard.
- `seccompProfile: RuntimeDefault` requires the kubelet to provide a default seccomp profile. All managed providers Convox supports (EKS, GKE, AKS, DOKS) ship this profile; self-managed bare-metal clusters must provision it themselves.
- `readOnlyRootFilesystem: true` prevents the container from writing anywhere outside explicitly mounted volumes. Processes that cache to `$HOME` (AWS CLI credential cache, CUDA kernel cache at `~/.nv/ComputeCache`, many language runtimes) need a writable mount. Use `volumeOptions.emptyDir` with a `mountPath` targeting the cache directory.

### securityContext.capabilities

| Attribute | Type | Default | Description                                                                                       |
| --------- | ---- | ------- | ------------------------------------------------------------------------------------------------- |
| **drop**  | list |         | List of Linux capabilities to drop. Use `ALL` to drop all capabilities                            |
| **add**   | list |         | List of Linux capabilities to add back (typically after dropping `ALL`)                           |

Capability names are case-sensitive and must omit the `CAP_` prefix (use `NET_BIND_SERVICE`, not `CAP_NET_BIND_SERVICE`).

```yaml
services:
  web:
    build: .
    port: 3000
    securityContext:
      capabilities:
        drop:
          - ALL
        add:
          - NET_BIND_SERVICE
```

&nbsp;

### spreadAcrossZones

Set `spreadAcrossZones: true` to ask Kubernetes to keep this Service's pods evenly spread across availability zones:

```yaml
services:
  web:
    image: example/web
    spreadAcrossZones: true
    scale:
      count: 3
```

Convox uses the standard `topology.kubernetes.io/zone` node label and allows a maximum difference of one pod between eligible zones. It also asks the scheduler to keep the pods spread across nodes, with the same tolerance Kubernetes applies by default. The scheduler favors an even spread but still schedules a pod when it cannot meet that spread.

From Rack version 3.25.14, each rollout's pods are balanced across zones on their own, without counting the pods of the version being replaced, so a rolling deploy ends with the new pods spread evenly when every zone has room. A `stateful` Service keeps counting every pod of the Service.

The zone spread only has an effect when the Rack has eligible nodes in at least 2 zones and the Service runs at least 2 replicas. The setting does not create zones. Node selectors, node affinity and zonal storage can reduce the eligible zones. On Racks running [Karpenter](/configuration/scaling/karpenter), Karpenter may launch extra nodes to satisfy the spread and may keep them running instead of consolidating them away. On Racks using the Cluster Autoscaler, the setting spreads pods across nodes that already exist and does not pick which node group the autoscaler grows (see [Observing Cluster Autoscaler Scale-Ups](/configuration/scaling/autoscaling#observing-cluster-autoscaler-scale-ups)).

Agent services do not support `spreadAcrossZones` because they run one pod on each eligible node as a DaemonSet.

Turning the attribute on or off, including by rolling back to a Release that never set it, changes the pod template, so the Service's pods roll. They roll gradually like any deploy, so changing the spread is not an availability event.

&nbsp;

### spreadAcrossNodes

Set `spreadAcrossNodes` to require Kubernetes to run this Service's replicas on more than one node:

```yaml
services:
  web:
    image: example/web
    spreadAcrossNodes: balanced
    scale:
      count: 3
```

| | `balanced` | `one-per-node` |
|---|---|---|
| Placement | A replica never goes on a node while another eligible node holds none of the Service's replicas, and the spread never becomes uneven by more than one | Never two replicas on one node |
| After a scale-down (`convox scale`, HPA, KEDA) | The remaining replicas can end up sharing a node, and stay there until they are next rescheduled, such as on the next deploy | Still one per node |
| More replicas than eligible nodes | Replicas stack evenly once every eligible node holds one | The extra replicas stay Pending until an autoscaler adds a node |
| Only one eligible node | The second replica stays Pending until a second eligible node exists | Same |

Both modes are scheduling requirements, not preferences. Eligible nodes are the nodes the pod can run on: nodes that match the Service's `nodeSelectorLabels` and whose taints the pod tolerates. Cordoned nodes, system nodes on Karpenter Racks, build nodes, and dedicated node groups the Service is not pinned to do not count. During a rolling deploy a new replica can share a node with an outgoing one in both modes, so a rollout does not need extra nodes.

The value is case-sensitive, and any other value, including `true`, fails the Build in seconds:

```text
service web spreadAcrossNodes must be one of "balanced", "one-per-node"; got "true"
```

YAML `yes` and `on` also arrive as `"true"`. Leave the attribute out to turn it off. Agent Services cannot set it (`service web can not set spreadAcrossNodes when agent is enabled`). `spreadAcrossNodes` and [`spreadAcrossZones`](#spreadacrosszones) are independent and can both be set: `spreadAcrossZones` is a zone preference, `spreadAcrossNodes` a node requirement.

Requires Rack version 3.25.10 or later. An older Rack ignores the attribute without an error. Local and metal Racks run on your own cluster, which needs Kubernetes 1.33 or later for this attribute. Setting, changing or removing the attribute rolls the Service's pods gradually, like any change to the pod template. After a downgrade below 3.25.10 the requirement is dropped at the next deploy.

When the requirement cannot be met, replicas stay Pending and the deploy waits:

| Case | Result |
|---|---|
| No second eligible node can exist (a single-node local Rack, a node group with a maximum of 1, `nodeSelectorLabels` pinned to a one-node group) | The second replica stays Pending; `convox deploy` waits for the promote timeout and rolls back |
| `one-per-node` with more replicas than the eligible node groups can reach, including HPA or KEDA scaling past them | Same, and every later deploy times out while it lasts |
| A low `deployment.progressDeadline` | A deploy waiting for a new node to join can hit the deadline and roll back. Keep `progressDeadline` above the time a node takes to join |
| A `stateful` Service with the default `podManagementPolicy: OrderedReady` and a replica left Pending | The StatefulSet does not replace that replica on rollback or on a later deploy, even one that removes the attribute, until you stop the pod with `convox ps stop <pid>` |
| A `stateful` Service with zonal volumes | A replica's volume pins it to one zone, so it can need a new node in that zone; at the node group maximum it stays Pending |
| `one-per-node`, as many replicas as eligible nodes, and `convox ps stop` on one replica | The replacement stays Pending until the old pod finishes terminating; an autoscaler may briefly add a node |
| `balanced` on a GPU Service without `nodeSelectorLabels`, on a Rack that also has CPU nodes | The CPU nodes count as eligible nodes that always hold zero replicas, so the Service behaves like `one-per-node` on the GPU nodes. Pin GPU Services with `nodeSelectorLabels`; `nodeAffinityLabels` is a preference and does not narrow the eligible nodes |

Both modes can cost more nodes:

| Rack | `balanced` | `one-per-node` |
|---|---|---|
| AWS with Cluster Autoscaler | Adds a node when a replica is Pending for it. A Rack that is not highly available and runs one node goes to two on the first deploy with a `count` of 2 or more | Adds a node per replica as needed |
| AWS with [Karpenter](/configuration/scaling/karpenter) | About one node per replica, because Karpenter places at most one replica of the Service on each node it provisions. At [`karpenter_cpu_limit`](/configuration/rack-parameters/aws/karpenter_cpu_limit) or [`karpenter_memory_limit_gb`](/configuration/rack-parameters/aws/karpenter_memory_limit_gb), or a custom pool's own limits, replicas can stay Pending even though other nodes have room | One node per replica |
| GCP | Spreads across existing nodes. GKE documents that its autoscaler does not support this kind of spread requirement, so it may not add a node for it | GKE documents no such limit |
| Azure, DigitalOcean | Upstream Cluster Autoscaler behavior | Same. A DigitalOcean Rack that is not highly available has at most 3 nodes, so at most 3 replicas run |
| Local, metal | Only the nodes that exist | Same |

`balanced` never puts a second replica on a node while any eligible node holds none, even when that node is full, so a full node can make the autoscaler add a node.

For a replica Pending because of this attribute, [`convox deploy-debug`](/reference/cli/deploy-debug) prints a generic hint about `scale.cpu` and `scale.memory`; the scheduler event it prints next to the hint gives the actual reason.

&nbsp;

### termination

| Attribute  | Type    | Default | Description                                                                                      |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------------------ |
| **grace**    | number  | 30      | The number of seconds to wait for [Processes](/reference/primitives/app/process) to gracefully exit before killing them |

`termination.grace` applies whenever a Process of the Service stops: on a deploy, on a scale-down and at [budget](/reference/primitives/app/budget) auto-shutdown.

> Starting with rack version 3.25.1, `termination.grace` also applies to [Timer](/reference/primitives/app/timer) pods and `convox run` processes, matching the behavior of service deployments. A single run can override it with the `--termination-grace` flag; see [run](/reference/cli/run).



### tls

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **redirect** | boolean | true    | Whether or not HTTP requests should be redirected to HTTPS using a 308 response code |



### []volumeOptions

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **emptyDir** | map |     | Configuration for [emptyDir](https://kubernetes.io/docs/concepts/storage/volumes/#emptydir) volume |
| **awsEfs** | map |     | Configuration for AWS Efs volume. To use this you have to enable efs csi driver in the rack |
| **azureFiles** | map |  | Configuration for an Azure Files NFS share. Azure only, requires [azure_files_enable](/configuration/rack-parameters/azure/azure_files_enable) |
| **gcpFilestore** | map |  | Configuration for a Google Cloud Filestore volume. GCP only, requires [filestore_enable](/configuration/rack-parameters/gcp/filestore_enable) and Rack version 3.26.1 or later |
| **persistentVolumeClaim** | map | | Per-replica persistent storage for a stateful service |
| **serviceAccountToken** | map | | A Kubernetes service account token with an audience you choose, for signing in to an outside service. Requires Rack version 3.26.3 or later |



### []volumeOptions.emptyDir

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **id** | string |     | Required. Id of the volume. |
| **mountPath** | string |     | Required. Path in the service file system to mount the volume |
| **medium** | string |     | Optional. Specifies the emptyDir medium. Allowed values: `"Memory"` or `""` |
| **sizeLimit** | string |     | Optional. Kubernetes [resource quantity](https://kubernetes.io/docs/reference/kubernetes-api/common-definitions/quantity/) (e.g. `"2Gi"`). Kubernetes evicts the pod if usage of this emptyDir volume exceeds the limit. |

```yaml
environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - emptyDir:
          id: "test-vol"
          mountPath: "/my/test/vol"
          sizeLimit: "2Gi"
```



### []volumeOptions.awsEfs

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **id** | string |     | Required. Id of the volume. |
| **mountPath** | string |     | Required. Path in the service file system to mount the volume |
| **accessMode** | string |     | Required. Specifies the access mode for the volume. Allowed values are: `ReadWriteOnce`, `ReadOnlyMany`, `ReadWriteMany` |
| **storageClass** | string |  | Storage class for the EFS volume |
| **volumeHandle** | string |  | Use an existing EFS access point instead of provisioning a new one. See [Volumes](/configuration/volumes) |

```yaml
environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - awsEfs:
          id: "efs-1"
          accessMode: ReadWriteMany
          mountPath: "/my/data/"
```

### []volumeOptions.azureFiles

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **id** | string |     | Required. Id of the volume. Lowercase letters, digits and `-`, starting with a letter |
| **mountPath** | string |     | Required. Path in the service file system to mount the volume |
| **accessMode** | string |     | Required. `ReadWriteOnce`, `ReadOnlyMany` or `ReadWriteMany` |
| **shareSize** | string | `100Gi` | Optional. Size of the NFS share as a Kubernetes resource quantity, `100Gi` or more |

See [Azure Files Volumes](/configuration/volumes#azure-files-volumes) for an example and what changing a volume does.

### []volumeOptions.gcpFilestore

| Attribute  | Type    | Default | Description                                                                          |
| ---------- | ------- | ------- | ------------------------------------------------------------------------------------ |
| **id** | string |     | Required. Id of the volume. Lowercase letters, digits and `-`, starting with a letter. The Service name and the `id` together must be 52 characters or fewer |
| **mountPath** | string |     | Required. An absolute path with no `.` or `..` segments |
| **accessMode** | string |     | Required. `ReadWriteOnce`, `ReadOnlyMany` or `ReadWriteMany`. `ReadOnlyMany` mounts the volume read-only |
| **capacity** | string | `1Ti` | Optional. Size of the Filestore instance as a Kubernetes resource quantity, `1Ti` or more |

See [Google Cloud Filestore Volumes](/configuration/volumes#google-cloud-filestore-volumes) for an example, cost and lifecycle.

### []volumeOptions.persistentVolumeClaim

| Attribute | Type | Default | Description |
| --------- | ---- | ------- | ----------- |
| **id** | string | | Required. ID used for the claim and volume mount |
| **mountPath** | string | | Required. Path in the service file system to mount the volume |
| **size** | string | | Required. Kubernetes resource quantity, such as `200Gi` |
| **storageClass** | string | cluster default | Container Storage Interface storage class supplied by the rack |
| **accessMode** | string | `ReadWriteOnce` | `ReadWriteOnce`, `ReadOnlyMany` or `ReadWriteMany` |

This option requires `stateful: true`. An `initContainer` may mount a claim the service already declares by giving the same `id` and the path the init container should see. See [per-replica persistent volumes](/configuration/volumes#per-replica-persistent-volumes) for an example and limits.

### []volumeOptions.serviceAccountToken

> Requires Rack version 3.26.3 or later. An older Rack ignores the key without an error and mounts nothing.

Mounts a Kubernetes service account token with an audience you choose. Use it to sign in to an outside service that trusts the cluster's OIDC issuer, without a stored password or key. The token is the file `<mountPath>/token`, and the mount is read-only.

| Attribute | Type | Default | Description |
| --------- | ---- | ------- | ----------- |
| **id** | string | | Required. Lowercase letters, digits and `-`, starting with a letter and not ending with `-`, 59 characters or fewer. Unique among the Service's `serviceAccountToken` entries |
| **audience** | string | | Required. The `aud` claim of the token. No whitespace |
| **mountPath** | string | | Required. An absolute path with no `.` or `..` segments. A directory, not a file, and a different one for each token |
| **expirationSeconds** | number | `3600` | Optional. Lifetime of the token in seconds, `600` or more. The cluster can cap the lifetime below the value set |

```yaml
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - serviceAccountToken:
          id: snowflake
          audience: snowflakecomputing.com
          mountPath: /var/run/secrets/snowflake
```

| `mountPath` | Accepted |
| ----------- | -------- |
| `/var/run/secrets/snowflake`, `/run/secrets/snowflake`, `/snowflake` | Yes |
| `/run` or `/run/secrets` | No |
| `/var/run/secrets/kubernetes.io` or a path inside it, also when written as `/run/secrets/kubernetes.io` | No. The default token is mounted there |
| The directory of another `serviceAccountToken` in the same container | No. Both files are named `token` |
| A directory that a [`configMounts`](/configuration/config-mounts) file is placed in or below, such as `/etc/snowflake` with a config file at `/etc/snowflake/config.toml` | No. Use a directory of its own, such as `/etc/snowflake/token` |

An invalid entry fails the Build with a message that names the field, such as `serviceAccountToken.expirationSeconds must be 600 or more`. `convox build --external` runs the Build checks in the CLI, which needs CLI version 3.26.3. With an older CLI, an invalid field fails the promote.

| Process | Token mounted | `sub` claim |
| ------- | ------------- | ----------- |
| Service, [Agent](/configuration/agents), stateful Service | Yes | `system:serviceaccount:<rack>-<app>:<service>` |
| [Timer](/reference/primitives/app/timer) | Yes, every token of the Service it runs as | `system:serviceaccount:<rack>-<app>:timer-<timer>` |
| [`initContainer`](#initcontainer) | Only with its own entry for the same `id` | The Service's |
| [`convox run --use-service-volume`](/reference/cli/run#service-volume-support) | Yes, except on a stateful Service, where the flag is refused | The Service's |
| `convox run` without the flag | No | |

The Rack name in `sub` is lowercase, and on a Convox Cloud Machine the namespace part has another form, so read `sub` from a mounted token instead of building it by hand. See [Service Account Token Volumes](/configuration/volumes#service-account-token-volumes) for a full example, how the token is refreshed and which Racks publish an issuer.



## Command Line Interface

### Listing Services
```bash
    $ convox services -a myapp
    SERVICE  DOMAIN                                PORTS     SCALE
    web      web.convox.0a1b2c3d4e5f.convox.cloud  443:5000  1
```
### Scaling a Service
```bash
    $ convox scale web --count 3 --cpu 250 --memory 1024 -a myapp
    Scaling web... OK
```
### Restarting a Service
```bash
    $ convox services restart web -a myapp
    Restarting web... OK
```
> Restarting a Service will begin a rolling restart with graceful termination of each [Process](/reference/primitives/app/process) of the Service.

## See Also

- [Agents](/configuration/agents) for running a single process on every node (DaemonSet-style workloads)
- [Health Checks](/configuration/health-checks) for configuring readiness and liveness probes
- [Scaling](/configuration/scaling) for autoscaling, VPA, and workload placement
