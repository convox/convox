package k8s

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

var uninstallTestNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

type uninstallHarness struct {
	t         *testing.T
	p         *Provider
	kk        *fake.Clientset
	dc        *dynamicfake.FakeDynamicClient
	st        *routerGatewayState
	log       []string
	deleted   [][]byte
	args      [][]string
	deleteErr error
	stopped   int
}

func newUninstallHarness(t *testing.T, typed []runtime.Object, dynamic ...*unstructured.Unstructured) *uninstallHarness {
	t.Helper()

	listKinds := map[schema.GroupVersionResource]string{}
	for kind, gvr := range routerGatewayGVRs {
		listKinds[gvr] = kind + "List"
	}

	h := &uninstallHarness{
		t:  t,
		kk: fake.NewSimpleClientset(typed...),
		dc: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds),
	}

	for _, u := range dynamic {
		gvr, ok := routerGatewayGVRs[u.GetKind()]
		if !ok {
			gvr = routerGatewayCRDGVRs[u.GetKind()]
		}
		require.NoError(t, h.dc.Tracker().Create(gvr, u, u.GetNamespace()))
	}

	h.p = &Provider{Cluster: h.kk, DynamicClient: h.dc, Name: "rack1", Namespace: "rack-ns", Provider: "aws"}
	h.p.templater = templater.New(template.TemplatesFS)

	h.st = newRouterGatewayState(uninstallTestNow.Add(-2 * time.Hour))
	h.st.now = func() time.Time { return uninstallTestNow }
	h.st.kubectlApply = func(context.Context, []byte, ...string) error {
		t.Fatal("unexpected kubectl apply")
		return nil
	}
	h.st.kubectlDelete = func(_ context.Context, data []byte, args ...string) error {
		h.log = append(h.log, "kubectl delete")
		h.deleted = append(h.deleted, data)
		h.args = append(h.args, args)
		return h.deleteErr
	}
	h.st.stopInformers = func() { h.stopped++ }

	record := func(a k8stesting.Action) (bool, runtime.Object, error) {
		h.log = append(h.log, fmt.Sprintf("delete %s %s/%s", a.GetResource().Resource, a.GetNamespace(), applyActionName(a)))
		return false, nil, nil
	}
	h.kk.PrependReactor("delete", "*", record)
	h.dc.PrependReactor("delete", "*", record)

	return h
}

func (h *uninstallHarness) step(status *routerStatus, servingEnvoy bool) (bool, error) {
	return h.p.routerGatewayUninstallStep(context.Background(), h.st, status, servingEnvoy, uninstallTestNow)
}

func (h *uninstallHarness) take() []string {
	out := h.log
	h.log = nil
	return out
}

func (h *uninstallHarness) writes() []string {
	out := []string{}

	for _, a := range append(h.kk.Actions(), h.dc.Actions()...) {
		switch a.GetVerb() {
		case "create", "update", "patch", "delete", "deletecollection":
			out = append(out, fmt.Sprintf("%s %s %s/%s", a.GetVerb(), a.GetResource().Resource, a.GetNamespace(), applyActionName(a)))
		}
	}

	return out
}

func uninstallTestStatus(left time.Duration) *routerStatus {
	at := uninstallTestNow.Add(-left)
	return &routerStatus{LeftEnvoyAt: &at, Message: "drain"}
}

func uninstallTestTyped(withInstall bool) []runtime.Object {
	objs := []runtime.Object{
		&appsv1.Deployment{ObjectMeta: am.ObjectMeta{Name: "envoy-gateway", Namespace: "rack-ns"}},
		&appsv1.Deployment{ObjectMeta: am.ObjectMeta{Name: "ingress-nginx", Namespace: "rack-ns"}},
		&corev1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: "router-status", Namespace: "rack-ns"}, Data: map[string]string{"status": "{}"}},
		&corev1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: "router-params", Namespace: "rack-ns"}, Data: map[string]string{"type": "nginx"}},
		&corev1.Secret{ObjectMeta: am.ObjectMeta{Name: "router-default-cert", Namespace: "rack-ns"}},
		&corev1.Pod{ObjectMeta: am.ObjectMeta{Name: "ingress-nginx-abc", Namespace: "rack-ns", Labels: map[string]string{"system": "convox", "service": "ingress-nginx"}}},
	}

	if withInstall {
		for _, name := range []string{"envoy", "envoy-gateway", "envoy-rate-limit", "envoy-oidc-hmac"} {
			objs = append(objs, &corev1.Secret{ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-ns"}})
		}
		objs = append(objs,
			&coordinationv1.Lease{ObjectMeta: am.ObjectMeta{Name: "5b9825d2.gateway.envoyproxy.io", Namespace: "rack-ns"}},
			&corev1.Pod{ObjectMeta: am.ObjectMeta{Name: "envoy-router-abc", Namespace: "rack-ns", Labels: map[string]string{
				"app.kubernetes.io/managed-by": "envoy-gateway", "app.kubernetes.io/component": "proxy",
			}}},
		)
	}

	return objs
}

func uninstallTestObjects() []*unstructured.Unstructured {
	base, _, _ := gatewayBaseObjects(routerParams{Present: true, Type: routerTypeEnvoy, InternalRouter: true, ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"})

	foreign := applyTestRoute("HTTPRoute", "rack-app", "mine", "", applyTestGatewayParent("https"))
	foreign.SetLabels(nil)

	return append(base,
		applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", []interface{}{applyTestListenerSetParent("host-a")}, applyTestBackendRef("web-3000-https")),
		applyTestRoute("GRPCRoute", "rack-app", "rpc-https", "rack-app/rpc", applyTestGatewayParent("https")),
		applyTestListenerSet("rack-app", "host-a", "rack-app/web", "a.example.com"),
		applyTestObject("Backend", "rack-app", "web-3000-https", "rack-app/web", map[string]interface{}{"type": "KubernetesService"}),
		applyTestPolicy("BackendTrafficPolicy", "rack-app", "web-https", "rack-app/web"),
		applyTestPolicy("SecurityPolicy", "rack-app", "web-https", "rack-app/web"),
		foreign,
	)
}

func uninstallTestCRDs() []*unstructured.Unstructured {
	_, metas, err := embeddedRouterGatewayCRDs()
	if err != nil {
		panic(err)
	}

	out := []*unstructured.Unstructured{}
	for _, m := range metas {
		out = append(out, installTestBundleObject(m, true))
	}

	return out
}

func TestRouterGatewayUninstallNeverWhileServing(t *testing.T) {
	h := newUninstallHarness(t, uninstallTestTyped(true), uninstallTestObjects()...)

	for i := 0; i < 3; i++ {
		done, err := h.step(uninstallTestStatus(time.Hour), true)
		require.NoError(t, err)
		require.False(t, done)
	}

	done, err := h.step(&routerStatus{}, false)
	require.NoError(t, err)
	require.False(t, done)

	require.Empty(t, h.writes())
	require.Empty(t, h.take())
	require.Empty(t, h.deleted)
	require.Zero(t, h.stopped)
}

func TestRouterGatewayUninstallWaitsForDrain(t *testing.T) {
	h := newUninstallHarness(t, uninstallTestTyped(true), uninstallTestObjects()...)

	done, err := h.step(uninstallTestStatus(15*time.Minute-time.Second), false)
	require.NoError(t, err)
	require.False(t, done)
	require.Empty(t, h.writes())
	require.Empty(t, h.kk.Actions())
	require.Empty(t, h.dc.Actions())

	done, err = h.step(uninstallTestStatus(15*time.Minute), false)
	require.NoError(t, err)
	require.False(t, done)

	require.Equal(t, []string{
		"delete httproutes rack-app/web-https",
		"delete grpcroutes rack-app/rpc-https",
		"delete listenersets rack-app/host-a",
		"delete backends rack-app/web-3000-https",
		"delete backendtrafficpolicies rack-app/web-https",
		"delete securitypolicies rack-app/web-https",
	}, h.take())

	for _, name := range []string{routerGatewayPublic, routerGatewayInternal} {
		_, err := h.dc.Tracker().Get(routerGatewayGVRs["Gateway"], "rack-ns", name)
		require.NoError(t, err)
	}

	_, err = h.dc.Tracker().Get(routerGatewayGVRs["HTTPRoute"], "rack-app", "mine")
	require.NoError(t, err)
}

func TestRouterGatewayUninstallOrder(t *testing.T) {
	h := newUninstallHarness(t, uninstallTestTyped(true), append(uninstallTestObjects(), uninstallTestCRDs()...)...)
	status := uninstallTestStatus(time.Hour)

	h.st.translated = map[string]string{"rack-app/web": "5"}
	h.st.ingresses = cache.NewStore(cache.MetaNamespaceKeyFunc)
	h.st.stores[routerGatewayGVRs["HTTPRoute"]] = cache.NewStore(cache.MetaNamespaceKeyFunc)
	h.st.synced = []cache.InformerSynced{func() bool { return true }}

	steps := [][]string{
		{
			"delete httproutes rack-app/web-https",
			"delete grpcroutes rack-app/rpc-https",
			"delete listenersets rack-app/host-a",
			"delete backends rack-app/web-3000-https",
			"delete backendtrafficpolicies rack-app/web-https",
			"delete securitypolicies rack-app/web-https",
		},
		{
			"delete gateways rack-ns/router",
			"delete gateways rack-ns/router-internal",
		},
		nil,
	}

	for i, want := range steps {
		done, err := h.step(status, false)
		require.NoError(t, err, "call %d", i)
		require.False(t, done, "call %d", i)
		require.Equal(t, want, h.take(), "call %d", i)
	}

	done, err := h.step(status, false)
	require.NoError(t, err)
	require.False(t, done)
	require.Empty(t, h.take(), "a proxy pod is still running")

	require.NoError(t, h.kk.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), "rack-ns", "envoy-router-abc"))

	done, err = h.step(status, false)
	require.NoError(t, err)
	require.False(t, done)
	require.Equal(t, []string{
		"delete gatewayclasses /convox",
		"delete envoyproxies rack-ns/router",
		"delete envoyproxies rack-ns/router-internal",
		"delete clienttrafficpolicies rack-ns/router",
		"delete clienttrafficpolicies rack-ns/router-http",
		"delete clienttrafficpolicies rack-ns/router-internal",
		"delete clienttrafficpolicies rack-ns/router-internal-http",
	}, h.take())
	require.Zero(t, h.stopped)

	done, err = h.step(status, false)
	require.NoError(t, err)
	require.True(t, done)
	require.Equal(t, []string{
		"delete secrets rack-ns/envoy",
		"delete secrets rack-ns/envoy-gateway",
		"delete secrets rack-ns/envoy-rate-limit",
		"delete secrets rack-ns/envoy-oidc-hmac",
		"delete leases rack-ns/5b9825d2.gateway.envoyproxy.io",
		"kubectl delete",
		"delete deployments rack-ns/envoy-gateway",
		"delete configmaps rack-ns/router-status",
	}, h.take())

	require.Len(t, h.deleted, 1)
	require.Equal(t, []string{"--ignore-not-found", "--wait=false"}, h.args[0])

	objs := decodeManifestDocuments(t, h.deleted[0])
	require.Len(t, objs, 16)
	for _, o := range objs {
		require.NotEqual(t, "Deployment", o.GetKind(), o.GetName())
	}

	require.Equal(t, 1, h.stopped)
	require.Nil(t, h.st.stopInformers)
	require.Nil(t, h.st.ingresses)
	require.Empty(t, h.st.stores)
	require.Empty(t, h.st.synced)
	require.Empty(t, h.st.translated)
	require.Equal(t, routerStatus{}, *status)

	for _, name := range []string{"router-default-cert"} {
		_, err := h.kk.CoreV1().Secrets("rack-ns").Get(context.Background(), name, am.GetOptions{})
		require.NoError(t, err, name)
	}

	_, err = h.kk.CoreV1().ConfigMaps("rack-ns").Get(context.Background(), "router-params", am.GetOptions{})
	require.NoError(t, err)

	_, err = h.dc.Tracker().Get(routerGatewayGVRs["HTTPRoute"], "rack-app", "mine")
	require.NoError(t, err)

	for _, m := range uninstallTestCRDs() {
		_, err := h.dc.Tracker().Get(routerGatewayCRDGVRs[m.GetKind()], "", m.GetName())
		require.NoError(t, err, m.GetName())
	}

	for _, w := range h.writes() {
		require.NotContains(t, w, "customresourcedefinitions")
		require.NotContains(t, w, "validatingadmissionpolic")
	}
}

func TestRouterGatewayUninstallLeaseAfterController(t *testing.T) {
	labels := map[string]string{"control-plane": "envoy-gateway", "app.kubernetes.io/name": "gateway-helm", "app.kubernetes.io/instance": "convox"}
	controller := &corev1.Pod{ObjectMeta: am.ObjectMeta{Name: "envoy-gateway-abc", Namespace: "rack-ns", Labels: labels}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}
	evicted := &corev1.Pod{ObjectMeta: am.ObjectMeta{Name: "envoy-gateway-old", Namespace: "rack-ns", Labels: labels}, Status: corev1.PodStatus{Phase: corev1.PodFailed}}

	typed := slices.DeleteFunc(uninstallTestTyped(true), func(o runtime.Object) bool {
		pod, ok := o.(*corev1.Pod)
		return ok && pod.Name == "envoy-router-abc"
	})

	h := newUninstallHarness(t, append(typed, controller, evicted))
	status := uninstallTestStatus(time.Hour)

	for i := 0; i < 2; i++ {
		done, err := h.step(status, false)
		require.NoError(t, err, "call %d", i)
		require.False(t, done, "call %d", i)
		require.Empty(t, h.take(), "call %d: the controller pod is still running", i)
	}

	d, err := h.kk.AppsV1().Deployments("rack-ns").Get(context.Background(), routerGatewayDeployment, am.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, d.Spec.Replicas)
	require.Zero(t, *d.Spec.Replicas)

	_, err = h.kk.CoordinationV1().Leases("rack-ns").Get(context.Background(), routerGatewayControllerLease, am.GetOptions{})
	require.NoError(t, err)
	require.Empty(t, h.deleted)
	require.Zero(t, h.stopped)

	require.NoError(t, h.kk.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), "rack-ns", "envoy-gateway-abc"))

	done, err := h.step(status, false)
	require.NoError(t, err)
	require.True(t, done)
	require.Equal(t, []string{
		"delete secrets rack-ns/envoy",
		"delete secrets rack-ns/envoy-gateway",
		"delete secrets rack-ns/envoy-rate-limit",
		"delete secrets rack-ns/envoy-oidc-hmac",
		"delete leases rack-ns/5b9825d2.gateway.envoyproxy.io",
		"kubectl delete",
		"delete deployments rack-ns/envoy-gateway",
		"delete configmaps rack-ns/router-status",
	}, h.take())
	require.Equal(t, 1, h.stopped)
}

func TestRouterGatewayUninstallProxyBudgets(t *testing.T) {
	budget := func(name, service string) *policyv1.PodDisruptionBudget {
		return &policyv1.PodDisruptionBudget{ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-ns", Labels: map[string]string{"system": "convox", "service": service}}}
	}

	h := newUninstallHarness(t, append(uninstallTestTyped(false),
		budget("envoy-rack-ns-router-e04b8a6f", envoyProxyService(routerGatewayPublic)),
		budget("envoy-rack-ns-router-internal-581506f6", envoyProxyService(routerGatewayInternal)),
		budget("ingress-nginx", "ingress-nginx"),
	))
	h.deleteErr = errors.New("exit status 1")

	_, err := h.step(uninstallTestStatus(time.Hour), false)
	require.EqualError(t, err, "exit status 1")

	list, err := h.kk.PolicyV1().PodDisruptionBudgets("rack-ns").List(context.Background(), am.ListOptions{})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.Equal(t, "ingress-nginx", list.Items[0].Name)
}

func TestRouterGatewayUninstallErrorLeavesNoManifestHash(t *testing.T) {
	typed := uninstallTestTyped(false)
	d, ok := typed[0].(*appsv1.Deployment)
	require.True(t, ok)
	d.Annotations = map[string]string{routerGatewayManifestAnnotation: "hash", "example.com/note": "kept"}

	h := newUninstallHarness(t, typed)
	h.deleteErr = errors.New("exit status 1")

	_, err := h.step(uninstallTestStatus(time.Hour), false)
	require.EqualError(t, err, "exit status 1")

	d, err = h.kk.AppsV1().Deployments("rack-ns").Get(context.Background(), routerGatewayDeployment, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"example.com/note": "kept"}, d.Annotations)
	require.NotNil(t, d.Spec.Replicas)
	require.Zero(t, *d.Spec.Replicas)
}

func TestRouterGatewayUninstallAfterFailedInstall(t *testing.T) {
	run := func(t *testing.T, h *uninstallHarness) {
		t.Helper()

		status := uninstallTestStatus(time.Hour)

		done := false
		for i := 0; i < 5 && !done; i++ {
			var err error
			done, err = h.step(status, false)
			require.NoError(t, err, "call %d", i)
		}

		require.True(t, done)
		require.Len(t, h.deleted, 1)
		require.Equal(t, 1, h.stopped)

		_, err := h.kk.CoreV1().ConfigMaps("rack-ns").Get(context.Background(), "router-status", am.GetOptions{})
		require.True(t, ae.IsNotFound(err), "%v", err)

		_, err = h.kk.CoreV1().Secrets("rack-ns").Get(context.Background(), "router-default-cert", am.GetOptions{})
		require.NoError(t, err)
	}

	t.Run("crds present", func(t *testing.T) {
		run(t, newUninstallHarness(t, uninstallTestTyped(false), uninstallTestCRDs()...))
	})

	t.Run("crds never applied", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(false))

		for _, gvr := range routerGatewayGVRs {
			gr := gvr.GroupResource()
			h.dc.PrependReactor("list", gvr.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, ae.NewNotFound(gr, "")
			})
			h.dc.PrependReactor("get", gvr.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, ae.NewNotFound(gr, "")
			})
		}

		run(t, h)
	})
}

func TestRouterGatewayUninstallUnlabeledClass(t *testing.T) {
	class := gatewayObject(gatewayAPIVersion, "GatewayClass", "", routerGatewayClassName, routerGatewayPublic, "", map[string]interface{}{"controllerName": "example.com/other-controller"})
	class.SetLabels(map[string]string{"example.com/owner": "platform"})

	proxy := envoyProxyObject(&routerParams{ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"}, routerGatewayPublic)

	h := newUninstallHarness(t, uninstallTestTyped(false), class, proxy)
	status := uninstallTestStatus(time.Hour)

	done := false
	for i := 0; i < 5 && !done; i++ {
		var err error
		done, err = h.step(status, false)
		require.NoError(t, err, "call %d", i)
	}

	require.True(t, done)
	require.Len(t, h.deleted, 1)
	require.Equal(t, 1, h.stopped)
	require.Contains(t, h.log, "delete envoyproxies rack-ns/router")
	require.NotContains(t, h.log, "delete gatewayclasses /convox")

	got, err := h.dc.Tracker().Get(routerGatewayGVRs["GatewayClass"], "", routerGatewayClassName)
	require.NoError(t, err)

	u, ok := got.(*unstructured.Unstructured)
	require.True(t, ok)
	require.Equal(t, map[string]string{"example.com/owner": "platform"}, u.GetLabels())
	require.Nil(t, u.GetDeletionTimestamp())
}

func TestRouterGatewayUninstallWaitsForFinalizers(t *testing.T) {
	class := gatewayObject(gatewayAPIVersion, "GatewayClass", "", routerGatewayClassName, routerGatewayPublic, "", map[string]interface{}{"controllerName": routerGatewayControllerName})
	deleting := am.NewTime(uninstallTestNow.Add(-time.Minute))
	class.SetDeletionTimestamp(&deleting)
	class.SetFinalizers([]string{"gateway-exists-finalizer.gateway.networking.k8s.io"})

	gateway := gatewayResource(gatewayRack{Namespace: "rack-ns"}, routerGatewayPublic)
	gateway.SetDeletionTimestamp(&deleting)
	gateway.SetFinalizers([]string{"example.com/finalizer"})

	t.Run("gateway", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(false), gateway)

		for i := 0; i < 2; i++ {
			done, err := h.step(uninstallTestStatus(time.Hour), false)
			require.NoError(t, err)
			require.False(t, done)
		}

		require.Empty(t, h.take())
		require.Empty(t, h.deleted)
	})

	t.Run("gateway class", func(t *testing.T) {
		proxy := envoyProxyObject(&routerParams{ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"}, routerGatewayPublic)
		h := newUninstallHarness(t, uninstallTestTyped(false), class, proxy)

		done, err := h.step(uninstallTestStatus(time.Hour), false)
		require.NoError(t, err)
		require.False(t, done)
		require.Equal(t, []string{"delete envoyproxies rack-ns/router"}, h.take())

		done, err = h.step(uninstallTestStatus(time.Hour), false)
		require.NoError(t, err)
		require.False(t, done)
		require.Empty(t, h.take())
		require.Empty(t, h.deleted)
		require.Zero(t, h.stopped)
	})
}

func TestRouterGatewayUninstallErrors(t *testing.T) {
	t.Run("list error", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(true), uninstallTestObjects()...)
		unavailable := ae.NewServiceUnavailable("etcd is not ready")
		h.dc.PrependReactor("list", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, unavailable
		})

		done, err := h.step(uninstallTestStatus(time.Hour), false)
		require.ErrorIs(t, err, unavailable)
		require.False(t, done)
		require.Empty(t, h.take())
	})

	t.Run("delete error", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(true), uninstallTestObjects()...)
		h.dc.PrependReactor("delete", "gateways", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, ae.NewTimeoutError("slow", 1)
		})

		_, err := h.step(uninstallTestStatus(time.Hour), false)
		require.NoError(t, err)
		h.take()

		done, err := h.step(uninstallTestStatus(time.Hour), false)
		require.Error(t, err)
		require.True(t, ae.IsTimeout(err), "%v", err)
		require.False(t, done)
	})

	t.Run("kubectl delete error", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(false))
		h.deleteErr = errors.New("exit status 1")

		done, err := h.step(uninstallTestStatus(time.Hour), false)
		require.EqualError(t, err, "exit status 1")
		require.False(t, done)
		require.Zero(t, h.stopped)
		require.Len(t, h.deleted, 1)
	})

	t.Run("leader lost", func(t *testing.T) {
		h := newUninstallHarness(t, uninstallTestTyped(true), uninstallTestObjects()...)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		done, err := h.p.routerGatewayUninstallStep(ctx, h.st, uninstallTestStatus(time.Hour), false, uninstallTestNow)
		require.ErrorIs(t, err, context.Canceled)
		require.False(t, done)
		require.Empty(t, h.kk.Actions())
		require.Empty(t, h.dc.Actions())
		require.Empty(t, h.deleted)
	})
}
