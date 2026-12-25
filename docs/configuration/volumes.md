---
title: "Volumes"
description: "Convox volume types: per-replica disks, Azure Files, Google Cloud Filestore and AWS EFS shared NFS volumes, emptyDir, and service account token volumes."
slug: volumes
url: /configuration/volumes
---

# Volumes

Convox supports multiple types of volumes to manage both persistent and temporary data for your applications. These volumes provide flexibility for different use cases, from high-speed temporary data storage to persistent, scalable file storage across multiple services.

## Per-replica persistent volumes

> Requires rack version 3.25.4 or later.

Use a stateful service when each replica needs its own persistent disk. Convox creates a Kubernetes StatefulSet and one PersistentVolumeClaim for each replica. Kubernetes reattaches the same claim when it replaces or reschedules that replica.

```yaml
services:
  database:
    image: qdrant/qdrant:v1.18.2
    stateful: true
    podManagementPolicy: Parallel
    scale:
      count: 3
    volumeOptions:
      - persistentVolumeClaim:
          id: data
          mountPath: /qdrant/storage
          size: 200Gi
          storageClass: gp3
```

The rack must provide the named Container Storage Interface storage class. For example, use an Amazon EBS, Azure Disk or Google Persistent Disk storage class. The access mode defaults to `ReadWriteOnce`.

An AWS rack at default parameters offers the EBS classes `gp2` and `gp3`. The EFS classes, `efs-sc` and its variants, exist only once the rack sets [efs_csi_driver_enable=true](/configuration/rack-parameters/aws/efs_csi_driver_enable), so naming one on a rack without the driver produces a claim that never binds and replicas that stay Pending. A `storageClass` that is not a valid DNS subdomain is rejected when the app is built.

`podManagementPolicy` defaults to `OrderedReady`. Set it to `Parallel` when every replica must start independently, as Qdrant requires. It governs startup and scaling only: a rolling update always replaces one replica at a time, so `Parallel` does not make a redeploy faster.

Stateful services must use a fixed replica count. They do not support agents, autoscaling, VPA, budget auto-shutdown or `convox run --use-service-volume`.

### Redeploying a stateful service

Replicas are replaced one at a time in reverse ordinal order, and each one detaches its volume and reattaches it to the replacement pod before the next replica starts, so redeploy time scales with the replica count. A three-replica service can take several minutes beyond its build.

If the CLI stops waiting before the rollout finishes, the rack carries on. The app reports `updating`, and `convox ps` shows a mix of old and new ordinals until it converges. A client-side timeout is not a failed deploy.

Changing `stateful` on an existing service does not provide an in-place migration. Create a new service and move the data. Kubernetes also treats `podManagementPolicy` and claim template fields such as `size` and `storageClass` as immutable, so changing one of those on a running stateful service is rejected. Use a new service name instead, which gives the replicas new claims.

### Addressing an individual replica

Each replica gets a stable name and its own DNS record through a headless Service that Convox creates alongside the StatefulSet:

```
<service>-<ordinal>.<service>-headless
```

The example above is reachable inside the app as `database-0.database-headless`, `database-1.database-headless` and `database-2.database-headless`. Use these names to point clustered services such as Qdrant at their peers. The regular `<service>` name still load balances across every ready replica.

Each replica's record resolves as soon as its pod has an IP, before that replica passes its readiness check. This is what lets a clustered image form its cluster during startup rather than deadlocking on a readiness check that cannot pass until the cluster exists.

Because Convox generates the headless Service as `<service>-headless`, no other service in the app may carry that name. A build fails with `generated headless service name <name>-headless conflicts with another service` if one does.

### Volume ownership for non-root images

A newly provisioned block volume is owned by root, so a service whose image runs as a non-root user cannot write to its mount. Set `securityContext.fsGroup` to the group that owns the data directory and Kubernetes hands the volume to that group:

```yaml
services:
  search:
    image: elasticsearch:8.15.0
    stateful: true
    securityContext:
      fsGroup: 1000
    volumeOptions:
      - persistentVolumeClaim:
          id: data
          mountPath: /usr/share/elasticsearch/data
          size: 50Gi
          storageClass: gp3
```

An init container can also mount the same claim to prepare the directory before the service starts. Reference the claim by `id` and give it the path the init container should see:

```yaml
    initContainer:
      image: busybox
      command: chown -R 1000:1000 /data
      volumeOptions:
        - persistentVolumeClaim:
            id: data
            mountPath: /data
```

### Volume lifecycle

Each claim is named `pvc-<claim id>-<service>-<ordinal>`, so the example above produces `pvc-data-database-0` through `pvc-data-database-2`.

Claims outlive the replicas that use them. Scaling a stateful service down keeps the claims for the removed replicas, so scaling back up reattaches the same data, including across a rack version update. Removing the service from `convox.yml` also leaves its claims in place. In both cases the underlying cloud disks keep billing until you delete them, and `convox apps delete` removes the whole namespace along with every claim and disk it holds.

Downgrading a rack below 3.25.4 leaves the StatefulSet and every claim untouched, and the service keeps running, but `convox services` stops listing it, because an older rack only lists services backed by a Deployment. The listing returns when the rack is updated forward again, with nothing to restore by hand.

## Azure Files Volumes

> Azure only. Requires the [azure_files_enable](/configuration/rack-parameters/azure/azure_files_enable) rack parameter.

Azure Files provides scalable, persistent NFS storage that every Process of a Service can share. Azure Files volumes use a Premium FileStorage account with the NFS protocol for high-performance shared storage. Each `azureFiles` volume is a separate share for its Service: two Services that declare the same `id` get two separate shares.

### Supported Access Modes

- **ReadWriteOnce (RWO)**: Read-write access from a single node.
- **ReadOnlyMany (ROM)**: Many nodes can mount the volume. Every container of the Service still mounts it read-write: `ReadOnlyMany` does not stop a Process from writing to the share.
- **ReadWriteMany (RWM)**: Read-write access from many nodes. Useful for files that every Process of the Service reads and writes.

### Enabling Azure Files Volumes

To use Azure Files volumes, you must enable Azure Files on your rack. Run the following command to enable it:

```bash
convox rack params set azure_files_enable=true -r rackName
```

### Configuring Azure Files Volumes in convox.yml

After enabling the feature, define your Azure Files volumes in the `convox.yml` file:

```yaml
environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - azureFiles:
          id: "shared-data"
          accessMode: ReadWriteMany
          mountPath: "/mnt/data/"
      - azureFiles:
          id: "models"
          accessMode: ReadOnlyMany
          mountPath: "/mnt/models/"
          shareSize: "200Gi"
```

- **azureFiles.id**: A unique identifier for the volume.
- **azureFiles.accessMode**: Specifies ReadWriteMany, ReadOnlyMany, or ReadWriteOnce.
- **azureFiles.mountPath**: Defines the mount point for the volume inside the service.
- **azureFiles.shareSize**: (Optional) The size of the NFS share. Defaults to 100Gi. Azure Premium Files has a minimum share size of 100GiB.

> Never change `accessMode` on an existing volume. The deploy deletes and recreates the claim, which deletes the share and its data once the running Processes release it. To change the mode, add a volume with a new `id`, copy the data, then remove the old volume.

### Best Practices and Use Cases for Azure Files Volumes

Azure Files volumes are ideal for:

- **Shared Storage**: Ensures data is accessible to multiple service replicas.
- **Persistent Storage Across Restarts**: Maintains data persistence even after service restarts or scaling events.
- **ML Model Storage**: Store large model weights on a shared NFS volume accessible by all replicas without downloading on each startup.
- **Content Management Systems**: Allows multiple editors to access and modify shared content.

## Google Cloud Filestore Volumes

> GCP only. Requires Rack version 3.26.1 or later and the [filestore_enable](/configuration/rack-parameters/gcp/filestore_enable) rack parameter.

Google Cloud Filestore provides managed NFS storage that every Process of a Service can share. Each `gcpFilestore` volume provisions its own basic HDD Filestore instance for its Service through the GKE Filestore CSI driver, connected to the Rack's VPC. Two Services that declare the same `id` get two separate instances.

On a Rack older than 3.26.1, the `gcpFilestore` key is ignored without an error and no volume is created.

### Supported Access Modes

- **ReadWriteOnce (RWO)**: Read-write access from a single node.
- **ReadOnlyMany (ROM)**: Read access from many nodes. Every container of the Service mounts the volume read-only. See [Populating a Read-Only Volume](#populating-a-read-only-volume).
- **ReadWriteMany (RWM)**: Read-write access from many nodes. Useful for files that every Process of the Service reads and writes.

### Enabling Filestore Volumes

```bash
$ convox rack params set filestore_enable=true -r rackName
Updating parameters... OK
```

### Configuring Filestore Volumes in convox.yml

```yaml
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - gcpFilestore:
          id: "shared-data"
          accessMode: ReadWriteMany
          mountPath: "/mnt/data/"
          capacity: "2Ti"
```

| Option | Required | Description |
|--------|----------|-------------|
| `id` | yes | Lowercase letters, digits and `-`, starting with a letter. Unique among the Service's `gcpFilestore` volumes. The Service name and the `id` together must be 52 characters or fewer |
| `accessMode` | yes | `ReadWriteMany`, `ReadOnlyMany` or `ReadWriteOnce`. `ReadOnlyMany` mounts the volume read-only |
| `mountPath` | yes | An absolute path with no `.` or `..` segments |
| `capacity` | no | The size of the Filestore instance as a Kubernetes quantity, such as `2Ti`. Defaults to `1Ti`, the minimum for the basic HDD tier |

An invalid `gcpFilestore` entry fails the build. A deploy with a `gcpFilestore` volume to a Rack without `filestore_enable=true` fails with `gcpFilestore volumes require the filestore_enable rack parameter`.

To mount the volumes in a one-off Process, run [`convox run <service> --use-service-volume`](/reference/cli/run#service-volume-support). A plain `convox run` does not mount them.

### Populating a Read-Only Volume

A new `ReadOnlyMany` volume is an empty instance, and every container of the Service mounts it read-only. To fill it, add an [`initContainer`](/reference/primitives/app/service#initcontainer) entry for the same `id` with a writable `accessMode`. The init container mounts the volume read-write and runs before each Process starts:

```yaml
services:
  inference:
    build: .
    port: 8000
    initContainer:
      command: bin/sync-models /models
      volumeOptions:
        - gcpFilestore:
            id: "models"
            accessMode: ReadWriteMany
            mountPath: "/models"
    volumeOptions:
      - gcpFilestore:
          id: "models"
          accessMode: ReadOnlyMany
          mountPath: "/mnt/models"
```

An `initContainer` entry must name an `id` the Service declares under `volumeOptions`. The init container runs the Service's image unless `initContainer.image` is set.

### Changing a Volume

- `capacity` can be raised, not lowered.
- Changing `id` creates a new instance and deletes the old one with its data.
- Never change `accessMode` on an existing volume. The deploy deletes and recreates the claim, which deletes the instance and its data once the running Processes release it. To change the mode, add a volume with a new `id`, copy the data, then remove the old volume.

### Cost and Lifecycle

Every `gcpFilestore` volume is a separately billed basic HDD Filestore instance of at least 1TiB. See [Filestore pricing](https://cloud.google.com/filestore/pricing).

The first deploy that adds a volume waits several minutes while the instance is created. A Service with a short [`deployment.progressDeadline`](/reference/primitives/app/service#deployment) can fail that deploy.

A volume is deleted along with its data when its entry is removed from `convox.yml` and the App is deployed, and when the Service or App that owns it is removed.

Remove all `gcpFilestore` volumes before setting `filestore_enable=false`. Setting it to `false` removes the `filestore-rwx` StorageClass, and any deploy that still has a `gcpFilestore` volume fails. The CSI driver and the Filestore API stay enabled, so volumes that are already mounted keep working, and removing a volume still deletes its instance.

`convox rack uninstall` does not delete Filestore instances: the CSI driver creates them, not the Rack, and GKE keeps them when the cluster is deleted. Before uninstalling, delete the Apps or their `gcpFilestore` volumes, and wait until the instances no longer appear in `gcloud filestore instances list`. Otherwise the instances keep billing, and their network peering can stop the uninstall when it deletes the Rack's network.

Downgrading a Rack below 3.26.1 removes `filestore_enable` and the StorageClass; the driver and existing volumes stay. The next deploy of an App with `gcpFilestore` volumes on the older Rack deletes those volumes and their data, because the older Rack does not recognize the key.

### Limitations

NFS file locks work, but a lock released by one node can take up to about 30 seconds to pass to a process waiting on another node. The Rack's VPC has no firewall rule that lets Filestore notify nodes when a lock is free, so waiting clients poll for it instead. For the same reason, NFS clients are not notified after a Filestore server restart or maintenance event, and they do not reclaim their locks.

## AWS EFS Volumes

> AWS only. Requires the [efs_csi_driver_enable](/configuration/rack-parameters/aws/efs_csi_driver_enable) rack parameter. On a Rack installed with `private=false`, requires Rack version `3.25.6` or later.

AWS EFS (Elastic File System) provides a scalable, persistent storage solution that allows multiple Convox services to access the same file system simultaneously. EFS volumes are useful for applications that require shared access to files and need persistent data storage across services and restarts.

### Supported Access Modes

- **ReadWriteOnce (RWO)**: Read-write access from a single node.
- **ReadOnlyMany (ROM)**: Many nodes can mount the volume. Every container of the Service still mounts it read-write: `ReadOnlyMany` does not stop a Process from writing to the volume.
- **ReadWriteMany (RWM)**: Read-write access from many nodes. Useful for files that every Process of the Service reads and writes.

### Enabling AWS EFS Volumes

To use AWS EFS volumes, you must enable the EFS CSI driver on your rack. Run the following command to enable it:

```bash
convox rack params set efs_csi_driver_enable=true -r rackName
```

On a Rack installed with `private=false`, EFS requires Rack version `3.25.6` or later. Earlier versions place the mount targets in the Rack's private subnets, so a Rack that has none cannot mount EFS volumes, and `private` cannot be changed after install. A Rack that supplied its own private subnet ids keeps its mount targets there either way. Downgrading a Rack with no private subnets below `3.25.6` removes the mount targets, which leaves the filesystem and its data intact but unmountable until the Rack is updated forward.

Disabling `efs_csi_driver_enable` deletes the EFS filesystem and everything stored on it. From CLI version 3.26.3, `convox rack params set` refuses the change while a Service still has an EFS volume and names those Services. See [Disabling the Driver](/configuration/rack-parameters/aws/efs_csi_driver_enable#disabling-the-driver).

### Configuring AWS EFS Volumes in convox.yml

After enabling the driver, define your EFS volumes in the `convox.yml` file:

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
      - awsEfs:
          id: "efs-2"
          accessMode: ReadOnlyMany
          mountPath: "/my/shared/data/"
```

- **awsEfs.id**: A name for the volume.
- **awsEfs.accessMode**: Specifies ReadWriteMany, ReadOnlyMany, or ReadWriteOnce.
- **awsEfs.mountPath**: Defines the mount point for the volume inside the service.
- **awsEfs.volumeHandle**: (Optional) Specifies an existing EFS access point handle (format: `fs-id::fsap-id`). Use this to mount a pre-existing EFS access point instead of dynamically provisioning one.

> Never change `accessMode` on an existing volume. The deploy deletes and recreates the volume's claim. To change the mode, add a volume with a new `id`, copy the data, then remove the old volume.

### AWS EFS Storage Classes

You can specify a custom storage class for your EFS volumes. This provides greater flexibility for defining AWS storage behaviors and allows custom storage policies for specific workloads.

```yaml
environment:
  - PORT=3000
services:
  web:
    build: .
    port: 3000
    volumeOptions:
      - awsEfs:
          id: "data"
          accessMode: ReadWriteMany
          mountPath: "/opt/data/"
          storageClass: "efs-sc-777"
```

- **awsEfs.storageClass**: (Optional) Specifies the AWS EFS storage class to use for the volume. This allows you to apply custom storage policies and integrate with your organization's storage management requirements.

A volume without `volumeHandle` is provisioned from one of three EFS storage classes: `efs-sc` (the default), `efs-sc-775` and `efs-sc-777`. Any other name produces a claim that never binds. That includes `efs-sc-base`, which the Rack also creates but reserves for its own use.

### Best Practices and Use Cases for AWS EFS Volumes

AWS EFS volumes are ideal for:

- **Shared Storage**: Ensures data is accessible to multiple services.
- **Persistent Storage Across Restarts**: Maintains data persistence even after service restarts.
- **Content Management Systems**: Allows multiple editors to access and modify shared content.
- **Data Processing**: Enables distributed data processing across multiple services.
- **Custom Storage Policies**: With storage class support, you can implement organization-specific storage policies.

## emptyDir Volumes

**emptyDir** volumes provide a temporary storage solution within your Convox services. These volumes are initially empty when a service starts and are removed when the service is terminated or rescheduled. **emptyDir** volumes are suited for storing non-persistent, ephemeral data.

### Configuring emptyDir Volumes in convox.yml

You can configure **emptyDir** volumes directly in the `convox.yml` file. Here's an example:

```yaml
environment:
  - PORT=3000
services:
  app:
    build: .
    port: 3000
    volumeOptions:
      - emptyDir:
          id: "my-vol1"
          mountPath: "/data"
      - emptyDir:
          id: "my-vol2"
          mountPath: "/data2"
          medium: Memory
```

In this configuration:

- **emptyDir.id**: The identifier for the volume.
- **mountPath**: Specifies where the volume is mounted in the service.
- **medium**: (Optional) Allows setting the volume medium to either the local disk (default) or `Memory` for RAM-based storage.
- **sizeLimit**: (Optional) A Kubernetes resource quantity such as `2Gi`. Kubernetes evicts the pod when the volume's usage exceeds it.

### Use Cases for emptyDir Volumes

**emptyDir** volumes are ideal for:

- **Temporary Data Storage**: Useful for non-persistent data that is required only for the lifespan of the service.
- **High-Speed Access**: When using `Memory` as the medium, it can be used for high-speed access to temporary data.

## Service Account Token Volumes

> Requires Rack version 3.26.3 or later. On an older Rack, the `serviceAccountToken` key is ignored without an error and nothing is mounted.

A `serviceAccountToken` volume mounts a Kubernetes service account token with an audience you choose. A Service uses the token to sign in to an outside service that trusts the cluster's OIDC issuer, such as Snowflake, Vault or another OIDC relying party, without a stored password or key. It works on every provider and needs no Rack parameter.

For AWS APIs, use [`accessControl.awsPodIdentity`](/reference/primitives/app/service#accesscontrol) or an IAM role [annotation](/reference/primitives/app/service#annotations) instead.

### Configuring a Token Volume in convox.yml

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

| Option | Required | Description |
|--------|----------|-------------|
| `id` | yes | Lowercase letters, digits and `-`, starting with a letter and not ending with `-`, 59 characters or fewer. Unique among the Service's `serviceAccountToken` volumes |
| `audience` | yes | The `aud` claim of the token. No whitespace. `${VAR}` interpolation works as elsewhere in `convox.yml` |
| `mountPath` | yes | An absolute path with no `.` or `..` segments. A directory, not a file, and a different one for each token |
| `expirationSeconds` | no | Lifetime of the token in seconds, `600` or more. Defaults to `3600`. The cluster can cap the lifetime below the value set |

The token is the file `<mountPath>/token`, and the mount is read-only. The default token that Kubernetes mounts for the cluster API stays where it is. An invalid entry fails the Build. See [`serviceAccountToken`](/reference/primitives/app/service#volumeoptionsserviceaccounttoken) for the `mountPath` values that are refused.

### Which Processes Get the Token

| Process | Token mounted | `sub` claim |
|---------|---------------|-------------|
| Service, Agent, stateful Service | Yes | `system:serviceaccount:<rack>-<app>:<service>` |
| [Timer](/reference/primitives/app/timer) | Yes, every token of the Service it runs as | `system:serviceaccount:<rack>-<app>:timer-<timer>` |
| [`initContainer`](/reference/primitives/app/service#initcontainer) | Only with its own entry: the same `id` and a `mountPath` | The Service's |
| [`convox run <service> --use-service-volume`](/reference/cli/run#service-volume-support) | Yes, except on a stateful Service, where the flag is refused | The Service's |
| `convox run` without the flag | No | |

A Timer has a different `sub` from its Service, so it needs its own user or role in the outside service.

### Token Refresh

Kubernetes rewrites the file when the token reaches about 80% of its lifetime, or when it is 24 hours old, whichever comes first. Read the file each time the App signs in, not once at start.

### Issuer

The outside service validates the token against the cluster's OIDC issuer, so it has to reach the issuer URL. EKS, AKS and GKE publish the issuer at a public URL, also when the cluster API is private. On a Rack whose cluster has no public issuer the volume still mounts, and an outside service cannot validate the token.

### Example: Signing In to Snowflake

1. Deploy the App with the volume shown above.

2. Read the `iss` and `sub` claims from a mounted token instead of building them by hand. The Rack name in the namespace is lowercase, and on a Convox Cloud Machine the namespace has another form.

   ```bash
   $ convox exec <pid> "cat /var/run/secrets/snowflake/token" -a myapp
   ```

   The output is three parts separated by dots. The middle part is base64url-encoded JSON that holds `iss`, `sub` and `aud`.

3. Create a Snowflake user for that issuer and subject:

   ```sql
   CREATE USER my_app
     WORKLOAD_IDENTITY = (
       TYPE = OIDC
       ISSUER = '<iss>'
       SUBJECT = '<sub>'
     )
     TYPE = SERVICE;
   ```

4. Connect with the token file. With the Snowflake Connector for Python, version 3.17.0 or later:

   ```python
   conn = snowflake.connector.connect(
       account='<snowflake_account>',
       authenticator='WORKLOAD_IDENTITY',
       workload_identity_provider='OIDC',
       token_file_path='/var/run/secrets/snowflake/token',
   )
   ```

   These setting names are the Python connector's. For other drivers, see Snowflake's [workload identity federation](https://docs.snowflake.com/en/user-guide/workload-identity-federation) page.

`snowflakecomputing.com` is the audience Snowflake accepts by default, for every Snowflake account. For a token that only your account accepts, set your own value in `audience` and add `OIDC_AUDIENCE_LIST = ('<audience>')` to the `WORKLOAD_IDENTITY` block of the user.

### Updating and Downgrading

| Case | Behavior |
|------|----------|
| An App built with the key on a Rack older than 3.26.3, and the Rack then updated | The volume appears at the App's next promote, which includes `convox apps params set` |
| Downgrade below 3.26.3 | Running Processes keep the token until the App's next promote, which removes the volume |

## See Also

- [convox.yml](/configuration/convox-yml) for the full configuration reference
- [Service](/reference/primitives/app/service#volumeoptions) for the attributes of each `volumeOptions` entry
- [Scaling](/configuration/scaling) for how volumes interact with scaling
