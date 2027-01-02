package cli

import (
	"reflect"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

const casOptionsTag = "k8s.io/cluster-autoscaler/node-template/autoscaling-options/"

var casKarpenterFlags = []string{
	"--scale-down-unneeded-time=87600h",
	"--scale-down-unready-time=87600h",
	"--max-bulk-soft-taint-count=0",
	"--new-pod-scale-up-delay=60s",
}

func casNodeGroup(minSize, maxSize int64, asg string) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"scaling_config": cty.TupleVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"min_size": cty.NumberIntVal(minSize),
			"max_size": cty.NumberIntVal(maxSize),
		})}),
		"resources": cty.TupleVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"autoscaling_groups": cty.TupleVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
				"name": cty.StringVal(asg),
			})}),
		})}),
	})
}

type casRack struct {
	karpenter     bool
	system        []cty.Value
	build         []cty.Value
	additional    map[string]cty.Value
	configuredIDs []int64
}

func (r casRack) context(t *testing.T) *hcl.EvalContext {
	t.Helper()

	ctx := &hcl.EvalContext{
		Variables: map[string]cty.Value{
			"var": cty.ObjectVal(map[string]cty.Value{
				"karpenter_enabled":  cty.BoolVal(r.karpenter),
				"build_node_enabled": cty.BoolVal(len(r.build) > 0),
			}),
			"aws_eks_cluster": cty.ObjectVal(map[string]cty.Value{
				"cluster": cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal("rack1")}),
			}),
			"aws_eks_node_group": cty.ObjectVal(map[string]cty.Value{
				"cluster":            cty.TupleVal(r.system),
				"cluster-build":      cty.TupleVal(r.build),
				"cluster_additional": cty.ObjectVal(r.additional),
			}),
		},
		Functions: map[string]function.Function{
			"coalesce": stdlib.CoalesceFunc,
			"concat":   stdlib.ConcatFunc,
			"merge":    stdlib.MergeFunc,
		},
	}

	exprs := map[string]hclsyntax.Expression{}
	for _, block := range parseHCLBody(t, "../../terraform/cluster/aws/autoscaler.tf").Blocks {
		if block.Type == "locals" {
			for name, attr := range block.Body.Attributes {
				exprs[name] = attr.Expr
			}
		}
	}

	configured := make([]cty.Value, len(r.configuredIDs))
	for i, id := range r.configuredIDs {
		configured[i] = cty.ObjectVal(map[string]cty.Value{"id": cty.NumberIntVal(id)})
	}

	locals := map[string]cty.Value{
		"tags":                                 cty.MapVal(map[string]cty.Value{"Rack": cty.StringVal("rack1")}),
		"additional_node_groups_with_defaults": cty.TupleVal(configured),
	}
	for _, name := range []string{"cas_additional_nodes_args", "cas_scale_down_tags", "cas_karpenter_args", "cas_discovery_args"} {
		expr, ok := exprs[name]
		if !ok {
			t.Fatalf("autoscaler.tf: no local %s", name)
		}
		ctx.Variables["local"] = cty.ObjectVal(locals)
		v, diags := expr.Value(ctx)
		if diags.HasErrors() {
			t.Fatalf("evaluate local.%s: %v", name, diags)
		}
		locals[name] = v
	}
	ctx.Variables["local"] = cty.ObjectVal(locals)

	return ctx
}

func casStrings(v cty.Value) []string {
	var out []string
	for it := v.ElementIterator(); it.Next(); {
		_, ev := it.Element()
		out = append(out, ev.AsString())
	}
	return out
}

func casModuleTags(t *testing.T, path, module string, ctx *hcl.EvalContext) map[string]string {
	t.Helper()

	for _, block := range parseHCLBody(t, path).Blocks {
		if block.Type != "module" || len(block.Labels) != 1 || block.Labels[0] != module {
			continue
		}
		attr, ok := block.Body.Attributes["asg_tags"]
		if !ok {
			t.Fatalf("%s: module %q has no asg_tags", path, module)
		}
		v, diags := attr.Expr.Value(ctx)
		if diags.HasErrors() {
			t.Fatalf("%s: evaluate module %q asg_tags: %v", path, module, diags)
		}
		out := map[string]string{}
		for k, ev := range v.AsValueMap() {
			out[k] = ev.AsString()
		}
		return out
	}

	t.Fatalf("%s: no module %q", path, module)
	return nil
}

func TestKarpenterAutoscalerNodeGroups(t *testing.T) {
	sysA, sysB, sysC := casNodeGroup(1, 100, "sys-a"), casNodeGroup(1, 100, "sys-b"), casNodeGroup(1, 100, "sys-c")

	cases := []struct {
		name string
		rack casRack
		want []string
	}{
		{
			"karpenter off keeps auto-discovery",
			casRack{system: []cty.Value{sysA, sysB, sysC}, build: []cty.Value{casNodeGroup(1, 100, "build")}},
			[]string{
				"--node-group-auto-discovery=asg:tag=k8s.io/cluster-autoscaler/enabled,k8s.io/cluster-autoscaler/rack1",
				"--balance-similar-node-groups",
				"--balancing-ignore-label=eks.amazonaws.com/nodegroup-image",
				"--balancing-ignore-label=eks.amazonaws.com/sourceLaunchTemplateVersion",
				"--balancing-ignore-label=node.kubernetes.io/instance-type",
				"--balancing-ignore-label=beta.kubernetes.io/instance-type",
			},
		},
		{
			"karpenter on, system group only, build node disabled",
			casRack{karpenter: true, system: []cty.Value{sysA}},
			append([]string{"--nodes=1:100:sys-a"}, casKarpenterFlags...),
		},
		{
			"karpenter on, system, build and additional groups",
			casRack{
				karpenter:     true,
				system:        []cty.Value{casNodeGroup(2, 100, "sys-a"), sysB, sysC},
				build:         []cty.Value{casNodeGroup(0, 100, "build")},
				additional:    map[string]cty.Value{"1": casNodeGroup(1, 5, "ang-gpu")},
				configuredIDs: []int64{1},
			},
			append([]string{
				"--nodes=2:100:sys-a",
				"--nodes=1:100:sys-b",
				"--nodes=1:100:sys-c",
				"--nodes=0:0:build",
				"--nodes=1:5:ang-gpu",
			}, casKarpenterFlags...),
		},
		{
			"karpenter on, additional group 3 removed from the config but not yet destroyed",
			casRack{
				karpenter: true,
				system:    []cty.Value{sysA},
				additional: map[string]cty.Value{
					"2":  casNodeGroup(1, 5, "ang-2"),
					"3":  casNodeGroup(1, 5, "ang-3"),
					"10": casNodeGroup(1, 5, "ang-10"),
				},
				configuredIDs: []int64{2, 10},
			},
			append([]string{"--nodes=1:100:sys-a", "--nodes=1:5:ang-10", "--nodes=1:5:ang-2"}, casKarpenterFlags...),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.rack.context(t)
			got := casStrings(ctx.Variables["local"].GetAttr("cas_discovery_args"))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("cas_discovery_args\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestKarpenterAutoscalerScaleDownTags(t *testing.T) {
	restore := map[string]string{
		casOptionsTag + "scaledownunneededtime": "10m",
		casOptionsTag + "scaledownunreadytime":  "20m",
	}

	for _, karpenter := range []bool{false, true} {
		ctx := casRack{karpenter: karpenter}.context(t)

		want := map[string]string{"Rack": "rack1"}
		if karpenter {
			for k, v := range restore {
				want[k] = v
			}
		}
		if got := casModuleTags(t, "../../terraform/cluster/aws/main.tf", "asg_tags_build", ctx); !reflect.DeepEqual(got, want) {
			t.Errorf("karpenter=%t: asg_tags_build\n got: %v\nwant: %v", karpenter, got, want)
		}
	}

	ctx := casRack{karpenter: true}.context(t)
	ctx.Variables["each"] = cty.ObjectVal(map[string]cty.Value{
		"value": cty.ObjectVal(map[string]cty.Value{
			"label": cty.NullVal(cty.String),
			"tags":  cty.MapVal(map[string]cty.Value{casOptionsTag + "scaledownunneededtime": cty.StringVal("1h")}),
		}),
	})

	want := map[string]string{
		"k8s.io/cluster-autoscaler/node-template/label/convox.io/label": "custom",
		casOptionsTag + "scaledownunneededtime":                         "1h",
		casOptionsTag + "scaledownunreadytime":                          "20m",
	}
	if got := casModuleTags(t, "../../terraform/cluster/aws/node_groups.tf", "asg_tags_cluster_additional", ctx); !reflect.DeepEqual(got, want) {
		t.Errorf("asg_tags_cluster_additional\n got: %v\nwant: %v", got, want)
	}
}

func TestKarpenterAutoscalerAlwaysRuns(t *testing.T) {
	ctx := casRack{karpenter: true, system: []cty.Value{casNodeGroup(1, 100, "sys-a")}}.context(t)

	one := func(name string, expr hcl.Expression) {
		t.Helper()

		v, diags := expr.Value(ctx)
		if diags.HasErrors() {
			t.Fatalf("evaluate %s: %v", name, diags)
		}
		if !v.Equals(cty.NumberIntVal(1)).True() {
			t.Errorf("%s is %s; want 1 on a Karpenter rack with no additional node groups", name, v.GoString())
		}
	}

	var deployment, pdb bool
	for _, block := range parseHCLBody(t, "../../terraform/cluster/aws/autoscaler.tf").Blocks {
		if block.Type != "resource" || len(block.Labels) != 2 || block.Labels[1] != "autoscaler" {
			continue
		}
		switch block.Labels[0] {
		case "kubernetes_deployment":
			for _, inner := range block.Body.Blocks {
				if inner.Type != "spec" {
					continue
				}
				replicas, ok := inner.Body.Attributes["replicas"]
				if !ok {
					t.Fatalf("kubernetes_deployment.autoscaler: no spec.replicas")
				}
				deployment = true
				one("kubernetes_deployment.autoscaler spec.replicas", replicas.Expr)
			}
		case "kubernetes_pod_disruption_budget_v1":
			pdb = true
			if count, ok := block.Body.Attributes["count"]; ok {
				one("kubernetes_pod_disruption_budget_v1.autoscaler count", count.Expr)
			}
		}
	}
	if !deployment || !pdb {
		t.Fatalf("autoscaler.tf: deployment found %t, pod disruption budget found %t", deployment, pdb)
	}
}
