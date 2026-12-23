provider "kubernetes" {
  host                   = azurerm_kubernetes_cluster.rack.kube_config[0].host
  client_certificate     = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].client_certificate)
  client_key             = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].client_key)
  cluster_ca_certificate = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].cluster_ca_certificate)
}

provider "helm" {
  kubernetes {
    host                   = azurerm_kubernetes_cluster.rack.kube_config[0].host
    client_certificate     = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].client_certificate)
    client_key             = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].client_key)
    cluster_ca_certificate = base64decode(azurerm_kubernetes_cluster.rack.kube_config[0].cluster_ca_certificate)
  }
}

data "azurerm_kubernetes_service_versions" "available" {
  location       = var.region
  version_prefix = "${var.k8s_version}."
}

resource "random_string" "suffix" {
  length  = 6
  special = false
  upper   = false
}

resource "azurerm_log_analytics_workspace" "rack" {
  name                = "${var.name}-${random_string.suffix.result}"
  location            = var.resource_group_location
  resource_group_name = var.resource_group_name
  sku                 = "PerGB2018"
  retention_in_days   = 30

  tags = {
    resource_group_id = var.resource_group
  }
}

resource "azurerm_kubernetes_cluster" "rack" {
  depends_on = [azurerm_role_assignment.cluster-contributor]

  name                = var.name
  location            = var.resource_group_location
  resource_group_name = var.resource_group_name
  dns_prefix          = var.name
  kubernetes_version  = data.azurerm_kubernetes_service_versions.available.latest_version
  oidc_issuer_enabled = true

  default_node_pool {
    auto_scaling_enabled        = true
    name                        = "default"
    temporary_name_for_rotation = "defaulttemp"
    min_count                   = var.min_on_demand_count
    max_count                   = var.max_on_demand_count
    node_count                  = var.min_on_demand_count
    vm_size                     = var.node_type
    os_disk_size_gb             = var.node_disk
    orchestrator_version        = data.azurerm_kubernetes_service_versions.available.latest_version
  }

  dynamic "maintenance_window_node_os" {
    for_each = var.node_os_maintenance_window == "" ? [] : [regex("^([A-Za-z]+) ((?:[01][0-9]|2[0-3]):[0-5][0-9]) ([0-9]+)h$", var.node_os_maintenance_window)]
    content {
      frequency   = "Weekly"
      interval    = 1
      day_of_week = maintenance_window_node_os.value[0]
      start_time  = maintenance_window_node_os.value[1]
      utc_offset  = "+00:00"
      duration    = tonumber(maintenance_window_node_os.value[2])
    }
  }

  service_principal {
    client_id     = azuread_service_principal.cluster.client_id
    client_secret = azuread_service_principal_password.cluster.value
  }

  timeouts {
    update = var.terraform_update_timeout
  }

  lifecycle {
    ignore_changes = [default_node_pool[0].node_count, default_node_pool[0].upgrade_settings]
  }
}

# resource "local_file" "kubeconfig" {
#   depends_on = [
#     azurerm_kubernetes_cluster.rack,
#   ]

#   filename = pathexpand("~/.kube/config.azure.${var.name}")
#   content = templatefile("${path.module}/kubeconfig.tpl", {
#     ca                 = azurerm_kubernetes_cluster.rack.kube_config[0].cluster_ca_certificate
#     endpoint           = azurerm_kubernetes_cluster.rack.kube_config[0].host
#     client_certificate = azurerm_kubernetes_cluster.rack.kube_config[0].client_certificate
#     client_key         = azurerm_kubernetes_cluster.rack.kube_config[0].client_key
#   })

#   lifecycle {
#     ignore_changes = [content]
#   }
# }
