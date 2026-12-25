---
title: "Rack Parameters"
description: "Rack parameters control a Convox rack. Set them at install in the Console form, from a template or a JSON file, and manage them with convox rack params."
slug: rack-parameters
url: /configuration/rack-parameters
---
# Rack Parameters

Rack parameters are configuration settings that control various aspects of your Convox rack. These parameters allow you to customize and optimize the behavior of your applications and services running on the rack.

## Installing Racks with Parameters

When installing a new rack through the Convox Console, you can configure parameters at installation time. This allows you to customize your rack configuration from the start, rather than modifying parameters after installation.

### Using the Install Modal

During rack installation, you can set any available parameters directly in the install modal. Parameters not explicitly set will use their default values.

### Parameter Templates

The Convox Console provides pre-created parameter templates to help you quickly configure racks for common use cases:

![Install Rack form in the Console with the Rack name, version, region and the template list](/images/documentation/getting-started/introduction/rack-install.png)

| Template | Providers | Use it for |
|----------|-----------|------------|
| **Production** | AWS, GCP, Azure, DigitalOcean | Production workloads that need high availability |
| **Staging** | AWS, GCP, Azure, DigitalOcean | Staging and pre-production environments |
| **Minimalist** | AWS, GCP, Azure, DigitalOcean | Quick tests and throwaway environments at the lowest cost |
| **CMS** | AWS | Content management systems such as WordPress, Drupal or Magento, which need a shared filesystem |
| **Karpenter Prod** | AWS | Production services on a Rack that provisions nodes with [Karpenter](/configuration/scaling/karpenter) |
| **Karpenter Stage** | AWS | Pre-production and CI/CD environments on a Karpenter Rack |
| **GPU Production** | AWS | GPU inference in production |
| **GPU Starter** | AWS | A first GPU inference workload at low cost |
| **Default** | AWS, GCP, Azure, DigitalOcean | No template values. Every parameter starts at its default and no optional feature is enabled |

The form starts on **Default**. Choosing a template fills in its parameter values, and the panel beside the list describes the template. When you change a value afterwards, the selection reads **Custom** with the number of edited parameters.

### Using JSON Parameter Files

You can upload a JSON file containing your desired parameter configurations. This feature allows you to:
- Quickly replicate rack configurations across environments
- Store and version control your infrastructure settings
- Share standardized configurations with your team

Here's an example JSON parameter file:

```json
{
    "node_type": "t3.medium",
    "node_capacity_type": "on_demand",
    "build_node_enabled": "true",
    "build_node_type": "t3.large",
    "high_availability": "true",
    "node_disk": "20",
    "min_on_demand_count": "2",
    "max_on_demand_count": "10",
    "proxy_protocol": "true",
    "efs_csi_driver_enable": "true"
}
```

This example configuration:
- Uses `t3.medium` instances for regular nodes with on-demand capacity
- Enables a dedicated build node using `t3.large` instances
- Ensures high availability with a minimum of 2 on-demand nodes
- Increases node disk size to 20GB
- Enables proxy protocol for client IP preservation
- Enables EFS CSI driver for shared storage capabilities

**Note**: You only need to include parameters you want to change from their defaults. Any parameters not specified in your JSON file will use their default values.

**Upload** fills the form from the file. A file that is not valid JSON, names a parameter the form does not have, or holds a value the form does not accept is refused with `The JSON file is invalid. Default parameters were restored.` **Download** saves the values that differ from the defaults as `<rack name>-params.json`, in the same format.

### Best Practices for Parameter Templates

1. **Start Small**: Begin with minimal changes and add parameters as needed
2. **Document Your Choices**: Record why specific parameters were chosen in a README or commit message beside the file. JSON has no comments, and a file with comments is refused as invalid
3. **Test First**: Always test parameter configurations in non-production environments first
4. **Version Control**: Store your parameter JSON files in version control alongside your application code
5. **Environment-Specific**: Create different parameter files for different environments (dev, staging, production)

## Managing Rack Parameters

### Viewing Current Parameters
To view the current rack parameters, use the following command:
```bash
$ convox rack params -r rackName
```
This command lists the parameters that have a value stored for the Rack. A parameter left at its default is not returned, so a name absent from the output has never been set. A name that appears with an empty value has been set to an empty value, not left at its default. For the default of a parameter that is absent from the output, see the individual parameter pages for your cloud provider below.

### Setting Parameters
To set a rack parameter, use the following command:
```bash
$ convox rack params set parameterName=value -r rackName
Updating parameters... OK
```
This command sets the specified parameter to the given value.

## Cloud Providers

- [Amazon Web Services (AWS)](/configuration/rack-parameters/aws)
- [Google Cloud Platform (GCP)](/configuration/rack-parameters/gcp)
- [Microsoft Azure](/configuration/rack-parameters/azure)
- [Digital Ocean](/configuration/rack-parameters/do)

Select your cloud provider to view the available parameters and their configurations.