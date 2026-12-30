package rack

import (
	"testing"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	"gopkg.in/yaml.v3"
)

func TestAPICertIssuerTerraform(t *testing.T) {
	f := readTerraformFile(t, "api/aws/main.tf")

	locals := nestedBlock(t, f.body, "locals").Body.Attributes
	require.Contains(t, locals, "api_cert_issuer")

	for in, want := range map[string]string{
		"letsencrypt": "letsencrypt",
		"self-signed": "self-signed",
		"Self-Signed": "letsencrypt",
		"":            "letsencrypt",
	} {
		got := evalRouterExpr(t, locals["api_cert_issuer"].Expr, map[string]cty.Value{"api_cert_issuer": cty.StringVal(in)}, nil)
		assert.Equalf(t, want, got.AsString(), "%q", in)
	}

	module := labelledBlock(t, f.body, "module", "k8s").Attributes
	require.Contains(t, module, "api_cert_issuer")
	assert.Equal(t, "local.api_cert_issuer", f.text(module["api_cert_issuer"].Expr.Range()))

	for attr, key := range map[string]string{"annotations": `"cert-manager.io/cluster-issuer"`, "env": "API_CERT_ISSUER"} {
		obj, ok := module[attr].Expr.(*hclsyntax.ObjectConsExpr)
		require.Truef(t, ok, "%s is not an object", attr)

		value := ""
		for _, item := range obj.Items {
			if f.text(item.KeyExpr.Range()) == key {
				value = f.text(item.ValueExpr.Range())
			}
		}
		assert.Equalf(t, "local.api_cert_issuer", value, "%s %s", attr, key)
	}

	assert.Contains(t, readRepoFile(t, "provider/k8s/k8s.go"), `os.Getenv("API_CERT_ISSUER")`)
}

func TestAPICertIssuerContourCertificate(t *testing.T) {
	f := readTerraformFile(t, "api/k8s/main.tf")
	body := terraformResource(t, f.body, "kubectl_manifest", "api_certificate").Attributes["yaml_body"].Expr

	def := labelledBlock(t, readTerraformFile(t, "api/k8s/variables.tf").body, "variable", "api_cert_issuer").Attributes["default"]
	require.NotNil(t, def)
	assert.Equal(t, "letsencrypt", evalRouterExpr(t, def.Expr, nil, nil).AsString())

	for _, issuer := range []string{"letsencrypt", "self-signed"} {
		rendered := evalRouterExpr(t, body, map[string]cty.Value{
			"api_cert_issuer": cty.StringVal(issuer),
			"cert_duration":   cty.StringVal("2160h"),
			"domain":          cty.StringVal("rack.test"),
			"namespace":       cty.StringVal("rack-system"),
		}, nil)

		var cert struct {
			Spec struct {
				IssuerRef map[string]string `yaml:"issuerRef"`
				Duration  string            `yaml:"duration"`
			} `yaml:"spec"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(rendered.AsString()), &cert))
		assert.Equal(t, map[string]string{"name": issuer, "kind": "ClusterIssuer", "group": "cert-manager.io"}, cert.Spec.IssuerRef)
		assert.Equal(t, "2160h", cert.Spec.Duration)
	}
}
