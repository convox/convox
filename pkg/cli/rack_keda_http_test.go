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

func kedaHttpSystem(params map[string]string) *structs.System {
	s := fxSystem()
	s.Provider = "aws"
	s.Parameters = params
	return s
}

func TestRackParamsSetKedaHttp(t *testing.T) {
	prev := cli.IsTerminalFn
	cli.IsTerminalFn = func(_ *stdcli.Context) bool { return false }
	t.Cleanup(func() { cli.IsTerminalFn = prev })

	on := map[string]string{"keda_enable": "true", "keda_http_enable": "true"}
	off := map[string]string{"keda_enable": "false", "keda_http_enable": "false"}

	inUse := func(i *mocksdk.Interface) {
		web := structs.Service{Name: "web", Autoscale: &structs.ServiceAutoscaleState{Enabled: true, HttpConcurrency: 10}}
		api := structs.Service{Name: "api", Autoscale: &structs.ServiceAutoscaleState{Enabled: true, HttpRequestRate: 5}}
		job := structs.Service{Name: "job", Autoscale: &structs.ServiceAutoscaleState{Enabled: true}}
		i.On("AppList").Return(structs.Apps{{Name: "app1"}, {Name: "app2"}}, nil)
		i.On("ServiceList", "app1").Return(structs.Services{web, {Name: "plain"}}, nil)
		i.On("ServiceList", "app2").Return(structs.Services{job, api}, nil)
	}

	tests := []struct {
		name    string
		args    string
		current map[string]string
		setup   func(i *mocksdk.Interface)
		update  map[string]string
		err     string
	}{
		{"without keda", "keda_http_enable=true", off, nil, nil, "keda_http_enable=true requires keda_enable=true"},
		{"without keda, numeric", "keda_http_enable=1", map[string]string{}, nil, nil, "keda_http_enable=true requires keda_enable=true"},
		{"both on", "keda_enable=true keda_http_enable=true", off, nil, on, ""},
		{"keda already on", "keda_http_enable=true", map[string]string{"keda_enable": "true"}, nil, map[string]string{"keda_http_enable": "true"}, ""},
		{"keda off alone", "keda_enable=false", on, nil, nil, "Set both: convox rack params set keda_enable=false keda_http_enable=false"},
		{"unrelated parameter", "idle_timeout=600", map[string]string{"keda_enable": "false", "keda_http_enable": "true"}, nil, map[string]string{"idle_timeout": "600"}, ""},
		{"off while in use", "keda_http_enable=false", on, inUse, nil, "services still use scale.autoscale.http: app1/web, app2/api"},
		{"both off while in use", "keda_enable=false keda_http_enable=false", on, inUse, nil, "services still use scale.autoscale.http: app1/web, app2/api"},
		{"off while in use, forced", "keda_http_enable=false --force", on, nil, map[string]string{"keda_http_enable": "false"}, ""},
		{"off when already off", "keda_http_enable=false", off, nil, map[string]string{"keda_http_enable": "false"}, ""},
		{"off and unused", "keda_http_enable=false", on, func(i *mocksdk.Interface) {
			i.On("AppList").Return(structs.Apps{{Name: "app1"}}, nil)
			i.On("ServiceList", "app1").Return(structs.Services{{Name: "web"}}, nil)
		}, map[string]string{"keda_http_enable": "false"}, ""},
		{"off while in use, stored as 1", "keda_http_enable=false", map[string]string{"keda_enable": "1", "keda_http_enable": "1"}, inUse, nil, "services still use scale.autoscale.http: app1/web, app2/api"},
		{"keda stored as 1", "keda_http_enable=true", map[string]string{"keda_enable": "1"}, nil, map[string]string{"keda_http_enable": "true"}, ""},
		{"contour while in use", "router_type=contour", on, inUse, nil, "services still use scale.autoscale.http: app1/web, app2/api\n  The trigger does not work with router_type=contour"},
		{"contour while in use, uppercase", "router_type=Contour", on, inUse, nil, "The trigger does not work with router_type=contour"},
		{"contour while in use, add-on stored as 1", "router_type=contour", map[string]string{"keda_enable": "1", "keda_http_enable": "1"}, inUse, nil, "The trigger does not work with router_type=contour"},
		{"contour while in use, stored as Contour", "router_type=contour", map[string]string{"router_type": "Contour", "keda_enable": "true", "keda_http_enable": "true"}, inUse, nil, "The trigger does not work with router_type=contour"},
		{"contour while in use, forced", "router_type=contour --force", on, nil, map[string]string{"router_type": "contour"}, ""},
		{"contour and add-on off while in use", "router_type=contour keda_http_enable=false", on, inUse, nil, "Without the add-on their hostnames stop answering"},
		{"contour, add-on off", "router_type=contour", off, nil, map[string]string{"router_type": "contour"}, ""},
		{"contour already", "router_type=contour", map[string]string{"router_type": "contour", "keda_enable": "true", "keda_http_enable": "true"}, nil, map[string]string{"router_type": "contour"}, ""},
		{"unrelated parameter, add-on on", "idle_timeout=600", on, nil, map[string]string{"idle_timeout": "600"}, ""},
		{"apps unreadable", "keda_http_enable=false", on, func(i *mocksdk.Interface) {
			i.On("AppList").Return(nil, fmt.Errorf("err1"))
		}, nil, "err1. Use --force to skip the check"},
		{"services unreadable", "keda_http_enable=false", on, func(i *mocksdk.Interface) {
			i.On("AppList").Return(structs.Apps{{Name: "app1"}}, nil)
			i.On("ServiceList", "app1").Return(nil, fmt.Errorf("err1"))
		}, nil, "services of app1 use scale.autoscale.http: err1. Use --force to skip the check"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(kedaHttpSystem(tt.current), nil)
				if tt.setup != nil {
					tt.setup(i)
				}
				if tt.update != nil {
					i.On("SystemUpdate", structs.SystemUpdateOptions{Parameters: tt.update}).Return(nil)
				}

				res, err := testExecute(e, "rack params set "+tt.args, nil)
				require.NoError(t, err)

				if tt.err != "" {
					require.Equal(t, 1, res.Code)
					require.Contains(t, res.Stderr, tt.err)
					return
				}
				require.Equal(t, 0, res.Code, res.Stderr)
			})
		})
	}
}

func TestRackParamsSetKedaHttpInvalid(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(kedaHttpSystem(map[string]string{"keda_enable": "true"}), nil)
		res, err := testExecute(e, "rack params set keda_http_enable=garbage", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.Contains(t, res.Stderr, "param 'keda_http_enable' must be 'true' or 'false'")
	})
}

func TestScaleShowsHttpTriggers(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		svc := *fxService()
		svc.Autoscale = &structs.ServiceAutoscaleState{Enabled: true, HttpConcurrency: 10, HttpRequestRate: 50}
		i.On("ServiceList", "app1").Return(structs.Services{svc}, nil)
		i.On("AppBudgetGet", "app1").Return(nil, nil, nil).Maybe()
		i.On("ProcessList", "app1", structs.ProcessListOptions{}).Return(structs.Processes{}, nil)

		res, err := testExecute(e, "scale -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		require.Contains(t, res.Stdout, "http-concurrency>10")
		require.Contains(t, res.Stdout, "http-rate>50")
	})
}
