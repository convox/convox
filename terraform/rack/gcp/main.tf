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
  source = "../../api/gcp"

  providers = {
    google     = google
    kubernetes = kubernetes
  }

  app_rack_url_disable         = var.app_rack_url_disable
  build_registry_scope         = var.build_registry_scope
  buildkit_enabled             = var.buildkit_enabled
  cluster                      = var.cluster
  cost_tracking_enable         = var.cost_tracking_enable
  cost_tracking_history_days   = var.cost_tracking_history_days
  docker_hub_authentication    = module.k8s.docker_hub_authentication
  elasticsearch_disk           = var.elasticsearch_disk
  filestore_enable             = var.filestore_enable
  fluentd_memory               = var.fluentd_memory
  domain                       = module.router.endpoint
  image                        = var.image
  name                         = var.name
  pod_security_mode            = var.pod_security_mode
  pod_security_standard        = var.pod_security_standard
  rack_name                    = var.rack_name
  namespace                    = module.k8s.namespace
  nodes_account                = var.nodes_account
  project_id                   = var.project_id
  region                       = var.region
  release                      = var.release
  resolver                     = module.resolver.endpoint
  router                       = module.router.endpoint
  router_log_redact_params     = var.router_log_redact_params
  router_user_snippets_disable = var.router_user_snippets_disable
  syslog                       = var.syslog
  syslog_tls_verify            = var.syslog_tls_verify
  webhook_signing_key          = var.webhook_signing_key
}

module "resolver" {
  source = "../../resolver/gcp"

  providers = {
    google     = google
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  image                     = var.image
  namespace                 = module.k8s.namespace
  rack                      = var.name
  release                   = var.release
}

module "router" {
  source = "../../router/gcp"

  providers = {
    google     = google
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  name                      = var.name
  namespace                 = module.k8s.namespace
  network                   = var.network
  nginx_additional_config   = var.nginx_additional_config
  release                   = var.release
  router_migration          = var.router_migration
  router_type               = var.router_type
  whitelist                 = var.whitelist
}
