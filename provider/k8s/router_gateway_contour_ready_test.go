package k8s

import (
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
)

func TestContourReady(t *testing.T) {
	tests := []struct {
		name           string
		desired, ready int32
		want           bool
	}{
		{"status not written", 0, 0, false},
		{"one node, none ready", 1, 0, false},
		{"one node", 1, 1, true},
		{"two nodes, one ready", 2, 1, true},
		{"first of three", 3, 1, false},
		{"all but one", 3, 2, true},
		{"all", 3, 3, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			public := passTestContour(routerGatewayPublic, tt.ready)
			public.Status.DesiredNumberScheduled = tt.desired

			c := &routerGatewayCluster{daemonSets: []appsv1.DaemonSet{*public}}

			require.Equal(t, tt.want, c.contourReady(routerGatewayPublic))
			require.False(t, c.contourReady(routerGatewayInternal))
		})
	}
}

func TestRouterGatewayPassWaitsForContour(t *testing.T) {
	envoy := passTestContour(routerGatewayPublic, 1)
	envoy.Status.DesiredNumberScheduled = 3

	h := newPassTestHarness(t, rsParamsConfigMap("type", "contour"), rsServicePtr("router", routerTypeNginx), envoy, passTestNginx(routerGatewayPublic, 2))

	require.NoError(t, h.pass())
	require.Empty(t, h.patched())
}
