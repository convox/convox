package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestValidateAndMutateParams_BuildRegistryScope(t *testing.T) {
	const warning = "WARNING: build_registry_scope=app covers registry access only."

	complete := map[string]string{
		"app_rack_url_disable":     "true",
		"pod_imds_block_enabled":   "true",
		"build_imds_block_enabled": "true",
		"pod_security_standard":    "restricted",
		"pod_security_mode":        "enforce",
	}

	for _, provider := range appRackURLProviders {
		for _, value := range []string{"App", "true", "app ", "none"} {
			err := validateAndMutateParams(map[string]string{"build_registry_scope": value}, provider, map[string]string{}, false)
			require.EqualError(t, err, "param 'build_registry_scope' must be 'rack' or 'app'", "%s %q", provider, value)
		}
		require.Error(t, validateAndMutateParams(map[string]string{"build_registry_scope": ""}, provider, map[string]string{}, false))

		tests := []struct {
			name    string
			params  map[string]string
			current map[string]string
			want    string
		}{
			{"rack", map[string]string{"build_registry_scope": "rack"}, nil, ""},
			{"not in the command", map[string]string{"app_rack_url_disable": "false"}, map[string]string{"build_registry_scope": "app"}, ""},
			{"complete", map[string]string{"build_registry_scope": "app"}, complete, ""},
			{"one missing", map[string]string{"build_registry_scope": "app", "app_rack_url_disable": "false"}, complete, "also set app_rack_url_disable=true.\n"},
			{"mode is not enforce", map[string]string{"build_registry_scope": "app", "pod_security_mode": "warn"}, complete, "also set pod_security_mode=enforce.\n"},
		}

		all := "also set app_rack_url_disable=true pod_security_standard=baseline pod_security_mode=enforce.\n"
		if provider == "aws" {
			all = "also set app_rack_url_disable=true pod_imds_block_enabled=true build_imds_block_enabled=true pod_security_standard=baseline pod_security_mode=enforce.\n"
		}
		tests = append(tests, struct {
			name    string
			params  map[string]string
			current map[string]string
			want    string
		}{"nothing set", map[string]string{"build_registry_scope": "app"}, map[string]string{}, all})

		for _, tt := range tests {
			t.Run(provider+" "+tt.name, func(t *testing.T) {
				out := captureStderr(t, func() {
					require.NoError(t, validateAndMutateParams(tt.params, provider, tt.current, false))
				})
				if tt.want == "" {
					require.NotContains(t, out, warning)
					return
				}
				require.Contains(t, out, warning)
				require.Contains(t, out, tt.want)
			})
		}
	}

	err := validateAndMutateParams(map[string]string{"build_registry_scope": "app"}, "local", map[string]string{}, false)
	require.ErrorContains(t, err, "unknown parameter")
}

func TestRegistryScopeAndPodSecurityWired(t *testing.T) {
	params := []struct {
		name string
		env  string
		def  string
		form []string
	}{
		{"build_registry_scope", "BUILD_REGISTRY_SCOPE", "rack", []string{"rack", "app"}},
		{"pod_security_standard", "POD_SECURITY_STANDARD", "", []string{"baseline", "restricted"}},
		{"pod_security_mode", "POD_SECURITY_MODE", "warn", []string{"warn", "audit", "enforce"}},
	}

	for _, param := range params {
		if localKnownParams[param.name] {
			t.Errorf("localKnownParams has %s", param.name)
		}
		if !paramGroups["security"][param.name] {
			t.Errorf("the security group is missing %s", param.name)
		}

		for _, provider := range appRackURLProviders {
			if !providerKnownParams[provider][param.name] {
				t.Errorf("%sKnownParams is missing %s", provider, param.name)
			}

			for _, tier := range []string{"system", "rack", "api"} {
				path := fmt.Sprintf("../../terraform/%s/%s/variables.tf", tier, provider)
				found := false
				for _, block := range parseHCLBody(t, path).Blocks {
					if block.Type != "variable" || len(block.Labels) != 1 || block.Labels[0] != param.name {
						continue
					}
					found = true
					def, ok := block.Body.Attributes["default"]
					if !ok {
						t.Errorf("%s: %s declares no default", path, param.name)
						continue
					}
					if src := strings.TrimSpace(string(def.Expr.Range().SliceBytes(mustReadFile(t, path)))); src != fmt.Sprintf("%q", param.def) {
						t.Errorf("%s: %s default is %s; want %q", path, param.name, src, param.def)
					}
				}
				if !found {
					t.Errorf("%s: no variable %s", path, param.name)
				}
			}

			assertFluentdParamPassed(t, fmt.Sprintf("../../terraform/system/%s/main.tf", provider), "rack", param.name)
			assertFluentdParamPassed(t, fmt.Sprintf("../../terraform/rack/%s/main.tf", provider), "api", param.name)

			path := fmt.Sprintf("../../terraform/api/%s/main.tf", provider)
			if src := moduleEnv(t, path, "k8s")[param.env]; src != "var."+param.name {
				t.Errorf("%s: module k8s env %s is %q; want var.%s", path, param.env, src, param.name)
			}

			if provider == "metal" {
				continue
			}

			var form struct {
				Groups []struct {
					Name   string `yaml:"name"`
					Params []struct {
						Name          string   `yaml:"name"`
						Default       string   `yaml:"default"`
						Type          string   `yaml:"type"`
						AllowedValues []string `yaml:"allowedValues"`
					} `yaml:"params"`
				} `yaml:"Groups"`
			}
			data, err := os.ReadFile(fmt.Sprintf("../../assets/provider/%s/params.yaml", provider))
			require.NoError(t, err)
			require.NoError(t, yaml.Unmarshal(data, &form))

			found := false
			for _, g := range form.Groups {
				for _, p := range g.Params {
					if p.Name == param.name {
						found = true
						require.Equal(t, "Security & Compliance", g.Name, "%s %s", provider, param.name)
						require.Equal(t, "string", p.Type, "%s %s", provider, param.name)
						require.Equal(t, param.def, p.Default, "%s %s", provider, param.name)
						require.Equal(t, param.form, p.AllowedValues, "%s %s", provider, param.name)
					}
				}
			}
			if !found {
				t.Errorf("%s params.yaml is missing %s", provider, param.name)
			}
		}
	}
}
