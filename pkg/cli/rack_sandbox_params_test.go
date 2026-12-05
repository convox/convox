package cli

import (
	"testing"

	"github.com/convox/convox/pkg/rack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSandboxParams(t *testing.T) {
	for _, v := range []string{"", "kata", "kata,gvisor", "kata-qemu,runsc.v2"} {
		require.NoError(t, validateSandboxParams(map[string]string{"sandbox_runtime_classes": v}), v)
	}
	for _, v := range []string{"kata, gvisor", "Kata", "kata,", ",kata", "kata;rm"} {
		err := validateSandboxParams(map[string]string{"sandbox_runtime_classes": v})
		require.Error(t, err, v)
		assert.Contains(t, err.Error(), "sandbox_runtime_classes")
	}

	for _, v := range []string{"", "gp3", "efs-sc", "fast.io1"} {
		require.NoError(t, validateSandboxParams(map[string]string{"sandbox_storage_class": v}), v)
	}
	for _, v := range []string{"GP3", "gp3,efs-sc", "gp3 ", "-gp3"} {
		err := validateSandboxParams(map[string]string{"sandbox_storage_class": v})
		require.Error(t, err, v)
		assert.Contains(t, err.Error(), "sandbox_storage_class")
	}
}

func TestSandboxParamsClearable(t *testing.T) {
	preserve := rack.PreserveEmptyParams()
	for _, k := range []string{"sandbox_runtime_classes", "sandbox_storage_class"} {
		assert.True(t, clearableParams[k], k)
		assert.True(t, preserve[k], k)

		params := map[string]string{k: ""}
		require.NoError(t, validateAndMutateParams(params, "aws", map[string]string{k: "x"}, false), k)
		assert.Equal(t, "", params[k])
	}
}

func TestSandboxNetworkPolicyWarning(t *testing.T) {
	gv := `[{"id":1,"type":"m6i.xlarge","gvisor":true}]`
	plain := `[{"id":1,"type":"m6i.xlarge"}]`

	for name, tc := range map[string]struct {
		params, current map[string]string
		warn            bool
	}{
		"gvisor group, policy off":          {map[string]string{"additional_node_groups_config": gv}, map[string]string{}, true},
		"gvisor pool, policy off":           {map[string]string{"additional_karpenter_nodepools_config": `[{"name":"sbx","gvisor":true}]`}, map[string]string{}, true},
		"stored base64 group, policy off":   {map[string]string{"network_policy_enable": "false"}, map[string]string{"additional_node_groups_config": "W3siaWQiOjEsImd2aXNvciI6dHJ1ZX1d"}, true},
		"storage class, policy off":         {map[string]string{"sandbox_storage_class": "gp3"}, map[string]string{}, true},
		"runtime classes, policy off":       {map[string]string{"sandbox_runtime_classes": "kata"}, map[string]string{"network_policy_enable": "false"}, true},
		"policy turned off under sandboxes": {map[string]string{"network_policy_enable": "false"}, map[string]string{"sandbox_runtime_classes": "kata", "network_policy_enable": "true"}, true},
		"policy on":                         {map[string]string{"additional_node_groups_config": gv}, map[string]string{"network_policy_enable": "true"}, false},
		"policy set with the pool":          {map[string]string{"additional_node_groups_config": gv, "network_policy_enable": "true"}, map[string]string{}, false},
		"no sandbox configuration":          {map[string]string{"additional_node_groups_config": plain}, map[string]string{}, false},
		"unrelated change":                  {map[string]string{"node_type": "t3.large"}, map[string]string{"sandbox_runtime_classes": "kata"}, false},
		"sandbox param cleared":             {map[string]string{"sandbox_runtime_classes": ""}, map[string]string{"sandbox_runtime_classes": "kata"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			msg := sandboxNetworkPolicyWarning(tc.params, tc.current)
			if tc.warn {
				assert.Contains(t, msg, "network_policy_enable is off")
			} else {
				assert.Empty(t, msg)
			}
		})
	}
}

func TestConfigHasGvisor(t *testing.T) {
	assert.True(t, configHasGvisor(`[{"id":1,"gvisor":true}]`))
	assert.True(t, configHasGvisor("W3siaWQiOjEsImd2aXNvciI6dHJ1ZX1d"))
	assert.False(t, configHasGvisor(`[{"id":1,"gvisor":false},{"id":2}]`))
	assert.False(t, configHasGvisor(""))
	assert.False(t, configHasGvisor("not base64 json"))
}

func TestShellQuoteFor(t *testing.T) {
	assert.Equal(t, "/usr/local/bin/convox", shellQuoteFor("linux", "/usr/local/bin/convox"))
	assert.Equal(t, `'/home/a b/convox'`, shellQuoteFor("linux", "/home/a b/convox"))
	assert.Equal(t, `'it'\''s'`, shellQuoteFor("darwin", "it's"))
	assert.Equal(t, `"C:\Users\a b\convox.exe"`, shellQuoteFor("windows", `C:\Users\a b\convox.exe`))
}

func TestSandboxParamsRefusedByParamsSet(t *testing.T) {
	err := validateAndMutateParams(map[string]string{"sandbox_runtime_classes": "kata, gvisor"}, "aws", map[string]string{}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sandbox_runtime_classes")
}
