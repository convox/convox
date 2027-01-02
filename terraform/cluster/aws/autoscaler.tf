data "aws_iam_policy_document" "assume_autoscaler" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    effect  = "Allow"

    condition {
      test     = "StringEquals"
      variable = local.oidc_sub
      values   = ["system:serviceaccount:kube-system:cluster-autoscaler"]
    }

    principals {
      identifiers = [aws_iam_openid_connect_provider.cluster.arn]
      type        = "Federated"
    }
  }
}

resource "aws_iam_role" "autoscaler" {
  name               = "${var.name}-autoscaler"
  assume_role_policy = data.aws_iam_policy_document.assume_autoscaler.json
  path               = "/convox/"
  tags               = local.tags
}

data "aws_iam_policy_document" "autoscale" {
  statement {
    actions = [
      "autoscaling:DescribeAutoScalingGroups",
      "autoscaling:DescribeAutoScalingInstances",
      "autoscaling:DescribeLaunchConfigurations",
      "autoscaling:DescribeTags",
      "autoscaling:DescribeScalingActivities",
      "autoscaling:SetDesiredCapacity",
      "autoscaling:TerminateInstanceInAutoScalingGroup",
      "ec2:DescribeLaunchTemplateVersions",
      "ec2:DescribeInstanceTypes",
      "ec2:DescribeImages",
      "ec2:GetInstanceTypesFromInstanceRequirements",
      "eks:DescribeNodegroup"
    ]
    effect    = "Allow"
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "autoscaler_autoscale" {
  name   = "autoscale"
  role   = aws_iam_role.autoscaler.name
  policy = data.aws_iam_policy_document.autoscale.json
}

locals {
  autoscaler_labels = {
    "k8s-addon" : "cluster-autoscaler.addons.k8s.io",
    "k8s-app" : "cluster-autoscaler",
  }

  # Build --nodes flags for each additional node group ASG (used in Karpenter mode)
  cas_additional_nodes_args = [
    for key, ng in { for g in local.additional_node_groups_with_defaults : g.id => aws_eks_node_group.cluster_additional[g.id] } :
    "--nodes=${ng.scaling_config[0].min_size}:${ng.scaling_config[0].max_size}:${ng.resources[0].autoscaling_groups[0].name}"
  ]

  # Karpenter mode: system node groups only grow and the build group only shrinks;
  # cas_scale_down_tags restores default removal on the build and additional groups
  cas_karpenter_args = concat(
    [
      for ng in aws_eks_node_group.cluster :
      "--nodes=${ng.scaling_config[0].min_size}:${ng.scaling_config[0].max_size}:${ng.resources[0].autoscaling_groups[0].name}"
    ],
    var.build_node_enabled ? ["--nodes=0:0:${aws_eks_node_group.cluster-build[0].resources[0].autoscaling_groups[0].name}"] : [],
    local.cas_additional_nodes_args,
    [
      "--scale-down-unneeded-time=87600h",
      "--scale-down-unready-time=87600h",
      "--max-bulk-soft-taint-count=0",
      "--new-pod-scale-up-delay=60s",
    ]
  )

  cas_scale_down_tags = var.karpenter_enabled ? {
    "k8s.io/cluster-autoscaler/node-template/autoscaling-options/scaledownunneededtime" = "10m"
    "k8s.io/cluster-autoscaler/node-template/autoscaling-options/scaledownunreadytime"  = "20m"
  } : {}

  # Base CAS flags (shared between all modes)
  cas_base_args = [
    "./cluster-autoscaler",
    "--v=4",
    "--stderrthreshold=info",
    "--cloud-provider=aws",
    "--skip-nodes-with-local-storage=false",
    "--expander=least-waste",
  ]

  # Tail CAS flags (shared between all modes)
  cas_tail_args = concat([
    "--skip-nodes-with-system-pods=false",
    "--max-pod-eviction-time=5m",
    "--emit-per-nodegroup-metrics",
    ],
    # Omitted at the CAS default of 50 so existing racks keep an unchanged Deployment.
    var.scale_down_utilization_percentage != 50 ? ["--scale-down-utilization-threshold=${format("%.2f", var.scale_down_utilization_percentage / 100)}"] : [],
  )

  # Mode-specific discovery/targeting flag
  cas_discovery_args = var.karpenter_enabled ? (
    # Karpenter mode: explicit ASG targeting
    local.cas_karpenter_args
    ) : (
    # CAS mode: auto-discovery (current behavior)
    [
      "--node-group-auto-discovery=asg:tag=k8s.io/cluster-autoscaler/enabled,k8s.io/cluster-autoscaler/${aws_eks_cluster.cluster.name}",
      "--balance-similar-node-groups",
      "--balancing-ignore-label=eks.amazonaws.com/nodegroup-image",
      "--balancing-ignore-label=eks.amazonaws.com/sourceLaunchTemplateVersion",
      "--balancing-ignore-label=node.kubernetes.io/instance-type",
      "--balancing-ignore-label=beta.kubernetes.io/instance-type",
    ]
  )

  # Full CAS command
  cas_command = concat(local.cas_base_args, local.cas_discovery_args, local.cas_tail_args)
}

resource "kubernetes_service_account" "autoscaler" {
  depends_on = [
    null_resource.wait_eks_addons
  ]
  metadata {
    name      = "cluster-autoscaler"
    namespace = "kube-system"
    labels    = local.autoscaler_labels

    annotations = {
      "eks.amazonaws.com/role-arn" : aws_iam_role.autoscaler.arn,
    }
  }
}

resource "kubernetes_cluster_role" "autoscaler" {
  depends_on = [
    null_resource.wait_eks_addons
  ]
  metadata {
    name   = "cluster-autoscaler"
    labels = local.autoscaler_labels
  }

  rule {
    api_groups = [""]
    resources  = ["events", "endpoints"]
    verbs      = ["create", "patch"]
  }

  rule {
    api_groups = [""]
    resources  = ["pods/eviction"]
    verbs      = ["create"]
  }

  rule {
    api_groups = [""]
    resources  = ["pods/status"]
    verbs      = ["update"]
  }

  rule {
    api_groups     = [""]
    resources      = ["endpoints"]
    resource_names = ["cluster-autoscaler"]
    verbs          = ["get", "update"]
  }

  rule {
    api_groups = [""]
    resources  = ["nodes"]
    verbs      = ["watch", "list", "get", "create", "delete", "update"]
  }

  rule {
    api_groups = [""]
    resources  = ["namespaces", "pods", "services", "replicationcontrollers", "persistentvolumeclaims", "persistentvolumes"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["batch"]
    resources  = ["jobs", "cronjobs"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["batch", "extensions"]
    resources  = ["jobs"]
    verbs      = ["watch", "list", "get", "patch"]
  }

  rule {
    api_groups = ["extensions"]
    resources  = ["replicasets", "daemonsets"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["policy"]
    resources  = ["poddisruptionbudgets"]
    verbs      = ["watch", "list"]
  }

  rule {
    api_groups = ["apps"]
    resources  = ["statefulsets", "replicasets", "daemonsets"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["discovery.k8s.io"]
    resources  = ["endpointslices"]
    verbs      = ["get", "list", "update", "create", "patch"]
  }

  rule {
    api_groups = ["storage.k8s.io"]
    resources  = ["csidrivers", "csinodes", "csistoragecapacities", "storageclasses", "volumeattachments"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["resource.k8s.io"]
    resources  = ["resourceclaims", "resourceslices", "deviceclasses"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = [""]
    resources  = ["podtemplates"]
    verbs      = ["watch", "list", "get"]
  }

  rule {
    api_groups = ["autoscaling.x-k8s.io"]
    resources  = ["provisioningrequests", "provisioningrequests/status"]
    verbs      = ["get", "list", "watch", "update", "patch"]
  }

  rule {
    api_groups = [""]
    resources  = ["configmaps"]
    verbs      = ["get", "list", "watch"]
  }

  rule {
    api_groups = ["coordination.k8s.io"]
    resources  = ["leases"]
    verbs      = ["create"]
  }

  rule {
    api_groups     = ["coordination.k8s.io"]
    resources      = ["leases"]
    resource_names = ["cluster-autoscaler"]
    verbs          = ["get", "update"]
  }
}

resource "kubernetes_cluster_role_binding" "autoscaler" {
  depends_on = [
    null_resource.wait_eks_addons
  ]
  metadata {
    name   = "cluster-autoscaler"
    labels = local.autoscaler_labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = "cluster-autoscaler"
  }

  subject {
    kind      = "ServiceAccount"
    name      = "cluster-autoscaler"
    namespace = "kube-system"
  }
}

resource "kubernetes_role" "autoscaler" {
  depends_on = [
    null_resource.wait_eks_addons
  ]
  metadata {
    name      = "cluster-autoscaler"
    namespace = "kube-system"
    labels    = local.autoscaler_labels
  }

  rule {
    api_groups = [""]
    resources  = ["configmaps"]
    verbs      = ["create", "list", "watch"]
  }

  rule {
    api_groups     = [""]
    resources      = ["configmaps"]
    resource_names = ["cluster-autoscaler-status", "cluster-autoscaler-priority-expander", "cluster-autoscaler"]
    verbs          = ["delete", "get", "update", "watch"]
  }

  rule {
    api_groups = ["coordination.k8s.io"]
    resources  = ["leases"]
    verbs      = ["create", "get", "update"]
  }
}

resource "kubernetes_role_binding" "autoscaler" {
  depends_on = [
    null_resource.wait_eks_addons
  ]
  metadata {
    name      = "cluster-autoscaler"
    namespace = "kube-system"
    labels    = local.autoscaler_labels
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "Role"
    name      = "cluster-autoscaler"
  }

  subject {
    kind      = "ServiceAccount"
    name      = "cluster-autoscaler"
    namespace = "kube-system"
  }
}

resource "kubernetes_pod_disruption_budget_v1" "autoscaler" {
  metadata {
    name      = "cluster-autoscaler"
    namespace = "kube-system"
    labels    = local.autoscaler_labels
  }
  spec {
    min_available = "1"
    selector {
      match_labels = {
        "app" : "cluster-autoscaler"
      }
    }
  }
}

resource "kubernetes_deployment" "autoscaler" {
  depends_on = [
    aws_iam_role_policy.autoscaler_autoscale,
    null_resource.wait_eks_addons,
    aws_eks_node_group.cluster,
  ]

  metadata {
    name      = "cluster-autoscaler"
    namespace = "kube-system"

    labels = {
      "app" : "cluster-autoscaler"
    }
  }

  spec {
    replicas = 1

    selector {
      match_labels = {
        "app" : "cluster-autoscaler"
      }
    }

    template {
      metadata {
        labels = {
          "app" : "cluster-autoscaler"
        }

        annotations = {
          "prometheus.io/scrape" : "true",
          "prometheus.io/port" : "8085",
          # empty placeholder: Terraform 0.13 applies ignore_changes only to keys in the config
          "convox.com/triggered-reschedule-for-node" : ""
        }
      }

      spec {
        automount_service_account_token = true
        service_account_name            = "cluster-autoscaler"
        priority_class_name             = "system-node-critical"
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

        container {
          image             = "registry.k8s.io/autoscaling/cluster-autoscaler:v1.36.1"
          image_pull_policy = "IfNotPresent"
          name              = "cluster-autoscaler"

          command = local.cas_command

          resources {
            limits = {
              cpu    = "500m"
              memory = "600Mi"
            }

            requests = {
              cpu    = "100m"
              memory = "300Mi"
            }
          }

          volume_mount {
            name       = "ssl-certs"
            mount_path = "/etc/ssl/certs/ca-certificates.crt"
            read_only  = "true"
          }
        }

        volume {
          name = "ssl-certs"

          host_path {
            path = "/etc/ssl/certs/ca-bundle.crt"
          }
        }
      }
    }
  }

  lifecycle {
    ignore_changes = [spec[0].template[0].metadata[0].annotations["convox.com/triggered-reschedule-for-node"]]
  }
}

resource "kubernetes_cluster_role" "hpa_external_metrics" {
  depends_on = [
    null_resource.wait_k8s_api
  ]
  metadata {
    name = "hpa-external-metrics"
  }

  rule {
    api_groups = ["external.metrics.k8s.io"]
    resources  = ["*"]
    verbs      = ["watch", "list", "get"]
  }
}

resource "kubernetes_cluster_role_binding" "hpa_external_metrics" {
  depends_on = [
    null_resource.wait_k8s_api
  ]
  metadata {
    name = "hpa-external-metrics"
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = "hpa-external-metrics"
  }

  subject {
    kind      = "ServiceAccount"
    name      = "horizontal-pod-autoscaler"
    namespace = "kube-system"
  }
}
