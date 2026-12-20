locals {
  tags = merge(var.tags, {
    System = "convox"
    Rack   = var.name
  })
}

module "nginx" {
  source = "../nginx"

  providers = {
    kubernetes = kubernetes
  }

  cloud_provider            = "azure"
  docker_hub_authentication = var.docker_hub_authentication
  namespace                 = var.namespace
  nginx_image               = var.nginx_image
  nginx_additional_config   = var.nginx_additional_config
  rack                      = var.name
  replicas_max              = var.high_availability ? 10 : 1
  replicas_min              = var.high_availability ? 2 : 1
  router_migration          = var.router_migration
  router_type               = var.router_type
  ssl_ciphers               = var.ssl_ciphers
  ssl_protocols             = var.ssl_protocols
}

resource "kubernetes_service" "router" {
  metadata {
    namespace = var.namespace
    name      = "router"

    annotations = {
      "service.beta.kubernetes.io/azure-load-balancer-tcp-idle-timeout" = "${var.idle_timeout}"
    }
  }

  spec {
    type = "LoadBalancer"

    load_balancer_source_ranges = var.whitelist

    port {
      name        = "http"
      port        = 80
      protocol    = "TCP"
      target_port = 80
    }

    port {
      name        = "https"
      port        = 443
      protocol    = "TCP"
      target_port = 443
    }

    selector = module.nginx.selector
  }

  lifecycle {
    ignore_changes = [spec[0].selector, spec[0].port[0].target_port, spec[0].port[1].target_port]
  }
}

data "http" "alias" {
  url = "https://alias.convox.com/alias/${length(kubernetes_service.router.status.0.load_balancer.0.ingress) > 0 ? kubernetes_service.router.status.0.load_balancer.0.ingress.0.ip : ""}"
}
