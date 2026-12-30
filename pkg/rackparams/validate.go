package rackparams

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/convox/convox/pkg/hmac"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/validator"
	"k8s.io/apimachinery/pkg/api/resource"
)

func (c *checker) validate(params map[string]string, provider string, currentParams map[string]string) error {
	for _, k := range sortedKeys(params) {
		if installOnlyParams[k] {
			return refuse(RuleInstallOnly, []string{k}, nil, "param '%s' can only be set during rack installation", k)
		}
	}

	for k := range params {
		if k == "" {
			return refuse(RuleInvalidValue, nil, nil, "parameter name cannot be empty")
		}
	}

	for k := range params {
		if reason, ok := removedIn3_24_6[k]; ok {
			return refuse(RuleRemoved, []string{k}, nil, "param '%s' was %s", k, reason)
		}
	}

	// V2 racks use PascalCase params (e.g. "HighAvailability", "BuildMemory").
	// V3 racks use snake_case (e.g. "high_availability", "build_node_type").
	// Detect V2 by checking if any currentParam key starts with an uppercase letter.
	// Only check when provider is a known V3 provider — unknown providers (e.g. test
	// fixtures) skip the known-key check via known==nil but should still run
	// other validation (empty-value, terraform_update_timeout, etc.).
	isV3Rack := true
	if providerKnownParams[provider] != nil {
		for k := range currentParams {
			if len(k) > 0 && k[0] >= 'A' && k[0] <= 'Z' {
				isV3Rack = false
				break
			}
		}
	}

	if !isV3Rack {
		return nil
	}

	known := providerKnownParams[provider]

	// Managed params are set automatically by `convox rack update` (image, release,
	// k8s_version, etc.). Block direct modification unless --force is used.
	for _, k := range sortedKeys(params) {
		if managedParams[k] && (known == nil || known[k]) {
			if !c.overrides(RuleManaged) {
				return refuse(RuleManaged, []string{k}, nil, "param '%s' is managed internally — to update it use 'convox rack update'. Use --force to override", k)
			}
			c.warnOverridden(RuleManaged, []string{k}, "'%s' is a managed parameter — setting it directly may break your rack.", k)
		}
	}

	// Spellcheck: reject unknown keys with a suggestion when close to a known param.
	if known != nil && !c.overrides(RuleUnknown) {
		for _, k := range sortedKeys(params) {
			// Karpenter params on non-AWS providers are caught later with a
			// provider-specific error — don't shadow that with "unknown parameter".
			if provider != "aws" && (strings.HasPrefix(k, "karpenter_") || k == "additional_karpenter_nodepools_config") {
				continue
			}
			if !known[k] {
				msg := fmt.Sprintf("unknown parameter '%s' for %s provider", k, provider)
				if suggestion := suggestParam(k, known); suggestion != "" {
					msg += fmt.Sprintf("\n       Did you mean '%s'?", suggestion)
				}
				msg += "\n       Run 'sudo convox update' to get the latest parameter support, or use --force to override."
				return refuse(RuleUnknown, []string{k}, nil, "%s", msg)
			}
		}
	}

	for _, k := range sortedKeys(params) {
		if strings.TrimSpace(params[k]) == "" && !clearableParams[k] {
			return invalid(k, "param '%s' requires an explicit value (omit to keep current)", k)
		}
	}

	// Normalize whitespace-only to empty for clearable params so TF coalesce guards work.
	for k, v := range params {
		if clearableParams[k] && strings.TrimSpace(v) == "" && v != "" {
			params[k] = ""
		}
	}

	srdown, srup := params["schedule_rack_scale_down"], params["schedule_rack_scale_up"]
	if (srdown == "" || srup == "") && (srdown != "" || srup != "") {
		missing := "schedule_rack_scale_down"
		if srup == "" {
			missing = "schedule_rack_scale_up"
		}
		return refuse(RuleSetTogether, []string{"schedule_rack_scale_down", "schedule_rack_scale_up"}, map[string]string{missing: ""}, "to schedule your rack to turn on/off you need both schedule_rack_scale_down and schedule_rack_scale_up parameters")
	}

	// format: "key1=val1,key2=val2" — empty string clears all tags
	if tags, has := params["tags"]; has && tags != "" {
		tList := strings.Split(tags, ",")
		for _, p := range tList {
			if len(strings.SplitN(p, "=", 2)) != 2 {
				return invalid("tags", "invalid value for tags param")
			}
		}
	}

	if v, has := params["terraform_update_timeout"]; has {
		d, err := time.ParseDuration(v)
		if err != nil {
			return invalid("terraform_update_timeout", "invalid value for terraform_update_timeout: must be a valid duration (e.g., '2h', '90m', '2h30m'): %s", err)
		}
		if d <= 0 {
			return invalid("terraform_update_timeout", "invalid value for terraform_update_timeout: must be a positive duration")
		}
	}

	if v, has := params["rotate_api_password"]; has && v != "true" {
		return invalid("rotate_api_password", "param 'rotate_api_password' only accepts true")
	}

	if v, has := params["imds_http_tokens"]; has && v != "" {
		if v != "optional" && v != "required" {
			return invalid("imds_http_tokens", "param 'imds_http_tokens' must be 'optional' or 'required'")
		}
	}

	if v, has := params["imds_http_hop_limit"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 64 {
			return invalid("imds_http_hop_limit", "imds_http_hop_limit must be an integer from 1 to 64")
		}
	}

	if v, has := params["pod_security_standard"]; has && v != "" && v != "baseline" && v != "restricted" {
		return invalid("pod_security_standard", "param 'pod_security_standard' must be 'baseline' or 'restricted'")
	}

	if v, has := params["pod_security_mode"]; has && v != "warn" && v != "audit" && v != "enforce" {
		return invalid("pod_security_mode", "param 'pod_security_mode' must be 'warn', 'audit', or 'enforce'")
	}

	if v, has := params["build_registry_scope"]; has && v != "rack" && v != "app" {
		return invalid("build_registry_scope", "param 'build_registry_scope' must be 'rack' or 'app'")
	}

	if v, has := params["api_cert_issuer"]; has && v != "letsencrypt" && v != "self-signed" {
		return invalid("api_cert_issuer", "param 'api_cert_issuer' must be 'letsencrypt' or 'self-signed'")
	}

	if v, has := params["node_capacity_type"]; has && v != "" {
		lower := strings.ToLower(v)
		if lower != "on_demand" && lower != "spot" && lower != "mixed" {
			return invalid("node_capacity_type", "param 'node_capacity_type' must be 'on_demand', 'spot', or 'mixed'")
		}
	}

	if v, has := params["k8s_version_pin"]; has && v != "" && !k8sVersionPinRe.MatchString(v) {
		return invalid("k8s_version_pin", "param 'k8s_version_pin' must be a full Kubernetes version, such as 1.36.6")
	}

	k8sResourceParams := map[string]bool{
		"contour_cpu_request": true, "contour_memory_request": true, "envoy_cpu_request": true,
		"envoy_memory_request": true,
	}
	k8sResourceRe := regexp.MustCompile(`^\d+(\.\d+)?(m|Ki|Mi|Gi|Ti|Pi|Ei)?$`)
	for _, k := range sortedKeys(params) {
		if v := params[k]; k8sResourceParams[k] && v != "" {
			if !k8sResourceRe.MatchString(v) {
				return invalid(k, "param '%s' must be a Kubernetes resource quantity (e.g., '100m', '256Mi', '1Gi')", k)
			}
		}
	}

	if v, has := params["fluentd_memory"]; has && !fluentdMemoryRe.MatchString(v) {
		return invalid("fluentd_memory", "param 'fluentd_memory' must be a whole number of Mi or Gi, such as 200Mi or 1Gi")
	}

	if err := c.validateRouterParams(params, currentParams, provider); err != nil {
		return err
	}

	effectiveRouterType := params["router_type"]
	if effectiveRouterType == "" {
		effectiveRouterType = currentParams["router_type"]
	}

	if effectiveRouterType == "contour" && params["proxy_protocol"] != "" {
		currentPP := currentParams["proxy_protocol"]
		if currentPP == "" {
			currentPP = "false"
		}
		if params["proxy_protocol"] != currentPP {
			c.warn([]string{"router_type", "proxy_protocol"}, "Changing proxy_protocol while router_type=contour causes a traffic interruption of several minutes during the Envoy DaemonSet rollout. Plan this change during a maintenance window.\nAll apps with IP whitelisting must be redeployed after the change.")
		}
	}

	nginxAdditionalConfig := params["nginx_additional_config"]
	if nginxAdditionalConfig == "" {
		nginxAdditionalConfig = currentParams["nginx_additional_config"]
	}
	if effectiveRouterType == "contour" && nginxAdditionalConfig != "" && nginxAdditionalConfig != "null" {
		c.warn([]string{"router_type", "nginx_additional_config"}, "nginx_additional_config has no effect when router_type=contour")
	}
	if effectiveRouterType == "contour" {
		sslCiphers := params["ssl_ciphers"]
		if sslCiphers == "" {
			sslCiphers = currentParams["ssl_ciphers"]
		}
		if sslCiphers != "" && sslCiphers != "null" {
			c.warn([]string{"router_type", "ssl_ciphers"}, "custom ssl_ciphers are not applied when router_type=contour. Envoy uses its built-in cipher suite.")
		}
		sslProtocols := params["ssl_protocols"]
		if sslProtocols == "" {
			sslProtocols = currentParams["ssl_protocols"]
		}
		if sslProtocols != "" && sslProtocols != "null" && sslProtocols != "TLSv1.2 TLSv1.3" {
			c.warn([]string{"router_type", "ssl_protocols"}, "custom ssl_protocols are not applied when router_type=contour. Envoy uses TLS 1.2 minimum.")
		}
	}

	currentRouterType := currentParams["router_type"]
	if currentRouterType == "" || currentRouterType == "null" {
		currentRouterType = "nginx"
	}
	if params["router_type"] != "" && params["router_type"] != currentRouterType && (params["router_type"] == "contour" || RouterType(currentParams["router_type"]) == "contour") {
		c.warn([]string{"router_type"}, "Changing router_type requires redeploying all apps.\nApps will lose connectivity until their next deployment.")
		if params["router_type"] == "contour" {
			c.warn([]string{"router_type"}, "Router access logs will use Envoy default format. The access_log_retention_in_days param will not apply until a follow-up fluentd update.")
		}
	}

	effectivePodSecurityStandard := currentParams["pod_security_standard"]
	if v, ok := params["pod_security_standard"]; ok {
		effectivePodSecurityStandard = v
	}
	effectivePodSecurityMode := currentParams["pod_security_mode"]
	if v, ok := params["pod_security_mode"]; ok {
		effectivePodSecurityMode = v
	}
	if effectivePodSecurityMode == "enforce" && effectivePodSecurityStandard != "" {
		c.warn([]string{"pod_security_mode", "pod_security_standard"}, "pod_security_mode=enforce rejects non-conforming app pods at admission.\nAny service that sets a violating securityContext will fail to deploy.\nrestricted with enforce also rejects default convox pods. Roll out warn, then audit, then enforce.\nAfter leaving enforce, each app namespace keeps enforcing until its next promote. Builds route around this automatically.")
	}

	if v, has := params["access_log_retention_in_days"]; has && v != "" {
		if _, err := strconv.Atoi(v); err != nil {
			return invalid("access_log_retention_in_days", "param 'access_log_retention_in_days' must be an integer")
		}
	}

	if v, has := params["cloudwatch_retention_in_days"]; has && v != "" {
		if !cloudwatchRetentionValues[v] {
			return invalid("cloudwatch_retention_in_days", "param 'cloudwatch_retention_in_days' must be Never or one of the periods AWS allows: %s", strings.Join(cloudwatchRetentionDays, ", "))
		}
	}

	if v, has := params["node_os_maintenance_window"]; has && v != "" && !nodeOSMaintenanceWindowRe.MatchString(v) {
		return invalid("node_os_maintenance_window", "param 'node_os_maintenance_window' must be a day, a start time in UTC and a length from 4h to 24h, such as 'Sunday 06:00 4h'")
	}

	if v, has := params["elasticsearch_disk"]; has {
		if !elasticsearchDiskRe.MatchString(v) {
			return invalid("elasticsearch_disk", "param 'elasticsearch_disk' must be a whole number of Gi and at least 5Gi, such as 20Gi")
		}
		want := resource.MustParse(v)
		if cur, err := resource.ParseQuantity(currentParams["elasticsearch_disk"]); err == nil && !c.overrides(RuleElasticsearchDiskShrink) && want.Cmp(cur) < 0 {
			return refuse(RuleElasticsearchDiskShrink, []string{"elasticsearch_disk"}, nil, "param 'elasticsearch_disk' cannot be below the current %s: the volumes can grow but not shrink (use --force to set it anyway)", currentParams["elasticsearch_disk"])
		}
	}

	if v, has := params["router_log_redact_params"]; has && v != "" {
		nameRe := regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
		names := strings.Split(v, ",")
		for _, n := range names {
			if strings.EqualFold(n, "all") && (n != "all" || len(names) > 1) {
				return invalid("router_log_redact_params", "param 'router_log_redact_params' takes 'all' on its own and in lowercase, or a comma-separated list of names")
			}
			if !nameRe.MatchString(n) {
				return invalid("router_log_redact_params", "param 'router_log_redact_params' has an invalid name %q: use letters, digits, '_', '.' and '-', separated by commas", n)
			}
		}
	}

	if v, has := params["syslog"]; has && v != "" {
		for _, e := range strings.Split(v, ",") {
			if !syslogURLRe.MatchString(strings.Trim(e, " \t")) {
				return invalid("syslog", "param 'syslog' must be tcp://, tcp+tls:// or udp:// followed by a host and optional port, such as tcp+tls://logs.example.com:6514 (got %q)", e)
			}
		}
	}

	// webhook_signing_key: CLI has no admin gate (intentional — Console gates via GraphQL admin check).
	if v, has := params["webhook_signing_key"]; has {
		if err := hmac.ValidateSigningKeys(v); err != nil {
			return invalid("webhook_signing_key", "%s", err)
		}
	}

	// Reject karpenter_* params for non-AWS racks
	if provider != "aws" {
		for _, k := range sortedKeys(params) {
			if strings.HasPrefix(k, "karpenter_") || k == "additional_karpenter_nodepools_config" {
				return refuse(RuleUnsupportedProvider, []string{k}, nil, "karpenter parameters are only supported for AWS racks")
			}
		}
	}

	// karpenter_auth_mode and karpenter_enabled are type=string in TF (not bool).
	// Reject junk values — only "true" or "false" are valid.
	for _, boolishParam := range []string{"eks_access_entries", "karpenter_auth_mode", "karpenter_enabled"} {
		if v, ok := params[boolishParam]; ok && v != "" && v != "true" && v != "false" {
			return invalid(boolishParam, "param '%s' must be 'true' or 'false'", boolishParam)
		}
	}

	if params["eks_access_entries"] == "false" && currentParams["eks_access_entries"] == "true" {
		return refuse(RuleOneWay, []string{"eks_access_entries"}, nil, "eks_access_entries cannot be disabled once enabled (AWS EKS access config migration is one-way)")
	}

	if params["karpenter_auth_mode"] == "false" && currentParams["karpenter_auth_mode"] == "true" {
		return refuse(RuleOneWay, []string{"karpenter_auth_mode"}, nil, "karpenter_auth_mode cannot be disabled once enabled (AWS EKS access config migration is one-way)")
	}

	// karpenter_enabled=true requires karpenter_auth_mode=true — either already
	// applied or being set in the same call.
	if params["karpenter_enabled"] == "true" && !strings.EqualFold(currentParams["karpenter_enabled"], "true") {
		if !strings.EqualFold(currentParams["karpenter_auth_mode"], "true") && params["karpenter_auth_mode"] != "true" {
			return refuse(RuleNeedsParam, []string{"karpenter_enabled", "karpenter_auth_mode"}, map[string]string{"karpenter_auth_mode": "true"}, "karpenter_enabled=true requires karpenter_auth_mode=true.\n  Either include both: convox rack params set karpenter_auth_mode=true karpenter_enabled=true\n  Or set karpenter_auth_mode=true first and wait for the update to complete")
		}
	}

	if params["karpenter_enabled"] == "true" && !strings.EqualFold(currentParams["karpenter_enabled"], "true") {
		currentNCT := strings.ToLower(currentParams["node_capacity_type"])
		if currentNCT != "" && currentNCT != "on_demand" {
			if strings.EqualFold(currentParams["karpenter_auth_mode"], "true") || params["karpenter_auth_mode"] == "true" {
				return refuse(RuleNeedsEarlierUpdate, []string{"karpenter_enabled", "node_capacity_type"}, map[string]string{"node_capacity_type": "ON_DEMAND"}, "karpenter_enabled=true requires node_capacity_type=ON_DEMAND to prevent a node\nscheduling deadlock during node group replacement.\n  Current node_capacity_type is %s. First run:\n    convox rack params set node_capacity_type=ON_DEMAND\n  Wait for the update to complete, then enable Karpenter:\n    convox rack params set karpenter_enabled=true", currentParams["node_capacity_type"])
			}
			return refuse(RuleNeedsEarlierUpdate, []string{"karpenter_enabled", "node_capacity_type"}, map[string]string{"node_capacity_type": "ON_DEMAND"}, "karpenter_enabled=true requires node_capacity_type=ON_DEMAND to prevent a node\nscheduling deadlock during node group replacement.\n  Current node_capacity_type is %s. First run:\n    convox rack params set karpenter_auth_mode=true node_capacity_type=ON_DEMAND\n  Wait for the update to complete, then enable Karpenter:\n    convox rack params set karpenter_enabled=true", currentParams["node_capacity_type"])
		}
		if v, ok := params["node_capacity_type"]; ok && !strings.EqualFold(v, "on_demand") {
			return refuse(RuleInvalidValue, []string{"karpenter_enabled", "node_capacity_type"}, nil, "karpenter_enabled=true requires node_capacity_type=ON_DEMAND to prevent a node\nscheduling deadlock during node group replacement.\n  Cannot set node_capacity_type=%s in the same call as karpenter_enabled=true.\n  Set node_capacity_type=ON_DEMAND first, wait for the update to complete, then enable Karpenter", v)
		}
	}

	if strings.EqualFold(currentParams["karpenter_enabled"], "true") && params["karpenter_enabled"] != "false" {
		if v, ok := params["node_capacity_type"]; ok && !strings.EqualFold(v, "on_demand") {
			return refuse(RuleInvalidValue, []string{"karpenter_enabled", "node_capacity_type"}, nil, "node_capacity_type cannot be set to %s while Karpenter is enabled.\n  Karpenter requires ON_DEMAND system nodes. To use %s capacity, disable\n  Karpenter first: convox rack params set karpenter_enabled=false", v, v)
		}
	}

	if params["karpenter_enabled"] == "true" && !strings.EqualFold(currentParams["karpenter_enabled"], "true") &&
		strings.EqualFold(currentParams["high_availability"], "false") {
		ltParams := []string{
			"gpu_tag_enable",
			"imds_http_tokens",
			"imds_http_hop_limit",
			"imds_tags_enable",
			"ebs_volume_encryption_enabled",
			"user_data",
			"user_data_url",
			"kubelet_registry_pull_qps",
			"kubelet_registry_burst",
			"key_pair_name",
			"fast_image_pull_enable",
			"node_volume_iops",
			"node_volume_throughput",
			"karpenter_node_volume_iops",
			"karpenter_node_volume_throughput",
		}
		var conflicts []string
		for _, p := range ltParams {
			if _, ok := params[p]; ok {
				conflicts = append(conflicts, p)
			}
		}
		if len(conflicts) > 0 {
			needs := map[string]string{}
			for _, p := range conflicts {
				needs[p] = ""
			}
			return refuse(RuleNeedsEarlierUpdate, append(conflicts, "karpenter_enabled"), needs, "cannot change launch template settings in the same call as karpenter_enabled=true on\n  a non-HA rack (single node). These params trigger a node rolling update that can\n  deadlock with the Karpenter taint on undersized nodes:\n    %s\n  Set them in a separate call first, wait for the update to complete, then enable Karpenter",
				strings.Join(conflicts, ", "))
		}
	}

	// gpu_observability_enable requires nvidia_device_plugin_enable (DCGM needs the device plugin socket).
	// GKE manages the device plugin on GCP, so the requirement applies only to self-managed providers.
	if provider != "gcp" && params["gpu_observability_enable"] == "true" && currentParams["gpu_observability_enable"] != "true" {
		if currentParams["nvidia_device_plugin_enable"] != "true" && params["nvidia_device_plugin_enable"] != "true" {
			return refuse(RuleNeedsParam, []string{"gpu_observability_enable", "nvidia_device_plugin_enable"}, map[string]string{"nvidia_device_plugin_enable": "true"}, "gpu_observability_enable=true requires nvidia_device_plugin_enable=true.\n  Set both in the same `convox rack params set` invocation, or enable\n  the device plugin first.")
		}
	}

	// ecr_docker_hub_cache=true requires docker_hub_username and docker_hub_password —
	// either already applied or being set in the same call. AWS ECR pull-through
	// cache rules require authenticated Docker Hub credentials.
	if params["ecr_docker_hub_cache"] == "true" && currentParams["ecr_docker_hub_cache"] != "true" {
		hasUsername := (currentParams["docker_hub_username"] != "" || params["docker_hub_username"] != "")
		hasPassword := (currentParams["docker_hub_password"] != "" || params["docker_hub_password"] != "")
		if !hasUsername || !hasPassword {
			needs := map[string]string{}
			if !hasUsername {
				needs["docker_hub_username"] = ""
			}
			if !hasPassword {
				needs["docker_hub_password"] = ""
			}
			return refuse(RuleNeedsParam, []string{"ecr_docker_hub_cache", "docker_hub_username", "docker_hub_password"}, needs, "ecr_docker_hub_cache=true requires docker_hub_username and docker_hub_password.\n  Set all three: convox rack params set ecr_docker_hub_cache=true docker_hub_username=USER docker_hub_password=TOKEN\n  Or set docker_hub_username and docker_hub_password first")
		}
	}

	if v, has := params["karpenter_node_volume_type"]; has && v != "" {
		validVolTypes := map[string]bool{"gp2": true, "gp3": true, "io1": true, "io2": true}
		if !validVolTypes[v] {
			return invalid("karpenter_node_volume_type", "param 'karpenter_node_volume_type' must be gp2, gp3, io1, or io2")
		}
	}

	if v, has := params["karpenter_node_os"]; has && v != "" {
		lower := strings.ToLower(v)
		if lower != "al2023" && lower != "bottlerocket" {
			return invalid("karpenter_node_os", "param 'karpenter_node_os' must be 'al2023' or 'bottlerocket'")
		}
		params["karpenter_node_os"] = lower
	}

	// Karpenter parameter validation
	// When enabling Karpenter, temporarily inject current params for re-validation so stale
	// invalid values saved during a previous karpenter_enabled=false call are caught.
	// Injected keys are removed after validation to avoid sending them to UpdateParams.
	var karpenterInjectedKeys []string
	if params["karpenter_enabled"] == "true" {
		karpenterRevalidateKeys := []string{
			"karpenter_arch",
			"karpenter_capacity_types", "karpenter_cpu_limit", "karpenter_memory_limit_gb",
			"karpenter_consolidate_after", "karpenter_build_consolidate_after",
			"karpenter_node_expiry", "karpenter_disruption_budget_nodes",
			"karpenter_build_disruption_budget_nodes",
			"karpenter_build_capacity_types", "karpenter_build_cpu_limit",
			"karpenter_build_memory_limit_gb", "karpenter_node_taints",
			"karpenter_node_labels", "karpenter_build_node_labels",
			"karpenter_build_imds_tokens", "karpenter_build_imds_hop_limit",
			"karpenter_ami_alias", "karpenter_system_node_min_count_per_az",
		}
		for _, rk := range karpenterRevalidateKeys {
			if _, inCall := params[rk]; !inCall {
				if cv, exists := currentParams[rk]; exists && cv != "" {
					params[rk] = cv
					karpenterInjectedKeys = append(karpenterInjectedKeys, rk)
				}
			}
		}
	}
	if v, ok := params["karpenter_arch"]; ok && v != "" {
		for _, arch := range strings.Split(v, ",") {
			arch = strings.TrimSpace(arch)
			if arch != "amd64" && arch != "arm64" {
				return invalid("karpenter_arch", "invalid karpenter architecture: %s (must be amd64 or arm64)", arch)
			}
		}
	}

	if provider == "aws" {
		if v, ok := params["node_type"]; ok {
			if err := validateInstanceTypeList("node_type", v); err != nil {
				return err
			}
		}
		if v, ok := params["build_node_type"]; ok && strings.Contains(v, ",") {
			return invalid("build_node_type", "build_node_type takes a single instance type; use node_type for a list")
		}
	}

	if v := params["node_type"]; armMachineType(provider, v) {
		if !c.overrides(RuleNodeTypeArm) {
			return refuse(RuleNodeTypeArm, []string{"node_type"}, nil, "param 'node_type' %s is an Arm machine type; the primary node pool must stay x86\n"+
				"  Add Arm nodes with additional_node_groups_config instead.\n"+
				"  Re-run with --force to proceed", v)
		}
		impact := "Elasticsearch, the rack log store, has no Arm image and will not run"
		if provider == "gcp" {
			impact = "GKE taints Arm nodes, so rack services cannot schedule there and the rack goes offline without another x86 node group"
		}
		c.warnOverridden(RuleNodeTypeArm, []string{"node_type"}, "node_type %s is an Arm machine type. %s.", v, impact)
	}

	if err := validateKarpenterArchFamilies(params, currentParams); err != nil {
		return err
	}

	for _, k := range sortedKeys(params) {
		v := params[k]
		if !boolParams[k] || v == "" {
			continue
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			return invalid(k, "param '%s' must be 'true' or 'false' (got %q)", k, v)
		}
		// Canonicalize to "true"/"false" for consistent vars.json storage.
		params[k] = strconv.FormatBool(b)
	}

	if err := validateKedaHttpParams(params, currentParams); err != nil {
		return err
	}

	if params["app_rack_url_disable"] == "true" {
		c.warn([]string{"app_rack_url_disable"}, "running app processes keep RACK_URL until each app's next deploy. Apps that call the rack API through RACK_URL lose access and need their own, set with 'convox env set'.")
	}

	if params["router_user_snippets_disable"] == "true" {
		c.warn([]string{"router_user_snippets_disable"}, "apps already using -snippet ingress annotations keep them until their next deploy, which is then refused. Remove the annotations first.")

		appRackURL := params["app_rack_url_disable"]
		if appRackURL == "" {
			appRackURL = currentParams["app_rack_url_disable"]
		}
		if appRackURL != "true" {
			c.warn([]string{"router_user_snippets_disable", "app_rack_url_disable"}, "router_user_snippets_disable does not stop apps that call the rack API through RACK_URL. Set app_rack_url_disable=true as well.")
		}
	}

	if params["build_registry_scope"] == "app" {
		effective := func(k string) string {
			if v, ok := params[k]; ok {
				return v
			}
			return currentParams[k]
		}

		related := []string{"app_rack_url_disable"}
		if provider == "aws" {
			related = append(related, "pod_imds_block_enabled", "build_imds_block_enabled")
		}

		missing := []string{}
		for _, k := range related {
			if effective(k) != "true" {
				missing = append(missing, k+"=true")
			}
		}
		if effectivePodSecurityStandard == "" {
			missing = append(missing, "pod_security_standard=baseline")
		}
		if effectivePodSecurityMode != "enforce" {
			missing = append(missing, "pod_security_mode=enforce")
		}

		if len(missing) > 0 {
			c.warn(append(related, "build_registry_scope", "pod_security_standard", "pod_security_mode"), "build_registry_scope=app covers registry access only. To separate apps further, also set %s.", strings.Join(missing, " "))
		}
	}

	certIssuer, setsCertIssuer := params["api_cert_issuer"]
	if !setsCertIssuer {
		certIssuer = currentParams["api_cert_issuer"]
	}
	if certIssuer == "self-signed" {
		if currentParams["api_cert_issuer"] != "self-signed" {
			c.warn([]string{"api_cert_issuer"}, "clients that check the rack API certificate refuse one from the rack's own CA. That includes builds and deploys with --external, and, on a rack you log in to directly, the Python SDK and kubectl with the rack's kubeconfig. Other convox commands and the Console do not check it.")
		}

		certDuration, setsCertDuration := params["cert_duration"]
		if !setsCertDuration {
			certDuration = currentParams["cert_duration"]
		}
		migration := params["router_migration"]
		if migration == "" {
			migration = currentParams["router_migration"]
		}
		nginx := effectiveRouterType != "envoy-gateway" || migration != "complete"
		if d, err := time.ParseDuration(certDuration); err == nil && d < 720*time.Hour && nginx && (setsCertIssuer || setsCertDuration) {
			c.warn([]string{"api_cert_issuer", "cert_duration", "router_type", "router_migration"}, "a cert_duration under 720h with api_cert_issuer=self-signed renews the rack API certificate less than 10 days before it expires, and nginx logs an expiry line on every configuration sync in that time. Set cert_duration to 720h or more.")
		}
	}

	if provider == "aws" {
		effectiveFluentd := params["fluentd_disable"]
		if effectiveFluentd == "" {
			effectiveFluentd = currentParams["fluentd_disable"]
		}
		effectiveCloudwatch := params["cloudwatch_disable"]
		if effectiveCloudwatch == "" {
			effectiveCloudwatch = currentParams["cloudwatch_disable"]
		}
		effectiveAppCloudwatch := params["app_cloudwatch_disable"]
		if effectiveAppCloudwatch == "" {
			effectiveAppCloudwatch = currentParams["app_cloudwatch_disable"]
		}
		if params["cloudwatch_disable"] == "true" && effectiveFluentd != "true" && effectiveAppCloudwatch != "true" {
			c.warn([]string{"cloudwatch_disable", "fluentd_disable", "app_cloudwatch_disable"}, "cloudwatch_disable stops Convox rack-side CloudWatch writes and makes 'convox logs' return empty, but fluentd is still enabled and will keep shipping application logs to CloudWatch and creating /convox/<rack>/<app> groups. To stop CloudWatch entirely, also set fluentd_disable=true.")
		}
		if params["fluentd_disable"] == "true" && effectiveCloudwatch != "true" && effectiveAppCloudwatch != "true" {
			c.warn([]string{"cloudwatch_disable", "fluentd_disable", "app_cloudwatch_disable"}, "disabling fluentd stops application logs, but the rack still creates an empty CloudWatch log group per app (/convox/<rack>/<app>). Set app_cloudwatch_disable=true to prevent them while keeping 'convox rack logs', or cloudwatch_disable=true to stop all rack CloudWatch.")
		}
		if (params["app_cloudwatch_disable"] == "true" && effectiveCloudwatch == "true") ||
			(params["cloudwatch_disable"] == "true" && effectiveAppCloudwatch == "true") {
			c.warn([]string{"cloudwatch_disable", "app_cloudwatch_disable"}, "cloudwatch_disable also covers the rack system log group, so 'convox rack logs' stays empty while it is set. Set cloudwatch_disable=false to get the rack view back.")
		}
	}

	if v, ok := params["karpenter_capacity_types"]; ok && v != "" {
		for _, ct := range strings.Split(v, ",") {
			ct = strings.TrimSpace(ct)
			if ct != "on-demand" && ct != "spot" {
				return invalid("karpenter_capacity_types", "invalid karpenter capacity type: %s (must be on-demand or spot)", ct)
			}
		}
	}

	if v, ok := params["karpenter_cpu_limit"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("karpenter_cpu_limit", "karpenter_cpu_limit must be a positive integer")
		}
	}

	if v, ok := params["karpenter_memory_limit_gb"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("karpenter_memory_limit_gb", "karpenter_memory_limit_gb must be a positive integer")
		}
	}

	if v, ok := params["karpenter_system_node_min_count_per_az"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > KarpenterSystemNodeMaxPerAZ {
			return invalid("karpenter_system_node_min_count_per_az", "karpenter_system_node_min_count_per_az must be an integer from 1 to %d", KarpenterSystemNodeMaxPerAZ)
		}
	}

	if v, ok := params["cost_tracking_history_days"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 31 || n > 400 {
			return invalid("cost_tracking_history_days", "cost_tracking_history_days must be an integer from 31 to 400")
		}
	}

	durationRe := regexp.MustCompile(`^\d+[smh]$`)
	for _, dk := range []string{"karpenter_consolidate_after", "karpenter_build_consolidate_after"} {
		if v, ok := params[dk]; ok && v != "" {
			if !durationRe.MatchString(v) {
				return invalid(dk, "%s must be a duration like 30s, 5m, or 1h", dk)
			}
		}
	}

	if v, ok := params["karpenter_node_expiry"]; ok && v != "" {
		expiryRe := regexp.MustCompile(`^\d+h$`)
		if v != "Never" && !expiryRe.MatchString(v) {
			return invalid("karpenter_node_expiry", "karpenter_node_expiry must be a duration like 720h or Never")
		}
	}

	// Pattern matches the Karpenter NodePool CRD validation for disruption budgets,
	// so an out-of-range percentage fails here instead of at terraform apply.
	budgetRe := regexp.MustCompile(`^((100|[0-9]{1,2})%|[0-9]+)$`)
	for _, bk := range []string{"karpenter_disruption_budget_nodes", "karpenter_build_disruption_budget_nodes"} {
		if v, ok := params[bk]; ok && v != "" {
			if !budgetRe.MatchString(v) {
				return invalid(bk, "%s must be a node count or a percentage from 0%% to 100%% (e.g. 100%%)", bk)
			}
		}
	}

	amiAliasRe := regexp.MustCompile(`^al2023@(latest|v[0-9]{8})$`)
	if v, ok := params["karpenter_ami_alias"]; ok && v != "" {
		if !amiAliasRe.MatchString(v) {
			return invalid("karpenter_ami_alias", "karpenter_ami_alias pins AL2023 node pools and must be al2023@latest or al2023@vYYYYMMDD (e.g. al2023@v20260828)")
		}
	}

	if v, ok := params["karpenter_build_capacity_types"]; ok && v != "" {
		for _, ct := range strings.Split(v, ",") {
			ct = strings.TrimSpace(ct)
			if ct != "on-demand" && ct != "spot" {
				return invalid("karpenter_build_capacity_types", "invalid karpenter build capacity type: %s (must be on-demand or spot)", ct)
			}
		}
	}

	if v, ok := params["karpenter_build_cpu_limit"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("karpenter_build_cpu_limit", "karpenter_build_cpu_limit must be a positive integer")
		}
	}

	if v, ok := params["karpenter_build_memory_limit_gb"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("karpenter_build_memory_limit_gb", "karpenter_build_memory_limit_gb must be a positive integer")
		}
	}

	if v, ok := params["karpenter_build_imds_tokens"]; ok && v != "" {
		if v != "optional" && v != "required" {
			return invalid("karpenter_build_imds_tokens", "param 'karpenter_build_imds_tokens' must be 'optional' or 'required'")
		}
	}

	if v, ok := params["karpenter_build_imds_hop_limit"]; ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 64 {
			return invalid("karpenter_build_imds_hop_limit", "karpenter_build_imds_hop_limit must be an integer from 0 to 64")
		}
	}

	// Validate karpenter_node_taints format: key=value:Effect (same check as KarpenterNodePoolConfigParam.Validate)
	if v, ok := params["karpenter_node_taints"]; ok && v != "" {
		if strings.Contains(v, `"`) {
			return invalid("karpenter_node_taints", "karpenter_node_taints: taint keys and values must not contain double quotes")
		}
		validEffects := map[string]bool{"NoSchedule": true, "PreferNoSchedule": true, "NoExecute": true}
		for _, t := range strings.Split(v, ",") {
			t = strings.TrimSpace(t)
			colonParts := strings.SplitN(t, ":", 2)
			if len(colonParts) != 2 || colonParts[0] == "" {
				return invalid("karpenter_node_taints", "invalid karpenter_node_taints entry '%s', use format key=value:Effect or key:Effect", t)
			}
			if !validEffects[colonParts[1]] {
				return invalid("karpenter_node_taints", "invalid karpenter_node_taints effect '%s' (must be NoSchedule, PreferNoSchedule, or NoExecute)", colonParts[1])
			}
		}
	}

	// Reject Convox-reserved label keys and double quotes in label values
	reservedWorkloadLabels := map[string]bool{"convox.io/nodepool": true}
	if v, ok := params["karpenter_node_labels"]; ok && v != "" {
		if strings.Contains(v, `"`) {
			return invalid("karpenter_node_labels", "karpenter_node_labels: label keys and values must not contain double quotes")
		}
		for _, pair := range strings.Split(v, ",") {
			k := strings.TrimSpace(strings.SplitN(pair, "=", 2)[0])
			if reservedWorkloadLabels[k] {
				return invalid("karpenter_node_labels", "karpenter_node_labels: '%s' is a Convox-reserved label key and cannot be overridden", k)
			}
		}
	}

	reservedBuildLabels := map[string]bool{"convox-build": true, "convox.io/nodepool": true}
	if v, ok := params["karpenter_build_node_labels"]; ok && v != "" {
		if strings.Contains(v, `"`) {
			return invalid("karpenter_build_node_labels", "karpenter_build_node_labels: label keys and values must not contain double quotes")
		}
		for _, pair := range strings.Split(v, ",") {
			k := strings.TrimSpace(strings.SplitN(pair, "=", 2)[0])
			if reservedBuildLabels[k] {
				return invalid("karpenter_build_node_labels", "karpenter_build_node_labels: '%s' is a Convox-reserved label key and cannot be overridden", k)
			}
		}
	}

	// Remove temporarily-injected currentParams keys so they aren't sent to UpdateParams
	for _, rk := range karpenterInjectedKeys {
		delete(params, rk)
	}

	// Normalize empty values for JSON config params — users clear with param= or param=""
	// but TF needs valid base64-encoded JSON (empty array or empty object).
	for _, k := range []string{"additional_node_groups_config", "additional_build_groups_config", "additional_karpenter_nodepools_config", "karpenter_node_overlays_config"} {
		if v, ok := params[k]; ok && (v == "" || v == `""`) {
			params[k] = base64.StdEncoding.EncodeToString([]byte("[]"))
		}
	}
	if v, ok := params["karpenter_config"]; ok && (v == "" || v == `""`) {
		params["karpenter_config"] = base64.StdEncoding.EncodeToString([]byte("{}"))
	}

	ngKeys := []string{"additional_node_groups_config", "additional_build_groups_config"}
	for _, k := range ngKeys {
		if params[k] != "" {
			var err error
			cfgData := []byte(params[k])
			if strings.HasSuffix(params[k], ".json") {
				cfgData, err = c.readFile(params[k])
				if err != nil {
					return invalid(k, "invalid param '%s' value, failed to read the file: %s", k, err)
				}
			} else if !strings.HasPrefix(params[k], "[") {
				data, err := base64.StdEncoding.DecodeString(params[k])
				if err != nil {
					return invalid(k, "invalid param '%s' value: %s", k, err)
				}

				cfgData = data
			}

			nCfgs := AdditionalNodeGroups{}
			if err := json.Unmarshal(cfgData, &nCfgs); err != nil {
				return invalid(k, "%s", err)
			}

			// Preserve existing ids from currentParams when new config omits them.
			// This prevents Terraform for_each key changes (destroy+create cycles)
			// when a user modifies config without specifying ids.
			hasNilId := false
			for i := range nCfgs {
				if nCfgs[i].Id == nil {
					hasNilId = true
					break
				}
			}
			if hasNilId && currentParams[k] != "" {
				var existingData []byte
				if decoded, err := base64.StdEncoding.DecodeString(currentParams[k]); err == nil {
					existingData = decoded
				} else {
					existingData = []byte(currentParams[k])
				}
				var existing AdditionalNodeGroups
				if err := json.Unmarshal(existingData, &existing); err == nil {
					for i := range nCfgs {
						if nCfgs[i].Id != nil {
							continue
						}
						if i < len(existing) {
							if existing[i].Id != nil {
								nCfgs[i].Id = existing[i].Id
							} else {
								// Legacy entry without id — use 0-based index to match Terraform's idx default
								nCfgs[i].Id = options.Int(i)
							}
						}
					}
				}
			}

			if err := nCfgs.Validate(provider); err != nil {
				return invalid(k, "%s", err)
			}

			if provider == "azure" {
				for i := range nCfgs {
					ng := &nCfgs[i]
					if !armMachineType(provider, ng.Type) || (ng.CapacityType != nil && strings.EqualFold(*ng.CapacityType, "spot")) {
						continue
					}
					if k == "additional_build_groups_config" {
						c.warn([]string{k}, "%s type %s is an Arm machine type. Builds of apps without the BuildArch app parameter can run on it and produce Arm-only images.", k, ng.Type)
					} else if ng.Dedicated == nil || !*ng.Dedicated {
						c.warn([]string{k}, "%s type %s is an Arm machine type without dedicated: true. Pods with x86-only images can schedule on it and fail to start.", k, ng.Type)
					}
				}
			}

			sort.Slice(nCfgs, func(i, j int) bool {
				if nCfgs[i].Id == nil || nCfgs[j].Id == nil {
					return true
				}
				return *nCfgs[i].Id < *nCfgs[j].Id
			})

			data, err := json.Marshal(nCfgs)
			if err != nil {
				return invalid(k, "failed to process params '%s': %s", k, err)
			}
			params[k] = base64.StdEncoding.EncodeToString(data)
		}
	}

	// Preflight check: warn if enabling Karpenter with non-dedicated additional node groups
	karpenterBeingEnabled := params["karpenter_enabled"] == "true"
	karpenterAlreadyEnabled := currentParams["karpenter_enabled"] == "true" && params["karpenter_enabled"] != "false"
	if karpenterBeingEnabled || karpenterAlreadyEnabled {
		// Use the config from this call if provided, otherwise check current state
		ngConfig := params["additional_node_groups_config"]
		if ngConfig == "" {
			ngConfig = currentParams["additional_node_groups_config"]
		}
		if ngConfig != "" {
			var ngCfgData []byte
			if decoded, err := base64.StdEncoding.DecodeString(ngConfig); err == nil {
				ngCfgData = decoded
			} else {
				ngCfgData = []byte(ngConfig)
			}
			var ngs AdditionalNodeGroups
			if err := json.Unmarshal(ngCfgData, &ngs); err == nil {
				for i := range ngs {
					if ngs[i].Dedicated == nil || !*ngs[i].Dedicated {
						return refuse(RuleNeedsParam, []string{"karpenter_enabled", "additional_node_groups_config"}, map[string]string{"additional_node_groups_config": ""}, "karpenter_enabled=true requires all additional node groups to have dedicated=true to prevent scheduling overlap with Karpenter workload nodes; update your additional_node_groups_config to set dedicated=true on all groups, or include the updated config in the same call")
					}
				}
			}
		}
	}

	// Karpenter custom NodePools config (same pattern as additional_node_groups_config)
	if params["additional_karpenter_nodepools_config"] != "" {
		k := "additional_karpenter_nodepools_config"
		var err error
		cfgData := []byte(params[k])
		if strings.HasSuffix(params[k], ".json") {
			cfgData, err = c.readFile(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value, failed to read the file: %s", k, err)
			}
		} else if !strings.HasPrefix(params[k], "[") {
			data, err := base64.StdEncoding.DecodeString(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value: %s", k, err)
			}
			cfgData = data
		}

		npCfgs := KarpenterNodePools{}
		if err := json.Unmarshal(cfgData, &npCfgs); err != nil {
			return invalid(k, "invalid karpenter nodepools config: %s", err)
		}

		if err := npCfgs.Validate(); err != nil {
			return invalid(k, "%s", err)
		}

		sort.Slice(npCfgs, func(i, j int) bool {
			return npCfgs[i].Name < npCfgs[j].Name
		})

		data, err := json.Marshal(npCfgs)
		if err != nil {
			return invalid(k, "failed to process param '%s': %s", k, err)
		}
		params[k] = base64.StdEncoding.EncodeToString(data)
	}

	if err := validateNativeBuilds(params, currentParams); err != nil {
		return err
	}

	if err := c.validateNodePoolRemoval(params, currentParams); err != nil {
		return err
	}

	if provider == "aws" {
		if err := c.validateNodeVolumeParams(params, currentParams); err != nil {
			return err
		}
		if err := c.validateFastImagePull(params, currentParams); err != nil {
			return err
		}
		if err := c.validateControlPlanePrivateSubnets(params, currentParams); err != nil {
			return err
		}
		if err := c.validateImdsHopLimit(params, currentParams); err != nil {
			return err
		}
	}

	// karpenter_node_overlays_config: validate NodeOverlay entries and re-encode
	if params["karpenter_node_overlays_config"] != "" {
		k := "karpenter_node_overlays_config"
		var err error
		cfgData := []byte(params[k])
		if strings.HasSuffix(params[k], ".json") {
			cfgData, err = c.readFile(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value, failed to read the file: %s", k, err)
			}
		} else if !strings.HasPrefix(params[k], "[") {
			data, err := base64.StdEncoding.DecodeString(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value: %s", k, err)
			}
			cfgData = data
		}

		const maxKarpenterNodeOverlaysSize = 64 * 1024
		if len(cfgData) > maxKarpenterNodeOverlaysSize {
			return invalid(k, "karpenter_node_overlays_config exceeds maximum size of 64KB (%d bytes)", len(cfgData))
		}

		overlays := KarpenterNodeOverlays{}
		if err := json.Unmarshal(cfgData, &overlays); err != nil {
			return invalid(k, "invalid karpenter_node_overlays_config JSON: %s", err)
		}

		if err := overlays.Validate(); err != nil {
			return invalid(k, "%s", err)
		}

		sort.Slice(overlays, func(i, j int) bool {
			return overlays[i].Name < overlays[j].Name
		})

		data, err := json.Marshal(overlays)
		if err != nil {
			return invalid(k, "failed to process param '%s': %s", k, err)
		}
		params[k] = base64.StdEncoding.EncodeToString(data)
	}

	// karpenter_config — validate JSON and block protected fields
	if params["karpenter_config"] != "" {
		k := "karpenter_config"
		var err error
		cfgData := []byte(params[k])
		if strings.HasSuffix(params[k], ".json") {
			cfgData, err = c.readFile(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value, failed to read the file: %s", k, err)
			}
		} else if !strings.HasPrefix(params[k], "{") {
			data, err := base64.StdEncoding.DecodeString(params[k])
			if err != nil {
				return invalid(k, "invalid param '%s' value: %s", k, err)
			}
			cfgData = data
		}

		const maxKarpenterConfigSize = 64 * 1024 // 64 KB
		if len(cfgData) > maxKarpenterConfigSize {
			return invalid(k, "karpenter_config exceeds maximum size of 64KB (%d bytes)", len(cfgData))
		}

		var config map[string]interface{}
		if err := json.Unmarshal(cfgData, &config); err != nil {
			return invalid(k, "invalid karpenter_config JSON: %s", err)
		}

		// Only nodePool and ec2NodeClass sections are allowed
		for _, key := range sortedKeys(config) {
			if key != "nodePool" && key != "ec2NodeClass" {
				return invalid(k, "karpenter_config: unknown top-level key '%s' (allowed: nodePool, ec2NodeClass)", key)
			}
		}

		// Block protected EC2NodeClass fields that would break infrastructure
		if ec2Val, exists := config["ec2NodeClass"]; exists {
			ec2, ok := ec2Val.(map[string]interface{})
			if !ok {
				return invalid(k, "karpenter_config: ec2NodeClass must be a JSON object")
			}
			blocked := []string{"role", "instanceProfile", "subnetSelectorTerms", "securityGroupSelectorTerms"}
			for _, field := range blocked {
				if _, exists := ec2[field]; exists {
					return invalid(k, "karpenter_config: ec2NodeClass.%s is managed by Convox and cannot be overridden", field)
				}
			}

			if familyVal, exists := ec2["amiFamily"]; exists {
				family, ok := familyVal.(string)
				if !ok {
					return invalid(k, "karpenter_config: ec2NodeClass.amiFamily must be a string")
				}
				if !karpenterAmiFamilies[family] {
					return invalid(k, "karpenter_config: ec2NodeClass.amiFamily '%s' is not a valid AMI family", family)
				}
				termsVal, exists := ec2["amiSelectorTerms"]
				if !exists {
					return invalid(k, "karpenter_config: ec2NodeClass.amiFamily requires ec2NodeClass.amiSelectorTerms")
				}
				terms, ok := termsVal.([]interface{})
				if !ok {
					return invalid(k, "karpenter_config: ec2NodeClass.amiSelectorTerms must be a JSON array")
				}
				if len(terms) == 0 {
					return invalid(k, "karpenter_config: ec2NodeClass.amiSelectorTerms must not be empty")
				}
				if _, exists := ec2["userData"]; family == "Custom" && !exists {
					return invalid(k, "karpenter_config: ec2NodeClass.amiFamily 'Custom' requires ec2NodeClass.userData, Karpenter generates none")
				}
			}

			// Block reserved tag keys in ec2NodeClass.tags (Name/Rack are forced by Convox)
			if tagsVal, exists := ec2["tags"]; exists {
				tags, ok := tagsVal.(map[string]interface{})
				if !ok {
					return invalid(k, "karpenter_config: ec2NodeClass.tags must be a JSON object")
				}
				reservedTags := []string{"name", "rack"}
				for _, tagKey := range sortedKeys(tags) {
					if slices.Contains(reservedTags, strings.ToLower(tagKey)) {
						return invalid(k, "karpenter_config: reserved tag key '%s' is not allowed in ec2NodeClass.tags (managed by Convox)", tagKey)
					}
				}
			}
		}

		// Block protected NodePool fields
		if npVal, exists := config["nodePool"]; exists {
			np, ok := npVal.(map[string]interface{})
			if !ok {
				return invalid(k, "karpenter_config: nodePool must be a JSON object")
			}
			if tmplVal, exists := np["template"]; exists {
				tmpl, ok := tmplVal.(map[string]interface{})
				if !ok {
					return invalid(k, "karpenter_config: nodePool.template must be a JSON object")
				} else {
					// Block reserved labels in nodePool.template.metadata.labels
					if metaVal, exists := tmpl["metadata"]; exists {
						meta, ok := metaVal.(map[string]interface{})
						if !ok {
							return invalid(k, "karpenter_config: nodePool.template.metadata must be a JSON object")
						}
						if labelsVal, exists := meta["labels"]; exists {
							labels, ok := labelsVal.(map[string]interface{})
							if !ok {
								return invalid(k, "karpenter_config: nodePool.template.metadata.labels must be a JSON object")
							}
							reservedConfigLabels := []string{"convox.io/nodepool"}
							for labelKey := range labels {
								for _, reserved := range reservedConfigLabels {
									if labelKey == reserved {
										return invalid(k, "karpenter_config: '%s' is a Convox-reserved label and cannot be overridden in nodePool.template.metadata.labels", labelKey)
									}
								}
							}
						}
					}
					if specVal, exists := tmpl["spec"]; exists {
						spec, ok := specVal.(map[string]interface{})
						if !ok {
							return invalid(k, "karpenter_config: nodePool.template.spec must be a JSON object")
						} else {
							if _, exists := spec["nodeClassRef"]; exists {
								return invalid(k, "karpenter_config: nodePool.template.spec.nodeClassRef is managed by Convox and cannot be overridden")
							}
							if reqVal, exists := spec["requirements"]; exists {
								reqs, ok := reqVal.([]interface{})
								if !ok {
									return invalid(k, "karpenter_config: nodePool.template.spec.requirements must be a JSON array")
								}
								if len(reqs) == 0 {
									return invalid(k, "karpenter_config: nodePool.template.spec.requirements must not be empty (Karpenter needs at least one requirement to provision nodes)")
								}
							}
						}
					}
				}
			}
		}

		// Re-encode to base64 for storage (normalized)
		data, err := json.Marshal(config)
		if err != nil {
			return invalid(k, "failed to process karpenter_config: %s", err)
		}
		params[k] = base64.StdEncoding.EncodeToString(data)
	}

	if err := c.validateKarpenterDisruptionWindow(params, currentParams); err != nil {
		return err
	}

	if err := validateSandboxParams(params); err != nil {
		return err
	}

	if msg := sandboxNetworkPolicyWarning(params, currentParams); msg != "" {
		c.warn([]string{"network_policy_enable", "sandbox_runtime_classes", "sandbox_storage_class", "additional_node_groups_config", "additional_karpenter_nodepools_config"}, "%s", msg)
	}

	// prometheus_url: SSRF-guarded validation (rejects private/loopback, allows *.svc.cluster.local).
	if v, has := params["prometheus_url"]; has && v != "" {
		if err := validator.ValidateExternalURL(v, nil); err != nil {
			return invalid("prometheus_url", "prometheus_url: %s; see docs/configuration/rack-parameters/aws/prometheus_url.md for the in-cluster %s recipe", err, validator.InClusterSuffix)
		}
	}

	// dcgm_scrape_interval: bounded duration (15s-300s). Empty falls back to TF default 15s.
	if v, has := params["dcgm_scrape_interval"]; has && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return invalid("dcgm_scrape_interval", "dcgm_scrape_interval: must be a valid duration (e.g. '15s', '30s', '60s'): %s", err)
		}
		if d < 15*time.Second || d > 5*time.Minute {
			return invalid("dcgm_scrape_interval", "dcgm_scrape_interval: must be between 15s and 300s (got %s)", v)
		}
	}

	// release_watcher_gc_interval: bounded duration (60s-1h). Empty falls back to provider package default 5m.
	if v, has := params["release_watcher_gc_interval"]; has && v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return invalid("release_watcher_gc_interval", "release_watcher_gc_interval: must be a valid duration (e.g. '60s', '5m', '1h'): %s", err)
		}
		if d < 60*time.Second || d > time.Hour {
			return invalid("release_watcher_gc_interval", "release_watcher_gc_interval: must be between 60s and 1h (got %s)", v)
		}
	}

	// scale_down_utilization_percentage: CAS --scale-down-utilization-threshold as a whole percentage.
	if v, has := params["scale_down_utilization_percentage"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return invalid("scale_down_utilization_percentage", "scale_down_utilization_percentage: must be an integer between 1 and 100 (got %q)", v)
		}
	}

	// gpu_metrics_max_pods: positive integer, hard cap 500 to prevent operator from defeating the DoS bound.
	if v, has := params["gpu_metrics_max_pods"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("gpu_metrics_max_pods", "gpu_metrics_max_pods: must be a positive integer (got %q)", v)
		}
		if n > 500 {
			return invalid("gpu_metrics_max_pods", "gpu_metrics_max_pods: must be at most 500 (got %d)", n)
		}
	}

	// deploy_progress_deadline: 0 to leave unset, otherwise 30-21600 seconds.
	if v, has := params["deploy_progress_deadline"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return invalid("deploy_progress_deadline", "deploy_progress_deadline: must be an integer (got %q)", v)
		}
		if n != 0 && (n < manifest.ProgressDeadlineFloor || n > manifest.ProgressDeadlineCeiling) {
			return invalid("deploy_progress_deadline", "deploy_progress_deadline: must be 0 or between %d and %d seconds (got %d)", manifest.ProgressDeadlineFloor, manifest.ProgressDeadlineCeiling, n)
		}
	}

	// deploy_crash_restart_limit: 0 disables, otherwise a positive restart count.
	if v, has := params["deploy_crash_restart_limit"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return invalid("deploy_crash_restart_limit", "deploy_crash_restart_limit: must be an integer (got %q)", v)
		}
		if n < 0 {
			return invalid("deploy_crash_restart_limit", "deploy_crash_restart_limit: must be 0 to disable or a positive number of restarts (got %d)", n)
		}
	}

	// gpu_metrics_max_concurrent: positive integer, range 1-50.
	if v, has := params["gpu_metrics_max_concurrent"]; has && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return invalid("gpu_metrics_max_concurrent", "gpu_metrics_max_concurrent: must be a positive integer (got %q)", v)
		}
		if n > 50 {
			return invalid("gpu_metrics_max_concurrent", "gpu_metrics_max_concurrent: must be at most 50 (got %d)", n)
		}
	}

	// grafana_dashboard_var_*: simple identifier strings used as URL var-name segments.
	// Empty (clear) falls back to canonical default. Reject characters that would
	// break URL substitution or Grafana template syntax.
	grafanaVarRe := regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	for _, k := range []string{
		"grafana_dashboard_var_rack",
		"grafana_dashboard_var_namespace",
		"grafana_dashboard_var_service",
		"grafana_dashboard_var_app",
	} {
		if v, has := params[k]; has && v != "" {
			if !grafanaVarRe.MatchString(v) {
				return invalid(k, "%s: must contain only letters, digits, and underscore (got %q)", k, v)
			}
		}
	}

	if err := c.validateWhitelist(params); err != nil {
		return err
	}

	return nil
}
