provider "google" {
  project = module.project.id
  region  = var.region
}

provider "kubernetes" {
  client_certificate     = module.cluster.client_certificate
  client_key             = module.cluster.client_key
  cluster_ca_certificate = module.cluster.ca
  host                   = module.cluster.endpoint

  ignore_annotations = [
    "^cloud\\.google\\.com/neg$",
    "^networking\\.gke\\.io/(backend-service|target-pool)$",
  ]
}

module "project" {
  source = "./project"
}

data "http" "releases" {
  url = "https://api.github.com/repos/${var.image}/releases/latest"
}

locals {
  name      = lower(var.name)
  rack_name = lower(var.rack_name)
  current   = jsondecode(data.http.releases.response_body).tag_name
  release   = coalesce(var.release, local.current)

  # a malformed non-empty value must fail the plan, not silently become [] and destroy the pools
  additional_node_groups = var.additional_node_groups_config == "" ? [] : try(jsondecode(var.additional_node_groups_config), jsondecode(base64decode(var.additional_node_groups_config)))
}

module "cluster" {
  source = "../../cluster/gcp"

  providers = {
    google = google
  }

  additional_node_groups          = local.additional_node_groups
  filestore_enable                = var.filestore_enable
  k8s_version                     = var.k8s_version
  name                            = local.name
  node_disk                       = var.node_disk
  node_type                       = var.node_type
  terraform_update_timeout        = var.terraform_update_timeout
  preemptible                     = var.preemptible
  project_id                      = module.project.id
  gpu_observability_enable        = var.gpu_observability_enable
  gpu_observability_chart_version = var.gpu_observability_chart_version == "4.8.1" ? "" : var.gpu_observability_chart_version # 4.8.1 is the old default that Console stored at install
  dcgm_scrape_interval            = var.dcgm_scrape_interval
}

module "rack" {
  source = "../../rack/gcp"

  providers = {
    kubernetes = kubernetes
    google     = google
  }

  app_rack_url_disable         = var.app_rack_url_disable
  build_registry_scope         = var.build_registry_scope
  buildkit_enabled             = var.buildkit_enabled
  cluster                      = module.cluster.id
  cost_tracking_enable         = var.cost_tracking_enable
  cost_tracking_history_days   = var.cost_tracking_history_days
  docker_hub_username          = var.docker_hub_username
  docker_hub_password          = var.docker_hub_password
  elasticsearch_disk           = var.elasticsearch_disk
  filestore_enable             = module.cluster.filestore_enable
  fluentd_memory               = var.fluentd_memory
  image                        = var.image
  name                         = local.name
  pod_security_mode            = var.pod_security_mode
  pod_security_standard        = var.pod_security_standard
  rack_name                    = local.rack_name
  network                      = module.cluster.network
  nodes_account                = module.cluster.nodes_account
  nginx_additional_config      = var.nginx_additional_config
  project_id                   = module.project.id
  region                       = var.region
  release                      = local.release
  router_log_redact_params     = var.router_log_redact_params
  router_migration             = var.router_migration
  router_type                  = var.router_type
  router_user_snippets_disable = var.router_user_snippets_disable
  syslog                       = var.syslog
  syslog_tls_verify            = var.syslog_tls_verify
  telemetry                    = var.telemetry
  telemetry_map                = local.telemetry_map
  telemetry_default_map        = local.telemetry_default_map
  webhook_signing_key          = var.webhook_signing_key
  whitelist                    = [for c in split(",", var.whitelist) : cidrsubnet(c, 0, 0)]
}
