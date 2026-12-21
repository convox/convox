package k8s

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
)

func sharedPassRack(t *testing.T, kind corev1.SecretType, hosts ...string) (*passTestHarness, *certTestPair) {
	t.Helper()

	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", hosts[0], nil)
	for _, host := range hosts[1:] {
		rule := *web.Spec.Rules[0].DeepCopy()
		rule.Host = host
		web.Spec.Rules = append(web.Spec.Rules, rule)
	}
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: hosts, SecretName: "my-cert"}}
	h.ingress(web)

	cert := certTestValid(t, "a.example.com", "b.example.com")
	h.add(certTestSecret("rack-myapp", "my-cert", "11", kind, certTestData(cert)))
	certTestSync(t, h)

	return h, cert
}

func sharedPassObject(t *testing.T, h *passTestHarness, kind, namespace, name string) *unstructured.Unstructured {
	t.Helper()

	u, err := h.dc.Resource(routerGatewayGVRs[kind]).Namespace(namespace).Get(context.Background(), name, am.GetOptions{})
	if ae.IsNotFound(err) {
		return nil
	}
	require.NoError(t, err)

	return u
}

func sharedPassRefs(t *testing.T, h *passTestHarness) interface{} {
	t.Helper()

	gw := sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic)
	require.NotNil(t, gw)

	return rgAt(t, gw, "spec.listeners[1].tls.certificateRefs")
}

func sharedPassDefault() map[string]interface{} {
	return map[string]interface{}{"kind": "Secret", "name": routerDefaultCertSecret}
}

func TestRouterGatewayPassSharedCertificate(t *testing.T) {
	h, cert := sharedPassRack(t, "", "a.example.com", "b.example.com")

	require.NoError(t, h.pass())

	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert-envoy-tls", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))

	grant := sharedPassObject(t, h, "ReferenceGrant", "rack-myapp", "router-certificates")
	require.NotNil(t, grant)
	require.Equal(t, []interface{}{map[string]interface{}{"group": "", "kind": "Secret", "name": "my-cert-envoy-tls"}}, rgAt(t, grant, "spec.to"))
	require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "namespace": "rack-system"}}, rgAt(t, grant, "spec.from"))

	copied, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
	require.True(t, ok)
	certTestSameData(t, copied, cert.crt, cert.pem)

	for _, host := range []string{"a.example.com", "b.example.com"} {
		_, ok := certTestListenerSetSecret(t, h, host)
		require.False(t, ok, host)
	}

	route := sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https")
	require.NotNil(t, route)
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, route, "spec.parentRefs"))

	st, ok := h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)
	require.Empty(t, st.Blocked)

	t.Run("copy named by the gateway is kept", func(t *testing.T) {
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.Empty(t, h.deleted())
		require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	})

	t.Run("the gateway keeps naming the copy when its source becomes typed", func(t *testing.T) {
		require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "12", corev1.SecretTypeTLS, certTestData(cert)), "rack-myapp"))
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert-envoy-tls", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))
		require.Empty(t, passTestWrites(h.dc.Actions()))
		require.Empty(t, h.deleted())
	})

	t.Run("copy deleted after the gateway stops naming it", func(t *testing.T) {
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.st.ingresses.Delete(sharedPassIngress("7", "a.example.com", "b.example.com")))
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
		require.NotContains(t, h.deleted(), "delete secrets rack-myapp/my-cert-envoy-tls", "the stored gateway still names the copy")
		_, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
		require.True(t, ok)

		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.ElementsMatch(t, []string{"delete secrets rack-myapp/my-cert-envoy-tls", "delete referencegrants rack-myapp/router-certificates"}, h.deleted())
	})
}

func TestRouterGatewayPassSharedCertificateCopyOnlyWhenNamed(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	cert := certTestValid(t, "*.w.test")
	for _, ns := range []string{"rack-a", "rack-b"} {
		ing := passTestIngress(ns, "web", "nginx", ns[len(ns)-1:]+".w.test", nil)
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{ns[len(ns)-1:] + ".w.test"}, SecretName: "wild"}}
		h.ingress(ing)
		h.add(certTestSecret(ns, "wild", "11", "", certTestData(cert)))
	}
	h.add(certTestSecret("rack-system", "wild", "11", corev1.SecretTypeTLS, certTestData(cert)))
	certTestSync(t, h)

	require.NoError(t, h.pass())

	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild"}}, sharedPassRefs(t, h))
	require.Empty(t, certTestCalls(h, "wild", "wild-envoy-tls"))
	for _, ns := range []string{"rack-a", "rack-b"} {
		require.Nil(t, sharedPassObject(t, h, "ReferenceGrant", ns, "router-certificates"), ns)
		_, ok := certTestStored(t, h, ns, "wild-envoy-tls")
		require.False(t, ok, ns)
	}

	writes := passTestWrites(h.dc.Actions())
	require.False(t, slices.ContainsFunc(writes, func(w string) bool { return w == "create referencegrants rack-system/router-certificates" }))
}

func sharedPassGatewayStatus(t *testing.T, h *passTestHarness, conditions ...map[string]interface{}) {
	t.Helper()

	store := h.st.stores[routerGatewayGVRs["Gateway"]]
	item, exists, err := store.GetByKey("rack-system/" + routerGatewayPublic)
	require.NoError(t, err)
	require.True(t, exists)

	stored, ok := item.(*unstructured.Unstructured)
	require.True(t, ok)
	u := stored.DeepCopy()

	conds := []interface{}{}
	for _, c := range conditions {
		c["observedGeneration"] = u.GetGeneration()
		conds = append(conds, c)
	}
	u.Object["status"] = map[string]interface{}{"listeners": []interface{}{map[string]interface{}{"name": "https", "conditions": conds}}}

	require.NoError(t, store.Update(u))
}

func TestRouterGatewayPassSharedCertificateStatus(t *testing.T) {
	kv := []string{"type", "envoy-gateway"}

	t.Run("unresolved certificate ref holds auto", func(t *testing.T) {
		h, _ := sharedPassRack(t, "", "a.example.com", "b.example.com")
		require.NoError(t, h.pass())
		certTestSync(t, h)
		h.settle()

		sharedPassGatewayStatus(t, h, map[string]interface{}{"type": "ResolvedRefs", "status": "False", "reason": "PartiallyInvalidCertificateRef",
			"message": "Some secrets are invalid: certificate refs 1: Certificate ref to secret rack-myapp/my-cert-envoy-tls not permitted by any ReferenceGrant."})

		h.params(passTestKeys(kv, "migration", "auto")...)
		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"rack: Gateway router was not accepted: PartiallyInvalidCertificateRef: Some secrets are invalid: certificate refs 1: Certificate ref to secret rack-myapp/my-cert-envoy-tls not permitted by any ReferenceGrant."}, st.Blocked)
		require.Equal(t, "1 blocked item", st.Message)
		require.Equal(t, 1, st.Gateways[routerGatewayStatusName[routerGatewayPublic]].Blocked)
		require.Empty(t, h.probes)
		require.Empty(t, h.patched())
	})

	t.Run("resolved certificate refs switch", func(t *testing.T) {
		h, _ := sharedPassRack(t, "", "a.example.com", "b.example.com")
		require.NoError(t, h.pass())
		certTestSync(t, h)
		h.settle()

		sharedPassGatewayStatus(t, h, map[string]interface{}{"type": "ResolvedRefs", "status": "True", "reason": "ResolvedRefs"})

		h.params(passTestKeys(kv, "migration", "auto")...)
		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Empty(t, st.Blocked)
		require.Empty(t, st.Warnings)
		require.Equal(t, []string{"router"}, h.patched())
	})

	t.Run("overlapping certificates on the gateway listener", func(t *testing.T) {
		h, _ := sharedPassRack(t, "", "a.example.com", "b.example.com")
		require.NoError(t, h.pass())
		certTestSync(t, h)
		h.settle()

		sharedPassGatewayStatus(t, h, map[string]interface{}{"type": "OverlappingTLSConfig", "status": "True", "reason": "OverlappingCertificates"})

		require.NoError(t, h.pass())

		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{
			"myapp/web: hostname a.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router",
			"myapp/web: hostname b.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router",
		}, st.Warnings)
		require.Empty(t, st.Blocked)
	})
}

func TestRouterGatewayPassSharedCertificateWriteOrder(t *testing.T) {
	ls := "listenersets rack-myapp/" + listenerSetName(routerGatewayPublic, "a.example.com")

	h, _ := sharedPassRack(t, corev1.SecretTypeTLS, "a.example.com")
	require.NoError(t, h.pass())
	certTestSync(t, h)
	h.settle()

	require.NotNil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))

	writes := func() []string {
		out := []string{}
		for _, w := range passTestWrites(h.dc.Actions()) {
			for _, resource := range []string{"referencegrants", "gateways", "listenersets", "httproutes", "grpcroutes"} {
				if strings.Contains(w, " "+resource+" ") {
					out = append(out, w)
				}
			}
		}
		return out
	}

	two := passTestIngress("rack-myapp", "web", "nginx", "a.example.com", nil)
	rule := *two.Spec.Rules[0].DeepCopy()
	rule.Host = "b.example.com"
	two.Spec.Rules = append(two.Spec.Rules, rule)
	two.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"a.example.com", "b.example.com"}, SecretName: "my-cert"}}
	two.ResourceVersion = "8"
	h.ingress(two)

	require.NoError(t, h.pass())

	require.Equal(t, []string{
		"create referencegrants rack-myapp/router-certificates",
		"update httproutes rack-myapp/web-https",
		"update httproutes rack-myapp/web-redirect",
		"delete " + ls,
		"update gateways rack-system/router",
		"update httproutes rack-myapp/web-https",
	}, writes())
	require.Equal(t, [][]interface{}{
		{sharedTestGateway("https"), sharedTestListenerSet("a.example.com")},
		{sharedTestGateway("https")},
	}, sharedPassRouteParents(t, h, "web-https"))
	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))

	certTestSync(t, h)
	h.settle()

	h.ingress(sharedPassIngress("9", "a.example.com"))

	require.NoError(t, h.pass())

	require.Equal(t, []string{
		"update httproutes rack-myapp/web-https",
		"update httproutes rack-myapp/web-redirect",
	}, writes())
	require.Equal(t, [][]interface{}{{sharedTestGateway("https")}}, sharedPassRouteParents(t, h, "web-https"))
	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))

	certTestSync(t, h)
	h.settle()

	sharedPassSwitch(t, h, "10")

	require.NoError(t, h.pass())

	require.Equal(t, []string{
		"update httproutes rack-myapp/web-https",
		"create " + ls,
		"update gateways rack-system/router",
		"update httproutes rack-myapp/web-https",
	}, writes())
	require.Equal(t, [][]interface{}{
		{sharedTestListenerSet("a.example.com"), sharedTestGateway("https")},
		{sharedTestListenerSet("a.example.com")},
	}, sharedPassRouteParents(t, h, "web-https"))
	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
	name, ok := certTestListenerSetSecret(t, h, "a.example.com")
	require.True(t, ok)
	require.Equal(t, "my-other", name)
	require.NotNil(t, sharedPassObject(t, h, "ReferenceGrant", "rack-myapp", "router-certificates"), "kept while the stored gateway names the secret")

	certTestSync(t, h)
	h.settle()

	require.NoError(t, h.pass())
	require.Equal(t, []string{"delete referencegrants rack-myapp/router-certificates"}, writes())
}

func sharedPassRouteParents(t *testing.T, h *passTestHarness, name string) [][]interface{} {
	t.Helper()

	out := [][]interface{}{}
	for _, a := range h.dc.Actions() {
		u, ok := a.(k8stesting.UpdateAction)
		if !ok || passTestDryRun(a) || a.GetResource().Resource != "httproutes" || applyActionName(a) != name {
			continue
		}
		obj, ok := u.GetObject().(*unstructured.Unstructured)
		require.True(t, ok)
		parents, ok := rgAt(t, obj, "spec.parentRefs").([]interface{})
		require.True(t, ok)
		out = append(out, parents)
	}

	return out
}

func TestRouterGatewayUninstallDeletesReferenceGrants(t *testing.T) {
	grant := gatewayObject(gatewayAPIVersion, "ReferenceGrant", "rack-app", "router-certificates", routerGatewayPublic, "", map[string]interface{}{
		"from": []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "namespace": "rack-ns"}},
		"to":   []interface{}{map[string]interface{}{"group": "", "kind": "Secret", "name": "my-cert"}},
	})
	mine := gatewayObject(gatewayAPIVersion, "ReferenceGrant", "rack-app", "mine", routerGatewayPublic, "", map[string]interface{}{})
	mine.SetLabels(nil)

	h := newUninstallHarness(t, uninstallTestTyped(true), append(uninstallTestObjects(), grant, mine)...)

	done, err := h.step(uninstallTestStatus(time.Hour), false)
	require.NoError(t, err)
	require.False(t, done)
	require.Equal(t, []string{
		"delete httproutes rack-app/web-https",
		"delete grpcroutes rack-app/rpc-https",
		"delete listenersets rack-app/host-a",
		"delete backends rack-app/web-3000-https",
		"delete backendtrafficpolicies rack-app/web-https",
		"delete securitypolicies rack-app/web-https",
		"delete referencegrants rack-app/router-certificates",
	}, h.take())

	_, err = h.dc.Tracker().Get(routerGatewayGVRs["ReferenceGrant"], "rack-app", "mine")
	require.NoError(t, err)

	for _, name := range []string{routerGatewayPublic, routerGatewayInternal} {
		_, err := h.dc.Tracker().Get(routerGatewayGVRs["Gateway"], "rack-ns", name)
		require.NoError(t, err)
	}
}

func sharedPassIngress(rv string, hosts ...string) *networkingv1.Ingress {
	ing := passTestIngress("rack-myapp", "web", "nginx", hosts[0], nil)
	for _, host := range hosts[1:] {
		rule := *ing.Spec.Rules[0].DeepCopy()
		rule.Host = host
		ing.Spec.Rules = append(ing.Spec.Rules, rule)
	}
	ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: hosts, SecretName: "my-cert"}}
	ing.ResourceVersion = rv
	return ing
}

func sharedPassSwitch(t *testing.T, h *passTestHarness, rv string) {
	t.Helper()

	h.add(certTestSecret("rack-myapp", "my-other", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "a.example.com"))))
	certTestSync(t, h)

	ing := sharedPassIngress(rv, "a.example.com")
	ing.Spec.TLS[0].SecretName = "my-other"
	h.ingress(ing)
}

func sharedPassNames(t *testing.T, h *passTestHarness, namespace, name string) []string {
	t.Helper()

	s, ok := certTestStored(t, h, namespace, name)
	require.True(t, ok, "secret %s/%s", namespace, name)

	block, _ := pem.Decode(s.Data[corev1.TLSCertKey])
	require.NotNil(t, block, "secret %s/%s", namespace, name)

	c, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	return c.DNSNames
}

func sharedPassServed(t *testing.T, h *passTestHarness, hosts ...string) {
	t.Helper()

	gateway := [][]string{}
	gw := sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic)
	require.NotNil(t, gw)

	for _, l := range routerNestedMaps(gw.Object, "spec", "listeners") {
		tls, _ := l["tls"].(map[string]interface{})
		for _, ref := range routerNestedMaps(tls, "certificateRefs") {
			name, _ := ref["name"].(string)
			ns, _ := ref["namespace"].(string)
			if ns == "" {
				ns = "rack-system"
			}
			if name != routerDefaultCertSecret {
				gateway = append(gateway, sharedPassNames(t, h, ns, name))
			}
		}
	}

	list, err := h.dc.Resource(routerGatewayGVRs["ListenerSet"]).List(context.Background(), am.ListOptions{})
	require.NoError(t, err)

	own := map[string][]string{}

	for i := range list.Items {
		ls := &list.Items[i]
		name, ok := rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name").(string)
		require.True(t, ok)

		names := sharedPassNames(t, h, ls.GetNamespace(), name)
		own[routerGatewayListenerHost(ls)] = names

		for _, g := range gateway {
			groups := gatewayOverlapGroups([][]string{g, names})
			require.NotEqual(t, groups[0], groups[1], "the listenerset of %s carries a certificate that overlaps one on the gateway listener", routerGatewayListenerHost(ls))
		}
	}

	for _, host := range hosts {
		if names, ok := own[host]; ok {
			require.True(t, (&gatewayCertificate{Names: names}).covers(host), "%s: its listenerset certificate does not cover it", host)
			continue
		}

		covered := slices.ContainsFunc(gateway, func(names []string) bool { return (&gatewayCertificate{Names: names}).covers(host) })
		require.True(t, covered, "%s is served the default certificate", host)
	}
}

func sharedPassConflictOnce(h *passTestHarness) {
	conflicted := false
	h.dc.PrependReactor("update", "gateways", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if conflicted || passTestDryRun(a) {
			return false, nil, nil
		}
		conflicted = true
		return true, nil, ae.NewConflict(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "gateways"}, "router", errors.New("the object has been modified"))
	})
}

func sharedPassReady(t *testing.T, kind corev1.SecretType, hosts ...string) *passTestHarness {
	t.Helper()

	h, _ := sharedPassRack(t, kind, hosts...)
	require.NoError(t, h.pass())
	certTestSync(t, h)
	h.settle()

	return h
}

func TestRouterGatewayPassSharedCertificateGrantRefused(t *testing.T) {
	h := sharedPassReady(t, "", "a.example.com")

	h.dc.PrependReactor("create", "referencegrants", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, ae.NewForbidden(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "referencegrants"}, "router-certificates", errors.New("denied by admission policy"))
	})

	h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"))

	for i := 0; i < 2; i++ {
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h), "pass %d", i)
		for _, host := range []string{"a.example.com", "b.example.com"} {
			name, ok := certTestListenerSetSecret(t, h, host)
			require.True(t, ok, "pass %d %s", i, host)
			require.Equal(t, "my-cert-envoy-tls", name)
		}
		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com"), sharedTestListenerSet("b.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
		sharedPassServed(t, h, "a.example.com", "b.example.com")

		st, ok := h.status()
		require.True(t, ok)
		require.Contains(t, st.Blocked, `rack: ReferenceGrant router-certificates was rejected: referencegrants.gateway.networking.k8s.io "router-certificates" is forbidden: denied by admission policy`)

		writes := passTestWrites(h.dc.Actions())
		require.False(t, slices.ContainsFunc(writes, func(w string) bool { return strings.HasPrefix(w, "update gateways ") }), "pass %d %q", i, writes)
		require.False(t, slices.ContainsFunc(writes, func(w string) bool { return strings.HasPrefix(w, "delete listenersets ") }), "pass %d %q", i, writes)

		certTestSync(t, h)
		h.settle()
	}
}

func TestRouterGatewayPassSharedCertificatePolicyRefused(t *testing.T) {
	h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com")

	h.dc.PrependReactor("update", "backendtrafficpolicies", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.envoyproxy.io", Kind: "BackendTrafficPolicy"}, "web-https", nil)
	})

	moved := sharedPassIngress("8", "a.example.com", "b.example.com")
	moved.Annotations = map[string]string{nginxAnnotationPrefix + "proxy-read-timeout": "120"}
	h.ingress(moved)

	for i := 0; i < 2; i++ {
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h), "pass %d", i)
		_, ok := certTestListenerSetSecret(t, h, "a.example.com")
		require.True(t, ok, "pass %d", i)
		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
		sharedPassServed(t, h, "a.example.com")

		writes := passTestWrites(h.dc.Actions())
		require.False(t, slices.ContainsFunc(writes, func(w string) bool { return strings.Contains(w, " referencegrants ") }), "pass %d %q", i, writes)
		if i == 1 {
			require.Equal(t, []string{"update backendtrafficpolicies rack-myapp/web-https"}, writes)
		}

		certTestSync(t, h)
		h.settle()
	}
}

func TestRouterGatewayPassSharedCertificateUnrelatedError(t *testing.T) {
	h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com")

	h.dc.PrependReactor("create", "httproutes", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == "rack-other" {
			return true, nil, ae.NewInternalError(errors.New("etcdserver: request timed out"))
		}
		return false, nil, nil
	})

	h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"), passTestIngress("rack-other", "other", "nginx", "other.example.org", nil))

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Contains(t, st.Message, "etcdserver: request timed out")

	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))
	require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
	sharedPassServed(t, h, "a.example.com", "b.example.com")
}

func TestRouterGatewayPassSharedCertificateGatewayConflict(t *testing.T) {
	t.Run("moving in", func(t *testing.T) {
		h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com")
		sharedPassConflictOnce(h)

		h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"))
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))
		require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
		require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
		sharedPassServed(t, h, "a.example.com", "b.example.com")
	})

	t.Run("moving out", func(t *testing.T) {
		h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com", "b.example.com")
		sharedPassConflictOnce(h)

		sharedPassSwitch(t, h, "9")
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
		name, ok := certTestListenerSetSecret(t, h, "a.example.com")
		require.True(t, ok)
		require.Equal(t, "my-other", name)
		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
		sharedPassServed(t, h, "a.example.com")
	})
}

func TestRouterGatewayPassSharedCertificateListenerSetCreateFails(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"error", ae.NewInternalError(errors.New("etcdserver: request timed out"))},
		{"refused", ae.NewForbidden(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "listenersets"}, "host", errors.New("denied by admission policy"))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com", "b.example.com")

			h.dc.PrependReactor("create", "listenersets", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, tt.err
			})

			sharedPassSwitch(t, h, "9")

			for i := 0; i < 2; i++ {
				_ = h.pass()

				require.Contains(t, passTestDryRuns(h.dc.Actions()), "create listenersets rack-myapp/"+listenerSetName(routerGatewayPublic, "a.example.com"), "pass %d", i)
				require.NotContains(t, passTestWrites(h.dc.Actions()), "create listenersets rack-myapp/"+listenerSetName(routerGatewayPublic, "a.example.com"), "pass %d", i)
				require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, sharedPassRefs(t, h), "pass %d", i)
				require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
				require.Contains(t, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"), sharedTestGateway("https"))
				require.NotNil(t, sharedPassObject(t, h, "ReferenceGrant", "rack-myapp", "router-certificates"), "pass %d", i)
				sharedPassServed(t, h, "a.example.com")

				certTestSync(t, h)
				h.settle()
			}
		})
	}
}

func TestRouterGatewayPassSharedCertificateSecondIngress(t *testing.T) {
	ready := func(t *testing.T) *passTestHarness {
		t.Helper()

		h, _ := sharedPassRack(t, corev1.SecretTypeTLS, "a.example.com")

		api := passTestIngress("rack-myapp", "api", "nginx", "a.example.com", nil)
		api.Spec.Rules[0].HTTP.Paths[0].Path = "/api"
		api.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "my-cert"}}
		api.CreationTimestamp = am.NewTime(passTestNow)
		h.ingress(api)

		require.NoError(t, h.pass())
		certTestSync(t, h)
		h.settle()

		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "api-https"), "spec.parentRefs"))

		return h
	}

	t.Run("both routes move", func(t *testing.T) {
		h := ready(t)

		h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"))
		require.NoError(t, h.pass())

		require.Equal(t, [][]interface{}{
			{sharedTestGateway("https"), sharedTestListenerSet("a.example.com")},
			{sharedTestGateway("https")},
		}, sharedPassRouteParents(t, h, "api-https"))
		require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
		sharedPassServed(t, h, "a.example.com", "b.example.com")
	})

	t.Run("a refused policy on the second ingress holds the move", func(t *testing.T) {
		h := ready(t)

		h.dc.PrependReactor("update", "backendtrafficpolicies", func(a k8stesting.Action) (bool, runtime.Object, error) {
			if applyActionName(a) == "api-https" {
				return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.envoyproxy.io", Kind: "BackendTrafficPolicy"}, "api-https", nil)
			}
			return false, nil, nil
		})

		api := sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "api-https")
		require.NotNil(t, api)

		changed := passTestIngress("rack-myapp", "api", "nginx", "a.example.com", map[string]string{nginxAnnotationPrefix + "proxy-read-timeout": "120"})
		changed.Spec.Rules[0].HTTP.Paths[0].Path = "/api"
		changed.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "my-cert"}}
		changed.CreationTimestamp = am.NewTime(passTestNow)
		changed.ResourceVersion = "8"
		h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"), changed)

		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
		require.NotNil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "a.example.com")))
		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "api-https"), "spec.parentRefs"))
		sharedPassServed(t, h, "a.example.com", "b.example.com")
	})
}

func TestRouterGatewayPassSharedCertificateHeldMoveKeepsGateway(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "a.example.com", nil)
	rule := *web.Spec.Rules[0].DeepCopy()
	rule.Host = "b.example.com"
	web.Spec.Rules = append(web.Spec.Rules, rule)
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"a.example.com", "b.example.com"}, SecretName: "wild"}}

	api := func(annotations map[string]string, rv string) *networkingv1.Ingress {
		ing := passTestIngress("rack-myapp", "api", "nginx", "c.example.com", annotations)
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"c.example.com"}, SecretName: "wild"}}
		ing.CreationTimestamp = am.NewTime(passTestNow)
		ing.ResourceVersion = rv
		return ing
	}

	h.ingress(web, api(nil, "7"))
	h.add(certTestSecret("rack-myapp", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.example.com"))))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	certTestSync(t, h)
	h.settle()

	wild := map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-myapp"}
	require.Equal(t, []interface{}{sharedPassDefault(), wild}, sharedPassRefs(t, h))

	left := gatewayObject(gatewayAPIVersion, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "c.example.com"), routerGatewayPublic, "rack-myapp/api", map[string]interface{}{
		"parentRef": map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": routerGatewayPublic, "namespace": "rack-system"},
		"listeners": []interface{}{map[string]interface{}{
			"name": "https", "hostname": "c.example.com", "port": int64(443), "protocol": "HTTPS",
			"tls": map[string]interface{}{"mode": "Terminate", "certificateRefs": []interface{}{map[string]interface{}{"kind": "Secret", "name": "wild"}}},
		}},
	})
	_, err := h.dc.Resource(routerGatewayGVRs["ListenerSet"]).Namespace("rack-myapp").Create(context.Background(), left, am.CreateOptions{})
	require.NoError(t, err)
	h.settle()

	h.dc.PrependReactor("update", "backendtrafficpolicies", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if applyActionName(a) == "api-https" {
			return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.envoyproxy.io", Kind: "BackendTrafficPolicy"}, "api-https", nil)
		}
		return false, nil, nil
	})

	h.ingress(api(map[string]string{nginxAnnotationPrefix + "proxy-read-timeout": "120"}, "8"))
	require.NoError(t, h.pass())

	require.Equal(t, []interface{}{sharedPassDefault(), wild}, sharedPassRefs(t, h))
	require.NotNil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, "c.example.com")))
	for _, host := range []string{"a.example.com", "b.example.com"} {
		require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, host)), host)
	}
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
}

func sharedPassListenerSets(t *testing.T, h *passTestHarness) []string {
	t.Helper()

	list, err := h.dc.Resource(routerGatewayGVRs["ListenerSet"]).List(context.Background(), am.ListOptions{})
	require.NoError(t, err)

	out := []string{}
	for i := range list.Items {
		ls := &list.Items[i]
		name, ok := rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name").(string)
		require.True(t, ok)
		out = append(out, ls.GetNamespace()+"/"+routerGatewayListenerHost(ls)+"="+name)
	}
	slices.Sort(out)

	return out
}

func sharedPassRefused(resource, namespace string) k8stesting.ReactionFunc {
	return func(a k8stesting.Action) (bool, runtime.Object, error) {
		if namespace != "" && a.GetNamespace() != namespace {
			return false, nil, nil
		}
		return true, nil, ae.NewForbidden(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: resource}, applyActionName(a), errors.New("denied by admission policy"))
	}
}

func TestRouterGatewayPassSharedCertificateGatewayRefused(t *testing.T) {
	rejected := `rack: Gateway router was rejected: gateways.gateway.networking.k8s.io "router" is forbidden: denied by admission policy`

	check := func(t *testing.T, h *passTestHarness, i int, refs interface{}, hosts ...string) {
		t.Helper()

		writes := passTestWrites(h.dc.Actions())
		require.False(t, slices.ContainsFunc(writes, func(w string) bool { return strings.HasPrefix(w, "update gateways ") }), "pass %d %q", i, writes)
		require.False(t, slices.ContainsFunc(writes, func(w string) bool { return strings.HasPrefix(w, "delete listenersets ") }), "pass %d %q", i, writes)
		require.Contains(t, passTestDryRuns(h.dc.Actions()), "update gateways rack-system/router", "pass %d", i)
		require.Equal(t, refs, sharedPassRefs(t, h), "pass %d", i)
		sharedPassServed(t, h, hosts...)

		st, ok := h.status()
		require.True(t, ok)
		require.Contains(t, st.Blocked, rejected, "pass %d", i)
	}

	t.Run("moving in", func(t *testing.T) {
		h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com")
		h.dc.PrependReactor("update", "gateways", sharedPassRefused("gateways", ""))

		h.ingress(sharedPassIngress("8", "a.example.com", "b.example.com"))

		for i := 0; i < 3; i++ {
			require.NoError(t, h.pass())

			check(t, h, i, []interface{}{sharedPassDefault()}, "a.example.com", "b.example.com")
			require.Equal(t, []string{"rack-myapp/a.example.com=my-cert", "rack-myapp/b.example.com=my-cert"}, sharedPassListenerSets(t, h), "pass %d", i)
			require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com"), sharedTestListenerSet("b.example.com")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
			if i > 0 {
				require.Empty(t, passTestWrites(h.dc.Actions()), "pass %d", i)
			}

			keptPassSettle(t, h)
		}
	})

	t.Run("moving out", func(t *testing.T) {
		h := sharedPassReady(t, corev1.SecretTypeTLS, "a.example.com", "b.example.com")
		h.dc.PrependReactor("update", "gateways", sharedPassRefused("gateways", ""))

		sharedPassSwitch(t, h, "9")

		for i := 0; i < 3; i++ {
			require.NoError(t, h.pass())

			check(t, h, i, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "my-cert", "namespace": "rack-myapp"}}, "a.example.com")
			require.Empty(t, sharedPassListenerSets(t, h), "pass %d", i)
			require.Contains(t, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"), sharedTestGateway("https"))
			if i > 0 {
				require.Empty(t, passTestWrites(h.dc.Actions()), "pass %d", i)
			}

			keptPassSettle(t, h)
		}
	})
}

func TestRouterGatewayPassSharedCertificateMoveOutWaitsForEveryRoute(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	wild := certTestValid(t, "*.example.com", "example.com")
	for _, ns := range []string{"rack-a", "rack-b"} {
		h.ingress(keptPassIngress(ns, "web", ns[len(ns)-1:]+".example.com", "wild"))
		h.add(certTestSecret(ns, "wild", "11", corev1.SecretTypeTLS, certTestData(wild)))
	}
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	named := []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-a"}}
	require.Equal(t, named, sharedPassRefs(t, h))

	h.dc.PrependReactor("update", "backendtrafficpolicies", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == "rack-b" {
			return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.envoyproxy.io", Kind: "BackendTrafficPolicy"}, "web-https", nil)
		}
		return false, nil, nil
	})

	bad := keptPassIngress("rack-b", "web", "b.example.com", "wild")
	bad.Annotations = map[string]string{nginxAnnotationPrefix + "proxy-read-timeout": "120"}
	bad.ResourceVersion = "8"
	h.ingress(bad)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	h.add(certTestSecret("rack-c", "apex", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "example.com", "z.other.org"))))
	certTestSync(t, h)

	apex := keptPassIngress("rack-c", "web", "example.com", "apex")
	rule := *apex.Spec.Rules[0].DeepCopy()
	rule.Host = "z.other.org"
	apex.Spec.Rules = append(apex.Spec.Rules, rule)
	apex.Spec.TLS[0].Hosts = []string{"example.com", "z.other.org"}
	h.ingress(apex)

	for i := 0; i < 2; i++ {
		require.NoError(t, h.pass())

		require.Equal(t, named, sharedPassRefs(t, h), "pass %d", i)
		require.Empty(t, sharedPassListenerSets(t, h), "pass %d", i)
		require.Contains(t, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"), sharedTestGateway("https"))
		sharedPassServed(t, h, "a.example.com", "b.example.com")

		keptPassSettle(t, h)
	}

	fixed := keptPassIngress("rack-b", "web", "b.example.com", "wild")
	fixed.ResourceVersion = "9"
	h.ingress(fixed)

	require.NoError(t, h.pass())

	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
	require.Equal(t, []string{"rack-a/a.example.com=wild", "rack-b/b.example.com=wild", "rack-c/example.com=apex", "rack-c/z.other.org=apex"}, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, "a.example.com", "b.example.com", "example.com", "z.other.org")
}

func TestRouterGatewayPassSharedCertificateMoveOutListenerSetRefused(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := sharedPassIngress("7", "a.example.com", "b.example.com")
	web.Spec.TLS[0].SecretName = "wild"
	h.ingress(web)
	h.add(certTestSecret("rack-myapp", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.example.com"))))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	named := []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-myapp"}}
	require.Equal(t, named, sharedPassRefs(t, h))

	h.dc.PrependReactor("create", "referencegrants", sharedPassRefused("referencegrants", "rack-other"))
	h.dc.PrependReactor("create", "listenersets", sharedPassRefused("listenersets", "rack-other"))

	h.add(certTestSecret("rack-other", "exact", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "c.example.com"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-other", "other", "c.example.com", "exact"))

	for i := 0; i < 3; i++ {
		require.NoError(t, h.pass())

		require.Equal(t, named, sharedPassRefs(t, h), "pass %d", i)
		require.Empty(t, sharedPassListenerSets(t, h), "pass %d", i)
		require.Contains(t, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"), sharedTestGateway("https"))
		sharedPassServed(t, h, "a.example.com", "b.example.com")

		st, ok := h.status()
		require.True(t, ok)
		require.Contains(t, st.Blocked, `other/other: ListenerSet `+listenerSetName(routerGatewayPublic, "c.example.com")+` was rejected: listenersets.gateway.networking.k8s.io "`+listenerSetName(routerGatewayPublic, "c.example.com")+`" is forbidden: denied by admission policy`)

		if i > 0 {
			require.Equal(t, []string{"create referencegrants rack-other/router-certificates"}, passTestWrites(h.dc.Actions()), "pass %d", i)
		}

		keptPassSettle(t, h)
	}
}

func TestRouterGatewayPassSharedCertificateMoveOutCreateFails(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := sharedPassIngress("7", "a.example.com", "b.example.com")
	web.Spec.TLS[0].SecretName = "wild"
	h.ingress(web)
	h.add(certTestSecret("rack-myapp", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.example.com"))))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	named := []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-myapp"}}

	failed := false
	h.dc.PrependReactor("create", "listenersets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if failed || passTestDryRun(a) || a.GetNamespace() != "rack-other" {
			return false, nil, nil
		}
		failed = true
		return true, nil, ae.NewInternalError(errors.New("etcdserver: request timed out"))
	})
	h.dc.PrependReactor("create", "referencegrants", sharedPassRefused("referencegrants", "rack-other"))

	h.add(certTestSecret("rack-other", "exact", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "c.example.com"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-other", "other", "c.example.com", "exact"))

	require.NoError(t, h.pass())

	st, ok := h.status()
	require.True(t, ok)
	require.Contains(t, st.Message, "etcdserver: request timed out")

	created := []string{}
	for _, w := range passTestWrites(h.dc.Actions()) {
		if strings.HasPrefix(w, "create listenersets rack-myapp/") {
			created = append(created, "delete"+strings.TrimPrefix(w, "create"))
		}
	}
	require.NotEmpty(t, created)
	require.Subset(t, h.deleted(), created)
	require.Equal(t, named, sharedPassRefs(t, h))
	require.Empty(t, sharedPassListenerSets(t, h))
	require.Contains(t, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"), sharedTestGateway("https"))
	sharedPassServed(t, h, "a.example.com", "b.example.com")

	keptPassSettle(t, h)

	require.NoError(t, h.pass())

	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
	require.Equal(t, []string{"rack-myapp/a.example.com=wild", "rack-myapp/b.example.com=wild", "rack-other/c.example.com=exact"}, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, "a.example.com", "b.example.com", "c.example.com")
}

func TestRouterGatewayPassSharedCertificateMoveInRouteRefused(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	for _, ns := range []string{"rack-a", "rack-b"} {
		host := ns[len(ns)-1:] + ".w.test"
		h.ingress(keptPassIngress(ns, "web", host, "own"))
		h.add(certTestSecret(ns, "own", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, host))))
	}
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	h.dc.PrependReactor("update", "httproutes", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == "rack-b" {
			return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.networking.k8s.io", Kind: "HTTPRoute"}, applyActionName(a), nil)
		}
		return false, nil, nil
	})

	h.add(certTestSecret("rack-other", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.w.test"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-other", "other", "c.w.test", "wild"))

	for i := 0; i < 3; i++ {
		require.NoError(t, h.pass())

		writes := passTestWrites(h.dc.Actions())
		require.False(t, slices.ContainsFunc(writes, func(w string) bool {
			return strings.Contains(w, " referencegrants ") || strings.HasPrefix(w, "update httproutes ") || strings.Contains(w, " gateways ")
		}), "pass %d %q", i, writes)
		if i > 0 {
			require.Empty(t, writes, "pass %d", i)
		}

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h), "pass %d", i)
		require.Equal(t, []string{"rack-a/a.w.test=own", "rack-b/b.w.test=own", "rack-other/c.w.test=wild"}, sharedPassListenerSets(t, h), "pass %d", i)
		sharedPassServed(t, h, "a.w.test", "b.w.test", "c.w.test")

		st, ok := h.status()
		require.True(t, ok)
		require.Contains(t, st.Blocked, `b/web: HTTPRoute web-https was rejected: HTTPRoute.gateway.networking.k8s.io "web-https" is invalid`, "pass %d", i)

		keptPassSettle(t, h)
	}
}

func sharedPassSecretRef(namespace, name string) map[string]interface{} {
	return map[string]interface{}{"kind": "Secret", "name": name, "namespace": namespace}
}

func sharedPassRefusePolicy(t *testing.T, h *passTestHarness, namespace, host, secret string) *bool {
	t.Helper()

	refused := true
	h.dc.PrependReactor("update", "backendtrafficpolicies", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if refused && a.GetNamespace() == namespace {
			return true, nil, ae.NewInvalid(schema.GroupKind{Group: "gateway.envoyproxy.io", Kind: "BackendTrafficPolicy"}, "web-https", nil)
		}
		return false, nil, nil
	})

	ing := keptPassIngress(namespace, "web", host, secret)
	ing.Annotations = map[string]string{nginxAnnotationPrefix + "proxy-read-timeout": "120"}
	ing.ResourceVersion = "8"
	h.ingress(ing)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	return &refused
}

var sharedPassExistingHosts = []string{"a.example.com", "b.example.com", "c.site.org", "d.other.org", "e.other.org"}

func sharedPassExistingRack(t *testing.T, wildNames ...string) *passTestHarness {
	t.Helper()

	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	wild := certTestValid(t, wildNames...)
	for _, ns := range []string{"rack-a", "rack-b"} {
		h.ingress(keptPassIngress(ns, "web", ns[len(ns)-1:]+".example.com", "wild"))
		h.add(certTestSecret(ns, "wild", "11", corev1.SecretTypeTLS, certTestData(wild)))
	}

	other := certTestValid(t, "*.other.org")
	for _, ns := range []string{"rack-d", "rack-e"} {
		h.ingress(keptPassIngress(ns, "web", ns[len(ns)-1:]+".other.org", "oth"))
		h.add(certTestSecret(ns, "oth", "11", corev1.SecretTypeTLS, certTestData(other)))
	}

	h.ingress(keptPassIngress("rack-c", "web", "c.site.org", "own"))
	h.add(certTestSecret("rack-c", "own", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "c.site.org"))))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-a", "wild"), sharedPassSecretRef("rack-d", "oth")}, sharedPassRefs(t, h))
	require.Equal(t, []string{"rack-c/c.site.org=own"}, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, sharedPassExistingHosts...)

	return h
}

func sharedPassSwitchExisting(t *testing.T, h *passTestHarness, secret string, names ...string) {
	t.Helper()

	h.add(certTestSecret("rack-c", secret, "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, names...))))
	certTestSync(t, h)

	ing := keptPassIngress("rack-c", "web", "c.site.org", secret)
	ing.ResourceVersion = "8"
	h.ingress(ing)
}

func sharedPassWaiting(t *testing.T, h *passTestHarness, i int) {
	t.Helper()

	require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-a", "wild"), sharedPassSecretRef("rack-d", "oth")}, sharedPassRefs(t, h), "pass %d", i)
	require.Equal(t, []string{"rack-c/c.site.org=own"}, sharedPassListenerSets(t, h), "pass %d", i)
	require.False(t, slices.ContainsFunc(passTestWrites(h.dc.Actions()), func(w string) bool { return strings.HasPrefix(w, "update listenersets ") }), "pass %d", i)
	sharedPassServed(t, h, sharedPassExistingHosts...)
}

func TestRouterGatewayPassSharedCertificateExistingListenerSetGatewayRefused(t *testing.T) {
	h := sharedPassExistingRack(t, "*.example.com")

	refused := true
	h.dc.PrependReactor("update", "gateways", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if !refused {
			return false, nil, nil
		}
		return sharedPassRefused("gateways", "")(a)
	})

	sharedPassSwitchExisting(t, h, "joined", "c.site.org", "x.example.com")

	for i := 0; i < 3; i++ {
		require.NoError(t, h.pass())
		sharedPassWaiting(t, h, i)
		keptPassSettle(t, h)
	}

	refused = false

	require.NoError(t, h.pass())
	require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-a", "wild"), sharedPassSecretRef("rack-c", "joined"), sharedPassSecretRef("rack-d", "oth")}, sharedPassRefs(t, h))
	require.Empty(t, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, sharedPassExistingHosts...)
	keptPassSettle(t, h)

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))
}

func TestRouterGatewayPassSharedCertificateExistingListenerSetHeldRoute(t *testing.T) {
	h := sharedPassExistingRack(t, "*.example.com", "example.com")
	refused := sharedPassRefusePolicy(t, h, "rack-b", "b.example.com", "wild")

	sharedPassSwitchExisting(t, h, "apex", "c.site.org", "example.com")

	for i := 0; i < 2; i++ {
		require.NoError(t, h.pass())
		sharedPassWaiting(t, h, i)
		keptPassSettle(t, h)
	}

	*refused = false

	require.NoError(t, h.pass())
	require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-d", "oth")}, sharedPassRefs(t, h))
	require.Equal(t, []string{"rack-a/a.example.com=wild", "rack-b/b.example.com=wild", "rack-c/c.site.org=apex"}, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, sharedPassExistingHosts...)
	keptPassSettle(t, h)

	require.NoError(t, h.pass())
	require.Equal(t, []string{"delete referencegrants rack-a/router-certificates"}, passTestWrites(h.dc.Actions()))
	keptPassSettle(t, h)

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))
}

func TestRouterGatewayPassSharedCertificateExistingListenerSetPreviousSecretDeleted(t *testing.T) {
	h := sharedPassExistingRack(t, "*.example.com", "example.com")
	sharedPassRefusePolicy(t, h, "rack-b", "b.example.com", "wild")

	require.NoError(t, h.kk.Tracker().Delete(certTestSecrets, "rack-c", "own"))
	sharedPassSwitchExisting(t, h, "apex", "c.site.org", "example.com")

	require.NoError(t, h.pass())

	require.Contains(t, passTestWrites(h.dc.Actions()), "update listenersets rack-c/"+listenerSetName(routerGatewayPublic, "c.site.org"))
	require.Equal(t, []string{"rack-c/c.site.org=apex"}, sharedPassListenerSets(t, h))
	require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-a", "wild"), sharedPassSecretRef("rack-d", "oth")}, sharedPassRefs(t, h))
}

func TestRouterGatewayPassSharedCertificateExistingListenerSetWriteFails(t *testing.T) {
	ready := func(t *testing.T) *passTestHarness {
		t.Helper()

		h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

		wild := certTestValid(t, "*.example.com", "example.com")
		for _, ns := range []string{"rack-x", "rack-y"} {
			h.ingress(keptPassIngress(ns, "web", ns[len(ns)-1:]+".example.com", "wild"))
			h.add(certTestSecret(ns, "wild", "11", corev1.SecretTypeTLS, certTestData(wild)))
		}
		for _, ns := range []string{"rack-c", "rack-d"} {
			host := ns[len(ns)-1:] + ".site.org"
			h.ingress(keptPassIngress(ns, "web", host, "own"))
			h.add(certTestSecret(ns, "own", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, host))))
		}
		certTestSync(t, h)

		require.NoError(t, h.pass())
		keptPassSettle(t, h)

		require.Equal(t, []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-x", "wild")}, sharedPassRefs(t, h))
		require.Equal(t, []string{"rack-c/c.site.org=own", "rack-d/d.site.org=own"}, sharedPassListenerSets(t, h))

		for _, ns := range []string{"rack-c", "rack-d"} {
			host := ns[len(ns)-1:] + ".site.org"
			h.add(certTestSecret(ns, "apex", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, host, "example.com"))))
			ing := keptPassIngress(ns, "web", host, "apex")
			ing.ResourceVersion = "8"
			h.ingress(ing)
		}
		certTestSync(t, h)

		return h
	}

	failOnce := func(h *passTestHarness, verb, namespace string) {
		failed := false
		h.dc.PrependReactor(verb, "listenersets", func(a k8stesting.Action) (bool, runtime.Object, error) {
			if failed || passTestDryRun(a) || a.GetNamespace() != namespace {
				return false, nil, nil
			}
			failed = true
			return true, nil, ae.NewInternalError(errors.New("etcdserver: request timed out"))
		})
	}

	hosts := []string{"x.example.com", "y.example.com", "c.site.org", "d.site.org"}
	kept := []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-x", "wild")}

	converge := func(t *testing.T, h *passTestHarness) {
		t.Helper()

		keptPassSettle(t, h)
		require.NoError(t, h.pass())

		require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
		require.Equal(t, []string{"rack-c/c.site.org=apex", "rack-d/d.site.org=apex", "rack-x/x.example.com=wild", "rack-y/y.example.com=wild"}, sharedPassListenerSets(t, h))
		sharedPassServed(t, h, hosts...)
	}

	t.Run("a create fails", func(t *testing.T) {
		h := ready(t)
		failOnce(h, "create", "rack-y")

		require.NoError(t, h.pass())

		require.Equal(t, kept, sharedPassRefs(t, h))
		require.Equal(t, []string{"rack-c/c.site.org=own", "rack-d/d.site.org=own"}, sharedPassListenerSets(t, h))
		require.False(t, slices.ContainsFunc(passTestWrites(h.dc.Actions()), func(w string) bool { return strings.HasPrefix(w, "update listenersets ") }))
		sharedPassServed(t, h, hosts...)

		converge(t, h)
	})

	t.Run("an update fails", func(t *testing.T) {
		h := ready(t)
		failOnce(h, "update", "rack-d")

		require.NoError(t, h.pass())

		require.Subset(t, h.deleted(), []string{
			"delete listenersets rack-x/" + listenerSetName(routerGatewayPublic, "x.example.com"),
			"delete listenersets rack-y/" + listenerSetName(routerGatewayPublic, "y.example.com"),
		})
		require.Equal(t, kept, sharedPassRefs(t, h))
		require.Equal(t, []string{"rack-c/c.site.org=apex", "rack-d/d.site.org=own"}, sharedPassListenerSets(t, h))

		converge(t, h)
	})
}

func TestRouterGatewayPassSharedCertificateMoveOutJoinedByListenerSet(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	for _, wc := range []struct{ secret, domain string }{{"wa", "a.test"}, {"wb", "b.test"}} {
		cert := certTestValid(t, "*."+wc.domain)
		for _, app := range []string{wc.domain[:1] + "1", wc.domain[:1] + "2"} {
			h.ingress(keptPassIngress("rack-"+app, "web", app+"."+wc.domain, wc.secret))
			h.add(certTestSecret("rack-"+app, wc.secret, "11", corev1.SecretTypeTLS, certTestData(cert)))
		}
	}
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	kept := []interface{}{sharedPassDefault(), sharedPassSecretRef("rack-a1", "wa"), sharedPassSecretRef("rack-b1", "wb")}
	require.Equal(t, kept, sharedPassRefs(t, h))

	policy := sharedPassRefusePolicy(t, h, "rack-b2", "b2.b.test", "wb")

	grant := true
	h.dc.PrependReactor("create", "referencegrants", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if !grant {
			return false, nil, nil
		}
		return sharedPassRefused("referencegrants", "rack-n")(a)
	})

	h.add(certTestSecret("rack-n", "both", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "n.a.test", "n.b.test"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-n", "web", "n.a.test", "both"))

	hosts := []string{"a1.a.test", "a2.a.test", "b1.b.test", "b2.b.test", "n.a.test"}

	for i := 0; i < 2; i++ {
		require.NoError(t, h.pass())

		require.Equal(t, kept, sharedPassRefs(t, h), "pass %d", i)
		require.Empty(t, sharedPassListenerSets(t, h), "pass %d", i)
		sharedPassServed(t, h, hosts...)

		keptPassSettle(t, h)
	}

	*policy = false

	require.NoError(t, h.pass())
	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
	require.Equal(t, []string{"rack-a1/a1.a.test=wa", "rack-a2/a2.a.test=wa", "rack-b1/b1.b.test=wb", "rack-b2/b2.b.test=wb", "rack-n/n.a.test=both"}, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, hosts...)
	keptPassSettle(t, h)

	grant = false

	require.NoError(t, h.pass())
	require.Equal(t, append(slices.Clone(kept), sharedPassSecretRef("rack-n", "both")), sharedPassRefs(t, h))
	require.Empty(t, sharedPassListenerSets(t, h))
	sharedPassServed(t, h, hosts...)
	keptPassSettle(t, h)

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))
}
