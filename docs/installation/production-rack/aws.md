---
title: "Amazon Web Services"
description: "Install a Convox production Rack on AWS via the command line, covering the IAM user, environment variables, install parameters, and cluster endpoint access."
slug: amazon-web-services
url: /installation/production-rack/aws
---
# Amazon Web Services
> These are instructions for installing a Rack via the command line. The recommended way to install a Rack is with the [Convox Web Console](https://console.convox.com)

## Initial Setup

### AWS CLI

- [Install the AWS CLI](https://docs.aws.amazon.com/cli/latest/userguide/cli-chap-install.html)

### Terraform

- Install [Terraform](https://developer.hashicorp.com/terraform/install)

### Convox CLI

- [Install the Convox CLI](/installation/cli)

## Environment

The following environment variables are required:

- `AWS_ACCESS_KEY_ID`
- `AWS_SECRET_ACCESS_KEY`

### Create IAM User
```bash
$ aws iam create-user --user-name convox
$ aws iam attach-user-policy --user-name convox --policy-arn arn:aws:iam::aws:policy/AdministratorAccess
$ aws iam create-access-key --user-name convox
```
- `AWS_ACCESS_KEY_ID` is `AccessKeyId`
- `AWS_SECRET_ACCESS_KEY` is `SecretAccessKey`

## Install Rack
```bash
$ convox rack install aws <name> [param1=value1]...
```
### Available Parameters

The table below lists common install-time parameters; the complete reference is [AWS Rack Parameters](/configuration/rack-parameters/aws).

| Name                     | Default                | Description                                                                                                    |
| -------------------------|------------------------|----------------------------------------------------------------------------------------------------------------|
| **access_log_retention_in_days**   |         7          | Passed to Fluentd for the nginx access log output, which goes to log group `/convox/<rack-name>/system`, stream `/nginx-access-logs`. It sets no retention on that log group; use [cloudwatch_retention_in_days](/configuration/rack-parameters/aws/cloudwatch_retention_in_days) for that |
| **availability_zones**   |                        | Comma-separated list of AZ names. When unset, the Rack uses the region's first three standard AZs in alphabetical order (two with `high_availability=false`). List at least that many. See [availability_zones](/configuration/rack-parameters/aws/availability_zones) |
| **build_node_enabled**   |     false              | Enable a dedicated build node |
| **build_node_type**      | same as **node_type**  | Node type for the build node |
| **build_node_min_count** |     0                  | Minimum number of build nodes to keep running |
| **cert_duration**        | **2160h**              | Certificate renewal period                                                                                     |
| **cidr**                 | **10.1.0.0/16**        | CIDR range for VPC                                                                                             |
| **convox_domain_tls_cert_disable** | false        | Disable convox domain(*.convox.cloud) tls certificate generation for services |
| **efs_csi_driver_enable**       | **false**              | Enable efs csi driver to use AWS EFS volume feature |
| **eks_control_plane_private_subnets** | **false**        | Place the EKS control-plane network interfaces in the private subnets. See [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets) |
| **fluentd_disable**       | **false**              | Disable fluentd installation in the rack |
| **gpu_tag_enable**       | **false**              | Enable gpu tagging. Some AWS regions do not support gpu tagging  |
| **high_availability**    | **true**               | Setting this to "false" will create a cluster with less redundant resources for cost optimization              |
| **internal_router**  |     **false**        | Install an internal load balancer within the VPC |
| **internet_gateway_id**  |                        | If you're using an existing vpc for your rack, use this field to pass the id of the attached internet gateway  |
| **idle_timeout**         | **3600**               | Idle timeout value (in seconds) for the Rack Load Balancer                                                     |
| **imds_http_tokens**         | **optional**               | Whether or not the metadata service requires session tokens, also referred to as Instance Metadata Service Version 2 (IMDSv2). Can be optional or required                                                     |
| **key_pair_name**        |                        | AWS key pair to use for ssh|
| **min_on_demand_count**  | **1**                  | When used with `mixed` node capacity type, can set the minimum required number of on demand nodes              |
| **max_on_demand_count**  | **100**                | When used with `mixed` node capacity type, can set the maximum required number of on demand nodes              |
| **nlb_security_group**  |                | The ID of an existing security group to attach to the rack's internet-facing router load balancer. Leave it blank and the rack creates and manages one. See [nlb_security_group](/configuration/rack-parameters/aws/nlb_security_group) |
| **node_capacity_type**   | **on_demand**          | Can be either "on_demand", "spot" or "mixed". Spot will use AWS spot instances for the cluster nodes. Mixed will create one node group with on demand instances, and the other 2 with spot instances. Use mixed with the min_on_demand_count and max_on_demand_count parameters to control the minimum acceptable service availability should all spot instances become unavailable.  |
| **node_disk**            | **20**                 | Node disk size in GiB                                                                                          |
| **node_type**            | **t3.small**           | Node instance type.|
| **node_max_unavailable_percentage**            |           | Node max unavailable percentage during node update. Value must be between 1 to 100.|
| **pod_identity_agent_enable** | **false**           | Enable AWS pod identity|
| **schedule_rack_scale_down**   |                        | Rack scale down schedule is specified by the user following the Unix cron syntax format. Example: "0 18 * * 5". The supported cron expression format consists of five fields separated by white spaces: [Minute] [Hour] [Day_of_Month] [Month_of_Year] [Day_of_Week]. More details on the CRON format can be found in [Crontab](https://crontab.guru/) and [examples](https://crontab.guru/examples.html). The time is calculated in **UTC**. |
| **schedule_rack_scale_up**    |                        | Rack scale up schedule is specified by the user following the Unix cron syntax format. Example: "0 0 * * 0". The supported cron expression format consists of five fields separated by white spaces: [Minute] [Hour] [Day_of_Month] [Month_of_Year] [Day_of_Week]. More details on the CRON format can be found in [Crontab](https://crontab.guru/) and [examples](https://crontab.guru/examples.html). The time is calculated in **UTC**. |
| **private**              | **true**               | Put nodes in private subnets behind NAT gateways                                                               |
| **proxy_protocol**       | **false**               | Enable proxy protocol. With this parameter set, the client source ip will be available in the request header `x-forwarded-for` key. **Requires 5 - 10 minutes downtime**. This is not applicable for **internal_router**        |
| **region**               | **us-east-1**          | AWS Region                                                                                                     |
| **syslog**               |                        | Forward logs to a syslog endpoint (e.g. **tcp+tls://example.org:1234**)                                        |
| **ssl_ciphers**          |                        | SSL ciphers to use for [nginx](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_ciphers). They must be separated by colon.|
| **ssl_protocols**        |                        | SSL protocols to use for [nginx](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_ssl_protocols) (e.g. **TLSv1.2 TLSv1.3**). They must be separated by spaces.|
| **tags**                 |                        | Custom tags to add with AWS resources (e.g. **key1=val1,key2=val2**)|
| **user_data**            |                        | Custom user data to pass to the instance to be run when it is added to your Rack |
| **user_data_url**            |                    | URL for script file containing custom user data to pass to the instance to be run when it is added to your Rack. Enables support for large script file |
| **vpc_id** *             |                        | Use an existing VPC for cluster creation. Make sure to also pass the **cidr** block and **internet_gateway_id**|
| **private_subnets_ids**  |                        | Ids of private subnets to use to create the Rack. Make sure to also pass the **vpc_id** and it should be properly configured with nat gateway and route table. Also configure the public subnets since load balancer will use public subnets. For high availability there should be 3 subnets. Use comma to specify multiple subnets(no space)|
| **public_subnets_ids**   |                        | Ids of public subnets to use to create the Rack. Make sure to also pass the **vpc_id** and it should be properly configured with internet gateway and route table. For high availability there should be 3 subnets. Use comma to specify multiple subnets(no space)|

\* To avoid CIDR block collision with existing VPC subnets, add a new CIDR block to your VPC to separate rack resources. Also, remember to pass the **internet_gateway_id** attached to the VPC. If the VPC doesn't have an IG attached, the rack installation will create one automatically, which will also be destroyed if you delete the rack.

\* **schedule_rack_scale_down** and **schedule_rack_scale_up** are mutually exclusive. So you have to set both of them properly for the scheduled timed off. If you set only **schedule_rack_scale_down**, it will not scale up on its own.

### Cluster Endpoint Access

Convox allows you to configure access to the Kubernetes API server endpoint for your EKS cluster. This functionality is accessible through the Convox Console under the Rack Settings menu in the Security tab. To configure the cluster endpoint access mode, navigate to your rack, select it, and click the cogwheel in the upper right-hand corner of the screen.

### Modes of Cluster Endpoint Access

There are four modes available for configuring the cluster endpoint access:

- **Public**: The EKS cluster endpoint is accessible from outside the VPC, allowing external connections. This is the default configuration. Although publicly accessible, it is secured through multiple layers of protection to ensure that only authorized access is permitted.

- **Public-Private**: This hybrid mode enables both public and private network access to your EKS cluster API server simultaneously. External clients (such as CI/CD systems and developer machines) can connect via the public endpoint, while in-VPC resources (pods, services, and internal tools) automatically use the private endpoint for improved performance and security. This mode provides a balance between operational flexibility and security, allowing you to maintain external management capabilities while keeping node-to-control-plane communication private. It's ideal for organizations transitioning to more restrictive configurations or those requiring both external tool access and compliance with private network requirements.

- **Semi-Private**: In this mode, the cluster temporarily switches to public access during updates or configuration changes, then reverts to private when complete. This mode is suitable for older racks and any version, but enabling Semi-Private mode will add approximately 15 minutes to each update.

- **Private**: The EKS cluster endpoint is restricted to VPC access only, ensuring that only internal traffic can access it. This mode provides the highest level of security by limiting access to within the VPC while maintaining full Convox API functionality.

The mode sets who can reach the API server. The [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets) parameter sets which subnets hold the API server's network interfaces in your VPC.

### Requirements

The **Public-Private** mode requires version `3.22.4` or later. The **Semi-Private** mode is available for all rack versions, and **Public** is the default state.

To access these settings:

1. Log in to the Convox Console.
2. Navigate to your Rack Settings by selecting the rack and clicking the cogwheel in the upper right-hand corner of the screen.
3. Go to the **Security** tab to configure the cluster endpoint access mode.

### How to Use or Test the Feature

1. **Access the Security tab in the Rack Settings to configure the cluster endpoint access mode.**

2. **Wait approximately 10 minutes for the update to apply.**

For more details on updating your rack, refer to the [Updating a Rack](/management/cli-rack-management) page.
