package cli_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/require"
)

func TestRackParamsSetRouter(t *testing.T) {
	prev := cli.IsTerminalFn
	cli.IsTerminalFn = func(_ *stdcli.Context) bool { return false }
	t.Cleanup(func() { cli.IsTerminalFn = prev })

	system := func(version string, params map[string]string, router *structs.SystemRouter) *structs.System {
		return &structs.System{
			Name:       "name",
			Provider:   "aws",
			Status:     "running",
			Version:    version,
			Parameters: params,
			Router:     router,
		}
	}

	nginxParams := map[string]string{"router_type": "nginx"}
	envoyParams := map[string]string{"router_type": "envoy-gateway"}
	serving := &structs.SystemRouter{Type: "envoy-gateway", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}, {Name: "internal", Serving: "envoy-gateway"}}}
	building := &structs.SystemRouter{Type: "envoy-gateway", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}, {Name: "internal", Serving: "nginx"}}}

	updated := func(i *mocksdk.Interface, params map[string]string) {
		i.On("SystemUpdate", structs.SystemUpdateOptions{Parameters: params}).Return(nil)
	}

	t.Run("unrelated parameter", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", nginxParams, nil), nil)
			updated(i, map[string]string{"telemetry": "false"})

			res, err := testExecute(e, "rack params set telemetry=false", nil)
			require.NoError(t, err)
			require.Equal(t, 0, res.Code)
			res.RequireStderr(t, []string{""})
			i.AssertNumberOfCalls(t, "SystemGet", 1)
		})
	})

	t.Run("envoy-gateway on 3.26.3", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", nginxParams, nil), nil).Once()
			i.On("SystemGet").Return(system("3.26.3rc1", nginxParams, nil), nil).Once()
			updated(i, map[string]string{"router_type": "envoy-gateway"})

			res, err := testExecute(e, "rack params set router_type=envoy-gateway", nil)
			require.NoError(t, err)
			require.Equal(t, 0, res.Code)
			res.RequireStdout(t, []string{"Updating parameters... OK"})
			res.RequireStderr(t, []string{"NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress"})
			i.AssertNumberOfCalls(t, "SystemGet", 2)
		})
	})

	moves := "NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress"
	holds := "NOTICE: Envoy Gateway installs beside nginx. Traffic stays on nginx while router_migration=hold. Run convox rack to follow progress"

	for _, tt := range []struct {
		name   string
		stored map[string]string
		cmd    string
		sent   map[string]string
		notice string
	}{
		{"opt-in with nothing stored", map[string]string{}, "rack params set router_type=envoy-gateway", map[string]string{"router_type": "envoy-gateway"}, moves},
		{"opt-in with hold in the call", nginxParams, "rack params set router_type=envoy-gateway router_migration=HOLD", map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"}, holds},
		{"opt-in with hold stored", map[string]string{"router_type": "nginx", "router_migration": " Hold "}, "rack params set router_type=envoy-gateway", map[string]string{"router_type": "envoy-gateway", "router_migration": "auto"}, moves},
		{"opt-in with hold stored and auto in the call", map[string]string{"router_type": "nginx", "router_migration": "hold"}, "rack params set router_type=envoy-gateway router_migration=auto", map[string]string{"router_type": "envoy-gateway", "router_migration": "auto"}, moves},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(system("3.26.3", tt.stored, nil), nil)
				updated(i, tt.sent)

				res, err := testExecute(e, tt.cmd, nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{tt.notice})
			})
		})
	}

	t.Run("envoy-gateway already set", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", envoyParams, nil), nil)
			updated(i, map[string]string{"router_type": "envoy-gateway"})

			res, err := testExecute(e, "rack params set router_type=envoy-gateway", nil)
			require.NoError(t, err)
			require.Equal(t, 0, res.Code)
			res.RequireStderr(t, []string{""})
			i.AssertNumberOfCalls(t, "SystemGet", 2)
		})
	})

	for _, cmd := range []string{"rack params set router_type=envoy-gateway", "rack params set router_type=envoy-gateway --force"} {
		t.Run(cmd+" on 3.26.2", func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(system("3.26.2", nginxParams, nil), nil)

				res, err := testExecute(e, cmd, nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				res.RequireStderr(t, []string{"ERROR: router_type=envoy-gateway requires rack version 3.26.3 or later; this rack runs 3.26.2"})
			})
		})
	}

	t.Run("router_migration on 3.26.2", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.2", nginxParams, nil), nil)

			res, err := testExecute(e, "rack params set router_migration=hold", nil)
			require.NoError(t, err)
			require.Equal(t, 1, res.Code)
			res.RequireStderr(t, []string{"ERROR: router_migration requires rack version 3.26.3 or later; this rack runs 3.26.2"})
		})
	})

	for _, router := range []*structs.SystemRouter{nil, building} {
		for _, cmd := range []string{"rack params set router_migration=complete", "rack params set router_migration=complete --force"} {
			t.Run(fmt.Sprintf("%s refused with router %v", cmd, router != nil), func(t *testing.T) {
				testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
					i.On("SystemGet").Return(system("3.26.3", envoyParams, router), nil)

					res, err := testExecute(e, cmd, nil)
					require.NoError(t, err)
					require.Equal(t, 1, res.Code)
					res.RequireStderr(t, []string{
						"ERROR: router_migration=complete requires Envoy Gateway to serve every router Service.",
						"  Run convox rack and wait for Router Type envoy-gateway (nginx standby)",
					})
				})
			})
		}
	}

	t.Run("complete while serving", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", envoyParams, serving), nil)
			updated(i, map[string]string{"router_migration": "complete"})

			res, err := testExecute(e, "rack params set router_migration=complete", nil)
			require.NoError(t, err)
			require.Equal(t, 0, res.Code)
			res.RequireStderr(t, []string{""})
		})
	})

	t.Run("rack unreachable for envoy-gateway", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", nginxParams, nil), nil).Once()
			i.On("SystemGet").Return(nil, fmt.Errorf("err1"))

			res, err := testExecute(e, "rack params set router_type=envoy-gateway", nil)
			require.NoError(t, err)
			require.Equal(t, 1, res.Code)
			res.RequireStderr(t, []string{"ERROR: could not read the rack to check router_type=envoy-gateway: err1"})
		})
	})

	t.Run("rack unreachable for nginx", func(t *testing.T) {
		testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
			i.On("SystemGet").Return(system("3.26.3", envoyParams, nil), nil).Once()
			i.On("SystemGet").Return(nil, fmt.Errorf("err1")).Maybe()
			updated(i, map[string]string{"router_type": "nginx"})

			res, err := testExecute(e, "rack params set router_type=nginx", nil)
			require.NoError(t, err)
			require.Equal(t, 0, res.Code)
			res.RequireStderr(t, []string{""})
			i.AssertNumberOfCalls(t, "SystemGet", 1)
		})
	})
}
