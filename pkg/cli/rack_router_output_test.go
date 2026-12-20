package cli_test

import (
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

func TestRackRouterBuilding(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		s := fxSystem()
		s.Router = &structs.SystemRouter{
			Type:      "envoy-gateway",
			Migration: "auto",
			Gateways:  []structs.SystemRouterGateway{{Name: "public", Serving: "nginx", RoutesReady: 41, RoutesTotal: 43, Blocked: 2}},
			Blocked: []string{
				"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
				"rack: nginx_additional_config is not applied by envoy-gateway",
			},
		}
		i.On("SystemGet").Return(s, nil)

		res, err := testExecute(e, "rack", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Name           name",
			"Provider       provider",
			"Region         region",
			"Router         domain",
			"Router Type    nginx (envoy-gateway building)",
			"Router Status  41/43 routes ready, 2 blocked",
			"               myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
			"               rack: nginx_additional_config is not applied by envoy-gateway",
			"Status         running",
			"Version        21000101000000",
		})
	})
}

func TestRackRouterNoStatus(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		s := fxSystem()
		s.Router = &structs.SystemRouter{
			Type:      "envoy-gateway",
			Migration: "complete",
			Gateways:  []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway"}},
		}
		i.On("SystemGet").Return(s, nil)

		res, err := testExecute(e, "rack", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStdout(t, []string{
			"Name         name",
			"Provider     provider",
			"Region       region",
			"Router       domain",
			"Router Type  envoy-gateway",
			"Status       running",
			"Version      21000101000000",
		})
	})
}
