package k8s

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func rsSwitchService(name, router string, httpPort, httpsPort intstr.IntOrString) *corev1.Service {
	s := rsService(name, routerSelector(router, routerServiceGateway[name]), httpPort, httpsPort)
	return &s
}

func TestDecideRouterSwitch(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	p80, p443 := intstr.FromInt32(80), intstr.FromInt32(443)
	p10080, p10443 := intstr.FromInt32(10080), intstr.FromInt32(10443)
	p8080, p8443 := intstr.FromInt32(8080), intstr.FromInt32(8443)
	named, namedTLS := intstr.FromString("http"), intstr.FromString("https")

	envoyAuto := rsParams("type", "envoy-gateway", "migration", "auto")
	envoyHold := rsParams("type", "envoy-gateway", "migration", "hold")
	envoyForce := rsParams("type", "envoy-gateway", "migration", "force")
	nginx := rsParams("type", "nginx")
	contour := rsParams("type", "contour")

	tests := []struct {
		name   string
		change func(in *routerSwitchInput)
		want   routerSwitch
	}{
		{"to envoy when ready", func(in *routerSwitchInput) {}, routerSwitch{Target: routerTypeEnvoy}},
		{"waits for readiness", func(in *routerSwitchInput) { in.Readiness.LastRouteChange = now.Add(-29 * time.Second) }, routerSwitch{}},
		{"waits for the live request", func(in *routerSwitchInput) { in.Readiness.Live = errLivePending }, routerSwitch{}},
		{"hold", func(in *routerSwitchInput) { in.Params = envoyHold }, routerSwitch{}},
		{"unknown migration is hold", func(in *routerSwitchInput) {
			in.Params = rsParams("type", "envoy-gateway", "migration", "later")
		}, routerSwitch{}},
		{"force with blocked items", func(in *routerSwitchInput) {
			in.Params = envoyForce
			in.Readiness.Blocked = 2
			in.Readiness.NotAccepted = 1
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"blocked items without force", func(in *routerSwitchInput) { in.Readiness.Blocked = 2 }, routerSwitch{}},
		{"force with pods not ready", func(in *routerSwitchInput) {
			in.Params = envoyForce
			in.Readiness.ProxyReady = 1
		}, routerSwitch{}},
		{"complete", func(in *routerSwitchInput) {
			in.Params = rsParams("type", "envoy-gateway", "migration", "complete")
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"on envoy is not re-evaluated", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeEnvoy, p10080, p10443)
			in.Readiness.Blocked = 4
			in.Readiness.LastRouteChange = now
		}, routerSwitch{}},
		{"back to nginx", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router", routerTypeEnvoy, p10080, p10443)
		}, routerSwitch{Target: routerTypeNginx}},
		{"back to nginx ignores migration", func(in *routerSwitchInput) {
			in.Params = rsParams("type", "nginx", "migration", "hold")
			in.Service = rsSwitchService("router", routerTypeEnvoy, p10080, p10443)
		}, routerSwitch{Target: routerTypeNginx}},
		{"back to nginx waits", func(in *routerSwitchInput) {
			in.Params = rsParams("type", "nginx", "migration", "hold")
			in.Service = rsSwitchService("router", routerTypeEnvoy, p10080, p10443)
			in.NginxAvailable = false
		}, routerSwitch{}},
		{"absent moves envoy to nginx", func(in *routerSwitchInput) {
			in.Params = routerParams{}
			in.Service = rsSwitchService("router", routerTypeEnvoy, p10080, p10443)
		}, routerSwitch{Target: routerTypeNginx}},
		{"absent leaves contour", func(in *routerSwitchInput) {
			in.Params = routerParams{}
			in.Service = rsSwitchService("router", routerTypeContour, p8080, p8443)
			in.ContourReady = true
		}, routerSwitch{}},
		{"absent does not repair", func(in *routerSwitchInput) {
			in.Params = routerParams{}
			in.Service = rsSwitchService("router", routerTypeNginx, p10080, p10443)
		}, routerSwitch{}},
		{"metal named ports to envoy", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeNginx, named, namedTLS)
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"repair nginx ports", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router", routerTypeNginx, p10080, p10443)
		}, routerSwitch{RepairPorts: true}},
		{"internal waits for its own nginx", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router-internal", routerTypeEnvoy, p10080, p10443)
			in.Gateway = routerGatewayInternal
			in.NginxAvailable = false
		}, routerSwitch{}},
		{"absent leaves nginx without workload", func(in *routerSwitchInput) {
			in.Params = routerParams{}
			in.WorkloadExists = false
			in.EnvoyProxyReady = true
		}, routerSwitch{}},
		{"contour rack", func(in *routerSwitchInput) {
			in.Params = contour
			in.Service = rsSwitchService("router", routerTypeContour, p8080, p8443)
			in.ContourReady = true
		}, routerSwitch{}},
		{"contour to nginx", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router", routerTypeContour, p8080, p8443)
		}, routerSwitch{Target: routerTypeNginx}},
		{"nginx to contour", func(in *routerSwitchInput) {
			in.Params = contour
			in.ContourReady = true
		}, routerSwitch{Target: routerTypeContour}},
		{"nginx to contour waits", func(in *routerSwitchInput) {
			in.Params = contour
			in.ContourReady = false
		}, routerSwitch{}},
		{"contour to envoy refused", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeContour, p8080, p8443)
			in.ContourReady = true
			in.EnvoyProxyReady = true
		}, routerSwitch{}},
		{"nginx removed by hand, envoy ready", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.WorkloadExists = false
			in.NginxAvailable = false
			in.EnvoyProxyReady = true
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"nginx removed by hand, envoy not ready", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.WorkloadExists = false
			in.NginxAvailable = false
			in.EnvoyProxyReady = false
		}, routerSwitch{}},
		{"contour uninstalled", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeContour, p8080, p8443)
			in.WorkloadExists = false
		}, routerSwitch{Target: routerTypeNginx}},
		{"unknown selector without workload", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.Service = rsSwitchService("router", routerTypeNginx, p80, p443)
			in.Service.Spec.Selector = map[string]string{"app": "gone"}
			in.WorkloadExists = false
		}, routerSwitch{Target: routerTypeNginx}},
		{"selectorless service is left", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.Service.Spec.Selector = nil
			in.WorkloadExists = false
			in.EnvoyProxyReady = true
		}, routerSwitch{}},
		{"unready nginx is not gone", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.NginxAvailable = false
			in.EnvoyProxyReady = true
		}, routerSwitch{}},
		{"service created after the switch", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router-extra", routerTypeNginx, p80, p443)
			in.GatewayOnEnvoy = true
			in.EnvoyProxyReady = true
			in.Readiness.LastRouteChange = now
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"same under hold", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.Service = rsSwitchService("router-extra", routerTypeNginx, p80, p443)
			in.GatewayOnEnvoy = true
			in.EnvoyProxyReady = true
			in.Readiness.LastRouteChange = now
		}, routerSwitch{Target: routerTypeEnvoy}},
		{"follow waits for a ready proxy", func(in *routerSwitchInput) {
			in.Params = envoyHold
			in.Service = rsSwitchService("router-extra", routerTypeNginx, p80, p443)
			in.GatewayOnEnvoy = true
			in.EnvoyProxyReady = false
		}, routerSwitch{}},
		{"do named ports", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router", routerTypeNginx, named, namedTLS)
		}, routerSwitch{}},
		{"repair envoy ports", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeEnvoy, p80, p443)
		}, routerSwitch{RepairPorts: true}},
		{"repair contour ports", func(in *routerSwitchInput) {
			in.Params = contour
			in.Service = rsSwitchService("router", routerTypeContour, p80, p443)
			in.ContourReady = true
		}, routerSwitch{RepairPorts: true}},
		{"named ports on envoy are repaired", func(in *routerSwitchInput) {
			in.Service = rsSwitchService("router", routerTypeEnvoy, named, namedTLS)
		}, routerSwitch{RepairPorts: true}},
		{"internal service", func(in *routerSwitchInput) {
			in.Params = nginx
			in.Service = rsSwitchService("router-internal", routerTypeNginx, p80, p443)
			in.Gateway = routerGatewayInternal
		}, routerSwitch{}},
		{"internal waits for its own contour", func(in *routerSwitchInput) {
			in.Params = contour
			in.Service = rsSwitchService("router-internal", routerTypeNginx, p80, p443)
			in.Gateway = routerGatewayInternal
			in.ContourReady = false
		}, routerSwitch{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := routerSwitchInput{
				Params:         envoyAuto,
				Service:        rsSwitchService("router", routerTypeNginx, p80, p443),
				Gateway:        routerGatewayPublic,
				WorkloadExists: true,
				NginxAvailable: true,
				Readiness:      rsReady(now),
			}
			tt.change(&in)
			require.Equal(t, tt.want, decideRouterSwitch(in))
		})
	}
}

func TestRouterProxyMin(t *testing.T) {
	params := rsParams("type", "envoy-gateway", "replicas_min", "2", "replicas_max", "10")

	require.Equal(t, map[string]int{"router": 8}, routerProxyMin(params, map[string]int32{"router": 8}))
	require.Equal(t, map[string]int{"router": 10}, routerProxyMin(params, map[string]int32{"router": 12}))
	require.Equal(t, map[string]int{"router": 2}, routerProxyMin(params, map[string]int32{"router": 1}))
	require.Equal(t, map[string]int{"router": 2}, routerProxyMin(params, nil))
	require.Equal(t, map[string]int{"router": 2}, routerProxyMin(params, map[string]int32{"router-internal": 8}))

	internal := rsParams("type", "envoy-gateway", "replicas_min", "2", "replicas_max", "10", "internal_router", "true")
	require.Equal(t, map[string]int{"router": 8, "router-internal": 2}, routerProxyMin(internal, map[string]int32{"router": 8}))
	require.Equal(t, map[string]int{"router": 8, "router-internal": 5}, routerProxyMin(internal, map[string]int32{"router": 8, "router-internal": 5}))
	require.Equal(t, map[string]int{"router": 2, "router-internal": 5}, routerProxyMin(internal, map[string]int32{"router-internal": 5}))
}
