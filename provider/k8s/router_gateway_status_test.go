package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func rsService(name string, selector map[string]string, http, https intstr.IntOrString) corev1.Service {
	return corev1.Service{
		ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-system"},
		Spec: corev1.ServiceSpec{
			Selector: selector,
			Ports: []corev1.ServicePort{
				{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: http},
				{Name: "https", Port: 443, Protocol: corev1.ProtocolTCP, TargetPort: https},
			},
		},
	}
}

func rsRouterService(name, router string) corev1.Service {
	http, https := routerTargetPorts(router)
	return rsService(name, routerSelector(router, routerServiceGateway[name]), http, https)
}

func rsParams(kv ...string) routerParams {
	data := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		data[kv[i]] = kv[i+1]
	}
	return parseRouterParams(data)
}

func rsActions(kk *fake.Clientset, verb, resource string) []k8stesting.Action {
	out := []k8stesting.Action{}
	for _, a := range kk.Actions() {
		if a.GetVerb() == verb && a.GetResource().Resource == resource {
			out = append(out, a)
		}
	}
	return out
}

func TestRouterStatusJSON(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	st := routerStatus{
		LeftEnvoyAt: &at,
		Gateways:    map[string]routerStatusGateway{"public": {RoutesReady: 41, RoutesTotal: 43, Blocked: 2}},
		Blocked:     []string{"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported"},
	}

	data, err := json.Marshal(st)
	require.NoError(t, err)
	require.Equal(t, `{"left-envoy-at":"2026-12-19T10:00:00Z","gateways":{"public":{"routes-ready":41,"routes-total":43,"blocked":2}},"blocked":["myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported"]}`, string(data))

	var back routerStatus
	require.NoError(t, json.Unmarshal(data, &back))
	require.Equal(t, st, back)
}

func TestReadRouterStatus(t *testing.T) {
	p := &Provider{Namespace: "rack-system", Cluster: fake.NewSimpleClientset()}

	st, err := p.readRouterStatus(context.Background())
	require.NoError(t, err)
	require.Equal(t, routerStatus{}, st)

	p.Cluster = fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"},
		Data:       map[string]string{"status": "{not json"},
	})
	st, err = p.readRouterStatus(context.Background())
	require.NoError(t, err)
	require.Equal(t, routerStatus{}, st)

	p.Cluster = fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"},
		Data:       map[string]string{"status": `{"message":"settling","blocked":["rack: x"]}`},
	})
	st, err = p.readRouterStatus(context.Background())
	require.NoError(t, err)
	require.Equal(t, routerStatus{Message: "settling", Blocked: []string{"rack: x"}}, st)
}

func TestWriteRouterStatusOnlyOnChange(t *testing.T) {
	kk := fake.NewSimpleClientset()
	p := &Provider{Namespace: "rack-system", Cluster: kk}
	ctx := context.Background()

	require.NoError(t, p.writeRouterStatus(ctx, routerStatus{}, routerStatus{}))
	require.Empty(t, kk.Actions())

	first := routerStatus{Message: "settling"}
	require.NoError(t, p.writeRouterStatus(ctx, routerStatus{}, first))
	require.Len(t, rsActions(kk, "create", "configmaps"), 1)

	stored, err := p.readRouterStatus(ctx)
	require.NoError(t, err)
	require.Equal(t, first, stored)

	kk.ClearActions()
	require.NoError(t, p.writeRouterStatus(ctx, stored, routerStatus{Message: "settling"}))
	require.Empty(t, rsActions(kk, "update", "configmaps"))
	require.Empty(t, rsActions(kk, "create", "configmaps"))

	require.NoError(t, p.writeRouterStatus(ctx, stored, routerStatus{Message: "proxies 1/2 ready"}))
	require.Len(t, rsActions(kk, "update", "configmaps"), 1)

	stored, err = p.readRouterStatus(ctx)
	require.NoError(t, err)
	require.Equal(t, "proxies 1/2 ready", stored.Message)
}

func TestWriteRouterStatusCapsLines(t *testing.T) {
	kk := fake.NewSimpleClientset()
	p := &Provider{Namespace: "rack-system", Cluster: kk}

	lines := make([]string, 0, 503)
	for i := 0; i < 503; i++ {
		lines = append(lines, fmt.Sprintf("myapp/web%d: blocked", i))
	}

	require.NoError(t, p.writeRouterStatus(context.Background(), routerStatus{}, routerStatus{Blocked: lines, Warnings: lines[:500]}))
	require.Len(t, lines, 503)

	stored, err := p.readRouterStatus(context.Background())
	require.NoError(t, err)
	require.Len(t, stored.Blocked, 501)
	require.Equal(t, "myapp/web499: blocked", stored.Blocked[499])
	require.Equal(t, "rack: 3 more not shown", stored.Blocked[500])
	require.Len(t, stored.Warnings, 500)
}

func TestWriteRouterStatusStopsAfterLeaderLoss(t *testing.T) {
	kk := fake.NewSimpleClientset()
	p := &Provider{Namespace: "rack-system", Cluster: kk}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.ErrorIs(t, p.writeRouterStatus(ctx, routerStatus{}, routerStatus{Message: "x"}), context.Canceled)
	require.Empty(t, kk.Actions())
}

func TestRouterDrainClock(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)

	st := routerStatus{LeftEnvoyAt: &earlier}
	routerDrainClock(&st, true, true, now)
	require.Nil(t, st.LeftEnvoyAt)

	st = routerStatus{}
	routerDrainClock(&st, false, true, now)
	require.NotNil(t, st.LeftEnvoyAt)
	require.True(t, st.LeftEnvoyAt.Equal(now))

	st = routerStatus{LeftEnvoyAt: &earlier}
	routerDrainClock(&st, false, true, now)
	require.True(t, st.LeftEnvoyAt.Equal(earlier))

	st = routerStatus{}
	routerDrainClock(&st, false, true, earlier)
	routerDrainClock(&st, true, true, earlier.Add(time.Minute))
	require.Nil(t, st.LeftEnvoyAt)
	routerDrainClock(&st, false, true, now)
	require.True(t, st.LeftEnvoyAt.Equal(now))

	st = routerStatus{}
	routerDrainClock(&st, false, false, now)
	require.Nil(t, st.LeftEnvoyAt)
}

func TestRouterDrained(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	at := now.Add(-(14*time.Minute + 59*time.Second))
	require.False(t, routerDrained(routerStatus{LeftEnvoyAt: &at}, now))

	at = now.Add(-15 * time.Minute)
	require.True(t, routerDrained(routerStatus{LeftEnvoyAt: &at}, now))

	require.False(t, routerDrained(routerStatus{}, now))
}

func TestBuildSystemRouter(t *testing.T) {
	left := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	blocked := []string{"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported", "rack: nginx_additional_config is not applied by envoy-gateway"}
	building := routerStatus{
		Gateways: map[string]routerStatusGateway{"public": {RoutesReady: 41, RoutesTotal: 43, Blocked: 2}},
		Blocked:  blocked,
		Warnings: []string{"myapp/api: hostname a.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
		Message:  "settling",
	}

	tests := []struct {
		name      string
		params    routerParams
		svcs      []corev1.Service
		st        routerStatus
		installed bool
		check     func(t *testing.T, r *structs.SystemRouter)
	}{
		{
			name:   "plain nginx",
			params: rsParams("type", "nginx"),
			svcs:   []corev1.Service{rsRouterService("router", routerTypeNginx)},
			check:  func(t *testing.T, r *structs.SystemRouter) { require.Nil(t, r) },
		},
		{
			name:   "absent params all nginx",
			params: routerParams{},
			svcs:   []corev1.Service{rsRouterService("router", routerTypeNginx), rsRouterService("router-internal", routerTypeNginx)},
			check:  func(t *testing.T, r *structs.SystemRouter) { require.Nil(t, r) },
		},
		{
			name:   "contour",
			params: rsParams("type", "contour"),
			svcs:   []corev1.Service{rsRouterService("router", routerTypeContour)},
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "contour", r.Type)
				require.Empty(t, r.Migration)
				require.Equal(t, []structs.SystemRouterGateway{{Name: "public", Serving: "contour"}}, r.Gateways)
			},
		},
		{
			name:   "building",
			params: rsParams("type", "envoy-gateway", "migration", "auto"),
			svcs:   []corev1.Service{rsRouterService("router", routerTypeNginx), rsRouterService("router-extra", routerTypeNginx)},
			st:     building,
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "envoy-gateway", r.Type)
				require.Equal(t, "auto", r.Migration)
				require.Equal(t, []structs.SystemRouterGateway{{Name: "public", Serving: "nginx", RoutesReady: 41, RoutesTotal: 43, Blocked: 2}}, r.Gateways)
				require.Equal(t, blocked, r.Blocked)
				require.Equal(t, building.Warnings, r.Warnings)
				require.Equal(t, "settling", r.Message)
				require.False(t, r.ServingEnvoyGateway())
			},
		},
		{
			name:      "public on envoy",
			params:    rsParams("type", "envoy-gateway", "migration", "auto"),
			svcs:      []corev1.Service{rsRouterService("router", routerTypeEnvoy), rsRouterService("router-extra", routerTypeEnvoy)},
			installed: true,
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "envoy-gateway", r.Gateways[0].Serving)
				require.True(t, r.ServingEnvoyGateway())
			},
		},
		{
			name:      "mixed",
			params:    rsParams("type", "envoy-gateway", "migration", "auto"),
			svcs:      []corev1.Service{rsRouterService("router", routerTypeEnvoy), rsRouterService("router-extra", routerTypeNginx)},
			installed: true,
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "mixed", r.Gateways[0].Serving)
				require.False(t, r.ServingEnvoyGateway())
			},
		},
		{
			name:   "unknown selector",
			params: rsParams("type", "envoy-gateway", "migration", "hold"),
			svcs:   []corev1.Service{rsService("router", map[string]string{"app": "other"}, intstr.FromInt32(80), intstr.FromInt32(443))},
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "hold", r.Migration)
				require.Equal(t, "unknown", r.Gateways[0].Serving)
			},
		},
		{
			name:      "router-internal present",
			params:    rsParams("type", "envoy-gateway", "migration", "force", "internal_router", "true"),
			svcs:      []corev1.Service{rsRouterService("router-internal", routerTypeEnvoy), rsRouterService("router", routerTypeEnvoy), {ObjectMeta: am.ObjectMeta{Name: "api"}}},
			st:        routerStatus{Gateways: map[string]routerStatusGateway{"internal": {RoutesReady: 3, RoutesTotal: 4, Blocked: 1}}},
			installed: true,
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, []structs.SystemRouterGateway{
					{Name: "public", Serving: "envoy-gateway"},
					{Name: "internal", Serving: "envoy-gateway", RoutesReady: 3, RoutesTotal: 4, Blocked: 1},
				}, r.Gateways)
				require.True(t, r.ServingEnvoyGateway())
			},
		},
		{
			name:      "draining",
			params:    rsParams("type", "nginx"),
			svcs:      []corev1.Service{rsRouterService("router", routerTypeNginx)},
			st:        routerStatus{LeftEnvoyAt: &left},
			installed: true,
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "nginx", r.Type)
				require.Empty(t, r.Migration)
				require.Equal(t, []structs.SystemRouterGateway{{Name: "public", Serving: "nginx"}}, r.Gateways)
			},
		},
		{
			name:   "leftover status",
			params: rsParams("type", "nginx"),
			svcs:   []corev1.Service{rsRouterService("router", routerTypeNginx)},
			st:     routerStatus{LeftEnvoyAt: &left, Blocked: blocked},
			check:  func(t *testing.T, r *structs.SystemRouter) { require.Nil(t, r) },
		},
		{
			name:   "absent params on envoy",
			params: routerParams{},
			svcs:   []corev1.Service{rsRouterService("router", routerTypeEnvoy)},
			check: func(t *testing.T, r *structs.SystemRouter) {
				require.NotNil(t, r)
				require.Equal(t, "nginx", r.Type)
				require.Equal(t, "envoy-gateway", r.Gateways[0].Serving)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, buildSystemRouter(tt.params, tt.svcs, tt.st, tt.installed))
		})
	}
}

func rsSystemProvider(objs ...runtime.Object) (*Provider, *fake.Clientset) {
	kk := fake.NewSimpleClientset(objs...)
	return &Provider{
		Cluster:   kk,
		Domain:    "rack.test",
		Name:      "rack1",
		Namespace: "rack-system",
		Provider:  "aws",
		RackName:  "rack1",
	}, kk
}

func rsParamsConfigMap(kv ...string) *corev1.ConfigMap {
	data := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		data[kv[i]] = kv[i+1]
	}
	return &corev1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: routerParamsConfigMap, Namespace: "rack-system"}, Data: data}
}

func rsServicePtr(name, router string) *corev1.Service {
	s := rsRouterService(name, router)
	return &s
}

func TestSystemGetRouter(t *testing.T) {
	t.Run("plain nginx", func(t *testing.T) {
		p, _ := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx))

		s, err := p.SystemGet()
		require.NoError(t, err)
		require.Nil(t, s.Router)

		data, err := json.Marshal(s)
		require.NoError(t, err)
		require.NotContains(t, string(data), `"router"`)
	})

	t.Run("building", func(t *testing.T) {
		status := &corev1.ConfigMap{
			ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"},
			Data:       map[string]string{"status": `{"gateways":{"public":{"routes-ready":41,"routes-total":43,"blocked":2}},"blocked":["myapp/web: x"],"message":"settling"}`},
		}
		p, _ := rsSystemProvider(rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeNginx), status)

		s, err := p.SystemGet()
		require.NoError(t, err)
		require.NotNil(t, s.Router)
		require.Equal(t, "envoy-gateway", s.Router.Type)
		require.Equal(t, "auto", s.Router.Migration)
		require.Equal(t, []structs.SystemRouterGateway{{Name: "public", Serving: "nginx", RoutesReady: 41, RoutesTotal: 43, Blocked: 2}}, s.Router.Gateways)
		require.Equal(t, []string{"myapp/web: x"}, s.Router.Blocked)
		require.Equal(t, "settling", s.Router.Message)
	})

	t.Run("installed reads the deployment", func(t *testing.T) {
		dep := &appsv1.Deployment{ObjectMeta: am.ObjectMeta{Name: "envoy-gateway", Namespace: "rack-system"}}
		p, _ := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx), dep)

		s, err := p.SystemGet()
		require.NoError(t, err)
		require.NotNil(t, s.Router)
		require.Equal(t, "nginx", s.Router.Type)
	})

	t.Run("read error", func(t *testing.T) {
		p, kk := rsSystemProvider(rsParamsConfigMap("type", "envoy-gateway"))
		kk.PrependReactor("list", "services", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, fmt.Errorf("connection refused")
		})

		s, err := p.SystemGet()
		require.NoError(t, err)
		require.NotNil(t, s.Router)
		require.True(t, strings.HasPrefix(s.Router.Message, "router status unavailable: "), s.Router.Message)
		require.Contains(t, s.Router.Message, "connection refused")
	})

	t.Run("leftover status without install", func(t *testing.T) {
		status := &corev1.ConfigMap{
			ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"},
			Data:       map[string]string{"status": `{"left-envoy-at":"2026-12-19T10:00:00Z","blocked":["myapp/web: x"]}`},
		}
		p, _ := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx), status)

		s, err := p.SystemGet()
		require.NoError(t, err)

		data, err := json.Marshal(s)
		require.NoError(t, err)
		require.NotContains(t, string(data), `"router"`)
	})

	t.Run("local", func(t *testing.T) {
		p, kk := rsSystemProvider(rsParamsConfigMap("type", "envoy-gateway"), rsServicePtr("router", routerTypeNginx))
		p.Provider = "local"

		s, err := p.SystemGet()
		require.NoError(t, err)
		require.Nil(t, s.Router)
		require.Empty(t, kk.Actions())
	})
}
