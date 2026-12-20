package rack

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	routerTypeDowngrade    = "cannot downgrade to %s while router_type=envoy-gateway is set.\n  Set router_type=nginx first: convox rack params set router_type=nginx"
	routerServingDowngrade = "cannot downgrade to %s while Envoy Gateway is installed or serving.\n  Set router_type=nginx and wait until convox rack no longer shows Router Type, about 15 minutes after traffic returns to nginx, or pass --force once convox rack shows Router Type nginx (removing envoy-gateway)"
)

func routerGateways(pairs ...string) []structs.SystemRouterGateway {
	var gws []structs.SystemRouterGateway
	for i := 0; i+1 < len(pairs); i += 2 {
		gws = append(gws, structs.SystemRouterGateway{Name: pairs[i], Serving: pairs[i+1]})
	}
	return gws
}

func routerRackServer(t *testing.T, router *structs.SystemRouter, hits *int32) *httptest.Server {
	t.Helper()

	return versionRackServer(t, "3.26.3", router, hits)
}

func versionRackServer(t *testing.T, version string, router *structs.SystemRouter, hits *int32) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}

		if r.Method != http.MethodGet || r.URL.Path != "/system" {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(structs.System{Version: version, Router: router}))
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestRouterDowngradeError(t *testing.T) {
	returning := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "envoy-gateway")}

	for _, tt := range []struct {
		target     string
		routerType string
		router     *structs.SystemRouter
		want       string
	}{
		{"3.26.2", "envoy-gateway", nil, routerTypeDowngrade},
		{"3.26.2rc1", " Envoy-Gateway ", nil, routerTypeDowngrade},
		{"3.26.2", "nginx", returning, routerServingDowngrade},
		{"3.26.2", "contour", &structs.SystemRouter{Type: "contour"}, ""},
		{"3.26.2", "nginx", nil, ""},
		{"3.26.2", "nginx", &structs.SystemRouter{Message: "router status unavailable: timeout"}, ""},
		{"3.26.3rc1", "envoy-gateway", returning, ""},
		{"3.26.4", "envoy-gateway", returning, ""},
		{"", "envoy-gateway", returning, ""},
	} {
		t.Run(tt.target+"_"+tt.routerType, func(t *testing.T) {
			err := RouterDowngradeError(tt.target, tt.routerType, tt.router, false)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, fmt.Sprintf(tt.want, tt.target))
		})
	}
}

func TestUpdateVersionRouterDowngrade(t *testing.T) {
	returning := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "envoy-gateway")}
	unreadable := &structs.SystemRouter{Message: "router status unavailable: timeout"}

	for _, tt := range []struct {
		name       string
		routerType string
		router     *structs.SystemRouter
		closed     bool
		force      bool
		err        string
		calls      [][]string
		stderr     string
	}{
		{name: "stored envoy-gateway forced", routerType: "envoy-gateway", force: true, err: routerTypeDowngrade},
		{name: "stored envoy-gateway", routerType: "envoy-gateway", err: routerTypeDowngrade},
		{name: "returning to nginx", routerType: "nginx", router: returning, force: true, err: routerServingDowngrade},
		{name: "nginx only", routerType: "nginx", force: true, calls: [][]string{initArgs, applyArgs}},
		{name: "rack unreachable", routerType: "nginx", closed: true, force: true, calls: [][]string{initArgs, applyArgs}, stderr: "WARNING: could not read the rack router before the downgrade: "},
		{name: "rack unreachable stored envoy-gateway", routerType: "envoy-gateway", closed: true, force: true, err: routerTypeDowngrade, stderr: "WARNING: could not read the rack router before the downgrade: "},
		{name: "router unreadable", routerType: "nginx", router: unreadable, force: true, calls: [][]string{initArgs, applyArgs}, stderr: "WARNING: could not read the rack router before the downgrade: router status unavailable: timeout\n"},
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
			if tt.closed {
				srv.Close()
			}

			tf := &recordedTerraform{}
			stderr, err := runWithTerraform(t, root, tf, func(c *stdcli.Context) error {
				return Terraform{ctx: c, name: "myrack", provider: "metal", endpoint: srv.URL}.UpdateVersion("3.26.2", tt.force)
			})

			if tt.err != "" {
				require.EqualError(t, err, fmt.Sprintf(tt.err, "3.26.2"))
				assert.Equal(t, "3.26.3", f.readVars(t)["release"])
			} else {
				require.NoError(t, err)
				assert.Equal(t, "3.26.2", f.readVars(t)["release"])
			}
			assert.Equal(t, tt.calls, tf.calls)
			assert.Contains(t, stderr, tt.stderr)
			if tt.stderr == "" {
				assert.NotContains(t, stderr, "WARNING")
			}
		})
	}
}

func TestUpdateVersionRouterDowngradeCurrentVersion(t *testing.T) {
	returning := &structs.SystemRouter{Type: "nginx", Gateways: routerGateways("public", "envoy-gateway")}

	for _, tt := range []struct {
		name       string
		current    string
		target     string
		routerType string
		router     *structs.SystemRouter
		force      bool
		err        string
		hits       int32
	}{
		{name: "rack below the floor", current: "3.26.2", target: "3.26.1", routerType: "envoy-gateway", router: returning, hits: 1},
		{name: "rack at the floor", current: "3.26.3", target: "3.26.2", routerType: "nginx", router: returning, err: routerServingDowngrade, hits: 2},
		{name: "dev rack", current: "dev", target: "3.26.2", routerType: "nginx", router: returning, err: routerServingDowngrade, hits: 2},
		{name: "rack without a version", current: "", target: "3.26.2", routerType: "nginx", router: returning, err: routerServingDowngrade, hits: 2},
		{name: "forced", current: "3.26.2", target: "3.26.1", routerType: "nginx", force: true, hits: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			f := &reconcileFixture{
				rackName:   "myrack",
				moduleVars: []string{"name", "release", "router_type"},
				vars:       map[string]string{"release": tt.current, "router_type": tt.routerType},
			}
			f.setup(t, root)

			var hits int32
			srv := versionRackServer(t, tt.current, tt.router, &hits)

			tf := &recordedTerraform{}
			stderr, err := runWithTerraform(t, root, tf, func(c *stdcli.Context) error {
				return Terraform{ctx: c, name: "myrack", provider: "metal", endpoint: srv.URL}.UpdateVersion(tt.target, tt.force)
			})

			if tt.err != "" {
				require.EqualError(t, err, fmt.Sprintf(tt.err, tt.target))
				assert.Equal(t, tt.current, f.readVars(t)["release"])
				assert.Empty(t, tf.calls)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.target, f.readVars(t)["release"])
				assert.Equal(t, [][]string{initArgs, applyArgs}, tf.calls)
			}
			assert.Equal(t, tt.hits, atomic.LoadInt32(&hits))
			assert.NotContains(t, stderr, "WARNING")
		})
	}
}
