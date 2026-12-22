
// this is auto generated(do not edit manually): go run cmd/telemetry-gen/main.go gcp

locals {
  telemetry_map = {
    additional_node_groups_config   = var.additional_node_groups_config
    app_rack_url_disable            = var.app_rack_url_disable
    build_registry_scope            = var.build_registry_scope
    buildkit_enabled                = var.buildkit_enabled
    cert_duration                   = var.cert_duration
    cost_tracking_enable            = var.cost_tracking_enable
    cost_tracking_history_days      = var.cost_tracking_history_days
    dcgm_scrape_interval            = var.dcgm_scrape_interval
    docker_hub_password             = var.docker_hub_password
    docker_hub_username             = var.docker_hub_username
    elasticsearch_disk              = var.elasticsearch_disk
    filestore_enable                = var.filestore_enable
    fluentd_memory                  = var.fluentd_memory
    gpu_observability_chart_version = var.gpu_observability_chart_version
    gpu_observability_enable        = var.gpu_observability_enable
    image                           = var.image
    k8s_version                     = var.k8s_version
    name                            = var.name
    nginx_additional_config         = var.nginx_additional_config
    node_disk                       = var.node_disk
    node_type                       = var.node_type
    pod_security_mode               = var.pod_security_mode
    pod_security_standard           = var.pod_security_standard
    preemptible                     = var.preemptible
    rack_name                       = var.rack_name
    region                          = var.region
    release                         = var.release
    router_log_redact_params        = var.router_log_redact_params
    router_migration                = var.router_migration
    router_type                     = var.router_type
    router_user_snippets_disable    = var.router_user_snippets_disable
    settings                        = var.settings
    syslog                          = var.syslog
    syslog_tls_verify               = var.syslog_tls_verify
    telemetry                       = var.telemetry
    terraform_update_timeout        = var.terraform_update_timeout
    webhook_signing_key             = var.webhook_signing_key
    whitelist                       = var.whitelist
  }

  telemetry_default_map = {
    additional_node_groups_config   = ""
    app_rack_url_disable            = "false"
    build_registry_scope            = "rack"
    buildkit_enabled                = "false"
    cert_duration                   = "2160h"
    cost_tracking_enable            = "false"
    cost_tracking_history_days      = "62"
    dcgm_scrape_interval            = "15s"
    docker_hub_password             = ""
    docker_hub_username             = ""
    elasticsearch_disk              = "5Gi"
    filestore_enable                = "false"
    fluentd_memory                  = "200Mi"
    gpu_observability_chart_version = "4.8.4"
    gpu_observability_enable        = "false"
    image                           = "convox/convox"
    k8s_version                     = "1.36"
    name                            = ""
    nginx_additional_config         = ""
    node_disk                       = "100"
    node_type                       = "n1-standard-2"
    pod_security_mode               = "warn"
    pod_security_standard           = ""
    preemptible                     = "true"
    rack_name                       = ""
    region                          = "us-east1"
    release                         = ""
    router_log_redact_params        = ""
    router_migration                = "auto"
    router_type                     = "nginx"
    router_user_snippets_disable    = "false"
    settings                        = ""
    syslog                          = ""
    syslog_tls_verify               = "true"
    telemetry                       = "false"
    terraform_update_timeout        = "2h"
    webhook_signing_key             = ""
    whitelist                       = "0.0.0.0/0"
  }
}
