package cli_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	mockstdcli "github.com/convox/convox/pkg/mock/stdcli"
	"github.com/stretchr/testify/require"
)

func TestRackInstallDigitalOceanStoredEnvoyGateway(t *testing.T) {
	for _, name := range []string{"DIGITALOCEAN_ACCESS_ID", "DIGITALOCEAN_SECRET_KEY", "DIGITALOCEAN_TOKEN"} {
		t.Setenv(name, "value")
	}

	testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
		me := &mockstdcli.Executor{}
		me.On("Execute", "terraform", "version").Return([]byte{}, nil)
		calls := recordTerraform(t)
		e.Executor = me

		res, err := testExecute(e, "rack install do dev1 -v 3.26.3 region=nyc3 router_type=envoy-gateway", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})

		tf, err := os.ReadFile(filepath.Join(e.Settings, "racks", "dev1", "main.tf"))
		require.NoError(t, err)
		require.Contains(t, string(tf), `router_type = "envoy-gateway"`)
		require.Equal(t, [][]string{
			{"init", "-force-copy", "-no-color", "-upgrade"},
			{"apply", "-auto-approve", "-no-color"},
		}, *calls)
	})
}
