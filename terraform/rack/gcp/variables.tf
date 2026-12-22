variable "app_rack_url_disable" {
  type    = bool
  default = false
}

variable "build_registry_scope" {
  type    = string
  default = "rack"
}

variable "buildkit_enabled" {
  default = false
}

variable "cluster" {
  type = string
}

variable "cost_tracking_enable" {
  default = false
  type    = bool
}

variable "cost_tracking_history_days" {
  default = 62
  type    = number
}

variable "elasticsearch_disk" {
  type    = string
  default = "5Gi"
}

variable "filestore_enable" {
  type    = bool
  default = false
}

variable "fluentd_memory" {
  type    = string
  default = "200Mi"
}

variable "docker_hub_username" {
  default = ""
}

variable "docker_hub_password" {
  default = ""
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

variable "network" {
  type = string
}

variable "node_type" {
  default = "n1-standard-1"
}

variable "nodes_account" {
  type = string
}

variable "nginx_additional_config" {
  description = "Comma-separated key=value pairs (e.g., 'key1=value1,key2=value2')"
  type        = string
  default     = ""
}

variable "project_id" {
  type = string
}

variable "region" {
  default = "us-east1"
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

variable "router_log_redact_params" {
  type    = string
  default = ""
}

variable "router_migration" {
  type    = string
  default = "auto"
}

variable "router_type" {
  type    = string
  default = "nginx"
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

variable "telemetry" {
  type = bool
}

variable "telemetry_map" {
  type = any
}

variable "telemetry_default_map" {
  type = any
}

variable "webhook_signing_key" {
  type    = string
  default = ""
}

variable "whitelist" {
  default = ["0.0.0.0/0"]
}
