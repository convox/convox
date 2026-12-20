package cli_test

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/require"
)

func rackUpdateOSStderr(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	require.NoError(t, err)

	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	fn()

	require.NoError(t, w.Close())
	out, err := io.ReadAll(r)
	require.NoError(t, err)

	return string(out)
}

func TestRackUpdateRouterDowngradeForce(t *testing.T) {
	prev := cli.IsTerminalFn
	cli.IsTerminalFn = func(_ *stdcli.Context) bool { return false }
	t.Cleanup(func() { cli.IsTerminalFn = prev })

	const warning = "WARNING: Envoy Gateway stays installed and nothing below 3.26.3 manages or removes it. Update to 3.26.3 or later to remove it\n"

	nginxParams := map[string]string{"router_type": "nginx"}
	envoyParams := map[string]string{"router_type": "envoy-gateway"}
	removing := &structs.SystemRouter{Type: "nginx", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "nginx"}, {Name: "internal", Serving: "nginx"}}}
	returning := &structs.SystemRouter{Type: "nginx", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}}}

	serving := []string{
		"ERROR: cannot downgrade to 3.26.2 while Envoy Gateway is installed or serving.",
		"  Set router_type=nginx and wait until convox rack no longer shows Router Type, about 15 minutes after traffic returns to nginx, or pass --force once convox rack shows Router Type nginx (removing envoy-gateway)",
	}
	wanted := []string{
		"ERROR: cannot downgrade to 3.26.2 while router_type=envoy-gateway is set.",
		"  Set router_type=nginx first: convox rack params set router_type=nginx",
	}

	for _, tt := range []struct {
		name    string
		cmd     string
		params  map[string]string
		router  *structs.SystemRouter
		force   bool
		refused []string
		warning bool
	}{
		{name: "every router on nginx", cmd: "rack update 3.26.2", params: nginxParams, router: removing, refused: serving},
		{name: "every router on nginx forced", cmd: "rack update 3.26.2 --force", params: nginxParams, router: removing, force: true, warning: true},
		{name: "serving envoy-gateway forced", cmd: "rack update 3.26.2 --force", params: nginxParams, router: returning, refused: serving},
		{name: "router_type envoy-gateway forced", cmd: "rack update 3.26.2 --force", params: envoyParams, router: removing, refused: wanted},
		{name: "envoy gateway removed forced", cmd: "rack update 3.26.2 --force", params: nginxParams, force: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(&structs.System{
					Name:       "name",
					Provider:   "aws",
					Status:     "running",
					Version:    "3.26.3",
					Parameters: tt.params,
					Router:     tt.router,
				}, nil)

				if tt.refused == nil {
					i.On("SystemUpdate", structs.SystemUpdateOptions{
						Version: options.String("3.26.2"),
						Force:   options.Bool(tt.force),
					}).Return(nil)
				}

				var res *result
				stderr := rackUpdateOSStderr(t, func() {
					var err error
					res, err = testExecute(e, tt.cmd, nil)
					require.NoError(t, err)
				})

				if tt.refused != nil {
					require.Equal(t, 1, res.Code)
					res.RequireStderr(t, tt.refused)
					i.AssertNumberOfCalls(t, "SystemUpdate", 0)
				} else {
					require.Equal(t, 0, res.Code, res.Stderr)
					i.AssertNumberOfCalls(t, "SystemUpdate", 1)
				}

				if tt.warning {
					require.Equal(t, warning, stderr)
				} else {
					require.NotContains(t, stderr, "Envoy Gateway stays installed")
				}
			})
		})
	}
}
