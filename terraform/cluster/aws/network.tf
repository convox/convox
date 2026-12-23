locals {
  is_custom_subnets_provided = (length(var.public_subnets_ids) + length(var.private_subnets_ids)) == 0 ? false : true
  internet_gateway_id        = !local.is_custom_subnets_provided ? (var.internet_gateway_id == "" ? aws_internet_gateway.nodes[0].id : var.internet_gateway_id) : ""
  tags = merge(var.tags, {
    Name = var.name
    Rack = var.name
  })
  vpc_id = var.vpc_id == "" ? aws_vpc.nodes[0].id : var.vpc_id

  validate_private_subnets_count = length(var.private_subnets_ids) == 0 ? true : (var.high_availability ? (length(var.private_subnets_ids) == 3 ? true : tobool("If high availability is enabled, there must be 3 private subnets on each AZ")) : true)
  private_subnets_ids            = length(var.private_subnets_ids) == 0 ? aws_subnet.private[*].id : var.private_subnets_ids

  validate_control_plane_private_subnets = var.eks_control_plane_private_subnets ? (length(local.private_subnets_ids) >= 2 ? true : tobool("eks_control_plane_private_subnets requires at least 2 private subnets in different availability zones")) : true

  validate_public_subnets_count = length(var.public_subnets_ids) == 0 ? true : (var.high_availability ? (length(var.public_subnets_ids) == 3 ? true : tobool("If high availability is enabled, there must be 3 public subnets on each AZ")) : true)
  public_subnets_ids            = length(var.public_subnets_ids) == 0 ? aws_subnet.public[*].id : var.public_subnets_ids
}

resource "aws_vpc" "nodes" {
  count = var.vpc_id == "" ? 1 : 0

  depends_on = [
    aws_iam_role_policy_attachment.cluster_eks_cluster,
    aws_iam_role_policy_attachment.cluster_eks_service,
    aws_iam_role_policy_attachment.nodes_ecr,
    aws_iam_role_policy_attachment.nodes_eks_cni,
    aws_iam_role_policy_attachment.nodes_eks_worker,
  ]

  cidr_block           = var.cidr
  enable_dns_hostnames = true
  enable_dns_support   = true

  tags = merge(local.tags, {
    "kubernetes.io/cluster/${var.name}" : "shared"
  })
}

resource "aws_internet_gateway" "nodes" {
  count  = !local.is_custom_subnets_provided ? (var.internet_gateway_id == "" ? 1 : 0) : 0
  vpc_id = local.vpc_id

  tags = local.tags
}

// workaround for aws eventual consistency API problem
// https://github.com/hashicorp/terraform-provider-aws/issues/13138
resource "null_resource" "wait_vpc_nodes" {
  provisioner "local-exec" {
    command = "sleep 30"
  }

  depends_on = [
    aws_vpc.nodes
  ]

}

resource "aws_subnet" "public" {
  depends_on = [
    null_resource.wait_vpc_nodes
  ]

  count = !local.is_custom_subnets_provided ? local.network_resource_count : 0

  availability_zone       = local.availability_zones[count.index]
  cidr_block              = cidrsubnet(var.cidr, 4, count.index)
  map_public_ip_on_launch = !var.private
  vpc_id                  = local.vpc_id

  tags = merge(local.tags, {
    Name = "${var.name} public ${count.index}"
    "kubernetes.io/cluster/${var.name}" : "shared"
    "kubernetes.io/role/elb" : "1"
  }, var.karpenter_auth_mode && !var.private ? { "karpenter.sh/discovery" = var.name } : {})

  timeouts {
    delete = "6h"
  }
}

resource "aws_route_table" "public" {
  count  = !local.is_custom_subnets_provided ? 1 : 0
  vpc_id = local.vpc_id

  tags = merge(local.tags, {
    Name = "${var.name} public"
  })
}

resource "null_resource" "wait_routes_public" {
  provisioner "local-exec" {
    command = "sleep 30"
  }

  depends_on = [
    aws_route_table.public,
    aws_internet_gateway.nodes
  ]

}

resource "aws_route" "public-default" {
  depends_on = [
    null_resource.wait_routes_public
  ]

  count = !local.is_custom_subnets_provided ? 1 : 0

  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = local.internet_gateway_id
  route_table_id         = aws_route_table.public[0].id

  timeouts {
    create = "10m"
  }
}

resource "aws_route_table_association" "public" {
  count = !local.is_custom_subnets_provided ? local.network_resource_count : 0

  route_table_id = aws_route_table.public[0].id
  subnet_id      = aws_subnet.public[count.index].id
}

resource "aws_subnet" "private" {
  depends_on = [
    null_resource.wait_vpc_nodes
  ]

  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  availability_zone = local.availability_zones[count.index]
  cidr_block        = cidrsubnet(var.cidr, 2, count.index + 1)
  vpc_id            = local.vpc_id

  tags = merge(local.tags, {
    Name = "${var.name} private ${count.index}"
    "kubernetes.io/cluster/${var.name}" : "shared"
    "kubernetes.io/role/internal-elb" : "1"
  }, var.karpenter_auth_mode ? { "karpenter.sh/discovery" = var.name } : {})

  timeouts {
    delete = "6h"
  }
}

resource "aws_eip" "nat" {
  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  domain = "vpc"

  tags = merge(local.tags, {
    Name = "${var.name} nat ${count.index}"
  })
}

resource "aws_nat_gateway" "private" {
  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  allocation_id = aws_eip.nat[count.index].id
  subnet_id     = aws_subnet.public[count.index].id

  tags = merge(local.tags, {
    Name = "${var.name} ${count.index}"
  })
}

resource "aws_route_table" "private" {
  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  vpc_id = local.vpc_id

  tags = merge(local.tags, {
    Name = "${var.name} private ${count.index}"
  })
}

// workaround for aws eventual consistency API problem
// https://github.com/hashicorp/terraform-provider-aws/issues/13138
resource "null_resource" "wait_routes_private" {
  provisioner "local-exec" {
    command = "sleep 30"
  }

  depends_on = [
    aws_route_table.private,
    aws_internet_gateway.nodes
  ]

}

resource "aws_route" "private-default" {
  depends_on = [
    aws_internet_gateway.nodes,
    aws_route_table.private,
    null_resource.wait_routes_private
  ]

  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  destination_cidr_block = "0.0.0.0/0"
  nat_gateway_id         = aws_nat_gateway.private[count.index].id
  route_table_id         = aws_route_table.private[count.index].id

  timeouts {
    create = "10m"
  }
}

resource "aws_route_table_association" "private" {
  depends_on = [
    aws_route_table.private,
    aws_subnet.private,
  ]

  count = !local.is_custom_subnets_provided ? (var.private ? local.network_resource_count : 0) : 0

  route_table_id = aws_route_table.private[count.index].id
  subnet_id      = aws_subnet.private[count.index].id
}

resource "aws_security_group" "cluster" {
  name        = "${var.name}-cluster"
  description = "${var.name} cluster"
  vpc_id      = local.vpc_id

  tags = merge(local.tags, {
    Name = "${var.name}-cluster"
  }, var.karpenter_auth_mode ? { "karpenter.sh/discovery" = var.name } : {})
}

resource "aws_security_group_rule" "cluster_private_api_access" {
  for_each          = toset(var.private_access_cidrs)
  type              = "ingress"
  from_port         = 443
  to_port           = 443
  protocol          = "tcp"
  cidr_blocks       = [each.value]
  security_group_id = aws_security_group.cluster.id
  description       = "Private API access from ${each.value}"
}

resource "null_resource" "cni_eni_cleanup" {
  depends_on = [aws_security_group.cluster, aws_subnet.private, aws_subnet.public]

  triggers = {
    name      = var.name
    owned_vpc = var.vpc_id == "" ? "true" : "false"
    region    = data.aws_region.current.name
    vpc_id    = local.vpc_id
  }

  provisioner "local-exec" {
    when    = destroy
    command = <<-EOF
      N="${self.triggers.name}"
      R="${self.triggers.region}"
      V="${self.triggers.vpc_id}"
      if aws eks describe-cluster --region "$R" --name "$N" >/dev/null 2>&1; then
        echo "EKS cluster $N still exists, skipping network interface cleanup"
        exit 0
      fi
      enis() {
        aws ec2 describe-network-interfaces --region "$R" --filters "Name=vpc-id,Values=$V" "Name=status,Values=available" "Name=description,Values=aws-K8S-*" "Name=tag:cluster.k8s.amazonaws.com/name,Values=$N" --query 'NetworkInterfaces[].NetworkInterfaceId' --output text
      }
      sgs() {
        for T in aws:eks:cluster-name elbv2.k8s.aws/cluster; do
          aws ec2 describe-security-groups --region "$R" --filters "Name=vpc-id,Values=$V" "Name=tag:$T,Values=$N" --query 'SecurityGroups[].GroupId' --output text
        done
      }
      for ENI in $(enis); do
        echo "deleting leaked network interface $ENI"
        aws ec2 delete-network-interface --region "$R" --network-interface-id "$ENI" || true
      done
      for i in $(seq 15); do
        SGS=$(sgs)
        [ -z "$SGS" ] && break
        for SG in $SGS; do
          echo "deleting leftover security group $SG"
          aws ec2 delete-security-group --region "$R" --group-id "$SG" || true
        done
        sleep 60
      done
      LEFT=$(echo $(enis) $(sgs))
      if [ "${self.triggers.owned_vpc}" = "true" ] && [ -n "$LEFT" ]; then
        echo "could not delete $LEFT in $V, delete them and retry the uninstall" >&2
        exit 1
      fi
      true
    EOF
  }
}

resource "null_resource" "network" {
  depends_on = [
    aws_internet_gateway.nodes,
    aws_nat_gateway.private,
    aws_route.private-default,
    aws_route.public-default,
    aws_route_table.private,
    aws_route_table.public,
    aws_route_table_association.private,
    aws_route_table_association.public,
    aws_security_group.cluster,
    aws_subnet.private,
    aws_subnet.public,
    aws_vpc.nodes,
    null_resource.cni_eni_cleanup,
  ]

  provisioner "local-exec" {
    when    = destroy
    command = "sleep 300"
  }
}

// for custom provided subnets
resource "aws_ec2_tag" "private_subnets_tagging1" {
  count       = length(var.private_subnets_ids)
  resource_id = var.private_subnets_ids[count.index]
  key         = "kubernetes.io/cluster/${var.name}"
  value       = "shared"
}

resource "aws_ec2_tag" "private_subnets_tagging2" {
  count       = length(var.private_subnets_ids)
  resource_id = var.private_subnets_ids[count.index]
  key         = "kubernetes.io/role/internal-elb"
  value       = "1"
}

resource "aws_ec2_tag" "public_subnets_tagging1" {
  count       = length(var.public_subnets_ids)
  resource_id = var.public_subnets_ids[count.index]
  key         = "kubernetes.io/cluster/${var.name}"
  value       = "shared"
}

resource "aws_ec2_tag" "public_subnets_tagging2" {
  count       = length(var.public_subnets_ids)
  resource_id = var.public_subnets_ids[count.index]
  key         = "kubernetes.io/role/elb"
  value       = "1"
}

// karpenter.sh/discovery tags for BYOVPC subnets
resource "aws_ec2_tag" "private_subnets_karpenter" {
  count       = var.karpenter_auth_mode ? length(var.private_subnets_ids) : 0
  resource_id = var.private_subnets_ids[count.index]
  key         = "karpenter.sh/discovery"
  value       = var.name
}

resource "aws_ec2_tag" "public_subnets_karpenter" {
  count       = var.karpenter_auth_mode && !var.private ? length(var.public_subnets_ids) : 0
  resource_id = var.public_subnets_ids[count.index]
  key         = "karpenter.sh/discovery"
  value       = var.name
}

// karpenter.sh/discovery tag for the EKS-managed cluster security group
resource "aws_ec2_tag" "cluster_sg_karpenter" {
  count       = var.karpenter_auth_mode ? 1 : 0
  resource_id = aws_eks_cluster.cluster.vpc_config[0].cluster_security_group_id
  key         = "karpenter.sh/discovery"
  value       = var.name
}
