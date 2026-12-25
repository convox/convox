---
title: "Azure Rack Parameters"
description: "Reference for the rack parameters available when running a Convox rack on Microsoft Azure, covering node pools, networking, storage, GPU, and TLS settings."
slug: azure-rack-parameters
url: /configuration/rack-parameters/azure
---
# Azure Rack Parameters

The following parameters are available for configuring your Convox rack on Microsoft Azure. These parameters allow you to customize and optimize the behavior of your applications and services running on the Azure platform.

> Some parameters can only be set during rack installation and cannot be changed afterwards. These include `region`. See individual parameter pages for details.

## Parameters

| Parameter                            | Description                                                              |
|:-------------------------------------|:-------------------------------------------------------------------------|
| [additional_build_groups_config](/configuration/rack-parameters/azure/additional_build_groups_config) | Configures additional dedicated build node pools for the cluster. |
| [additional_node_groups_config](/configuration/rack-parameters/azure/additional_node_groups_config) | Configures additional customized node pools for the cluster, including Arm node pools. |
| [app_rack_url_disable](/configuration/rack-parameters/azure/app_rack_url_disable) | Stops adding `RACK_URL`, which carries the Rack API password, to App Processes. |
| [azure_files_enable](/configuration/rack-parameters/azure/azure_files_enable) | Enable Azure Files NFS volumes for shared persistent storage. |
| [build_registry_scope](/configuration/rack-parameters/azure/build_registry_scope) | Sets whether a Build can use the images of every App on the Rack (`rack`, the default) or only its own App's (`app`). |
| [cert_duration](/configuration/rack-parameters/azure/cert_duration) | Certificate renewal period. |
| [cost_tracking_enable](/configuration/rack-parameters/azure/cost_tracking_enable) | Turns on the rack-side cost accumulator that powers `convox cost` and per-app budget caps. |
| [cost_tracking_history_days](/configuration/rack-parameters/azure/cost_tracking_history_days) | Sets how many days of daily App cost history the Rack keeps for `convox cost --start` and `--end`. |
| [docker_hub_password](/configuration/rack-parameters/azure/docker_hub_password) | Docker Hub access token for authenticated image pulls. |
| [docker_hub_username](/configuration/rack-parameters/azure/docker_hub_username) | Docker Hub username for authenticated image pulls. |
| [elasticsearch_disk](/configuration/rack-parameters/azure/elasticsearch_disk) | Size of each Elasticsearch log volume, which sets how much log history the Rack keeps. |
| [fluentd_memory](/configuration/rack-parameters/azure/fluentd_memory) | Configures memory allocation for the Fluentd log collector DaemonSet. |
| [high_availability](/configuration/rack-parameters/azure/high_availability) | Enables high availability mode with redundant replicas. |
| [idle_timeout](/configuration/rack-parameters/azure/idle_timeout) | Load balancer idle timeout in minutes. |
| [k8s_version_pin](/configuration/rack-parameters/azure/k8s_version_pin) | Moves the AKS control plane and every node pool to the Kubernetes patch version you name. Unset, the Rack stays on its patch. |
| [max_on_demand_count](/configuration/rack-parameters/azure/max_on_demand_count) | Maximum number of nodes in the default node pool. |
| [min_on_demand_count](/configuration/rack-parameters/azure/min_on_demand_count) | Minimum number of nodes in the default node pool. |
| [nginx_additional_config](/configuration/rack-parameters/azure/nginx_additional_config) | Additional nginx ingress controller configuration. |
| [nginx_image](/configuration/rack-parameters/azure/nginx_image) | Custom nginx ingress controller image. |
| [node_disk](/configuration/rack-parameters/azure/node_disk) | OS disk size in GB for the default node pool. |
| [node_os_maintenance_window](/configuration/rack-parameters/azure/node_os_maintenance_window) | Sets the weekly window in which AKS starts automatic node OS image upgrades. |
| [node_type](/configuration/rack-parameters/azure/node_type) | Specifies the node instance type. |
| [nvidia_device_plugin_enable](/configuration/rack-parameters/azure/nvidia_device_plugin_enable) | Deploys the NVIDIA GPU Device Plugin to enable GPU workloads. |
| [nvidia_device_time_slicing_replicas](/configuration/rack-parameters/azure/nvidia_device_time_slicing_replicas) | Number of virtual GPU replicas per physical GPU for time-slicing. |
| [pdb_default_min_available_percentage](/configuration/rack-parameters/azure/pdb_default_min_available_percentage) | Default minimum available percentage for PDBs. |
| [pod_security_mode](/configuration/rack-parameters/azure/pod_security_mode) | Selects how the Pod Security Standard set by `pod_security_standard` is applied to App namespaces: `warn`, `audit`, or `enforce`. |
| [pod_security_standard](/configuration/rack-parameters/azure/pod_security_standard) | Applies a Kubernetes Pod Security Standard, `baseline` or `restricted`, to every App namespace. |
| [region](/configuration/rack-parameters/azure/region) | Specifies the Azure region for the rack. |
| [rotate_api_password](/configuration/rack-parameters/azure/rotate_api_password) | Generates a new Rack API password in a Rack update. One-shot; does not revoke access tokens. |
| [router_log_redact_params](/configuration/rack-parameters/azure/router_log_redact_params) | Masks query parameter values in router access and error logs, for every parameter (`all`) or a list of names. |
| [router_migration](/configuration/rack-parameters/azure/router_migration) | Controls how a Rack with `router_type=envoy-gateway` moves its traffic from nginx to Envoy Gateway: `auto` (default), `hold`, `force`, or `complete`. |
| [router_type](/configuration/rack-parameters/azure/router_type) | Selects the router that serves the Rack's traffic: `nginx` (default) or `envoy-gateway`. See [Ingress Router](/configuration/ingress-router). |
| [router_user_snippets_disable](/configuration/rack-parameters/azure/router_user_snippets_disable) | Refuses deploys whose `ingressAnnotations` add nginx snippet annotations to the shared router. |
| [ssl_ciphers](/configuration/rack-parameters/azure/ssl_ciphers) | Custom SSL/TLS cipher suites for the nginx and Envoy Gateway routers. |
| [ssl_protocols](/configuration/rack-parameters/azure/ssl_protocols) | SSL/TLS protocol versions for the nginx and Envoy Gateway routers. |
| [syslog](/configuration/rack-parameters/azure/syslog) | Specifies the endpoint to forward logs to a syslog server. |
| [syslog_tls_verify](/configuration/rack-parameters/azure/syslog_tls_verify) | Verifies the certificate of a `tcp+tls` syslog endpoint against public certificate authorities. |
| [tags](/configuration/rack-parameters/azure/tags) | Custom Azure resource tags. |
| [terraform_update_timeout](/configuration/rack-parameters/azure/terraform_update_timeout) | Controls how long Terraform waits for cluster and node pool update operations to complete. |
| [webhook_signing_key](/configuration/rack-parameters/azure/webhook_signing_key) | Per-rack HMAC secret that signs outbound webhook deliveries with a Convox-Signature header. |
