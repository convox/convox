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
| **access_log_retention_in_days**   |         7          | Passed to Fluentd for the router access log output, which goes to log group `/convox/<rack-name>/system`, stream `/nginx-access-logs`. It sets no retention on that log group; use [cloudwatch_retention_in_days](/configuration/rack-parameters/aws/cloudwatch_retention_in_days) for that |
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
| **proxy_protocol**       | **false**               | Enable proxy protocol. With this parameter set, the client source ip will be available in the request header `x-forwarded-for` key. **Requires 5 - 10 minutes downtime** on the nginx router. This is not applicable for **internal_router**. See [proxy_protocol](/configuration/rack-parameters/aws/proxy_protocol) |
| **region**               | **us-east-1**          | AWS Region                                                                                                     |
| **syslog**               |                        | Forward logs to a syslog endpoint (e.g. **tcp+tls://example.org:1234**)                                        |
| **ssl_ciphers**          |                        | SSL ciphers for the Rack router, in the [nginx](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_ciphers) format. They must be separated by colon. See [ssl_ciphers](/configuration/rack-parameters/aws/ssl_ciphers) for the names the Envoy Gateway router accepts|
| **ssl_protocols**        |                        | SSL protocols for the Rack router, in the [nginx](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_protocols) format (e.g. **TLSv1.2 TLSv1.3**). They must be separated by spaces. See [ssl_protocols](/configuration/rack-parameters/aws/ssl_protocols)|
| **tags**                 |                        | Custom tags to add with AWS resources (e.g. **key1=val1,key2=val2**)|
| **user_data**            |                        | Custom user data to pass to the instance to be run when it is added to your Rack |
| **user_data_url**            |                    | URL for script file containing custom user data to pass to the instance to be run when it is added to your Rack. Enables support for large script file |
| **vpc_id** *             |                        | Use an existing VPC for cluster creation. Make sure to also pass the **cidr** block and **internet_gateway_id**|
| **private_subnets_ids**  |                        | Ids of private subnets to use to create the Rack. Make sure to also pass the **vpc_id** and it should be properly configured with nat gateway and route table. Also configure the public subnets since load balancer will use public subnets. For high availability there should be 3 subnets. Use comma to specify multiple subnets(no space)|
| **public_subnets_ids**   |                        | Ids of public subnets to use to create the Rack. Make sure to also pass the **vpc_id** and it should be properly configured with internet gateway and route table. For high availability there should be 3 subnets. Use comma to specify multiple subnets(no space)|

\* To avoid CIDR block collision with existing VPC subnets, add a new CIDR block to your VPC to separate rack resources. Also, remember to pass the **internet_gateway_id** attached to the VPC. If the VPC doesn't have an IG attached, the rack installation will create one automatically, which will also be destroyed if you delete the rack.

\* **schedule_rack_scale_down** and **schedule_rack_scale_up** are mutually exclusive. So you have to set both of them properly for the scheduled timed off. If you set only **schedule_rack_scale_down**, it will not scale up on its own.

### Cluster Endpoint Access

Convox allows you to configure access to the Kubernetes API server endpoint for your EKS cluster. The setting is in the Convox Console, on the Rack's **Rack Settings** page, in the **Security Settings** card, under **EKS Endpoint Privacy**. It is shown for V3 AWS Racks and needs a Pro plan or higher.

![The Security Settings card with EKS Endpoint Privacy set to public-private and its CIDR list](/images/documentation/installation/production-rack/aws/eks-endpoint-privacy.png)

### Modes of Cluster Endpoint Access

The **EKS Endpoint Privacy** list offers these modes, written in lowercase in the list (`public`, `public-private`, `private`, `semi-private`):

- **Public**: The EKS cluster endpoint is accessible from outside the VPC, allowing external connections. This is the default configuration. Although publicly accessible, it is secured through multiple layers of protection to ensure that only authorized access is permitted.

- **Public-Private**: Clients outside the VPC use the public endpoint, and nodes and pods use the private one. With this mode selected, the card shows **EKS Public-Private CIDR Whitelist**. On Racks at version `3.23.1` or later, it limits which addresses can reach the public endpoint. On a cluster that was never restricted the list holds `0.0.0.0/0`, which allows every address: remove it, then click **Add CIDR** for each public range, up to 35. Private ranges are refused.

- **Private**: The EKS cluster endpoint is restricted to VPC access only, ensuring that only internal traffic can access it. This mode provides the highest level of security by limiting access to within the VPC while maintaining full Convox API functionality.

- **Semi-Private**: In this mode, the cluster temporarily switches to public access during updates or configuration changes, then reverts to private when complete. Semi-Private mode adds approximately 15 minutes to each update. The list offers it only on a Rack that is already set to it.

The mode sets who can reach the API server. The [eks_control_plane_private_subnets](/configuration/rack-parameters/aws/eks_control_plane_private_subnets) parameter sets which subnets hold the API server's network interfaces in your VPC.

### Requirements

**Public** is the default state. The **Private** mode requires Rack version `3.18.9` or later, and the **Public-Private** mode requires version `3.22.4` or later. The list shows only the modes the Rack's version supports.

### How to Use or Test the Feature

1. Log in to the Convox Console.
2. Open **Racks**, select the Rack, and click **Rack Settings** in the Rack's menu.
3. In the **Security Settings** card, select a mode under **EKS Endpoint Privacy**.
4. Click **Apply**. The Console starts a Rack update and opens the Rack's **Updates** page.
5. Wait approximately 10 minutes for the update to apply.

For more details on updating your rack, refer to the [Updating a Rack](/management/cli-rack-management) page.
