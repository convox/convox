---
title: "Digital Ocean Rack Parameters"
description: "Reference for the Digital Ocean rack parameters, covering node type, region, high availability, registry and Elasticsearch disks, and logging."
slug: do-rack-parameters
url: /configuration/rack-parameters/do
---
# Digital Ocean Rack Parameters

The following parameters are available for configuring your Convox rack on Digital Ocean. These parameters allow you to customize and optimize the behavior of your applications and services running on the Digital Ocean platform.

> Some parameters can only be set during rack installation and cannot be changed afterwards. These include `region`. See individual parameter pages for details.

## Parameters

| Parameter                            | Description                                                              |
|:-------------------------------------|:-------------------------------------------------------------------------|
| [app_rack_url_disable](/configuration/rack-parameters/do/app_rack_url_disable) | Stops adding `RACK_URL`, which carries the Rack API password, to App Processes. |
| [build_registry_scope](/configuration/rack-parameters/do/build_registry_scope) | Sets whether a Build can use the images of every App on the Rack (`rack`, the default) or only its own App's (`app`). |
| [cert_duration](/configuration/rack-parameters/do/cert_duration)         | Certificate renewal period.                                               |
| [docker_hub_password](/configuration/rack-parameters/do/docker_hub_password) | Docker Hub access token for authenticated image pulls. |
| [docker_hub_username](/configuration/rack-parameters/do/docker_hub_username) | Docker Hub username for authenticated image pulls. |
| [elasticsearch_disk](/configuration/rack-parameters/do/elasticsearch_disk) | Size of each Elasticsearch log volume, which sets how much log history the Rack keeps. |
| [fluentd_memory](/configuration/rack-parameters/do/fluentd_memory)       | Configures memory allocation for the Fluentd log collector DaemonSet.     |
| [high_availability](/configuration/rack-parameters/do/high_availability) | Enable high availability mode with multiple nodes.                        |
| [node_type](/configuration/rack-parameters/do/node_type)                 | Specifies the node instance type.                                         |
| [pod_security_mode](/configuration/rack-parameters/do/pod_security_mode) | Selects how the Pod Security Standard set by `pod_security_standard` is applied to App namespaces: `warn`, `audit`, or `enforce`. |
| [pod_security_standard](/configuration/rack-parameters/do/pod_security_standard) | Applies a Kubernetes Pod Security Standard, `baseline` or `restricted`, to every App namespace. |
| [region](/configuration/rack-parameters/do/region)                       | Specifies the Digital Ocean region for the rack.                          |
| [registry_disk](/configuration/rack-parameters/do/registry_disk)         | Specifies the size of the registry disk.                                  |
| [rotate_api_password](/configuration/rack-parameters/do/rotate_api_password) | Generates a new Rack API password in a Rack update. One-shot; does not revoke access tokens. |
| [router_log_redact_params](/configuration/rack-parameters/do/router_log_redact_params) | Masks query parameter values in router access and error logs, for every parameter (`all`) or a list of names. |
| [router_user_snippets_disable](/configuration/rack-parameters/do/router_user_snippets_disable) | Refuses deploys whose `ingressAnnotations` add nginx snippet annotations to the shared router. |
| [syslog](/configuration/rack-parameters/do/syslog)                       | Specifies the endpoint to forward logs to a syslog server.                |
| [syslog_tls_verify](/configuration/rack-parameters/do/syslog_tls_verify) | Verifies the certificate of a `tcp+tls` syslog endpoint against public certificate authorities. |
| [terraform_update_timeout](/configuration/rack-parameters/do/terraform_update_timeout) | Controls how long Terraform waits for cluster update operations to complete. |
| [webhook_signing_key](/configuration/rack-parameters/do/webhook_signing_key) | HMAC secret that signs outbound webhook deliveries with a Convox-Signature header. |
