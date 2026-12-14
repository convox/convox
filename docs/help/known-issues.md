---
title: "Known Issues"
description: "Current known issues and workarounds for Convox racks, including the AWS EKS ENI leak on uninstall and local rack self-signed certificate and tunnel notes."
slug: known-issues
url: /help/known-issues
---
# Known Issues

## Racks

### AWS

* EKS node groups can leave VPC CNI network interfaces in the `available` state when they are destroyed ([aws/amazon-vpc-cni-k8s#608](https://github.com/aws/amazon-vpc-cni-k8s/issues/608)), which can block an AWS Rack uninstall. From Rack version 3.26.2, the uninstall deletes those interfaces and the EKS cluster security group after the cluster is gone. On a Rack whose VPC Convox created, it stops with `could not delete <ids> in <vpc id>, delete them and retry the uninstall` when one cannot be deleted. On older Racks, delete the `available` interfaces in the Rack's VPC, then the `eks-cluster-sg-<rack>-<n>` security group, and run the uninstall again. See [Leftover Network Interfaces on AWS](/reference/cli/rack#leftover-network-interfaces-on-aws).

### Local

* The local development Rack uses self-signed TLS certificates. Your browser will show a certificate warning when accessing applications. This is expected behavior for local development.
* On macOS, you must keep `minikube tunnel` running in a separate terminal to reach the Rack. If the tunnel is stopped, CLI commands and browser access will fail until it is restarted.

If you encounter deployment failures or unexpected behavior, see [Troubleshooting](/help/troubleshooting) for common issues or run [convox deploy-debug](/reference/cli/deploy-debug) to inspect failing pods directly.
