package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/assert"
)

func routerWith(typ, migration string, pairs ...string) *structs.SystemRouter {
	r := &structs.SystemRouter{Type: typ, Migration: migration}
	for i := 0; i+1 < len(pairs); i += 2 {
		r.Gateways = append(r.Gateways, structs.SystemRouterGateway{Name: pairs[i], Serving: pairs[i+1]})
	}
	return r
}

func TestRouterTypeLine(t *testing.T) {
	for _, tt := range []struct {
		router *structs.SystemRouter
		want   string
	}{
		{routerWith("envoy-gateway", "hold", "public", "nginx"), "nginx (envoy-gateway on hold)"},
		{routerWith("envoy-gateway", "later", "public", "nginx", "internal", "nginx"), "nginx (envoy-gateway on hold)"},
		{routerWith("envoy-gateway", "auto", "public", "nginx"), "nginx (envoy-gateway building)"},
		{routerWith("envoy-gateway", "force", "public", "nginx", "internal", "nginx"), "nginx (envoy-gateway building)"},
		{routerWith("envoy-gateway", "auto", "public", "envoy-gateway", "internal", "envoy-gateway"), "envoy-gateway (nginx standby)"},
		{routerWith("envoy-gateway", "hold", "public", "envoy-gateway"), "envoy-gateway (nginx standby)"},
		{routerWith("envoy-gateway", "complete", "public", "envoy-gateway"), "envoy-gateway"},
		{routerWith("nginx", "auto", "public", "envoy-gateway"), "envoy-gateway (switching to nginx)"},
		{routerWith("nginx", "", "public", "nginx", "internal", "nginx"), "nginx (removing envoy-gateway)"},
		{routerWith("", "", "public", "nginx"), "nginx (removing envoy-gateway)"},
		{routerWith("contour", "", "public", "contour"), "contour"},
		{routerWith("nginx", "", "public", "contour"), "contour (switching to nginx)"},
		{routerWith("contour", "", "public", "nginx", "internal", "nginx"), "nginx (switching to contour)"},
		{routerWith("envoy-gateway", "auto", "public", "envoy-gateway", "internal", "nginx"), "mixed (public envoy-gateway, internal nginx)"},
		{routerWith("envoy-gateway", "auto", "public", "mixed"), "mixed (public mixed)"},
		{routerWith("envoy-gateway", "auto"), "envoy-gateway"},
		{routerWith("", ""), "nginx"},
		{&structs.SystemRouter{Message: "router status unavailable: timeout"}, "unknown"},
		{&structs.SystemRouter{Type: "envoy-gateway", Message: "envoy-gateway install: crd gateways.gateway.networking.k8s.io exists and was not installed by this rack"}, "envoy-gateway"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, routerTypeLine(tt.router))
		})
	}
}

func TestRouterStatusLines(t *testing.T) {
	gateway := func(name string, ready, total int) structs.SystemRouterGateway {
		return structs.SystemRouterGateway{Name: name, Serving: "nginx", RoutesReady: ready, RoutesTotal: total}
	}

	var many []string
	for n := 1; n <= 25; n++ {
		many = append(many, fmt.Sprintf("b%02d", n))
	}

	manyWant := []string{"10/40 routes ready, 25 blocked, 3 warnings"}
	manyWant = append(manyWant, many[:20]...)
	manyWant = append(manyWant, "8 more, see convox api get /system")

	for _, tt := range []struct {
		name   string
		router *structs.SystemRouter
		want   string
	}{
		{
			name: "blocked",
			router: &structs.SystemRouter{
				Type:      "envoy-gateway",
				Migration: "auto",
				Gateways:  []structs.SystemRouterGateway{gateway("public", 41, 43)},
				Blocked: []string{
					"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
					"rack: nginx_additional_config is not applied by envoy-gateway",
				},
			},
			want: "41/43 routes ready, 2 blocked\nmyapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported\nrack: nginx_additional_config is not applied by envoy-gateway",
		},
		{
			name: "warning",
			router: &structs.SystemRouter{
				Type:     "envoy-gateway",
				Gateways: []structs.SystemRouterGateway{gateway("public", 30, 30), gateway("internal", 5, 6)},
				Warnings: []string{"myapp/api: certificate cert-api-domains for api.example.com does not exist yet: served with the default certificate"},
			},
			want: "35/36 routes ready, 1 warning\nwarning: myapp/api: certificate cert-api-domains for api.example.com does not exist yet: served with the default certificate",
		},
		{
			name:   "message",
			router: &structs.SystemRouter{Type: "envoy-gateway", Message: "envoy-gateway install: crd gateways.gateway.networking.k8s.io exists and was not installed by this rack"},
			want:   "envoy-gateway install: crd gateways.gateway.networking.k8s.io exists and was not installed by this rack",
		},
		{
			name: "capped",
			router: &structs.SystemRouter{
				Type:     "envoy-gateway",
				Gateways: []structs.SystemRouterGateway{gateway("public", 10, 40)},
				Blocked:  many,
				Warnings: []string{"w1", "w2", "w3"},
			},
			want: strings.Join(manyWant, "\n"),
		},
		{
			name:   "nothing",
			router: &structs.SystemRouter{Type: "nginx", Gateways: []structs.SystemRouterGateway{{Name: "public", Serving: "nginx"}}},
			want:   "",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, routerStatusLines(tt.router))
		})
	}
}
