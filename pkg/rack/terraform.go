package rack

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/eks"
	"github.com/aws/aws-sdk-go/service/eks/eksiface"
	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
)

const (
	MINOR_TELEMETRY_SUPPORTED = 12
	PATCH_TELEMETRY_SUPPORTED = 1

	MINOR_RACK_NAME_SUPPORT = 11
	PATCH_RACK_NAME_SUPPORT = 2

	apiPasswordAddress     = "module.system.module.rack.module.api.module.k8s.random_string.password"
	rotateAPIPasswordParam = "rotate_api_password"
)

// preserveEmpty is the writeVars carve-out: for these TF variables, an empty
// value is preserved through to vars.json (instead of stripped) because empty
// is a valid clear operation. Subset of pkg/cli.clearableParams; JSON-config
// params are excluded because the CLI base64-encodes them before writeVars
// runs.
//
// MAINTENANCE: when adding a new clearable param in pkg/cli/rack.go, add it
// here too. TestClearableMatchesPreserveEmpty in pkg/cli reflects this map
// via PreserveEmptyParams() and asserts parity.
var preserveEmpty = map[string]bool{
	"tags":                                true,
	"karpenter_node_labels":               true,
	"karpenter_node_taints":               true,
	"karpenter_build_node_labels":         true,
	"karpenter_build_imds_tokens":         true,
	"karpenter_ami_alias":                 true,
	"karpenter_instance_families":         true,
	"karpenter_instance_sizes":            true,
	"karpenter_build_instance_families":   true,
	"karpenter_build_instance_sizes":      true,
	"schedule_rack_scale_down":            true,
	"schedule_rack_scale_up":              true,
	"karpenter_disruption_block_schedule": true,
	"karpenter_disruption_block_duration": true,
	"ssl_ciphers":                         true,
	"ssl_protocols":                       true,
	"nlb_security_group":                  true,
	"cloudwatch_retention_in_days":        true,
	"sandbox_runtime_classes":             true,
	"sandbox_storage_class":               true,
	"build_node_type":                     true,
	"key_pair_name":                       true,
	"nginx_additional_config":             true,
	"private_eks_host":                    true,
	"private_eks_user":                    true,
	"private_eks_pass":                    true,
	"docker_hub_username":                 true,
	"docker_hub_password":                 true,
	"syslog":                              true,
	"router_log_redact_params":            true,
	"eks_log_types":                       true,
	"eks_api_server_private_access_cidrs": true,
	"convox_rack_domain":                  true,
	"user_data":                           true,
	"user_data_url":                       true,
	"api_feature_gates":                   true,
	// Clearable Prometheus + DCGM overrides. Empty falls through to TF
	// defaults via coalesce() guards in cluster/aws/prometheus.tf and dcgm.tf.
	"prometheus_url":                       true,
	"grafana_url":                          true,
	"prometheus_gpu_metrics_chart_version": true,
	"prometheus_gpu_metrics_retention":     true,
	"gpu_observability_chart_version":      true,
	// GPU observability + release-watcher rack params. Safe defaults;
	// stripped on downgrade by reconcileVarsWithModule.
	"dcgm_scrape_interval":            true,
	"gpu_metrics_max_pods":            true,
	"gpu_metrics_max_concurrent":      true,
	"release_watcher_gc_interval":     true,
	"grafana_dashboard_var_rack":      true,
	"grafana_dashboard_var_namespace": true,
	"grafana_dashboard_var_service":   true,
	"grafana_dashboard_var_app":       true,
	"ecr_additional_policy_arn":       true,
	"pod_security_standard":           true,
	"contour_cpu_request":             true,
	"contour_memory_request":          true,
	"envoy_cpu_request":               true,
	"envoy_memory_request":            true,
}

// PreserveEmptyParams returns a copy of the writeVars empty-preservation
// allowlist. Exported only for cross-package parity tests in pkg/cli —
// production code should not call this. A defensive copy is returned so
// callers cannot accidentally mutate the package-level map.
func PreserveEmptyParams() map[string]bool {
	out := make(map[string]bool, len(preserveEmpty))
	for k, v := range preserveEmpty {
		out[k] = v
	}
	return out
}

type Terraform struct {
	ctx      *stdcli.Context
	endpoint string
	name     string
	provider string
	status   string
}

type ReleaseVersion struct {
	Major    int
	Minor    int
	Revision int
}

func (rv *ReleaseVersion) toString() string {
	return strconv.Itoa(rv.Major) + "." + strconv.Itoa(rv.Minor) + "." + strconv.Itoa(rv.Revision)
}

func (rv *ReleaseVersion) sameMinor(compare *ReleaseVersion) bool {
	return (rv.Major == compare.Major) && (rv.Minor == compare.Minor)
}

func CreateTerraform(c *stdcli.Context, name string, md *Metadata) (*Terraform, error) {
	if !terraformInstalled(c) {
		return nil, fmt.Errorf("terraform required")
	}

	t := &Terraform{ctx: c, name: name, provider: md.Provider}

	if err := t.create(md.Vars["release"], md.Vars, md.State); err != nil {
		t.Delete()
		return nil, err
	}

	if err := t.init(); err != nil {
		t.Delete()
		return nil, err
	}

	return t, nil
}

func InstallTerraform(c *stdcli.Context, provider, name, version string, options map[string]string) error {
	if !terraformInstalled(c) {
		return fmt.Errorf("terraform required")
	}

	if _, err := terraformEnv(provider); err != nil {
		return err
	}

	t := Terraform{ctx: c, name: name, provider: provider}

	if err := t.create(version, options, nil); err != nil {
		return err
	}

	if err := t.init(); err != nil {
		return err
	}

	vars, err := t.vars()
	if err != nil {
		return err
	}

	if err := t.reconcileBeforeApply(version, vars); err != nil {
		return err
	}

	if err := t.apply(); err != nil {
		return err
	}

	return nil
}

func LoadTerraform(c *stdcli.Context, name string) (*Terraform, error) {
	dir, err := c.SettingDirectory("racks")
	if err != nil {
		return nil, err
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, fmt.Errorf("no such terraform rack: %s", name)
	}

	tf := filepath.Join(dir, name, "main.tf")

	if _, err := os.Stat(tf); os.IsNotExist(err) {
		return nil, fmt.Errorf("no such terraform rack: %s", name)
	}

	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	defer os.Chdir(wd)

	os.Chdir(filepath.Dir(tf))

	terraformBackendRetryEnv()

	data, err := c.Execute("terraform", "output", "-json")
	if err != nil {
		return nil, err
	}

	var output map[string]struct {
		Sensitive bool
		Type      string
		Value     string
	}

	if err := json.Unmarshal(data, &output); err != nil {
		return nil, err
	}

	endpoint := ""
	provider := "unknown"
	status := "unknown"

	if o, ok := output["api"]; ok {
		endpoint = o.Value
		status = "running"
	}

	if _, err := os.Stat(".terraform.tfstate.lock.info"); !os.IsNotExist(err) {
		status = "updating"
	}

	if o, ok := output["provider"]; ok {
		provider = o.Value
	}

	t := &Terraform{
		ctx:      c,
		endpoint: strings.TrimSpace(string(endpoint)),
		name:     name,
		provider: strings.TrimSpace(string(provider)),
		status:   status,
	}

	return t, nil
}

func (t Terraform) Client() (sdk.Interface, error) {
	return sdk.New(t.endpoint)
}

func (t Terraform) Delete() error {
	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	if err := os.RemoveAll(dir); err != nil {
		return err
	}

	return nil
}

func (t Terraform) Endpoint() (*url.URL, error) {
	return url.Parse(t.endpoint)
}

func (Terraform) Latest() (string, error) {
	return getTheLatestRelease()
}

func (t Terraform) Metadata() (*Metadata, error) {
	dir, err := t.settingsDirectory()
	if err != nil {
		return nil, err
	}

	state, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
	if err != nil {
		return nil, err
	}

	vars, err := t.vars()
	if err != nil {
		return nil, err
	}

	vars["name"] = common.CoalesceString(vars["name"], t.name)

	// only 3.11.2+ supports rack_name
	c, err := t.Client()
	if err == nil {
		s, err := c.SystemGet()
		if err == nil && HasSupport(s.Version, MINOR_RACK_NAME_SUPPORT, PATCH_RACK_NAME_SUPPORT) {
			vars["rack_name"] = common.CoalesceString(vars["rack_name"], t.name)
		}
	}

	m := &Metadata{
		Deletable: true,
		Provider:  t.provider,
		State:     state,
		Vars:      vars,
	}

	return m, nil
}

func (t Terraform) MarshalJSON() ([]byte, error) {
	h := map[string]string{
		"name": t.name,
		"type": "terraform",
	}

	return json.Marshal(h)
}

func (t Terraform) Name() string {
	return t.name
}

func (t Terraform) Parameters() (map[string]string, error) {
	vars, err := t.vars()
	if err != nil {
		return nil, err
	}

	delete(vars, "name")
	delete(vars, "region")
	delete(vars, "release")

	return vars, nil
}

func (t Terraform) Provider() string {
	return t.provider
}

func (Terraform) Remote() bool {
	return false
}

func (t Terraform) Status() string {
	return t.status
}

func (t Terraform) Sync() error {
	return fmt.Errorf("sync is only supported for console managed v2 racks")
}

func (t Terraform) Uninstall() error {
	dir, err := t.ctx.SettingDirectory(fmt.Sprintf("racks/%s", t.name))
	if err != nil {
		return err
	}

	if err := terraform(dir, "init", "-no-color", "-upgrade"); err != nil {
		return err
	}

	if w := t.cleanupKarpenter(); w != "" {
		defer fmt.Fprint(os.Stderr, w)
	}

	// destroy-time local-exec scripts run kubectl, which must not reach the operator's current context
	os.Setenv("KUBECONFIG", os.DevNull)

	if err := terraform(dir, "destroy", "-auto-approve", "-no-color", "-refresh=true"); err != nil {
		return err
	}

	if err := t.Delete(); err != nil {
		return err
	}

	return nil
}

func (t Terraform) UpdateParams(params map[string]string) error {
	rotate := params[rotateAPIPasswordParam] == "true"
	delete(params, rotateAPIPasswordParam)

	vars, err := t.vars()
	if err != nil {
		return err
	}

	release, ok := vars["release"]
	if !ok {
		return fmt.Errorf("could not determine current release")
	}

	for k, v := range params {
		vars[k] = v
	}

	if err := t.update(release, vars); err != nil {
		return err
	}

	if err := t.init(); err != nil {
		return err
	}

	if err := t.reconcileBeforeApply(release, vars); err != nil {
		return err
	}

	if rotate {
		if err := t.taintAPIPassword(); err != nil {
			return err
		}
	}

	if err := t.apply(); err != nil {
		return err
	}

	if rotate {
		fmt.Fprintln(os.Stderr, "NOTICE: rotated the rack API password. RACK_URL values that embed the old password no longer work; run 'convox rack access key rotate' to also revoke access tokens.")
	}

	return nil
}

func (t Terraform) UpdateVersion(version string, force bool) error {
	if version != "" && !force {
		r, err := t.Client()
		if err != nil {
			return err
		}
		s, err := r.SystemGet()
		if err != nil {
			return err
		}
		if err := isSkippingMinor(s.Version, version); err != nil {
			return err
		}

		if versionLessThan(version, s.Version) {
			vars, vErr := t.vars()
			if vErr == nil && vars["router_type"] == "contour" {
				return fmt.Errorf("cannot downgrade to %s while router_type=contour is set", version)
			}
		}
	}

	vars, err := t.vars()
	if err != nil {
		return err
	}

	if err := t.update(version, vars); err != nil {
		return err
	}

	if err := t.init(); err != nil {
		return err
	}

	if err := t.reconcileBeforeApply(version, vars); err != nil {
		return err
	}

	if err := t.apply(); err != nil {
		return err
	}

	return nil
}

func (t Terraform) apply() error {
	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	seen, recent := t.reconcileStuckHelmReleases()

	if w := t.inertNLBSecurityGroupWarning(); w != "" {
		defer fmt.Fprint(os.Stderr, w)
	}

	if w := t.nginxImageWarning(); w != "" {
		defer fmt.Fprint(os.Stderr, w)
	}

	if w := t.nativeBuildWarning(); w != "" {
		defer fmt.Fprint(os.Stderr, w)
	}

	start := time.Now()
	stderr := &cappedBuffer{}

	if err := terraformCapture(dir, stderr, "apply", "-auto-approve", "-no-color"); err != nil {
		if !errors.Is(err, errTerraformInterrupted) && !stderr.overflow {
			t.clearFailedHelmReleases(seen, start, stderr.buf.String())
		}

		fmt.Fprint(os.Stderr, recent)

		return err
	}

	return nil
}

// moduleVarNames returns the set of variable names declared by the downloaded
// system module after terraform init. It reads the Terraform modules manifest
// to locate the module directory, then scans .tf files for variable blocks.
func (t Terraform) moduleVarNames() (map[string]bool, error) {
	dir, err := t.settingsDirectory()
	if err != nil {
		return nil, err
	}

	manifestPath := filepath.Join(dir, ".terraform", "modules", "modules.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}

	var manifest struct {
		Modules []struct {
			Key string `json:"Key"`
			Dir string `json:"Dir"`
		} `json:"Modules"`
	}

	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}

	moduleDir := ""
	for _, m := range manifest.Modules {
		if m.Key == "system" {
			moduleDir = filepath.Join(dir, m.Dir)
			break
		}
	}

	if moduleDir == "" {
		return nil, fmt.Errorf("system module not found in manifest")
	}

	files, err := filepath.Glob(filepath.Join(moduleDir, "*.tf"))
	if err != nil {
		return nil, err
	}

	varNames := map[string]bool{}
	re := regexp.MustCompile(`(?m)^variable\s+"([^"]+)"`)

	for _, f := range files {
		content, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, match := range re.FindAllStringSubmatch(string(content), -1) {
			varNames[match[1]] = true
		}
	}

	return varNames, nil
}

// reconcileBeforeApply runs the pre-apply reconcilers. Every path that reaches
// apply() must go through here: install, param update, and version update all
// mutate a live rack, and a path that skips this silently loses the reconcilers.
func (t Terraform) reconcileBeforeApply(release string, vars map[string]string) error {
	if err := t.reconcileVarsWithModule(release); err != nil {
		return err
	}

	return t.reconcileEKSNodeGroupDesired(t.varsAfterModuleReconcile(vars))
}

// varsAfterModuleReconcile returns the variables reconcileVarsWithModule left on disk,
// so a parameter it stripped cannot still drive a reconcile.
func (t Terraform) varsAfterModuleReconcile(fallback map[string]string) map[string]string {
	current, err := t.vars()
	if err != nil || len(current) == 0 {
		return fallback
	}

	return current
}

// reconcileVarsWithModule filters rack parameters to only those accepted by
// the target module version. When a rack changes versions, previously-set
// parameters may not exist in the new version's module. Without filtering,
// Terraform errors with "argument not expected." This scans the downloaded
// module for declared variables and removes any unrecognized parameters from
// both main.tf and vars.json before apply.
func (t Terraform) reconcileVarsWithModule(release string) error {
	accepted, err := t.moduleVarNames()
	if err != nil {
		return nil
	}

	// sanity check: every version should declare name and release
	if !accepted["name"] || !accepted["release"] {
		return nil
	}

	vars, err := t.vars()
	if err != nil {
		return err
	}

	var removed []string
	for k := range vars {
		if !accepted[k] {
			removed = append(removed, k)
		}
	}

	if len(removed) == 0 {
		return nil
	}

	sort.Strings(removed)
	fmt.Fprintf(os.Stderr, "NOTICE: removing parameters not supported by version %s: %s\n",
		release, strings.Join(removed, ", "))

	for _, k := range removed {
		delete(vars, k)
	}

	return t.update(release, vars)
}

type nodeGroupDesired struct {
	Id      *int `json:"id"`
	MinSize *int `json:"min_size"`
	MaxSize *int `json:"max_size"`
}

type pendingUpdate struct {
	nodegroup string
	id        string
}

// KarpenterSystemNodeMaxPerAZ is the Karpenter-mode max_size the system node groups
// render in terraform/cluster/aws/main.tf. A higher minimum makes the apply invalid.
const KarpenterSystemNodeMaxPerAZ = 100

type nodeGroupTargets struct {
	cluster     string
	groups      []nodeGroupDesired
	buildMin    int64
	onDemandMin int64
	systemMin   int64
}

func (t nodeGroupTargets) empty() bool {
	return len(t.groups) == 0 && t.buildMin == 0 && t.onDemandMin == 0 && t.systemMin == 0
}

// reconcileTargets reports the minimums to raise before apply, and whether any are owed.
func (t Terraform) reconcileTargets(vars map[string]string) (nodeGroupTargets, bool) {
	if t.provider != "aws" {
		return nodeGroupTargets{}, false
	}

	targets := targetsFromVars(vars, t.name)

	return targets, !targets.empty()
}

func targetsFromVars(vars map[string]string, name string) nodeGroupTargets {
	targets := nodeGroupTargets{cluster: strings.ToLower(common.CoalesceString(vars["name"], name))}

	if raw := vars["additional_node_groups_config"]; strings.TrimSpace(raw) != "" {
		data := []byte(raw)
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
			data = decoded
		}
		if err := json.Unmarshal(data, &targets.groups); err != nil {
			targets.groups = nil
		}
	}

	if vars["karpenter_enabled"] == "true" {
		targets.systemMin = parseMinimum(vars["karpenter_system_node_min_count_per_az"], KarpenterSystemNodeMaxPerAZ)
		return targets
	}

	if enabled, err := strconv.ParseBool(vars["build_node_enabled"]); err == nil && enabled {
		targets.buildMin = parseMinimum(vars["build_node_min_count"], 100)
	}

	if strings.EqualFold(vars["node_capacity_type"], "mixed") {
		ceiling := int64(100)
		if n, err := strconv.ParseInt(vars["max_on_demand_count"], 10, 64); err == nil {
			ceiling = n
		}
		targets.onDemandMin = parseMinimum(vars["min_on_demand_count"], ceiling)
	}

	return targets
}

func parseMinimum(raw string, ceiling int64) int64 {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 || n > ceiling {
		return 0
	}
	return n
}

// reconcileEKSNodeGroupDesired raises the EKS desiredSize of the additional, build
// and on-demand node groups to their new minimums before apply. AWS only, best-effort.
func (t Terraform) reconcileEKSNodeGroupDesired(vars map[string]string) error {
	targets, ok := t.reconcileTargets(vars)
	if !ok {
		return nil
	}

	region := common.CoalesceString(vars["region"], os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION"))

	s, err := session.NewSession(aws.NewConfig().WithRegion(region))
	if err != nil {
		fmt.Fprintf(os.Stderr, "NOTICE: skipping node group desired size reconcile, could not build aws session: %v\n", err)
		return nil
	}

	return reconcileNodeGroupDesired(eks.New(s), targets)
}

func reconcileNodeGroupDesired(api eksiface.EKSAPI, targets nodeGroupTargets) error {
	cluster := targets.cluster

	listed, err := api.ListNodegroups(&eks.ListNodegroupsInput{ClusterName: aws.String(cluster)})
	if err != nil {
		fmt.Fprintf(os.Stderr, "NOTICE: skipping node group desired size reconcile, could not list node groups for %s: %v\n", cluster, err)
		return nil
	}

	var pending []pendingUpdate

	for i, g := range targets.groups {
		if g.MinSize == nil {
			continue
		}

		key := i
		if g.Id != nil {
			key = *g.Id
		}
		prefix := fmt.Sprintf("%s-additional-%d-", cluster, key)

		matches := matchNodeGroups(listed.Nodegroups, prefix, "")
		if len(matches) == 0 {
			continue
		}

		// create_before_destroy can leave more than one node group per pool, and
		// which one survives is not knowable here, so raise every match: missing
		// the survivor is what blocks the apply.
		if len(matches) > 1 {
			fmt.Fprintf(os.Stderr, "NOTICE: node group id %d matches %d node groups: %s\n", key, len(matches), strings.Join(matches, ", "))
		}

		pending = append(pending, raiseNodeGroupsDesired(api, cluster, matches, int64(*g.MinSize))...)
	}

	if targets.buildMin > 0 {
		matches := matchNodeGroups(listed.Nodegroups, cluster+"-build-", cluster+"-build-additional-")
		if len(matches) > 1 {
			fmt.Fprintf(os.Stderr, "NOTICE: build node group matches %d node groups: %s\n", len(matches), strings.Join(matches, ", "))
		}
		pending = append(pending, raiseNodeGroupsDesired(api, cluster, matches, targets.buildMin)...)
	}

	if targets.systemMin > 0 {
		matches := matchSystemNodeGroups(listed.Nodegroups, cluster)
		pending = append(pending, raiseNodeGroupsDesired(api, cluster, matches, targets.systemMin)...)
	}

	if targets.onDemandMin > 0 {
		matches := matchOnDemandNodeGroups(listed.Nodegroups, cluster)
		if len(matches) > 1 {
			fmt.Fprintf(os.Stderr, "NOTICE: on-demand node group matches %d node groups: %s\n", len(matches), strings.Join(matches, ", "))
		}
		pending = append(pending, raiseNodeGroupsDesired(api, cluster, matches, targets.onDemandMin)...)
	}

	for _, p := range pending {
		waitForNodeGroupUpdate(api, cluster, p.nodegroup, p.id)
	}

	return nil
}

func matchNodeGroups(names []*string, prefix, exclude string) []string {
	var matches []string
	for _, n := range names {
		name := aws.StringValue(n)
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if exclude != "" && strings.HasPrefix(name, exclude) {
			continue
		}
		matches = append(matches, name)
	}
	return matches
}

func matchIndexedNodeGroups(names []*string, cluster, index string) []string {
	re := regexp.MustCompile("^" + regexp.QuoteMeta(cluster) + `-.+-` + index + `[0-9a-f]{16}$`)
	var matches []string
	for _, n := range names {
		name := aws.StringValue(n)
		if strings.HasPrefix(name, cluster+"-build-") || !re.MatchString(name) {
			continue
		}
		matches = append(matches, name)
	}
	return matches
}

// min_on_demand_count reaches system group index 0 only, the sole ON_DEMAND group on a MIXED rack.
func matchOnDemandNodeGroups(names []*string, cluster string) []string {
	return matchIndexedNodeGroups(names, cluster, "0")
}

func matchSystemNodeGroups(names []*string, cluster string) []string {
	return matchIndexedNodeGroups(names, cluster, "[0-9]")
}

func raiseNodeGroupsDesired(api eksiface.EKSAPI, cluster string, names []string, newMin int64) []pendingUpdate {
	var pending []pendingUpdate

	for _, name := range names {
		desc, err := api.DescribeNodegroup(&eks.DescribeNodegroupInput{
			ClusterName:   aws.String(cluster),
			NodegroupName: aws.String(name),
		})
		if err != nil || desc.Nodegroup == nil || desc.Nodegroup.ScalingConfig == nil {
			nodeGroupDebugf("describe node group %s: %v", name, err)
			continue
		}

		currentDesired := aws.Int64Value(desc.Nodegroup.ScalingConfig.DesiredSize)
		currentMax := aws.Int64Value(desc.Nodegroup.ScalingConfig.MaxSize)

		if newMin <= currentDesired {
			continue
		}

		// widen max too: EKS validates desired <= max against the pre-apply live max.
		scaling := &eks.NodegroupScalingConfig{DesiredSize: aws.Int64(newMin)}
		if newMin > currentMax {
			scaling.MaxSize = aws.Int64(newMin)
		}

		out, err := api.UpdateNodegroupConfig(&eks.UpdateNodegroupConfigInput{
			ClusterName:   aws.String(cluster),
			NodegroupName: aws.String(name),
			ScalingConfig: scaling,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "NOTICE: could not raise desired size on node group %s: %v\n", name, err)
			continue
		}

		fmt.Fprintf(os.Stderr, "NOTICE: raising node group %s desired size to %d before apply\n", name, newMin)

		if out.Update != nil {
			pending = append(pending, pendingUpdate{nodegroup: name, id: aws.StringValue(out.Update.Id)})
		}
	}

	return pending
}

func waitForNodeGroupUpdate(api eksiface.EKSAPI, cluster, nodegroup, id string) {
	if id == "" {
		return
	}

	// 80 polls x 30s ~ 40min, matching the SDK nodegroup-active waiter.
	for i := 0; i < 80; i++ {
		out, err := api.DescribeUpdate(&eks.DescribeUpdateInput{
			Name:          aws.String(cluster),
			NodegroupName: aws.String(nodegroup),
			UpdateId:      aws.String(id),
		})
		if err != nil {
			nodeGroupDebugf("describe update %s/%s: %v", nodegroup, id, err)
			return
		}
		if out.Update == nil || aws.StringValue(out.Update.Status) != eks.UpdateStatusInProgress {
			return
		}
		time.Sleep(30 * time.Second)
	}
}

func nodeGroupDebugf(format string, args ...interface{}) {
	if os.Getenv("CONVOX_DEBUG") == "true" {
		fmt.Fprintf(os.Stderr, "DEBUG: node group desired reconcile: "+format+"\n", args...)
	}
}

func (t Terraform) create(release string, vars map[string]string, state []byte) error {
	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	if _, err := terraformEnv(t.provider); err != nil {
		return err
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		return fmt.Errorf("rack name in use: %s", t.name)
	}

	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	delete(vars, rotateAPIPasswordParam)

	if err := t.update(release, vars); err != nil {
		return err
	}

	if state != nil {
		if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), state, 0600); err != nil {
			return err
		}
	}

	return nil
}

func (t Terraform) init() error {
	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	if err := terraform(dir, "init", "-force-copy", "-no-color", "-upgrade"); err != nil {
		return err
	}

	return nil
}

func (t Terraform) taintAPIPassword() error {
	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	return terraform(dir, "taint", "-no-color", "-allow-missing", apiPasswordAddress)
}

func (t Terraform) settingsDirectory() (string, error) {
	return t.ctx.SettingDirectory(fmt.Sprintf("racks/%s", t.name))
}

func (t Terraform) update(release string, vars map[string]string) error {
	currentVersion := ""
	if vars != nil && vars["release"] != "" {
		currentVersion = vars["release"]
	}
	if release == "" {
		v, err := terraformLatestVersion(currentVersion)
		if err != nil {
			return err
		}
		release = v

	}

	if vars == nil {
		vars = map[string]string{}
	}

	vars["name"] = common.CoalesceString(vars["name"], t.name)
	vars["release"] = release

	pv, err := terraformProviderVars(t.provider)
	if err != nil {
		return err
	}

	if err := t.writeVars(vars); err != nil {
		return err
	}

	for k, v := range pv {
		if _, ok := vars[k]; !ok {
			vars[k] = v
		}
	}

	dir, err := t.settingsDirectory()
	if err != nil {
		return err
	}

	tf := filepath.Join(dir, "main.tf")

	// only 3.11.2+ supports rack_name
	if HasSupport(release, MINOR_RACK_NAME_SUPPORT, PATCH_RACK_NAME_SUPPORT) {
		vars["rack_name"] = common.CoalesceString(vars["rack_name"], t.name)
	}

	// support for telemetry
	// if HasSupport(release, MINOR_TELEMETRY_SUPPORTED, PATCH_TELEMETRY_SUPPORTED) {
	// 	vars["settings"] = dir
	// }

	params := map[string]interface{}{
		"Name":     t.name,
		"Provider": t.provider,
		"Vars":     vars,
	}

	if err := terraformWriteTemplate(tf, release, params); err != nil {
		return err
	}

	if backend := os.Getenv("CONVOX_TERRAFORM_BACKEND"); backend != "" {
		if err := terraformWriteBackend(filepath.Join(dir, "backend.tf"), backend); err != nil {
			return err
		}
	}

	return nil
}

// HasSupport compares the release version with the given minor and patch version
// returns true if the release version is greater than or equal to the given minor and patch version
func HasSupport(release string, minor, patch int) bool {
	rv, err := ConvertToReleaseVersion(release)
	if err != nil {
		return false
	}

	if rv != nil {
		if rv.Minor > minor || (rv.Minor == minor && rv.Revision >= patch) {
			return true
		}
	}

	return false
}

func (t Terraform) vars() (map[string]string, error) {
	vars := map[string]string{}

	vf, err := t.varsFile()
	if err != nil {
		return nil, err
	}

	if _, err := os.Stat(vf); !os.IsNotExist(err) {
		data, err := os.ReadFile(vf)
		if err != nil {
			return nil, err
		}

		if err := json.Unmarshal(data, &vars); err != nil {
			return nil, err
		}
	}

	return vars, nil
}

func (t Terraform) varsFile() (string, error) {
	dir, err := t.settingsDirectory()
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return "", fmt.Errorf("error loading rack: %s", t.name)
	}

	vf := filepath.Join(dir, "vars.json")

	return vf, nil
}

func (t Terraform) writeVars(vars map[string]string) error {
	for k, v := range vars {
		if strings.TrimSpace(v) == "" && !preserveEmpty[k] {
			delete(vars, k)
		}
	}

	data, err := json.MarshalIndent(vars, "", "  ")
	if err != nil {
		return err
	}

	vf, err := t.varsFile()
	if err != nil {
		return err
	}

	if err := os.WriteFile(vf, data, 0600); err != nil {
		return err
	}

	return nil
}

func listTerraform(c *stdcli.Context) ([]Terraform, error) {
	dir, err := c.SettingDirectory("racks")
	if err != nil {
		return nil, err
	}

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return []Terraform{}, nil
	}

	subs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	ts := []Terraform{}

	for _, sub := range subs {
		if !isDir(dir, sub) {
			continue
		}

		t, err := LoadTerraform(c, sub.Name())
		if err != nil {
			fmt.Printf("err: %+v\n", err)
			continue
		}

		ts = append(ts, *t)
	}

	return ts, nil
}

// isDir reports whether an entry in dir is a directory, following symlinks so that a rack directory can be linked
// in from elsewhere (for example, a git checkout that holds the rack's Terraform).
func isDir(dir string, entry os.DirEntry) bool {
	if entry.Type()&os.ModeSymlink == 0 {
		return entry.IsDir()
	}

	fi, err := os.Stat(filepath.Join(dir, entry.Name()))

	return err == nil && fi.IsDir()
}

func optionalEnv(vars ...string) map[string]string {
	env := map[string]string{}

	for _, k := range vars {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}

	return env
}

func requireEnv(vars ...string) (map[string]string, error) {
	env := map[string]string{}
	missing := []string{}

	for _, k := range vars {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		} else {
			missing = append(missing, k)
		}
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("required env: %s", strings.Join(missing, ", "))
	}

	return env, nil
}

func terraform(dir string, args ...string) error {
	return terraformCapture(dir, nil, args...)
}

func terraformCapture(dir string, capture io.Writer, args ...string) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	defer os.Chdir(wd)

	if err := os.Chdir(dir); err != nil {
		return err
	}

	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)

	os.Setenv("AWS_STS_REGIONAL_ENDPOINTS", "regional")
	terraformBackendRetryEnv()

	red := &redactor{}
	red.seed(terraformSecrets()...)

	errw := io.Writer(os.Stderr)
	if capture != nil {
		errw = io.MultiWriter(capture, os.Stderr)
	}

	stdout := &redactWriter{red: red, w: os.Stdout}
	stderr := &redactWriter{red: red, w: errw}

	run := runTerraform
	if TestTerraform != nil {
		run = TestTerraform
	}

	err = run(stdout, stderr, args...)

	stdout.Flush()
	stderr.Flush()

	return err
}

var terraformBackendRetry = map[string]string{
	"TF_HTTP_RETRY_MAX":           "10",
	"TF_HTTP_RETRY_WAIT_MIN":      "2",
	"TF_HTTP_RETRY_WAIT_MAX":      "15",
	"TF_REGISTRY_DISCOVERY_RETRY": "5",
	"TF_REGISTRY_CLIENT_TIMEOUT":  "30",
}

// Terraform's defaults give up on the state backend after three seconds and on the registry after two attempts.
func terraformBackendRetryEnv() {
	for k, v := range terraformBackendRetry {
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

func terraformEnv(provider string) (map[string]string, error) {
	switch provider {
	case "aws":
		env, err := requireEnv("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY")
		if err != nil {
			return nil, err
		}
		for k, v := range optionalEnv("AWS_SESSION_TOKEN") {
			env[k] = v
		}
		return env, nil
	case "azure":
		return requireEnv("ARM_CLIENT_ID", "ARM_CLIENT_SECRET", "ARM_SUBSCRIPTION_ID", "ARM_TENANT_ID")
	case "do":
		return requireEnv("DIGITALOCEAN_ACCESS_ID", "DIGITALOCEAN_SECRET_KEY", "DIGITALOCEAN_TOKEN")
	case "gcp":
		return requireEnv("GOOGLE_CREDENTIALS", "GOOGLE_PROJECT")
	case "oci":
		env, err := requireEnv("OCI_TENANCY_OCID", "OCI_USER_OCID", "OCI_FINGERPRINT", "OCI_PRIVATE_KEY", "OCI_REGION")
		if err != nil {
			return nil, err
		}
		// defaults to the tenancy root
		for k, v := range optionalEnv("OCI_COMPARTMENT_OCID") {
			env[k] = v
		}
		return env, nil
	default:
		return map[string]string{}, nil
	}
}

func terraformInstalled(c *stdcli.Context) bool {
	_, err := c.Execute("terraform", "version")
	return err == nil
}

func terraformLatestVersion(current string) (string, error) {
	if TestLatest != "" {
		return TestLatest, nil
	}

	currentReleaseVersion, err := ConvertToReleaseVersion(current)
	if err != nil {
		return getTheLatestRelease()
	} else {
		return getLatestRevisionForCurrentVersion(currentReleaseVersion)
	}
}

func getTheLatestRelease() (string, error) {
	var release struct {
		Tag string `json:"tag_name"`
	}

	err := getGitHubReleaseData("https://api.github.com/repos/convox/convox/releases/latest", &release)
	if err != nil {
		return "", err
	}

	return release.Tag, nil
}

func getGitHubReleaseData(url string, response interface{}) error {
	res, err := http.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(data, &response); err != nil {
		return err
	}

	return nil
}

func getLatestRevisionForCurrentVersion(currentReleaseVersion *ReleaseVersion) (string, error) {
	page := 1
	moreReleases := true
	for moreReleases {
		response := []struct {
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
			Tag        string `json:"tag_name"`
		}{}

		err := getGitHubReleaseData(fmt.Sprintf("https://api.github.com/repos/convox/convox/releases?per_page=100&page=%s", strconv.Itoa(page)), &response)
		if err != nil {
			return "", err
		}

		for _, release := range response {
			thisReleaseVersion, err := ConvertToReleaseVersion(release.Tag)
			if err != nil {
				continue
			}
			if !release.Draft && !release.Prerelease && currentReleaseVersion.sameMinor(thisReleaseVersion) {
				return release.Tag, nil
			} else {
				continue
			}
		}
		moreReleases = (len(response) == 100)
		page++
	}

	return "", fmt.Errorf("No published revisions found for this version: %s", currentReleaseVersion.toString())
}

func ConvertToReleaseVersion(version string) (*ReleaseVersion, error) {
	release := &ReleaseVersion{}
	releaseVersion := strings.Split(version, ".")
	if len(releaseVersion) != 3 {
		return nil, fmt.Errorf("Version not in Major.Minor.Revision format: %s", version)
	}

	major, err := strconv.Atoi(releaseVersion[0])
	if err != nil {
		return nil, fmt.Errorf("Major not a number: %s", releaseVersion[0])
	}
	minor, err := strconv.Atoi(releaseVersion[1])
	if err != nil {
		return nil, fmt.Errorf("Minor not a number: %s", releaseVersion[1])
	}
	revision, err := strconv.Atoi(releaseVersion[2])
	if err != nil {
		return nil, fmt.Errorf("Revision not a number: %s", releaseVersion[2])
	}

	release.Major = major
	release.Minor = minor
	release.Revision = revision

	return release, nil
}

func terraformProviderVars(provider string) (map[string]string, error) {
	switch provider {
	case "do":
		vars := map[string]string{
			"access_id":  os.Getenv("DIGITALOCEAN_ACCESS_ID"),
			"secret_key": os.Getenv("DIGITALOCEAN_SECRET_KEY"),
			"token":      os.Getenv("DIGITALOCEAN_TOKEN"),
		}
		return vars, nil
	case "oci":
		vars := map[string]string{
			"compartment_ocid": os.Getenv("OCI_COMPARTMENT_OCID"),
			"fingerprint":      os.Getenv("OCI_FINGERPRINT"),
			"private_key":      os.Getenv("OCI_PRIVATE_KEY"),
			"region":           os.Getenv("OCI_REGION"),
			"tenancy_ocid":     os.Getenv("OCI_TENANCY_OCID"),
			"user_ocid":        os.Getenv("OCI_USER_OCID"),
		}
		return vars, nil
	default:
		return map[string]string{}, nil
	}
}

func terraformTemplateHelpers() template.FuncMap {
	return template.FuncMap{
		"hcl": hclEscape,
		"keys": func(h map[string]string) []string {
			ks := []string{}
			for k := range h {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			return ks
		},
	}
}

// hclEscape renders s as the body of an HCL quoted string, without the quotes.
func hclEscape(s string) string {
	buf := make([]byte, 0, len(s))

	for i, r := range s {
		switch r {
		case '\n':
			buf = append(buf, '\\', 'n')
		case '\r':
			buf = append(buf, '\\', 'r')
		case '\t':
			buf = append(buf, '\\', 't')
		case '"':
			buf = append(buf, '\\', '"')
		case '\\':
			buf = append(buf, '\\', '\\')
		case '$', '%':
			buf = utf8.AppendRune(buf, r)
			// only ${ and %{ introduce a template, so only those are doubled
			if i+1 < len(s) && s[i+1] == '{' {
				buf = utf8.AppendRune(buf, r)
			}
		default:
			if unicode.IsPrint(r) {
				buf = utf8.AppendRune(buf, r)
			} else if r < 0x10000 {
				buf = append(buf, fmt.Sprintf("\\u%04x", r)...)
			} else {
				buf = append(buf, fmt.Sprintf("\\U%08x", r)...)
			}
		}
	}

	return string(buf)
}

func terraformWriteBackend(filename, backend string) error {
	u, err := url.Parse(backend)
	if err != nil {
		return err
	}

	pw, _ := u.User.Password()

	params := map[string]interface{}{
		"Address":    fmt.Sprintf("https://%s%s", u.Host, u.Path),
		"Password":   pw,
		"SkipVerify": fmt.Sprintf("%t", os.Getenv("CONVOX_TERRAFORM_BACKEND_INSECURE") == "true"),
		"Username":   u.User.Username(),
	}

	t, err := template.New("main").Funcs(terraformTemplateHelpers()).Parse(`
		terraform {
			backend "http" {
				address        = "{{hcl .Address}}/state"
				username       = "{{hcl .Username}}"
				password       = "{{hcl .Password}}"
				lock_address   = "{{hcl .Address}}/lock"
				lock_method    = "POST"
				unlock_address = "{{hcl .Address}}/lock"
				unlock_method  = "DELETE"
				skip_cert_verification = {{.SkipVerify}}
			}
		}`,
	)
	if err != nil {
		return err
	}

	fd, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer fd.Close()

	if err := t.Execute(fd, params); err != nil {
		return err
	}

	return nil
}

func terraformWriteTemplate(filename, version string, params map[string]interface{}) error {
	if source := os.Getenv("CONVOX_TERRAFORM_SOURCE"); source != "" {
		params["Source"] = fmt.Sprintf(source, params["Provider"])
	} else {
		params["Source"] = fmt.Sprintf("github.com/convox/convox//terraform/system/%s?ref=%s", params["Provider"], version)
	}

	params["Release"] = version

	t, err := template.New("main").Funcs(terraformTemplateHelpers()).Parse(`
		module "system" {
			source = "{{hcl .Source}}"

			{{- range (keys .Vars) }}
			{{.}} = "{{hcl (index $.Vars .)}}"
			{{- end }}
		}

		output "api" {
			value     = module.system.api
			sensitive = true
		}

		output "provider" {
			value = "{{hcl .Provider}}"
		}

		output "release" {
			value = "{{hcl (index .Vars "release")}}"
		}`,
	)
	if err != nil {
		return err
	}

	fd, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer fd.Close()

	if err := t.Execute(fd, params); err != nil {
		return err
	}

	return nil
}

func versionLessThan(a, b string) bool {
	pa := strings.Split(strings.SplitN(a, "-", 2)[0], ".")
	pb := strings.Split(strings.SplitN(b, "-", 2)[0], ".")
	if len(pa) < 3 || len(pb) < 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		va, _ := strconv.Atoi(pa[i])
		vb, _ := strconv.Atoi(pb[i])
		if va < vb {
			return true
		}
		if va > vb {
			return false
		}
	}
	return false
}
