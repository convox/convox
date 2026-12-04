variable "docker_hub_authentication" {
  type = string
}

variable "high_availability" {
  default = true
}

variable "image" {
  type = string
}

variable "karpenter_enabled" {
  type    = bool
  default = false
}

variable "seccomp_default_enabled" {
  type    = bool
  default = false
}

variable "system_readonly_rootfs_enabled" {
  type    = bool
  default = false
}

variable "internal_router" {
  type    = bool
  default = false
}

variable "proxy_protocol" {
  type    = bool
  default = false
}

variable "namespace" {
  type = string
}

variable "rack" {
  type = string
}

variable "release" {
  type = string
}
