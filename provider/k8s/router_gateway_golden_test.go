package k8s

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func rgKindCount(plan gatewayPlan, kind string) int {
	n := 0
	for _, o := range plan.Objects {
		if o.GetKind() == kind {
			n++
		}
	}
	return n
}

func TestRouterGatewaySystemIngresses(t *testing.T) {
	upgrades := []interface{}{map[string]interface{}{"type": "websocket"}, map[string]interface{}{"type": "spdy/3.1"}}

	t.Run("api", func(t *testing.T) {
		ings, env := rgFixture(t, "api")
		plan := translateIngresses(ings, env)

		require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
		ls := rgObject(t, plan, "ListenerSet", "rack-system", listenerSetName("router", "api.rack.example.org"))
		require.Equal(t, "rack-system/api-ing-v1", ls.GetAnnotations()[routerIngressAnnotation])
		require.Equal(t, "api-certificate", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))

		api := rgObject(t, plan, "HTTPRoute", "rack-system", "api-ing-v1-https")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": "api-5443-https"}}, rgAt(t, api, "spec.rules[0].backendRefs"))
		require.Equal(t, ls.GetName(), rgAt(t, api, "spec.parentRefs[0].name"))
		be := rgObject(t, plan, "Backend", "rack-system", "api-5443-https")
		require.Equal(t, []interface{}{"http/1.1"}, rgAt(t, be, "spec.tls.alpnProtocols"))
		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-system", "api-ing-v1-https")
		require.Equal(t, "99999s", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
		require.Equal(t, "5s", rgAt(t, b, "spec.timeout.tcp.connectTimeout"))

		kube := rgObject(t, plan, "HTTPRoute", "rack-system", "kubernetes-ing-v1-https")
		require.Equal(t, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/kubernetes/.*"}, rgAt(t, kube, "spec.rules[0].matches[0].path"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "api", "port": int64(8001)}}, rgAt(t, kube, "spec.rules[0].backendRefs"))
		require.Equal(t, ls.GetName(), rgAt(t, kube, "spec.parentRefs[0].name"))
		kb := rgObject(t, plan, "BackendTrafficPolicy", "rack-system", "kubernetes-ing-v1-https")
		require.Equal(t, "60s", rgAt(t, kb, "spec.timeout.http.streamIdleTimeout"))
		require.Equal(t, "5s", rgAt(t, kb, "spec.timeout.tcp.connectTimeout"))
		require.Equal(t, upgrades, rgAt(t, kb, "spec.httpUpgrade"))

		rgObject(t, plan, "HTTPRoute", "rack-system", "api-ing-v1-redirect")
		rgObject(t, plan, "HTTPRoute", "rack-system", "kubernetes-ing-v1-redirect")

		for _, name := range []string{"api-ing-v1", "kubernetes-ing-v1"} {
			res := rgResult(t, plan, "rack-system", name)
			require.Empty(t, res.Blocked, name)
			require.Empty(t, res.Warnings, name)
		}
	})

	t.Run("registry", func(t *testing.T) {
		ings, env := rgFixture(t, "registry")
		plan := translateIngresses(ings, env)

		r := rgObject(t, plan, "HTTPRoute", "rack-system", "registry-https")
		require.Equal(t, []interface{}{map[string]interface{}{"name": "registry", "port": int64(80)}}, rgAt(t, r, "spec.rules[0].backendRefs"))
		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-system", "registry-https")
		require.Equal(t, "5s", rgAt(t, b, "spec.timeout.tcp.connectTimeout"))
		require.Equal(t, "60s", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
		require.Empty(t, rgResult(t, plan, "rack-system", "registry").Blocked)
	})

	t.Run("acme", func(t *testing.T) {
		ings, env := rgFixture(t, "acme")
		plan := translateIngresses(ings, env)

		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-http")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": "http"}},
			rgAt(t, h, "spec.parentRefs"))
		require.Equal(t, []interface{}{"shop.example.com"}, rgAt(t, h, "spec.hostnames"))
		require.Equal(t, map[string]interface{}{"type": "Exact", "value": "/.well-known/acme-challenge/tok123"}, rgAt(t, h, "spec.rules[0].matches[0].path"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "cm-acme-http-solver-x7k2p", "port": int64(8089)}}, rgAt(t, h, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-redirect"))

		s := rgObject(t, plan, "SecurityPolicy", "rack-myapp", "cm-acme-http-solver-abcde-http")
		require.Equal(t, []interface{}{"0.0.0.0/0", "::/0"}, rgAt(t, s, "spec.authorization.rules[0].principal.clientCIDRs"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Contains(t, rgAt(t, rd, "spec.hostnames"), "shop.example.com")
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

		for _, name := range []string{"web", "cm-acme-http-solver-abcde"} {
			require.Empty(t, rgResult(t, plan, "rack-myapp", name).Blocked, name)
		}
	})

	t.Run("acme before the first certificate", func(t *testing.T) {
		ings, _ := rgFixture(t, "acme")
		plan := translateIngresses(ings, rgEnv(map[string]bool{}, nil))

		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-http")
		require.Equal(t, []interface{}{"shop.example.com"}, rgAt(t, h, "spec.hostnames"))
		require.Equal(t, map[string]interface{}{"type": "Exact", "value": "/.well-known/acme-challenge/tok123"}, rgAt(t, h, "spec.rules[0].matches[0].path"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "cm-acme-http-solver-x7k2p", "port": int64(8089)}}, rgAt(t, h, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-redirect"))
		require.Equal(t, []string{"cm-acme-http-solver-abcde-http", "cm-acme-http-solver-abcde-https"}, rgResult(t, plan, "rack-myapp", "cm-acme-http-solver-abcde").Routes)

		web := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, []interface{}{"shop.example.com", "web.myapp.example.org"}, rgAt(t, web, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))
		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Len(t, rgResult(t, plan, "rack-myapp", "web").Warnings, 2)
	})

	t.Run("unsupported", func(t *testing.T) {
		ings, env := rgFixture(t, "unsupported")
		plan := translateIngresses(ings, env)

		snippets := rgResult(t, plan, "app-u", "snippets")
		require.Equal(t, []string{
			"annotation nginx.ingress.kubernetes.io/backend-protocol value fcgi is not supported",
			"annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
			"annotation nginx.ingress.kubernetes.io/enable-access-log is not supported",
			"annotation nginx.ingress.kubernetes.io/limit-rpm is not supported",
			"annotation nginx.ingress.kubernetes.io/proxy-body-size is not supported",
			"annotation nginx.ingress.kubernetes.io/server-snippet is not supported",
		}, snippets.Blocked)
		rgObject(t, plan, "HTTPRoute", "app-u", "snippets-https")

		def := rgResult(t, plan, "app-u", "default")
		require.Equal(t, []string{"spec.defaultBackend is not supported"}, def.Blocked)
		require.Empty(t, def.Routes)

		paths := rgResult(t, plan, "app-u", "paths")
		require.Contains(t, paths.Blocked, "a rule without host is not supported")
		require.Contains(t, paths.Blocked, "path type Mixed is not supported")
		require.Contains(t, paths.Blocked, "backend web port http must be a port number")
		r := rgObject(t, plan, "HTTPRoute", "app-u", "paths-https")
		require.Equal(t, []interface{}{
			map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/v1"}},
			map[string]interface{}{"path": map[string]interface{}{"type": "Exact", "value": "/x"}},
			map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/api"}},
		}, rgAt(t, r, "spec.rules[0].matches"))
		require.Len(t, rgAt(t, r, "spec.rules"), 1)
	})
}

func TestRouterGatewayRenderedNotBlocked(t *testing.T) {
	for _, tlsOn := range []bool{true, false} {
		for _, env := range []gatewayEnv{rgSecrets(), rgEnv(map[string]bool{}, nil)} {
			plan := translateIngresses(rgRenderApp(t, tlsOn), env)
			require.Len(t, plan.Ingresses, 12)
			for _, res := range plan.Ingresses {
				require.Empty(t, res.Blocked, "%s tls=%v", res.Name, tlsOn)
				require.NotEmpty(t, res.Routes, "%s tls=%v", res.Name, tlsOn)
			}
		}
	}

	for _, fixture := range []string{"api", "registry", "acme", "externalname"} {
		ings, env := rgFixture(t, fixture)
		for _, e := range []gatewayEnv{env, rgEnv(map[string]bool{}, nil)} {
			e.ExternalName = env.ExternalName
			plan := translateIngresses(ings, e)
			require.NotEmpty(t, plan.Ingresses, fixture)
			for _, res := range plan.Ingresses {
				require.Empty(t, res.Blocked, "%s %s", fixture, res.Name)
				require.NotEmpty(t, res.Routes, "%s %s", fixture, res.Name)
			}
		}
	}
}

func TestRouterGatewayGolden(t *testing.T) {
	var out bytes.Buffer

	objects := func(objs []*unstructured.Unstructured) {
		for i, o := range objs {
			if i > 0 {
				out.WriteString("---\n")
			}
			d, err := yaml.Marshal(o.Object)
			require.NoError(t, err)
			out.Write(d)
		}
	}

	write := func(name string, ings []*networkingv1.Ingress, env gatewayEnv) {
		plan := translateIngresses(ings, env)

		fmt.Fprintf(&out, "# %s\n", name)
		objects(plan.Objects)

		out.WriteString("# results\n")
		for i, r := range plan.Ingresses {
			if i > 0 {
				out.WriteString("---\n")
			}
			d, err := yaml.Marshal(r)
			require.NoError(t, err)
			out.Write(d)
		}
	}

	write("app", rgRenderApp(t, true), rgSecrets())

	for _, fixture := range []string{"api", "registry", "acme", "externalname", "contested", "unsupported"} {
		ings, env := rgFixture(t, fixture)
		write(fixture, ings, env)
	}

	base := func(name string, params *routerParams, rack gatewayRack) {
		objs, blocked, warnings := gatewayBaseObjects(*params, rack)

		fmt.Fprintf(&out, "# base %s\n", name)
		objects(objs)

		for _, list := range []struct {
			name  string
			items []string
		}{{"blocked", blocked}, {"warnings", warnings}} {
			fmt.Fprintf(&out, "# %s\n", list.name)
			d, err := yaml.Marshal(list.items)
			require.NoError(t, err)
			out.Write(d)
		}
	}

	base("aws-ha", &rgAWSHA, rgRackHA)
	base("do-single", &rgDOSingle, rgRackSingle)

	shared, sharedEnv := rgSharedFixture()
	write("shared", shared, sharedEnv)

	rack := rgRackHA
	rack.Certificates = translateIngresses(shared, sharedEnv).Certificates
	all, _, _ := gatewayBaseObjects(rgAWSHA, rack)
	gateways := []*unstructured.Unstructured{}
	for _, o := range all {
		if o.GetKind() == "Gateway" {
			gateways = append(gateways, o)
		}
	}
	out.WriteString("# gateways shared\n")
	objects(gateways)

	golden := filepath.Join("testdata", "router-gateway.golden")

	if os.Getenv("UPDATE_GOLDEN") == "1" {
		require.NoError(t, os.WriteFile(golden, out.Bytes(), 0600))
	}

	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.Equal(t, strings.Split(string(want), "\n"), strings.Split(out.String(), "\n"))
}
