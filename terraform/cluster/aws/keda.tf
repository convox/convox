# KEDA deployment for AWS EKS via Terraform
# This file creates KEDA resources if var.keda_enable is true

locals {
  keda_sa        = "keda-operator"
  keda_namespace = "keda"
  keda_labels = {
    "app.kubernetes.io/name" = "keda-operator"
  }
}


data "aws_iam_policy_document" "assume_keda" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    effect  = "Allow"

    condition {
      test     = "StringEquals"
      variable = local.oidc_sub
      values   = ["system:serviceaccount:${local.keda_namespace}:${local.keda_sa}"]
    }

    principals {
      identifiers = [aws_iam_openid_connect_provider.cluster.arn]
      type        = "Federated"
    }
  }
}

resource "aws_iam_role" "keda" {
  count              = var.keda_enable ? 1 : 0
  name               = "${var.name}-keda"
  assume_role_policy = data.aws_iam_policy_document.assume_keda.json
  path               = "/convox/"
  tags               = local.tags
}


data "aws_iam_policy_document" "keda_aws_scalar" {
  statement {
    effect = "Allow"
    actions = [
      "cloudwatch:GetMetricData",
      "sqs:GetQueueAttributes",
      "sqs:GetQueueUrl",
    ]
    resources = ["*"]
  }
}

resource "aws_iam_role_policy" "keda_aws_scalar" {
  count  = var.keda_enable ? 1 : 0
  name   = "keda-aws-scalar"
  role   = aws_iam_role.keda[0].name
  policy = data.aws_iam_policy_document.keda_aws_scalar.json
}

resource "helm_release" "keda" {
  depends_on = [
    null_resource.wait_eks_addons,
    aws_eks_node_group.cluster,
  ]

  count      = var.keda_enable ? 1 : 0
  name       = "keda"
  repository = "https://kedacore.github.io/charts"
  chart      = "keda"
  version    = "2.21.0"
  namespace  = local.keda_namespace
  timeout    = 600

  create_namespace = true

  values = [
    yamlencode({
      serviceAccount = {
        create = true
        name   = local.keda_sa
      }
      podAnnotations = {
        keda = {
          "traffic.sidecar.istio.io/excludeInboundPorts"  = "9666"
          "traffic.sidecar.istio.io/excludeOutboundPorts" = "9443,6443"
        }

        metricsAdapter = {
          "traffic.sidecar.istio.io/excludeInboundPorts"  = "6443"
          "traffic.sidecar.istio.io/excludeOutboundPorts" = "9666,9443"
        }

        webhooks = {
          "traffic.sidecar.istio.io/excludeInboundPorts"  = "9443"
          "traffic.sidecar.istio.io/excludeOutboundPorts" = "9666,6443"
        }
      }

      podIdentity = {
        aws = {
          irsa = {
            enabled = true
            roleArn = aws_iam_role.keda[0].arn
          }
        }
      }

      prometheus = {
        operator = {
          enabled = true
        }
      }

      nodeSelector = var.karpenter_enabled ? { "convox.io/system-node" = "true" } : {}
      tolerations  = var.karpenter_enabled ? [{ key = "convox.io/system-node", operator = "Equal", value = "true", effect = "NoSchedule" }] : []
    })
  ]
}

locals {
  keda_http_placement = {
    nodeSelector = var.karpenter_enabled ? { "convox.io/system-node" = "true" } : {}
    tolerations  = var.karpenter_enabled ? [{ key = "convox.io/system-node", operator = "Equal", value = "true", effect = "NoSchedule" }] : []
  }
}

resource "helm_release" "keda_add_ons_http" {
  depends_on = [
    helm_release.keda,
    aws_eks_node_group.cluster,
  ]

  count      = var.keda_enable && var.keda_http_enable ? 1 : 0
  name       = "keda-add-ons-http"
  repository = "https://kedacore.github.io/charts"
  chart      = "keda-add-ons-http"
  version    = "0.16.0"
  namespace  = local.keda_namespace
  timeout    = 600

  # A null limit removes the chart's CPU limit; leaving the key out keeps it.
  values = [
    yamlencode({
      images = {
        tag = "0.16.1"
      }

      interceptor = merge(local.keda_http_placement, {
        pullPolicy                    = "IfNotPresent"
        replicas                      = { min = var.high_availability ? 2 : 1 }
        drainTimeout                  = "540s"
        terminationGracePeriodSeconds = 600
        coldStart                     = { maxPendingRequests = 1000 }
        resources = {
          requests = { cpu = "100m", memory = "64Mi" }
          limits   = { cpu = null, memory = "512Mi" }
        }
      })

      scaler = merge(local.keda_http_placement, {
        pullPolicy = "IfNotPresent"
        replicas   = var.high_availability ? 2 : 1
        resources = {
          requests = { cpu = "50m" }
          limits   = { cpu = null }
        }
      })

      operator = merge(local.keda_http_placement, {
        pullPolicy = "IfNotPresent"
        resources = {
          requests = { cpu = "50m" }
          limits   = { cpu = null }
        }
      })
    })
  ]
}
