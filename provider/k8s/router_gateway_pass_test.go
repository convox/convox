package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

var passTestNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

type passTestHarness struct {
	t        *testing.T
	p        *Provider
	kk       *fake.Clientset
	dc       *dynamicfake.FakeDynamicClient
	st       *routerGatewayState
	applies  []string
	applyErr error
	deletes  int
	probes   []gatewayProbe
	probeErr error
}

type passTestProber struct {
	h *passTestHarness
}

func (pr passTestProber) Probe(_ context.Context, probe gatewayProbe) error {
	pr.h.probes = append(pr.h.probes, probe)
	return pr.h.probeErr
}

type passTestProbeFunc func(context.Context, gatewayProbe) error

func (f passTestProbeFunc) Probe(ctx context.Context, probe gatewayProbe) error {
	return f(ctx, probe)
}

func passTestListKinds() map[schema.GroupVersionResource]string {
	listKinds := map[schema.GroupVersionResource]string{}
	for kind, gvr := range routerGatewayGVRs {
		listKinds[gvr] = kind + "List"
	}
	return listKinds
}

func newPassTestHarness(t *testing.T, typed ...runtime.Object) *passTestHarness {
	t.Helper()

	h := &passTestHarness{
		t:  t,
		kk: fake.NewSimpleClientset(typed...),
		dc: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), passTestListKinds()),
	}

	h.dc.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if !passTestDryRun(a) {
			return false, nil, nil
		}
		if o, ok := a.(interface{ GetObject() runtime.Object }); ok {
			return true, o.GetObject(), nil
		}
		return true, nil, nil
	})

	h.p = &Provider{Cluster: h.kk, DynamicClient: h.dc, Domain: "rack.test", Name: "rack", Namespace: "rack-system", Provider: "aws", RackName: "rack"}
	h.p.templater = templater.New(template.TemplatesFS)

	h.st = newRouterGatewayState(passTestNow.Add(-time.Hour))
	h.st.now = func() time.Time { return passTestNow }
	h.st.kubectlApply = func(_ context.Context, _ []byte, args ...string) error {
		h.applies = append(h.applies, strings.Join(args, " "))
		return h.applyErr
	}
	h.st.kubectlDelete = func(context.Context, []byte, ...string) error {
		h.deletes++
		return nil
	}
	h.st.prober = passTestProber{h: h}

	for kind, gvr := range routerGatewayGVRs {
		if kind != "GatewayClass" {
			h.st.stores[gvr] = cache.NewStore(cache.MetaNamespaceKeyFunc)
		}
	}
	h.st.ingresses = cache.NewStore(cache.MetaNamespaceKeyFunc)
	h.st.secrets = cache.NewStore(cache.MetaNamespaceKeyFunc)
	h.st.services = cache.NewStore(cache.MetaNamespaceKeyFunc)

	return h
}

func (h *passTestHarness) pass() error {
	h.t.Helper()
	return h.p.routerGatewayPass(context.Background(), h.st)
}

func (h *passTestHarness) add(objs ...runtime.Object) {
	h.t.Helper()
	for _, obj := range objs {
		require.NoError(h.t, h.kk.Tracker().Add(obj))
	}
}

func (h *passTestHarness) params(kv ...string) {
	h.t.Helper()

	cm := rsParamsConfigMap(kv...)
	cms := h.kk.CoreV1().ConfigMaps("rack-system")

	_, err := cms.Update(context.Background(), cm, am.UpdateOptions{})
	if ae.IsNotFound(err) {
		_, err = cms.Create(context.Background(), cm, am.CreateOptions{})
	}
	require.NoError(h.t, err)
}

func (h *passTestHarness) install(pullSecret bool, kv ...string) {
	h.t.Helper()

	hash, err := routerGatewayCurrentHash(routerGatewayManifestParams(rsParams(kv...), gatewayRack{Namespace: h.p.Namespace, Rack: h.p.Name, PullSecret: pullSecret}))
	require.NoError(h.t, err)

	d := passTestDeployment(routerGatewayDeployment, map[string]string{"system": "convox", "service": "envoy-gateway-controller"}, 2, 2)
	d.Annotations = map[string]string{routerGatewayManifestAnnotation: hash}

	h.add(d, passTestSecret(routerGatewayCertgenSecret), passTestSecret(routerDefaultCertSecret))
}

func (h *passTestHarness) ingress(ings ...*networkingv1.Ingress) {
	h.t.Helper()
	for _, ing := range ings {
		require.NoError(h.t, h.st.ingresses.Add(ing))
	}
}

func (h *passTestHarness) settle(unaccepted ...string) {
	h.t.Helper()

	for kind, gvr := range routerGatewayGVRs {
		if kind == "GatewayClass" {
			continue
		}

		list, err := h.dc.Resource(gvr).List(context.Background(), am.ListOptions{})
		require.NoError(h.t, err)

		store := cache.NewStore(cache.MetaNamespaceKeyFunc)
		for i := range list.Items {
			u := list.Items[i].DeepCopy()
			u.SetKind(kind)
			if !slices.Contains(unaccepted, kind+"/"+u.GetName()) {
				passTestAccept(kind, u)
			}
			require.NoError(h.t, store.Add(u))
		}

		h.st.stores[gvr] = store
	}

	h.st.routeChanged = map[string]time.Time{}
	h.kk.ClearActions()
	h.dc.ClearActions()
	h.applies = nil
	h.probes = nil
}

func (h *passTestHarness) service(name string) *corev1.Service {
	h.t.Helper()

	obj, err := h.kk.Tracker().Get(corev1.SchemeGroupVersion.WithResource("services"), "rack-system", name)
	require.NoError(h.t, err)

	svc, ok := obj.(*corev1.Service)
	require.True(h.t, ok)

	return svc
}

func (h *passTestHarness) status() (routerStatus, bool) {
	h.t.Helper()

	obj, err := h.kk.Tracker().Get(corev1.SchemeGroupVersion.WithResource("configmaps"), "rack-system", routerStatusConfigMap)
	if ae.IsNotFound(err) {
		return routerStatus{}, false
	}
	require.NoError(h.t, err)

	cm, ok := obj.(*corev1.ConfigMap)
	require.True(h.t, ok)

	var st routerStatus
	require.NoError(h.t, json.Unmarshal([]byte(cm.Data[routerStatusKey]), &st))

	return st, true
}

func (h *passTestHarness) patched() []string {
	out := []string{}
	for _, a := range rsActions(h.kk, "patch", "services") {
		out = append(out, applyActionName(a))
	}
	return out
}

func (h *passTestHarness) deleted() []string {
	out := []string{}
	for _, w := range append(passTestWrites(h.kk.Actions()), passTestWrites(h.dc.Actions())...) {
		if strings.HasPrefix(w, "delete ") {
			out = append(out, w)
		}
	}
	return out
}

func passTestDryRun(a k8stesting.Action) bool {
	switch a := a.(type) {
	case k8stesting.CreateActionImpl:
		return len(a.CreateOptions.DryRun) > 0
	case k8stesting.UpdateActionImpl:
		return len(a.UpdateOptions.DryRun) > 0
	}

	return false
}

func passTestDryRuns(actions []k8stesting.Action) []string {
	out := []string{}

	for _, a := range actions {
		if passTestDryRun(a) {
			out = append(out, fmt.Sprintf("%s %s %s/%s", a.GetVerb(), a.GetResource().Resource, a.GetNamespace(), applyActionName(a)))
		}
	}

	return out
}

func passTestWrites(actions []k8stesting.Action) []string {
	out := []string{}

	for _, a := range actions {
		if passTestDryRun(a) {
			continue
		}

		switch a.GetVerb() {
		case "create", "update", "patch", "delete", "deletecollection":
			out = append(out, fmt.Sprintf("%s %s %s/%s", a.GetVerb(), a.GetResource().Resource, a.GetNamespace(), applyActionName(a)))
		}
	}

	return out
}

func passTestAccept(kind string, u *unstructured.Unstructured) {
	cond := func(t string) interface{} {
		return map[string]interface{}{"type": t, "status": "True", "observedGeneration": u.GetGeneration()}
	}

	switch kind {
	case "HTTPRoute", "GRPCRoute":
		parents := []interface{}{}
		for range routerNestedMaps(u.Object, "spec", "parentRefs") {
			parents = append(parents, map[string]interface{}{"controllerName": routerGatewayControllerName, "conditions": []interface{}{cond("Accepted"), cond("ResolvedRefs")}})
		}
		u.Object["status"] = map[string]interface{}{"parents": parents}
	case "ListenerSet":
		listeners := []interface{}{}
		for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
			listeners = append(listeners, map[string]interface{}{"name": l["name"], "conditions": []interface{}{cond("Programmed")}})
		}
		u.Object["status"] = map[string]interface{}{"listeners": listeners}
	case "ClientTrafficPolicy", "BackendTrafficPolicy", "SecurityPolicy":
		u.Object["status"] = map[string]interface{}{"ancestors": []interface{}{
			map[string]interface{}{"controllerName": routerGatewayControllerName, "conditions": []interface{}{cond("Accepted")}},
		}}
	}
}

func passTestDeployment(name string, labels map[string]string, replicas, ready int32) *appsv1.Deployment {
	d := &appsv1.Deployment{
		ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-system"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Template: corev1.PodTemplateSpec{ObjectMeta: am.ObjectMeta{Labels: labels}},
		},
		Status: appsv1.DeploymentStatus{Replicas: replicas, ReadyReplicas: ready, AvailableReplicas: ready},
	}

	if ready > 0 {
		d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue}}
	}

	return d
}

func passTestNginx(gateway string, ready int32) *appsv1.Deployment {
	name := "ingress-nginx"
	if gateway == routerGatewayInternal {
		name = "ingress-nginx-internal"
	}

	return passTestDeployment(name, routerSelector(routerTypeNginx, gateway), 2, ready)
}

func passTestContour(gateway string, ready int32) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		ObjectMeta: am.ObjectMeta{Name: "envoy-" + gateway, Namespace: "rack-system"},
		Spec:       appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{ObjectMeta: am.ObjectMeta{Labels: routerSelector(routerTypeContour, gateway)}}},
		Status:     appsv1.DaemonSetStatus{NumberReady: ready},
	}
}

func passTestProxy(gateway, clusterIP string, replicas, ready int32) []runtime.Object {
	name := "envoy-rack-system-" + gateway + "-0a1b2c3d"
	labels := map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      gateway,
		"gateway.envoyproxy.io/owning-gateway-namespace": "rack-system",
	}

	d := passTestDeployment(name, routerSelector(routerTypeEnvoy, gateway), replicas, ready)
	d.Labels = labels

	svc := &corev1.Service{
		ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-system", Labels: labels},
		Spec:       corev1.ServiceSpec{ClusterIP: clusterIP},
	}

	return []runtime.Object{d, svc}
}

func passTestSecret(name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-system"}}
}

func passTestStatus(left time.Duration) *corev1.ConfigMap {
	at := passTestNow.Add(-left)
	data, _ := json.Marshal(routerStatus{LeftEnvoyAt: &at})

	return &corev1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"},
		Data:       map[string]string{routerStatusKey: string(data)},
	}
}

func passTestIngress(namespace, name, class, host string, annotations map[string]string) *networkingv1.Ingress {
	prefix := networkingv1.PathTypePrefix

	return &networkingv1.Ingress{
		ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name, ResourceVersion: "7", Annotations: annotations},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &class,
			Rules: []networkingv1.IngressRule{{
				Host: host,
				IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
					Path:     "/",
					PathType: &prefix,
					Backend:  networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "web", Port: networkingv1.ServiceBackendPort{Number: 3000}}},
				}}}},
			}},
		},
	}
}

func passTestReadyRack(t *testing.T, kv ...string) *passTestHarness {
	t.Helper()

	objs := []runtime.Object{rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2)}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)

	h := newPassTestHarness(t, objs...)
	h.params(kv...)
	h.install(false, kv...)

	return h
}

func passTestKeys(kv []string, key, value string) []string {
	out := []string{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i] != key {
			out = append(out, kv[i], kv[i+1])
		}
	}
	return append(out, key, value)
}

func TestRouterGatewayEnabled(t *testing.T) {
	for _, provider := range []string{"aws", "gcp", "azure", "do", "metal"} {
		require.True(t, routerGatewayEnabled(provider), provider)
	}

	require.False(t, routerGatewayEnabled("local"))
	require.False(t, routerGatewayEnabled(""))
}

func TestRouterGatewayPassPlainNginxWritesNothing(t *testing.T) {
	p, kk := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx), rsServicePtr("router-extra", routerTypeNginx))
	st := newRouterGatewayState(passTestNow)

	require.NoError(t, p.routerGatewayPass(context.Background(), st))

	verbs := []string{}
	for _, a := range kk.Actions() {
		verbs = append(verbs, a.GetVerb()+" "+a.GetResource().Resource)
	}
	require.Equal(t, []string{"get configmaps", "list services", "get deployments"}, verbs)

	require.Nil(t, st.ingresses)
	require.Nil(t, st.secrets)
	require.Nil(t, st.services)
	require.Empty(t, st.stores)
	require.Nil(t, st.stopInformers)
}

func TestRouterGatewayPassNeverOptedInCost(t *testing.T) {
	named := rsService("router", routerSelector(routerTypeNginx, routerGatewayPublic), intstr.FromString("http"), intstr.FromString("https"))

	tests := []struct {
		name string
		objs []runtime.Object
	}{
		{"nginx", []runtime.Object{rsParamsConfigMap("type", "nginx", "migration", "auto"), rsServicePtr("router", routerTypeNginx), rsServicePtr("router-extra", routerTypeNginx)}},
		{"params absent", []runtime.Object{rsServicePtr("router", routerTypeNginx)}},
		{"named target ports", []runtime.Object{rsParamsConfigMap("type", "nginx"), &named}},
		{"no router service", []runtime.Object{rsParamsConfigMap("type", "nginx")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, kk := rsSystemProvider(tt.objs...)
			st := newRouterGatewayState(passTestNow)

			out := captureStdout(t, func() {
				for i := 0; i < 3; i++ {
					p.routerGatewaySafePass(context.Background(), st)
				}
			})

			require.Empty(t, out)

			reads := []string{}
			for _, a := range kk.Actions() {
				reads = append(reads, a.GetVerb()+" "+a.GetResource().Resource)
			}
			require.Equal(t, slices.Repeat([]string{"get configmaps", "list services", "get deployments"}, 3), reads)

			require.Nil(t, st.ingresses)
			require.Empty(t, st.stores)
			require.Nil(t, st.stopInformers)
			require.Empty(t, st.synced)
		})
	}
}

func TestRouterGatewayPassPlainNginxStopsInformers(t *testing.T) {
	p, _ := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx))

	st := newRouterGatewayState(passTestNow)
	stopped := 0
	st.stopInformers = func() { stopped++ }
	st.ingresses = cache.NewStore(cache.MetaNamespaceKeyFunc)
	st.synced = []cache.InformerSynced{func() bool { return true }}

	require.NoError(t, p.routerGatewayPass(context.Background(), st))

	require.Equal(t, 1, stopped)
	require.Nil(t, st.stopInformers)
	require.Nil(t, st.ingresses)
	require.Empty(t, st.synced)
}

func TestRouterGatewayPassStopsAfterLeaderLoss(t *testing.T) {
	p, kk := rsSystemProvider(rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := p.routerGatewayPass(ctx, newRouterGatewayState(passTestNow))
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, kk.Actions())
}

func TestRouterGatewayPassNoWriteAfterLeaderLoss(t *testing.T) {
	cancelOn := func(h *passTestHarness, cancel context.CancelFunc, verb, resource, name string) {
		h.kk.PrependReactor(verb, resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
			if name == "" || applyActionName(a) == name {
				cancel()
			}
			return false, nil, nil
		})
	}

	tests := []struct {
		name   string
		setup  func(t *testing.T, cancel context.CancelFunc) *passTestHarness
		probes int
	}{
		{"go back", func(t *testing.T, cancel context.CancelFunc) *passTestHarness {
			h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2))
			cancelOn(h, cancel, "get", "configmaps", routerStatusConfigMap)
			return h
		}, 0},
		{"install", func(t *testing.T, cancel context.CancelFunc) *passTestHarness {
			h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2))
			cancelOn(h, cancel, "list", "daemonsets", "")
			return h
		}, 0},
		{"uninstall", func(t *testing.T, cancel context.CancelFunc) *passTestHarness {
			h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2), passTestStatus(time.Hour), passTestDeployment(routerGatewayDeployment, nil, 1, 1))
			cancelOn(h, cancel, "list", "daemonsets", "")
			return h
		}, 0},
		{"switch", func(t *testing.T, cancel context.CancelFunc) *passTestHarness {
			kv := []string{"type", "envoy-gateway"}

			h := passTestReadyRack(t, passTestKeys(kv, "migration", "hold")...)
			h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))
			require.NoError(t, h.pass())

			h.params(passTestKeys(kv, "migration", "auto")...)
			h.settle()

			h.st.prober = passTestProbeFunc(func(_ context.Context, probe gatewayProbe) error {
				h.probes = append(h.probes, probe)
				cancel()
				return nil
			})
			return h
		}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			h := tt.setup(t, cancel)

			err := h.p.routerGatewayPass(ctx, h.st)

			require.Empty(t, passTestWrites(h.kk.Actions()))
			require.Empty(t, passTestWrites(h.dc.Actions()))
			require.Empty(t, h.applies)
			require.Zero(t, h.deletes)
			require.Len(t, h.probes, tt.probes)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestRouterGatewayPassAbsentParams(t *testing.T) {
	t.Run("envoy moves to nginx", func(t *testing.T) {
		h := newPassTestHarness(t, rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2))

		require.NoError(t, h.pass())

		require.Equal(t, []string{"router"}, h.patched())
		svc := h.service("router")
		require.Equal(t, routerSelector(routerTypeNginx, routerGatewayPublic), svc.Spec.Selector)
		require.Equal(t, intstr.FromInt32(80), svc.Spec.Ports[0].TargetPort)
		require.Equal(t, intstr.FromInt32(443), svc.Spec.Ports[1].TargetPort)

		_, ok := h.status()
		require.False(t, ok)
		require.Empty(t, h.applies)
	})

	t.Run("contour is left", func(t *testing.T) {
		h := newPassTestHarness(t, rsServicePtr("router", routerTypeContour), passTestContour(routerGatewayPublic, 2), passTestNginx(routerGatewayPublic, 2))

		require.NoError(t, h.pass())

		require.Empty(t, h.patched())
		require.Empty(t, passTestWrites(h.kk.Actions()))
	})
}

func TestRouterGatewayPassContourToNginx(t *testing.T) {
	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "nginx"),
		rsServicePtr("router", routerTypeContour),
		passTestContour(routerGatewayPublic, 2),
		passTestNginx(routerGatewayPublic, 2),
	)

	require.NoError(t, h.pass())

	require.Equal(t, []string{"router"}, h.patched())
	svc := h.service("router")
	require.Equal(t, routerSelector(routerTypeNginx, routerGatewayPublic), svc.Spec.Selector)
	require.Equal(t, intstr.FromInt32(80), svc.Spec.Ports[0].TargetPort)
	require.Equal(t, intstr.FromInt32(443), svc.Spec.Ports[1].TargetPort)

	_, ok := h.status()
	require.False(t, ok)
	require.Equal(t, []string{"patch services rack-system/router"}, passTestWrites(h.kk.Actions()))
}

func TestRouterGatewayPassRepairsPorts(t *testing.T) {
	drifted := rsService("router", routerSelector(routerTypeNginx, routerGatewayPublic), intstr.FromInt32(10080), intstr.FromInt32(10443))

	h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), &drifted, passTestNginx(routerGatewayPublic, 2))

	require.NoError(t, h.pass())

	require.Equal(t, []string{"router"}, h.patched())
	svc := h.service("router")
	require.Equal(t, routerSelector(routerTypeNginx, routerGatewayPublic), svc.Spec.Selector)
	require.Equal(t, intstr.FromInt32(80), svc.Spec.Ports[0].TargetPort)
	require.Equal(t, intstr.FromInt32(443), svc.Spec.Ports[1].TargetPort)
}

func TestRouterGatewayPassInstallErrorReported(t *testing.T) {
	for _, migration := range []string{"auto", "hold"} {
		t.Run(migration, func(t *testing.T) {
			h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", migration), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2))
			h.applyErr = errors.New("error: unable to recognize \"STDIN\": no matches for kind\nsecond line")

			require.NoError(t, h.pass())

			st, ok := h.status()
			require.True(t, ok)
			require.Equal(t, `envoy-gateway install: error: unable to recognize "STDIN": no matches for kind`, st.Message)
			require.Empty(t, h.patched())
			require.Len(t, h.applies, 1)
			require.Empty(t, passTestWrites(h.dc.Actions()))
		})
	}
}

func TestRouterGatewayPassInstallErrorWhileServing(t *testing.T) {
	h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2))
	h.add(passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)
	h.applyErr = errors.New("The CustomResourceDefinition \"httproutes.gateway.networking.k8s.io\" is invalid")

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, `envoy-gateway install: The CustomResourceDefinition "httproutes.gateway.networking.k8s.io" is invalid`, st.Message)
	require.Contains(t, st.Gateways, "public")

	_, err := h.dc.Resource(routerGatewayGVRs["EnvoyProxy"]).Namespace("rack-system").Get(context.Background(), routerGatewayPublic, am.GetOptions{})
	require.NoError(t, err)

	require.Empty(t, h.patched())
	require.Equal(t, routerSelector(routerTypeEnvoy, routerGatewayPublic), h.service("router").Spec.Selector)
}

func TestRouterGatewayPassInstallErrorMovesNoOtherGateway(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "internal_router", "true", "migration", "auto"}

	objs := []runtime.Object{rsServicePtr("router", routerTypeEnvoy), rsServicePtr("router-internal", routerTypeNginx), passTestNginx(routerGatewayPublic, 2), passTestNginx(routerGatewayInternal, 2)}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)
	objs = append(objs, passTestProxy(routerGatewayInternal, "172.20.9.10", 2, 2)...)

	h := newPassTestHarness(t, objs...)
	h.params(kv...)
	h.install(false, kv...)

	require.NoError(t, h.pass())
	h.settle()

	mark := func(hash string) string {
		d, err := h.kk.AppsV1().Deployments("rack-system").Get(context.Background(), routerGatewayDeployment, am.GetOptions{})
		require.NoError(t, err)

		was := d.Annotations[routerGatewayManifestAnnotation]
		d.Annotations[routerGatewayManifestAnnotation] = hash

		_, err = h.kk.AppsV1().Deployments("rack-system").Update(context.Background(), d, am.UpdateOptions{})
		require.NoError(t, err)

		return was
	}

	current := mark("stale")
	h.applyErr = errors.New("crd gateways.gateway.networking.k8s.io is Gateway API v1.7.0, newer than v1.6.1")

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "envoy-gateway install: crd gateways.gateway.networking.k8s.io is Gateway API v1.7.0, newer than v1.6.1", st.Message)
	require.Empty(t, h.probes)
	require.Empty(t, h.patched())
	require.Equal(t, routerSelector(routerTypeNginx, routerGatewayInternal), h.service("router-internal").Spec.Selector)

	mark(current)
	h.applyErr = nil
	h.settle()

	require.NoError(t, h.pass())

	require.Equal(t, []gatewayProbe{{Address: "172.20.9.10:443", ServerName: "router-check.invalid", Internal: true}}, h.probes)
	require.Equal(t, []string{"router-internal"}, h.patched())
}

func TestRouterGatewayPassInstallErrorKeepsCounts(t *testing.T) {
	stored := routerStatus{
		Gateways: map[string]routerStatusGateway{"public": {RoutesReady: 2, RoutesTotal: 3, Blocked: 1}},
		Blocked:  []string{"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported"},
		Warnings: []string{"myapp/web: hostname web.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
	}

	data, err := json.Marshal(stored)
	require.NoError(t, err)

	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"),
		rsServicePtr("router", routerTypeNginx),
		passTestNginx(routerGatewayPublic, 2),
		&corev1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: "rack-system"}, Data: map[string]string{routerStatusKey: string(data)}},
	)
	h.applyErr = errors.New("crd gateways.gateway.networking.k8s.io is Gateway API v1.7.0, newer than v1.6.1")

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "envoy-gateway install: crd gateways.gateway.networking.k8s.io is Gateway API v1.7.0, newer than v1.6.1", st.Message)
	require.Equal(t, stored.Gateways, st.Gateways)
	require.Equal(t, stored.Blocked, st.Blocked)
	require.Equal(t, stored.Warnings, st.Warnings)
	require.Empty(t, h.patched())
	require.Empty(t, passTestWrites(h.dc.Actions()))
}

func TestRouterGatewayPassClockWriteFailureStopsPatch(t *testing.T) {
	h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2), passTestStatus(time.Hour))
	h.kk.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, ae.NewServiceUnavailable("etcd is down")
	})

	err := h.pass()
	require.Error(t, err)
	require.True(t, ae.IsServiceUnavailable(err), err.Error())

	require.Empty(t, h.patched())
	require.Equal(t, routerSelector(routerTypeEnvoy, routerGatewayPublic), h.service("router").Spec.Selector)

	st, ok := h.status()
	require.True(t, ok)
	require.NotNil(t, st.LeftEnvoyAt)
}

func TestRouterGatewayPassGoBackWhenApplyFails(t *testing.T) {
	failing := func(h *passTestHarness) {
		for _, verb := range []string{"create", "update"} {
			h.dc.PrependReactor(verb, "*", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, ae.NewServiceUnavailable("etcd is down")
			})
		}
	}

	wait := routerGatewaySyncWait
	routerGatewaySyncWait = 10 * time.Millisecond
	t.Cleanup(func() { routerGatewaySyncWait = wait })

	t.Run("router", func(t *testing.T) {
		h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2), passTestDeployment(routerGatewayDeployment, nil, 1, 1))
		failing(h)
		h.st.synced = []cache.InformerSynced{func() bool { return false }}

		require.NoError(t, h.pass())

		require.Equal(t, []string{"router"}, h.patched())
		require.Equal(t, routerSelector(routerTypeNginx, routerGatewayPublic), h.service("router").Spec.Selector)
	})

	t.Run("internal still on envoy, cache not synced", func(t *testing.T) {
		h := newPassTestHarness(t,
			rsParamsConfigMap("type", "nginx", "internal_router", "true"),
			rsServicePtr("router", routerTypeEnvoy),
			rsServicePtr("router-internal", routerTypeEnvoy),
			passTestNginx(routerGatewayPublic, 2),
			passTestNginx(routerGatewayInternal, 0),
			passTestDeployment(routerGatewayDeployment, nil, 1, 1),
		)
		failing(h)
		h.st.synced = []cache.InformerSynced{func() bool { return false }}

		require.NoError(t, h.pass())

		require.Equal(t, []string{"router"}, h.patched())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, "waiting for the cluster cache", st.Message)
	})

	t.Run("internal still on envoy, apply fails", func(t *testing.T) {
		h := newPassTestHarness(t,
			rsParamsConfigMap("type", "nginx", "internal_router", "true"),
			rsServicePtr("router", routerTypeEnvoy),
			rsServicePtr("router-internal", routerTypeEnvoy),
			passTestNginx(routerGatewayPublic, 2),
			passTestNginx(routerGatewayInternal, 0),
			passTestDeployment(routerGatewayDeployment, nil, 1, 1),
		)
		failing(h)

		order := []string{}
		h.kk.PrependReactor("patch", "services", func(a k8stesting.Action) (bool, runtime.Object, error) {
			order = append(order, "patch services/"+applyActionName(a))
			return false, nil, nil
		})
		h.dc.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
			switch a.GetVerb() {
			case "create", "update", "patch", "delete", "deletecollection":
				order = append(order, a.GetVerb()+" "+a.GetResource().Resource+"/"+applyActionName(a))
			}
			return false, nil, nil
		})

		require.NoError(t, h.pass())

		require.Equal(t, []string{"router"}, h.patched())
		require.Greater(t, len(order), 1, order)
		require.Equal(t, "patch services/router", order[0], order)

		st, ok := h.status()
		require.True(t, ok)
		require.True(t, strings.HasPrefix(st.Message, "envoy-gateway translate: "), st.Message)
		require.NotContains(t, st.Message, "\n")
	})
}

func TestRouterGatewayPassClearsDrainClock(t *testing.T) {
	h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2), passTestStatus(time.Hour))
	h.add(passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)
	h.install(false, "type", "envoy-gateway", "migration", "auto")

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Nil(t, st.LeftEnvoyAt)
	require.Empty(t, h.patched())
	require.Empty(t, h.deleted())
}

func TestRouterGatewayPassSecondGoBackWaitsForDrain(t *testing.T) {
	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "nginx"),
		rsServicePtr("router", routerTypeEnvoy),
		passTestNginx(routerGatewayPublic, 2),
		passTestStatus(time.Hour),
		passTestDeployment(routerGatewayDeployment, nil, 1, 1),
	)

	require.NoError(t, h.pass())

	require.Equal(t, []string{"router"}, h.patched())
	require.Empty(t, h.deleted())
	require.Zero(t, h.deletes)

	st, ok := h.status()
	require.True(t, ok)
	require.Nil(t, st.LeftEnvoyAt)

	require.NoError(t, h.pass())

	require.Empty(t, h.deleted())
	require.Zero(t, h.deletes)

	st, ok = h.status()
	require.True(t, ok)
	require.NotNil(t, st.LeftEnvoyAt)
	require.True(t, st.LeftEnvoyAt.Equal(passTestNow))
	require.Equal(t, "envoy-gateway uninstall pending", st.Message)
}

func TestRouterGatewayPassClockWrittenBeforePatch(t *testing.T) {
	h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeEnvoy), passTestNginx(routerGatewayPublic, 2), passTestStatus(time.Hour))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h.kk.PrependReactor("patch", "services", func(k8stesting.Action) (bool, runtime.Object, error) {
		cancel()
		return true, nil, errors.New("connection reset by peer")
	})

	require.Error(t, h.p.routerGatewayPass(ctx, h.st))

	st, ok := h.status()
	require.True(t, ok)
	require.Nil(t, st.LeftEnvoyAt)
}

func TestRouterGatewayPassInternalWaitsForItsNginx(t *testing.T) {
	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "nginx", "internal_router", "true"),
		rsServicePtr("router", routerTypeEnvoy),
		rsServicePtr("router-internal", routerTypeEnvoy),
		passTestNginx(routerGatewayPublic, 2),
		passTestNginx(routerGatewayInternal, 0),
	)
	h.add(passTestProxy(routerGatewayInternal, "172.20.9.10", 2, 2)...)

	require.NoError(t, h.pass())

	require.Equal(t, []string{"router"}, h.patched())
	require.Equal(t, routerSelector(routerTypeEnvoy, routerGatewayInternal), h.service("router-internal").Spec.Selector)
}

func TestRouterGatewayPassRackLabel(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "hold"}

	h := newPassTestHarness(t, rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2))
	h.p.Name = "rack1"
	h.p.RackName = "other"
	h.params(kv...)
	h.install(false, kv...)

	require.NoError(t, h.pass())
	require.Empty(t, h.applies)

	ep, err := h.dc.Resource(routerGatewayGVRs["EnvoyProxy"]).Namespace("rack-system").Get(context.Background(), routerGatewayPublic, am.GetOptions{})
	require.NoError(t, err)

	rack, _, err := unstructured.NestedString(ep.Object, "spec", "provider", "kubernetes", "envoyDeployment", "pod", "labels", "rack")
	require.NoError(t, err)
	require.Equal(t, "rack1", rack)

	_, found, err := unstructured.NestedSlice(ep.Object, "spec", "provider", "kubernetes", "envoyDeployment", "pod", "imagePullSecrets")
	require.NoError(t, err)
	require.False(t, found)
}

func TestRouterGatewayPassPullSecret(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "hold"}

	h := newPassTestHarness(t, rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2), passTestSecret("docker-hub-authentication"))
	h.params(kv...)
	h.install(true, kv...)

	require.NoError(t, h.pass())
	require.Empty(t, h.applies)

	ep, err := h.dc.Resource(routerGatewayGVRs["EnvoyProxy"]).Namespace("rack-system").Get(context.Background(), routerGatewayPublic, am.GetOptions{})
	require.NoError(t, err)

	secrets, found, err := unstructured.NestedSlice(ep.Object, "spec", "provider", "kubernetes", "envoyDeployment", "pod", "imagePullSecrets")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, []interface{}{map[string]interface{}{"name": "docker-hub-authentication"}}, secrets)
}

func TestRouterGatewayPassHoldCounts(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "hold"}

	h := passTestReadyRack(t, kv...)
	h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

	require.NoError(t, h.pass())
	h.settle()
	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, map[string]routerStatusGateway{"public": {RoutesReady: 2, RoutesTotal: 2}}, st.Gateways)
	require.Empty(t, st.Message)
	require.Empty(t, st.Blocked)
	require.Empty(t, h.patched())
	require.Empty(t, h.probes)
}

func TestRouterGatewayPassStatusLines(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "hold", "nginx_additional_config", "true"}

	h := passTestReadyRack(t, kv...)
	h.ingress(
		passTestIngress("rack-myapp", "web", "nginx", "web.example.com", map[string]string{"nginx.ingress.kubernetes.io/configuration-snippet": "more_set_headers x;"}),
		passTestIngress("rack-system", "api-ing-v1", "nginx", "api.rack.test", map[string]string{"nginx.ingress.kubernetes.io/auth-url": "http://auth"}),
		passTestIngress("rack-myapp", "private", "nginx-internal", "private.example.com", map[string]string{"nginx.ingress.kubernetes.io/auth-url": "http://auth"}),
	)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, []string{
		"myapp/web: annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
		"system/api-ing-v1: annotation nginx.ingress.kubernetes.io/auth-url is not supported",
		"rack: nginx_additional_config is not applied by envoy-gateway",
	}, st.Blocked)
	require.Equal(t, 3, st.Gateways["public"].Blocked)
	require.NotContains(t, st.Gateways, "internal")
	require.Empty(t, st.Message)

	for kind, gvr := range routerGatewayGVRs {
		list, err := h.dc.Resource(gvr).List(context.Background(), am.ListOptions{})
		require.NoError(t, err)
		for i := range list.Items {
			require.NotEqual(t, routerGatewayInternal, list.Items[i].GetLabels()[routerGatewayLabel], kind+" "+list.Items[i].GetName())
		}
	}
}

func TestRouterGatewayPassContestedHostnameOwner(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	h.ingress(
		passTestIngress("rack-app-a", "web", "nginx", "shop.example.com", nil),
		passTestIngress("rack-app-b", "web", "nginx", "shop.example.com", nil),
		passTestIngress("rack-app-c", "rack-web", "nginx", "rack-web.example.com", nil),
		passTestIngress("rack-app-d", "web", "nginx", "rack-web.example.com", nil),
	)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, []string{
		"app-b/web: hostname shop.example.com is served by app-a/web",
		"app-d/web: hostname rack-web.example.com is served by app-c/rack-web",
	}, st.Blocked)
}

func TestRouterGatewayPassSharedPathOwner(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "shop.example.com", nil)
	web.CreationTimestamp = am.NewTime(passTestNow.Add(-2 * time.Hour))
	api := passTestIngress("rack-myapp", "api", "nginx", "shop.example.com", nil)
	api.CreationTimestamp = am.NewTime(passTestNow.Add(-time.Hour))
	h.ingress(web, api)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, []string{"myapp/api: path / of shop.example.com is served by myapp/web"}, st.Warnings)
	require.Empty(t, st.Blocked)
}

func TestRouterGatewayPassNotAcceptedLines(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "auto"}

	condition := func(kind, status, reason, message string, generation int64) map[string]interface{} {
		return map[string]interface{}{"type": kind, "status": status, "reason": reason, "message": message, "observedGeneration": generation}
	}

	routeStatus := func(observed int64) map[string]interface{} {
		return map[string]interface{}{"parents": []interface{}{map[string]interface{}{
			"controllerName": routerGatewayControllerName,
			"conditions": []interface{}{
				condition("Accepted", "True", "Accepted", "Route is accepted", observed),
				condition("ResolvedRefs", "False", "BackendNotFound", "Service rack-myapp/web not found\nsecond line", observed),
			},
		}}}
	}

	setStatus := func(t *testing.T, h *passTestHarness, kind, name string, generation int64, status map[string]interface{}) {
		t.Helper()
		store := h.st.stores[routerGatewayGVRs[kind]]
		item, exists, err := store.GetByKey("rack-myapp/" + name)
		require.NoError(t, err)
		require.True(t, exists, name)
		u, ok := item.(*unstructured.Unstructured)
		require.True(t, ok)
		u = u.DeepCopy()
		u.SetGeneration(generation)
		u.Object["status"] = status
		require.NoError(t, store.Update(u))
	}

	setup := func(t *testing.T) *passTestHarness {
		h := passTestReadyRack(t, kv...)

		web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
		web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com"}, SecretName: "cert-web"}}
		h.ingress(web)
		require.NoError(t, h.st.secrets.Add(&corev1.Secret{
			ObjectMeta: am.ObjectMeta{Namespace: "rack-myapp", Name: "cert-web"},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{corev1.TLSCertKey: {}, corev1.TLSPrivateKeyKey: {}},
		}))

		require.NoError(t, h.pass())
		h.settle()

		return h
	}

	t.Run("route at the current generation", func(t *testing.T) {
		h := setup(t)
		setStatus(t, h, "HTTPRoute", "web-https", 2, routeStatus(2))

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"myapp/web: HTTPRoute web-https was not accepted: BackendNotFound: Service rack-myapp/web not found"}, st.Blocked)
		require.Equal(t, 1, st.Gateways["public"].Blocked)
		require.Equal(t, "1 route not accepted", st.Message)
		require.Empty(t, h.patched())
	})

	t.Run("route at an older generation", func(t *testing.T) {
		h := setup(t)
		setStatus(t, h, "HTTPRoute", "web-https", 2, routeStatus(1))

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Empty(t, st.Blocked)
		require.Zero(t, st.Gateways["public"].Blocked)
		require.Equal(t, "1 route not accepted", st.Message)
	})

	t.Run("listener not programmed", func(t *testing.T) {
		h := setup(t)
		name := listenerSetName(routerGatewayPublic, "web.example.com")
		setStatus(t, h, "ListenerSet", name, 1, map[string]interface{}{"listeners": []interface{}{map[string]interface{}{
			"name":       "https",
			"conditions": []interface{}{condition("Programmed", "False", "Invalid", "certificate is invalid", 1)},
		}}})

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"myapp/web: ListenerSet " + name + " was not accepted: Invalid: certificate is invalid"}, st.Blocked)
		require.Equal(t, 1, st.Gateways["public"].Blocked)
	})

	t.Run("listener certificate refused", func(t *testing.T) {
		h := setup(t)
		name := listenerSetName(routerGatewayPublic, "web.example.com")
		setStatus(t, h, "ListenerSet", name, 1, map[string]interface{}{"listeners": []interface{}{map[string]interface{}{
			"name": "https",
			"conditions": []interface{}{
				condition("Programmed", "False", "ListenersNotValid", "Listener is invalid, see other Conditions for details.", 1),
				condition("ResolvedRefs", "False", "InvalidCertificateRef", "No valid secrets exist: certificate refs 0: Secret rack-myapp/my-cert must be of type kubernetes.io/tls.\nsecond line", 1),
			},
		}}})

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"myapp/web: ListenerSet " + name + " was not accepted: InvalidCertificateRef: No valid secrets exist: certificate refs 0: Secret rack-myapp/my-cert must be of type kubernetes.io/tls."}, st.Blocked)
		require.Equal(t, 1, st.Gateways["public"].Blocked)
	})

	t.Run("rack object", func(t *testing.T) {
		h := setup(t)
		store := h.st.stores[routerGatewayGVRs["ClientTrafficPolicy"]]
		item, exists, err := store.GetByKey("rack-system/router")
		require.NoError(t, err)
		require.True(t, exists)
		u, ok := item.(*unstructured.Unstructured)
		require.True(t, ok)
		u = u.DeepCopy()
		u.Object["status"] = map[string]interface{}{"ancestors": []interface{}{map[string]interface{}{
			"controllerName": routerGatewayControllerName,
			"conditions":     []interface{}{condition("Accepted", "False", "Invalid", "tls ciphers are invalid", 0)},
		}}}
		require.NoError(t, store.Update(u))

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"rack: ClientTrafficPolicy router was not accepted: Invalid: tls ciphers are invalid"}, st.Blocked)
		require.Equal(t, 1, st.Gateways["public"].Blocked)
	})
}

func TestRouterGatewayPassNotReadyMessage(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "auto"}

	objs := []runtime.Object{rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2)}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 1)...)

	h := newPassTestHarness(t, objs...)
	h.params(kv...)
	h.install(false, kv...)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "proxies 1/2 ready", st.Message)
	require.Empty(t, h.patched())
	require.Empty(t, h.probes)
}

func TestRouterGatewayPassForceSwitches(t *testing.T) {
	tests := []struct {
		name       string
		extra      []string
		unaccepted []string
		reason     string
	}{
		{"blocked item", []string{"nginx_additional_config", "true"}, nil, "1 blocked item"},
		{"route not accepted", nil, []string{"HTTPRoute/web-http"}, "1 route not accepted"},
	}

	for _, tt := range tests {
		for _, migration := range []string{"force", "auto"} {
			t.Run(tt.name+" "+migration, func(t *testing.T) {
				kv := append([]string{"type", "envoy-gateway"}, tt.extra...)

				h := passTestReadyRack(t, passTestKeys(kv, "migration", "hold")...)
				h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

				require.NoError(t, h.pass())
				h.settle(tt.unaccepted...)

				h.params(passTestKeys(kv, "migration", migration)...)
				require.NoError(t, h.pass())

				st, ok := h.status()
				require.True(t, ok)

				if migration == "force" {
					require.Equal(t, []gatewayProbe{{Address: "172.20.9.9:443", ServerName: "api.rack.test"}}, h.probes)
					require.Equal(t, []string{"router"}, h.patched())
					require.Equal(t, routerSelector(routerTypeEnvoy, routerGatewayPublic), h.service("router").Spec.Selector)
					require.Empty(t, st.Message)
					return
				}

				require.Empty(t, h.probes)
				require.Empty(t, h.patched())
				require.Equal(t, tt.reason, st.Message)
			})
		}
	}
}

func TestRouterGatewayPassLiveRequest(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "proxy_protocol", "true"}

	h := passTestReadyRack(t, passTestKeys(kv, "migration", "hold")...)
	h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

	require.NoError(t, h.pass())
	h.settle()

	h.params(passTestKeys(kv, "migration", "auto")...)
	h.probeErr = errors.New("status 503")
	require.NoError(t, h.pass())

	require.Equal(t, []gatewayProbe{{Address: "172.20.9.9:443", ServerName: "api.rack.test", ProxyProtocol: true}}, h.probes)
	require.Empty(t, h.patched())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "live request failed: status 503", st.Message)

	h.probeErr = nil
	require.NoError(t, h.pass())
	require.Equal(t, []string{"router"}, h.patched())
}

func TestRouterGatewayPassLiveRequestNetworkError(t *testing.T) {
	kv := []string{"type", "envoy-gateway"}

	h := passTestReadyRack(t, passTestKeys(kv, "migration", "hold")...)
	h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

	require.NoError(t, h.pass())
	h.params(passTestKeys(kv, "migration", "auto")...)
	h.settle()

	errs := []error{}
	messages := []string{}

	out := captureStdout(t, func() {
		for _, port := range []int{51234, 51299} {
			h.probeErr = rsConnectionReset(port)
			errs = append(errs, h.pass())

			st, _ := h.status()
			messages = append(messages, st.Message)
		}
	})

	require.Equal(t, []error{nil, nil}, errs)
	require.Len(t, h.probes, 2)
	require.Empty(t, h.patched())

	want := "live request failed: read: connection reset by peer"
	require.Equal(t, []string{want, want}, messages)

	writes := []string{}
	for _, w := range passTestWrites(h.kk.Actions()) {
		if strings.Contains(w, " configmaps ") {
			writes = append(writes, w)
		}
	}
	require.Equal(t, []string{"update configmaps rack-system/router-status"}, writes)
	require.Equal(t, 1, strings.Count(out, "at=status"), out)
}

func TestRouterGatewayPassInternalLiveRequest(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "internal_router", "true", "proxy_protocol", "true"}

	objs := []runtime.Object{rsServicePtr("router", routerTypeEnvoy), rsServicePtr("router-internal", routerTypeNginx), passTestNginx(routerGatewayPublic, 2), passTestNginx(routerGatewayInternal, 2)}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)
	objs = append(objs, passTestProxy(routerGatewayInternal, "172.20.9.10", 2, 1)...)

	h := newPassTestHarness(t, objs...)
	h.params(passTestKeys(kv, "migration", "auto")...)
	h.install(false, kv...)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "internal: proxies 1/2 ready", st.Message)
	require.Empty(t, h.patched())

	h.settle()
	require.NoError(t, h.kk.Tracker().Update(appsv1.SchemeGroupVersion.WithResource("deployments"), passTestProxy(routerGatewayInternal, "172.20.9.10", 2, 2)[0], "rack-system"))

	require.NoError(t, h.pass())

	require.Equal(t, []gatewayProbe{{Address: "172.20.9.10:443", ServerName: "router-check.invalid", Internal: true}}, h.probes)
	require.Equal(t, []string{"router-internal"}, h.patched())
}

func TestRouterGatewayPassResumesHalfSwitched(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "auto"}

	objs := []runtime.Object{rsServicePtr("router", routerTypeEnvoy), rsServicePtr("router-extra", routerTypeNginx), passTestNginx(routerGatewayPublic, 2)}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 2, 2)...)

	h := newPassTestHarness(t, objs...)
	h.params(kv...)
	h.install(false, kv...)
	h.st.leaderSince = passTestNow

	require.NoError(t, h.pass())

	require.Equal(t, []string{"router-extra"}, h.patched())
	require.Equal(t, routerSelector(routerTypeEnvoy, routerGatewayPublic), h.service("router-extra").Spec.Selector)
	require.Empty(t, h.probes)
}

func TestRouterGatewayPassProxyMinAfterSwitch(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "auto", "replicas_min", "2", "replicas_max", "10"}

	minReplicas := func(h *passTestHarness) interface{} {
		u, err := h.dc.Resource(routerGatewayGVRs["EnvoyProxy"]).Namespace("rack-system").Get(context.Background(), routerGatewayPublic, am.GetOptions{})
		require.NoError(t, err)
		return rgAt(t, u, rgKube+"envoyHpa.minReplicas")
	}

	replicas := int32(6)
	nginx := passTestNginx(routerGatewayPublic, 6)
	nginx.Spec.Replicas = &replicas

	objs := []runtime.Object{rsServicePtr("router", routerTypeEnvoy), nginx}
	objs = append(objs, passTestProxy(routerGatewayPublic, "172.20.9.9", 6, 6)...)

	h := newPassTestHarness(t, objs...)
	h.params(kv...)
	h.install(false, kv...)
	h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

	require.NoError(t, h.pass())
	require.Empty(t, h.patched())
	require.Equal(t, int64(6), minReplicas(h))

	require.NoError(t, h.kk.Tracker().Delete(appsv1.SchemeGroupVersion.WithResource("deployments"), "rack-system", "ingress-nginx"))
	h.settle()

	require.NoError(t, h.pass())
	require.Equal(t, int64(2), minReplicas(h))
}

func TestRouterGatewayPassUninstallDoneLeavesNoStatus(t *testing.T) {
	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "nginx"),
		rsServicePtr("router", routerTypeNginx),
		passTestNginx(routerGatewayPublic, 2),
		passTestStatus(time.Hour),
		passTestDeployment(routerGatewayDeployment, nil, 1, 1),
	)

	require.NoError(t, h.pass())

	require.Equal(t, 1, h.deletes)
	_, ok := h.status()
	require.False(t, ok)
	require.Empty(t, rsActions(h.kk, "create", "configmaps"))
	require.Empty(t, rsActions(h.kk, "update", "configmaps"))
}

func TestRouterGatewayPassUninstallPendingMessage(t *testing.T) {
	h := newPassTestHarness(t,
		rsParamsConfigMap("type", "nginx"),
		rsServicePtr("router", routerTypeNginx),
		passTestNginx(routerGatewayPublic, 2),
		passTestStatus(time.Minute),
		passTestDeployment(routerGatewayDeployment, nil, 1, 1),
	)

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "envoy-gateway uninstall pending", st.Message)
	require.Empty(t, h.deleted())
	require.Zero(t, h.deletes)
}

func TestRouterGatewayPassUninstallErrorRetried(t *testing.T) {
	deployments := appsv1.SchemeGroupVersion.WithResource("deployments")

	tests := []struct {
		name    string
		message string
		fail    func(h *passTestHarness, failing *bool)
	}{
		{"kubectl delete", "envoy-gateway uninstall: serviceaccounts is forbidden", func(h *passTestHarness, failing *bool) {
			// kubectl goes on with the other objects after an error
			h.st.kubectlDelete = func(_ context.Context, data []byte, _ ...string) error {
				for _, o := range decodeManifestDocuments(h.t, data) {
					if o.GetKind() == "Deployment" {
						require.NoError(h.t, h.kk.Tracker().Delete(deployments, o.GetNamespace(), o.GetName()))
					}
				}
				if *failing {
					return errors.New("serviceaccounts is forbidden")
				}
				return nil
			}
		}},
		{"deployment delete", "envoy-gateway uninstall: etcd is not ready", func(h *passTestHarness, failing *bool) {
			h.kk.PrependReactor("delete", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
				return *failing, nil, ae.NewServiceUnavailable("etcd is not ready")
			})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newPassTestHarness(t,
				rsParamsConfigMap("type", "nginx"),
				rsServicePtr("router", routerTypeNginx),
				passTestNginx(routerGatewayPublic, 2),
				passTestStatus(time.Hour),
				passTestDeployment(routerGatewayDeployment, nil, 0, 0),
			)

			before, ok := h.status()
			require.True(t, ok)

			failing := true
			tt.fail(h, &failing)

			for i := range 3 {
				require.NoError(t, h.pass())

				st, ok := h.status()
				require.True(t, ok, "pass %d", i)
				require.Equal(t, tt.message, st.Message, "pass %d", i)
				require.Equal(t, before.LeftEnvoyAt, st.LeftEnvoyAt, "pass %d", i)

				_, err := h.kk.Tracker().Get(deployments, "rack-system", routerGatewayDeployment)
				require.NoError(t, err, "pass %d", i)
			}

			failing = false
			require.NoError(t, h.pass())

			_, ok = h.status()
			require.False(t, ok)

			_, err := h.kk.Tracker().Get(deployments, "rack-system", routerGatewayDeployment)
			require.True(t, ae.IsNotFound(err), "%v", err)
		})
	}
}

func TestRouterGatewayPassTranslatePanic(t *testing.T) {
	kv := []string{"type", "envoy-gateway", "migration", "auto"}

	h := passTestReadyRack(t, kv...)
	h.dc.PrependReactor("create", "envoyproxies", func(k8stesting.Action) (bool, runtime.Object, error) {
		panic("boom")
	})

	var err error
	out := captureStdout(t, func() { err = h.pass() })

	require.NoError(t, err)
	require.Contains(t, out, "ns=router_gateway at=panic")

	st, ok := h.status()
	require.True(t, ok)
	require.Equal(t, "envoy-gateway translate: boom", st.Message)
	require.Empty(t, h.patched())
	require.Empty(t, h.probes)
}

func TestRouterGatewaySafePassRecovers(t *testing.T) {
	h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2))
	h.st.kubectlApply = func(context.Context, []byte, ...string) error {
		panic("kubectl exploded")
	}

	out := captureStdout(t, func() {
		require.NotPanics(t, func() { h.p.routerGatewaySafePass(context.Background(), h.st) })
	})

	require.Contains(t, out, "ns=router_gateway at=panic")
	require.Contains(t, out, "kubectl exploded")
}

func TestRouterGatewayRunLoop(t *testing.T) {
	recordPasses := func(kk *fake.Clientset, mu *sync.Mutex, times *[]time.Time) {
		kk.PrependReactor("get", "configmaps", func(a k8stesting.Action) (bool, runtime.Object, error) {
			if applyActionName(a) == routerParamsConfigMap {
				mu.Lock()
				*times = append(*times, time.Now())
				mu.Unlock()
			}
			return false, nil, nil
		})
	}

	t.Run("a panic does not stop later passes", func(t *testing.T) {
		p, kk := rsSystemProvider(rsParamsConfigMap("type", "nginx"))

		var calls atomic.Int32
		kk.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
			if calls.Add(1) == 1 {
				panic("first pass")
			}
			return false, nil, nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		out := captureStdout(t, func() {
			go func() {
				defer close(done)
				p.routerGatewayRun(ctx, newRouterGatewayState(time.Now()), 20*time.Millisecond, time.Millisecond)
			}()

			require.Eventually(t, func() bool { return calls.Load() >= 3 }, 5*time.Second, 10*time.Millisecond)
			cancel()
			<-done
		})

		require.Contains(t, out, "ns=router_gateway at=panic")
	})

	t.Run("waits for the tick a wake or the end", func(t *testing.T) {
		p, kk := rsSystemProvider(rsParamsConfigMap("type", "nginx"))

		var mu sync.Mutex
		times := []time.Time{}
		recordPasses(kk, &mu, &times)

		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			return len(times)
		}

		st := newRouterGatewayState(time.Now())
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		gap := 60 * time.Millisecond

		go func() {
			defer close(done)
			p.routerGatewayRun(ctx, st, time.Hour, gap)
		}()

		require.Eventually(t, func() bool { return count() == 1 }, time.Second, 5*time.Millisecond)
		time.Sleep(200 * time.Millisecond)
		require.Equal(t, 1, count())

		deadline := time.Now().Add(400 * time.Millisecond)
		for time.Now().Before(deadline) {
			select {
			case st.wake <- struct{}{}:
			default:
			}
			time.Sleep(2 * time.Millisecond)
		}

		cancel()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("loop did not stop")
		}

		mu.Lock()
		defer mu.Unlock()

		require.GreaterOrEqual(t, len(times), 4)
		require.LessOrEqual(t, len(times), 1+int(400*time.Millisecond/gap)+1)
		for i := 1; i < len(times); i++ {
			require.GreaterOrEqual(t, times[i].Sub(times[i-1]), gap)
		}
	})

	t.Run("tick", func(t *testing.T) {
		p, kk := rsSystemProvider(rsParamsConfigMap("type", "nginx"))

		var mu sync.Mutex
		times := []time.Time{}
		recordPasses(kk, &mu, &times)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		go func() {
			defer close(done)
			p.routerGatewayRun(ctx, newRouterGatewayState(time.Now()), 30*time.Millisecond, time.Millisecond)
		}()

		require.Eventually(t, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(times) >= 4
		}, 5*time.Second, 5*time.Millisecond)

		cancel()
		<-done
	})

	t.Run("ends with the leader context", func(t *testing.T) {
		p, _ := rsSystemProvider(rsParamsConfigMap("type", "nginx"))

		st := newRouterGatewayState(time.Now())
		stopped := 0
		st.stopInformers = func() { stopped++ }
		st.ingresses = cache.NewStore(cache.MetaNamespaceKeyFunc)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		p.routerGatewayRun(ctx, st, time.Hour, time.Hour)

		require.Equal(t, 1, stopped)
		require.Nil(t, st.ingresses)
	})
}

func passTestWoken(st *routerGatewayState) bool {
	select {
	case <-st.wake:
		return true
	default:
		return false
	}
}

func passTestDrainWake(st *routerGatewayState) {
	for i := 0; i < 10 && passTestWoken(st); i++ {
		time.Sleep(time.Millisecond)
	}
}

func passTestCreateIngress(t *testing.T, kk *fake.Clientset, name string) {
	t.Helper()
	_, err := kk.NetworkingV1().Ingresses("rack-myapp").Create(context.Background(), passTestIngress("rack-myapp", name, "nginx", name+".example.com", nil), am.CreateOptions{})
	require.NoError(t, err)
}

func TestRouterGatewayInformers(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Name: "cert-web", Namespace: "rack-myapp"},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: []byte("cert"), corev1.TLSPrivateKeyKey: []byte("key")},
	}
	external := &corev1.Service{
		ObjectMeta: am.ObjectMeta{Name: "ext", Namespace: "rack-myapp"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "backend.example.com"},
	}

	p, kk := rsSystemProvider(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil), secret, external)
	st := newRouterGatewayState(time.Now())

	leader, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	require.True(t, p.routerGatewayInformers(leader, st))
	require.NotNil(t, st.ingresses)
	require.NotNil(t, st.secrets)
	require.NotNil(t, st.services)
	require.NotNil(t, st.stopInformers)
	require.Len(t, st.synced, 3)
	require.Empty(t, st.stores)

	_, exists, err := st.ingresses.GetByKey("rack-myapp/web")
	require.NoError(t, err)
	require.True(t, exists)

	item, exists, err := st.secrets.GetByKey("rack-myapp/cert-web")
	require.NoError(t, err)
	require.True(t, exists)
	stored, ok := item.(*corev1.Secret)
	require.True(t, ok)
	require.Equal(t, 2, len(stored.Data))
	for k, v := range stored.Data {
		require.Zero(t, len(v), k)
	}

	_, exists, err = st.services.GetByKey("rack-myapp/ext")
	require.NoError(t, err)
	require.True(t, exists)

	ingresses := st.ingresses
	passTestDrainWake(st)

	passTestCreateIngress(t, kk, "api")
	require.Eventually(t, func() bool {
		_, exists, _ := ingresses.GetByKey("rack-myapp/api")
		return exists
	}, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return passTestWoken(st) }, 5*time.Second, 10*time.Millisecond)

	require.True(t, p.routerGatewayInformers(leader, st))
	require.Len(t, st.synced, 3)

	cancel()
	time.Sleep(200 * time.Millisecond)
	passTestDrainWake(st)

	passTestCreateIngress(t, kk, "late")
	require.Never(t, func() bool { return passTestWoken(st) }, 300*time.Millisecond, 20*time.Millisecond)
	_, exists, err = ingresses.GetByKey("rack-myapp/late")
	require.NoError(t, err)
	require.False(t, exists)

	routerGatewayStopInformers(st)
	require.Nil(t, st.ingresses)

	again, cancelAgain := context.WithCancel(context.Background())
	t.Cleanup(cancelAgain)

	require.True(t, p.routerGatewayInformers(again, st))
	_, exists, err = st.ingresses.GetByKey("rack-myapp/late")
	require.NoError(t, err)
	require.True(t, exists)

	routerGatewayStopInformers(st)
	require.Nil(t, st.ingresses)
	require.Nil(t, st.stopInformers)

	time.Sleep(200 * time.Millisecond)
	passTestDrainWake(st)

	passTestCreateIngress(t, kk, "later")
	require.Never(t, func() bool { return passTestWoken(st) }, 300*time.Millisecond, 20*time.Millisecond)
}

func TestRouterGatewayDynamicInformers(t *testing.T) {
	labeled := applyTestRoute("HTTPRoute", "rack-myapp", "web-https", "rack-myapp/web", applyTestGatewayParent("https"))
	unlabeled := applyTestRoute("HTTPRoute", "rack-myapp", "mine", "", applyTestGatewayParent("https"))
	unlabeled.SetLabels(nil)

	p, kk := rsSystemProvider()
	p.DynamicClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), passTestListKinds(), labeled, unlabeled)

	disco, ok := kk.Discovery().(*fakediscovery.FakeDiscovery)
	require.True(t, ok)
	disco.Resources = []*am.APIResourceList{{
		GroupVersion: "gateway.networking.k8s.io/v1",
		APIResources: []am.APIResource{{Name: "httproutes"}, {Name: "gatewayclasses"}},
	}}

	st := newRouterGatewayState(time.Now())
	st.ingresses = cache.NewStore(cache.MetaNamespaceKeyFunc)
	st.secrets = cache.NewStore(cache.MetaNamespaceKeyFunc)
	st.services = cache.NewStore(cache.MetaNamespaceKeyFunc)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	require.True(t, p.routerGatewayInformers(ctx, st))

	routes := st.stores[routerGatewayGVRs["HTTPRoute"]]
	require.NotNil(t, routes)
	require.Len(t, st.stores, 1)
	require.Len(t, st.synced, 1)

	_, exists, err := routes.GetByKey("rack-myapp/web-https")
	require.NoError(t, err)
	require.True(t, exists)
	_, exists, err = routes.GetByKey("rack-myapp/mine")
	require.NoError(t, err)
	require.False(t, exists)

	disco.Resources = append(disco.Resources, &am.APIResourceList{
		GroupVersion: "gateway.envoyproxy.io/v1alpha1",
		APIResources: []am.APIResource{{Name: "envoyproxies"}, {Name: "backends"}},
	})

	require.True(t, p.routerGatewayInformers(ctx, st))
	require.Len(t, st.stores, 3)
	require.Len(t, st.synced, 3)
	require.Same(t, routes, st.stores[routerGatewayGVRs["HTTPRoute"]])
	require.NotNil(t, st.stores[routerGatewayGVRs["EnvoyProxy"]])
	require.NotNil(t, st.stores[routerGatewayGVRs["Backend"]])
	require.Nil(t, st.stores[routerGatewayGVRs["GatewayClass"]])

	routerGatewayStopInformers(st)
	require.Empty(t, st.stores)
}
