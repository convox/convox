provider "azurerm" {
  features {}
}

provider "kubernetes" {
  client_certificate     = module.cluster.client_certificate
  client_key             = module.cluster.client_key
  cluster_ca_certificate = module.cluster.ca
  host                   = module.cluster.endpoint

}

data "http" "releases" {
  url = "https://api.github.com/repos/${var.image}/releases/latest"
}

locals {
  name      = lower(var.name)
  rack_name = lower(var.rack_name)
  current   = jsondecode(data.http.releases.response_body).tag_name
  release   = coalesce(var.release, local.current)

  tags_string = var.tags != "" ? try(base64decode(var.tags), var.tags) : ""
  tags = local.tags_string != "" ? {
    for item in split(",", local.tags_string) :
    split("=", item)[0] => split("=", item)[1]
  } : {}
  additional_node_groups  = try(jsondecode(var.additional_node_groups_config), jsondecode(base64decode(var.additional_node_groups_config)), [])
  additional_build_groups = try(jsondecode(var.additional_build_groups_config), jsondecode(base64decode(var.additional_build_groups_config)), [])
}

data "azurerm_client_config" "current" {}

resource "azurerm_resource_group" "rack" {
  name     = local.name
  location = var.region
  tags     = local.tags
}

module "cluster" {
  source = "../../cluster/azure"

  providers = {
    azurerm = azurerm
  }

  additional_node_groups              = local.additional_node_groups
  additional_build_groups             = local.additional_build_groups
  azure_files_enable                  = var.azure_files_enable
  k8s_version                         = var.k8s_version
  k8s_version_pin                     = var.k8s_version_pin
  max_on_demand_count                 = var.max_on_demand_count
  min_on_demand_count                 = var.min_on_demand_count
  name                                = local.name
  node_disk                           = var.node_disk
  node_os_maintenance_window          = var.node_os_maintenance_window
  node_type                           = var.node_type
  nvidia_device_plugin_enable         = var.nvidia_device_plugin_enable
  nvidia_device_time_slicing_replicas = var.nvidia_device_time_slicing_replicas
  terraform_update_timeout            = var.terraform_update_timeout
  resource_group                      = azurerm_resource_group.rack.id
  resource_group_name                 = azurerm_resource_group.rack.name
  resource_group_location             = azurerm_resource_group.rack.location
}

module "rack" {
  source = "../../rack/azure"

  providers = {
    azurerm    = azurerm
    kubernetes = kubernetes
  }

  app_rack_url_disable                 = var.app_rack_url_disable
  build_registry_scope                 = var.build_registry_scope
  cluster                              = module.cluster.id
  azure_files_enable                   = module.cluster.azure_files_enable
  cost_tracking_enable                 = var.cost_tracking_enable
  cost_tracking_history_days           = var.cost_tracking_history_days
  docker_hub_username                  = var.docker_hub_username
  docker_hub_password                  = var.docker_hub_password
  elasticsearch_disk                   = var.elasticsearch_disk
  high_availability                    = var.high_availability
  idle_timeout                         = var.idle_timeout
  image                                = var.image
  name                                 = local.name
  nginx_additional_config              = var.nginx_additional_config
  nginx_image                          = var.nginx_image
  pdb_default_min_available_percentage = var.pdb_default_min_available_percentage
  pod_security_mode                    = var.pod_security_mode
  pod_security_standard                = var.pod_security_standard
  rack_name                            = local.rack_name
  region                               = var.region
  release                              = local.release
  resource_group                       = azurerm_resource_group.rack.id
  resource_group_name                  = azurerm_resource_group.rack.name
  resource_group_location              = azurerm_resource_group.rack.location
  ssl_ciphers                          = var.ssl_ciphers
  ssl_protocols                        = var.ssl_protocols
  fluentd_memory                       = var.fluentd_memory
  router_log_redact_params             = var.router_log_redact_params
  router_migration                     = var.router_migration
  router_type                          = var.router_type
  router_user_snippets_disable         = var.router_user_snippets_disable
  syslog                               = var.syslog
  syslog_tls_verify                    = var.syslog_tls_verify
  tags                                 = local.tags
  telemetry                            = var.telemetry
  telemetry_map                        = local.telemetry_map
  telemetry_default_map                = local.telemetry_default_map
  webhook_signing_key                  = var.webhook_signing_key
  whitelist                            = [for c in split(",", var.whitelist) : cidrsubnet(c, 0, 0)]
  workspace                            = module.cluster.workspace
}
