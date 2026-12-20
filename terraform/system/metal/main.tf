data "http" "releases" {
  url = "https://api.github.com/repos/${var.image}/releases/latest"
}

locals {
  name      = lower(var.name)
  rack_name = lower(var.rack_name)
  current   = jsondecode(data.http.releases.response_body).tag_name
  release   = coalesce(var.release, local.current)
}

provider "kubernetes" {}

module "rack" {
  source = "../../rack/metal"

  providers = {
    kubernetes = kubernetes
  }

  app_rack_url_disable         = var.app_rack_url_disable
  docker_hub_username          = var.docker_hub_username
  docker_hub_password          = var.docker_hub_password
  domain                       = var.domain
  elasticsearch_disk           = var.elasticsearch_disk
  fluentd_memory               = var.fluentd_memory
  image                        = var.image
  name                         = local.name
  release                      = local.release
  registry_disk                = var.registry_disk
  router_log_redact_params     = var.router_log_redact_params
  router_migration             = var.router_migration
  router_type                  = var.router_type
  router_user_snippets_disable = var.router_user_snippets_disable
  syslog                       = var.syslog
  syslog_tls_verify            = var.syslog_tls_verify
  webhook_signing_key          = var.webhook_signing_key
  whitelist                    = [for c in split(",", var.whitelist) : cidrsubnet(c, 0, 0)]
}

