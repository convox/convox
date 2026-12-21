package k8s

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

var applyTestNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

type applyHarness struct {
	t  *testing.T
	p  *Provider
	kk *fake.Clientset
	dc *dynamicfake.FakeDynamicClient
	st *routerGatewayState
}

func newApplyHarness(t *testing.T, typed ...runtime.Object) *applyHarness {
	t.Helper()

	listKinds := map[schema.GroupVersionResource]string{}
	for kind, gvr := range routerGatewayGVRs {
		listKinds[gvr] = kind + "List"
	}

	h := &applyHarness{
		t:  t,
		kk: fake.NewSimpleClientset(typed...),
		dc: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds),
	}

	h.p = &Provider{Cluster: h.kk, DynamicClient: h.dc, Name: "rack1", Namespace: "rack-ns", Provider: "aws"}

	h.st = newRouterGatewayState(applyTestNow.Add(-time.Hour))
	h.st.now = func() time.Time { return applyTestNow }

	for kind, gvr := range routerGatewayGVRs {
		if kind != "GatewayClass" {
			h.st.stores[gvr] = cache.NewStore(cache.MetaNamespaceKeyFunc)
		}
	}

	return h
}

func applyTestObject(kind, namespace, name, ingress string, spec map[string]interface{}) *unstructured.Unstructured {
	return gatewayObject(routerGatewayGVRs[kind].GroupVersion().String(), kind, namespace, name, routerGatewayPublic, ingress, spec)
}

func applyTestRoute(kind, namespace, name, ingress string, parents []interface{}, backends ...interface{}) *unstructured.Unstructured {
	rule := map[string]interface{}{}
	if len(backends) > 0 {
		rule["backendRefs"] = backends
	} else {
		rule["backendRefs"] = []interface{}{map[string]interface{}{"name": "web", "port": int64(3000)}}
	}

	return applyTestObject(kind, namespace, name, ingress, map[string]interface{}{
		"parentRefs": parents,
		"hostnames":  []interface{}{"web.example.com"},
		"rules":      []interface{}{rule},
	})
}

func applyTestGatewayParent(section string) []interface{} {
	return []interface{}{map[string]interface{}{
		"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": routerGatewayPublic, "namespace": "rack-ns", "sectionName": section,
	}}
}

func applyTestListenerSetParent(name string) map[string]interface{} {
	return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": name, "sectionName": "https"}
}

func applyTestBackendRef(name string) map[string]interface{} {
	return map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": name}
}

func applyTestListenerSet(namespace, name, ingress, hostname string) *unstructured.Unstructured {
	return applyTestObject("ListenerSet", namespace, name, ingress, map[string]interface{}{
		"parentRef": map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": routerGatewayPublic, "namespace": "rack-ns"},
		"listeners": []interface{}{map[string]interface{}{
			"name": "https", "hostname": hostname, "port": int64(443), "protocol": "HTTPS",
			"tls": map[string]interface{}{"mode": "Terminate", "certificateRefs": []interface{}{map[string]interface{}{"kind": "Secret", "name": "cert-web"}}},
		}},
	})
}

func applyTestPolicy(kind, namespace, name, ingress string) *unstructured.Unstructured {
	return applyTestObject(kind, namespace, name, ingress, map[string]interface{}{
		"targetRefs": []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name}},
	})
}

func (h *applyHarness) store(u *unstructured.Unstructured, hash, rv string) *unstructured.Unstructured {
	h.t.Helper()

	s := u.DeepCopy()

	if hash != "" {
		annotations := s.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[routerGatewayHashAnnotation] = hash
		s.SetAnnotations(annotations)
	}

	s.SetResourceVersion(rv)

	gvr := routerGatewayGVRs[s.GetKind()]
	require.NoError(h.t, h.dc.Tracker().Create(gvr, s, s.GetNamespace()))

	if store := h.st.stores[gvr]; store != nil {
		require.NoError(h.t, store.Add(s))
	}

	return s
}

func (h *applyHarness) resync(kind string) {
	h.t.Helper()

	gvr := routerGatewayGVRs[kind]
	store := cache.NewStore(cache.MetaNamespaceKeyFunc)

	list, err := h.dc.Resource(gvr).List(context.Background(), am.ListOptions{LabelSelector: routerGatewayLabel})
	require.NoError(h.t, err)

	for i := range list.Items {
		require.NoError(h.t, store.Add(&list.Items[i]))
	}

	h.st.stores[gvr] = store
}

func (h *applyHarness) stored(kind, namespace, name string) (*unstructured.Unstructured, error) {
	obj, err := h.dc.Tracker().Get(routerGatewayGVRs[kind], namespace, name)
	if err != nil {
		return nil, err
	}

	u, ok := obj.(*unstructured.Unstructured)
	require.True(h.t, ok)

	return u, nil
}

func (h *applyHarness) actions(verbs ...string) []string {
	out := []string{}

	for _, a := range h.dc.Actions() {
		if len(verbs) > 0 && !slices.Contains(verbs, a.GetVerb()) {
			continue
		}
		out = append(out, fmt.Sprintf("%s %s %s/%s", a.GetVerb(), a.GetResource().Resource, a.GetNamespace(), applyActionName(a)))
	}

	return out
}

func (h *applyHarness) refuse(verb, resource string, refused func(namespace, name string) error) {
	h.dc.PrependReactor(verb, resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
		if err := refused(a.GetNamespace(), applyActionName(a)); err != nil {
			return true, nil, err
		}
		return false, nil, nil
	})
}

func applyActionName(a k8stesting.Action) string {
	if n, ok := a.(interface{ GetName() string }); ok {
		return n.GetName()
	}

	if o, ok := a.(interface{ GetObject() runtime.Object }); ok {
		if m, err := meta.Accessor(o.GetObject()); err == nil {
			return m.GetName()
		}
	}

	return ""
}

func applyTestInvalid(kind, name string) error {
	return ae.NewInvalid(schema.GroupKind{Group: routerGatewayGVRs[kind].Group, Kind: kind}, name, field.ErrorList{
		field.Invalid(field.NewPath("spec", "hostnames").Index(0), "1.2.3.4", "must be a hostname"),
	})
}

func applyTestForbidden(kind, name string) error {
	return ae.NewForbidden(routerGatewayGVRs[kind].GroupResource(), name, errors.New("denied by admission policy"))
}

func TestRouterGatewayGVRs(t *testing.T) {
	gw := func(r string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: r}
	}
	eg := func(r string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: r}
	}

	require.Equal(t, map[string]schema.GroupVersionResource{
		"GatewayClass":         gw("gatewayclasses"),
		"Gateway":              gw("gateways"),
		"ListenerSet":          gw("listenersets"),
		"HTTPRoute":            gw("httproutes"),
		"GRPCRoute":            gw("grpcroutes"),
		"EnvoyProxy":           eg("envoyproxies"),
		"ClientTrafficPolicy":  eg("clienttrafficpolicies"),
		"BackendTrafficPolicy": eg("backendtrafficpolicies"),
		"SecurityPolicy":       eg("securitypolicies"),
		"Backend":              eg("backends"),
		"ReferenceGrant":       gw("referencegrants"),
	}, routerGatewayGVRs)

	ranks := map[string]int{
		"EnvoyProxy": 0, "GatewayClass": 1, "ReferenceGrant": 1, "Gateway": 2, "ClientTrafficPolicy": 3,
		"BackendTrafficPolicy": 4, "SecurityPolicy": 4, "Backend": 4, "ListenerSet": 5, "HTTPRoute": 6, "GRPCRoute": 6,
	}
	for kind, rank := range ranks {
		require.Equal(t, rank, routerGatewayRank(kind), kind)
	}

	objects, _, _ := gatewayBaseObjects(routerParams{Present: true, Type: routerTypeEnvoy, InternalRouter: true, ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"})

	for _, fixture := range []string{"acme", "api", "contested", "externalname", "registry", "tls", "unsupported"} {
		ings, env := rgFixture(t, fixture)
		objects = append(objects, translateIngresses(ings, env).Objects...)
	}

	grpc := applyTestIngress("rack-app", "rpc", "nginx")
	grpc.Annotations = map[string]string{nginxAnnotationPrefix + "backend-protocol": "GRPC"}
	grpc.Spec.Rules = []networkingv1.IngressRule{{
		Host: "rpc.example.com",
		IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
			Path:    "/",
			Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "rpc", Port: networkingv1.ServiceBackendPort{Number: 5000}}},
		}}}},
	}}
	objects = append(objects, translateIngresses([]*networkingv1.Ingress{grpc}, gatewayEnv{RackNamespace: "rack-ns"}).Objects...)

	shared := sharedTestIngress("rack-app", "multi", 1, "multi", "a.example.com", "b.example.com")
	objects = append(objects, translateIngresses([]*networkingv1.Ingress{shared}, sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
		"rack-app/multi": {cert: sharedTestCert("fp-multi", "a.example.com", "b.example.com"), typed: true},
	})).Objects...)

	kinds := map[string]bool{}
	for _, o := range objects {
		gvr, ok := routerGatewayGVRs[o.GetKind()]
		require.True(t, ok, o.GetKind())
		require.Equal(t, gvr.GroupVersion().String(), o.GetAPIVersion(), o.GetKind())
		kinds[o.GetKind()] = true
	}

	for kind := range routerGatewayGVRs {
		require.True(t, kinds[kind], "no %s emitted", kind)
	}
}

func TestRouterGatewayObjectHash(t *testing.T) {
	base := applyTestListenerSet("rack-app", "host-a", "rack-app/web", "a.example.com")
	hash := routerGatewayObjectHash(base)

	require.Len(t, hash, 64)
	require.Equal(t, hash, routerGatewayObjectHash(base.DeepCopy()))

	annotated := base.DeepCopy()
	annotated.SetAnnotations(map[string]string{routerIngressAnnotation: "rack-app/web", routerGatewayHashAnnotation: "old"})
	annotated.SetResourceVersion("9")
	annotated.Object["status"] = map[string]interface{}{"listeners": []interface{}{}}
	require.Equal(t, hash, routerGatewayObjectHash(annotated))

	spec := base.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(spec.Object, "b.example.com", "spec", "parentRef", "name"))
	require.NotEqual(t, hash, routerGatewayObjectHash(spec))

	labels := base.DeepCopy()
	labels.SetLabels(map[string]string{routerGatewayLabel: routerGatewayInternal})
	require.NotEqual(t, hash, routerGatewayObjectHash(labels))

	annotations := base.DeepCopy()
	annotations.SetAnnotations(map[string]string{routerIngressAnnotation: "rack-app/other"})
	require.NotEqual(t, hash, routerGatewayObjectHash(annotations))
}

func TestRouterGatewayApplyOrder(t *testing.T) {
	h := newApplyHarness(t)

	desired := []*unstructured.Unstructured{
		applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", []interface{}{applyTestListenerSetParent("host-a")}, applyTestBackendRef("web-3000-https")),
		applyTestListenerSet("rack-app", "host-a", "rack-app/web", "a.example.com"),
		applyTestPolicy("BackendTrafficPolicy", "rack-app", "web-https", "rack-app/web"),
		applyTestRoute("GRPCRoute", "rack-app", "rpc-https", "rack-app/rpc", applyTestGatewayParent("https")),
		applyTestObject("Backend", "rack-app", "web-3000-https", "rack-app/web", map[string]interface{}{"type": "KubernetesService"}),
		applyTestPolicy("SecurityPolicy", "rack-app", "web-https", "rack-app/web"),
	}

	rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, map[string]string{"rack-app/web": "1", "rack-app/rpc": "2"})
	require.NoError(t, err)
	require.Empty(t, rejected)

	require.Equal(t, []string{
		"create backendtrafficpolicies rack-app/web-https",
		"create backends rack-app/web-3000-https",
		"create securitypolicies rack-app/web-https",
		"create listenersets rack-app/host-a",
		"create httproutes rack-app/web-https",
		"create grpcroutes rack-app/rpc-https",
	}, h.actions("create", "update", "delete"))

	ls, err := h.stored("ListenerSet", "rack-app", "host-a")
	require.NoError(t, err)
	require.Equal(t, routerGatewayObjectHash(desired[1]), ls.GetAnnotations()[routerGatewayHashAnnotation])
	require.Equal(t, "rack-app/web", ls.GetAnnotations()[routerIngressAnnotation])

	require.NotContains(t, desired[1].GetAnnotations(), routerGatewayHashAnnotation)
}

func TestRouterGatewayApplyInPlace(t *testing.T) {
	desired := applyTestListenerSet("rack-app", "host-a", "rack-app/web", "a.example.com")
	observed := map[string]string{"rack-app/web": "1"}

	t.Run("changed", func(t *testing.T) {
		h := newApplyHarness(t)

		old := applyTestListenerSet("rack-app", "host-a", "rack-app/web", "old.example.com")
		old.SetLabels(map[string]string{routerGatewayLabel: routerGatewayPublic, "team": "web"})
		old.SetAnnotations(map[string]string{routerIngressAnnotation: "rack-app/web", "note": "kept"})
		old.SetFinalizers([]string{"example.com/finalizer"})
		h.store(old, "old-hash", "7")

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{desired}, observed)
		require.NoError(t, err)
		require.Empty(t, rejected)

		require.Equal(t, []string{"update listenersets rack-app/host-a"}, h.actions("create", "update", "delete"))

		updates := []*unstructured.Unstructured{}
		for _, a := range h.dc.Actions() {
			if ua, ok := a.(k8stesting.UpdateAction); ok {
				u, ok := ua.GetObject().(*unstructured.Unstructured)
				require.True(t, ok)
				updates = append(updates, u)
			}
		}
		require.Len(t, updates, 1)

		u := updates[0]
		require.Equal(t, "7", u.GetResourceVersion())
		require.Equal(t, []string{"example.com/finalizer"}, u.GetFinalizers())
		require.Equal(t, map[string]string{routerGatewayLabel: routerGatewayPublic, "team": "web"}, u.GetLabels())
		require.Equal(t, map[string]string{
			routerIngressAnnotation:     "rack-app/web",
			"note":                      "kept",
			routerGatewayHashAnnotation: routerGatewayObjectHash(desired),
		}, u.GetAnnotations())

		listeners := routerNestedMaps(u.Object, "spec", "listeners")
		require.Len(t, listeners, 1)
		require.Equal(t, "a.example.com", listeners[0]["hostname"])

		require.Equal(t, observed, h.st.translated)
	})

	t.Run("same hash with server defaults", func(t *testing.T) {
		h := newApplyHarness(t)

		defaulted := desired.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(defaulted.Object, "Same", "spec", "parentRef", "allowedRoutes"))
		h.store(defaulted, routerGatewayObjectHash(desired), "7")

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{desired}, observed)
		require.NoError(t, err)
		require.Empty(t, rejected)
		require.Empty(t, h.actions("create", "update", "delete", "patch"))
	})

	t.Run("update refused", func(t *testing.T) {
		h := newApplyHarness(t)

		h.store(applyTestListenerSet("rack-app", "host-a", "rack-app/web", "old.example.com"), "old-hash", "7")
		h.refuse("update", "listenersets", func(string, string) error { return applyTestInvalid("ListenerSet", "host-a") })

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{desired}, observed)
		require.NoError(t, err)
		require.Equal(t, []string{"update listenersets rack-app/host-a"}, h.actions("create", "update", "delete"))
		require.Len(t, rejected["rack-app/web"], 1)
		require.True(t, strings.HasPrefix(rejected["rack-app/web"][0], "ListenerSet host-a was rejected: "), rejected["rack-app/web"][0])
	})

	t.Run("update error is retried", func(t *testing.T) {
		h := newApplyHarness(t)
		h.st.translated = map[string]string{"rack-app/web": "0"}

		h.store(applyTestListenerSet("rack-app", "host-a", "rack-app/web", "old.example.com"), "old-hash", "7")
		h.refuse("update", "listenersets", func(string, string) error {
			return ae.NewConflict(routerGatewayGVRs["ListenerSet"].GroupResource(), "host-a", errors.New("modified"))
		})

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{desired}, observed)
		require.True(t, ae.IsConflict(err), "%v", err)
		require.Empty(t, rejected)
		require.Equal(t, []string{"update listenersets rack-app/host-a"}, h.actions("create", "update", "delete"))
		require.Equal(t, map[string]string{"rack-app/web": "0"}, h.st.translated)
	})

	t.Run("create races the cache", func(t *testing.T) {
		h := newApplyHarness(t)

		s := desired.DeepCopy()
		s.SetAnnotations(map[string]string{routerIngressAnnotation: "rack-app/web", routerGatewayHashAnnotation: routerGatewayObjectHash(desired)})
		require.NoError(t, h.dc.Tracker().Create(routerGatewayGVRs["ListenerSet"], s, "rack-app"))

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{desired}, observed)
		require.NoError(t, err)
		require.Empty(t, rejected)
		require.Equal(t, []string{"create listenersets rack-app/host-a"}, h.actions("create", "update", "delete"))
		require.Equal(t, observed, h.st.translated)
	})

	for _, cached := range []bool{true, false} {
		t.Run(fmt.Sprintf("unlabeled object of the same name, cached %t", cached), func(t *testing.T) {
			h := newApplyHarness(t)

			gvr := routerGatewayGVRs["HTTPRoute"]
			if !cached {
				delete(h.st.stores, gvr)
			}

			route := applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https"))

			mine := route.DeepCopy()
			mine.SetLabels(map[string]string{"team": "mine"})
			mine.SetAnnotations(nil)
			require.NoError(t, h.dc.Tracker().Create(gvr, mine, "rack-app"))

			rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{route}, map[string]string{"rack-app/web": "1"})
			require.NoError(t, err)
			require.Len(t, rejected["rack-app/web"], 1)
			require.True(t, strings.HasPrefix(rejected["rack-app/web"][0], "HTTPRoute web-https was rejected: "), rejected["rack-app/web"][0])
			require.Contains(t, rejected["rack-app/web"][0], "already exists")
			require.Empty(t, h.actions("update", "delete"))

			if cached {
				h.resync("HTTPRoute")
			}

			_, err = h.p.routerGatewayApply(context.Background(), h.st, nil, map[string]string{})
			require.NoError(t, err)
			require.Empty(t, h.actions("update", "delete"))

			s, err := h.stored("HTTPRoute", "rack-app", "web-https")
			require.NoError(t, err)
			require.Equal(t, map[string]string{"team": "mine"}, s.GetLabels())
			require.Empty(t, s.GetAnnotations())
		})
	}
}

func TestRouterGatewayApplyDeletesByLabel(t *testing.T) {
	h := newApplyHarness(t)

	kept := applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https"))
	h.store(kept, routerGatewayObjectHash(kept), "3")

	h.store(applyTestRoute("HTTPRoute", "rack-app", "old-https", "rack-app/old", applyTestGatewayParent("https")), "x", "4")

	unlabeled := applyTestRoute("HTTPRoute", "rack-app", "mine", "", applyTestGatewayParent("https"))
	unlabeled.SetLabels(nil)
	h.store(unlabeled, "", "5")

	internal := gatewayResource(gatewayRack{Namespace: "rack-ns"}, routerGatewayInternal)
	h.store(internal, "x", "6")

	for _, o := range clientTrafficPolicies(&routerParams{}, gatewayRack{Namespace: "rack-ns"}, routerGatewayInternal) {
		h.store(o, "x", "7")
	}
	h.store(envoyProxyObject(&routerParams{ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"}, routerGatewayInternal), "x", "8")

	rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{kept}, map[string]string{"rack-app/web": "1"})
	require.NoError(t, err)
	require.Empty(t, rejected)

	require.Equal(t, []string{"delete httproutes rack-app/old-https"}, h.actions("create", "update", "delete"))

	for _, kind := range []string{"Gateway", "EnvoyProxy", "ClientTrafficPolicy"} {
		_, err := h.stored(kind, "rack-ns", routerGatewayInternal)
		require.NoError(t, err, kind)
	}

	_, err = h.stored("HTTPRoute", "rack-app", "mine")
	require.NoError(t, err)
}

func applyTestRejectedSetup(t *testing.T, refused func(kind, name string) error) (*applyHarness, []*unstructured.Unstructured, map[string]string) {
	t.Helper()

	h := newApplyHarness(t)

	h.store(applyTestRoute("HTTPRoute", "rack-b", "old-https", "rack-b/old", applyTestGatewayParent("https")), "x", "3")
	h.store(applyTestRoute("HTTPRoute", "rack-a", "web-http", "rack-a/web", applyTestGatewayParent("http")), "x", "4")

	h.refuse("create", "httproutes", func(namespace, name string) error {
		if namespace == "rack-a" {
			return refused("HTTPRoute", name)
		}
		return nil
	})
	h.refuse("create", "backendtrafficpolicies", func(string, string) error {
		return refused("BackendTrafficPolicy", "rack-wide")
	})

	desired := []*unstructured.Unstructured{
		applyTestRoute("HTTPRoute", "rack-a", "web-https", "rack-a/web", applyTestGatewayParent("https")),
		applyTestRoute("HTTPRoute", "rack-b", "web-https", "rack-b/web", applyTestGatewayParent("https")),
		applyTestPolicy("BackendTrafficPolicy", "rack-ns", "rack-wide", ""),
	}

	return h, desired, map[string]string{"rack-a/web": "1", "rack-b/web": "2"}
}

func applyTestRequireRefused(t *testing.T, refused func(kind, name string) error) {
	t.Helper()

	h, desired, observed := applyTestRejectedSetup(t, refused)

	rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, observed)
	require.NoError(t, err)

	require.Len(t, rejected, 2)
	require.Len(t, rejected["rack-a/web"], 1)
	require.True(t, strings.HasPrefix(rejected["rack-a/web"][0], "HTTPRoute web-https was rejected: "), rejected["rack-a/web"][0])
	require.Len(t, rejected["rack"], 1)
	require.True(t, strings.HasPrefix(rejected["rack"][0], "BackendTrafficPolicy rack-wide was rejected: "), rejected["rack"][0])

	_, err = h.stored("HTTPRoute", "rack-b", "web-https")
	require.NoError(t, err)

	require.Equal(t, observed, h.st.translated)

	_, err = h.stored("HTTPRoute", "rack-b", "old-https")
	require.True(t, ae.IsNotFound(err), "%v", err)

	_, err = h.stored("HTTPRoute", "rack-a", "web-http")
	require.NoError(t, err)

	require.Equal(t, []string{
		"create backendtrafficpolicies rack-ns/rack-wide",
		"create httproutes rack-a/web-https",
		"create httproutes rack-b/web-https",
		"delete httproutes rack-b/old-https",
	}, h.actions("create", "update", "delete"))
}

func TestRouterGatewayApplyRejected(t *testing.T) {
	applyTestRequireRefused(t, applyTestInvalid)

	t.Run("message is the first line, cut at 200 characters", func(t *testing.T) {
		h := newApplyHarness(t)

		long := strings.Repeat("x", 300)
		h.refuse("create", "httproutes", func(string, string) error {
			return ae.NewBadRequest("first " + long + "\nsecond line")
		})

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{
			applyTestRoute("HTTPRoute", "rack-a", "web-https", "rack-a/web", applyTestGatewayParent("https")),
		}, map[string]string{"rack-a/web": "1"})
		require.NoError(t, err)

		want := "HTTPRoute web-https was rejected: " + ("first " + long)[:200]
		require.Equal(t, map[string][]string{"rack-a/web": {want}}, rejected)
	})
}

func TestRouterGatewayApplyDenied(t *testing.T) {
	applyTestRequireRefused(t, applyTestForbidden)

	t.Run("unavailable is retried", func(t *testing.T) {
		unavailable := ae.NewServiceUnavailable("etcd is not ready")

		h, desired, observed := applyTestRejectedSetup(t, func(kind, name string) error {
			if kind == "HTTPRoute" {
				return unavailable
			}
			return nil
		})
		h.st.translated = map[string]string{"rack-a/web": "0"}

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, observed)
		require.ErrorIs(t, err, unavailable)
		require.Empty(t, rejected)
		require.Equal(t, map[string]string{"rack-a/web": "0"}, h.st.translated)

		_, err = h.stored("HTTPRoute", "rack-b", "web-https")
		require.NoError(t, err)

		_, err = h.stored("HTTPRoute", "rack-b", "old-https")
		require.NoError(t, err)

		require.Empty(t, h.actions("delete"))
	})
}

func applyTestDeletesLastSetup(t *testing.T) (*applyHarness, []*unstructured.Unstructured) {
	t.Helper()

	h := newApplyHarness(t)

	h.store(applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https")), "old-hash", "3")
	h.store(applyTestRoute("HTTPRoute", "rack-app", "web-http", "rack-app/web", applyTestGatewayParent("http")), "x", "4")

	desired := []*unstructured.Unstructured{
		applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", []interface{}{applyTestListenerSetParent("host-x")}),
		applyTestRoute("HTTPRoute", "rack-app", "web-redirect", "rack-app/web", applyTestGatewayParent("http")),
		applyTestListenerSet("rack-app", "host-x", "rack-app/web", "web.example.com"),
	}

	return h, desired
}

func TestRouterGatewayApplyDeletesLast(t *testing.T) {
	observed := map[string]string{"rack-app/web": "5"}

	t.Run("certificate appeared", func(t *testing.T) {
		h, desired := applyTestDeletesLastSetup(t)

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, observed)
		require.NoError(t, err)
		require.Empty(t, rejected)

		require.Equal(t, []string{
			"create listenersets rack-app/host-x",
			"update httproutes rack-app/web-https",
			"create httproutes rack-app/web-redirect",
			"delete httproutes rack-app/web-http",
		}, h.actions("create", "update", "delete"))
	})

	t.Run("listener set refused", func(t *testing.T) {
		h, desired := applyTestDeletesLastSetup(t)
		h.refuse("create", "listenersets", func(string, string) error { return applyTestInvalid("ListenerSet", "host-x") })

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, observed)
		require.NoError(t, err)
		require.Len(t, rejected["rack-app/web"], 1)

		require.Equal(t, []string{"create listenersets rack-app/host-x"}, h.actions("create", "update", "delete"))
		require.Equal(t, observed, h.st.translated)
		require.Empty(t, h.st.routeChanged)
	})

	t.Run("backend refused holds the routes of its ingress only", func(t *testing.T) {
		h := newApplyHarness(t)
		h.refuse("create", "backends", func(string, string) error { return applyTestForbidden("Backend", "web-3000-https") })

		desired := []*unstructured.Unstructured{
			applyTestObject("Backend", "rack-app", "web-3000-https", "rack-app/web", map[string]interface{}{"type": "KubernetesService"}),
			applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https"), applyTestBackendRef("web-3000-https")),
			applyTestRoute("HTTPRoute", "rack-app", "web-http", "rack-app/web", applyTestGatewayParent("http")),
			applyTestRoute("HTTPRoute", "rack-app", "api-https", "rack-app/api", applyTestGatewayParent("https")),
		}

		rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, map[string]string{"rack-app/web": "1", "rack-app/api": "2"})
		require.NoError(t, err)
		require.Len(t, rejected["rack-app/web"], 1)
		require.True(t, strings.HasPrefix(rejected["rack-app/web"][0], "Backend web-3000-https was rejected: "))

		require.Equal(t, []string{
			"create backends rack-app/web-3000-https",
			"create httproutes rack-app/api-https",
		}, h.actions("create", "update", "delete"))
	})

	timeout := ae.NewTimeoutError("slow", 1)

	for _, kind := range []string{"SecurityPolicy", "BackendTrafficPolicy"} {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"refused", applyTestInvalid(kind, "web-https")},
			{"retried", timeout},
		} {
			t.Run(kind+" "+tc.name+" holds the routes it targets", func(t *testing.T) {
				h := newApplyHarness(t)
				h.st.translated = map[string]string{"rack-app/web": "0"}

				h.store(applyTestRoute("HTTPRoute", "rack-app", "web-http", "rack-app/web", applyTestGatewayParent("http")), "x", "3")
				h.store(applyTestRoute("HTTPRoute", "rack-app", "old-https", "rack-app/old", applyTestGatewayParent("https")), "x", "4")

				resource := routerGatewayGVRs[kind].Resource
				h.refuse("create", resource, func(_, name string) error {
					if name == "web-https" {
						return tc.err
					}
					return nil
				})

				desired := []*unstructured.Unstructured{
					applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https")),
					applyTestRoute("HTTPRoute", "rack-app", "api-https", "rack-app/api", applyTestGatewayParent("https")),
					applyTestPolicy(kind, "rack-app", "web-https", "rack-app/web"),
				}
				observed := map[string]string{"rack-app/web": "1", "rack-app/api": "2"}

				rejected, err := h.p.routerGatewayApply(context.Background(), h.st, desired, observed)

				want := []string{
					"create " + resource + " rack-app/web-https",
					"create httproutes rack-app/api-https",
				}

				if tc.err == timeout {
					require.ErrorIs(t, err, timeout)
					require.Empty(t, rejected)
					require.Equal(t, map[string]string{"rack-app/web": "0"}, h.st.translated)

					_, err = h.stored("HTTPRoute", "rack-app", "old-https")
					require.NoError(t, err)
				} else {
					require.NoError(t, err)
					require.Len(t, rejected, 1)
					require.Len(t, rejected["rack-app/web"], 1)
					require.True(t, strings.HasPrefix(rejected["rack-app/web"][0], kind+" web-https was rejected: "), rejected["rack-app/web"][0])
					require.Equal(t, observed, h.st.translated)

					want = append(want, "delete httproutes rack-app/old-https")
				}

				require.Equal(t, want, h.actions("create", "update", "delete"))

				_, err = h.stored("HTTPRoute", "rack-app", "web-https")
				require.True(t, ae.IsNotFound(err), "%v", err)

				_, err = h.stored("HTTPRoute", "rack-app", "web-http")
				require.NoError(t, err)

				require.Equal(t, map[string]time.Time{routerGatewayPublic: applyTestNow}, h.st.routeChanged)
			})
		}
	}
}

func TestRouterGatewayApplyBookkeeping(t *testing.T) {
	route := applyTestRoute("HTTPRoute", "rack-app", "web-https", "rack-app/web", applyTestGatewayParent("https"))
	policy := applyTestPolicy("BackendTrafficPolicy", "rack-app", "web-https", "rack-app/web")
	observed := map[string]string{"rack-app/web": "5", "rack-app/empty": "6"}

	t.Run("success", func(t *testing.T) {
		h := newApplyHarness(t)

		_, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{policy, route}, observed)
		require.NoError(t, err)

		require.Equal(t, observed, h.st.translated)
		require.Equal(t, map[string]time.Time{routerGatewayPublic: applyTestNow}, h.st.routeChanged)

		observed["rack-app/later"] = "7"
		require.NotContains(t, h.st.translated, "rack-app/later")
		delete(observed, "rack-app/later")
	})

	t.Run("internal route", func(t *testing.T) {
		h := newApplyHarness(t)

		internal := route.DeepCopy()
		internal.SetLabels(map[string]string{routerGatewayLabel: routerGatewayInternal})

		_, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{internal}, observed)
		require.NoError(t, err)
		require.Equal(t, map[string]time.Time{routerGatewayInternal: applyTestNow}, h.st.routeChanged)
	})

	t.Run("policy only", func(t *testing.T) {
		h := newApplyHarness(t)
		h.store(route, routerGatewayObjectHash(route), "3")
		h.store(policy, "old-hash", "4")

		_, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{policy, route}, observed)
		require.NoError(t, err)
		require.Equal(t, []string{"update backendtrafficpolicies rack-app/web-https"}, h.actions("create", "update", "delete"))
		require.Empty(t, h.st.routeChanged)
	})

	t.Run("failed write", func(t *testing.T) {
		h := newApplyHarness(t)
		h.st.translated = map[string]string{"rack-app/web": "4"}
		h.refuse("create", "backendtrafficpolicies", func(string, string) error { return ae.NewTimeoutError("slow", 1) })

		_, err := h.p.routerGatewayApply(context.Background(), h.st, []*unstructured.Unstructured{policy, route}, observed)
		require.Error(t, err)
		require.Equal(t, map[string]string{"rack-app/web": "4"}, h.st.translated)

		_, err = h.stored("HTTPRoute", "rack-app", "web-https")
		require.True(t, ae.IsNotFound(err), "%v", err)
	})

	t.Run("cancelled", func(t *testing.T) {
		h := newApplyHarness(t)
		h.store(applyTestRoute("HTTPRoute", "rack-app", "old-https", "rack-app/old", applyTestGatewayParent("https")), "x", "3")

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := h.p.routerGatewayApply(ctx, h.st, []*unstructured.Unstructured{policy, route}, observed)
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, h.dc.Actions())
		require.Empty(t, h.st.translated)
		require.Empty(t, h.st.routeChanged)
	})
}

func TestRouterGatewayApplyGatewayClass(t *testing.T) {
	objects, _, _ := gatewayBaseObjects(routerParams{Present: true, Type: routerTypeEnvoy, ReplicasMin: 2, ReplicasMax: 10}, gatewayRack{Namespace: "rack-ns", Rack: "rack1"})

	h := newApplyHarness(t)

	_, err := h.p.routerGatewayApply(context.Background(), h.st, objects, map[string]string{})
	require.NoError(t, err)

	require.Equal(t, []string{
		"create envoyproxies rack-ns/router",
		"get gatewayclasses /convox",
		"create gatewayclasses /convox",
		"create gateways rack-ns/router",
		"create clienttrafficpolicies rack-ns/router",
		"create clienttrafficpolicies rack-ns/router-http",
	}, h.actions("get", "create", "update", "delete"))

	h.dc.ClearActions()

	_, err = h.p.routerGatewayApply(context.Background(), h.st, objects[:1], map[string]string{})
	require.NoError(t, err)
	require.Equal(t, []string{"get gatewayclasses /convox"}, h.actions("get", "create", "update", "delete"))
}

func applyTestIngress(namespace, name, class string, status ...networkingv1.IngressLoadBalancerIngress) *networkingv1.Ingress {
	ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name}}
	if class != "" {
		ing.Spec.IngressClassName = &class
	}
	ing.Status.LoadBalancer.Ingress = status
	return ing
}

func TestRouterIngressLoadBalancer(t *testing.T) {
	require.Nil(t, routerIngressLoadBalancer(&corev1.Service{}))

	svc := &corev1.Service{}
	svc.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: "lb.example.com"}, {IP: "203.0.113.10"}}

	require.Equal(t, []networkingv1.IngressLoadBalancerIngress{{Hostname: "lb.example.com"}, {IP: "203.0.113.10"}}, routerIngressLoadBalancer(svc))
}

func TestRouterGatewayIngressStatus(t *testing.T) {
	hostname := &corev1.Service{}
	hostname.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: "lb.example.com"}}

	ip := &corev1.Service{}
	ip.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: "10.0.0.20"}}

	lb := map[string][]networkingv1.IngressLoadBalancerIngress{
		routerGatewayPublic:   routerIngressLoadBalancer(hostname),
		routerGatewayInternal: routerIngressLoadBalancer(ip),
	}

	run := func(t *testing.T, ings []*networkingv1.Ingress, nginx map[string]bool, lb map[string][]networkingv1.IngressLoadBalancerIngress) *applyHarness {
		t.Helper()

		objs := []runtime.Object{}
		for _, ing := range ings {
			objs = append(objs, ing.DeepCopy())
		}

		h := newApplyHarness(t, objs...)
		require.NoError(t, h.p.routerGatewayIngressStatus(context.Background(), ings, nginx, lb))
		return h
	}

	statuses := func(h *applyHarness) map[string][]networkingv1.IngressLoadBalancerIngress {
		out := map[string][]networkingv1.IngressLoadBalancerIngress{}
		for _, a := range h.kk.Actions() {
			if a.GetVerb() == "update" && a.GetSubresource() == "status" {
				ua, ok := a.(k8stesting.UpdateAction)
				require.True(t, ok)
				ing, ok := ua.GetObject().(*networkingv1.Ingress)
				require.True(t, ok)
				out[ing.Namespace+"/"+ing.Name] = ing.Status.LoadBalancer.Ingress
			}
		}
		return out
	}

	t.Run("nginx present", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "nginx")}, map[string]bool{routerGatewayPublic: true}, lb)
		require.Empty(t, statuses(h))
	})

	t.Run("nginx absent, hostname", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "nginx")}, map[string]bool{}, lb)
		require.Equal(t, map[string][]networkingv1.IngressLoadBalancerIngress{"rack-app/web": {{Hostname: "lb.example.com"}}}, statuses(h))
	})

	t.Run("nginx absent, ip", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "")}, map[string]bool{}, map[string][]networkingv1.IngressLoadBalancerIngress{
			routerGatewayPublic: routerIngressLoadBalancer(ip),
		})
		require.Equal(t, map[string][]networkingv1.IngressLoadBalancerIngress{"rack-app/web": {{IP: "10.0.0.20"}}}, statuses(h))
	})

	t.Run("status already set", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "nginx", networkingv1.IngressLoadBalancerIngress{IP: "192.0.2.1"})}, map[string]bool{}, lb)
		require.Empty(t, statuses(h))
	})

	t.Run("service has no address yet", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "nginx")}, map[string]bool{}, map[string][]networkingv1.IngressLoadBalancerIngress{})
		require.Empty(t, statuses(h))
	})

	t.Run("internal", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{
			applyTestIngress("rack-app", "web", "nginx"),
			applyTestIngress("rack-app", "private", "nginx-internal"),
		}, map[string]bool{routerGatewayPublic: true}, lb)
		require.Equal(t, map[string][]networkingv1.IngressLoadBalancerIngress{"rack-app/private": {{IP: "10.0.0.20"}}}, statuses(h))
	})

	t.Run("out of scope", func(t *testing.T) {
		h := run(t, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "traefik")}, map[string]bool{}, lb)
		require.Empty(t, statuses(h))
	})

	t.Run("cancelled", func(t *testing.T) {
		h := newApplyHarness(t, applyTestIngress("rack-app", "web", "nginx"))

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := h.p.routerGatewayIngressStatus(ctx, []*networkingv1.Ingress{applyTestIngress("rack-app", "web", "nginx")}, map[string]bool{}, lb)
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, statuses(h))
	})
}
