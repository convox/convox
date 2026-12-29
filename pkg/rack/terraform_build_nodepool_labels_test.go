package rack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
	"gopkg.in/yaml.v3"
)

func buildNodePoolLabels(t *testing.T, param string) map[string]string {
	t.Helper()

	f := readTerraformFile(t, "cluster/aws/karpenter_nodepool.tf")

	ctx := &hcl.EvalContext{
		Variables: map[string]cty.Value{
			"var": cty.ObjectVal(map[string]cty.Value{
				"build_arm_type":                          cty.False,
				"karpenter_build_capacity_types":          cty.StringVal("on-demand"),
				"karpenter_build_consolidate_after":       cty.StringVal("60s"),
				"karpenter_build_cpu_limit":               cty.NumberIntVal(32),
				"karpenter_build_disruption_budget_nodes": cty.StringVal("100%"),
				"karpenter_build_instance_families":       cty.StringVal(""),
				"karpenter_build_instance_sizes":          cty.StringVal(""),
				"karpenter_build_memory_limit_gb":         cty.NumberIntVal(256),
				"karpenter_build_native_archs":            cty.StringVal(""),
				"karpenter_build_node_labels":             cty.StringVal(param),
				"karpenter_disruption_block_duration":     cty.StringVal(""),
				"karpenter_disruption_block_schedule":     cty.StringVal(""),
				"karpenter_node_expiry":                   cty.StringVal("720h"),
			}),
		},
		Functions: map[string]function.Function{
			"compact":   stdlib.CompactFunc,
			"merge":     stdlib.MergeFunc,
			"split":     stdlib.SplitFunc,
			"trimspace": stdlib.TrimSpaceFunc,
		},
	}

	labels, ok := nestedBlock(t, f.body, "locals").Body.Attributes["karpenter_build_extra_labels"]
	require.True(t, ok, "local karpenter_build_extra_labels not found")

	v, diags := labels.Expr.Value(ctx)
	require.Falsef(t, diags.HasErrors(), "evaluate labels: %v", diags)

	ctx.Variables["local"] = cty.ObjectVal(map[string]cty.Value{"karpenter_build_extra_labels": v})

	manifest, ok := terraformResource(t, f.body, "kubectl_manifest", "karpenter_nodepool_build").Attributes["yaml_body"]
	require.True(t, ok, "build NodePool has no yaml_body")

	call, ok := manifest.Expr.(*hclsyntax.FunctionCallExpr)
	require.True(t, ok, "yaml_body is not a function call")
	require.Equal(t, "templatefile", call.Name)
	require.Len(t, call.Args, 2)

	args, diags := call.Args[1].Value(ctx)
	require.Falsef(t, diags.HasErrors(), "evaluate template arguments: %v", diags)

	root, err := repoRootFromTestFile()
	require.NoError(t, err)

	path := filepath.Join(root, "terraform", "cluster", "aws", "templates", "karpenter-nodepool-build.yaml.tpl")

	src, err := os.ReadFile(path)
	require.NoError(t, err)

	tpl, diags := hclsyntax.ParseTemplate(src, path, hcl.InitialPos)
	require.Falsef(t, diags.HasErrors(), "parse template: %v", diags)

	out, diags := tpl.Value(&hcl.EvalContext{Variables: args.AsValueMap()})
	require.Falsef(t, diags.HasErrors(), "render template: %v", diags)

	var pool struct {
		Spec struct {
			Template struct {
				Metadata struct {
					Labels map[string]string
				}
			}
		}
	}
	require.NoError(t, yaml.Unmarshal([]byte(out.AsString()), &pool))

	return pool.Spec.Template.Metadata.Labels
}

func TestBuildNodePoolExcludedFromLoadBalancers(t *testing.T) {
	const exclude = "node.kubernetes.io/exclude-from-external-load-balancers"

	for name, tc := range map[string]struct {
		param string
		want  map[string]string
	}{
		"unset":                {"", map[string]string{exclude: "true"}},
		"other label":          {"team=platform", map[string]string{exclude: "true", "team": "platform"}},
		"already set":          {exclude + "=true,team=platform", map[string]string{exclude: "true", "team": "platform"}},
		"set to another value": {exclude + "=false", map[string]string{exclude: "false"}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.want["convox-build"] = "true"
			tc.want["convox.io/nodepool"] = "build"

			assert.Equal(t, tc.want, buildNodePoolLabels(t, tc.param))
		})
	}
}
