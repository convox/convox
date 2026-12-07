# Karpenter Helm deployment (CRDs + controller)
# All resources gated on var.karpenter_enabled

# NOTE: This is the first OCI Helm release in the Convox codebase.
# All other helm_release resources use HTTPS repos. Karpenter uses
# oci://public.ecr.aws/karpenter — the Helm provider 2.12.1 supports this,
# and public ECR needs no authentication.

resource "helm_release" "karpenter_crd" {
  # CRDs are installed when auth_mode is enabled (one-way migration) and never
  # uninstalled. Helm CRD uninstall deadlocks on Karpenter finalizers — this is
  # a known upstream issue (aws/karpenter-provider-aws#6870). Empty CRDs with
  # no instances are harmless.
  count = var.karpenter_auth_mode ? 1 : 0

  depends_on = [
    null_resource.wait_eks_addons,
    aws_iam_role.karpenter_controller,
    aws_iam_role_policy.karpenter_controller_ec2,
    aws_iam_role_policy.karpenter_controller_iam,
    aws_iam_role_policy.karpenter_controller_eks,
    aws_iam_role_policy.karpenter_controller_sqs,
    aws_iam_role_policy.karpenter_controller_pricing,
    aws_eks_node_group.cluster,
  ]

  name       = "karpenter-crd"
  namespace  = "kube-system"
  repository = "oci://public.ecr.aws/karpenter"
  chart      = "karpenter-crd"
  version    = var.karpenter_version
  timeout    = 600
}

resource "helm_release" "karpenter" {
  count = var.karpenter_enabled ? 1 : 0

  depends_on = [helm_release.karpenter_crd, aws_eks_node_group.cluster]

  name       = "karpenter"
  namespace  = "kube-system"
  repository = "oci://public.ecr.aws/karpenter"
  chart      = "karpenter"
  version    = var.karpenter_version

  set {
    name  = "settings.clusterName"
    value = aws_eks_cluster.cluster.name
  }

  set {
    name  = "settings.interruptionQueue"
    value = aws_sqs_queue.karpenter_interruption[0].name
  }

  set {
    name  = "serviceAccount.annotations.eks\\.amazonaws\\.com/role-arn"
    value = aws_iam_role.karpenter_controller[0].arn
  }

  set {
    name  = "replicas"
    value = var.high_availability ? 2 : 1
  }

  set {
    name  = "controller.resources.requests.cpu"
    value = "200m"
  }

  set {
    name  = "controller.resources.requests.memory"
    value = "256Mi"
  }

  # Pin controller to system nodes
  set {
    name  = "nodeSelector.convox\\.io/system-node"
    value = "true"
    type  = "string"
  }

  # Tolerate the system-node taint
  set {
    name  = "tolerations[0].key"
    value = "convox.io/system-node"
  }

  set {
    name  = "tolerations[0].operator"
    value = "Equal"
  }

  set {
    name  = "tolerations[0].value"
    value = "true"
    type  = "string"
  }

  set {
    name  = "tolerations[0].effect"
    value = "NoSchedule"
  }

  # Prevent Karpenter from evicting its own controller pods
  set {
    name  = "podAnnotations.karpenter\\.sh/do-not-disrupt"
    value = "true"
    type  = "string"
  }

  # Enable the NodeOverlay feature gate only when overlays are configured
  set {
    name  = "settings.featureGates.nodeOverlay"
    value = length(var.karpenter_node_overlays) > 0 ? "true" : "false"
  }

  # Topology spread for HA — distribute controller replicas across nodes
  values = var.high_availability ? [yamlencode({
    topologySpreadConstraints = [{
      maxSkew           = 1
      topologyKey       = "kubernetes.io/hostname"
      whenUnsatisfiable = "DoNotSchedule"
      labelSelector = {
        matchLabels = {
          "app.kubernetes.io/name"     = "karpenter"
          "app.kubernetes.io/instance" = "karpenter"
        }
      }
    }]
  })] : []
}

# Wait for Karpenter controller to be ready before creating NodePools.
# The Helm release completes when the chart is installed, but the controller
# pods and webhooks need time to start. Without this gate, kubectl_manifest
# resources can be created before the webhooks are registered, causing them
# to silently disappear.
resource "null_resource" "wait_karpenter_ready" {
  count = var.karpenter_enabled ? 1 : 0

  depends_on = [helm_release.karpenter]

  provisioner "local-exec" {
    command = <<-WAIT
      echo "Waiting for Karpenter controller to be ready..."
      if kubectl wait --for=condition=Available deployment/karpenter \
           -n kube-system --timeout=120s 2>/dev/null && \
         kubectl wait --for=condition=Ready pod -l app.kubernetes.io/name=karpenter \
           -n kube-system --timeout=120s 2>/dev/null; then
        # Webhook registration happens shortly after pod Ready.
        # Wait for the webhook endpoint to be populated.
        echo "Waiting for webhook registration..."
        WEBHOOK_READY=false
        for i in $(seq 1 30); do
          ENDPOINTS=$(kubectl get endpoints karpenter -n kube-system -o jsonpath='{.subsets[*].addresses[0].ip}' 2>/dev/null)
          if [ -n "$ENDPOINTS" ]; then
            echo "Karpenter controller and webhooks ready"
            WEBHOOK_READY=true
            break
          fi
          sleep 2
        done
        if [ "$WEBHOOK_READY" = "false" ]; then
          echo "WARNING: Karpenter webhook endpoints not populated after 60s. NodePools might need a re-apply."
        fi
      elif kubectl get --raw /version --request-timeout=5s >/dev/null 2>&1; then
        echo "WARNING: Karpenter controller may not be ready. NodePools might need a re-apply."
      else
        echo "Karpenter readiness was not checked: kubectl on this machine cannot reach the cluster."
      fi
    WAIT
  }
}
