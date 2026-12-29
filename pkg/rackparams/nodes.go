package rackparams

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
)

type NodeGroupConfigParam struct {
	Id           *int    `json:"id"`
	Type         string  `json:"type"`
	Disk         *int    `json:"disk,omitempty"`
	DiskType     *string `json:"disk_type,omitempty"`
	CapacityType *string `json:"capacity_type,omitempty"`
	MinSize      *int    `json:"min_size,omitempty"`
	MaxSize      *int    `json:"max_size,omitempty"`
	Label        *string `json:"label,omitempty"`
	AmiID        *string `json:"ami_id,omitempty"`
	Dedicated    *bool   `json:"dedicated,omitempty"`
	Tags         *string `json:"tags,omitempty"`
	Zones        *string `json:"zones,omitempty"`
	GpuType      *string `json:"gpu_type,omitempty"`
	GpuCount     *int    `json:"gpu_count,omitempty"`
	TpuTopology  *string `json:"tpu_topology,omitempty"`
	Gvisor       *bool   `json:"gvisor,omitempty"`
}

var tpuTopologyPattern = regexp.MustCompile(`^[1-9][0-9]*x[1-9][0-9]*(x[1-9][0-9]*)?$`)

func (n *NodeGroupConfigParam) Validate(provider string) error {
	if n.Type == "" {
		return fmt.Errorf("node type is required: '%s'", n.Type)
	}
	if n.Disk != nil && *n.Disk < 20 {
		return fmt.Errorf("node disk is less than 20: '%d'", *n.Disk)
	}
	if n.MinSize != nil && *n.MinSize < 0 {
		return fmt.Errorf("invalid min size: '%d'", *n.MinSize)
	}
	if n.MaxSize != nil && *n.MaxSize < 0 {
		return fmt.Errorf("invalid max size: '%d'", *n.MaxSize)
	}
	if n.MinSize != nil && n.MaxSize != nil && *n.MinSize > *n.MaxSize {
		return fmt.Errorf("invalid min size: '%d' must be less or equal to max size", *n.MinSize)
	}
	if n.CapacityType != nil {
		var allowed []string
		switch provider {
		case "aws":
			allowed = []string{"ON_DEMAND", "SPOT"}
		case "azure":
			allowed = []string{"ON_DEMAND", "SPOT", "Regular", "Spot"}
		default:
			allowed = []string{"ON_DEMAND", "SPOT", "Regular", "Spot"}
		}
		if !slices.Contains(allowed, *n.CapacityType) {
			return fmt.Errorf("allowed capacity type for %s: %s, found: '%s'", provider, strings.Join(allowed, ", "), *n.CapacityType)
		}
	}
	if n.Label != nil && !manifest.NameValidator.MatchString(*n.Label) {
		return fmt.Errorf("label value '%s' invalid, %s", *n.Label, manifest.ValidNameDescription)
	}

	if n.Dedicated != nil && *n.Dedicated && n.Label == nil {
		return fmt.Errorf("label is required when dedicated option is set")
	}

	if n.Gvisor != nil && *n.Gvisor {
		if provider != "aws" {
			return fmt.Errorf("gvisor node groups are only supported on AWS racks")
		}
		if n.AmiID != nil && *n.AmiID != "" {
			return fmt.Errorf("gvisor needs the EKS-optimized AMI; remove ami_id from the node group")
		}
	}

	if n.GpuCount != nil && *n.GpuCount < 1 {
		return fmt.Errorf("invalid gpu_count: '%d'", *n.GpuCount)
	}

	if n.GpuCount != nil && n.GpuType == nil {
		return fmt.Errorf("gpu_type is required when gpu_count is set")
	}

	if n.TpuTopology != nil {
		if !tpuTopologyPattern.MatchString(*n.TpuTopology) {
			return fmt.Errorf("invalid tpu_topology '%s', expected NxM or NxMxP (e.g. 2x4 or 2x2x2)", *n.TpuTopology)
		}
		if n.GpuType != nil {
			return fmt.Errorf("gpu_type and tpu_topology cannot be combined on one node group")
		}
		if !strings.HasPrefix(n.Type, "ct") && !strings.HasPrefix(n.Type, "tpu") {
			return fmt.Errorf("tpu_topology requires a TPU machine type (e.g. ct5lp-*, ct6e-*, tpu7x-*), found: '%s'", n.Type)
		}
	}

	if provider == "gcp" && (n.DiskType == nil || *n.DiskType != "hyperdisk-balanced") {
		for _, prefix := range []string{"c4a-", "n4a-", "a4x-"} {
			if strings.HasPrefix(n.Type, prefix) {
				return fmt.Errorf("node type '%s' boots only from Hyperdisk; set disk_type to hyperdisk-balanced", n.Type)
			}
		}
	}

	if n.Tags != nil {
		reserved := []string{"name", "rack"}
		for _, part := range strings.Split(*n.Tags, ",") {
			if len(strings.SplitN(part, "=", 2)) != 2 {
				return fmt.Errorf("invalid 'tags', use format: k1=v1,k2=v2")
			}

			k := strings.SplitN(part, "=", 2)[0]
			if slices.Contains(reserved, strings.ToLower(k)) {
				return fmt.Errorf("reserved tag key '%s' is not allowed", k)
			}
		}
	}

	return nil
}

type KarpenterNodePoolConfigParam struct {
	Name                  string  `json:"name"`
	InstanceFamilies      *string `json:"instance_families,omitempty"`
	InstanceSizes         *string `json:"instance_sizes,omitempty"`
	CapacityTypes         *string `json:"capacity_types,omitempty"`
	Arch                  *string `json:"arch,omitempty"`
	CpuLimit              *int    `json:"cpu_limit,omitempty"`
	MemoryLimitGb         *int    `json:"memory_limit_gb,omitempty"`
	ConsolidationPolicy   *string `json:"consolidation_policy,omitempty"`
	ConsolidateAfter      *string `json:"consolidate_after,omitempty"`
	NodeExpiry            *string `json:"node_expiry,omitempty"`
	DisruptionBudgetNodes *string `json:"disruption_budget_nodes,omitempty"`
	Disk                  *int    `json:"disk,omitempty"`
	VolumeType            *string `json:"volume_type,omitempty"`
	VolumeIops            *int    `json:"volume_iops,omitempty"`
	VolumeThroughput      *int    `json:"volume_throughput,omitempty"`
	Labels                *string `json:"labels,omitempty"`
	Taints                *string `json:"taints,omitempty"`
	Dedicated             *bool   `json:"dedicated,omitempty"`
	Weight                *int    `json:"weight,omitempty"`
	AmiID                 *string `json:"ami_id,omitempty"`
	Gvisor                *bool   `json:"gvisor,omitempty"`
}

var karpenterNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

var karpenterAmiRe = regexp.MustCompile(`^ami-([0-9a-f]{8}|[0-9a-f]{17})$`)

var karpenterAmiFamilies = map[string]bool{
	"AL2": true, "AL2023": true, "Bottlerocket": true, "Custom": true,
	"Windows2019": true, "Windows2022": true, "Windows2025": true,
}

func (np *KarpenterNodePoolConfigParam) Validate() error {
	if np.Name == "" {
		return fmt.Errorf("karpenter nodepool name is required")
	}
	if !karpenterNameRe.MatchString(np.Name) {
		return fmt.Errorf("karpenter nodepool name '%s' must be lowercase alphanumeric with dashes, max 63 chars", np.Name)
	}
	reserved := map[string]bool{"workload": true, "build": true, "default": true, "system": true}
	if reserved[np.Name] {
		return fmt.Errorf("karpenter nodepool name '%s' is reserved", np.Name)
	}

	if np.CapacityTypes != nil {
		for _, ct := range strings.Split(*np.CapacityTypes, ",") {
			ct = strings.TrimSpace(ct)
			if ct != "on-demand" && ct != "spot" {
				return fmt.Errorf("karpenter nodepool '%s': invalid capacity type '%s' (must be on-demand or spot)", np.Name, ct)
			}
		}
	}

	if np.Arch != nil {
		for _, a := range strings.Split(*np.Arch, ",") {
			a = strings.TrimSpace(a)
			if a != "amd64" && a != "arm64" {
				return fmt.Errorf("karpenter nodepool '%s': invalid arch '%s' (must be amd64 or arm64)", np.Name, a)
			}
		}
	}

	if np.CpuLimit != nil && *np.CpuLimit <= 0 {
		return fmt.Errorf("karpenter nodepool '%s': cpu_limit must be positive", np.Name)
	}
	if np.MemoryLimitGb != nil && *np.MemoryLimitGb <= 0 {
		return fmt.Errorf("karpenter nodepool '%s': memory_limit_gb must be positive", np.Name)
	}

	durationRe := regexp.MustCompile(`^\d+[smh]$`)
	if np.ConsolidateAfter != nil && !durationRe.MatchString(*np.ConsolidateAfter) {
		return fmt.Errorf("karpenter nodepool '%s': consolidate_after must be a duration like 30s, 5m, or 1h", np.Name)
	}

	if np.NodeExpiry != nil {
		expiryRe := regexp.MustCompile(`^\d+h$`)
		if *np.NodeExpiry != "Never" && !expiryRe.MatchString(*np.NodeExpiry) {
			return fmt.Errorf("karpenter nodepool '%s': node_expiry must be a duration like 720h or Never", np.Name)
		}
	}

	if np.DisruptionBudgetNodes != nil {
		budgetRe := regexp.MustCompile(`^((100|[0-9]{1,2})%|[0-9]+)$`)
		if !budgetRe.MatchString(*np.DisruptionBudgetNodes) {
			return fmt.Errorf("karpenter nodepool '%s': disruption_budget_nodes must be a node count or a percentage from 0%% to 100%%", np.Name)
		}
	}

	if np.ConsolidationPolicy != nil {
		if *np.ConsolidationPolicy != "WhenEmpty" && *np.ConsolidationPolicy != "WhenEmptyOrUnderutilized" {
			return fmt.Errorf("karpenter nodepool '%s': consolidation_policy must be WhenEmpty or WhenEmptyOrUnderutilized", np.Name)
		}
	}

	if np.VolumeType != nil {
		validVols := map[string]bool{"gp2": true, "gp3": true, "io1": true, "io2": true}
		if !validVols[*np.VolumeType] {
			return fmt.Errorf("karpenter nodepool '%s': volume_type must be gp2, gp3, io1, or io2", np.Name)
		}
	}

	if np.Disk != nil && *np.Disk < 0 {
		return fmt.Errorf("karpenter nodepool '%s': disk must be non-negative", np.Name)
	}

	volumeType := "gp3"
	if np.VolumeType != nil {
		volumeType = *np.VolumeType
	}
	for _, vp := range []struct {
		key   string
		value *int
	}{
		{"volume_iops", np.VolumeIops},
		{"volume_throughput", np.VolumeThroughput},
	} {
		if vp.value == nil {
			continue
		}
		if issue := nodeVolumeRangeIssue(vp.key, *vp.value); issue != "" {
			return fmt.Errorf("karpenter nodepool '%s': %s %s", np.Name, vp.key, issue)
		}
		if *vp.value != 0 && volumeType != "gp3" {
			return fmt.Errorf("karpenter nodepool '%s': %s requires volume_type gp3 (currently %s)", np.Name, vp.key, volumeType)
		}
	}

	if np.Weight != nil && (*np.Weight < 0 || *np.Weight > 100) {
		return fmt.Errorf("karpenter nodepool '%s': weight must be 0-100", np.Name)
	}

	if np.Labels != nil && *np.Labels != "" {
		if strings.Contains(*np.Labels, `"`) {
			return fmt.Errorf("karpenter nodepool '%s': label keys and values must not contain double quotes", np.Name)
		}
		reservedPoolLabels := map[string]bool{"convox.io/nodepool": true}
		for _, pair := range strings.Split(*np.Labels, ",") {
			parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return fmt.Errorf("karpenter nodepool '%s': invalid label '%s', use format key=value", np.Name, pair)
			}
			if reservedPoolLabels[parts[0]] {
				return fmt.Errorf("karpenter nodepool '%s': '%s' is a Convox-reserved label key and cannot be overridden", np.Name, parts[0])
			}
		}
	}

	if np.Taints != nil && *np.Taints != "" {
		if strings.Contains(*np.Taints, `"`) {
			return fmt.Errorf("karpenter nodepool '%s': taint keys and values must not contain double quotes", np.Name)
		}
		validEffects := map[string]bool{"NoSchedule": true, "PreferNoSchedule": true, "NoExecute": true}
		for _, t := range strings.Split(*np.Taints, ",") {
			t = strings.TrimSpace(t)
			colonParts := strings.SplitN(t, ":", 2)
			if len(colonParts) != 2 || colonParts[0] == "" {
				return fmt.Errorf("karpenter nodepool '%s': invalid taint '%s', use format key=value:Effect or key:Effect", np.Name, t)
			}
			if !validEffects[colonParts[1]] {
				return fmt.Errorf("karpenter nodepool '%s': invalid taint effect '%s' (must be NoSchedule, PreferNoSchedule, or NoExecute)", np.Name, colonParts[1])
			}
		}
	}

	if np.AmiID != nil && !karpenterAmiRe.MatchString(*np.AmiID) {
		return fmt.Errorf("karpenter nodepool '%s': invalid ami_id '%s' (must look like ami-0123456789abcdef0)", np.Name, *np.AmiID)
	}

	if np.Gvisor != nil && *np.Gvisor && np.AmiID != nil && *np.AmiID != "" {
		return fmt.Errorf("karpenter nodepool '%s': gvisor needs the default AL2023 AMI; remove ami_id", np.Name)
	}

	return nil
}

type KarpenterNodePools []KarpenterNodePoolConfigParam

func (knp KarpenterNodePools) Validate() error {
	nameMap := map[string]bool{}
	for i := range knp {
		if err := knp[i].Validate(); err != nil {
			return err
		}
		if nameMap[knp[i].Name] {
			return fmt.Errorf("duplicate karpenter nodepool name: %s", knp[i].Name)
		}
		nameMap[knp[i].Name] = true
	}
	return nil
}

type KarpenterNodeOverlayRequirement struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

type KarpenterNodeOverlay struct {
	Name            string                            `json:"name"`
	Requirements    []KarpenterNodeOverlayRequirement `json:"requirements"`
	Capacity        map[string]string                 `json:"capacity,omitempty"`
	Price           *string                           `json:"price,omitempty"`
	PriceAdjustment *string                           `json:"priceAdjustment,omitempty"`
	Weight          *int                              `json:"weight,omitempty"`
}

var karpenterPriceAdjustmentRe = regexp.MustCompile(`^(([+-]{1}(\d*\.?\d+))|(\+{1}\d*\.?\d+%)|(-\d{1,2}(\.\d+)?%)|(-100%))$`)

func (o *KarpenterNodeOverlay) Validate() error {
	if o.Name == "" {
		return fmt.Errorf("karpenter node overlay name is required")
	}
	if !karpenterNameRe.MatchString(o.Name) {
		return fmt.Errorf("karpenter node overlay name '%s' must be lowercase alphanumeric with dashes, max 63 chars", o.Name)
	}

	if len(o.Requirements) == 0 {
		return fmt.Errorf("karpenter node overlay '%s': requirements must not be empty", o.Name)
	}
	validOps := map[string]bool{"In": true, "NotIn": true, "Exists": true, "DoesNotExist": true, "Gt": true, "Lt": true}
	for _, r := range o.Requirements {
		if r.Key == "" {
			return fmt.Errorf("karpenter node overlay '%s': each requirement must set a key", o.Name)
		}
		if !validOps[r.Operator] {
			return fmt.Errorf("karpenter node overlay '%s': invalid requirement operator '%s' (must be In, NotIn, Exists, DoesNotExist, Gt, or Lt)", o.Name, r.Operator)
		}
		switch r.Operator {
		case "Exists", "DoesNotExist":
		case "Gt", "Lt":
			if len(r.Values) != 1 {
				return fmt.Errorf("karpenter node overlay '%s': requirement operator %s requires exactly one value", o.Name, r.Operator)
			}
		default:
			if len(r.Values) == 0 {
				return fmt.Errorf("karpenter node overlay '%s': requirement operator %s requires at least one value", o.Name, r.Operator)
			}
		}
	}

	blockedCapacity := map[string]bool{"cpu": true, "memory": true, "ephemeral-storage": true, "pods": true}
	for _, k := range sortedKeys(o.Capacity) {
		if blockedCapacity[k] {
			return fmt.Errorf("karpenter node overlay '%s': capacity key '%s' is a standard resource rejected by Karpenter; use an extended resource such as nvidia.com/gpu", o.Name, k)
		}
		if o.Capacity[k] == "" {
			return fmt.Errorf("karpenter node overlay '%s': capacity value for '%s' must not be empty", o.Name, k)
		}
	}

	if o.Price != nil && o.PriceAdjustment != nil {
		return fmt.Errorf("karpenter node overlay '%s': price and priceAdjustment are mutually exclusive", o.Name)
	}
	if o.Price != nil && *o.Price == "" {
		return fmt.Errorf("karpenter node overlay '%s': price must not be empty", o.Name)
	}
	if o.PriceAdjustment != nil && !karpenterPriceAdjustmentRe.MatchString(*o.PriceAdjustment) {
		return fmt.Errorf("karpenter node overlay '%s': priceAdjustment '%s' must be a signed number or percentage, e.g. +5, -30%%, or -100%%", o.Name, *o.PriceAdjustment)
	}

	if o.Weight != nil && (*o.Weight < 1 || *o.Weight > 10000) {
		return fmt.Errorf("karpenter node overlay '%s': weight must be 1-10000", o.Name)
	}

	if len(o.Capacity) == 0 && o.Price == nil && o.PriceAdjustment == nil {
		return fmt.Errorf("karpenter node overlay '%s': at least one of capacity, price, or priceAdjustment must be set", o.Name)
	}

	return nil
}

type KarpenterNodeOverlays []KarpenterNodeOverlay

func (ko KarpenterNodeOverlays) Validate() error {
	nameMap := map[string]bool{}
	for i := range ko {
		if err := ko[i].Validate(); err != nil {
			return err
		}
		if nameMap[ko[i].Name] {
			return fmt.Errorf("duplicate karpenter node overlay name: %s", ko[i].Name)
		}
		nameMap[ko[i].Name] = true
	}
	return nil
}

type AdditionalNodeGroups []NodeGroupConfigParam

func (an AdditionalNodeGroups) Validate(provider string) error {
	idCnt := 0
	idMap := map[int]bool{}
	for i := range an {
		if err := an[i].Validate(provider); err != nil {
			return err
		}
		if an[i].Id != nil {
			idCnt++
			if idMap[*an[i].Id] {
				return fmt.Errorf("duplicate node group id is found: %d", *an[i].Id)
			}
			idMap[*an[i].Id] = true
		}
	}

	if idCnt > 0 && idCnt != len(an) {
		return fmt.Errorf("some node groups missing id property")
	}

	if idCnt == 0 {
		for i := range an {
			an[i].Id = options.Int(i)
		}
	}
	return nil
}

var instanceFamilyRe = regexp.MustCompile(`^([a-z]+)([0-9]+)([a-z]*)$`)

// familyArch classifies an EC2 instance family as amd64, arm64, or "" when
// the naming convention cannot determine it (Graviton families carry a "g"
// after the generation digit, e.g. c6g, t4g, im4gn, g5g).
func familyArch(family string) string {
	family = strings.ToLower(strings.TrimSpace(family))
	if family == "a1" {
		return "arm64"
	}
	m := instanceFamilyRe.FindStringSubmatch(family)
	if m == nil {
		return ""
	}
	if strings.Contains(m[3], "g") {
		return "arm64"
	}
	return "amd64"
}

func instanceArch(instanceType string) string {
	if instanceType == "" {
		return ""
	}
	first := strings.Split(instanceType, ",")[0]
	return familyArch(strings.Split(first, ".")[0])
}

// Azure marks Arm sizes with a "p" feature letter after the vCPU count, e.g. Standard_D4ps_v5.
var azureArmSizeRe = regexp.MustCompile(`^standard_[a-z]+\d+(-\d+)?[a-z]*p[a-z]*_v\d+$`)

func armMachineType(provider, machineType string) bool {
	machineType = strings.ToLower(strings.TrimSpace(machineType))
	switch provider {
	case "gcp":
		for _, prefix := range []string{"t2a-", "c4a-", "n4a-", "a4x-"} {
			if strings.HasPrefix(machineType, prefix) {
				return true
			}
		}
	case "azure":
		return azureArmSizeRe.MatchString(machineType)
	}
	return false
}

func validateInstanceTypeList(param, value string) error {
	types := []string{}
	for _, t := range strings.Split(value, ",") {
		if t = strings.TrimSpace(t); t != "" {
			types = append(types, t)
		}
	}
	if len(types) < 2 {
		return nil
	}

	arch, archOf := "", ""
	for _, t := range types {
		a := instanceArch(t)
		if a == "" {
			continue
		}
		if arch == "" {
			arch, archOf = a, t
			continue
		}
		if a != arch {
			return invalid(param, "%s mixes CPU architectures: %s is %s, %s is %s; all entries must share one architecture, since the node AMI is selected from the first entry", param, archOf, arch, t, a)
		}
	}

	isGPU := func(t string) bool { return strings.HasPrefix(t, "g") || strings.HasPrefix(t, "p") }
	gpu := isGPU(types[0])
	for _, t := range types[1:] {
		if isGPU(t) != gpu {
			return invalid(param, "%s mixes GPU and non-GPU instance types: %s, %s; all entries must match, since the node AMI is selected from the first entry", param, types[0], t)
		}
	}

	return nil
}

func checkArchFamilies(param, families string, archs []string, archSource string) error {
	if families == "" || len(archs) == 0 {
		return nil
	}
	for _, f := range strings.Split(families, ",") {
		cls := familyArch(f)
		if cls == "" {
			return nil
		}
		for _, a := range archs {
			if a == cls {
				return nil
			}
		}
	}
	return refuse(RuleInvalidValue, []string{param, archSource, "node_type"}, nil, "%s (%s) has no family matching the %s architecture (%s); Karpenter could not provision any matching node", param, families, archSource, strings.Join(archs, ","))
}

// validateKarpenterArchFamilies rejects arch/instance-family combinations that
// make a Karpenter node pool unsatisfiable. Values not in the call fall back
// to currentParams so stale combinations are caught when karpenter is enabled.
func validateKarpenterArchFamilies(params, currentParams map[string]string) error {
	effective := func(key string) string {
		if v, ok := params[key]; ok {
			return v
		}
		return currentParams[key]
	}

	relevant := false
	for _, k := range []string{"karpenter_enabled", "karpenter_arch", "karpenter_instance_families", "karpenter_build_instance_families", "node_type", "build_node_type"} {
		if _, ok := params[k]; ok {
			relevant = true
			break
		}
	}
	if !relevant || effective("karpenter_enabled") != "true" {
		return nil
	}

	workloadArchs := []string{}
	if v := effective("karpenter_arch"); v != "" {
		for _, a := range strings.Split(v, ",") {
			workloadArchs = append(workloadArchs, strings.TrimSpace(a))
		}
	} else if a := instanceArch(effective("node_type")); a != "" {
		workloadArchs = append(workloadArchs, a)
	}
	if err := checkArchFamilies("karpenter_instance_families", effective("karpenter_instance_families"), workloadArchs, "karpenter_arch"); err != nil {
		return err
	}

	buildType := effective("build_node_type")
	if buildType == "" {
		buildType = effective("node_type")
	}
	buildArchs := []string{}
	if a := instanceArch(buildType); a != "" {
		buildArchs = append(buildArchs, a)
	}
	return checkArchFamilies("karpenter_build_instance_families", effective("karpenter_build_instance_families"), buildArchs, "build_node_type")
}
