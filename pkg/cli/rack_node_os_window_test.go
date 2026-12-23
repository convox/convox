package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const nodeOSWindowParam = "node_os_maintenance_window"

func TestValidateAndMutateParams_NodeOSMaintenanceWindow(t *testing.T) {
	tests := []struct {
		value   string
		wantErr bool
	}{
		{"Sunday 06:00 4h", false},
		{"Saturday 23:59 24h", false},
		{"Wednesday 00:00 10h", false},
		{"", false},
		{"  ", false},
		{"sunday 06:00 4h", true},
		{"Sun 06:00 4h", true},
		{"Sunday 6:00 4h", true},
		{"Sunday 24:00 4h", true},
		{"Sunday 06:60 4h", true},
		{"Sunday 06:00 3h", true},
		{"Sunday 06:00 25h", true},
		{"Sunday 06:00 04h", true},
		{"Sunday 06:00 4", true},
		{"Sunday 06:00", true},
		{"06:00 4h", true},
		{"Sunday  06:00 4h", true},
		{"Sunday 06:00 4h ", true},
		{"Sunday 06:00 4h UTC", true},
		{"null", true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			for _, force := range []bool{false, true} {
				params := map[string]string{nodeOSWindowParam: tt.value}
				err := validateAndMutateParams(params, "azure", map[string]string{nodeOSWindowParam: "Monday 01:00 4h"}, force)
				if tt.wantErr {
					require.ErrorContains(t, err, "such as 'Sunday 06:00 4h'", "force=%v", force)
					continue
				}
				require.NoError(t, err, "force=%v", force)
				require.Equal(t, strings.TrimSpace(tt.value), params[nodeOSWindowParam])
			}
		})
	}

	for _, provider := range []string{"aws", "do", "gcp", "metal", "local"} {
		err := validateAndMutateParams(map[string]string{nodeOSWindowParam: "Sunday 06:00 4h"}, provider, map[string]string{}, false)
		require.ErrorContains(t, err, "unknown parameter", provider)
	}
}

func TestNodeOSMaintenanceWindowWired(t *testing.T) {
	for _, path := range []string{"../../terraform/system/azure/variables.tf", "../../terraform/cluster/azure/variables.tf"} {
		def, ok := parseTFVariableDefaults(t, path)[nodeOSWindowParam]
		require.True(t, ok, "%s: no variable %s", path, nodeOSWindowParam)
		require.Empty(t, def, path)
	}
	assertFluentdParamPassed(t, "../../terraform/system/azure/main.tf", "cluster", nodeOSWindowParam)

	data, err := os.ReadFile("../../assets/provider/azure/params.yaml")
	require.NoError(t, err)
	var file struct {
		Groups []struct {
			Params []struct{ Name, Default, Regex string }
		} `yaml:"Groups"`
	}
	require.NoError(t, yaml.Unmarshal(data, &file))
	for _, g := range file.Groups {
		for _, p := range g.Params {
			if p.Name == nodeOSWindowParam {
				require.Equal(t, "null", p.Default)
				require.Equal(t, nodeOSMaintenanceWindowRe.String(), p.Regex)
				return
			}
		}
	}
	t.Fatalf("params.yaml has no %s", nodeOSWindowParam)
}

func TestNodeOSMaintenanceWindowBlock(t *testing.T) {
	const path = "../../terraform/cluster/azure/main.tf"
	src := mustReadFile(t, path)

	for _, resource := range parseHCLBody(t, path).Blocks {
		if resource.Type != "resource" || strings.Join(resource.Labels, ".") != "azurerm_kubernetes_cluster.rack" {
			continue
		}
		for _, block := range resource.Body.Blocks {
			if block.Type != "dynamic" || block.Labels[0] != "maintenance_window_node_os" {
				continue
			}

			forEach := string(block.Body.Attributes["for_each"].Expr.Range().SliceBytes(src))
			m := regexp.MustCompile(`regex\("([^"]+)", var\.node_os_maintenance_window\)`).FindStringSubmatch(forEach)
			require.NotNil(t, m, forEach)
			require.Equal(t, []string{"Saturday 23:59 24h", "Saturday", "23:59", "24"}, regexp.MustCompile(m[1]).FindStringSubmatch("Saturday 23:59 24h"))

			got := map[string]string{}
			for name, attr := range block.Body.Blocks[0].Body.Attributes {
				got[name] = string(attr.Expr.Range().SliceBytes(src))
			}
			require.Equal(t, map[string]string{
				"frequency":   `"Weekly"`,
				"interval":    "1",
				"day_of_week": "maintenance_window_node_os.value[0]",
				"start_time":  "maintenance_window_node_os.value[1]",
				"utc_offset":  `"+00:00"`,
				"duration":    "tonumber(maintenance_window_node_os.value[2])",
			}, got)
			return
		}
	}
	t.Fatalf("%s: no maintenance_window_node_os block", path)
}
