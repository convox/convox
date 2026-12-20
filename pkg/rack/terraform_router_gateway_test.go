package rack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

var routerGatewayProviders = []string{"aws", "azure", "do", "gcp", "metal"}

func TestRouterGatewayTerraformVariables(t *testing.T) {
	files := []string{"router/nginx/variables.tf"}
	for _, p := range routerGatewayProviders {
		for _, layer := range []string{"system", "rack", "router"} {
			files = append(files, layer+"/"+p+"/variables.tf")
		}
	}

	for _, rel := range files {
		f := readTerraformFile(t, rel)

		for name, def := range map[string]string{"router_type": `"nginx"`, "router_migration": `"auto"`} {
			v := labelledBlock(t, f.body, "variable", name)
			typ, ok := v.Attributes["type"]
			require.Truef(t, ok, "%s %s has no type", rel, name)
			dflt, ok := v.Attributes["default"]
			require.Truef(t, ok, "%s %s has no default", rel, name)
			assert.Equalf(t, "string", f.text(typ.Expr.Range()), "%s %s", rel, name)
			assert.Equalf(t, def, f.text(dflt.Expr.Range()), "%s %s", rel, name)
		}
	}
}

func TestRouterGatewayTerraformPassThrough(t *testing.T) {
	for _, p := range routerGatewayProviders {
		for _, hop := range []struct {
			file   string
			module string
		}{
			{"system/" + p + "/main.tf", "rack"},
			{"rack/" + p + "/main.tf", "router"},
			{"router/" + p + "/main.tf", "nginx"},
		} {
			f := readTerraformFile(t, hop.file)
			m := labelledBlock(t, f.body, "module", hop.module)

			for _, name := range []string{"router_type", "router_migration"} {
				attr, ok := m.Attributes[name]
				require.Truef(t, ok, "%s module %s does not pass %s", hop.file, hop.module, name)
				assert.Equalf(t, "var."+name, f.text(attr.Expr.Range()), "%s module %s", hop.file, hop.module)
			}
		}

		f := readTerraformFile(t, "router/"+p+"/main.tf")
		nginx := labelledBlock(t, f.body, "module", "nginx")
		cp, ok := nginx.Attributes["cloud_provider"]
		require.Truef(t, ok, "router/%s module nginx does not pass cloud_provider", p)
		assert.Equalf(t, `"`+p+`"`, f.text(cp.Expr.Range()), p)
	}
}

func evalRouterExpr(t *testing.T, expr hclsyntax.Expression, vars, locals map[string]cty.Value) cty.Value {
	t.Helper()

	ctx := &hcl.EvalContext{
		Variables: map[string]cty.Value{},
		Functions: map[string]function.Function{
			"lower":     stdlib.LowerFunc,
			"tostring":  stdlib.MakeToFunc(cty.String),
			"trimspace": stdlib.TrimSpaceFunc,
		},
	}

	if vars != nil {
		ctx.Variables["var"] = cty.ObjectVal(vars)
	}

	if locals != nil {
		ctx.Variables["local"] = cty.ObjectVal(locals)
	}

	v, diags := expr.Value(ctx)
	require.Falsef(t, diags.HasErrors(), "evaluate: %v", diags)

	return v
}

func routerNginxLocals(t *testing.T, body *hclsyntax.Body) hclsyntax.Attributes {
	t.Helper()

	for _, b := range nestedBlocks(body, "locals") {
		if _, ok := b.Body.Attributes["nginx_enabled"]; ok {
			return b.Body.Attributes
		}
	}

	t.Fatal("no locals block holds nginx_enabled")

	return nil
}

func TestRouterGatewayTerraformNginxEnabled(t *testing.T) {
	f := readTerraformFile(t, "router/nginx/main.tf")
	locals := routerNginxLocals(t, f.body)

	for _, name := range []string{"router_type", "router_migration", "nginx_enabled"} {
		_, ok := locals[name]
		require.Truef(t, ok, "local %s missing", name)
	}

	tests := []struct {
		typ       string
		migration string
		want      bool
	}{
		{"nginx", "auto", true},
		{"nginx", "complete", true},
		{"contour", "complete", true},
		{"envoy-gateway", "auto", true},
		{"envoy-gateway", "hold", true},
		{"envoy-gateway", "force", true},
		{"envoy-gateway", "", true},
		{"envoy-gateway", "complete", false},
		{" Envoy-Gateway ", "COMPLETE\n", false},
	}

	for _, tt := range tests {
		vars := map[string]cty.Value{
			"router_type":      cty.StringVal(tt.typ),
			"router_migration": cty.StringVal(tt.migration),
		}

		l := map[string]cty.Value{
			"router_type":      evalRouterExpr(t, locals["router_type"].Expr, vars, nil),
			"router_migration": evalRouterExpr(t, locals["router_migration"].Expr, vars, nil),
		}

		got := evalRouterExpr(t, locals["nginx_enabled"].Expr, vars, l)
		assert.Equalf(t, tt.want, got.True(), "%q %q", tt.typ, tt.migration)
	}

	vars := map[string]cty.Value{
		"router_type":      cty.StringVal(" Envoy-Gateway "),
		"router_migration": cty.StringVal("COMPLETE\n"),
	}
	assert.Equal(t, "envoy-gateway", evalRouterExpr(t, locals["router_type"].Expr, vars, nil).AsString())
	assert.Equal(t, "complete", evalRouterExpr(t, locals["router_migration"].Expr, vars, nil).AsString())
}

func TestRouterGatewayTerraformNginxCount(t *testing.T) {
	f := readTerraformFile(t, "router/nginx/main.tf")

	for _, tc := range []struct {
		kind  string
		name  string
		count string
	}{
		{"kubernetes_deployment", "ingress-nginx", "local.nginx_enabled ? 1 : 0"},
		{"kubernetes_horizontal_pod_autoscaler", "router", "local.nginx_enabled ? 1 : 0"},
		{"kubernetes_deployment", "ingress-nginx-internal", "var.internal_router && local.nginx_enabled ? 1 : 0"},
		{"kubernetes_horizontal_pod_autoscaler", "router-internal", "var.internal_router && local.nginx_enabled ? 1 : 0"},
	} {
		count, ok := terraformResource(t, f.body, tc.kind, tc.name).Attributes["count"]
		require.Truef(t, ok, "%s.%s has no count", tc.kind, tc.name)
		assert.Equalf(t, tc.count, f.text(count.Expr.Range()), "%s.%s", tc.kind, tc.name)
	}

	out := readTerraformFile(t, "router/nginx/outputs.tf")

	for _, name := range []string{"selector", "selector-internal"} {
		value, ok := labelledBlock(t, out.body, "output", name).Attributes["value"]
		require.Truef(t, ok, "output %s has no value", name)
		assert.Emptyf(t, value.Expr.Variables(), "output %s", name)
	}
}

func TestRouterGatewayTerraformParamsConfigMap(t *testing.T) {
	f := readTerraformFile(t, "router/nginx/main.tf")
	cm := terraformResource(t, f.body, "kubernetes_config_map", "router-params")

	assert.NotContains(t, cm.Attributes, "count")
	assert.NotContains(t, cm.Attributes, "depends_on")

	metadata := nestedBlock(t, cm, "metadata").Body
	name, ok := metadata.Attributes["name"]
	require.True(t, ok, "metadata has no name")
	assert.Equal(t, `"router-params"`, f.text(name.Expr.Range()))
	namespace, ok := metadata.Attributes["namespace"]
	require.True(t, ok, "metadata has no namespace")
	assert.Equal(t, "var.namespace", f.text(namespace.Expr.Range()))

	data, ok := cm.Attributes["data"]
	require.True(t, ok, "router-params has no data")

	tests := []struct {
		vars   map[string]cty.Value
		locals map[string]cty.Value
		want   map[string]string
	}{
		{
			vars: map[string]cty.Value{
				"internal_router":         cty.True,
				"replicas_min":            cty.NumberIntVal(2),
				"replicas_max":            cty.NumberIntVal(10),
				"proxy_protocol":          cty.False,
				"ssl_protocols":           cty.StringVal("TLSv1.2 TLSv1.3"),
				"ssl_ciphers":             cty.StringVal(""),
				"nginx_additional_config": cty.StringVal("use-forwarded-headers=true"),
				"karpenter_enabled":       cty.True,
				"set_priority_class":      cty.True,
				"cloud_provider":          cty.StringVal("gcp"),
			},
			locals: map[string]cty.Value{
				"router_type":      cty.StringVal("envoy-gateway"),
				"router_migration": cty.StringVal("complete"),
			},
			want: map[string]string{
				"type":                    "envoy-gateway",
				"migration":               "complete",
				"internal_router":         "true",
				"replicas_min":            "2",
				"replicas_max":            "10",
				"proxy_protocol":          "false",
				"ssl_protocols":           "TLSv1.2 TLSv1.3",
				"ssl_ciphers":             "",
				"nginx_additional_config": "true",
				"karpenter_enabled":       "true",
				"set_priority_class":      "true",
				"cloud_provider":          "gcp",
			},
		},
		{
			vars: map[string]cty.Value{
				"internal_router":         cty.False,
				"replicas_min":            cty.NumberIntVal(1),
				"replicas_max":            cty.NumberIntVal(1),
				"proxy_protocol":          cty.StringVal("true"),
				"ssl_protocols":           cty.StringVal(""),
				"ssl_ciphers":             cty.StringVal("ECDHE-RSA-AES128-GCM-SHA256"),
				"nginx_additional_config": cty.StringVal(""),
				"karpenter_enabled":       cty.False,
				"set_priority_class":      cty.False,
				"cloud_provider":          cty.StringVal("metal"),
			},
			locals: map[string]cty.Value{
				"router_type":      cty.StringVal("nginx"),
				"router_migration": cty.StringVal("auto"),
			},
			want: map[string]string{
				"type":                    "nginx",
				"migration":               "auto",
				"internal_router":         "false",
				"replicas_min":            "1",
				"replicas_max":            "1",
				"proxy_protocol":          "true",
				"ssl_protocols":           "",
				"ssl_ciphers":             "ECDHE-RSA-AES128-GCM-SHA256",
				"nginx_additional_config": "false",
				"karpenter_enabled":       "false",
				"set_priority_class":      "false",
				"cloud_provider":          "metal",
			},
		},
	}

	for i, tt := range tests {
		v := evalRouterExpr(t, data.Expr, tt.vars, tt.locals)

		got := map[string]string{}
		for k, e := range v.AsValueMap() {
			require.Truef(t, e.Type().Equals(cty.String), "row %d key %s is %s", i, k, e.Type().FriendlyName())
			got[k] = e.AsString()
		}

		assert.Equalf(t, tt.want, got, "row %d", i)
	}
}

func TestRouterGatewayTerraformServiceLifecycle(t *testing.T) {
	moved := []string{"spec[0].selector", "spec[0].port[0].target_port", "spec[0].port[1].target_port"}

	for _, tc := range []struct {
		file string
		name string
		keep string
	}{
		{"router/aws/main.tf", "router", "spec[0].load_balancer_class"},
		{"router/aws/main.tf", "router_extra", "spec[0].load_balancer_class"},
		{"router/aws/main.tf", "router-internal", "spec[0].load_balancer_class"},
		{"router/gcp/main.tf", "router", ""},
		{"router/azure/main.tf", "router", ""},
		{"router/do/main.tf", "router", "metadata[0].annotations"},
		{"router/metal/main.tf", "router", "metadata[0].annotations"},
	} {
		f := readTerraformFile(t, tc.file)
		svc := terraformResource(t, f.body, "kubernetes_service", tc.name)

		lifecycles := nestedBlocks(svc, "lifecycle")
		require.Lenf(t, lifecycles, 1, "%s %s lifecycle", tc.file, tc.name)

		ignore, ok := lifecycles[0].Body.Attributes["ignore_changes"]
		require.Truef(t, ok, "%s %s has no ignore_changes", tc.file, tc.name)

		list, ok := ignore.Expr.(*hclsyntax.TupleConsExpr)
		require.Truef(t, ok, "%s %s ignore_changes is not a list", tc.file, tc.name)

		var entries []string
		for _, e := range list.Exprs {
			entries = append(entries, f.text(e.Range()))
		}

		assert.Subsetf(t, entries, moved, "%s %s", tc.file, tc.name)
		if tc.keep != "" {
			assert.Containsf(t, entries, tc.keep, "%s %s", tc.file, tc.name)
		}

		var portNames []string
		for _, port := range nestedBlocks(nestedBlock(t, svc, "spec").Body, "port") {
			name, ok := port.Body.Attributes["name"]
			require.Truef(t, ok, "%s %s port has no name", tc.file, tc.name)
			portNames = append(portNames, f.text(name.Expr.Range()))
		}
		assert.Equalf(t, []string{`"http"`, `"https"`}, portNames, "%s %s", tc.file, tc.name)
	}
}

func TestRouterGatewayTerraformAPIRouterTypeEnv(t *testing.T) {
	f := readTerraformFile(t, "api/aws/main.tf")

	env, ok := labelledBlock(t, f.body, "module", "k8s").Attributes["env"]
	require.True(t, ok, "module k8s has no env")

	obj, ok := env.Expr.(*hclsyntax.ObjectConsExpr)
	require.True(t, ok, "module k8s env is not an object")

	var value hclsyntax.Expression
	for _, item := range obj.Items {
		if f.text(item.KeyExpr.Range()) == "ROUTER_TYPE" {
			value = item.ValueExpr
		}
	}
	require.NotNil(t, value, "module k8s env has no ROUTER_TYPE")

	for in, want := range map[string]string{"nginx": "nginx", "contour": "contour", "envoy-gateway": "nginx"} {
		got := evalRouterExpr(t, value, map[string]cty.Value{"router_type": cty.StringVal(in)}, nil)
		assert.Equalf(t, want, got.AsString(), in)
	}
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()

	root, err := repoRootFromTestFile()
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(root, rel))
	require.NoError(t, err)

	return string(data)
}

func TestRouterGatewayTerraformFluentdTags(t *testing.T) {
	const redact = "<filter rack.*.app.system.service.ingress-nginx rack.*.app.system.service.ingress-nginx-internal rack.*.app.system.service.envoy-gateway rack.*.app.system.service.envoy-gateway-internal>"

	aws, es := readRepoFile(t, "terraform/fluentd/aws/target.conf.tpl"), readRepoFile(t, "terraform/fluentd/elasticsearch/target.conf.tpl")
	assert.Contains(t, aws, redact)
	assert.Contains(t, es, redact)
	assert.Contains(t, aws, "<match rack.*.app.system.service.ingress-nginx rack.*.app.system.service.envoy-gateway>")
	assert.Contains(t, aws, "<match rack.*.app.system.service.ingress-nginx.access rack.*.app.system.service.envoy-gateway.access>")
	assert.NotContains(t, aws, "envoy-gateway-internal.access")
	assert.Equal(t, 1, strings.Count(aws, `log_stream_name "/nginx-access-logs"`))
}
