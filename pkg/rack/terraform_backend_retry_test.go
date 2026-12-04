package rack

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/convox/stdcli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type retryEnvRecorder struct {
	retryMax string
}

func (r *retryEnvRecorder) Execute(string, ...string) ([]byte, error) {
	r.retryMax = os.Getenv("TF_HTTP_RETRY_MAX")

	return []byte("{}"), nil
}

func (*retryEnvRecorder) Run(io.Writer, string, ...string) error { return nil }

func (*retryEnvRecorder) Terminal(string, ...string) error { return nil }

func clearTerraformRetryEnv(t *testing.T) {
	t.Helper()

	for _, k := range []string{
		"TF_HTTP_RETRY_MAX",
		"TF_HTTP_RETRY_WAIT_MIN",
		"TF_HTTP_RETRY_WAIT_MAX",
		"TF_REGISTRY_DISCOVERY_RETRY",
		"TF_REGISTRY_CLIENT_TIMEOUT",
	} {
		t.Setenv(k, "")
	}
}

func TestTerraformBackendRetryEnv(t *testing.T) {
	clearTerraformRetryEnv(t)

	terraformBackendRetryEnv()

	assert.Equal(t, "10", os.Getenv("TF_HTTP_RETRY_MAX"))
	assert.Equal(t, "2", os.Getenv("TF_HTTP_RETRY_WAIT_MIN"))
	assert.Equal(t, "15", os.Getenv("TF_HTTP_RETRY_WAIT_MAX"))
	assert.Equal(t, "5", os.Getenv("TF_REGISTRY_DISCOVERY_RETRY"))
	assert.Equal(t, "30", os.Getenv("TF_REGISTRY_CLIENT_TIMEOUT"))

	t.Setenv("TF_HTTP_RETRY_MAX", "3")
	t.Setenv("TF_HTTP_RETRY_WAIT_MIN", "")
	t.Setenv("TF_REGISTRY_DISCOVERY_RETRY", "2")
	t.Setenv("TF_REGISTRY_CLIENT_TIMEOUT", "")

	terraformBackendRetryEnv()

	assert.Equal(t, "3", os.Getenv("TF_HTTP_RETRY_MAX"))
	assert.Equal(t, "2", os.Getenv("TF_HTTP_RETRY_WAIT_MIN"))
	assert.Equal(t, "15", os.Getenv("TF_HTTP_RETRY_WAIT_MAX"))
	assert.Equal(t, "2", os.Getenv("TF_REGISTRY_DISCOVERY_RETRY"))
	assert.Equal(t, "30", os.Getenv("TF_REGISTRY_CLIENT_TIMEOUT"))
}

func TestTerraformInitSetsRegistryRetryEnv(t *testing.T) {
	clearTerraformRetryEnv(t)

	var retry, timeout string

	stubTerraform(t, func(_, _ io.Writer, _ ...string) error {
		retry = os.Getenv("TF_REGISTRY_DISCOVERY_RETRY")
		timeout = os.Getenv("TF_REGISTRY_CLIENT_TIMEOUT")
		return nil
	})

	require.NoError(t, terraform(t.TempDir(), "init"))
	assert.Equal(t, "5", retry)
	assert.Equal(t, "30", timeout)
}

func TestLoadTerraformSetsBackendRetryEnv(t *testing.T) {
	clearTerraformRetryEnv(t)

	root := t.TempDir()
	dir := filepath.Join(root, "racks", "myrack")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), nil, 0600))

	rec := &retryEnvRecorder{}

	e := stdcli.New("convox", "test")
	e.Settings = root
	e.Executor = rec
	e.Command("load", "load a terraform rack", func(c *stdcli.Context) error {
		_, err := LoadTerraform(c, "myrack")
		return err
	}, stdcli.CommandOptions{})

	require.Equal(t, 0, e.Execute([]string{"load"}))
	assert.Equal(t, "10", rec.retryMax)
}
