---
title: "efs_csi_driver_enable"
description: "The efs_csi_driver_enable AWS rack parameter enables the EFS CSI driver so services can use AWS EFS for scalable, shared file storage, defaulting to false."
slug: efs_csi_driver_enable
url: /configuration/rack-parameters/aws/efs_csi_driver_enable
---

# efs_csi_driver_enable

## Description
The `efs_csi_driver_enable` parameter enables the EFS CSI driver to use the AWS EFS volume feature. This allows your services to utilize AWS Elastic File System (EFS) for scalable, shared file storage.

## Default Value
The default value for `efs_csi_driver_enable` is `false`.

## Use Cases
- **Shared Service Volumes**: Enable multiple EC2 instances to access the same file system simultaneously, supporting access modes like ReadWriteOnce (RWO), ReadOnlyMany (ROM), and ReadWriteMany (RWM).
- **Enhanced Data Storage**: Use AWS EFS for applications requiring shared access to files across distributed instances.

## Setting Parameters
To enable the EFS CSI driver, use the following command:
```bash
$ convox rack params set efs_csi_driver_enable=true -r rackName
Updating parameters... OK
```
This command enables the AWS EFS volume feature for your rack.

### Disabling the Driver
Setting `efs_csi_driver_enable=false` destroys the EFS filesystem and everything stored on it. The data is not recoverable. Back up anything you need before disabling the parameter.

From CLI version `3.26.3`, `convox rack params set` refuses the change while a Service has a volume on EFS, and names each App and Service. The check needs no particular Rack version:

```bash
$ convox rack params set efs_csi_driver_enable=false -r rackName
Updating parameters... ERROR: services still have EFS volumes: app1/web, app2/db
  Turning EFS off deletes the rack's EFS filesystem and everything on it, and running processes hang on every read and write to an EFS volume.
  Remove each awsEfs volume, and each stateful service whose persistentVolumeClaim is on EFS, and deploy first. Re-run with --force to proceed anyway
```

The CLI reads the active Release of every App and counts these volumes:

| Volume in `volumeOptions` | To remove it |
|---------------------------|--------------|
| Any `awsEfs` volume, including one with a `volumeHandle` on a filesystem you own | Remove the volume from `convox.yml` and deploy. This works on a `stateful` Service too |
| A `persistentVolumeClaim` whose `storageClass` starts with `efs-sc` | Remove the Service from `convox.yml` and deploy. A `stateful` Service cannot change its claims or stop being stateful |

When the Apps or a Release cannot be read, the change is refused with `could not check for EFS volumes: <error>` or `could not check <app> for EFS volumes: <error>`.

Once no Service has a volume on EFS, the change is accepted and the filesystem is deleted with everything on it, so the backup advice above still applies. A volume with a `volumeHandle` on a filesystem you own keeps its data. It stops working because the driver is removed.

`--force` skips the check. After a forced change, Processes that have an EFS volume hang on every read and write to it, and `convox apps delete` on such an App may not finish. Turning the parameter on again creates a new, empty filesystem that existing volumes do not attach to.

The check runs in the CLI. A change made from the Rack's settings in the Console is not checked.

## Additional Information
This parameter is available on AWS Racks only. On a Rack installed with [private](/configuration/rack-parameters/aws/private) set to `false`, it requires Rack version `3.25.6` or later. Before `3.25.6` the Rack placed EFS mount targets in its private subnets, so a Rack that has none could not use EFS. `private` is fixed at install, so updating the Rack is the only route on an affected Rack.

AWS EFS provides a scalable file storage solution that supports multiple instances accessing the same file system, making it ideal for shared data storage across service replicas.

### Mount Targets
AWS allows one mount target per availability zone. A Rack whose subnets Convox created gets three, or two when [high_availability](/configuration/rack-parameters/aws/high_availability) is `false`. A Rack that supplied its own subnet ids gets one mount target per subnet in a single list, its private subnets when the Rack is `private` and its public subnets otherwise, and a list whose entries share an availability zone fails the apply. A Rack that supplied its own private subnet ids keeps its mount targets in those subnets whichever way `private` was set.

Each mount target's network interface takes a private VPC address in either subnet type, and NFS on TCP 2049 is reachable only from the cluster security group. A public subnet differs only in carrying an internet gateway route, which does not apply to an EFS network interface.

Downgrading a Rack that has no private subnets below `3.25.6` removes its mount targets. The filesystem, its contents and the storage classes survive, so no data is lost, but nothing can mount an EFS volume until the Rack is updated back to `3.25.6` or later. Disabling `efs_csi_driver_enable` does not recover from that state, and it deletes the filesystem and everything in it.

### Example Configuration
To configure your services to use AWS EFS for persistent storage, you can set up your `convox.yml` as follows:
```yaml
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
          mountPath: "/my/read-only/data/"
```
Enabling the EFS CSI driver provides enhanced flexibility and scalability for your data storage needs, leveraging AWS EFS's capabilities for your applications.
