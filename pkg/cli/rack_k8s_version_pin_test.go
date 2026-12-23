package cli

import (
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
	"gopkg.in/yaml.v3"
)

const k8sVersionPinParam = "k8s_version_pin"

func TestValidateAndMutateParams_K8sVersionPin(t *testing.T) {
	tests := []struct {
		value   string
		wantErr bool
	}{
		{"1.36.6", false},
		{"1.36.0", false},
		{"1.36.12", false},
		{"", false},
		{"  ", false},
		{"1.36", true},
		{"1.36.", true},
		{"1.36.06", true},
		{"1.036.6", true},
		{"v1.36.6", true},
		{"1.36.6-gke.1", true},
		{"1.36.6 ", true},
		{"latest", true},
		{"null", true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			for _, force := range []bool{false, true} {
				params := map[string]string{k8sVersionPinParam: tt.value}
				err := validateAndMutateParams(params, "azure", map[string]string{k8sVersionPinParam: "1.36.4"}, force)
				if tt.wantErr {
					require.ErrorContains(t, err, "such as 1.36.6", "force=%v", force)
					continue
				}
				require.NoError(t, err, "force=%v", force)
				require.Equal(t, strings.TrimSpace(tt.value), params[k8sVersionPinParam])
			}
		})
	}

	for _, provider := range []string{"aws", "do", "gcp", "metal", "local"} {
		err := validateAndMutateParams(map[string]string{k8sVersionPinParam: "1.36.6"}, provider, map[string]string{}, false)
		require.ErrorContains(t, err, "unknown parameter", provider)
	}
}

func TestK8sVersionPinWired(t *testing.T) {
	for _, path := range []string{"../../terraform/system/azure/variables.tf", "../../terraform/cluster/azure/variables.tf"} {
		def, ok := parseTFVariableDefaults(t, path)[k8sVersionPinParam]
		require.True(t, ok, "%s: no variable %s", path, k8sVersionPinParam)
		require.Empty(t, def, path)
	}
	assertFluentdParamPassed(t, "../../terraform/system/azure/main.tf", "cluster", k8sVersionPinParam)

	var file struct {
		Groups []struct {
			Params []struct{ Name, Default, Regex string }
		} `yaml:"Groups"`
	}
	require.NoError(t, yaml.Unmarshal(mustReadFile(t, "../../assets/provider/azure/params.yaml"), &file))
	for _, g := range file.Groups {
		for _, p := range g.Params {
			if p.Name == k8sVersionPinParam {
				require.Equal(t, "null", p.Default)
				require.Equal(t, k8sVersionPinRe.String(), p.Regex)
				return
			}
		}
	}
	t.Fatalf("params.yaml has no %s", k8sVersionPinParam)
}

func TestAzureVersionsFollowPin(t *testing.T) {
	got := map[string]string{}
	for _, path := range []string{"../../terraform/cluster/azure/main.tf", "../../terraform/cluster/azure/node_pools.tf"} {
		src := mustReadFile(t, path)
		require.NotContains(t, string(src), "latest_version", path)

		for _, block := range parseHCLBody(t, path).Blocks {
			if block.Type != "resource" {
				continue
			}
			name := strings.Join(block.Labels, ".")
			if attr, ok := block.Body.Attributes["kubernetes_version"]; ok {
				got[name] = string(attr.Expr.Range().SliceBytes(src))
			}
			if attr, ok := block.Body.Attributes["orchestrator_version"]; ok {
				got[name] = string(attr.Expr.Range().SliceBytes(src))
			}
			for _, sub := range block.Body.Blocks {
				if attr, ok := sub.Body.Attributes["orchestrator_version"]; ok {
					got[name+"."+sub.Type] = string(attr.Expr.Range().SliceBytes(src))
				}
			}
		}
	}
	require.Equal(t, map[string]string{
		"azurerm_kubernetes_cluster.rack":                       "local.k8s_version",
		"azurerm_kubernetes_cluster.rack.default_node_pool":     "local.k8s_version",
		"azurerm_kubernetes_cluster_node_pool.additional":       "local.k8s_version",
		"azurerm_kubernetes_cluster_node_pool.build_additional": "local.k8s_version",
	}, got)
}

func TestAzureK8sVersionLocal(t *testing.T) {
	var expr hclsyntax.Expression
	for _, block := range parseHCLBody(t, "../../terraform/cluster/azure/main.tf").Blocks {
		if attr, ok := block.Body.Attributes["k8s_version"]; ok && block.Type == "locals" {
			expr = attr.Expr
		}
	}
	require.NotNil(t, expr)

	for _, tt := range []struct{ version, pin, want string }{
		{"1.36", "", "1.36"},
		{"1.36", "1.36.6", "1.36.6"},
		{"1.36", "1.35.9", "1.36"},
		{"1.36", "1.37.2", "1.36"},
		{"1.36", "1.360.1", "1.36"},
		{"1.36", "null", "1.36"},
		{"1.37", "1.36.6", "1.37"},
	} {
		v, diags := expr.Value(&hcl.EvalContext{
			Variables: map[string]cty.Value{"var": cty.ObjectVal(map[string]cty.Value{
				"k8s_version":      cty.StringVal(tt.version),
				k8sVersionPinParam: cty.StringVal(tt.pin),
			})},
			Functions: map[string]function.Function{"length": stdlib.StrlenFunc, "substr": stdlib.SubstrFunc},
		})
		require.False(t, diags.HasErrors(), "%s pinned to %q: %v", tt.version, tt.pin, diags)
		require.Equal(t, tt.want, v.AsString(), "%s pinned to %q", tt.version, tt.pin)
	}
}
