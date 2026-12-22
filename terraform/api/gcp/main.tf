data "google_client_config" "current" {}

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

  cluster                  = var.cluster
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

  buildkit_enabled           = var.buildkit_enabled
  cost_tracking_enable       = var.cost_tracking_enable
  cost_tracking_history_days = var.cost_tracking_history_days
  docker_hub_authentication  = var.docker_hub_authentication
  domain                     = var.domain
  image                      = var.image
  namespace                  = var.namespace
  rack                       = var.name
  rack_name                  = var.rack_name
  release                    = var.release
  resolver                   = var.resolver
  webhook_signing_key        = var.webhook_signing_key


  annotations = {
    "cert-manager.io/cluster-issuer"   = "letsencrypt"
    "cloud.google.com/service-account" = google_service_account.api.email
    "iam.gke.io/gcp-service-account"   = google_service_account.api.email
  }

  env = {
    APP_RACK_URL_DISABLE         = var.app_rack_url_disable
    BUILD_REGISTRY_SCOPE         = var.build_registry_scope
    BUCKET                       = google_storage_bucket.storage.name
    CERT_MANAGER                 = "true"
    ELASTIC_URL                  = module.elasticsearch.url
    ELASTICSEARCH_DISK           = var.elasticsearch_disk
    FILESTORE_ENABLED            = tostring(var.filestore_enable)
    KEY                          = google_service_account_key.api.private_key
    PROJECT                      = data.google_client_config.current.project,
    POD_SECURITY_MODE            = var.pod_security_mode
    POD_SECURITY_STANDARD        = var.pod_security_standard
    PROVIDER                     = "gcp"
    REGION                       = data.google_client_config.current.region
    REGISTRY                     = "${var.region}-docker.pkg.dev/${var.project_id}/${var.name}"
    RESOLVER                     = var.resolver
    ROUTER                       = var.router
    ROUTER_USER_SNIPPETS_DISABLE = var.router_user_snippets_disable
    SOCKET                       = "/var/run/docker.sock"
  }
}
