package cli_test

import (
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/require"
)

func TestRackUpdateRouterDowngrade(t *testing.T) {
	prev := cli.IsTerminalFn
	cli.IsTerminalFn = func(_ *stdcli.Context) bool { return false }
	t.Cleanup(func() { cli.IsTerminalFn = prev })

	envoyParams := map[string]string{"router_type": "envoy-gateway"}
	nginxParams := map[string]string{"router_type": "nginx"}
	publicEnvoy := []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}}
	envoyRouter := &structs.SystemRouter{Type: "envoy-gateway", Gateways: publicEnvoy}

	system := func(params map[string]string, router *structs.SystemRouter) *structs.System {
		return &structs.System{
			Name:       "name",
			Provider:   "aws",
			Status:     "running",
			Version:    "3.26.3",
			Parameters: params,
			Router:     router,
		}
	}

	refused := []struct {
		cmd    string
		params map[string]string
		router *structs.SystemRouter
		stderr []string
	}{
		{"rack update 3.26.2", envoyParams, nil, []string{
			"ERROR: cannot downgrade to 3.26.2 while router_type=envoy-gateway is set.",
			"  Set router_type=nginx first: convox rack params set router_type=nginx",
		}},
		{"rack update 3.26.2 --force", envoyParams, nil, []string{
			"ERROR: cannot downgrade to 3.26.2 while router_type=envoy-gateway is set.",
			"  Set router_type=nginx first: convox rack params set router_type=nginx",
		}},
		{"rack update 3.26.2rc1", envoyParams, nil, []string{
			"ERROR: cannot downgrade to 3.26.2rc1 while router_type=envoy-gateway is set.",
			"  Set router_type=nginx first: convox rack params set router_type=nginx",
		}},
		{"rack update 3.26.2", nginxParams, &structs.SystemRouter{Type: "nginx", Gateways: publicEnvoy}, []string{
			"ERROR: cannot downgrade to 3.26.2 while Envoy Gateway is installed or serving.",
			"  Set router_type=nginx and wait until convox rack no longer shows Router Type, about 15 minutes after traffic returns to nginx, or pass --force once convox rack shows Router Type nginx (removing envoy-gateway)",
		}},
	}

	for _, tt := range refused {
		t.Run(tt.cmd, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(system(tt.params, tt.router), nil)

				res, err := testExecute(e, tt.cmd, nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				res.RequireStderr(t, tt.stderr)
			})
		})
	}

	accepted := []struct {
		cmd     string
		version string
		params  map[string]string
		router  *structs.SystemRouter
	}{
		{"rack update 3.26.4", "3.26.4", envoyParams, envoyRouter},
		{"rack update 3.26.2", "3.26.2", nginxParams, nil},
		{"rack update 3.26.2", "3.26.2", nginxParams, &structs.SystemRouter{Message: "router status unavailable: timeout"}},
	}

	for _, tt := range accepted {
		t.Run(tt.cmd, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(system(tt.params, tt.router), nil)
				i.On("SystemUpdate", structs.SystemUpdateOptions{
					Version: options.String(tt.version),
					Force:   options.Bool(false),
				}).Return(nil)

				res, err := testExecute(e, tt.cmd, nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
			})
		})
	}
}

func TestRackUpdateRouterDowngradeCurrentVersion(t *testing.T) {
	prev := cli.IsTerminalFn
	cli.IsTerminalFn = func(_ *stdcli.Context) bool { return false }
	t.Cleanup(func() { cli.IsTerminalFn = prev })

	returning := &structs.SystemRouter{Type: "nginx", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}}}
	serving := []string{
		"ERROR: cannot downgrade to 3.26.2 while Envoy Gateway is installed or serving.",
		"  Set router_type=nginx and wait until convox rack no longer shows Router Type, about 15 minutes after traffic returns to nginx, or pass --force once convox rack shows Router Type nginx (removing envoy-gateway)",
	}

	for _, tt := range []struct {
		name    string
		current string
		target  string
		params  map[string]string
		stderr  []string
		calls   int
	}{
		{name: "rack below the floor", current: "3.26.2", target: "3.26.1", params: map[string]string{"router_type": "envoy-gateway"}, calls: 2},
		{name: "rack at the floor", current: "3.26.3", target: "3.26.2", params: map[string]string{"router_type": "nginx"}, stderr: serving, calls: 3},
		{name: "dev rack", current: "dev", target: "3.26.2", params: map[string]string{"router_type": "nginx"}, stderr: serving, calls: 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(&structs.System{
					Name:       "name",
					Provider:   "aws",
					Status:     "running",
					Version:    tt.current,
					Parameters: tt.params,
					Router:     returning,
				}, nil)

				if tt.stderr == nil {
					i.On("SystemUpdate", structs.SystemUpdateOptions{
						Version: options.String(tt.target),
						Force:   options.Bool(false),
					}).Return(nil)
				}

				res, err := testExecute(e, "rack update "+tt.target, nil)
				require.NoError(t, err)

				if tt.stderr == nil {
					require.Equal(t, 0, res.Code)
				} else {
					require.Equal(t, 1, res.Code)
					res.RequireStderr(t, tt.stderr)
				}
				i.AssertNumberOfCalls(t, "SystemGet", tt.calls)
			})
		})
	}
}
