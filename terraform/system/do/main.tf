provider "digitalocean" {
  spaces_access_id  = var.access_id
  spaces_secret_key = var.secret_key
}

provider "kubernetes" {
  cluster_ca_certificate = module.cluster.ca
  host                   = module.cluster.endpoint
  token                  = module.cluster.token

}

data "http" "releases" {
  url = "https://api.github.com/repos/${var.image}/releases/latest"
}

locals {
  name      = lower(var.name)
  rack_name = lower(var.rack_name)
  current   = jsondecode(data.http.releases.response_body).tag_name
  release   = coalesce(var.release, local.current)
}

module "cluster" {
  source = "../../cluster/do"

  providers = {
    digitalocean = digitalocean
  }

  high_availability        = var.high_availability
  k8s_version              = var.k8s_version
  name                     = local.name
  node_type                = var.node_type
  terraform_update_timeout = var.terraform_update_timeout
  region                   = var.region
}

module "rack" {
  source = "../../rack/do"

  providers = {
    digitalocean = digitalocean
    kubernetes   = kubernetes
  }

  access_id                    = var.access_id
  app_rack_url_disable         = var.app_rack_url_disable
  build_registry_scope         = var.build_registry_scope
  buildkit_enabled             = var.buildkit_enabled
  cluster                      = module.cluster.id
  docker_hub_username          = var.docker_hub_username
  docker_hub_password          = var.docker_hub_password
  elasticsearch_disk           = var.elasticsearch_disk
  fluentd_memory               = var.fluentd_memory
  high_availability            = var.high_availability
  image                        = var.image
  name                         = local.name
  pod_security_mode            = var.pod_security_mode
  pod_security_standard        = var.pod_security_standard
  rack_name                    = local.rack_name
  region                       = var.region
  registry_disk                = var.registry_disk
  release                      = local.release
  router_log_redact_params     = var.router_log_redact_params
  router_migration             = var.router_migration
  router_type                  = var.router_type
  router_user_snippets_disable = var.router_user_snippets_disable
  secret_key                   = var.secret_key
  syslog                       = var.syslog
  syslog_tls_verify            = var.syslog_tls_verify
  telemetry                    = var.telemetry
  telemetry_map                = local.telemetry_map
  telemetry_default_map        = local.telemetry_default_map
  webhook_signing_key          = var.webhook_signing_key
  whitelist                    = [for c in split(",", var.whitelist) : cidrsubnet(c, 0, 0)]
}