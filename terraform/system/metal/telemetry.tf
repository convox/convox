
// this is auto generated(do not edit manually): go run cmd/telemetry-gen/main.go metal

locals {
  telemetry_map = {
    app_rack_url_disable         = var.app_rack_url_disable
    build_registry_scope         = var.build_registry_scope
    docker_hub_password          = var.docker_hub_password
    docker_hub_username          = var.docker_hub_username
    domain                       = var.domain
    elasticsearch_disk           = var.elasticsearch_disk
    fluentd_memory               = var.fluentd_memory
    image                        = var.image
    name                         = var.name
    pod_security_mode            = var.pod_security_mode
    pod_security_standard        = var.pod_security_standard
    rack_name                    = var.rack_name
    registry_disk                = var.registry_disk
    release                      = var.release
    router_log_redact_params     = var.router_log_redact_params
    router_migration             = var.router_migration
    router_type                  = var.router_type
    router_user_snippets_disable = var.router_user_snippets_disable
    syslog                       = var.syslog
    syslog_tls_verify            = var.syslog_tls_verify
    webhook_signing_key          = var.webhook_signing_key
    whitelist                    = var.whitelist
  }

  telemetry_default_map = {
    app_rack_url_disable         = "false"
    build_registry_scope         = "rack"
    docker_hub_password          = ""
    docker_hub_username          = ""
    domain                       = ""
    elasticsearch_disk           = "5Gi"
    fluentd_memory               = "200Mi"
    image                        = "convox/convox"
    name                         = ""
    pod_security_mode            = "warn"
    pod_security_standard        = ""
    rack_name                    = ""
    registry_disk                = "50Gi"
    release                      = ""
    router_log_redact_params     = ""
    router_migration             = "auto"
    router_type                  = "nginx"
    router_user_snippets_disable = "false"
    syslog                       = ""
    syslog_tls_verify            = "true"
    webhook_signing_key          = ""
    whitelist                    = "0.0.0.0/0"
  }
}
