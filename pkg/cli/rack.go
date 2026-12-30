package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/rack"
	"github.com/convox/convox/pkg/rackparams"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
)

// paramGroups categorizes rack params into curated logical groups for the
// `convox rack params -g <group>` filter. A param may belong to multiple
// groups. Params not listed here are shown in the default view but not
// surfaced by any group filter.
var paramGroups = map[string]map[string]bool{
	"cost": {
		"cost_tracking_enable":            true,
		"cost_tracking_history_days":      true,
		"karpenter_capacity_types":        true, // dual-listed in karpenter
		"karpenter_consolidate_after":     true, // dual-listed in karpenter
		"karpenter_consolidation_enabled": true, // dual-listed in karpenter
		"node_capacity_type":              true, // dual-listed in nodes
		"tags":                            true,
	},
	"karpenter": {
		"additional_karpenter_nodepools_config":   true,
		"karpenter_ami_alias":                     true,
		"karpenter_arch":                          true,
		"karpenter_auth_mode":                     true,
		"karpenter_build_capacity_types":          true,
		"karpenter_build_consolidate_after":       true,
		"karpenter_build_cpu_limit":               true,
		"karpenter_build_disruption_budget_nodes": true,
		"karpenter_build_instance_families":       true,
		"karpenter_build_instance_sizes":          true,
		"karpenter_build_memory_limit_gb":         true,
		"karpenter_build_native_arch_enabled":     true,
		"karpenter_build_node_labels":             true,
		"karpenter_capacity_types":                true,
		"karpenter_config":                        true,
		"karpenter_consolidate_after":             true,
		"karpenter_consolidation_enabled":         true,
		"karpenter_cpu_limit":                     true,
		"karpenter_disruption_block_duration":     true,
		"karpenter_disruption_block_schedule":     true,
		"karpenter_disruption_budget_nodes":       true,
		"karpenter_enabled":                       true,
		"karpenter_instance_families":             true,
		"karpenter_instance_sizes":                true,
		"karpenter_memory_limit_gb":               true,
		"karpenter_node_disk":                     true,
		"karpenter_node_expiry":                   true,
		"karpenter_node_labels":                   true,
		"karpenter_node_os":                       true,
		"karpenter_node_overlays_config":          true,
		"karpenter_node_taints":                   true,
		"karpenter_node_volume_iops":              true,
		"karpenter_node_volume_throughput":        true,
		"karpenter_node_volume_type":              true,
		"karpenter_system_node_min_count_per_az":  true,
		"keda_enable":                             true,
		"keda_http_enable":                        true,
	},
	"gpu": {
		"additional_karpenter_nodepools_config": true, // dual-listed in karpenter
		"additional_node_groups_config":         true, // dual-listed in nodes
		"dcgm_scrape_interval":                  true,
		"gpu_metrics_max_concurrent":            true,
		"gpu_metrics_max_pods":                  true,
		"gpu_observability_chart_version":       true,
		"gpu_observability_enable":              true,
		"gpu_tag_enable":                        true,
		"nvidia_device_plugin_enable":           true,
		"nvidia_device_time_slicing_replicas":   true,
		"prometheus_gpu_metrics_chart_version":  true,
		"prometheus_gpu_metrics_retention":      true,
		"prometheus_url":                        true,
	},
	"network": {
		// v3 native (snake_case)
		"availability_zones":                  true,
		"cidr":                                true,
		"deploy_extra_nlb":                    true,
		"disable_convox_resolver":             true,
		"disable_public_access":               true,
		"eks_api_server_private_access_cidrs": true,
		"eks_api_server_public_access_cidrs":  true,
		"eks_control_plane_private_subnets":   true,
		"enable_private_access":               true,
		"internal_router":                     true,
		"internet_gateway_id":                 true,
		"nlb_security_group":                  true,
		"private_eks_host":                    true,
		"private_subnets_ids":                 true,
		"proxy_protocol":                      true,
		"public_subnets_ids":                  true,
		"router_type":                         true,
		"vpc_id":                              true,
		"whitelist":                           true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"AvailabilityZones":    true,
		"ExistingVpc":          true,
		"HttpProxy":            true, // dual-listed in security
		"Internal":             true,
		"InternalOnly":         true,
		"InternetGateway":      true,
		"MaxAvailabilityZones": true,
		"PlaceLambdaInVpc":     true,
		"Private":              true,
		"Subnet0CIDR":          true,
		"Subnet1CIDR":          true,
		"Subnet2CIDR":          true,
		"SubnetPrivate0CIDR":   true,
		"SubnetPrivate1CIDR":   true,
		"SubnetPrivate2CIDR":   true,
		"VPCCIDR":              true,
	},
	"security": {
		// v3 native (snake_case)
		"access_id":                           true,
		"app_rack_url_disable":                true,
		"build_node_minimal_role_enabled":     true, // dual-listed in build
		"build_registry_scope":                true, // dual-listed in build
		"disable_public_access":               true,
		"docker_hub_password":                 true,
		"ebs_volume_encryption_enabled":       true,
		"ecr_additional_policy_arn":           true,
		"ecr_full_access":                     true,
		"ecr_immutable_tags_enabled":          true,
		"ecr_scan_on_push_enable":             true,
		"eks_access_entries":                  true,
		"eks_api_server_private_access_cidrs": true,
		"eks_api_server_public_access_cidrs":  true,
		"eks_control_plane_private_subnets":   true,
		"eks_log_types":                       true,
		"enable_private_access":               true,
		"high_availability":                   true,
		"imds_http_hop_limit":                 true,
		"imds_http_tokens":                    true,
		"imds_tags_enable":                    true,
		"pod_imds_block_enabled":              true,
		"build_imds_block_enabled":            true, // dual-listed in build
		"network_policy_enable":               true,
		"sandbox_runtime_classes":             true,
		"sandbox_storage_class":               true,
		"karpenter_build_imds_hop_limit":      true, // dual-listed in build
		"karpenter_build_imds_tokens":         true, // dual-listed in build
		"pod_security_standard":               true,
		"pod_security_mode":                   true,
		"key_pair_name":                       true,
		"nlb_security_group":                  true,
		"pod_identity_agent_enable":           true,
		"private_eks_host":                    true,
		"private_eks_pass":                    true,
		"private_eks_user":                    true,
		"router_user_snippets_disable":        true,
		"seccomp_default_enabled":             true,
		"secret_key":                          true,
		"ssl_ciphers":                         true,
		"ssl_protocols":                       true,
		"system_readonly_rootfs_enabled":      true,
		"tags":                                true, // dual-listed in cost
		"token":                               true,
		"webhook_signing_key":                 true,
		"whitelist":                           true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"BuildInstancePolicy":                   true, // dual-listed in build
		"BuildInstanceSecurityGroup":            true,
		"EnableContainerReadonlyRootFilesystem": true,
		"EnableSharedEFSVolumeEncryption":       true, // dual-listed in storage
		"EncryptEbs":                            true, // dual-listed in storage
		"Encryption":                            true,
		"HttpProxy":                             true, // dual-listed in network
		"IMDSHttpPutResponseHopLimit":           true,
		"IMDSHttpTokens":                        true,
		"InstancePolicy":                        true, // dual-listed in nodes
		"InstanceSecurityGroup":                 true,
		"InstancesIpToIncludInWhiteListing":     true,
		"Key":                                   true,
		"Password":                              true,
		"PrivateApiSecurityGroup":               true,
		"RouterInternalSecurityGroup":           true,
		"RouterSecurityGroup":                   true,
		"SslPolicy":                             true,
		"WhiteList":                             true,
	},
	"scaling": {
		// v3 native (snake_case)
		"build_node_min_count":                    true,
		"deploy_crash_restart_limit":              true,
		"deploy_progress_deadline":                true,
		"high_availability":                       true,
		"karpenter_build_disruption_budget_nodes": true, // dual-listed in build
		"karpenter_disruption_block_duration":     true, // dual-listed in karpenter
		"karpenter_disruption_block_schedule":     true, // dual-listed in karpenter
		"karpenter_disruption_budget_nodes":       true,
		"karpenter_enabled":                       true,
		"karpenter_system_node_min_count_per_az":  true,
		"keda_enable":                             true,
		"keda_http_enable":                        true,
		"max_on_demand_count":                     true,
		"min_on_demand_count":                     true,
		"node_max_unavailable_percentage":         true,
		"pdb_default_min_available_percentage":    true,
		"scale_down_utilization_percentage":       true,
		"schedule_rack_scale_down":                true,
		"schedule_rack_scale_up":                  true,
		"terraform_update_timeout":                true,
		"vpa_enable":                              true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"Autoscale":                      true,
		"AutoscaleExtra":                 true,
		"HighAvailability":               true,
		"InstanceCount":                  true,
		"InstanceUpdateBatchSize":        true,
		"NoHAAutoscaleExtra":             true,
		"NoHaInstanceCount":              true,
		"OnDemandMinCount":               true,
		"ScheduleRackScaleDown":          true,
		"ScheduleRackScaleUp":            true,
		"SpotFleetAllocationStrategy":    true,
		"SpotFleetAllowedInstanceTypes":  true,
		"SpotFleetExcludedInstanceTypes": true,
		"SpotFleetMaxPrice":              true,
		"SpotFleetMinMemoryMiB":          true,
		"SpotFleetMinOnDemandCount":      true,
		"SpotFleetMinVcpuCount":          true,
		"SpotFleetTargetType":            true,
		"SpotInstanceBid":                true,
	},
	"nodes": {
		// v3 native (snake_case)
		"additional_node_groups_config":        true,
		"dcgm_scrape_interval":                 true,
		"fast_image_pull_enable":               true,
		"gpu_metrics_max_concurrent":           true,
		"gpu_metrics_max_pods":                 true,
		"gpu_observability_chart_version":      true,
		"gpu_observability_enable":             true,
		"gpu_tag_enable":                       true,
		"karpenter_node_labels":                true, // dual-listed in karpenter
		"karpenter_node_taints":                true, // dual-listed in karpenter
		"key_pair_name":                        true,
		"kubelet_registry_burst":               true,
		"kubelet_registry_pull_qps":            true,
		"node_capacity_type":                   true,
		"node_disk":                            true,
		"node_max_unavailable_percentage":      true,
		"node_os_maintenance_window":           true,
		"node_type":                            true,
		"node_volume_iops":                     true,
		"node_volume_throughput":               true,
		"nvidia_device_plugin_enable":          true,
		"nvidia_device_time_slicing_replicas":  true,
		"os":                                   true,
		"preemptible":                          true,
		"prometheus_gpu_metrics_chart_version": true,
		"prometheus_gpu_metrics_retention":     true,
		"prometheus_url":                       true,
		"grafana_dashboard_var_app":            true,
		"grafana_dashboard_var_namespace":      true,
		"grafana_dashboard_var_rack":           true,
		"grafana_dashboard_var_service":        true,
		"grafana_url":                          true,
		"user_data":                            true,
		"user_data_url":                        true,
		// v2 PascalCase (no-op on v3 racks; v2 "instances" group content)
		"Ami":                 true,
		"CpuCredits":          true,
		"DefaultAmi":          true,
		"DefaultAmiArm":       true,
		"InstanceBootCommand": true,
		"InstancePolicy":      true, // dual-listed in security
		"InstanceRunCommand":  true,
		"InstanceType":        true,
		"SwapSize":            true,
		"Tenancy":             true,
		"VolumeSize":          true,
	},
	"build": {
		// v3 native (snake_case)
		"additional_build_groups_config":          true,
		"build_disable_convox_resolver":           true,
		"build_imds_block_enabled":                true, // dual-listed in security
		"build_node_enabled":                      true,
		"build_node_min_count":                    true,
		"build_node_minimal_role_enabled":         true, // dual-listed in security
		"build_node_type":                         true,
		"buildkit_enabled":                        true,
		"build_registry_scope":                    true, // dual-listed in security
		"buildkit_host_path_cache_enable":         true,
		"karpenter_build_capacity_types":          true,
		"karpenter_build_consolidate_after":       true,
		"karpenter_build_cpu_limit":               true,
		"karpenter_build_disruption_budget_nodes": true, // dual-listed in scaling
		"karpenter_build_imds_hop_limit":          true, // dual-listed in security
		"karpenter_build_imds_tokens":             true, // dual-listed in security
		"karpenter_build_instance_families":       true,
		"karpenter_build_instance_sizes":          true,
		"karpenter_build_memory_limit_gb":         true,
		"karpenter_build_native_arch_enabled":     true,
		"karpenter_build_node_labels":             true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"BuildCpu":                    true,
		"BuildImage":                  true,
		"BuildInstance":               true,
		"BuildInstancePolicy":         true, // dual-listed in security
		"BuildMemory":                 true,
		"BuildMethod":                 true,
		"BuildVolumeSize":             true,
		"FargateBuildCpu":             true,
		"FargateBuildMemory":          true,
		"PrivateBuild":                true,
		"PruneOlderImagesCronRunFreq": true,
		"PruneOlderImagesInHour":      true,
	},
	// docker_hub_password is dual-listed in "security" (above) because it is
	// a masked credential; docker_hub_username stays registry-only as a
	// public identifier (matches existing non-masked convention).
	"registry": {
		"custom_provided_bucket":       true,
		"disable_image_manifest_cache": true,
		"docker_hub_password":          true,
		"docker_hub_username":          true,
		"ecr_additional_policy_arn":    true,
		"ecr_docker_hub_cache":         true,
		"ecr_full_access":              true,
		"ecr_immutable_tags_enabled":   true,
		"ecr_scan_on_push_enable":      true,
	},
	"logging": {
		// v3 native (snake_case)
		"access_log_retention_in_days":    true,
		"app_cloudwatch_disable":          true,
		"cloudwatch_disable":              true,
		"cloudwatch_retention_in_days":    true,
		"cost_tracking_enable":            true,
		"eks_log_types":                   true,
		"fluentd_disable":                 true,
		"fluentd_memory":                  true,
		"grafana_dashboard_var_app":       true,
		"grafana_dashboard_var_namespace": true,
		"grafana_dashboard_var_rack":      true,
		"grafana_dashboard_var_service":   true,
		"grafana_url":                     true,
		"prometheus_url":                  true,
		"router_log_redact_params":        true,
		"syslog":                          true,
		"syslog_access_logs":              true,
		"syslog_tls_verify":               true,
		"telemetry":                       true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"LogBucket":         true,
		"LogDriver":         true,
		"LogRetention":      true,
		"SyslogDestination": true,
		"SyslogFormat":      true,
	},
	"ingress": {
		"api_cert_issuer":              true,
		"cert_duration":                true,
		"contour_cpu_request":          true,
		"contour_memory_request":       true,
		"envoy_cpu_request":            true,
		"envoy_memory_request":         true,
		"idle_timeout":                 true,
		"internal_router":              true,
		"contour_internal_tls":         true,
		"nginx_additional_config":      true,
		"nginx_image":                  true,
		"proxy_protocol":               true,
		"router_migration":             true,
		"router_type":                  true,
		"router_user_snippets_disable": true,
		"ssl_ciphers":                  true,
		"ssl_protocols":                true,
	},
	"domain": {
		"convox_domain_tls_cert_disable": true,
		"convox_rack_domain":             true,
		"domain":                         true,
	},
	"storage": {
		// v3 native (snake_case)
		"aws_ebs_csi_driver_version":       true,
		"azure_files_enable":               true,
		"ebs_volume_encryption_enabled":    true,
		"efs_csi_driver_enable":            true,
		"efs_csi_driver_version":           true,
		"elasticsearch_disk":               true,
		"filestore_enable":                 true,
		"karpenter_node_disk":              true, // dual-listed in karpenter
		"karpenter_node_volume_iops":       true, // dual-listed in karpenter
		"karpenter_node_volume_throughput": true, // dual-listed in karpenter
		"karpenter_node_volume_type":       true, // dual-listed in karpenter
		"node_disk":                        true, // dual-listed in nodes
		"node_volume_iops":                 true, // dual-listed in nodes
		"node_volume_throughput":           true, // dual-listed in nodes
		"registry_disk":                    true,
		// v2 PascalCase (no-op on v3 racks; surfaced on v2 racks)
		"DynamoDbTableDeletionProtectionEnabled":  true,
		"DynamoDbTablePointInTimeRecoveryEnabled": true,
		"EnableS3Versioning":                      true,
		"EnableSharedEFSVolumeEncryption":         true, // dual-listed in security
		"EncryptEbs":                              true, // dual-listed in security
	},
	"retention": {
		"access_log_retention_in_days":              true,
		"release_watcher_gc_interval":               true,
		"releases_to_retain_after_active":           true,
		"releases_to_retain_task_run_interval_hour": true,
	},
	"versions": {
		"aws_ebs_csi_driver_version":           true,
		"coredns_version":                      true,
		"efs_csi_driver_version":               true,
		"gpu_observability_chart_version":      true,
		"k8s_version":                          true,
		"k8s_version_pin":                      true,
		"kube_proxy_version":                   true,
		"nginx_image":                          true,
		"pod_identity_agent_version":           true,
		"prometheus_gpu_metrics_chart_version": true,
		"vpc_cni_version":                      true,
	},
	// nlb is v2-only content (v3 has no CloudFormation NLB config params; v3's
	// NLB-adjacent keys — nlb_security_group, deploy_extra_nlb — live in the
	// network group above). The group exists so v2 rack users running `convox
	// rack params -g nlb` through v3 CLI get the same filter surface they have
	// in v2 CLI. On a v3 rack the groupFilter matches zero keys and the
	// "no params in group 'nlb' for this rack" NOTICE fires.
	"nlb": {
		"NLB":                           true,
		"NLBAllowCIDR":                  true,
		"NLBCrossZone":                  true,
		"NLBDeletionProtection":         true,
		"NLBInternal":                   true,
		"NLBInternalAllowCIDR":          true,
		"NLBInternalCrossZone":          true,
		"NLBInternalDeletionProtection": true,
		"NLBInternalPreserveClientIP":   true,
		"NLBPreserveClientIP":           true,
	},
}

// groupDescriptions provides the one-line label shown next to each group
// name in error output (e.g., unknown-group and ambiguous-prefix errors).
// Keep in sync with paramGroups keys.
var groupDescriptions = map[string]string{
	"gpu":       "GPU/NVIDIA device plugin, DCGM exporter, observability, Prometheus metrics",
	"karpenter": "Karpenter autoscaling configuration",
	"network":   "VPC, subnets, CIDR, routing, NLB, DNS resolver",
	"nlb":       "NLB config: listeners, cross-zone, allow-CIDR, preserve-client-IP, deletion protection (v2 racks)",
	"security":  "access controls, whitelist, IAM, encryption, private EKS, IMDS, TLS, credentials",
	"scaling":   "capacity counts, HA, HPA/VPA/KEDA, schedules, PDB, disruption budgets",
	"nodes":     "default node-group config, user-data, GPU, kubelet tuning",
	"build":     "build node config, buildkit, additional build groups",
	"registry":  "Docker Hub, ECR, image caching, storage buckets",
	"logging":   "syslog, telemetry, fluentd, EKS audit logs, Grafana, Prometheus",
	"ingress":   "router type (NGINX/Contour/Envoy Gateway) and migration, idle timeout, TLS cert duration, Envoy resources",
	"domain":    "rack domain and TLS toggle",
	"storage":   "CSI drivers, EBS/EFS/Azure Files, registry and Elasticsearch disks",
	"retention": "release retention policy",
	"versions":  "K8s and managed component versions",
	"cost":      "cost tracking and allocation tags",
}

// resolveGroup resolves a possibly-partial group name to an exact group key.
// Priority: exact match > unique prefix match. Case-insensitive. Whitespace
// is trimmed. Returns an error listing candidates or all groups on
// ambiguous / unknown input.
func resolveGroup(input string) (string, error) {
	input = strings.ToLower(strings.TrimSpace(input))
	if input == "" {
		return "", fmt.Errorf("group name required\n  %s", formatGroupList())
	}

	if _, ok := paramGroups[input]; ok {
		return input, nil
	}

	var matches []string
	for g := range paramGroups {
		if strings.HasPrefix(g, input) {
			matches = append(matches, g)
		}
	}
	sort.Strings(matches)

	switch len(matches) {
	case 0:
		return "", fmt.Errorf("group '%s' not found\n  %s", input, formatGroupList())
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("group '%s' matches multiple groups: %s %s\n  %s",
			input, strings.Join(matches, ", "), formatAmbiguousHint(matches), formatGroupList())
	}
}

// formatGroupList returns a sorted, padded two-column listing of all
// available groups for inclusion in error output.
func formatGroupList() string {
	names := make([]string, 0, len(groupDescriptions))
	maxLen := 0
	for g := range groupDescriptions {
		names = append(names, g)
		if len(g) > maxLen {
			maxLen = len(g)
		}
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("available groups:\n")
	for _, g := range names {
		b.WriteString(fmt.Sprintf("  %-*s    %s\n", maxLen, g, groupDescriptions[g]))
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatAmbiguousHint returns a parenthesized hint showing a short-but-
// readable disambiguating prefix for each ambiguous candidate, e.g.,
// "(use 'net' or 'nod')" for candidates ["network", "nodes"].
func formatAmbiguousHint(candidates []string) string {
	if len(candidates) == 0 {
		return ""
	}
	hints := make([]string, 0, len(candidates))
	for _, c := range candidates {
		hints = append(hints, "'"+disambiguatingPrefix(c)+"'")
	}
	switch len(hints) {
	case 1:
		return "(use " + hints[0] + ")"
	case 2:
		return "(use " + hints[0] + " or " + hints[1] + ")"
	default:
		return "(use " + strings.Join(hints[:len(hints)-1], ", ") + ", or " + hints[len(hints)-1] + ")"
	}
}

// disambiguatingPrefix returns a short-but-readable prefix of `group` that
// resolves uniquely against all paramGroups keys. Uses a 3-character
// minimum for human readability — a technically-unique 1- or 2-char
// prefix like "no" for "nodes" reads like negation and is avoided.
func disambiguatingPrefix(group string) string {
	const minLen = 3
	if len(group) <= minLen {
		return group
	}
	for n := minLen; n <= len(group); n++ {
		prefix := group[:n]
		hits := 0
		for g := range paramGroups {
			if strings.HasPrefix(g, prefix) {
				hits++
				if hits > 1 {
					break
				}
			}
		}
		if hits == 1 {
			return prefix
		}
	}
	return group
}

func init() {
	register("rack", "get information about the rack", watch(Rack), stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack, flagWatchInterval},
		Validate: stdcli.Args(0),
	})

	register("rack access", "get rack access credential", RackAccess, stdcli.CommandOptions{
		Flags: []stdcli.Flag{
			flagRack,
			stdcli.StringFlag("role", "", "access role: read, write, or admin"),
			stdcli.IntFlag("duration-in-hours", "", "duration in hours"),
		},
		Validate: stdcli.Args(0),
	})

	register("rack access key rotate", "rotate access key", RackAccessKeyRotate, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(0),
	})

	registerWithoutProvider("rack install", "install a new rack", RackInstall, stdcli.CommandOptions{
		Flags: []stdcli.Flag{
			stdcli.BoolFlag("prepare", "", "prepare the install but don't run it"),
			stdcli.StringFlag("version", "v", "rack version"),
			stdcli.StringFlag("runtime", "r", "runtime id"),
		},
		Usage:    "<provider> <name> [option=value]...",
		Validate: stdcli.ArgsMin(2),
	})

	register("rack karpenter cleanup", "clean up orphaned Karpenter nodes after disabling Karpenter", RackKarpenterCleanup, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Usage:    "",
		Validate: stdcli.Args(0),
	})

	registerWithoutProvider("rack kubeconfig", "generate kubeconfig for rack", RackKubeconfig, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(0),
	})

	register("rack logs", "get logs for the rack", RackLogs, stdcli.CommandOptions{
		Flags:    append(stdcli.OptionFlags(structs.LogsOptions{}), flagNoFollow, flagRack),
		Validate: stdcli.Args(0),
	})

	registerWithoutProvider("rack mv", "move a rack to or from console", RackMv, stdcli.CommandOptions{
		Usage:    "<from> <to>",
		Validate: stdcli.Args(2),
	})

	registerWithoutProvider("rack params", "display rack parameters", RackParams, stdcli.CommandOptions{
		Flags: []stdcli.Flag{
			flagRack,
			stdcli.StringFlag("group", "g", "filter to a param group (invalid name lists all)"),
			stdcli.BoolFlag("reveal", "", "show unmasked param values"),
		},
		Validate: stdcli.Args(0),
	})

	registerWithoutProvider("rack params set", "set rack parameters", RackParamsSet, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack, flagForceParams},
		Usage:    "<Key=Value> [Key=Value]...",
		Validate: stdcli.ArgsMin(1),
	})

	register("rack ps", "list rack processes", RackPs, stdcli.CommandOptions{
		Flags:    append(stdcli.OptionFlags(structs.SystemProcessesOptions{}), flagRack),
		Validate: stdcli.Args(0),
	})

	register("rack releases", "list rack version history", RackReleases, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(0),
	})

	register("rack runtimes", "list attachable runtime integrations", RackRuntimes, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(0),
	})

	register("rack runtime attach", "attach runtime integration", RackRuntimeAttach, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(1),
	})

	register("rack scale", "scale the rack", RackScale, stdcli.CommandOptions{
		Flags: []stdcli.Flag{
			flagRack,
			stdcli.IntFlag("count", "c", "instance count"),
			stdcli.StringFlag("type", "t", "instance type"),
		},
		Validate: stdcli.Args(0),
	})

	register("rack sync", "sync v2 rack API url", RackSync, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.Args(0),
	})

	registerWithoutProvider("rack uninstall", "uninstall a rack", RackUninstall, stdcli.CommandOptions{
		Usage:    "<name>",
		Validate: stdcli.Args(1),
	})

	registerWithoutProvider("rack update", "update a rack", RackUpdate, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack, flagForce},
		Usage:    "[version]",
		Validate: stdcli.ArgsMax(1),
	})
}

func validateAndMutateParams(params map[string]string, provider string, currentParams map[string]string, force bool) error {
	opts := rackparams.Options{ReadFile: os.ReadFile}
	if force {
		opts.Override = rackparams.ForceableRules()
	}

	res, err := rackparams.Validate(provider, params, currentParams, opts)

	for _, m := range res.Messages {
		fmt.Fprintf(os.Stderr, "%s: %s\n", m.Level, m.Text)
	}

	if err != nil {
		return err
	}

	maps.Copy(params, res.Params)

	return nil
}

func Rack(rack sdk.Interface, c *stdcli.Context) error {
	s, err := rack.SystemGet()
	if err != nil {
		return err
	}

	i := c.Info()

	i.Add("Name", s.Name)
	i.Add("Provider", s.Provider)

	if s.Region != "" {
		i.Add("Region", s.Region)
	}

	if s.Domain != "" {
		if ri := s.Outputs["DomainInternal"]; ri != "" {
			i.Add("Router", fmt.Sprintf("%s (external)\n%s (internal)", s.Domain, ri))
		} else {
			i.Add("Router", s.Domain)
		}
	}

	if s.RouterInternal != "" {
		i.Add("RouterInternal", s.RouterInternal)
	}

	if nlb := s.Outputs["NLBHost"]; nlb != "" {
		var eips []string
		for _, k := range []string{"NLBEIP0", "NLBEIP1", "NLBEIP2"} {
			if v := s.Outputs[k]; v != "" {
				eips = append(eips, v)
			}
		}
		if len(eips) > 0 {
			i.Add("NLB", fmt.Sprintf("%s (%s)", nlb, strings.Join(eips, ", ")))
		} else {
			i.Add("NLB", nlb)
		}
	}
	if nlbi := s.Outputs["NLBInternalHost"]; nlbi != "" {
		i.Add("NLB Internal", nlbi)
	}

	if s.Router != nil {
		i.Add("Router Type", routerTypeLine(s.Router))

		if status := routerStatusLines(s.Router); status != "" {
			i.Add("Router Status", status)
		}
	}

	i.Add("Status", s.Status)
	i.Add("Version", s.Version)

	return i.Print()
}

func RackAccess(rack sdk.Interface, c *stdcli.Context) error {
	data, err := c.SettingRead("current")
	if err != nil {
		return err
	}
	var attrs map[string]string
	if err := json.Unmarshal([]byte(data), &attrs); err != nil {
		return err
	}

	rData, err := rack.SystemGet()
	if err != nil {
		return err
	}

	role, ok := c.Value("role").(string)
	if !ok {
		return fmt.Errorf("role is required")
	}

	duration, ok := c.Value("duration-in-hours").(int)
	if !ok {
		return fmt.Errorf("duration is required")
	}

	jwtTk, err := rack.SystemJwtToken(structs.SystemJwtOptions{
		Role:           options.String(role),
		DurationInHour: options.String(strconv.Itoa(duration)),
	})
	if err != nil {
		return err
	}

	return c.Writef("RACK_URL=https://jwt:%s@%s\n", jwtTk.Token, rData.RackDomain)
}

func RackAccessKeyRotate(rack sdk.Interface, c *stdcli.Context) error {
	_, err := rack.SystemJwtSignKeyRotate()
	if err != nil {
		return err
	}

	return c.OK()
}

func RackInstall(_ sdk.Interface, c *stdcli.Context) error {
	slug := c.Arg(0)
	name := c.Arg(1)
	args := c.Args[2:]
	version := c.String("version")
	runtime := c.String("runtime")

	if !provider.Valid(slug) {
		return fmt.Errorf("unknown provider: %s", slug)
	}
	var parts []string
	if runtime != "" {
		parts = strings.Split(name, "/")
		if len(parts) != 2 {
			return fmt.Errorf("rack name must be <organization>/<name> with --runtime")
		}
		name = parts[1]
	}

	if err := checkRackNameRegex(name); err != nil {
		return err
	}

	opts, err := argsToOptions(args)
	if err != nil {
		return err
	}

	if c.Bool("prepare") {
		opts["release"] = version

		md := &rack.Metadata{
			Provider: slug,
			Vars:     opts,
		}

		if _, err := rack.Create(c, name, md); err != nil {
			return err
		}

		return nil
	}

	if runtime != "" {
		name = parts[0] + "/" + parts[1]
	}

	if err := rack.Install(c, slug, name, version, runtime, opts); err != nil {
		return err
	}

	if runtime != "" {
		_ = c.Writef("Convox Rack installation initiated. Check the progress on the Console Racks page if desired. \n")
	}

	if _, err := rack.Current(c); err != nil {
		if _, err := rack.Switch(c, name); err != nil && runtime == "" {
			return err
		}
	}

	return nil
}

func RackKarpenterCleanup(rack sdk.Interface, c *stdcli.Context) error {
	c.Startf("Cleaning up Karpenter nodes")

	if err := rack.KarpenterCleanup(); err != nil {
		return err
	}

	return c.OK()
}

func RackKubeconfig(_ sdk.Interface, c *stdcli.Context) error {
	r, err := rack.Current(c)
	if err != nil {
		return err
	}

	ep, err := r.Endpoint()
	if err != nil {
		return err
	}

	pw, _ := ep.User.Password()

	data := strings.TrimSpace(fmt.Sprintf(`
apiVersion: v1
clusters:
- cluster:
    server: %s://%s/kubernetes/
  name: rack
contexts:
- context:
    cluster: rack
    user: convox
  name: convox@rack
current-context: convox@rack
kind: Config
users:
- name: convox
  user:
    username: "%s"
    password: "%s"
	`, ep.Scheme, ep.Host, ep.User.Username(), pw))

	fmt.Println(data)

	return nil
}

func RackLogs(rack sdk.Interface, c *stdcli.Context) error {
	var opts structs.LogsOptions

	if err := c.Options(&opts); err != nil {
		return err
	}

	if c.Bool("no-follow") {
		opts.Follow = options.Bool(false)
	}

	opts.Prefix = options.Bool(true)

	if opts.Tail != nil {
		if s, err := rack.SystemGet(); err == nil && (!strings.HasPrefix(s.Version, "3.") || isVersionLessThan(s.Version, "3.25.12")) {
			fmt.Fprintln(c.Writer().Stderr, "WARNING: --tail needs rack version 3.25.12 or later; this rack prints every line in the --since window")
		}
	}

	if opts.Previous != nil {
		fmt.Fprintln(c.Writer().Stderr, "WARNING: --allow-previous has no effect on convox rack logs")
	}

	if opts.MaxLogRequests != nil {
		fmt.Fprintln(c.Writer().Stderr, "WARNING: --max-log-requests has no effect on convox rack logs")
	}

	r, err := rack.SystemLogs(opts)
	if err != nil {
		return err
	}

	return copyLogStream(c, r)
}

func RackMv(_ sdk.Interface, c *stdcli.Context) error {
	from := c.Arg(0)
	to := c.Arg(1)

	movedToConsole, toRackName := false, to
	parts := strings.SplitN(to, "/", 2)
	if len(parts) == 2 {
		movedToConsole = true
		toRackName = parts[1]
	}

	fromRackName := from
	fparts := strings.SplitN(from, "/", 2)
	if len(fparts) == 2 {
		fromRackName = fparts[1]
	}

	if fromRackName != toRackName {
		return fmt.Errorf("rack name must remain same")
	}

	c.Startf("moving rack <rack>%s</rack> to <rack>%s</rack>", from, to)

	fr, err := rack.Load(c, from)
	if err != nil {
		return err
	}

	md, err := fr.Metadata()
	if err != nil {
		return err
	}

	if !md.Deletable {
		return fmt.Errorf("rack %s has dependencies and can not be moved", from)
	}

	md, err = fr.Metadata()
	if err != nil {
		return err
	}

	// the Console sends {} to a member without write access, and nothing for a V2 rack
	if state := string(md.State); state == "" || state == "{}" {
		return fmt.Errorf("rack %s has no terraform state to move; a rack in the Console must be a V3 rack you have write access to", from)
	}

	if _, err := rack.Create(c, to, md); err != nil {
		return err
	}

	if err := fr.Delete(); err != nil {
		return fmt.Errorf("rack %s was created but %s could not be removed: %w", to, from, err)
	}

	if err := c.OK(); err != nil {
		return err
	}

	if movedToConsole {
		return c.Writef("Log in to the Console and attach a runtime integration to the rack\n")
	}

	return nil
}

func RackParams(_ sdk.Interface, c *stdcli.Context) error {
	var (
		groupFilter   map[string]bool
		resolvedGroup string
	)
	if groupInput := c.String("group"); groupInput != "" {
		resolved, rerr := resolveGroup(groupInput)
		if rerr != nil {
			return rerr
		}
		resolvedGroup = resolved
		groupFilter = paramGroups[resolved]
	}

	r, err := rack.Current(c)
	if err != nil {
		return err
	}

	params, err := r.Parameters()
	if err != nil {
		return err
	}

	keys := []string{}

	for k := range params {
		keys = append(keys, k)
	}

	b64Keys := []string{"additional_node_groups_config", "additional_build_groups_config", "additional_karpenter_nodepools_config", "karpenter_config", "karpenter_node_overlays_config"}
	for _, k := range b64Keys {
		if params[k] != "" {
			v, err := base64.StdEncoding.DecodeString(params[k])
			if err == nil {
				params[k] = string(v)
			}
		}
	}

	sort.Strings(keys)

	shouldMask := !c.Bool("reveal") && IsTerminalFn(c)
	sensitive := rackparams.SensitiveParams()

	i := c.Info()
	rowsAdded := 0

	for _, k := range keys {
		if groupFilter != nil && !groupFilter[k] {
			continue
		}
		v := params[k]
		if shouldMask && sensitive[k] && v != "" {
			v = "**********"
		}
		i.Add(k, v)
		rowsAdded++
	}

	if err := i.Print(); err != nil {
		return err
	}

	if groupFilter != nil && rowsAdded == 0 {
		// Write via stdcli's captured writer so test harnesses observe the
		// NOTICE. The underlying stdcli.Writer.Stderr defaults to os.Stderr,
		// so this is byte-identical in production; only test buffers differ.
		fmt.Fprintf(c.Writer().Stderr, "NOTICE: no params in group '%s' for this rack\n", resolvedGroup)
	}

	return nil
}

func RackParamsSet(_ sdk.Interface, c *stdcli.Context) error {
	r, err := rack.Current(c)
	if err != nil {
		return err
	}

	c.Startf("Updating parameters")

	currentParams, err := r.Parameters()
	if err != nil {
		return err
	}

	params, err := argsToOptions(c.Args)
	if err != nil {
		return err
	}
	force, _ := c.Value("force").(bool)
	req := newRouterRequest(params)
	if err := validateAndMutateParams(params, r.Provider(), currentParams, force); err != nil {
		return err
	}

	if req.needsRack() {
		cl, err := r.Client()
		if err != nil {
			return fmt.Errorf("could not read the rack to check %s: %v", req.subject(), err)
		}

		s, err := cl.SystemGet()
		if err != nil {
			return fmt.Errorf("could not read the rack to check %s: %v", req.subject(), err)
		}

		if err := req.checkRack(s); err != nil {
			return err
		}
	}

	if !force {
		if err := checkKedaHttpInUse(r, params, currentParams); err != nil {
			return err
		}
		if err := checkEfsInUse(r, params, currentParams); err != nil {
			return err
		}
	}

	if pin := params["k8s_version_pin"]; pin != "" && !force {
		if err := checkK8sVersionPin(c, r, pin); err != nil {
			return err
		}
	}

	if err := r.UpdateParams(params); err != nil {
		return err
	}

	if err := c.OK(); err != nil {
		return err
	}

	if req.Type == "envoy-gateway" && rackparams.RouterType(currentParams["router_type"]) != "envoy-gateway" {
		fmt.Fprintln(c.Writer().Stderr, routerOptInNotice(params, currentParams))
	}

	if params["karpenter_enabled"] == "false" && strings.EqualFold(currentParams["karpenter_enabled"], "true") {
		fmt.Fprintln(c.Writer().Stderr, "WARNING: turning Karpenter off takes its nodes away from the rack. Sandboxes, builds, timer runs and one-off processes on them are lost. Services move to the node groups, and one that fits none of them stays pending. Wait for the update to complete, then run 'convox rack karpenter cleanup': EC2 instances left behind, and the containers on them, keep running until you do.")
	}

	return nil
}

func RackPs(rack sdk.Interface, c *stdcli.Context) error {
	var opts structs.SystemProcessesOptions

	if err := c.Options(&opts); err != nil {
		return err
	}

	ps, err := rack.SystemProcesses(opts)
	if err != nil {
		return err
	}

	t := c.Table("ID", "APP", "SERVICE", "STATUS", "RELEASE", "STARTED", "COMMAND")

	for _, p := range ps {
		t.AddRow(p.Id, p.App, p.Name, p.Status, p.Release, common.Ago(p.Started), p.Command)
	}

	return t.Print()
}

func RackReleases(rack sdk.Interface, c *stdcli.Context) error {
	rs, err := rack.SystemReleases()
	if err != nil {
		return err
	}

	t := c.Table("VERSION", "UPDATED")

	for _, r := range rs {
		t.AddRow(r.Id, common.Ago(r.Created))
	}

	return t.Print()
}

func RackRuntimes(rack sdk.Interface, c *stdcli.Context) error {
	data, err := c.SettingRead("current")
	if err != nil {
		return err
	}
	var attrs map[string]string
	if err := json.Unmarshal([]byte(data), &attrs); err != nil {
		return err
	}

	rs, err := rack.Runtimes(attrs["name"])
	if err != nil {
		return err
	}

	t := c.Table("ID", "TITLE")
	for _, r := range rs {
		t.AddRow(r.Id, r.Title)
	}

	return t.Print()
}

func RackRuntimeAttach(rack sdk.Interface, c *stdcli.Context) error {
	data, err := c.SettingRead("current")
	if err != nil {
		return err
	}
	var attrs map[string]string
	if err := json.Unmarshal([]byte(data), &attrs); err != nil {
		return err
	}

	if err := rack.RuntimeAttach(attrs["name"], structs.RuntimeAttachOptions{
		Runtime: aws.String(c.Arg(0)),
	}); err != nil {
		return err
	}

	return c.OK()
}

func RackScale(rack sdk.Interface, c *stdcli.Context) error {
	s, err := rack.SystemGet()
	if err != nil {
		return err
	}

	var opts structs.SystemUpdateOptions
	update := false

	if v, ok := c.Value("count").(int); ok {
		opts.Count = options.Int(v)
		update = true
	}

	if v, ok := c.Value("type").(string); ok {
		opts.Type = options.String(v)
		update = true
	}

	if update {
		c.Startf("Scaling rack")

		if err := rack.SystemUpdate(opts); err != nil {
			return err
		}

		return c.OK()
	}

	i := c.Info()

	i.Add("Autoscale", s.Parameters["Autoscale"])
	i.Add("Count", fmt.Sprintf("%d", s.Count))
	i.Add("Status", s.Status)
	i.Add("Type", s.Type)

	return i.Print()
}

func RackSync(_ sdk.Interface, c *stdcli.Context) error {
	r, err := rack.Current(c)
	if err != nil {
		return err
	}

	data, err := c.SettingRead("current")
	if err != nil {
		return err
	}
	var attrs map[string]string
	if err := json.Unmarshal([]byte(data), &attrs); err != nil {
		return err
	}

	if attrs["type"] == "console" {
		m, err := r.Metadata()
		if err != nil {
			return err
		}

		if m.State == nil { // v2 racks don't have a state file
			err := r.Sync()
			if err != nil {
				return err
			}

			return c.OK()
		}
	}

	return fmt.Errorf("sync is only supported for console managed v2 racks")
}

func RackUninstall(_ sdk.Interface, c *stdcli.Context) error {
	name := c.Arg(0)

	r, err := rack.Match(c, name)
	if err != nil {
		return err
	}

	if err := r.Uninstall(); err != nil {
		return err
	}

	return nil
}

func RackUpdate(_ sdk.Interface, c *stdcli.Context) error {
	r, err := rack.Current(c)
	if err != nil {
		return err
	}

	cl, err := r.Client()
	if err != nil {
		return err
	}

	s, err := cl.SystemGet()
	if err != nil {
		return err
	}

	currentVersion := s.Version
	newVersion := c.Arg(0)
	force, _ := c.Value("force").(bool)

	if !force && s.Provider == "aws" {
		if route := rackUpdateRoute(currentVersion, newVersion); route != nil {
			return fmt.Errorf(
				"cannot update directly from %s to %s, the Terraform plan fails on that jump\n"+
					"  update to each version in order, starting each one after the previous update finishes: %s",
				currentVersion, newVersion, strings.Join(route, ", "))
		}
	}

	// disable downgrabe from minor version for v3 rack
	if strings.HasPrefix(currentVersion, "3.") && strings.HasPrefix(newVersion, "3.") &&
		!strings.Contains(currentVersion, "rc") && !strings.Contains(newVersion, "rc") {
		curv, err := strconv.Atoi(strings.Split(currentVersion, ".")[1])
		if err != nil {
			return err
		}

		newv, err := strconv.Atoi(strings.Split(newVersion, ".")[1])
		if err != nil {
			return err
		}
		if newv < curv {
			return fmt.Errorf("Downgrade from minor version is not supported for v3 rack. Contact the support.")
		}
	}

	if newVersion != "" && isVersionLessThan(newVersion, currentVersion) {
		currentParams, pErr := r.Parameters()
		if pErr != nil {
			fmt.Fprintf(os.Stderr, "WARNING: could not verify router_type before downgrade: %v\n", pErr)
		} else if currentParams["router_type"] == "contour" {
			return fmt.Errorf(
				"cannot downgrade to %s while router_type=contour is set.\n"+
					"  Set router_type=nginx first: convox rack params set router_type=nginx",
				newVersion)
		}
	}

	if newVersion != "" && rack.VersionLessThan(newVersion, rack.EnvoyGatewayVersion) && !rack.VersionLessThan(currentVersion, rack.EnvoyGatewayVersion) {
		if s.Router != nil && s.Router.Type == "" {
			fmt.Fprintf(os.Stderr, "WARNING: could not read the rack router before the downgrade: %s\n", s.Router.Message)
		}

		currentParams, _ := r.Parameters()
		if err := rack.RouterDowngradeError(newVersion, currentParams["router_type"], s.Router, force); err != nil {
			return err
		}

		if force && rack.RouterDowngradeError(newVersion, currentParams["router_type"], s.Router, false) != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Envoy Gateway stays installed and nothing below %s manages or removes it. Update to %s or later to remove it\n", rack.EnvoyGatewayVersion, rack.EnvoyGatewayVersion)
		}
	}

	if !force && isVersionLessThan(newVersion, "3.26.1") && !isVersionLessThan(currentVersion, "3.26.1") {
		if currentParams, pErr := r.Parameters(); pErr == nil && rackparams.ImdsRestricted(nil, currentParams) {
			return fmt.Errorf(
				"cannot downgrade to %s while imds_http_hop_limit=1 and imds_http_tokens=required are set.\n"+
					"  Set imds_http_hop_limit=3 first: convox rack params set imds_http_hop_limit=3",
				newVersion)
		}
	}

	if newVersion != "" {
		c.Startf("Updating to <release>%s</release>", newVersion)
	} else {
		c.Startf("Updating")
	}

	if err := r.UpdateVersion(newVersion, force); err != nil {
		return err
	}

	return c.OK()
}

func isVersionLessThan(a, b string) bool {
	return rack.VersionLessThan(a, b)
}
