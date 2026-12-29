package rackparams

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func TestRouterParamValuesMatchParamsYAML(t *testing.T) {
	type paramsFile struct {
		Groups []struct {
			Params []struct {
				Name          string   `yaml:"name"`
				AllowedValues []string `yaml:"allowedValues,omitempty"`
			} `yaml:"params"`
		} `yaml:"Groups"`
	}

	for _, p := range []string{"aws", "gcp", "azure", "do"} {
		t.Run(p, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "assets", "provider", p, "params.yaml"))
			require.NoError(t, err)

			var file paramsFile
			require.NoError(t, yaml.Unmarshal(data, &file))

			allowed := map[string][]string{}
			for _, g := range file.Groups {
				for _, param := range g.Params {
					allowed[param.Name] = param.AllowedValues
				}
			}

			if p == "do" {
				assert.Equal(t, []string{"nginx"}, routerTypeValues[p])
				assert.NotContains(t, allowed, "router_type")
				assert.NotContains(t, allowed, "router_migration")
				return
			}

			assert.ElementsMatch(t, routerTypeValues[p], allowed["router_type"])
			assert.ElementsMatch(t, routerMigrationValues, allowed["router_migration"])
		})
	}
}

func TestRegexesMatchParamsYAML(t *testing.T) {
	data, err := os.ReadFile("../../assets/provider/azure/params.yaml")
	require.NoError(t, err)

	var file struct {
		Groups []struct {
			Params []struct{ Name, Regex string }
		} `yaml:"Groups"`
	}
	require.NoError(t, yaml.Unmarshal(data, &file))

	regexes := map[string]string{}
	for _, g := range file.Groups {
		for _, p := range g.Params {
			regexes[p.Name] = p.Regex
		}
	}

	require.Equal(t, k8sVersionPinRe.String(), regexes["k8s_version_pin"])
	require.Equal(t, nodeOSMaintenanceWindowRe.String(), regexes["node_os_maintenance_window"])
}
