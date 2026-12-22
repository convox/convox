locals {
  tags = {
    System = "convox"
    Rack   = var.name
  }
}

module "elasticsearch" {
  source = "../../elasticsearch/k8s"

  providers = {
    kubernetes = kubernetes
  }

  namespace = var.namespace
}

module "fluentd" {
  source = "../../fluentd/elasticsearch"

  providers = {
    kubernetes = kubernetes
  }

  cluster                  = var.name
  elasticsearch            = module.elasticsearch.host
  fluentd_memory           = var.fluentd_memory
  namespace                = var.namespace
  rack                     = var.name
  router_log_redact_params = var.router_log_redact_params
  syslog                   = var.syslog
  syslog_tls_verify        = var.syslog_tls_verify
}

module "k8s" {
  source = "../k8s"

  providers = {
    kubernetes = kubernetes
  }

  docker_hub_authentication = var.docker_hub_authentication
  domain                    = var.domain
  image                     = var.image
  namespace                 = var.namespace
  rack                      = var.name
  release                   = var.release
  resolver                  = var.resolver
  webhook_signing_key       = var.webhook_signing_key

  annotations = {
    "cert-manager.io/cluster-issuer" = "self-signed"
  }

  env = {
    APP_RACK_URL_DISABLE         = var.app_rack_url_disable
    BUILD_REGISTRY_SCOPE         = var.build_registry_scope
    CERT_MANAGER                 = "true"
    ELASTIC_URL                  = module.elasticsearch.url
    ELASTICSEARCH_DISK           = var.elasticsearch_disk
    POD_SECURITY_MODE            = var.pod_security_mode
    POD_SECURITY_STANDARD        = var.pod_security_standard
    PROVIDER                     = "metal"
    REGISTRY                     = "registry.${var.domain}"
    RESOLVER                     = var.resolver
    ROUTER                       = var.router
    ROUTER_USER_SNIPPETS_DISABLE = var.router_user_snippets_disable
    SECRET                       = var.secret
  }

  volumes = {
    storage = "/var/storage"
  }
}
