package rack

import (
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

func TestApiIngressDependencyAnnotation(t *testing.T) {
	f := readTerraformFile(t, "api/k8s/main.tf")
	ingress := terraformResource(t, f.body, "kubernetes_ingress_v1", "api")

	annotations, ok := nestedBlock(t, ingress, "metadata").Body.Attributes["annotations"]
	require.True(t, ok, "metadata has no annotations")

	eval := func(helmIDs string) map[string]cty.Value {
		v, diags := annotations.Expr.Value(&hcl.EvalContext{
			Variables: map[string]cty.Value{
				"local": cty.ObjectVal(map[string]cty.Value{"ingress_annotations": cty.MapValEmpty(cty.String)}),
				"var":   cty.ObjectVal(map[string]cty.Value{"cluster_helm_ids": cty.StringVal(helmIDs)}),
			},
			Functions: map[string]function.Function{"merge": stdlib.MergeFunc},
		})
		require.False(t, diags.HasErrors(), "evaluate annotations: %v", diags)

		return v.AsValueMap()
	}

	require.NotContains(t, eval(""), dependencyAnnotation)
	require.Equal(t, cty.StringVal("a,b"), eval("a,b")[dependencyAnnotation])
}
