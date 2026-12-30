package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestValidateAndMutateParams_APICertIssuer(t *testing.T) {
	for _, value := range []string{"null", "Self-Signed", "self-signed ", "selfsigned", "true"} {
		for _, force := range []bool{false, true} {
			err := validateAndMutateParams(map[string]string{"api_cert_issuer": value}, "aws", map[string]string{}, force)
			require.EqualError(t, err, "param 'api_cert_issuer' must be 'letsencrypt' or 'self-signed'", "%q", value)
		}
	}

	require.Error(t, validateAndMutateParams(map[string]string{"api_cert_issuer": ""}, "aws", map[string]string{}, false))

	for _, provider := range []string{"azure", "do", "gcp", "local", "metal"} {
		err := validateAndMutateParams(map[string]string{"api_cert_issuer": "self-signed"}, provider, map[string]string{}, false)
		require.ErrorContains(t, err, "unknown parameter", provider)
	}
}

func TestValidateAndMutateParams_APICertIssuerWarnings(t *testing.T) {
	const (
		trust  = "WARNING: clients that check the rack API certificate refuse one from the rack's own CA."
		expiry = "WARNING: a cert_duration under 720h with api_cert_issuer=self-signed"
	)

	selfSigned := map[string]string{"api_cert_issuer": "self-signed"}

	tests := []struct {
		name    string
		params  map[string]string
		current map[string]string
		want    []string
	}{
		{"self-signed", selfSigned, map[string]string{"cert_duration": "2160h"}, []string{trust}},
		{"from letsencrypt", selfSigned, map[string]string{"api_cert_issuer": "letsencrypt"}, []string{trust}},
		{"already self-signed", selfSigned, selfSigned, nil},
		{"letsencrypt", map[string]string{"api_cert_issuer": "letsencrypt"}, map[string]string{"api_cert_issuer": "self-signed", "cert_duration": "240h"}, nil},
		{"other parameter", map[string]string{"idle_timeout": "3600"}, map[string]string{"api_cert_issuer": "self-signed", "cert_duration": "240h"}, nil},
		{"stored short duration", selfSigned, map[string]string{"cert_duration": "719h"}, []string{trust, expiry}},
		{"720h", selfSigned, map[string]string{"cert_duration": "720h"}, []string{trust}},
		{"duration on a self-signed rack", map[string]string{"cert_duration": "240h"}, selfSigned, []string{expiry}},
		{"duration on a letsencrypt rack", map[string]string{"cert_duration": "240h"}, map[string]string{}, nil},
		{"both", map[string]string{"api_cert_issuer": "self-signed", "cert_duration": "240h"}, map[string]string{"cert_duration": "2160h"}, []string{trust, expiry}},
		{"contour", selfSigned, map[string]string{"cert_duration": "240h", "router_type": "contour"}, []string{trust, expiry}},
		{"nginx on standby", selfSigned, map[string]string{"cert_duration": "240h", "router_type": "envoy-gateway", "router_migration": "auto"}, []string{trust, expiry}},
		{"nginx removed", selfSigned, map[string]string{"cert_duration": "240h", "router_type": "envoy-gateway", "router_migration": "complete"}, []string{trust}},
		{"nginx restored with the duration", map[string]string{"cert_duration": "240h", "router_migration": "auto"}, map[string]string{"api_cert_issuer": "self-signed", "router_type": "envoy-gateway", "router_migration": "complete"}, []string{expiry}},
		{"nginx restored with the issuer", map[string]string{"api_cert_issuer": "self-signed", "router_migration": "auto"}, map[string]string{"cert_duration": "240h", "router_type": "envoy-gateway", "router_migration": "complete"}, []string{trust, expiry}},
		{"back to nginx", map[string]string{"api_cert_issuer": "self-signed", "router_type": "nginx"}, map[string]string{"cert_duration": "240h", "router_type": "envoy-gateway", "router_migration": "complete"}, []string{trust, expiry}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStderr(t, func() {
				require.NoError(t, validateAndMutateParams(tt.params, "aws", tt.current, false))
			})
			for _, warning := range []string{trust, expiry} {
				want := 0
				for _, w := range tt.want {
					if w == warning {
						want = 1
					}
				}
				require.Equal(t, want, strings.Count(out, warning), "%s\n%s", warning, out)
			}
		})
	}
}

func TestAPICertIssuerWired(t *testing.T) {
	require.True(t, awsKnownParams["api_cert_issuer"])
	require.True(t, paramGroups["ingress"]["api_cert_issuer"])

	for _, tier := range []string{"system", "rack", "api"} {
		path := fmt.Sprintf("../../terraform/%s/aws/variables.tf", tier)
		def := ""
		for _, block := range parseHCLBody(t, path).Blocks {
			if block.Type == "variable" && block.Labels[0] == "api_cert_issuer" {
				def = string(block.Body.Attributes["default"].Expr.Range().SliceBytes(mustReadFile(t, path)))
			}
		}
		require.Equal(t, `"letsencrypt"`, def, path)
	}

	assertFluentdParamPassed(t, "../../terraform/system/aws/main.tf", "rack", "api_cert_issuer")
	assertFluentdParamPassed(t, "../../terraform/rack/aws/main.tf", "api", "api_cert_issuer")

	var form struct {
		Groups []struct {
			Params []struct {
				Name          string   `yaml:"name"`
				Default       string   `yaml:"default"`
				Type          string   `yaml:"type"`
				AllowedValues []string `yaml:"allowedValues"`
			} `yaml:"params"`
		} `yaml:"Groups"`
	}
	data, err := os.ReadFile("../../assets/provider/aws/params.yaml")
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(data, &form))

	found := false
	for _, g := range form.Groups {
		for _, p := range g.Params {
			if p.Name == "api_cert_issuer" {
				found = true
				require.Equal(t, "string", p.Type)
				require.Equal(t, "letsencrypt", p.Default)
				require.Equal(t, []string{"letsencrypt", "self-signed"}, p.AllowedValues)
			}
		}
	}
	require.True(t, found, "aws params.yaml is missing api_cert_issuer")
}
