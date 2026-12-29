package rackparams

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var fluentdMemoryRe = regexp.MustCompile(`^[1-9][0-9]*(Mi|Gi)$`)

var elasticsearchDiskRe = regexp.MustCompile(`^([5-9]|[1-9][0-9]+)Gi$`)

var nodeOSMaintenanceWindowRe = regexp.MustCompile(`^(Sunday|Monday|Tuesday|Wednesday|Thursday|Friday|Saturday) ([01][0-9]|2[0-3]):[0-5][0-9] ([4-9]|1[0-9]|2[0-4])h$`)

var syslogURLRe = regexp.MustCompile(`^(tcp|udp|tcp\+tls)://[a-zA-Z\d._-]+(:\d+)?$`)

var k8sVersionPinRe = regexp.MustCompile(`^1\.[1-9][0-9]*\.(0|[1-9][0-9]*)$`)

var (
	sandboxRuntimeClassesRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?(,[a-z0-9]([-a-z0-9.]*[a-z0-9])?)*$`)
	sandboxStorageClassRe   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

func sandboxNetworkPolicyWarning(params, currentParams map[string]string) string {
	if effectiveParam(params, currentParams, "network_policy_enable", "false") == "true" {
		return ""
	}

	_, touched := params["network_policy_enable"]
	configured := false
	for _, k := range []string{"sandbox_runtime_classes", "sandbox_storage_class"} {
		_, set := params[k]
		touched = touched || set
		configured = configured || effectiveParam(params, currentParams, k, "") != ""
	}
	for _, k := range []string{"additional_node_groups_config", "additional_karpenter_nodepools_config"} {
		_, set := params[k]
		touched = touched || set
		configured = configured || configHasGvisor(effectiveParam(params, currentParams, k, ""))
	}
	if !touched || !configured {
		return ""
	}

	return "network_policy_enable is off. Sandboxes on this rack run with no network isolation and can reach other pods, the rack API and the VPC."
}

func configHasGvisor(v string) bool {
	data := []byte(v)
	if !strings.HasPrefix(v, "[") {
		decoded, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return false
		}
		data = decoded
	}
	var pools []struct {
		Gvisor bool `json:"gvisor"`
	}
	if json.Unmarshal(data, &pools) != nil {
		return false
	}
	for _, p := range pools {
		if p.Gvisor {
			return true
		}
	}
	return false
}

func validateSandboxParams(params map[string]string) error {
	if v := params["sandbox_runtime_classes"]; v != "" && !sandboxRuntimeClassesRe.MatchString(v) {
		return invalid("sandbox_runtime_classes", "invalid sandbox_runtime_classes '%s': use RuntimeClass names separated by commas, such as kata,gvisor", v)
	}
	if v := params["sandbox_storage_class"]; v != "" && !sandboxStorageClassRe.MatchString(v) {
		return invalid("sandbox_storage_class", "invalid sandbox_storage_class '%s': use the name of a StorageClass", v)
	}
	return nil
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr := make([]int, lb+1)
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			ins := curr[j-1] + 1
			del := prev[j] + 1
			sub := prev[j-1] + cost
			curr[j] = ins
			if del < curr[j] {
				curr[j] = del
			}
			if sub < curr[j] {
				curr[j] = sub
			}
		}
		prev = curr
	}
	return prev[lb]
}

func suggestParam(key string, known map[string]bool) string {
	best, bestDist := "", 4
	for _, k := range sortedKeys(known) {
		if len(key)-len(k) >= bestDist {
			continue
		}
		if d := levenshtein(key, k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
}

// KarpenterSystemNodeMaxPerAZ is the Karpenter-mode max_size the system node groups
// render in terraform/cluster/aws/main.tf. A higher minimum makes the apply invalid.
const KarpenterSystemNodeMaxPerAZ = 100

const nativeBuildParam = "karpenter_build_native_arch_enabled"

// validateNativeBuilds rejects native builds on a rack whose build pool could not launch a node for each architecture it runs.
func validateNativeBuilds(params, currentParams map[string]string) error {
	on := func(key string) bool {
		b, _ := strconv.ParseBool(effectiveParam(params, currentParams, key, ""))
		return b
	}

	if !on(nativeBuildParam) {
		return nil
	}

	if params[nativeBuildParam] == "true" && (effectiveParam(params, currentParams, "karpenter_enabled", "") != "true" || !on("build_node_enabled")) {
		needs := map[string]string{}
		if effectiveParam(params, currentParams, "karpenter_enabled", "") != "true" {
			needs["karpenter_enabled"] = "true"
		}
		if !on("build_node_enabled") {
			needs["build_node_enabled"] = "true"
		}
		return refuse(RuleNeedsParam, []string{nativeBuildParam, "karpenter_enabled", "build_node_enabled"}, needs, "%s=true requires karpenter_enabled=true and build_node_enabled=true", nativeBuildParam)
	}

	relevant := false
	for _, k := range []string{nativeBuildParam, "karpenter_enabled", "karpenter_arch", "node_type", "karpenter_build_instance_families", "additional_karpenter_nodepools_config"} {
		if _, ok := params[k]; ok {
			relevant = true
		}
	}
	if !relevant {
		return nil
	}

	archs := strings.Split(effectiveParam(params, currentParams, "karpenter_arch", instanceArch(effectiveParam(params, currentParams, "node_type", ""))), ",")
	if pools, err := decodeKarpenterNodePools(effectiveParam(params, currentParams, "additional_karpenter_nodepools_config", "")); err == nil {
		for i := range pools {
			arch := "amd64"
			if pools[i].Arch != nil {
				arch = *pools[i].Arch
			}
			archs = append(archs, strings.Split(arch, ",")...)
		}
	}

	families := effectiveParam(params, currentParams, "karpenter_build_instance_families", "")
	for i := range archs {
		archs[i] = strings.TrimSpace(archs[i])
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if slices.Contains(archs, arch) && checkArchFamilies("karpenter_build_instance_families", families, []string{arch}, "") != nil {
			return refuse(RuleInvalidValue, []string{"karpenter_build_instance_families", nativeBuildParam, "karpenter_arch", "node_type", "additional_karpenter_nodepools_config"}, nil, "karpenter_build_instance_families (%s) has no %s family; with %s=true the build pool needs a family for each architecture the rack runs", families, arch, nativeBuildParam)
		}
	}

	return nil
}

var (
	karpenterBlockScheduleRe = regexp.MustCompile(`^(@(hourly|daily|midnight|weekly)|[0-5]?[0-9] +([01]?[0-9]|2[0-3]) +\* +\* +[0-9A-Za-z*,/-]+)$`)
	karpenterBlockDurationRe = regexp.MustCompile(`^([0-9]+h([0-9]+m)?|[0-9]+m)$`)
)

// karpenterBlockMaxHours is the smallest gap between two firings of schedule.
// A window that reaches the next firing never lifts.
func karpenterBlockMaxHours(schedule string) int {
	switch schedule {
	case "@hourly":
		return 1
	case "@daily", "@midnight":
		return 24
	case "@weekly":
		return 168
	}
	if f := strings.Fields(schedule); len(f) == 5 && !strings.ContainsAny(f[4], "*,-/") {
		return 168
	}
	return 24
}

func karpenterConfigHasBudgets(raw string) bool {
	cfg := map[string]interface{}{}
	if !decodeConfigParam(raw, &cfg) {
		return false
	}
	np, ok := cfg["nodePool"].(map[string]interface{})
	if !ok {
		return false
	}
	disruption, ok := np["disruption"].(map[string]interface{})
	if !ok {
		return false
	}
	_, ok = disruption["budgets"]
	return ok
}

func (c *checker) validateKarpenterDisruptionWindow(params, currentParams map[string]string) error {
	effective := func(key string) string {
		if v, ok := params[key]; ok {
			return v
		}
		return currentParams[key]
	}

	_, setsSchedule := params["karpenter_disruption_block_schedule"]
	_, setsDuration := params["karpenter_disruption_block_duration"]
	_, setsConfig := params["karpenter_config"]
	if !setsSchedule && !setsDuration && !setsConfig {
		return nil
	}

	if setsSchedule || setsDuration {
		if v := params["karpenter_disruption_block_schedule"]; v != "" && !karpenterBlockScheduleRe.MatchString(v) {
			return invalid("karpenter_disruption_block_schedule", "karpenter_disruption_block_schedule must be a five-field cron that fires at most once a day:\n  a single minute and hour, '*' for day-of-month and month. For example '0 9 * * MON-FRI'.\n  @hourly, @daily, @midnight and @weekly are also accepted")
		}
		if v := params["karpenter_disruption_block_duration"]; v != "" && !karpenterBlockDurationRe.MatchString(v) {
			return invalid("karpenter_disruption_block_duration", "karpenter_disruption_block_duration must be a duration in hours and minutes, for example 8h, 90m or 8h30m")
		}

		schedule, duration := effective("karpenter_disruption_block_schedule"), effective("karpenter_disruption_block_duration")
		if (schedule == "") != (duration == "") {
			other := "karpenter_disruption_block_schedule"
			if setsSchedule && (!setsDuration || duration == "") {
				other = "karpenter_disruption_block_duration"
			}
			return refuse(RuleSetTogether, []string{"karpenter_disruption_block_schedule", "karpenter_disruption_block_duration"}, map[string]string{other: ""}, "karpenter_disruption_block_schedule and karpenter_disruption_block_duration must be set together, and cleared together")
		}
		if schedule != "" {
			d, err := time.ParseDuration(duration)
			if err != nil || d <= 0 {
				return invalid("karpenter_disruption_block_duration", "karpenter_disruption_block_duration must be a positive duration, for example 8h, 90m or 8h30m")
			}
			if max := karpenterBlockMaxHours(schedule); d >= time.Duration(max)*time.Hour {
				return refuse(RuleInvalidValue, []string{"karpenter_disruption_block_schedule", "karpenter_disruption_block_duration"}, nil, "karpenter_disruption_block_duration must be shorter than %dh for schedule '%s'.\n  A window that reaches the next firing never lifts, and Karpenter stops replacing nodes entirely", max, schedule)
			}
		}
	}

	if effective("karpenter_disruption_block_schedule") != "" && effective("karpenter_disruption_block_duration") != "" &&
		karpenterConfigHasBudgets(effective("karpenter_config")) {
		return refuse(RuleInvalidValue, []string{"karpenter_disruption_block_schedule", "karpenter_config"}, nil, "karpenter_disruption_block_schedule cannot be combined with karpenter_config.nodePool.disruption.budgets.\n  Those budgets replace the generated list, window entry included.\n  Put the window entry in karpenter_config instead, or remove budgets from it")
	}

	for _, k := range []string{"karpenter_disruption_block_schedule", "karpenter_disruption_block_duration"} {
		if v, ok := params[k]; !ok || v == "" {
			continue
		}
		c.warn([]string{"karpenter_disruption_block_schedule", "karpenter_disruption_block_duration"}, "the disruption window paces drift and consolidation, not node expiry. A node reaching karpenter_node_expiry is deleted inside the window, with no budget and no replacement waiting.\nExisting nodes keep the expiry they were created with, so karpenter_node_expiry=Never reaches a node only when that node is replaced.\nSet karpenter_node_expiry=Never and let the fleet roll before arming the window.")
		break
	}

	return nil
}

func decodeConfigParam(raw string, out interface{}) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}

	data := []byte(raw)
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
		data = decoded
	}

	return json.Unmarshal(data, out) == nil
}

func nodePoolNames(raw string) ([]string, bool) {
	cfgs := KarpenterNodePools{}
	if !decodeConfigParam(raw, &cfgs) {
		return nil, false
	}

	names := []string{}
	for i := range cfgs {
		if cfgs[i].Name != "" {
			names = append(names, cfgs[i].Name)
		}
	}

	return names, true
}

// nodeGroupLabels skips unlabelled groups: their Terraform fallback is shared across groups and varies by provider.
func nodeGroupLabels(raw string) ([]string, bool) {
	cfgs := AdditionalNodeGroups{}
	if !decodeConfigParam(raw, &cfgs) {
		return nil, false
	}

	labels := []string{}
	for i := range cfgs {
		if cfgs[i].Label != nil && *cfgs[i].Label != "" {
			labels = append(labels, *cfgs[i].Label)
		}
	}

	return labels, true
}

func droppedFrom(old, next []string) []string {
	kept := map[string]bool{}
	for _, n := range next {
		kept[n] = true
	}

	dropped := []string{}

	for _, o := range old {
		if kept[o] {
			continue
		}

		kept[o] = true
		dropped = append(dropped, o)
	}

	sort.Strings(dropped)

	return dropped
}

// gp3 provisions 3,000 to 80,000 IOPS; the launch template provider validates throughput
// at 125 to 1,000, not AWS's 2,000.
var nodeVolumeRanges = map[string]struct {
	min, max int
	unit     string
}{
	"volume_iops":       {3000, 80000, "IOPS"},
	"volume_throughput": {125, 1000, "MiB/s"},
}

var nodeVolumeParams = map[string]string{
	"node_volume_iops":                 "volume_iops",
	"node_volume_throughput":           "volume_throughput",
	"karpenter_node_volume_iops":       "volume_iops",
	"karpenter_node_volume_throughput": "volume_throughput",
}

func nodeVolumeRangeIssue(field string, value int) string {
	r := nodeVolumeRanges[field]
	if value == 0 || (value >= r.min && value <= r.max) {
		return ""
	}
	return fmt.Sprintf("must be 0 or between %d and %d %s", r.min, r.max, r.unit)
}

func (c *checker) validateNodeVolumeParams(params, currentParams map[string]string) error {
	values := map[string]int{}

	for _, key := range sortedKeys(nodeVolumeParams) {
		v, ok := params[key]
		if !ok || v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return invalid(key, "param '%s' must be a non-negative integer", key)
		}
		if issue := nodeVolumeRangeIssue(nodeVolumeParams[key], n); issue != "" {
			return invalid(key, "param '%s' %s", key, issue)
		}
		values[key] = n
	}

	volumeType := effectiveParam(params, currentParams, "karpenter_node_volume_type", "gp3")
	if volumeType == "gp3" {
		return nil
	}

	for _, key := range []string{"karpenter_node_volume_iops", "karpenter_node_volume_throughput"} {
		if values[key] > 0 {
			return refuse(RuleNeedsParam, []string{key, "karpenter_node_volume_type"}, map[string]string{"karpenter_node_volume_type": "gp3"}, "param '%s' requires karpenter_node_volume_type=gp3 (currently %s).\n"+
				"  AWS takes these fields on gp3 only, so Convox does not render them on any other type.\n"+
				"  To raise one custom nodepool that does run gp3, set its volume_iops or volume_throughput\n"+
				"  in additional_karpenter_nodepools_config instead", key, volumeType)
		}
		if _, moved := params["karpenter_node_volume_type"]; moved && effectiveParamInt(params, currentParams, key) > 0 {
			c.warn([]string{"karpenter_node_volume_type", key}, "%s no longer applies to the Karpenter workload and build pools now that karpenter_node_volume_type is %s. Custom nodepools that set volume_type gp3 still receive it.", key, volumeType)
		}
	}

	return nil
}

// nodeadm documents this as the floor for the gate; below it AWS warns pulls get slower.
const fastImagePullMinThroughput = 600

// Mirrors the Terraform clamp: the gp3 default is 125 and throughput caps at a quarter of IOPS.
func effectiveVolumeThroughput(iops, throughput int) int {
	if throughput <= 0 {
		return 125
	}
	if iops < 3000 {
		iops = 3000
	}
	ceiling := iops / 4
	if ceiling > 1000 {
		ceiling = 1000
	}
	if throughput > ceiling {
		throughput = ceiling
	}
	if throughput < 125 {
		throughput = 125
	}
	return throughput
}

func (c *checker) validateFastImagePull(params, currentParams map[string]string) error {
	if !strings.EqualFold(effectiveParam(params, currentParams, "fast_image_pull_enable", "false"), "true") {
		return nil
	}

	touched := false
	for key := range nodeVolumeParams {
		if _, ok := params[key]; ok {
			touched = true
		}
	}
	for _, key := range []string{"fast_image_pull_enable", "additional_karpenter_nodepools_config"} {
		if _, ok := params[key]; ok {
			touched = true
		}
	}
	if !touched {
		return nil
	}

	reads := append(sortedKeys(nodeVolumeParams), "fast_image_pull_enable", "karpenter_enabled", "karpenter_node_volume_type", "additional_karpenter_nodepools_config")

	nodeIops := effectiveParamInt(params, currentParams, "node_volume_iops")
	nodeThroughput := effectiveVolumeThroughput(nodeIops, effectiveParamInt(params, currentParams, "node_volume_throughput"))

	below := []string{}
	raise := []string{}
	needs := map[string]string{}
	if nodeThroughput < fastImagePullMinThroughput {
		below = append(below, fmt.Sprintf("node_volume_throughput=%d", nodeThroughput))
		raise = append(raise, "node_volume_throughput")
		needs["node_volume_throughput"] = strconv.Itoa(fastImagePullMinThroughput)
	}

	if strings.EqualFold(effectiveParam(params, currentParams, "karpenter_enabled", "false"), "true") {
		karpenterIops := effectiveParamInt(params, currentParams, "karpenter_node_volume_iops")
		if karpenterIops == 0 {
			karpenterIops = nodeIops
		}
		karpenterThroughput := effectiveParamInt(params, currentParams, "karpenter_node_volume_throughput")
		if karpenterThroughput == 0 {
			karpenterThroughput = effectiveParamInt(params, currentParams, "node_volume_throughput")
		}
		karpenterType := effectiveParam(params, currentParams, "karpenter_node_volume_type", "gp3")

		if karpenterType != "gp3" {
			c.warn(reads, "karpenter_node_volume_type=%s takes no provisioned throughput, so Karpenter nodes stay at that type's own rate with fast_image_pull_enable on.", karpenterType)
		} else if t := effectiveVolumeThroughput(karpenterIops, karpenterThroughput); t < fastImagePullMinThroughput {
			below = append(below, fmt.Sprintf("karpenter_node_volume_throughput=%d", t))
			if effectiveParamInt(params, currentParams, "karpenter_node_volume_throughput") > 0 {
				raise = append(raise, "karpenter_node_volume_throughput")
				needs["karpenter_node_volume_throughput"] = strconv.Itoa(fastImagePullMinThroughput)
			}
		}

		// A stored value that will not decode leaves nothing to check; the in-call value was validated above.
		pools, _ := decodeKarpenterNodePools(effectiveParam(params, currentParams, "additional_karpenter_nodepools_config", ""))
		for i := range pools {
			np := &pools[i]
			if np.VolumeType != nil && *np.VolumeType != "gp3" {
				continue
			}
			iops, throughput := karpenterIops, karpenterThroughput
			if np.VolumeIops != nil && *np.VolumeIops > 0 {
				iops = *np.VolumeIops
			}
			if np.VolumeThroughput != nil && *np.VolumeThroughput > 0 {
				throughput = *np.VolumeThroughput
			}
			if t := effectiveVolumeThroughput(iops, throughput); t < fastImagePullMinThroughput {
				below = append(below, fmt.Sprintf("nodepool %s volume_throughput=%d", np.Name, t))
				if np.VolumeThroughput != nil && *np.VolumeThroughput > 0 {
					raise = append(raise, fmt.Sprintf("volume_throughput on nodepool %s", np.Name))
					needs["additional_karpenter_nodepools_config"] = ""
				} else if karpenterType != "gp3" && effectiveParamInt(params, currentParams, "karpenter_node_volume_throughput") > 0 {
					needs["additional_karpenter_nodepools_config"] = ""
				}
			}
		}
	}

	if len(below) == 0 {
		return nil
	}

	msg := fmt.Sprintf("fast_image_pull_enable requires at least %d MiB/s of node volume throughput.\n"+
		"  AWS documents image pulls getting SLOWER below that with this feature on.\n"+
		"  Currently: %s", fastImagePullMinThroughput, strings.Join(below, ", "))

	if c.overrides(RuleFastImagePullThroughput) {
		c.warnOverridden(RuleFastImagePullThroughput, reads, "%s", msg)
		return nil
	}

	if len(raise) == 0 {
		raise = append(raise, "node_volume_throughput")
	}

	return refuse(RuleFastImagePullThroughput, reads, needs, "%s\n  Raise %s to %d or higher in the same call, or re-run with --force to proceed",
		msg, strings.Join(raise, " and "), fastImagePullMinThroughput)
}

func (c *checker) validateControlPlanePrivateSubnets(params, currentParams map[string]string) error {
	if c.overrides(RuleControlPlaneSubnets) || params["eks_control_plane_private_subnets"] != "true" {
		return nil
	}

	count := func(key string) int {
		n := 0
		for _, id := range strings.Split(effectiveParam(params, currentParams, key, ""), ",") {
			if id != "" {
				n++
			}
		}
		return n
	}

	private := count("private_subnets_ids")
	if private >= 2 {
		return nil
	}
	if private > 0 || count("public_subnets_ids") > 0 {
		return refuse(RuleControlPlaneSubnets, []string{"eks_control_plane_private_subnets", "private_subnets_ids"}, nil, "eks_control_plane_private_subnets requires at least 2 private subnets in different availability zones, and private_subnets_ids has %d", private)
	}
	if b, err := strconv.ParseBool(effectiveParam(params, currentParams, "private", "true")); err == nil && !b {
		return refuse(RuleControlPlaneSubnets, []string{"eks_control_plane_private_subnets", "private"}, nil, "eks_control_plane_private_subnets requires private subnets, and this rack was installed with private=false")
	}
	return nil
}

// ImdsRestricted parses the hop limit as a float because Terraform reads "01" and "1.0" as 1.
func ImdsRestricted(params, currentParams map[string]string) bool {
	hop, err := strconv.ParseFloat(effectiveParam(params, currentParams, "imds_http_hop_limit", "3"), 64)
	return err == nil && hop == 1 && effectiveParam(params, currentParams, "imds_http_tokens", "optional") == "required"
}

func podIdentityAgentOn(params, currentParams map[string]string) bool {
	on, _ := strconv.ParseBool(effectiveParam(params, currentParams, "pod_identity_agent_enable", "false"))
	return on
}

func (c *checker) validateImdsHopLimit(params, currentParams map[string]string) error {
	if c.overrides(RuleImdsPodIdentity) {
		return nil
	}
	_, hop := params["imds_http_hop_limit"]
	_, tokens := params["imds_http_tokens"]
	_, agent := params["pod_identity_agent_enable"]
	if !hop && !tokens && !agent {
		return nil
	}

	imds := []string{"imds_http_hop_limit", "imds_http_tokens", "pod_identity_agent_enable"}
	was, now := podIdentityAgentOn(nil, currentParams), podIdentityAgentOn(params, currentParams)

	if was && !now {
		if ImdsRestricted(params, currentParams) || len(params) > 1 {
			var needs map[string]string
			if ImdsRestricted(nil, currentParams) {
				needs = map[string]string{"imds_http_hop_limit": "3"}
			}
			return refuse(RuleImdsPodIdentity, imds, needs, "pod_identity_agent_enable=false must be set in a call of its own, and not while\n  imds_http_hop_limit=1 with imds_http_tokens=required is set: the EBS and EFS volume\n  controllers take their AWS credentials from EKS Pod Identity. To turn it off, first run:\n    convox rack params set imds_http_hop_limit=3\n  Wait for the update to complete, then set pod_identity_agent_enable=false alone.\n  Use --force to override")
		}
		return nil
	}

	if !ImdsRestricted(params, currentParams) {
		return nil
	}
	if now && (was || ImdsRestricted(nil, currentParams)) {
		return nil
	}
	return refuse(RuleImdsPodIdentity, imds, map[string]string{"pod_identity_agent_enable": "true"}, "imds_http_hop_limit=1 with imds_http_tokens=required requires pod_identity_agent_enable=true\n  to be set first, on rack version 3.26.1 or later. With those metadata options pods cannot\n  read node credentials, and the EBS and EFS volume controllers use EKS Pod Identity instead.\n  First run:\n    convox rack params set pod_identity_agent_enable=true\n  Wait for the update to complete, then set the metadata options. Use --force to override")
}

func decodeKarpenterNodePools(v string) (KarpenterNodePools, error) {
	if v == "" {
		return nil, nil
	}
	data := []byte(v)
	if !strings.HasPrefix(v, "[") {
		decoded, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, fmt.Errorf("invalid karpenter nodepools config: %s", err)
		}
		data = decoded
	}
	pools := KarpenterNodePools{}
	if err := json.Unmarshal(data, &pools); err != nil {
		return nil, fmt.Errorf("invalid karpenter nodepools config: %s", err)
	}
	return pools, nil
}

// effectiveParam is the value the rack holds after this call. Cleared params store "null".
func effectiveParam(params, currentParams map[string]string, key, fallback string) string {
	v, ok := params[key]
	if !ok {
		v = currentParams[key]
	}
	if v == "" || v == "null" {
		return fallback
	}
	return v
}

func effectiveParamInt(params, currentParams map[string]string, key string) int {
	n, err := strconv.Atoi(effectiveParam(params, currentParams, key, "0"))
	if err != nil {
		return 0
	}
	return n
}

func (c *checker) validateNodePoolRemoval(params, currentParams map[string]string) error {
	if c.overrides(RuleNodePoolRemoval) {
		return nil
	}

	for _, list := range []struct {
		key      string
		label    string
		noun     string
		affected string
		extract  func(string) ([]string, bool)
	}{
		{"additional_karpenter_nodepools_config", "convox.io/nodepool", "node pools", "Services pinned to", nodePoolNames},
		{"additional_node_groups_config", "convox.io/label", "node groups", "Services pinned to", nodeGroupLabels},
		{"additional_build_groups_config", "convox.io/label", "build groups", "Builds pinned by BuildLabels to", nodeGroupLabels},
	} {
		if _, ok := params[list.key]; !ok {
			continue
		}

		old, ok := list.extract(currentParams[list.key])
		if !ok {
			continue
		}

		next, ok := list.extract(params[list.key])
		if !ok {
			continue
		}

		dropped := droppedFrom(old, next)
		if len(dropped) == 0 {
			continue
		}

		pinned := make([]string, len(dropped))
		for i, d := range dropped {
			pinned[i] = fmt.Sprintf("%s=%s", list.label, d)
		}

		return refuse(RuleNodePoolRemoval, []string{list.key}, nil, "destructive change, removes %s from the rack: %s\n"+
			"  Their nodes are drained and deleted. %s %s become unschedulable.\n"+
			"  Re-run with --force to proceed",
			list.noun, strings.Join(dropped, ", "), list.affected, strings.Join(pinned, " or "))
	}

	return nil
}

func (c *checker) validateWhitelist(params map[string]string) error {
	v, ok := params["whitelist"]
	if !ok {
		return nil
	}

	var entries []string
	open := false

	for _, e := range strings.Split(v, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}

		_, n, err := net.ParseCIDR(e)
		if err != nil {
			return invalid("whitelist", "param 'whitelist' entry %q is not a valid cidr range", e)
		}

		if n.IP.To4() == nil {
			return invalid("whitelist", "param 'whitelist' entry %q is not an ipv4 cidr range, the rack router is ipv4 only", e)
		}

		if n.String() == "0.0.0.0/0" {
			open = true
		}

		// AWS canonicalizes a security group CIDR on write and the controller compares
		// the raw string, so a non-canonical entry never matches on the next reconcile.
		entries = append(entries, n.String())
	}

	if len(entries) == 0 {
		return invalid("whitelist", "param 'whitelist' requires at least one cidr range")
	}

	params["whitelist"] = strings.Join(entries, ",")

	if open {
		return nil
	}

	if !c.overrides(RuleWhitelistClosed) {
		return refuse(RuleWhitelistClosed, []string{"whitelist"}, nil, "param 'whitelist' does not include 0.0.0.0/0\n"+
			"  The rack router serves the rack API, so this blocks every client outside\n"+
			"  these ranges, including Convox Console. A Console-managed rack that blocks\n"+
			"  Console cannot be updated through Convox again without editing the load\n"+
			"  balancer rules in your cloud provider.\n"+
			"  Re-run with --force to proceed")
	}

	c.warnOverridden(RuleWhitelistClosed, []string{"whitelist"}, "whitelist does not include 0.0.0.0/0. Clients outside these ranges, including Convox Console, can no longer reach this rack.")

	return nil
}

func paramAfterSet(params, currentParams map[string]string, key string) bool {
	v, ok := params[key]
	if !ok {
		v = currentParams[key]
	}
	on, _ := strconv.ParseBool(v)
	return on
}

func validateKedaHttpParams(params, currentParams map[string]string) error {
	if paramAfterSet(params, currentParams, "keda_enable") || !paramAfterSet(params, currentParams, "keda_http_enable") {
		return nil
	}

	if params["keda_http_enable"] == "true" {
		return refuse(RuleNeedsParam, []string{"keda_enable", "keda_http_enable"}, map[string]string{"keda_enable": "true"}, "keda_http_enable=true requires keda_enable=true. Set both: convox rack params set keda_enable=true keda_http_enable=true")
	}

	if _, ok := params["keda_enable"]; ok {
		return refuse(RuleNeedsParam, []string{"keda_enable", "keda_http_enable"}, map[string]string{"keda_http_enable": "false"}, "keda_enable=false also turns off the KEDA HTTP add-on. Set both: convox rack params set keda_enable=false keda_http_enable=false")
	}

	return nil
}
