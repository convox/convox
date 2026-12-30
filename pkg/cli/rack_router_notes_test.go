package cli

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

func TestRouterStatusLinesNotes(t *testing.T) {
	gateways := []structs.SystemRouterGateway{{Name: "public", Serving: "envoy-gateway", RoutesReady: 4, RoutesTotal: 4}}

	require.Equal(t, "4/4 routes ready\nnote: n1",
		routerStatusLines(&structs.SystemRouter{Gateways: gateways, Notes: []string{"n1"}}))

	require.Equal(t, "4/4 routes ready, 1 blocked, 1 warning\nb1\nwarning: w1\nnote: n1",
		routerStatusLines(&structs.SystemRouter{Gateways: gateways, Blocked: []string{"b1"}, Warnings: []string{"w1"}, Notes: []string{"n1"}}))

	many := make([]string, routerStatusMax)
	for i := range many {
		many[i] = "b"
	}

	require.Equal(t, "4/4 routes ready, 20 blocked\n"+strings.Join(many, "\n")+"\n1 more, see convox api get /system",
		routerStatusLines(&structs.SystemRouter{Gateways: gateways, Blocked: many, Notes: []string{"n1"}}))
}
