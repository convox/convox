package rack

import (
	"fmt"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouterDowngradeErrorForce(t *testing.T) {
	removing := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "nginx", "internal", "nginx")}
	returning := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "envoy-gateway")}
	mixed := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "nginx", "internal", "envoy-gateway")}
	noGateways := &structs.SystemRouter{Type: "nginx"}
	building := &structs.SystemRouter{Type: "envoy-gateway", Migration: "hold", Gateways: routerGateways("public", "nginx")}
	unreadable := &structs.SystemRouter{Message: "router status unavailable: timeout"}
	contour := &structs.SystemRouter{Type: "contour"}

	for _, tt := range []struct {
		name       string
		target     string
		routerType string
		router     *structs.SystemRouter
		force      bool
		want       string
	}{
		{"router_type envoy-gateway", "3.26.2", "envoy-gateway", removing, false, routerTypeDowngrade},
		{"router_type envoy-gateway forced", "3.26.2", "envoy-gateway", removing, true, routerTypeDowngrade},
		{"router_type envoy-gateway without router forced", "3.26.2", "envoy-gateway", nil, true, routerTypeDowngrade},
		{"serving envoy-gateway", "3.26.2", "nginx", returning, false, routerServingDowngrade},
		{"serving envoy-gateway forced", "3.26.2", "nginx", returning, true, routerServingDowngrade},
		{"mixed forced", "3.26.2", "nginx", mixed, true, routerServingDowngrade},
		{"every router on nginx", "3.26.2", "nginx", removing, false, routerServingDowngrade},
		{"every router on nginx forced", "3.26.2", "nginx", removing, true, ""},
		{"every router on nginx forced to an rc", "3.26.2rc1", "nginx", removing, true, ""},
		{"every router on nginx forced with router_type unread", "3.26.2", "", removing, true, ""},
		{"no router services", "3.26.2", "nginx", noGateways, false, routerServingDowngrade},
		{"no router services forced", "3.26.2", "nginx", noGateways, true, routerServingDowngrade},
		{"rack wants envoy-gateway forced with router_type unread", "3.26.2", "", building, true, routerServingDowngrade},
		{"envoy gateway removed", "3.26.2", "nginx", nil, false, ""},
		{"envoy gateway removed forced", "3.26.2", "nginx", nil, true, ""},
		{"router unreadable", "3.26.2", "nginx", unreadable, false, ""},
		{"router unreadable forced", "3.26.2", "nginx", unreadable, true, ""},
		{"contour", "3.26.2", "contour", contour, false, ""},
		{"contour forced", "3.26.2", "contour", contour, true, ""},
		{"target at the floor", "3.26.3", "nginx", returning, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := RouterDowngradeError(tt.target, tt.routerType, tt.router, tt.force)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, fmt.Sprintf(tt.want, tt.target))
		})
	}
}

func TestUpdateVersionRouterDowngradeForce(t *testing.T) {
	removing := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "nginx")}
	returning := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "envoy-gateway")}

	for _, tt := range []struct {
		name       string
		routerType string
		router     *structs.SystemRouter
		force      bool
		err        string
	}{
		{name: "every router on nginx", routerType: "nginx", router: removing, err: routerServingDowngrade},
		{name: "every router on nginx forced", routerType: "nginx", router: removing, force: true},
		{name: "serving envoy-gateway forced", routerType: "nginx", router: returning, force: true, err: routerServingDowngrade},
		{name: "router_type envoy-gateway forced", routerType: "envoy-gateway", router: removing, force: true, err: routerTypeDowngrade},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			f := &reconcileFixture{
				rackName:   "myrack",
				moduleVars: []string{"name", "release", "router_type"},
				vars:       map[string]string{"release": "3.26.3", "router_type": tt.routerType},
			}
			f.setup(t, root)

			srv := routerRackServer(t, tt.router, nil)

			tf := &recordedTerraform{}
			stderr, err := runWithTerraform(t, root, tf, func(c *stdcli.Context) error {
				return Terraform{ctx: c, name: "myrack", provider: "metal", endpoint: srv.URL}.UpdateVersion("3.26.2", tt.force)
			})

			if tt.err != "" {
				require.EqualError(t, err, fmt.Sprintf(tt.err, "3.26.2"))
				assert.Equal(t, "3.26.3", f.readVars(t)["release"])
				assert.Empty(t, tf.calls)
			} else {
				require.NoError(t, err)
				assert.Equal(t, "3.26.2", f.readVars(t)["release"])
				assert.Equal(t, [][]string{initArgs, applyArgs}, tf.calls)
			}
			assert.NotContains(t, stderr, "WARNING")
		})
	}
}
