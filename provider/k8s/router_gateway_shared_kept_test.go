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
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
)

func keptTestStored(refs ...gatewaySecretRef) gatewaySharedInput {
	return gatewaySharedInput{Stored: map[string][]gatewaySecretRef{"router": refs}}
}

func keptTestGrant(t *testing.T, plan gatewayPlan, namespace string) interface{} {
	t.Helper()
	return rgAt(t, rgObject(t, plan, "ReferenceGrant", namespace, "router-certificates"), "spec.to")
}

func keptTestSecret(name string) interface{} {
	return map[string]interface{}{"group": "", "kind": "Secret", "name": name}
}

func TestTranslateSharedKeptCertificate(t *testing.T) {
	wild := sharedTestCert("fp-wild", "*.w.test")
	secrets := map[string]sharedTestSecret{
		"rack-a/wild":           {cert: wild},
		"rack-b/wild":           {cert: wild},
		"rack-a/wild-envoy-tls": {cert: wild, typed: true},
	}
	env := sharedTestEnv(sharedTestNow, secrets)
	named := gatewaySecretRef{Namespace: "rack-a", Name: "wild-envoy-tls"}

	a := sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test")
	b := sharedTestIngress("rack-b", "web", 2, "wild", "b.w.test")

	both := translateIngresses([]*networkingv1.Ingress{a, b}, env)
	require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, both.Certificates)

	stable, _ := translateIngressesShared([]*networkingv1.Ingress{a, b}, env, keptTestStored(named))
	require.Equal(t, both, stable)

	for _, tt := range []struct {
		name string
		left *networkingv1.Ingress
		host string
	}{
		{"the other ingress removed", a, "a.w.test"},
		{"the ingress beside the named secret removed", b, "b.w.test"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ings := []*networkingv1.Ingress{tt.left}

			plan, groups := translateIngressesShared(ings, env, keptTestStored(named))

			require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, plan.Certificates)
			require.Equal(t, map[string]string{"router/" + tt.host: tt.left.Namespace + "/web"}, plan.Shared)
			require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
			require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", tt.left.Namespace, "web-https"), "spec.parentRefs"))
			require.Equal(t, []interface{}{keptTestSecret("wild-envoy-tls")}, keptTestGrant(t, plan, "rack-a"))
			require.Nil(t, rgFind(plan, "ReferenceGrant", "rack-b", "router-certificates"))
			require.Equal(t, []gatewaySharedGroup{{Gateway: "router", Hosts: []string{"router/" + tt.host}, Refs: []gatewaySecretRef{named}, Fingerprints: []string{"fp-wild"}}}, groups)
			require.Empty(t, rgResult(t, plan, tt.left.Namespace, "web").Warnings)
			require.Empty(t, rgResult(t, plan, tt.left.Namespace, "web").Blocked)

			without := translateIngresses(ings, env)
			require.Nil(t, without.Certificates)
			require.Nil(t, without.Shared)
			require.Equal(t, "wild-envoy-tls", rgAt(t, rgObject(t, without, "ListenerSet", tt.left.Namespace, listenerSetName("router", tt.host)), "spec.listeners[0].tls.certificateRefs[0].name"))
			require.Equal(t, []interface{}{sharedTestListenerSet(tt.host)}, rgAt(t, rgObject(t, without, "HTTPRoute", tt.left.Namespace, "web-https"), "spec.parentRefs"))
		})
	}

	t.Run("on another gateway", func(t *testing.T) {
		plan, _ := translateIngressesShared([]*networkingv1.Ingress{a}, env, gatewaySharedInput{Stored: map[string][]gatewaySecretRef{"router-internal": {named}}})
		require.Nil(t, plan.Certificates)
		require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
	})
}

func TestTranslateSharedKeptIdentity(t *testing.T) {
	wild := sharedTestCert("fp-wild", "*.w.test")
	other := sharedTestCert("fp-other", "*.w.test")
	foreign := sharedTestCert("fp-foreign", "*.x.test")
	older := *other
	older.NotAfter = sharedTestNow.Add(time.Hour)
	chain := *wild
	chain.ChainNotAfter = sharedTestNow.Add(-time.Minute)

	typed := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test")}
	stored := gatewaySecretRef{Namespace: "rack-system", Name: "wild"}
	renamed := gatewaySecretRef{Namespace: "rack-system", Name: "cert"}
	copied := gatewaySecretRef{Namespace: "rack-a", Name: "wild-envoy-tls"}

	for _, tt := range []struct {
		name    string
		secrets map[string]sharedTestSecret
		stored  gatewaySecretRef
		kept    bool
	}{
		{"same certificate", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: wild, typed: true}}, stored, true},
		{"renewed before the secret the hostname uses", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: other, typed: true}}, stored, true},
		{"renewed before the untyped secret the hostname uses", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-system/wild": {cert: other, typed: true}}, stored, true},
		{"older than the secret the hostname uses", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: &older, typed: true}}, stored, false},
		{"replaced by a certificate for other names", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: foreign, typed: true}}, stored, false},
		{"another name replaced by another certificate", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/cert": {cert: other, typed: true}}, renamed, false},
		{"no longer exists", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}}, stored, false},
		{"not typed", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: wild}}, stored, false},
		{"not usable for the hostname", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: &chain, typed: true}}, stored, false},
		{"copy behind its source", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-a/wild-envoy-tls": {cert: other, typed: true}}, copied, true},
		{"copy gone", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}}, copied, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := sharedTestEnv(sharedTestNow, tt.secrets)
			plan, _ := translateIngressesShared(typed, env, keptTestStored(tt.stored))

			if !tt.kept {
				without := translateIngresses(typed, env)
				require.Nil(t, plan.Certificates)
				require.Nil(t, plan.Shared)
				require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
				require.Equal(t, rgObject(t, without, "ListenerSet", "rack-a", listenerSetName("router", "a.w.test")), rgObject(t, plan, "ListenerSet", "rack-a", listenerSetName("router", "a.w.test")))
				require.Equal(t, rgObject(t, without, "HTTPRoute", "rack-a", "web-https"), rgObject(t, plan, "HTTPRoute", "rack-a", "web-https"))
				return
			}

			require.Equal(t, map[string][]gatewaySecretRef{"router": {tt.stored}}, plan.Certificates)
			require.Equal(t, map[string]string{"router/a.w.test": "rack-a/web"}, plan.Shared)
			require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		})
	}

	t.Run("one stored ref per certificate", func(t *testing.T) {
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/wild": {cert: wild, typed: true}, "rack-b/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: wild, typed: true},
		})
		refs := []gatewaySecretRef{{Namespace: "rack-b", Name: "wild"}, stored, {Namespace: "rack-a", Name: "wild"}}

		plan, _ := translateIngressesShared(typed, env, keptTestStored(refs...))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "wild"}}}, plan.Certificates)

		slices.Reverse(refs)
		reversed, _ := translateIngressesShared(typed, env, keptTestStored(refs...))
		require.Equal(t, plan, reversed)
	})
}

func TestTranslateSharedKeptSecret(t *testing.T) {
	wild := sharedTestCert("fp-wild", "*.w.test")
	secrets := map[string]sharedTestSecret{"rack-b/wild": {cert: wild, typed: true}, "rack-c/wild": {cert: wild, typed: true}}
	ings := []*networkingv1.Ingress{
		sharedTestIngress("rack-b", "web", 1, "wild", "b.w.test"),
		sharedTestIngress("rack-c", "web", 2, "wild", "c.w.test"),
	}
	named := gatewaySecretRef{Namespace: "rack-b", Name: "wild"}

	require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets)).Certificates)

	secrets["rack-a/wild"] = sharedTestSecret{cert: wild, typed: true}
	ings = append(ings, sharedTestIngress("rack-a", "web", 3, "wild", "a.w.test"))
	env := sharedTestEnv(sharedTestNow, secrets)

	require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "wild"}}}, translateIngresses(ings, env).Certificates)

	plan, _ := translateIngressesShared(ings, env, keptTestStored(named))
	require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, plan.Certificates)
	require.Len(t, plan.Shared, 3)
	require.Equal(t, []interface{}{keptTestSecret("wild")}, keptTestGrant(t, plan, "rack-b"))
	require.Nil(t, rgFind(plan, "ReferenceGrant", "rack-a", "router-certificates"))

	reversed, _ := translateIngressesShared(sharedTestReversed(ings), env, keptTestStored(named))
	require.Equal(t, plan, reversed)

	t.Run("a rack namespace secret with the certificate appears", func(t *testing.T) {
		more := map[string]sharedTestSecret{"rack-system/wild": {cert: wild, typed: true}}
		for k, v := range secrets {
			more[k] = v
		}
		env := sharedTestEnv(sharedTestNow, more)

		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-system", Name: "wild"}}}, translateIngresses(ings, env).Certificates)

		plan, _ := translateIngressesShared(ings, env, keptTestStored(named))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, plan.Certificates)
	})

	t.Run("the named secret is deleted", func(t *testing.T) {
		left := map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-c/wild": {cert: wild, typed: true}}
		plan, _ := translateIngressesShared(ings, sharedTestEnv(sharedTestNow, left), keptTestStored(named))

		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "wild"}}}, plan.Certificates)
		require.Equal(t, map[string]string{"router/a.w.test": "rack-a/web", "router/c.w.test": "rack-c/web"}, plan.Shared)
		require.Equal(t, []interface{}{keptTestSecret("wild")}, keptTestGrant(t, plan, "rack-a"))
		require.Equal(t, []interface{}{keptTestSecret("wild")}, keptTestGrant(t, plan, "rack-b"))
	})
}

func keptTestSingles(ns string, n, sec int, ings []*networkingv1.Ingress, secrets map[string]sharedTestSecret) ([]*networkingv1.Ingress, []gatewaySecretRef) {
	refs := []gatewaySecretRef{}

	for i := 0; i < n; i++ {
		name := fmt.Sprintf("k%02d", i)
		host := name + ".kept.test"
		secrets[ns+"/"+name] = sharedTestSecret{cert: sharedTestCert("fp-"+name, host), typed: true}
		ings = append(ings, sharedTestIngress(ns, name, sec+i, name, host))
		refs = append(refs, gatewaySecretRef{Namespace: ns, Name: name})
	}

	return ings, refs
}

func TestTranslateSharedKeptLimit(t *testing.T) {
	t.Run("63 kept certificates and a new component", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{"rack-new/multi": {cert: sharedTestCert("fp-new", "a.new.test", "b.new.test"), typed: true}}
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-new", "web", 1, "multi", "a.new.test", "b.new.test")}
		ings, refs := keptTestSingles("rack-k", 63, 10, ings, secrets)
		env := sharedTestEnv(sharedTestNow, secrets)

		without := translateIngresses(ings, env)
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-new", Name: "multi"}}}, without.Certificates)
		require.Equal(t, 63, rgKindCount(without, "ListenerSet"))

		plan, _ := translateIngressesShared(ings, env, keptTestStored(refs...))
		require.Equal(t, map[string][]gatewaySecretRef{"router": refs}, plan.Certificates)
		require.Len(t, plan.Shared, 63)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
		for _, host := range []string{"a.new.test", "b.new.test"} {
			require.NotNil(t, rgFind(plan, "ListenerSet", "rack-new", listenerSetName("router", host)), host)
		}

		reversed, _ := translateIngressesShared(sharedTestReversed(ings), env, keptTestStored(refs...))
		require.Equal(t, plan, reversed)
	})

	t.Run("a new certificate that overlaps a kept one with room left", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{
			"rack-a/wild":  {cert: sharedTestCert("fp-wild", "*.w.test"), typed: true},
			"rack-b/exact": {cert: sharedTestCert("fp-exact", "b.w.test"), typed: true},
		}
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test")}
		ings, refs := keptTestSingles("rack-k", 61, 10, ings, secrets)
		refs = append(refs, gatewaySecretRef{Namespace: "rack-a", Name: "wild"})
		ings = append(ings, sharedTestIngress("rack-b", "api", 2, "exact", "b.w.test"))
		env := sharedTestEnv(sharedTestNow, secrets)

		plan, groups := translateIngressesShared(ings, env, keptTestStored(refs...))

		want := slices.Concat(refs, []gatewaySecretRef{{Namespace: "rack-b", Name: "exact"}})
		slices.SortFunc(want, gatewayCompareRefs)
		require.Equal(t, map[string][]gatewaySecretRef{"router": want}, plan.Certificates)
		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Contains(t, groups, gatewaySharedGroup{Gateway: "router", Hosts: []string{"router/a.w.test", "router/b.w.test"}, Refs: []gatewaySecretRef{{Namespace: "rack-a", Name: "wild"}, {Namespace: "rack-b", Name: "exact"}}, Fingerprints: []string{"fp-exact", "fp-wild"}})
		require.Equal(t, []interface{}{keptTestSecret("exact")}, keptTestGrant(t, plan, "rack-b"))
	})

	t.Run("a new certificate that does not fit beside a kept one", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{
			"rack-a/wild":  {cert: sharedTestCert("fp-wild", "*.w.test"), typed: true},
			"rack-b/exact": {cert: sharedTestCert("fp-exact", "b.w.test"), typed: true},
		}
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test")}
		ings, kept := keptTestSingles("rack-k", 62, 10, ings, secrets)
		refs := slices.Concat(kept, []gatewaySecretRef{{Namespace: "rack-a", Name: "wild"}})
		ings = append(ings, sharedTestIngress("rack-b", "api", 2, "exact", "b.w.test"))
		env := sharedTestEnv(sharedTestNow, secrets)

		plan, _ := translateIngressesShared(ings, env, keptTestStored(refs...))

		require.Equal(t, map[string][]gatewaySecretRef{"router": kept}, plan.Certificates)
		require.Len(t, plan.Shared, 62)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, "wild", rgAt(t, rgObject(t, plan, "ListenerSet", "rack-a", listenerSetName("router", "a.w.test")), "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Equal(t, "exact", rgAt(t, rgObject(t, plan, "ListenerSet", "rack-b", listenerSetName("router", "b.w.test")), "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Nil(t, rgFind(plan, "ReferenceGrant", "rack-b", "router-certificates"))

		reversed, _ := translateIngressesShared(sharedTestReversed(ings), env, keptTestStored(refs...))
		require.Equal(t, plan, reversed)
	})
}

func TestTranslateSharedKeptExpires(t *testing.T) {
	cert := sharedTestCert("fp-wild", "*.w.test")
	cert.NotAfter = sharedTestNow.Add(time.Minute)
	secrets := map[string]sharedTestSecret{"rack-a/wild": {cert: cert, typed: true}}
	ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test")}
	named := gatewaySecretRef{Namespace: "rack-a", Name: "wild"}

	before, _ := translateIngressesShared(ings, sharedTestEnv(sharedTestNow, secrets), keptTestStored(named))
	require.Equal(t, map[string][]gatewaySecretRef{"router": {named}}, before.Certificates)

	after, groups := translateIngressesShared(ings, sharedTestEnv(sharedTestNow.Add(2*time.Minute), secrets), keptTestStored(named))
	require.Nil(t, after.Certificates)
	require.Nil(t, after.Shared)
	require.Empty(t, groups)
	require.Equal(t, 0, rgKindCount(after, "ListenerSet"))
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, after, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
	require.Equal(t, []string{"certificate wild for a.w.test has expired: served with the default certificate"}, rgResult(t, after, "rack-a", "web").Warnings)
}

func TestTranslateSharedKeptNoStoredGateway(t *testing.T) {
	ings, env := rgSharedFixture()

	plan := translateIngresses(ings, env)
	require.NotEmpty(t, plan.Certificates)

	for _, in := range []gatewaySharedInput{{}, {Stored: map[string][]gatewaySecretRef{}}, {Stored: plan.Certificates}} {
		again, _ := translateIngressesShared(ings, env, in)
		require.Equal(t, plan, again)
	}
}

func keptPassIngress(namespace, name, host, secret string) *networkingv1.Ingress {
	ing := passTestIngress(namespace, name, "nginx", host, nil)
	ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: secret}}
	return ing
}

func keptPassWrites(h *passTestHarness, keep func(string) bool) []string {
	out := []string{}
	for _, w := range passTestWrites(h.dc.Actions()) {
		if keep(w) {
			out = append(out, w)
		}
	}
	return out
}

func keptPassSettle(t *testing.T, h *passTestHarness) {
	t.Helper()
	certTestSync(t, h)
	h.settle()
}

func TestRouterGatewayPassSharedCertificateKept(t *testing.T) {
	ready := func(t *testing.T) (*passTestHarness, map[string]*networkingv1.Ingress) {
		t.Helper()

		h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
		cert := certTestValid(t, "*.w.test")

		ings := map[string]*networkingv1.Ingress{}
		for _, ns := range []string{"rack-a", "rack-b"} {
			ings[ns] = keptPassIngress(ns, "web", ns[len(ns)-1:]+".w.test", "wild")
			h.ingress(ings[ns])
			h.add(certTestSecret(ns, "wild", "11", "", certTestData(cert)))
		}
		certTestSync(t, h)

		require.NoError(t, h.pass())
		keptPassSettle(t, h)

		require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild-envoy-tls", "namespace": "rack-a"}}, sharedPassRefs(t, h))
		require.Equal(t, []interface{}{keptTestSecret("wild-envoy-tls")}, rgAt(t, sharedPassObject(t, h, "ReferenceGrant", "rack-a", "router-certificates"), "spec.to"))

		require.NoError(t, h.pass())
		require.Empty(t, passTestWrites(h.dc.Actions()))
		keptPassSettle(t, h)

		return h, ings
	}

	for _, tt := range []struct {
		name, removed, left, host string
	}{
		{"the other ingress removed", "rack-b", "rack-a", "a.w.test"},
		{"the ingress beside the named copy removed", "rack-a", "rack-b", "b.w.test"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, ings := ready(t)
			grant := sharedPassObject(t, h, "ReferenceGrant", "rack-a", "router-certificates")
			gateway := sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic)

			require.NoError(t, h.st.ingresses.Delete(ings[tt.removed]))
			require.NoError(t, h.pass())

			writes := passTestWrites(h.dc.Actions())
			require.ElementsMatch(t, []string{
				"delete httproutes " + tt.removed + "/web-https",
				"delete httproutes " + tt.removed + "/web-redirect",
				"delete backendtrafficpolicies " + tt.removed + "/web-https",
			}, writes)
			require.Empty(t, certTestCalls(h, "wild", "wild-envoy-tls"))

			require.Equal(t, gateway, sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic))
			require.Equal(t, grant, sharedPassObject(t, h, "ReferenceGrant", "rack-a", "router-certificates"))
			require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", tt.left, "web-https"), "spec.parentRefs"))
			require.Nil(t, sharedPassObject(t, h, "ListenerSet", tt.left, listenerSetName(routerGatewayPublic, tt.host)))
			sharedPassServed(t, h, tt.host)

			st, ok := h.status()
			require.True(t, ok)
			require.Empty(t, st.Warnings)
			require.Empty(t, st.Blocked)

			keptPassSettle(t, h)

			require.NoError(t, h.st.ingresses.Delete(ings[tt.left]))
			require.NoError(t, h.pass())

			require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
			require.Contains(t, passTestWrites(h.dc.Actions()), "update gateways rack-system/router")
			require.NotNil(t, sharedPassObject(t, h, "ReferenceGrant", "rack-a", "router-certificates"), "kept while the stored gateway names the copy")
			_, ok = certTestStored(t, h, "rack-a", "wild-envoy-tls")
			require.True(t, ok)

			keptPassSettle(t, h)

			require.NoError(t, h.pass())
			require.ElementsMatch(t, []string{"delete referencegrants rack-a/router-certificates", "delete secrets rack-a/wild-envoy-tls"}, h.deleted())
		})
	}
}

func TestRouterGatewayPassSharedCertificateKeptWithoutGatewayCache(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	cert := certTestValid(t, "*.w.test")

	ings := []*networkingv1.Ingress{keptPassIngress("rack-a", "web", "a.w.test", "wild"), keptPassIngress("rack-b", "web", "b.w.test", "wild")}
	h.ingress(ings...)
	for _, ns := range []string{"rack-a", "rack-b"} {
		h.add(certTestSecret(ns, "wild", "11", corev1.SecretTypeTLS, certTestData(cert)))
	}
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	gateway := sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic)
	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-a"}}, sharedPassRefs(t, h))

	delete(h.st.stores, routerGatewayGVRs["Gateway"])
	require.NoError(t, h.st.ingresses.Delete(ings[1]))
	require.NoError(t, h.pass())

	require.Equal(t, gateway, sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic))
	require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-a", listenerSetName(routerGatewayPublic, "a.w.test")))
	require.ElementsMatch(t, []string{
		"delete httproutes rack-b/web-https",
		"delete httproutes rack-b/web-redirect",
		"delete backendtrafficpolicies rack-b/web-https",
	}, passTestWrites(h.dc.Actions()))

	h.dc.PrependReactor("get", "gateways", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, ae.NewInternalError(errors.New("etcdserver: request timed out"))
	})
	h.dc.ClearActions()

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))

	st, ok := h.status()
	require.True(t, ok)
	require.Contains(t, st.Message, "envoy-gateway translate: ")
	require.Contains(t, st.Message, "etcdserver: request timed out")
}

func TestRouterGatewayPassSharedCertificateKeptRenewal(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	old := certTestValid(t, "*.w.test")
	ings := map[string]*networkingv1.Ingress{}
	for _, ns := range []string{"rack-a", "rack-b"} {
		ings[ns] = keptPassIngress(ns, "web", ns[len(ns)-1:]+".w.test", "cert-x")
		h.ingress(ings[ns])
		h.add(certTestSecret(ns, "cert-x", "11", corev1.SecretTypeTLS, certTestData(old)))
	}
	h.add(certTestSecret("rack-system", "cert-x", "11", corev1.SecretTypeTLS, certTestData(old)))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	named := []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "cert-x"}}
	require.Equal(t, named, sharedPassRefs(t, h))

	require.NoError(t, h.st.ingresses.Delete(ings["rack-b"]))
	require.NoError(t, h.pass())
	keptPassSettle(t, h)
	require.Equal(t, named, sharedPassRefs(t, h))

	renewed := certTestValid(t, "*.w.test")
	require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-system", "cert-x", "12", corev1.SecretTypeTLS, certTestData(renewed)), "rack-system"))
	certTestSync(t, h)

	require.NoError(t, h.pass())

	require.Empty(t, passTestWrites(h.dc.Actions()))
	require.Equal(t, named, sharedPassRefs(t, h))
	require.Nil(t, sharedPassObject(t, h, "ListenerSet", "rack-a", listenerSetName(routerGatewayPublic, "a.w.test")))
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
	keptPassSettle(t, h)

	require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-a", "cert-x", "12", corev1.SecretTypeTLS, certTestData(renewed)), "rack-a"))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))
	require.Equal(t, named, sharedPassRefs(t, h))
	sharedPassServed(t, h, "a.w.test")
}

func TestRouterGatewayPassSharedCertificateMoveOutHeld(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := sharedPassIngress("7", "a.example.com", "b.example.com")
	web.Spec.TLS[0].SecretName = "wild"
	h.ingress(web)
	h.add(certTestSecret("rack-myapp", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.example.com"))))
	certTestSync(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)
	require.Equal(t, []interface{}{sharedPassDefault(), map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-myapp"}}, sharedPassRefs(t, h))

	h.dc.PrependReactor("create", "referencegrants", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == "rack-other" {
			return true, nil, ae.NewForbidden(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "referencegrants"}, "router-certificates", errors.New("denied by admission policy"))
		}
		return false, nil, nil
	})

	h.add(certTestSecret("rack-other", "exact", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "c.example.com"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-other", "other", "c.example.com", "exact"))

	require.NoError(t, h.pass())

	lsA := listenerSetName(routerGatewayPublic, "a.example.com")
	lsB := listenerSetName(routerGatewayPublic, "b.example.com")
	require.Equal(t, []string{
		"update httproutes rack-myapp/web-https",
		"create listenersets rack-myapp/" + min(lsA, lsB),
		"create listenersets rack-myapp/" + max(lsA, lsB),
		"update gateways rack-system/router",
		"update httproutes rack-myapp/web-https",
	}, keptPassWrites(h, func(w string) bool { return strings.Contains(w, " rack-myapp/") || strings.Contains(w, " gateways ") }))
	require.Equal(t, [][]interface{}{
		{sharedTestListenerSet("a.example.com"), sharedTestListenerSet("b.example.com"), sharedTestGateway("https")},
		{sharedTestListenerSet("a.example.com"), sharedTestListenerSet("b.example.com")},
	}, sharedPassRouteParents(t, h, "web-https"))
	require.Equal(t, []interface{}{sharedPassDefault()}, sharedPassRefs(t, h))
	sharedPassServed(t, h, "a.example.com", "b.example.com", "c.example.com")

	st, ok := h.status()
	require.True(t, ok)
	require.Contains(t, st.Blocked, `rack: ReferenceGrant router-certificates was rejected: referencegrants.gateway.networking.k8s.io "router-certificates" is forbidden: denied by admission policy`)
}

func keptPassGatewayRefs(t *testing.T, h *passTestHarness, refs []gatewaySecretRef) {
	t.Helper()

	gw := sharedPassObject(t, h, "Gateway", "rack-system", routerGatewayPublic)
	require.NotNil(t, gw)

	list := []interface{}{sharedPassDefault()}
	for _, r := range refs {
		list = append(list, map[string]interface{}{"kind": "Secret", "name": r.Name, "namespace": r.Namespace})
	}

	listeners, ok := rgAt(t, gw, "spec.listeners").([]interface{})
	require.True(t, ok)
	https, ok := listeners[1].(map[string]interface{})
	require.True(t, ok)
	require.NoError(t, unstructured.SetNestedSlice(https, list, "tls", "certificateRefs"))
	require.NoError(t, unstructured.SetNestedSlice(gw.Object, listeners, "spec", "listeners"))

	_, err := h.dc.Resource(routerGatewayGVRs["Gateway"]).Namespace("rack-system").Update(context.Background(), gw, am.UpdateOptions{})
	require.NoError(t, err)
}

func TestRouterGatewayPassSharedCertificateMoveOutLimit(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	require.NoError(t, h.pass())
	h.settle()

	kept := passTestIngress("rack-k", "kept", "nginx", "k00.kept.test", nil)
	kept.Spec.Rules = nil
	refs := []gatewaySecretRef{{Namespace: "rack-a", Name: "wild"}}

	for i := 0; i < 62; i++ {
		name := fmt.Sprintf("k%02d", i)
		host := name + ".kept.test"
		rule := *passTestIngress("rack-k", "kept", "nginx", host, nil).Spec.Rules[0].DeepCopy()
		kept.Spec.Rules = append(kept.Spec.Rules, rule)
		kept.Spec.TLS = append(kept.Spec.TLS, networkingv1.IngressTLS{Hosts: []string{host}, SecretName: name})
		h.add(certTestSecret("rack-k", name, "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, host))))
		refs = append(refs, gatewaySecretRef{Namespace: "rack-k", Name: name})
	}

	h.add(certTestSecret("rack-a", "wild", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "*.w.test"))))
	h.ingress(keptPassIngress("rack-a", "web", "a.w.test", "wild"), kept)

	keptPassGatewayRefs(t, h, refs)
	keptPassSettle(t, h)

	require.NoError(t, h.pass())
	keptPassSettle(t, h)

	require.Len(t, sharedPassRefs(t, h), 64)
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, sharedPassObject(t, h, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))

	require.NoError(t, h.pass())
	require.Empty(t, passTestWrites(h.dc.Actions()))
	keptPassSettle(t, h)

	h.add(certTestSecret("rack-b", "exact", "11", corev1.SecretTypeTLS, certTestData(certTestValid(t, "b.w.test"))))
	certTestSync(t, h)
	h.ingress(keptPassIngress("rack-b", "api", "b.w.test", "exact"))

	require.NoError(t, h.pass())

	require.Equal(t, []string{
		"update httproutes rack-a/web-https",
		"create listenersets rack-a/" + listenerSetName(routerGatewayPublic, "a.w.test"),
		"update gateways rack-system/router",
		"update httproutes rack-a/web-https",
	}, keptPassWrites(h, func(w string) bool { return strings.Contains(w, " rack-a/") || strings.Contains(w, " gateways ") }))
	require.Empty(t, keptPassWrites(h, func(w string) bool { return strings.Contains(w, " rack-k/") }))

	got := sharedPassRefs(t, h)
	require.Len(t, got, 63)
	require.NotContains(t, got, map[string]interface{}{"kind": "Secret", "name": "wild", "namespace": "rack-a"})
	require.Equal(t, "exact", rgAt(t, sharedPassObject(t, h, "ListenerSet", "rack-b", listenerSetName(routerGatewayPublic, "b.w.test")), "spec.listeners[0].tls.certificateRefs[0].name"))
	sharedPassServed(t, h, "a.w.test", "b.w.test", "k00.kept.test", "k61.kept.test")
}
