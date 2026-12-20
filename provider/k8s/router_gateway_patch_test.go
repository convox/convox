package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRouterServicePatchDocument(t *testing.T) {
	svc := rsRouterService("router", routerTypeNginx)

	doc, err := routerServicePatch(&svc, routerTypeEnvoy, false)
	require.NoError(t, err)
	require.JSONEq(t, `[{"op":"test","path":"/spec/selector","value":{"service":"ingress-nginx","system":"convox"}},
	 {"op":"replace","path":"/spec/selector","value":{"service":"envoy-gateway","system":"convox"}},
	 {"op":"replace","path":"/spec/ports/0/targetPort","value":10080},
	 {"op":"replace","path":"/spec/ports/1/targetPort","value":10443}]`, string(doc))

	swapped := rsRouterService("router", routerTypeNginx)
	swapped.Spec.Ports[0], swapped.Spec.Ports[1] = swapped.Spec.Ports[1], swapped.Spec.Ports[0]
	doc, err = routerServicePatch(&swapped, routerTypeEnvoy, false)
	require.NoError(t, err)
	require.JSONEq(t, `[{"op":"test","path":"/spec/selector","value":{"service":"ingress-nginx","system":"convox"}},
	 {"op":"replace","path":"/spec/selector","value":{"service":"envoy-gateway","system":"convox"}},
	 {"op":"replace","path":"/spec/ports/1/targetPort","value":10080},
	 {"op":"replace","path":"/spec/ports/0/targetPort","value":10443}]`, string(doc))

	drifted := rsService("router", routerSelector(routerTypeNginx, routerGatewayPublic), intstr.FromInt32(10080), intstr.FromInt32(10443))
	doc, err = routerServicePatch(&drifted, routerTypeNginx, true)
	require.NoError(t, err)
	require.JSONEq(t, `[{"op":"test","path":"/spec/selector","value":{"service":"ingress-nginx","system":"convox"}},
	 {"op":"replace","path":"/spec/ports/0/targetPort","value":80},
	 {"op":"replace","path":"/spec/ports/1/targetPort","value":443}]`, string(doc))

	named := rsService("router-internal", routerSelector(routerTypeNginx, routerGatewayInternal), intstr.FromString("http"), intstr.FromString("https"))
	doc, err = routerServicePatch(&named, routerTypeEnvoy, false)
	require.NoError(t, err)
	require.JSONEq(t, `[{"op":"test","path":"/spec/selector","value":{"service":"ingress-nginx-internal","system":"convox"}},
	 {"op":"replace","path":"/spec/selector","value":{"service":"envoy-gateway-internal","system":"convox"}},
	 {"op":"replace","path":"/spec/ports/0/targetPort","value":10080},
	 {"op":"replace","path":"/spec/ports/1/targetPort","value":10443}]`, string(doc))

	contour := rsRouterService("router-extra", routerTypeContour)
	doc, err = routerServicePatch(&contour, routerTypeNginx, false)
	require.NoError(t, err)
	require.JSONEq(t, `[{"op":"test","path":"/spec/selector","value":{"app.kubernetes.io/component":"envoy","app.kubernetes.io/instance":"contour","app.kubernetes.io/name":"contour"}},
	 {"op":"replace","path":"/spec/selector","value":{"service":"ingress-nginx","system":"convox"}},
	 {"op":"replace","path":"/spec/ports/0/targetPort","value":80},
	 {"op":"replace","path":"/spec/ports/1/targetPort","value":443}]`, string(doc))
}

func TestRouterServicePatchRefused(t *testing.T) {
	noHTTPS := rsRouterService("router", routerTypeNginx)
	noHTTPS.Spec.Ports = noHTTPS.Spec.Ports[:1]
	_, err := routerServicePatch(&noHTTPS, routerTypeEnvoy, false)
	require.Error(t, err)

	noSelector := rsService("router", nil, intstr.FromInt32(80), intstr.FromInt32(443))
	_, err = routerServicePatch(&noSelector, routerTypeEnvoy, false)
	require.Error(t, err)

	other := rsRouterService("router", routerTypeNginx)
	other.Name = "api"
	_, err = routerServicePatch(&other, routerTypeEnvoy, false)
	require.Error(t, err)

	unknown := rsRouterService("router", routerTypeNginx)
	_, err = routerServicePatch(&unknown, "traefik", false)
	require.Error(t, err)
}

func rsStoredService(name, router string) *corev1.Service {
	s := rsRouterService(name, router)
	s.Spec.Type = corev1.ServiceTypeLoadBalancer
	s.Spec.ClusterIP = "172.20.1.2"
	s.Spec.ExternalTrafficPolicy = corev1.ServiceExternalTrafficPolicyLocal
	s.Spec.Ports[0].NodePort = 31080
	s.Spec.Ports[1].NodePort = 31443
	s.Annotations = map[string]string{"service.beta.kubernetes.io/aws-load-balancer-type": "nlb"}
	return &s
}

func TestPatchRouterServiceMoves(t *testing.T) {
	stored := rsStoredService("router", routerTypeNginx)
	kk := fake.NewSimpleClientset(stored)
	p := &Provider{Namespace: "rack-system", Cluster: kk}

	ok, err := p.patchRouterService(context.Background(), stored.DeepCopy(), routerTypeEnvoy, false)
	require.NoError(t, err)
	require.True(t, ok)

	got, err := kk.CoreV1().Services("rack-system").Get(context.Background(), "router", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"system": "convox", "service": "envoy-gateway"}, got.Spec.Selector)
	require.Equal(t, intstr.FromInt32(10080), got.Spec.Ports[0].TargetPort)
	require.Equal(t, intstr.FromInt32(10443), got.Spec.Ports[1].TargetPort)
	require.Equal(t, int32(31080), got.Spec.Ports[0].NodePort)
	require.Equal(t, int32(31443), got.Spec.Ports[1].NodePort)
	require.Equal(t, stored.Annotations, got.Annotations)
	require.Equal(t, corev1.ServiceExternalTrafficPolicyLocal, got.Spec.ExternalTrafficPolicy)
	require.Equal(t, "172.20.1.2", got.Spec.ClusterIP)
	require.Equal(t, corev1.ServiceTypeLoadBalancer, got.Spec.Type)
}

func TestPatchRouterServiceDropsStaleSelector(t *testing.T) {
	stored := rsStoredService("router-extra", routerTypeNginx)
	kk := fake.NewSimpleClientset(stored)
	p := &Provider{Namespace: "rack-system", Cluster: kk}
	ctx := context.Background()

	read, err := kk.CoreV1().Services("rack-system").Get(ctx, "router-extra", am.GetOptions{})
	require.NoError(t, err)

	moved := read.DeepCopy()
	moved.Spec.Selector = routerSelector(routerTypeContour, routerGatewayPublic)
	_, err = kk.CoreV1().Services("rack-system").Update(ctx, moved, am.UpdateOptions{})
	require.NoError(t, err)

	ok, err := p.patchRouterService(ctx, read, routerTypeEnvoy, false)
	require.NoError(t, err)
	require.False(t, ok)

	got, err := kk.CoreV1().Services("rack-system").Get(ctx, "router-extra", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, routerSelector(routerTypeContour, routerGatewayPublic), got.Spec.Selector)
	require.Equal(t, intstr.FromInt32(80), got.Spec.Ports[0].TargetPort)
}

func TestPatchRouterServiceSkipsUnpatchable(t *testing.T) {
	stored := rsStoredService("router", routerTypeNginx)
	stored.Spec.Ports = stored.Spec.Ports[:1]
	kk := fake.NewSimpleClientset(stored)
	p := &Provider{Namespace: "rack-system", Cluster: kk}
	kk.ClearActions()

	ok, err := p.patchRouterService(context.Background(), stored.DeepCopy(), routerTypeEnvoy, false)
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, rsActions(kk, "patch", "services"))
}

func TestPatchRouterServiceStopsAfterLeaderLoss(t *testing.T) {
	stored := rsStoredService("router", routerTypeNginx)
	kk := fake.NewSimpleClientset(stored)
	p := &Provider{Namespace: "rack-system", Cluster: kk}
	kk.ClearActions()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ok, err := p.patchRouterService(ctx, stored.DeepCopy(), routerTypeEnvoy, false)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, ok)
	require.Empty(t, rsActions(kk, "patch", "services"))
}

func TestServingRouter(t *testing.T) {
	for _, gw := range []string{routerGatewayPublic, routerGatewayInternal} {
		for _, router := range []string{routerTypeNginx, routerTypeEnvoy, routerTypeContour} {
			require.Equal(t, router, servingRouter(gw, routerSelector(router, gw)), "%s %s", gw, router)
		}
	}

	require.Equal(t, map[string]string{"system": "convox", "service": "ingress-nginx"}, routerSelector(routerTypeNginx, routerGatewayPublic))
	require.Equal(t, map[string]string{"system": "convox", "service": "ingress-nginx-internal"}, routerSelector(routerTypeNginx, routerGatewayInternal))
	require.Equal(t, map[string]string{"system": "convox", "service": "envoy-gateway"}, routerSelector(routerTypeEnvoy, routerGatewayPublic))
	require.Equal(t, map[string]string{"system": "convox", "service": "envoy-gateway-internal"}, routerSelector(routerTypeEnvoy, routerGatewayInternal))
	require.Equal(t, map[string]string{"app.kubernetes.io/component": "envoy", "app.kubernetes.io/instance": "contour", "app.kubernetes.io/name": "contour"}, routerSelector(routerTypeContour, routerGatewayPublic))
	require.Equal(t, map[string]string{"app.kubernetes.io/component": "envoy", "app.kubernetes.io/instance": "contour-internal", "app.kubernetes.io/name": "contour"}, routerSelector(routerTypeContour, routerGatewayInternal))

	require.Equal(t, "", servingRouter(routerGatewayPublic, routerSelector(routerTypeNginx, routerGatewayInternal)))
	require.Equal(t, "", servingRouter(routerGatewayInternal, routerSelector(routerTypeEnvoy, routerGatewayPublic)))
	require.Equal(t, "", servingRouter(routerGatewayPublic, map[string]string{"system": "convox", "service": "ingress-nginx", "extra": "x"}))
	require.Equal(t, "", servingRouter(routerGatewayPublic, nil))
	require.Equal(t, "", servingRouter(routerGatewayPublic, map[string]string{}))

	for router, want := range map[string][2]int32{routerTypeNginx: {80, 443}, routerTypeEnvoy: {10080, 10443}, routerTypeContour: {8080, 8443}} {
		http, https := routerTargetPorts(router)
		require.Equal(t, intstr.FromInt32(want[0]), http, router)
		require.Equal(t, intstr.FromInt32(want[1]), https, router)
	}
}
