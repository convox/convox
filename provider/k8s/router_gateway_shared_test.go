package k8s

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func sharedTestEnvoyOverlap(cert1, cert2 []string) bool {
	for _, dns1 := range cert1 {
		for _, dns2 := range cert2 {
			if sharedTestEnvoyMatches(dns1, dns2) || sharedTestEnvoyMatches(dns2, dns1) {
				return true
			}
		}
	}
	return false
}

func sharedTestEnvoyMatches(this, other string) bool {
	wildcard := func(h string) bool { return len(h) > 1 && h[0] == '*' }
	if wildcard(other) && !wildcard(this) {
		return strings.HasSuffix(this, other[1:]) && !strings.Contains(strings.TrimSuffix(this, other[1:]), ".")
	}
	return this == other
}

func sharedTestEnvoyGroups(names [][]string) []int {
	out := make([]int, len(names))
	for i := range out {
		out[i] = i
	}

	for changed := true; changed; {
		changed = false
		for i := range names {
			for j := range names {
				if out[i] != out[j] && sharedTestEnvoyOverlap(names[i], names[j]) {
					low := min(out[i], out[j])
					high := max(out[i], out[j])
					for k := range out {
						if out[k] == high {
							out[k] = low
						}
					}
					changed = true
				}
			}
		}
	}

	return out
}

func TestGatewayOverlapGroupsMatchesEnvoyGateway(t *testing.T) {
	for _, tt := range []struct {
		a, b    []string
		overlap bool
	}{
		{[]string{"a.w.test"}, []string{"a.w.test"}, true},
		{[]string{"a.w.test"}, []string{"b.w.test"}, false},
		{[]string{"*.w.test"}, []string{"a.w.test"}, true},
		{[]string{"a.w.test"}, []string{"*.w.test"}, true},
		{[]string{"*.w.test"}, []string{"*.w.test"}, true},
		{[]string{"*.w.test"}, []string{"a.b.w.test"}, false},
		{[]string{"*.b.w.test"}, []string{"a.b.w.test"}, true},
		{[]string{"*.w.test"}, []string{"*.b.w.test"}, false},
		{[]string{"*.w.test"}, []string{"w.test"}, false},
		{[]string{"*.test"}, []string{"w.test"}, true},
		{[]string{"A.w.test"}, []string{"a.w.test"}, false},
		{[]string{"*.W.test"}, []string{"a.w.test"}, false},
		{[]string{"*.w.test"}, []string{"A.w.test"}, true},
		{[]string{"*w.test"}, []string{"aw.test"}, true},
		{[]string{"*w.test"}, []string{"w.test"}, true},
		{[]string{"*w.test"}, []string{"a.w.test"}, false},
		{[]string{"*"}, []string{"a.w.test"}, false},
		{[]string{"*"}, []string{"*"}, true},
		{[]string{"**"}, []string{"*"}, true},
		{[]string{"a.w.test", "b.example.com"}, []string{"c.example.org", "b.example.com"}, true},
		{[]string{"a.example.com"}, []string{"a.example.org"}, false},
		{[]string{}, []string{"a.w.test"}, false},
		{[]string{"a.w.test."}, []string{"a.w.test"}, false},
		{[]string{"*.w.test"}, []string{".w.test"}, true},
	} {
		t.Run(fmt.Sprintf("%v %v", tt.a, tt.b), func(t *testing.T) {
			require.Equal(t, tt.overlap, sharedTestEnvoyOverlap(tt.a, tt.b), "table against envoy-gateway")
			groups := gatewayOverlapGroups([][]string{tt.a, tt.b})
			require.Equal(t, tt.overlap, groups[0] == groups[1])
		})
	}

	names := []string{
		"a.w.test", "b.w.test", "*.w.test", "*.b.w.test", "a.b.w.test", "w.test", "*.test",
		"A.w.test", "*.W.test", "*w.test", "aw.test", "*", "**", "a.w.test.", ".w.test",
		"unrelated.example.com", "*.example.com", "x.y.example.com",
	}

	sets := [][]string{}
	for _, a := range names {
		sets = append(sets, []string{a})
		for _, b := range names {
			if a < b {
				sets = append(sets, []string{a, b})
			}
		}
	}

	for i := range sets {
		for j := range sets {
			groups := gatewayOverlapGroups([][]string{sets[i], sets[j]})
			require.Equal(t, sharedTestEnvoyOverlap(sets[i], sets[j]), groups[0] == groups[1], "%v %v", sets[i], sets[j])
		}
	}

	for start := 0; start < len(sets); start += 37 {
		chunk := sets[start:min(start+37, len(sets))]
		require.Equal(t, sharedTestEnvoyGroups(chunk), gatewayOverlapGroups(chunk), "sets from %d", start)
	}
}

var sharedTestNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type sharedTestSecret struct {
	cert  *gatewayCertificate
	typed bool
}

func sharedTestCert(fingerprint string, names ...string) *gatewayCertificate {
	return &gatewayCertificate{Valid: true, NotBefore: sharedTestNow.Add(-time.Hour), NotAfter: sharedTestNow.Add(24 * time.Hour), Names: names, Fingerprint: fingerprint}
}

func sharedTestEnv(now time.Time, secrets map[string]sharedTestSecret) gatewayEnv {
	return gatewayEnv{
		RackNamespace: "rack-system",
		Now:           now,
		SecretExists:  func(namespace, name string) bool { _, ok := secrets[namespace+"/"+name]; return ok },
		Certificate:   func(namespace, name string) *gatewayCertificate { return secrets[namespace+"/"+name].cert },
		SecretCopy: func(namespace, name string) string {
			if s, ok := secrets[namespace+"/"+name]; ok && !s.typed {
				return name + "-envoy-tls"
			}
			return ""
		},
		ExternalName: func(string, string) string { return "" },
	}
}

func sharedTestIngress(namespace, name string, sec int, secret string, hosts ...string) *networkingv1.Ingress {
	ing := passTestIngress(namespace, name, "nginx", hosts[0], nil)
	ing.CreationTimestamp = am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC))
	for _, host := range hosts[1:] {
		rule := *ing.Spec.Rules[0].DeepCopy()
		rule.Host = host
		ing.Spec.Rules = append(ing.Spec.Rules, rule)
	}
	if secret != "" {
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: hosts, SecretName: secret}}
	}
	return ing
}

func sharedTestGateway(section string) map[string]interface{} {
	return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": section}
}

func sharedTestListenerSet(host string) map[string]interface{} {
	return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": listenerSetName("router", host), "sectionName": "https"}
}

func sharedTestReversed(ings []*networkingv1.Ingress) []*networkingv1.Ingress {
	out := slices.Clone(ings)
	slices.Reverse(out)
	return out
}

func TestTranslateSharedCertificates(t *testing.T) {
	t.Run("two hosts on one secret", func(t *testing.T) {
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "multi", "a.example.com", "b.example.com")}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{"rack-a/multi": {cert: sharedTestCert("fp-multi", "a.example.com", "b.example.com"), typed: true}})

		plan := translateIngresses(ings, env)

		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "multi"}}}, plan.Certificates)
		require.Equal(t, map[string]string{"router/a.example.com": "rack-a/web", "router/b.example.com": "rack-a/web"}, plan.Shared)
		require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
		require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-a", "web-redirect"), "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-a", "web-http"))
		require.Empty(t, rgResult(t, plan, "rack-a", "web").Warnings)
		require.Empty(t, rgResult(t, plan, "rack-a", "web").Blocked)
		require.Equal(t, plan, translateIngresses(sharedTestReversed(ings), env))
	})

	t.Run("one wildcard in three namespaces", func(t *testing.T) {
		wild := sharedTestCert("fp-wild", "*.w.test")
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-c", "web", 1, "wild", "c.w.test"),
			sharedTestIngress("rack-a", "web", 2, "wild", "a.w.test"),
			sharedTestIngress("rack-b", "web", 3, "wild", "b.w.test"),
		}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/wild": {cert: wild}, "rack-b/wild": {cert: wild}, "rack-c/wild": {cert: wild}, "rack-system/wild": {cert: wild, typed: true},
		})

		plan := translateIngresses(ings, env)

		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-system", Name: "wild"}}}, plan.Certificates)
		require.Len(t, plan.Shared, 3)
		for _, ns := range []string{"rack-a", "rack-b", "rack-c"} {
			require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", ns, "web-https"), "spec.parentRefs"), ns)
		}
		require.Equal(t, plan, translateIngresses(sharedTestReversed(ings), env))
	})

	t.Run("wildcard and an exact certificate under it", func(t *testing.T) {
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test"),
			sharedTestIngress("rack-b", "api", 2, "exact", "b.w.test"),
		}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/wild":  {cert: sharedTestCert("fp-wild", "*.w.test"), typed: true},
			"rack-b/exact": {cert: sharedTestCert("fp-exact", "b.w.test"), typed: true},
		})

		plan := translateIngresses(ings, env)

		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "wild"}, {Namespace: "rack-b", Name: "exact"}}}, plan.Certificates)
		require.Equal(t, map[string]string{"router/a.w.test": "rack-a/web", "router/b.w.test": "rack-b/api"}, plan.Shared)
		require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-b", "api-https"), "spec.parentRefs"))
	})

	t.Run("two unrelated certificates", func(t *testing.T) {
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-a", "web", 1, "a", "a.example.com"),
			sharedTestIngress("rack-b", "web", 2, "b", "b.example.org"),
		}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/a": {cert: sharedTestCert("fp-a", "a.example.com"), typed: true},
			"rack-b/b": {cert: sharedTestCert("fp-b", "b.example.org"), typed: true},
		})

		plan := translateIngresses(ings, env)

		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
		require.Nil(t, plan.Certificates)
		require.Nil(t, plan.Shared)
		require.Equal(t, []interface{}{sharedTestListenerSet("a.example.com")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
		require.Equal(t, []interface{}{sharedTestListenerSet("b.example.org")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-b", "web-https"), "spec.parentRefs"))
	})

	t.Run("shared certificate expires", func(t *testing.T) {
		cert := sharedTestCert("fp-multi", "a.example.com", "b.example.com")
		cert.NotAfter = sharedTestNow.Add(time.Minute)
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "multi", "a.example.com", "b.example.com")}
		secrets := map[string]sharedTestSecret{"rack-a/multi": {cert: cert, typed: true}}

		before := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "multi"}}}, before.Certificates)

		after := translateIngresses(ings, sharedTestEnv(sharedTestNow.Add(2*time.Minute), secrets))
		require.Nil(t, after.Certificates)
		require.Nil(t, after.Shared)
		require.Equal(t, 0, rgKindCount(after, "ListenerSet"))
		require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, rgObject(t, after, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
		require.Equal(t, []string{
			"certificate multi for a.example.com has expired: served with the default certificate",
			"certificate multi for b.example.com has expired: served with the default certificate",
		}, rgResult(t, after, "rack-a", "web").Warnings)
	})

	t.Run("uncovered rack hostname beside a covered domain", func(t *testing.T) {
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "custom", "web.myapp.rack.example.org", "www.custom.test")}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{"rack-a/custom": {cert: sharedTestCert("fp-custom", "*.custom.test")}})

		plan := translateIngresses(ings, env)

		require.Nil(t, plan.Certificates)
		require.Nil(t, plan.Shared)
		require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
		ls := rgObject(t, plan, "ListenerSet", "rack-a", listenerSetName("router", "www.custom.test"))
		require.Equal(t, "custom-envoy-tls", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Equal(t, []interface{}{sharedTestListenerSet("www.custom.test"), sharedTestGateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-a", "web-https"), "spec.parentRefs"))
	})

	t.Run("same names on two certificates", func(t *testing.T) {
		renewed := sharedTestCert("fp-new", "*.w.test")
		renewed.NotAfter = sharedTestNow.Add(48 * time.Hour)
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test"),
			sharedTestIngress("rack-b", "web", 2, "wild", "b.w.test"),
		}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/wild": {cert: sharedTestCert("fp-old", "*.w.test")},
			"rack-b/wild": {cert: renewed},
		})

		plan := translateIngresses(ings, env)

		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-b", Name: "wild-envoy-tls"}}}, plan.Certificates)
		require.Equal(t, map[string]string{"router/a.w.test": "rack-a/web", "router/b.w.test": "rack-b/web"}, plan.Shared)
	})

	t.Run("certificates that share some names", func(t *testing.T) {
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-a", "web", 1, "pq", "p.w.test"),
			sharedTestIngress("rack-b", "web", 2, "qt", "t.w.test"),
		}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/pq": {cert: sharedTestCert("fp-pq", "p.w.test", "q.w.test"), typed: true},
			"rack-b/qt": {cert: sharedTestCert("fp-qt", "q.w.test", "t.w.test"), typed: true},
		})

		plan := translateIngresses(ings, env)

		require.Nil(t, plan.Certificates)
		require.Nil(t, plan.Shared)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
	})

	t.Run("certificate without names on two hosts", func(t *testing.T) {
		cert := &gatewayCertificate{Valid: true, NotBefore: sharedTestNow.Add(-time.Hour), NotAfter: sharedTestNow.Add(time.Hour), CommonName: "*.example.com", Fingerprint: "fp-cn"}
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "cn", "a.example.com", "b.example.com")}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{"rack-a/cn": {cert: cert, typed: true}})

		plan := translateIngresses(ings, env)

		require.Nil(t, plan.Certificates)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
	})

	t.Run("record without a fingerprint", func(t *testing.T) {
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-a", "web", 1, "multi", "a.example.com", "b.example.com")}
		env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{"rack-a/multi": {cert: sharedTestCert("", "a.example.com", "b.example.com"), typed: true}})

		plan := translateIngresses(ings, env)

		require.Nil(t, plan.Certificates)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
	})
}

func TestTranslateSharedCertificateLimit(t *testing.T) {
	component := func(i int, ings []*networkingv1.Ingress, secrets map[string]sharedTestSecret) []*networkingv1.Ingress {
		ns := fmt.Sprintf("rack-a%02d", i)
		a, b := fmt.Sprintf("a.c%02d.example.com", i), fmt.Sprintf("b.c%02d.example.com", i)
		secrets[ns+"/multi"] = sharedTestSecret{cert: sharedTestCert(fmt.Sprintf("fp-%02d", 99-i), a, b), typed: true}
		return append(ings, sharedTestIngress(ns, "web", i, "multi", a, b))
	}

	t.Run("64 components", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{}
		ings := []*networkingv1.Ingress{}
		for i := 0; i < 64; i++ {
			ings = component(i, ings, secrets)
		}

		plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))

		want := []gatewaySecretRef{}
		for i := 0; i < 63; i++ {
			want = append(want, gatewaySecretRef{Namespace: fmt.Sprintf("rack-a%02d", i), Name: "multi"})
		}
		require.Equal(t, map[string][]gatewaySecretRef{"router": want}, plan.Certificates)
		require.Len(t, plan.Shared, 126)
		require.Equal(t, 2, rgKindCount(plan, "ListenerSet"))
		require.NotNil(t, rgFind(plan, "ListenerSet", "rack-a63", listenerSetName("router", "a.c63.example.com")))
		require.Equal(t, plan, translateIngresses(sharedTestReversed(ings), sharedTestEnv(sharedTestNow, secrets)))

		ings = component(64, ings, secrets)
		newer := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))
		require.Equal(t, plan.Certificates, newer.Certificates)
		require.Equal(t, plan.Shared, newer.Shared)
		require.Equal(t, 4, rgKindCount(newer, "ListenerSet"))
	})

	t.Run("one component of 64 certificates", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{"rack-big/wild": {cert: sharedTestCert("fp-wild", "*.big.test"), typed: true}}
		ings := []*networkingv1.Ingress{sharedTestIngress("rack-big", "wild", 0, "wild", "w.big.test")}
		for i := 0; i < 63; i++ {
			host := fmt.Sprintf("h%02d.big.test", i)
			secrets[fmt.Sprintf("rack-big/h%02d", i)] = sharedTestSecret{cert: sharedTestCert(fmt.Sprintf("fp-h%02d", i), host), typed: true}
			ings = append(ings, sharedTestIngress("rack-big", fmt.Sprintf("h%02d", i), i+1, fmt.Sprintf("h%02d", i), host))
		}
		ings = component(70, ings, secrets)

		plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))

		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a70", Name: "multi"}}}, plan.Certificates)
		require.Equal(t, 64, rgKindCount(plan, "ListenerSet"))
		require.NotNil(t, rgFind(plan, "ListenerSet", "rack-big", listenerSetName("router", "w.big.test")))
	})
}

func TestTranslateSharedCertificateSecret(t *testing.T) {
	wild := sharedTestCert("fp-wild", "*.w.test")
	ings := []*networkingv1.Ingress{
		sharedTestIngress("rack-b", "web", 1, "wild", "b.w.test"),
		sharedTestIngress("rack-a", "web", 2, "wild", "a.w.test"),
	}

	chain := *wild
	chain.ChainNotAfter = sharedTestNow.Add(-time.Minute)

	for _, tt := range []struct {
		name    string
		secrets map[string]sharedTestSecret
		want    gatewaySecretRef
	}{
		{"rack namespace secret", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-b/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: wild, typed: true}},
			gatewaySecretRef{Namespace: "rack-system", Name: "wild"}},
		{"rack namespace secret not typed", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-b/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: wild}},
			gatewaySecretRef{Namespace: "rack-a", Name: "wild-envoy-tls"}},
		{"rack namespace secret with another certificate", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-b/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: sharedTestCert("fp-other", "*.w.test"), typed: true}},
			gatewaySecretRef{Namespace: "rack-a", Name: "wild-envoy-tls"}},
		{"rack namespace secret not usable", map[string]sharedTestSecret{"rack-a/wild": {cert: wild}, "rack-b/wild": {cert: wild, typed: true}, "rack-system/wild": {cert: &chain, typed: true}},
			gatewaySecretRef{Namespace: "rack-a", Name: "wild-envoy-tls"}},
		{"lowest namespace", map[string]sharedTestSecret{"rack-a/wild": {cert: wild, typed: true}, "rack-b/wild": {cert: wild}},
			gatewaySecretRef{Namespace: "rack-a", Name: "wild"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, tt.secrets))
			require.Equal(t, map[string][]gatewaySecretRef{"router": {tt.want}}, plan.Certificates)
			require.Equal(t, plan, translateIngresses(sharedTestReversed(ings), sharedTestEnv(sharedTestNow, tt.secrets)))
		})
	}

	t.Run("lowest name in one namespace", func(t *testing.T) {
		ings := []*networkingv1.Ingress{
			sharedTestIngress("rack-a", "one", 1, "zeta", "z.w.test"),
			sharedTestIngress("rack-a", "two", 2, "alpha", "a.w.test"),
		}
		plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
			"rack-a/zeta": {cert: wild, typed: true}, "rack-a/alpha": {cert: wild, typed: true},
		}))
		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "alpha"}}}, plan.Certificates)
	})
}

func TestTranslateSharedReferenceGrants(t *testing.T) {
	grant := func(namespace, gateway string, to ...interface{}) map[string]interface{} {
		return map[string]interface{}{
			"apiVersion": gatewayAPIVersion,
			"kind":       "ReferenceGrant",
			"metadata": map[string]interface{}{
				"name":      gateway + "-certificates",
				"namespace": namespace,
				"labels":    map[string]interface{}{routerGatewayLabel: gateway},
			},
			"spec": map[string]interface{}{
				"from": []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "namespace": "rack-system"}},
				"to":   to,
			},
		}
	}
	secret := func(name string) interface{} {
		return map[string]interface{}{"group": "", "kind": "Secret", "name": name}
	}
	grants := func(plan gatewayPlan) []map[string]interface{} {
		out := []map[string]interface{}{}
		for _, o := range plan.Objects {
			if o.GetKind() == "ReferenceGrant" {
				out = append(out, o.Object)
			}
		}
		return out
	}

	ings := []*networkingv1.Ingress{
		sharedTestIngress("rack-a", "web", 1, "multi", "a.example.com", "b.example.com"),
		sharedTestIngress("rack-a", "api", 2, "wild", "x.w.test"),
		sharedTestIngress("rack-b", "web", 3, "wild", "y.w.test"),
		sharedTestIngress("rack-b", "solo", 4, "solo", "solo.example.org"),
		sharedTestIngress("rack-system", "api", 5, "rack-multi", "api.rack.example.org", "api2.rack.example.org"),
	}
	internal := sharedTestIngress("rack-c", "inner", 6, "inner", "c.internal.test", "d.internal.test")
	internal.Spec.IngressClassName = options.String("nginx-internal")
	ings = append(ings, internal)

	wild := sharedTestCert("fp-wild", "*.w.test")
	secrets := map[string]sharedTestSecret{
		"rack-a/multi":           {cert: sharedTestCert("fp-multi", "a.example.com", "b.example.com")},
		"rack-a/wild":            {cert: wild, typed: true},
		"rack-b/wild":            {cert: sharedTestCert("fp-wild-b", "*.w.test", "w.test"), typed: true},
		"rack-b/solo":            {cert: sharedTestCert("fp-solo", "solo.example.org"), typed: true},
		"rack-system/rack-multi": {cert: sharedTestCert("fp-rack", "api.rack.example.org", "api2.rack.example.org"), typed: true},
		"rack-c/inner":           {cert: sharedTestCert("fp-inner", "c.internal.test", "d.internal.test"), typed: true},
	}

	plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))

	require.Equal(t, map[string][]gatewaySecretRef{
		"router":          {{Namespace: "rack-a", Name: "multi-envoy-tls"}, {Namespace: "rack-system", Name: "rack-multi"}},
		"router-internal": {{Namespace: "rack-c", Name: "inner"}},
	}, plan.Certificates)
	require.Equal(t, []map[string]interface{}{
		grant("rack-a", "router", secret("multi-envoy-tls")),
		grant("rack-c", "router-internal", secret("inner")),
	}, grants(plan))
	require.Equal(t, plan, translateIngresses(sharedTestReversed(ings), sharedTestEnv(sharedTestNow, secrets)))

	secrets["rack-b/wild"] = sharedTestSecret{cert: wild, typed: true}
	plan = translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))

	require.Equal(t, []gatewaySecretRef{{Namespace: "rack-a", Name: "multi-envoy-tls"}, {Namespace: "rack-a", Name: "wild"}, {Namespace: "rack-system", Name: "rack-multi"}}, plan.Certificates["router"])
	require.Equal(t, []map[string]interface{}{
		grant("rack-a", "router", secret("multi-envoy-tls"), secret("wild")),
		grant("rack-c", "router-internal", secret("inner")),
	}, grants(plan))

	delete(secrets, "rack-a/multi")
	delete(secrets, "rack-a/wild")
	plan = translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))

	require.Equal(t, []gatewaySecretRef{{Namespace: "rack-system", Name: "rack-multi"}}, plan.Certificates["router"])
	require.Equal(t, []map[string]interface{}{grant("rack-c", "router-internal", secret("inner"))}, grants(plan))

	t.Run("more than 16 secrets in one namespace", func(t *testing.T) {
		secrets := map[string]sharedTestSecret{}
		ings := []*networkingv1.Ingress{}
		for i := 0; i < 17; i++ {
			a, b := fmt.Sprintf("a.c%02d.example.com", i), fmt.Sprintf("b.c%02d.example.com", i)
			name := fmt.Sprintf("multi-%02d", i)
			secrets["rack-a/"+name] = sharedTestSecret{cert: sharedTestCert("fp-"+name, a, b), typed: true}
			ings = append(ings, sharedTestIngress("rack-a", fmt.Sprintf("web-%02d", i), i, name, a, b))
		}

		plan := translateIngresses(ings, sharedTestEnv(sharedTestNow, secrets))
		require.Len(t, plan.Certificates["router"], 17)

		first := []interface{}{}
		for i := 0; i < 16; i++ {
			first = append(first, secret(fmt.Sprintf("multi-%02d", i)))
		}
		second := grant("rack-a", "router", secret("multi-16"))
		second["metadata"] = map[string]interface{}{"name": "router-certificates-2", "namespace": "rack-a", "labels": map[string]interface{}{routerGatewayLabel: "router"}}
		require.Equal(t, []map[string]interface{}{grant("rack-a", "router", first...), second}, grants(plan))

		for _, o := range plan.Objects {
			for _, to := range routerNestedMaps(o.Object, "spec", "to") {
				require.NotEmpty(t, to["name"], o.GetName())
			}
		}

		plan = translateIngresses(ings[:16], sharedTestEnv(sharedTestNow, secrets))
		require.Len(t, rgAt(t, rgObject(t, plan, "ReferenceGrant", "rack-a", "router-certificates"), "spec.to"), 16)
	})
}

func TestGatewayResourceCertificates(t *testing.T) {
	rack := gatewayRack{Namespace: "rack-system", Rack: "rack"}
	plain := gatewayResource(rack, routerGatewayPublic)
	plainInternal := gatewayResource(rack, routerGatewayInternal)

	rack.Certificates = map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "multi"}, {Namespace: "rack-system", Name: "wild"}}}
	shared := gatewayResource(rack, routerGatewayPublic)

	require.Equal(t, []interface{}{
		map[string]interface{}{"kind": "Secret", "name": "router-default-cert"},
		map[string]interface{}{"kind": "Secret", "name": "multi", "namespace": "rack-a"},
		map[string]interface{}{"kind": "Secret", "name": "wild"},
	}, rgAt(t, shared, "spec.listeners[1].tls.certificateRefs"))

	https, ok := rgAt(t, shared, "spec.listeners[1].tls").(map[string]interface{})
	require.True(t, ok)
	https["certificateRefs"] = rgAt(t, plain, "spec.listeners[1].tls.certificateRefs")
	require.Equal(t, plain, shared)

	require.Equal(t, plainInternal, gatewayResource(rack, routerGatewayInternal))

	objects, _, _ := gatewayBaseObjects(rgAWSHA, rack)
	for _, o := range objects {
		if o.GetKind() == "Gateway" && o.GetName() == routerGatewayPublic {
			require.Len(t, rgAt(t, o, "spec.listeners[1].tls.certificateRefs"), 3)
		}
	}
}

func TestTranslateSharedCertificateRoutes(t *testing.T) {
	rpc := sharedTestIngress("rack-a", "rpc", 1, "multi", "a.example.com", "b.example.com")
	rpc.Annotations = map[string]string{nginxAnnotationPrefix + "backend-protocol": "GRPC"}

	mixed := sharedTestIngress("rack-a", "web", 2, "multi", "c.example.com")
	mixed.Spec.TLS = append(mixed.Spec.TLS, networkingv1.IngressTLS{Hosts: []string{"d.example.org"}, SecretName: "solo"})
	rule := *mixed.Spec.Rules[0].DeepCopy()
	rule.Host = "d.example.org"
	mixed.Spec.Rules = append(mixed.Spec.Rules, rule)

	env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
		"rack-a/multi": {cert: sharedTestCert("fp-multi", "a.example.com", "b.example.com", "c.example.com"), typed: true},
		"rack-a/solo":  {cert: sharedTestCert("fp-solo", "d.example.org"), typed: true},
	})

	plan := translateIngresses([]*networkingv1.Ingress{rpc, mixed}, env)

	g := rgObject(t, plan, "GRPCRoute", "rack-a", "rpc-https")
	require.Equal(t, []interface{}{sharedTestGateway("https")}, rgAt(t, g, "spec.parentRefs"))
	require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, g, "spec.hostnames"))

	redirect := rgObject(t, plan, "HTTPRoute", "rack-a", "rpc-redirect")
	require.Equal(t, []interface{}{sharedTestGateway("http")}, rgAt(t, redirect, "spec.parentRefs"))
	require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, redirect, "spec.hostnames"))
	require.Nil(t, rgFind(plan, "HTTPRoute", "rack-a", "rpc-http"))

	web := rgObject(t, plan, "HTTPRoute", "rack-a", "web-https")
	require.Equal(t, []interface{}{sharedTestListenerSet("d.example.org"), sharedTestGateway("https")}, rgAt(t, web, "spec.parentRefs"))
	require.Equal(t, []interface{}{"c.example.com", "d.example.org"}, rgAt(t, web, "spec.hostnames"))

	require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
	require.Equal(t, map[string]string{"router/a.example.com": "rack-a/rpc", "router/b.example.com": "rack-a/rpc", "router/c.example.com": "rack-a/web"}, plan.Shared)
}

func sharedTestGatewayStatus(name string, generation int64, conditions ...map[string]interface{}) *unstructured.Unstructured {
	conds := []interface{}{}
	for _, c := range conditions {
		conds = append(conds, c)
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": gatewayAPIVersion,
		"kind":       "Gateway",
		"metadata": map[string]interface{}{
			"name":       name,
			"namespace":  "rack-system",
			"generation": generation,
			"labels":     map[string]interface{}{routerGatewayLabel: name},
		},
		"spec": map[string]interface{}{
			"listeners": []interface{}{
				map[string]interface{}{"name": "http", "port": int64(80), "protocol": "HTTP"},
				map[string]interface{}{"name": "https", "port": int64(443), "protocol": "HTTPS"},
			},
		},
		"status": map[string]interface{}{
			"listeners": []interface{}{
				map[string]interface{}{"name": "http", "conditions": []interface{}{rsCondition("Programmed", "True", "Programmed", generation)}},
				map[string]interface{}{"name": "https", "conditions": conds},
			},
		},
	}}
}

func sharedTestGRPCRoute(name, ingress string, hosts ...string) *unstructured.Unstructured {
	route := rsGRPCRoute(name, ingress)
	hostnames := []interface{}{}
	for _, h := range hosts {
		hostnames = append(hostnames, h)
	}
	route.Object["spec"] = map[string]interface{}{
		"parentRefs": []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": "https"}},
		"hostnames":  hostnames,
	}
	return route
}

func TestRouterSharedCertificatesGatewayListener(t *testing.T) {
	overlap := rsCondition("OverlappingTLSConfig", "True", "OverlappingCertificates", 2)
	shared := map[string]string{
		"router/a.example.com":          "rack-app/rpc",
		"router/b.example.com":          "rack-app/web",
		"router-internal/c.example.com": "rack-app/inner",
	}
	grpc := []*unstructured.Unstructured{
		sharedTestGRPCRoute("rpc-https", "rack-app/rpc", "a.example.com", "x.example.com"),
		sharedTestGRPCRoute("plain-https", "rack-app/plain", "x.example.com"),
	}

	warnings, blocked := routerSharedCertificates(nil, []*unstructured.Unstructured{sharedTestGatewayStatus("router", 2, overlap)}, grpc, shared)
	require.Equal(t, map[string][]string{
		"rack-app/rpc": {"hostname a.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
		"rack-app/web": {"hostname b.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
	}, warnings)
	require.Equal(t, map[string][]string{
		"rack-app/rpc": {"hostname a.example.com is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2"},
	}, blocked)

	for name, gw := range map[string]*unstructured.Unstructured{
		"hostnames only":   sharedTestGatewayStatus("router", 2, rsCondition("OverlappingTLSConfig", "True", "OverlappingHostnames", 2)),
		"older generation": sharedTestGatewayStatus("router", 3, overlap),
		"not overlapping":  sharedTestGatewayStatus("router", 2, rsCondition("OverlappingTLSConfig", "False", "OverlappingCertificates", 2)),
		"other gateway":    sharedTestGatewayStatus("router-internal", 2),
	} {
		warnings, blocked := routerSharedCertificates(nil, []*unstructured.Unstructured{gw}, grpc, shared)
		require.Empty(t, warnings, name)
		require.Empty(t, blocked, name)
	}

	warnings, _ = routerSharedCertificates(nil, []*unstructured.Unstructured{sharedTestGatewayStatus("router-internal", 2, overlap)}, grpc, shared)
	require.Equal(t, map[string][]string{
		"rack-app/inner": {"hostname c.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
	}, warnings)
}

func TestRouterGatewayListenerRefusals(t *testing.T) {
	message := "Some secrets are invalid: certificate refs 2: Certificate ref to secret rack-app/my-cert not permitted by any ReferenceGrant.\ncertificate refs 3: Secret rack-system/gone does not exist."
	unresolved := rsCondition("ResolvedRefs", "False", "PartiallyInvalidCertificateRef", 2)
	unresolved["message"] = message

	got := routerGatewayListenerRefusals([]*unstructured.Unstructured{
		sharedTestGatewayStatus("router", 2, rsCondition("Programmed", "True", "Programmed", 2), unresolved),
		sharedTestGatewayStatus("router-internal", 2, rsCondition("ResolvedRefs", "True", "ResolvedRefs", 2)),
	})
	require.Equal(t, map[string][]string{
		"router": {"Gateway router was not accepted: PartiallyInvalidCertificateRef: Some secrets are invalid: certificate refs 2: Certificate ref to secret rack-app/my-cert not permitted by any ReferenceGrant."},
	}, got)

	stale := rsCondition("ResolvedRefs", "False", "PartiallyInvalidCertificateRef", 1)
	require.Empty(t, routerGatewayListenerRefusals([]*unstructured.Unstructured{sharedTestGatewayStatus("router", 2, stale)}))
	require.Empty(t, routerGatewayListenerRefusals([]*unstructured.Unstructured{sharedTestGatewayStatus("router", 2)}))
	require.Empty(t, routerGatewayListenerRefusals(nil))
}

func rgSharedFixture() ([]*networkingv1.Ingress, gatewayEnv) {
	rpc := sharedTestIngress("rack-a", "rpc", 2, "multi", "rpc.example.com")
	rpc.Annotations = map[string]string{nginxAnnotationPrefix + "backend-protocol": "GRPC"}

	inner := sharedTestIngress("rack-d", "inner", 7, "inner", "c.internal.test", "d.internal.test")
	inner.Spec.IngressClassName = options.String("nginx-internal")

	ings := []*networkingv1.Ingress{
		sharedTestIngress("rack-a", "web", 1, "multi", "a.example.com", "b.example.com"),
		rpc,
		sharedTestIngress("rack-a", "api", 3, "wild", "x.w.test"),
		sharedTestIngress("rack-b", "web", 4, "wild", "y.w.test"),
		sharedTestIngress("rack-b", "exact", 5, "exact", "z.w.test"),
		sharedTestIngress("rack-c", "solo", 6, "solo", "solo.example.org"),
		inner,
	}

	wild := sharedTestCert("fp-wild", "*.w.test")

	return ings, sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
		"rack-a/multi":     {cert: sharedTestCert("fp-multi", "a.example.com", "b.example.com", "rpc.example.com")},
		"rack-a/wild":      {cert: wild},
		"rack-b/wild":      {cert: wild},
		"rack-system/wild": {cert: wild, typed: true},
		"rack-b/exact":     {cert: sharedTestCert("fp-exact", "z.w.test"), typed: true},
		"rack-c/solo":      {cert: sharedTestCert("fp-solo", "solo.example.org"), typed: true},
		"rack-d/inner":     {cert: sharedTestCert("fp-inner", "c.internal.test", "d.internal.test"), typed: true},
	})
}

func TestTranslateSharedHoldAndStoredRefs(t *testing.T) {
	ings := []*networkingv1.Ingress{
		sharedTestIngress("rack-a", "web", 1, "wild", "a.w.test"),
		sharedTestIngress("rack-b", "api", 2, "exact", "b.w.test"),
		sharedTestIngress("rack-a", "multi", 3, "multi", "m.example.com", "n.example.com"),
	}
	env := sharedTestEnv(sharedTestNow, map[string]sharedTestSecret{
		"rack-a/wild":  {cert: sharedTestCert("fp-wild", "*.w.test"), typed: true},
		"rack-b/exact": {cert: sharedTestCert("fp-exact", "b.w.test"), typed: true},
		"rack-a/multi": {cert: sharedTestCert("fp-multi", "m.example.com", "n.example.com"), typed: true},
	})

	plan, groups := translateIngressesShared(ings, env, gatewaySharedInput{})

	require.Equal(t, []gatewaySharedGroup{
		{Gateway: "router", Hosts: []string{"router/a.w.test", "router/b.w.test"}, Refs: []gatewaySecretRef{{Namespace: "rack-a", Name: "wild"}, {Namespace: "rack-b", Name: "exact"}}, Fingerprints: []string{"fp-exact", "fp-wild"}},
		{Gateway: "router", Hosts: []string{"router/m.example.com", "router/n.example.com"}, Refs: []gatewaySecretRef{{Namespace: "rack-a", Name: "multi"}}, Fingerprints: []string{"fp-multi"}},
	}, groups)
	require.Equal(t, plan, translateIngresses(ings, env))

	reversed, reversedGroups := translateIngressesShared(sharedTestReversed(ings), env, gatewaySharedInput{})
	require.Equal(t, plan, reversed)
	require.Equal(t, groups, reversedGroups)

	t.Run("a held certificate keeps its whole component on listener sets", func(t *testing.T) {
		plan, groups := translateIngressesShared(ings, env, gatewaySharedInput{Hold: map[string]bool{gatewayHoldKey("router", "fp-exact"): true}})

		require.Equal(t, map[string][]gatewaySecretRef{"router": {{Namespace: "rack-a", Name: "multi"}}}, plan.Certificates)
		require.Equal(t, map[string]string{"router/m.example.com": "rack-a/multi", "router/n.example.com": "rack-a/multi"}, plan.Shared)
		require.Len(t, groups, 1)
		require.Equal(t, "wild", rgAt(t, rgObject(t, plan, "ListenerSet", "rack-a", listenerSetName("router", "a.w.test")), "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Equal(t, "exact", rgAt(t, rgObject(t, plan, "ListenerSet", "rack-b", listenerSetName("router", "b.w.test")), "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Nil(t, rgFind(plan, "ReferenceGrant", "rack-b", "router-certificates"))

		other, _ := translateIngressesShared(ings, env, gatewaySharedInput{Hold: map[string]bool{gatewayHoldKey("router-internal", "fp-exact"): true}})
		require.Equal(t, translateIngresses(ings, env).Certificates, other.Certificates)
	})

	t.Run("grants also name what the stored gateway names", func(t *testing.T) {
		plan, _ := translateIngressesShared(ings, env, gatewaySharedInput{Stored: map[string][]gatewaySecretRef{
			"router":          {{Namespace: "rack-a", Name: "old"}, {Namespace: "rack-a", Name: "wild"}, {Namespace: "rack-system", Name: "rack-old"}},
			"router-internal": {{Namespace: "rack-c", Name: "inner"}},
		}})

		require.Equal(t, translateIngresses(ings, env).Certificates, plan.Certificates)

		names := func(namespace, gateway string) interface{} {
			return rgAt(t, rgObject(t, plan, "ReferenceGrant", namespace, gateway+"-certificates"), "spec.to")
		}
		secret := func(name string) interface{} {
			return map[string]interface{}{"group": "", "kind": "Secret", "name": name}
		}

		require.Equal(t, []interface{}{secret("multi"), secret("old"), secret("wild")}, names("rack-a", "router"))
		require.Equal(t, []interface{}{secret("exact")}, names("rack-b", "router"))
		require.Equal(t, []interface{}{secret("inner")}, names("rack-c", "router-internal"))
		require.Nil(t, rgFind(plan, "ReferenceGrant", "rack-system", "router-certificates"))
	})
}
