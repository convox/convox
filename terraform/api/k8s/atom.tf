resource "kubernetes_cluster_role" "atom" {
  metadata {
    name = "atom"
  }

  rule {
    api_groups = ["*"]
    resources  = ["*"]
    verbs      = ["*"]
  }
}

resource "kubernetes_cluster_role_binding" "atom" {
  metadata {
    name = "atom"
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = "atom"
  }

  subject {
    kind      = "ServiceAccount"
    name      = "atom"
    namespace = var.namespace
  }
}

resource "kubernetes_service_account" "atom" {
  metadata {
    namespace = var.namespace
    name      = "atom"
  }
}

resource "kubernetes_deployment" "atom" {
  metadata {
    namespace = var.namespace
    name      = "atom"

    labels = {
      app     = "system"
      name    = "atom"
      rack    = var.rack
      service = "atom"
      system  = "convox"
      type    = "service"
    }
  }

  spec {
    revision_history_limit = 0

    selector {
      match_labels = {
        name    = "atom"
        service = "atom"
        system  = "convox"
        type    = "service"
      }
    }

    strategy {
      type = "RollingUpdate"

      rolling_update {
        max_surge       = 1
        max_unavailable = 0
      }
    }

    template {
      metadata {
        annotations = {
          # empty placeholder: Terraform 0.13 applies ignore_changes only to keys in the config
          "convox.com/triggered-reschedule-for-node" = ""
        }

        labels = {
          app     = "system"
          name    = "atom"
          rack    = var.rack
          service = "atom"
          system  = "convox"
          type    = "service"
        }
      }

      spec {
        automount_service_account_token = true
        share_process_namespace         = true
        service_account_name            = "atom"
        priority_class_name             = var.set_priority_class ? "system-cluster-critical" : null
        node_selector                   = var.karpenter_enabled ? { "convox.io/system-node" = "true" } : {}

        dynamic "toleration" {
          for_each = var.karpenter_enabled ? [1] : []
          content {
            key      = "convox.io/system-node"
            operator = "Equal"
            value    = "true"
            effect   = "NoSchedule"
          }
        }

        dynamic "security_context" {
          for_each = var.seccomp_default_enabled ? [1] : []
          content {
            seccomp_profile {
              type = "RuntimeDefault"
            }
          }
        }

        dynamic "image_pull_secrets" {
          for_each = var.docker_hub_authentication != "NULL" ? [var.docker_hub_authentication] : []
          content {
            name = var.docker_hub_authentication
          }
        }

        container {
          name              = "system"
          args              = ["atom"]
          image             = "${var.image}:${var.release}"
          image_pull_policy = "IfNotPresent"

          dynamic "security_context" {
            for_each = var.system_readonly_rootfs_enabled ? [1] : []
            content {
              read_only_root_filesystem = true
            }
          }

          dynamic "env" {
            for_each = var.system_readonly_rootfs_enabled ? [1] : []
            content {
              name  = "HOME"
              value = "/tmp"
            }
          }

          dynamic "volume_mount" {
            for_each = var.system_readonly_rootfs_enabled ? { "tmp-dir" = "/tmp" } : {}
            content {
              name       = volume_mount.key
              mount_path = volume_mount.value
            }
          }

          resources {
            requests = {
              cpu    = "32m"
              memory = "32Mi"
            }
          }
        }

        dynamic "volume" {
          for_each = var.system_readonly_rootfs_enabled ? { "tmp-dir" = "/tmp" } : {}
          content {
            name = volume.key
            empty_dir {}
          }
        }
      }
    }
  }
  depends_on = [kubernetes_resource_quota.gcp-critical-pods]

  lifecycle {
    ignore_changes = [spec[0].template[0].metadata[0].annotations["convox.com/triggered-reschedule-for-node"]]
  }
}
