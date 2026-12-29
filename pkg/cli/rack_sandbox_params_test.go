package cli

import (
	"testing"

	"github.com/convox/convox/pkg/rack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
