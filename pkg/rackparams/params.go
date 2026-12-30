package rackparams

var providerKnownParams = map[string]map[string]bool{
	"aws":   awsKnownParams,
	"gcp":   gcpKnownParams,
	"azure": azureKnownParams,
	"do":    doKnownParams,
	"metal": metalKnownParams,
	"local": localKnownParams,
}

var awsKnownParams = map[string]bool{
	"access_log_retention_in_days": true, "additional_build_groups_config": true,
	"additional_karpenter_nodepools_config": true, "additional_node_groups_config": true,
	"api_cert_issuer": true, "api_feature_gates": true, "app_cloudwatch_disable": true, "app_rack_url_disable": true, "availability_zones": true,
	"aws_ebs_csi_driver_version": true, "build_disable_convox_resolver": true, "build_registry_scope": true,
	"build_node_enabled": true, "build_node_minimal_role_enabled": true, "build_node_min_count": true,
	"build_node_type": true, "buildkit_host_path_cache_enable": true,
	"cert_duration": true, "cidr": true, "cloudwatch_disable": true,
	"cloudwatch_retention_in_days":   true,
	"convox_domain_tls_cert_disable": true, "convox_rack_domain": true,
	"coredns_version": true, "cost_tracking_enable": true, "cost_tracking_history_days": true, "custom_provided_bucket": true,
	"deploy_crash_restart_limit": true, "deploy_extra_nlb": true,
	"deploy_progress_deadline": true, "disable_convox_resolver": true,
	"disable_image_manifest_cache": true, "disable_public_access": true,
	"dcgm_scrape_interval": true,
	"docker_hub_password":  true, "docker_hub_username": true,
	"ebs_volume_encryption_enabled": true, "ecr_additional_policy_arn": true, "ecr_docker_hub_cache": true, "ecr_full_access": true, "ecr_immutable_tags_enabled": true, "ecr_scan_on_push_enable": true,
	"efs_csi_driver_enable": true, "efs_csi_driver_version": true,
	"fast_image_pull_enable":              true,
	"eks_access_entries":                  true,
	"eks_api_server_private_access_cidrs": true,
	"eks_api_server_public_access_cidrs":  true,
	"eks_control_plane_private_subnets":   true,
	"eks_log_types":                       true,
	"enable_private_access":               true,
	"contour_cpu_request":                 true, "contour_memory_request": true,
	"envoy_cpu_request": true, "envoy_memory_request": true,
	"fluentd_disable": true, "fluentd_memory": true,
	"gpu_metrics_max_concurrent": true, "gpu_metrics_max_pods": true,
	"gpu_observability_chart_version": true, "gpu_observability_enable": true,
	"gpu_tag_enable":            true,
	"grafana_dashboard_var_app": true, "grafana_dashboard_var_namespace": true,
	"grafana_dashboard_var_rack": true, "grafana_dashboard_var_service": true,
	"grafana_url":       true,
	"high_availability": true,
	"idle_timeout":      true, "image": true,
	"imds_http_hop_limit": true, "imds_http_tokens": true,
	"pod_security_standard": true, "pod_security_mode": true,
	"imds_tags_enable": true, "internal_router": true, "contour_internal_tls": true,
	"pod_imds_block_enabled": true, "network_policy_enable": true, "build_imds_block_enabled": true,
	"internet_gateway_id": true, "k8s_version": true,
	"karpenter_ami_alias": true, "karpenter_arch": true, "karpenter_auth_mode": true,
	"karpenter_build_capacity_types": true, "karpenter_build_consolidate_after": true,
	"karpenter_build_cpu_limit": true, "karpenter_build_instance_families": true,
	"karpenter_build_disruption_budget_nodes": true,
	"karpenter_build_native_arch_enabled":     true,
	"karpenter_build_instance_sizes":          true, "karpenter_build_memory_limit_gb": true,
	"karpenter_build_imds_tokens": true, "karpenter_build_imds_hop_limit": true,
	"karpenter_build_node_labels": true, "karpenter_capacity_types": true,
	"karpenter_config": true, "karpenter_consolidate_after": true,
	"karpenter_consolidation_enabled": true, "karpenter_cpu_limit": true,
	"karpenter_disruption_block_duration": true, "karpenter_disruption_block_schedule": true,
	"karpenter_disruption_budget_nodes": true, "karpenter_enabled": true,
	"karpenter_system_node_min_count_per_az": true,
	"karpenter_instance_families":            true, "karpenter_instance_sizes": true,
	"karpenter_memory_limit_gb": true, "karpenter_node_disk": true,
	"karpenter_node_expiry": true, "karpenter_node_labels": true,
	"karpenter_node_os": true, "karpenter_node_overlays_config": true,
	"karpenter_node_taints": true, "karpenter_node_volume_type": true,
	"karpenter_node_volume_iops": true, "karpenter_node_volume_throughput": true,
	"keda_enable": true, "keda_http_enable": true, "key_pair_name": true,
	"kube_proxy_version": true, "kubelet_registry_burst": true,
	"kubelet_registry_pull_qps": true, "max_on_demand_count": true,
	"min_on_demand_count":     true,
	"name":                    true,
	"nginx_additional_config": true, "nginx_image": true,
	"nlb_security_group": true, "node_capacity_type": true,
	"node_disk": true, "node_max_unavailable_percentage": true,
	"node_volume_iops": true, "node_volume_throughput": true,
	"node_type": true, "nvidia_device_plugin_enable": true,
	"nvidia_device_time_slicing_replicas": true, "pdb_default_min_available_percentage": true,
	"pod_identity_agent_enable": true, "pod_identity_agent_version": true,
	"private": true, "private_eks_host": true,
	"private_eks_pass": true, "private_eks_user": true,
	"private_subnets_ids": true, "prometheus_gpu_metrics_chart_version": true,
	"prometheus_gpu_metrics_retention": true, "prometheus_url": true,
	"proxy_protocol":     true,
	"public_subnets_ids": true, "rack_name": true, "router_log_redact_params": true, "router_migration": true, "router_type": true,
	"router_user_snippets_disable": true,
	"region":                       true, "release": true, "rotate_api_password": true,
	"release_watcher_gc_interval":     true,
	"releases_to_retain_after_active": true, "releases_to_retain_task_run_interval_hour": true,
	"sandbox_runtime_classes":           true,
	"sandbox_storage_class":             true,
	"scale_down_utilization_percentage": true,
	"schedule_rack_scale_down":          true, "schedule_rack_scale_up": true,
	"seccomp_default_enabled": true,
	"settings":                true, "ssl_ciphers": true,
	"ssl_protocols": true, "sync_tf_now": true,
	"syslog": true, "syslog_access_logs": true, "syslog_tls_verify": true, "system_readonly_rootfs_enabled": true, "tags": true,
	"telemetry": true, "terraform_update_timeout": true,
	"user_data": true, "user_data_url": true,
	"vpa_enable": true, "vpc_cni_version": true,
	"vpc_id": true, "webhook_signing_key": true,
	"whitelist": true,
}

var gcpKnownParams = map[string]bool{
	"additional_node_groups_config": true, "app_rack_url_disable": true, "build_registry_scope": true,
	"buildkit_enabled": true, "cert_duration": true, "cost_tracking_enable": true, "cost_tracking_history_days": true,
	"dcgm_scrape_interval": true, "docker_hub_password": true,
	"docker_hub_username": true, "elasticsearch_disk": true, "filestore_enable": true,
	"fluentd_memory": true, "gpu_observability_chart_version": true, "gpu_observability_enable": true, "image": true,
	"k8s_version": true, "name": true, "nginx_additional_config": true,
	"node_disk": true, "node_type": true, "pod_security_mode": true, "pod_security_standard": true, "preemptible": true,
	"rack_name": true, "region": true, "release": true, "rotate_api_password": true, "router_log_redact_params": true,
	"router_migration": true, "router_type": true, "router_user_snippets_disable": true, "settings": true,
	"sync_tf_now": true, "syslog": true, "syslog_tls_verify": true, "telemetry": true,
	"terraform_update_timeout": true, "webhook_signing_key": true,
	"whitelist": true,
}

var azureKnownParams = map[string]bool{
	"additional_build_groups_config": true, "additional_node_groups_config": true, "app_rack_url_disable": true,
	"azure_files_enable": true, "build_registry_scope": true, "cert_duration": true, "cost_tracking_enable": true, "cost_tracking_history_days": true,
	"docker_hub_password": true, "docker_hub_username": true, "elasticsearch_disk": true,
	"fluentd_memory": true, "high_availability": true, "idle_timeout": true,
	"image": true, "k8s_version": true, "k8s_version_pin": true, "max_on_demand_count": true,
	"min_on_demand_count": true, "name": true, "nginx_additional_config": true,
	"nginx_image": true, "node_disk": true, "node_os_maintenance_window": true, "node_type": true,
	"nvidia_device_plugin_enable": true, "nvidia_device_time_slicing_replicas": true,
	"pdb_default_min_available_percentage": true, "pod_security_mode": true, "pod_security_standard": true, "rack_name": true, "region": true,
	"release": true, "rotate_api_password": true, "router_log_redact_params": true, "router_migration": true, "router_type": true,
	"router_user_snippets_disable": true, "settings": true,
	"ssl_ciphers": true, "ssl_protocols": true,
	"sync_tf_now": true, "syslog": true, "syslog_tls_verify": true, "tags": true, "telemetry": true,
	"terraform_update_timeout": true, "webhook_signing_key": true,
	"whitelist": true,
}

var doKnownParams = map[string]bool{
	"access_id": true, "app_rack_url_disable": true, "build_registry_scope": true, "buildkit_enabled": true, "cert_duration": true,
	"docker_hub_password": true, "docker_hub_username": true, "elasticsearch_disk": true, "fluentd_memory": true,
	"high_availability": true, "image": true, "k8s_version": true,
	"name": true, "node_type": true, "pod_security_mode": true, "pod_security_standard": true, "rack_name": true, "region": true,
	"registry_disk": true, "release": true, "rotate_api_password": true, "router_log_redact_params": true, "router_migration": true,
	"router_type": true, "router_user_snippets_disable": true,
	"secret_key": true,
	"settings":   true, "sync_tf_now": true, "syslog": true, "syslog_tls_verify": true, "telemetry": true,
	"terraform_update_timeout": true, "token": true, "webhook_signing_key": true,
	"whitelist": true,
}

var metalKnownParams = map[string]bool{
	"app_rack_url_disable": true, "build_registry_scope": true, "docker_hub_password": true, "docker_hub_username": true, "domain": true,
	"elasticsearch_disk": true, "fluentd_memory": true, "image": true, "name": true, "pod_security_mode": true, "pod_security_standard": true, "rack_name": true,
	"registry_disk": true, "release": true, "rotate_api_password": true, "router_log_redact_params": true, "router_migration": true,
	"router_type": true, "router_user_snippets_disable": true,
	"sync_tf_now": true,
	"syslog":      true, "syslog_tls_verify": true, "webhook_signing_key": true, "whitelist": true,
}

var localKnownParams = map[string]bool{
	"docker_hub_password": true, "docker_hub_username": true, "image": true,
	"name": true, "os": true, "rack_name": true, "release": true, "rotate_api_password": true,
	"settings": true, "sync_tf_now": true, "telemetry": true,
	"webhook_signing_key": true,
}

// Install-only params — these define infrastructure that cannot be changed
// after rack creation without catastrophic consequences (network recreation,
// subnet destruction, cluster replacement). Block ANY post-install modification.
//
// MAINTENANCE: Keep in sync with immutableRackParams in console3
// api/controller/cli.go. Add any new TF variable here if changing it
// post-install would destroy or recreate core infrastructure.
var installOnlyParams = map[string]bool{
	"high_availability":   true,
	"private":             true,
	"cidr":                true,
	"vpc_id":              true,
	"internet_gateway_id": true,
	"private_subnets_ids": true,
	"public_subnets_ids":  true,
	"availability_zones":  true,
	"region":              true,
	"access_id":           true,
	"secret_key":          true,
	"token":               true,
}

var managedParams = map[string]bool{
	"image": true, "name": true, "rack_name": true, "release": true, "settings": true,
	"nginx_image": true, "k8s_version": true, "aws_ebs_csi_driver_version": true,
	"coredns_version": true, "efs_csi_driver_version": true, "kube_proxy_version": true,
	"pod_identity_agent_version": true, "vpc_cni_version": true,
	"disable_public_access": true, "enable_private_access": true,
	"eks_api_server_public_access_cidrs": true,
}

// boolParams lists type=bool TF variables that require ParseBool validation.
// Maintain in sync with terraform/{system,rack}/<provider>/variables.tf.
var boolParams = map[string]bool{
	"app_cloudwatch_disable":            true,
	"app_rack_url_disable":              true,
	"azure_files_enable":                true,
	"build_disable_convox_resolver":     true,
	"build_node_enabled":                true,
	"build_node_minimal_role_enabled":   true,
	"buildkit_host_path_cache_enable":   true,
	"cloudwatch_disable":                true,
	"convox_domain_tls_cert_disable":    true,
	"cost_tracking_enable":              true,
	"deploy_extra_nlb":                  true,
	"disable_convox_resolver":           true,
	"disable_image_manifest_cache":      true,
	"disable_public_access":             true,
	"ebs_volume_encryption_enabled":     true,
	"ecr_docker_hub_cache":              true,
	"ecr_full_access":                   true,
	"ecr_immutable_tags_enabled":        true,
	"ecr_scan_on_push_enable":           true,
	"efs_csi_driver_enable":             true,
	"eks_control_plane_private_subnets": true,
	"enable_private_access":             true,
	"fast_image_pull_enable":            true,
	"filestore_enable":                  true,
	"fluentd_disable":                   true,
	"gpu_observability_enable":          true,
	"gpu_tag_enable":                    true,
	"imds_tags_enable":                  true,
	"pod_imds_block_enabled":            true,
	"build_imds_block_enabled":          true,
	"network_policy_enable":             true,
	"internal_router":                   true,
	"contour_internal_tls":              true,
	"karpenter_consolidation_enabled":   true,
	"keda_enable":                       true,
	"keda_http_enable":                  true,
	"pod_identity_agent_enable":         true,
	"router_user_snippets_disable":      true,
	"seccomp_default_enabled":           true,
	"syslog_access_logs":                true,
	"syslog_tls_verify":                 true,
	"system_readonly_rootfs_enabled":    true,
	"telemetry":                         true,
	"vpa_enable":                        true,

	"karpenter_build_native_arch_enabled": true,
}

// sensitiveParams enumerates rack params whose values are rendered as
// "**********" on a TTY when --reveal is not passed. Pipe output and
// --reveal bypass masking.
//
// Lineage: always-mask introduced in 3.24.4 (docker_hub_password,
// secret_key, token); list extended and TTY-gating + --reveal added
// alongside this var's package-level promotion in 3.24.5 (access_id,
// private_eks_host, private_eks_user, private_eks_pass). Password and
// HttpProxy are v2-rack PascalCase keys included so v3 CLI against a
// v2 rack masks the same values v2 CLI post-PR-3795 does; they never
// appear in v3 rack Parameters responses (v3 uses snake_case).
// webhook_signing_key added in 3.24.6.
var sensitiveParams = map[string]bool{
	"docker_hub_password": true,
	"secret_key":          true,
	"token":               true,
	"access_id":           true,
	"private_eks_host":    true,
	"private_eks_user":    true,
	"private_eks_pass":    true,
	"webhook_signing_key": true,
	"Password":            true,
	"HttpProxy":           true,
}

// cloudwatchRetentionDays is the set CloudWatch accepts. Keep in sync with
// roundUpToNearestAllowedRetention in provider/aws/log.go and with the regex in
// assets/provider/aws/params.yaml.
var cloudwatchRetentionDays = []string{
	"1", "3", "5", "7", "14", "30", "60", "90", "120", "150", "180",
	"365", "400", "545", "731", "1096", "1827", "2192", "2557", "2922", "3288", "3653",
}

var cloudwatchRetentionValues = func() map[string]bool {
	m := map[string]bool{"Never": true}
	for _, d := range cloudwatchRetentionDays {
		m[d] = true
	}
	return m
}()

// clearableParams lists params that accept empty strings to clear their value.
// Keep in sync with preserveEmpty in pkg/rack/terraform.go (TestClearableMatchesPreserveEmpty asserts).
var clearableParams = map[string]bool{
	// Labels/taints — clear means "remove all"
	"karpenter_node_labels":       true,
	"karpenter_node_taints":       true,
	"karpenter_build_node_labels": true,
	// Instance restrictions — clear means "no restriction"
	"karpenter_instance_families":       true,
	"karpenter_instance_sizes":          true,
	"karpenter_build_instance_families": true,
	"karpenter_build_instance_sizes":    true,
	// Schedule — clear means "disable schedule" (must be paired)
	"schedule_rack_scale_down": true,
	"schedule_rack_scale_up":   true,
	// Karpenter disruption window, clear means "no window" (must be paired)
	"karpenter_disruption_block_schedule": true,
	"karpenter_disruption_block_duration": true,
	// AKS node OS upgrades, clear means "no window"
	"node_os_maintenance_window": true,
	// Tags — clear means "remove all custom tags"
	"tags": true,
	// SSL — clear means "use defaults"
	"ssl_ciphers":   true,
	"ssl_protocols": true,
	// Router security group — clear means "use the rack-managed group"
	"nlb_security_group": true,
	// Log retention — clear means "Convox stops managing retention"
	"cloudwatch_retention_in_days": true,
	// Sandboxes, clear means "no extra runtime classes" and "the cluster default StorageClass"
	"sandbox_runtime_classes": true,
	"sandbox_storage_class":   true,
	// Optional overrides — clear means "use auto/default"
	"karpenter_ami_alias":         true,
	"build_node_type":             true,
	"key_pair_name":               true,
	"nginx_additional_config":     true,
	"karpenter_build_imds_tokens": true,
	"nginx_image":                 true,
	"k8s_version_pin":             true,
	// Credentials — clear means "remove auth"
	"docker_hub_username": true,
	"docker_hub_password": true,
	// Logging — clear means "stop shipping" / "disable"
	"syslog":                   true,
	"eks_log_types":            true,
	"router_log_redact_params": true,
	// Private API access — clear means "remove all private CIDR rules"
	"eks_api_server_private_access_cidrs": true,
	// Ingress resources: clear means "use Helm chart defaults"
	"contour_cpu_request": true, "contour_memory_request": true, "envoy_cpu_request": true, "envoy_memory_request": true,
	// Domain — clear means "use auto-managed"
	"convox_rack_domain": true,
	// Custom launch scripts — clear means "remove"
	"user_data":     true,
	"user_data_url": true,
	// ECR — clear means "detach custom policy"
	"ecr_additional_policy_arn": true,
	// PSA standard: clear removes the namespace label
	"pod_security_standard": true,
	// Feature gates — clear means "disable all"
	"api_feature_gates": true,
	// Private EKS — cleared by console during mode changes
	"private_eks_host": true,
	"private_eks_user": true,
	"private_eks_pass": true,
	// JSON config — normalized to base64 later in validate
	"additional_node_groups_config":         true,
	"additional_build_groups_config":        true,
	"additional_karpenter_nodepools_config": true,
	"karpenter_config":                      true,
	"karpenter_node_overlays_config":        true,
	// External Prometheus URL — must be set explicitly post-3.24.6 (no rack-side auto-resolution)
	"prometheus_url": true,
	// External Grafana URL — clear means "Open in your Grafana" deep-link button
	// is hidden in the Console GPU views. Optional; only relevant for users
	// running their own Grafana instance.
	"grafana_url": true,
	// Free-chart Helm version override — empty falls back to Convox Console worker
	// default (`27.9.0`) on next Disable→Enable cycle. No rack TF consumer post-3.24.6 final.
	"prometheus_gpu_metrics_chart_version": true,
	// Free-chart Prometheus retention override — empty falls back to Convox Console worker
	// default (`24h`) on next Disable→Enable cycle. No rack TF consumer post-3.24.6 final.
	"prometheus_gpu_metrics_retention": true,
	// DCGM exporter Helm version override — empty falls back to TF default
	// ("4.8.4") via coalesce() guard in cluster/aws/dcgm.tf.
	"gpu_observability_chart_version": true,
	// DCGM scrape interval — empty falls back to TF default (`15s`). Range 15s-300s.
	// Process-config: read by Console3 monitoring worker which writes to Prometheus
	// scrape job values; no rack TF resource directly consumes the variable.
	"dcgm_scrape_interval": true,
	// Time-range GPU metrics handler caps — empty falls back to handler defaults
	// (100 pods, 10 concurrent). Process-config: handler reads at request time.
	"gpu_metrics_max_pods":       true,
	"gpu_metrics_max_concurrent": true,
	// Release-watcher GC sweep interval — empty falls back to package default (`5m`).
	// Range 60s-1h. Process-config: provider reads RELEASE_WATCHER_GC_INTERVAL env
	// once at Initialize and writes the var-level interval used by the watcher.
	"release_watcher_gc_interval": true,
	// Grafana deep-link template variable name overrides — empty falls back to
	// canonical defaults (`rack`, `namespace`, `service`, `app`). Process-config:
	// console reads from rack-params response and substitutes into Grafana URLs.
	"grafana_dashboard_var_rack":      true,
	"grafana_dashboard_var_namespace": true,
	"grafana_dashboard_var_service":   true,
	"grafana_dashboard_var_app":       true,
}

// removedIn3_24_6 maps removed params to user-friendly rejection messages.
var removedIn3_24_6 = map[string]string{
	"monitoring_metrics_provisioned": "removed in 3.24.6; monitoring is now Convox-Console-driven (Convox Console → Rack Settings → Dashboard Settings → Enable Metrics Agent)",
}
