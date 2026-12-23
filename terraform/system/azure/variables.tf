variable "additional_build_groups_config" {
  type    = string
  default = ""
}

variable "additional_node_groups_config" {
  type    = string
  default = ""
}

variable "app_rack_url_disable" {
  type    = bool
  default = false
}

variable "build_registry_scope" {
  type    = string
  default = "rack"
}

variable "cert_duration" {
  default = "2160h"
  type    = string
}

variable "cost_tracking_enable" {
  default = false
  type    = bool
}

variable "cost_tracking_history_days" {
  default = 62
  type    = number
}

variable "docker_hub_username" {
  default = ""
}

variable "docker_hub_password" {
  default = ""
}

variable "elasticsearch_disk" {
  type    = string
  default = "5Gi"
}

variable "image" {
  default = "convox/convox"
}

variable "k8s_version" {
  type    = string
  default = "1.36"
}

variable "k8s_version_pin" {
  type    = string
  default = ""
}

variable "name" {
  type = string
}

variable "rack_name" {
  default = ""
  type    = string
}

variable "max_on_demand_count" {
  type    = number
  default = 100
}

variable "min_on_demand_count" {
  type    = number
  default = 3
}

variable "node_disk" {
  type    = number
  default = 30
}

variable "node_os_maintenance_window" {
  type    = string
  default = ""
}

variable "node_type" {
  default = "Standard_D2_v3"
}

variable "terraform_update_timeout" {
  type    = string
  default = "2h"
}

variable "region" {
  default = "eastus"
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
  default = ""
}

variable "settings" {
  default = ""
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
  type    = bool
  default = false
}

variable "nvidia_device_plugin_enable" {
  default = false
  type    = bool
}

variable "high_availability" {
  default = true
  type    = bool
}

variable "idle_timeout" {
  default = 4
  type    = number
}

variable "nvidia_device_time_slicing_replicas" {
  type    = number
  default = 0
}

variable "nginx_additional_config" {
  default = ""
  type    = string
}

variable "nginx_image" {
  default = ""
  type    = string
}

variable "pdb_default_min_available_percentage" {
  default = "50"
  type    = string
}

variable "ssl_ciphers" {
  default = ""
  type    = string
}

variable "ssl_protocols" {
  default = ""
  type    = string
}

variable "tags" {
  default = ""
  type    = string
}

variable "fluentd_memory" {
  type    = string
  default = "200Mi"
}

variable "azure_files_enable" {
  default = false
  type    = bool
}

variable "webhook_signing_key" {
  type        = string
  default     = ""
  description = "Optional HMAC-SHA256 key(s) for signing outbound webhook payloads. Hex-encoded; comma-separated for rotation (max 2). When set, emits Convox-Signature header. Empty preserves 3.24.5 behavior (unsigned)."
}

variable "whitelist" {
  default = "0.0.0.0/0"
}
