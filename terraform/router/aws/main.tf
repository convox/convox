locals {
  tags = merge(var.tags, {
    System = "convox"
    Rack   = var.name
  })

  additional_config_str = try(base64decode(var.nginx_additional_config), var.nginx_additional_config)
  additional_config_map = local.additional_config_str != "" ? {
    for item in split(",", local.additional_config_str) :
    split("=", item)[0] => split("=", item)[1]
  } : {}

  nlb_security_group = trimspace(var.nlb_security_group)
  nlb_security_group_annotation = local.nlb_security_group == "" ? {} : {
    "service.beta.kubernetes.io/aws-load-balancer-security-groups" = local.nlb_security_group
  }

  lb_names = {
    router          = "router-${var.name}"
    router_internal = "router-internal-${var.name}"
    router_extra    = "router-extra-${var.name}"
  }
  lb_name_annotations = {
    for k, v in local.lb_names : k => length(v) <= 32 ? { "service.beta.kubernetes.io/aws-load-balancer-name" = v } : {}
  }

  envoy_selector = {
    "app.kubernetes.io/component" = "envoy"
    "app.kubernetes.io/instance"  = "contour"
    "app.kubernetes.io/name"      = "contour"
  }
  envoy_selector_internal = {
    "app.kubernetes.io/component" = "envoy"
    "app.kubernetes.io/instance"  = "contour-internal"
    "app.kubernetes.io/name"      = "contour"
  }
  router_selector          = var.router_type == "contour" ? local.envoy_selector : module.nginx.selector
  router_selector_internal = var.router_type == "contour" ? local.envoy_selector_internal : module.nginx.selector-internal
}

data "aws_region" "current" {
}

module "nginx" {
  source = "../nginx"

  providers = {
    kubernetes = kubernetes
  }

  cloud_provider            = "aws"
  cluster_helm_ids          = var.cluster_helm_ids
  docker_hub_authentication = var.docker_hub_authentication
  karpenter_enabled         = var.karpenter_enabled
  internal_router           = var.internal_router
  namespace                 = var.namespace
  nginx_image               = var.nginx_image
  nginx_additional_config   = var.nginx_additional_config
  proxy_protocol            = var.proxy_protocol
  rack                      = var.name
  replicas_max              = var.high_availability ? 10 : 1
  replicas_min              = var.high_availability ? 2 : 1
  router_migration          = var.router_migration
  router_type               = var.router_type
  ssl_ciphers               = var.ssl_ciphers
  ssl_protocols             = var.ssl_protocols
}

resource "kubernetes_config_map" "nginx-configuration" {
  metadata {
    namespace = var.namespace
    name      = "nginx-configuration"
  }

  data = merge(
    {
      "proxy-body-size"           = "0"
      "use-proxy-protocol"        = var.proxy_protocol ? "true" : "false"
      "log-format-upstream"       = file("${path.module}/log-format.txt")
      "ssl-ciphers"               = var.ssl_ciphers == "" ? null : var.ssl_ciphers
      "ssl-protocols"             = var.ssl_protocols == "" ? null : var.ssl_protocols
      "allow-snippet-annotations" = "true"
      "annotations-risk-level"    = "Critical"
      "worker-shutdown-timeout"   = "540s"
    },
    {
      # with use-proxy-protocol and use-forwarded-headers, ingress-nginx 1.13+ renders "real_ip_header proxy_protocol"
      "forwarded-for-proxy-protocol-header" = "proxy_protocol"
    },
    local.additional_config_map,
  )

  depends_on = [
    null_resource.set_proxy_protocol
  ]
}

resource "kubernetes_config_map" "nginx-internal-configuration" {
  metadata {
    namespace = var.namespace
    name      = "nginx-internal-configuration"
  }

  data = {
    "proxy-body-size"           = "0"
    "ssl-ciphers"               = var.ssl_ciphers == "" ? null : var.ssl_ciphers
    "ssl-protocols"             = var.ssl_protocols == "" ? null : var.ssl_protocols
    "allow-snippet-annotations" = "true"
    "annotations-risk-level"    = "Critical"
    "worker-shutdown-timeout"   = "540s"
  }
}

resource "null_resource" "set_proxy_protocol" {

  count = kubernetes_service.router.spec[0].load_balancer_class == "service.k8s.aws/nlb" ? 0 : 1

  triggers = {
    proxy_protocol = var.proxy_protocol
  }

  provisioner "local-exec" {
    command = "sh ${path.module}/proxy-protocol.sh ${var.name} ${var.proxy_protocol} ${data.aws_region.current.name}"
  }

  depends_on = [
    kubernetes_service.router
  ]
}

resource "null_resource" "set_preserve_client_ip_false" {
  count = var.internal_router ? (kubernetes_service.router-internal[0].spec[0].load_balancer_class == "service.k8s.aws/nlb" ? 0 : 1) : 0

  provisioner "local-exec" {
    command = "sh ${path.module}/preserve-client-ip.sh ${var.name} ${data.aws_region.current.name}"
  }

  depends_on = [
    kubernetes_service.router-internal
  ]
}

resource "kubernetes_service" "router_extra" {
  count = var.deploy_extra_nlb ? 1 : 0

  metadata {
    namespace = var.namespace
    name      = "router-extra"

    annotations = merge({
      "service.beta.kubernetes.io/aws-load-balancer-connection-idle-timeout"             = "${var.idle_timeout}"
      "service.beta.kubernetes.io/aws-load-balancer-type"                                = "nlb"
      "service.beta.kubernetes.io/aws-load-balancer-additional-resource-tags"            = join(",", [for key, value in local.tags : "${key}=${value}"])
      "service.beta.kubernetes.io/aws-load-balancer-scheme"                              = "internet-facing"
      "service.beta.kubernetes.io/aws-load-balancer-manage-backend-security-group-rules" = "true"
      "service.beta.kubernetes.io/aws-load-balancer-target-group-attributes"             = var.proxy_protocol ? "proxy_protocol_v2.enabled=true" : "proxy_protocol_v2.enabled=false"
      "convox.io/dependency"                                                             = var.lbc_helm_id
    }, local.nlb_security_group_annotation, local.lb_name_annotations["router_extra"])
  }

  spec {
    external_traffic_policy = var.router_type == "contour" && !var.proxy_protocol ? "Local" : "Cluster"
    type                    = "LoadBalancer"

    load_balancer_source_ranges = var.whitelist

    port {
      name        = "http"
      port        = 80
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8080 : 80
    }

    port {
      name        = "https"
      port        = 443
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8443 : 443
    }

    selector = local.router_selector

    load_balancer_class = "service.k8s.aws/nlb"
  }

  depends_on = [helm_release.contour]

  lifecycle {
    ignore_changes = [spec[0].load_balancer_class, spec[0].selector, spec[0].port[0].target_port, spec[0].port[1].target_port]
  }
}


resource "kubernetes_service" "router" {
  metadata {
    namespace = var.namespace
    name      = "router"

    annotations = merge({
      "service.beta.kubernetes.io/aws-load-balancer-connection-idle-timeout"             = "${var.idle_timeout}"
      "service.beta.kubernetes.io/aws-load-balancer-type"                                = "nlb"
      "service.beta.kubernetes.io/aws-load-balancer-additional-resource-tags"            = join(",", [for key, value in local.tags : "${key}=${value}"])
      "service.beta.kubernetes.io/aws-load-balancer-scheme"                              = "internet-facing"
      "service.beta.kubernetes.io/aws-load-balancer-manage-backend-security-group-rules" = "true"
      "service.beta.kubernetes.io/aws-load-balancer-target-group-attributes"             = var.proxy_protocol ? "proxy_protocol_v2.enabled=true" : "proxy_protocol_v2.enabled=false"
      "convox.io/dependency"                                                             = var.lbc_helm_id
    }, local.nlb_security_group_annotation, local.lb_name_annotations["router"])
  }

  spec {
    external_traffic_policy = var.router_type == "contour" && !var.proxy_protocol ? "Local" : "Cluster"
    type                    = "LoadBalancer"

    load_balancer_source_ranges = var.whitelist

    port {
      name        = "http"
      port        = 80
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8080 : 80
    }

    port {
      name        = "https"
      port        = 443
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8443 : 443
    }

    selector = local.router_selector

    load_balancer_class = "service.k8s.aws/nlb"
  }

  depends_on = [helm_release.contour]

  lifecycle {
    ignore_changes = [spec[0].load_balancer_class, spec[0].selector, spec[0].port[0].target_port, spec[0].port[1].target_port]
  }
}

data "http" "alias" {
  url = "https://alias.convox.com/alias/${length(kubernetes_service.router.status.0.load_balancer.0.ingress) > 0 ? kubernetes_service.router.status.0.load_balancer.0.ingress.0.hostname : ""}"
}

resource "kubernetes_service" "router-internal" {
  count = var.internal_router ? 1 : 0
  metadata {
    namespace = var.namespace
    name      = "router-internal"

    annotations = merge({
      "service.beta.kubernetes.io/aws-load-balancer-connection-idle-timeout"             = "${var.idle_timeout}"
      "service.beta.kubernetes.io/aws-load-balancer-type"                                = "nlb"
      "service.beta.kubernetes.io/aws-load-balancer-additional-resource-tags"            = join(",", [for key, value in local.tags : "${key}=${value}"])
      "service.beta.kubernetes.io/aws-load-balancer-internal"                            = "true"
      "service.beta.kubernetes.io/aws-load-balancer-scheme"                              = "internal"
      "service.beta.kubernetes.io/aws-load-balancer-manage-backend-security-group-rules" = "true"
      "service.beta.kubernetes.io/aws-load-balancer-target-group-attributes"             = "preserve_client_ip.enabled=false"
      "convox.io/dependency"                                                             = var.lbc_helm_id
    }, local.lb_name_annotations["router_internal"])
  }

  spec {
    external_traffic_policy = "Cluster"
    type                    = "LoadBalancer"

    port {
      name        = "http"
      port        = 80
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8080 : 80
    }

    port {
      name        = "https"
      port        = 443
      protocol    = "TCP"
      target_port = var.router_type == "contour" ? 8443 : 443
    }

    selector = local.router_selector_internal

    load_balancer_class = "service.k8s.aws/nlb"
  }

  depends_on = [helm_release.contour, helm_release.contour_internal]

  lifecycle {
    ignore_changes = [spec[0].load_balancer_class, spec[0].selector, spec[0].port[0].target_port, spec[0].port[1].target_port]
  }
}

data "http" "alias-internal" {
  count = var.internal_router ? 1 : 0
  url   = "https://alias.convox.com/alias/${length(kubernetes_service.router-internal[0].status.0.load_balancer.0.ingress) > 0 ? kubernetes_service.router-internal[0].status.0.load_balancer.0.ingress.0.hostname : ""}"
}
