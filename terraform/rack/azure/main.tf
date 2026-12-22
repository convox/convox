module "k8s" {
  source = "../k8s"

  providers = {
    kubernetes = kubernetes
  }

  docker_hub_username   = var.docker_hub_username
  docker_hub_password   = var.docker_hub_password
  domain                = module.router.endpoint
  name                  = var.name
  release               = var.release
  telemetry             = var.telemetry
  telemetry_map         = var.telemetry_map
  telemetry_default_map = var.telemetry_default_map
}

module "api" {
  source = "../../api/azure"

  providers = {
    azurerm    = azurerm
    kubernetes = kubernetes
  }

  app_rack_url_disable                 = var.app_rack_url_disable
  build_registry_scope                 = var.build_registry_scope
  cluster                              = var.cluster
  azure_files_enable                   = var.azure_files_enable
  cost_tracking_enable                 = var.cost_tracking_enable
  cost_tracking_history_days           = var.cost_tracking_history_days
  docker_hub_authentication            = module.k8s.docker_hub_authentication
  elasticsearch_disk                   = var.elasticsearch_disk
  fluentd_memory                       = var.fluentd_memory
  domain                               = module.router.endpoint
  high_availability                    = var.high_availability
  image                                = var.image
  name                                 = var.name
  pod_security_mode                    = var.pod_security_mode
  pod_security_standard                = var.pod_security_standard
  rack_name                            = var.rack_name
  namespace                            = module.k8s.namespace
  pdb_default_min_available_percentage = var.pdb_default_min_available_percentage
  region                               = var.region
  release                              = var.release
  resolver                             = module.resolver.endpoint
  resource_group                       = var.resource_group
  resource_group_name                  = var.resource_group_name
  resource_group_location              = var.resource_group_location
  router                               = module.router.endpoint
  router_log_redact_params             = var.router_log_redact_params
  router_user_snippets_disable         = var.router_user_snippets_disable
  syslog                               = var.syslog
  syslog_tls_verify                    = var.syslog_tls_verify
  webhook_signing_key                  = var.webhook_signing_key
  workspace                            = var.workspace
}

module "resolver" {
  source = "../../resolver/azure"

  providers = {
    azurerm    = azurerm
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  image                     = var.image
  namespace                 = module.k8s.namespace
  rack                      = var.name
  release                   = var.release
}

module "router" {
  source = "../../router/azure"

  providers = {
    azurerm    = azurerm
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  high_availability         = var.high_availability
  idle_timeout              = var.idle_timeout
  name                      = var.name
  namespace                 = module.k8s.namespace
  nginx_additional_config   = var.nginx_additional_config
  nginx_image               = var.nginx_image
  region                    = var.region
  release                   = var.release
  router_migration          = var.router_migration
  router_type               = var.router_type
  ssl_ciphers               = var.ssl_ciphers
  ssl_protocols             = var.ssl_protocols
  tags                      = var.tags
  whitelist                 = var.whitelist
}
