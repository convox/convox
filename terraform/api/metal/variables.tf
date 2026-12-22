variable "app_rack_url_disable" {
  type    = bool
  default = false
}

variable "build_registry_scope" {
  type    = string
  default = "rack"
}

variable "docker_hub_authentication" {
  type = string
}

variable "domain" {
  type = string
}

variable "elasticsearch_disk" {
  type    = string
  default = "5Gi"
}

variable "fluentd_memory" {
  type    = string
  default = "200Mi"
}

variable "image" {
  type = string
}

variable "name" {
  type = string
}

variable "rack_name" {
  default = ""
  type    = string
}

variable "namespace" {
  type = string
}

variable "pod_security_standard" {
  type    = string
  default = ""
}

variable "pod_security_mode" {
  type    = string
  default = "warn"
}

variable "release" {
  type = string
}

variable "resolver" {
  type = string
}

variable "router" {
  type = string
}

variable "secret" {
  type = string
}

variable "router_log_redact_params" {
  type    = string
  default = ""
}

variable "router_user_snippets_disable" {
  type    = bool
  default = false
}

variable "syslog" {
  default = ""
}

variable "syslog_tls_verify" {
  type    = bool
  default = true
}

variable "webhook_signing_key" {
  type    = string
  default = ""
}
