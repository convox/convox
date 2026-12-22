locals {
  endpoint = coalesce(var.domain, module.router.endpoint)
}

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
  telemetry_default_map = null
  telemetry             = false
  telemetry_map         = null
}

module "api" {
  source = "../../api/metal"

  providers = {
    kubernetes = kubernetes
  }

  app_rack_url_disable         = var.app_rack_url_disable
  build_registry_scope         = var.build_registry_scope
  docker_hub_authentication    = module.k8s.docker_hub_authentication
  domain                       = local.endpoint
  elasticsearch_disk           = var.elasticsearch_disk
  fluentd_memory               = var.fluentd_memory
  image                        = var.image
  name                         = var.name
  pod_security_mode            = var.pod_security_mode
  pod_security_standard        = var.pod_security_standard
  rack_name                    = var.rack_name
  namespace                    = module.k8s.namespace
  release                      = var.release
  resolver                     = module.resolver.endpoint
  router                       = module.router.endpoint
  router_log_redact_params     = var.router_log_redact_params
  router_user_snippets_disable = var.router_user_snippets_disable
  secret                       = random_string.secret.result
  syslog                       = var.syslog
  syslog_tls_verify            = var.syslog_tls_verify
  webhook_signing_key          = var.webhook_signing_key
}

module "resolver" {
  source = "../../resolver/metal"

  providers = {
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  image                     = var.image
  namespace                 = module.k8s.namespace
  rack                      = var.name
  release                   = var.release
}

module "router" {
  source = "../../router/metal"

  providers = {
    kubernetes = kubernetes
  }

  docker_hub_authentication = module.k8s.docker_hub_authentication
  name                      = var.name
  namespace                 = module.k8s.namespace
  release                   = var.release
  router_migration          = var.router_migration
  router_type               = var.router_type
  whitelist                 = var.whitelist
}
