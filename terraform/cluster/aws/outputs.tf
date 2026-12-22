# ALL depends_on are required in order of kubernetes provider to work
# DO NOT remove depends_on tag
output "ca" {
  depends_on = [null_resource.wait_k8s_cluster]
  value      = base64decode(aws_eks_cluster.cluster.certificate_authority.0.data)
}

output "endpoint" {
  depends_on = [null_resource.wait_k8s_cluster]
  value      = aws_eks_cluster.cluster.endpoint
}

output "id" {
  depends_on = [null_resource.wait_k8s_cluster]
  value      = aws_eks_cluster.cluster.id
}

output "oidc_arn" {
  depends_on = [null_resource.wait_k8s_cluster]
  value      = aws_iam_openid_connect_provider.cluster.arn
}

output "oidc_sub" {
  depends_on = [null_resource.wait_k8s_cluster]
  value      = local.oidc_sub
}

output "route_table_public" {
  value = local.is_custom_subnets_provided ? "" : aws_route_table.public[0].id
}

output "subnets" {
  value = local.private_subnets_ids
}

output "vpc" {
  value = var.vpc_id == "" ? aws_vpc.nodes[0].id : var.vpc_id
}

output "eks_addons" {
  value = concat(
    [aws_eks_addon.coredns.id, aws_eks_addon.vpc_cni.id, aws_eks_addon.kube_proxy.id],
    [for ng in aws_eks_node_group.cluster : ng.id]
  )
}

output "lbc_helm_id" {
  value = helm_release.aws_lbc.id
}

output "cluster_helm_ids" {
  value = join(",", concat([
    helm_release.aws_lbc.id,
    var.keda_enable ? helm_release.keda[0].id : "",
    var.vpa_enable ? helm_release.vpa[0].id : "",
    var.karpenter_auth_mode ? helm_release.karpenter_crd[0].id : "",
    var.karpenter_enabled ? helm_release.karpenter[0].id : "",
    var.nvidia_device_plugin_enable ? helm_release.nvidia_device_plugin[0].id : "",
    var.gpu_observability_enable && var.nvidia_device_plugin_enable ? helm_release.dcgm_exporter[0].id : "",
  ], var.keda_enable && var.keda_http_enable ? [helm_release.keda_add_ons_http[0].id] : []))
}

output "efs_file_system_id" {
  value = var.efs_csi_driver_enable ? aws_efs_file_system.convox_efs[0].id : ""
}

output "karpenter_controller_role_arn" {
  value = var.karpenter_enabled ? aws_iam_role.karpenter_controller[0].arn : ""
}

output "karpenter_node_role_arn" {
  value = var.karpenter_enabled ? aws_iam_role.karpenter_nodes[0].arn : ""
}

output "karpenter_node_role_name" {
  value = var.karpenter_enabled ? aws_iam_role.karpenter_nodes[0].name : ""
}

output "karpenter_interruption_queue_name" {
  value = var.karpenter_enabled ? aws_sqs_queue.karpenter_interruption[0].name : ""
}

output "ecr_docker_hub_cache_prefix" {
  value = var.ecr_docker_hub_cache && var.docker_hub_username != "" && var.docker_hub_password != "" ? "${data.aws_caller_identity.current.account_id}.dkr.ecr.${data.aws_region.current.name}.amazonaws.com/docker-hub-${var.name}" : ""
}

# "gvisor" when a node pool has gVisor installed, so the rack API allows that runtime class; empty otherwise.
output "sandbox_runtime_classes" {
  value = local.gvisor_enabled ? "gvisor" : ""
}
