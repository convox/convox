package cli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRouterParamsDigitalOcean(t *testing.T) {
	const (
		unavailable = "param 'router_type' value 'envoy-gateway' is not available on DigitalOcean racks"
		onlyNginx   = "param 'router_type' must be 'nginx'"
	)

	envoy := map[string]string{"router_type": "envoy-gateway"}

	for _, tt := range []struct {
		name     string
		provider string
		params   map[string]string
		current  map[string]string
		err      string
		want     map[string]string
	}{
		{name: "envoy-gateway", params: map[string]string{"router_type": "envoy-gateway"}, err: unavailable},
		{name: "envoy-gateway with spaces and capitals", params: map[string]string{"router_type": " Envoy-Gateway "}, err: unavailable},
		{name: "envoy-gateway on hold", params: map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"}, err: unavailable},
		{name: "envoy-gateway already stored", params: map[string]string{"router_type": "envoy-gateway"}, current: envoy, err: unavailable},
		{name: "contour", params: map[string]string{"router_type": "contour"}, err: onlyNginx},
		{name: "unknown value", params: map[string]string{"router_type": "istio"}, err: onlyNginx},
		{name: "nginx", params: map[string]string{"router_type": "NGINX"}, want: map[string]string{"router_type": "nginx"}},
		{name: "nginx with envoy-gateway stored", params: map[string]string{"router_type": "nginx"}, current: envoy, want: map[string]string{"router_type": "nginx"}},
		{
			name:    "nginx with envoy-gateway and hold stored",
			params:  map[string]string{"router_type": "nginx"},
			current: map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"},
			want:    map[string]string{"router_type": "nginx", "router_migration": "auto"},
		},
		{name: "other parameter with envoy-gateway stored", params: map[string]string{"telemetry": "false"}, current: envoy, want: map[string]string{"telemetry": "false"}},
		{name: "router_migration", params: map[string]string{"router_migration": "hold"}, want: map[string]string{"router_migration": "hold"}},
		{name: "envoy-gateway on gcp", provider: "gcp", params: map[string]string{"router_type": "envoy-gateway"}, want: envoy},
		{name: "envoy-gateway on metal", provider: "metal", params: map[string]string{"router_type": "envoy-gateway"}, want: envoy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := tt.provider
			if provider == "" {
				provider = "do"
			}

			for _, force := range []bool{false, true} {
				params := map[string]string{}
				for k, v := range tt.params {
					params[k] = v
				}

				err := validateAndMutateParams(params, provider, tt.current, force)
				if tt.err != "" {
					require.EqualError(t, err, tt.err, "force=%v", force)
					continue
				}
				require.NoError(t, err, "force=%v", force)
				require.Equal(t, tt.want, params, "force=%v", force)
			}
		})
	}
}
