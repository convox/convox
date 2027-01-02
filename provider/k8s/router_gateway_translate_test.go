package k8s

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/templater"
	ktmpl "github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

func TestIngressGateway(t *testing.T) {
	tests := []struct {
		className  *string
		annotation string
		want       string
	}{
		{options.String("nginx"), "", routerGatewayPublic},
		{nil, "nginx", routerGatewayPublic},
		{nil, "", routerGatewayPublic},
		{options.String("nginx-internal"), "", routerGatewayInternal},
		{nil, "nginx-internal", routerGatewayInternal},
		{options.String("nginx-internal"), "nginx", routerGatewayInternal},
		{options.String("contour"), "", ""},
		{nil, "alb", ""},
	}

	for _, tt := range tests {
		ing := &networkingv1.Ingress{Spec: networkingv1.IngressSpec{IngressClassName: tt.className}}
		if tt.annotation != "" {
			ing.Annotations = map[string]string{"kubernetes.io/ingress.class": tt.annotation}
		}
		require.Equal(t, tt.want, ingressGateway(ing), "%v %q", tt.className, tt.annotation)
	}
}

func TestGatewayObjectName(t *testing.T) {
	require.Equal(t, "web-https", gatewayObjectName("web", "rack-app/web", "https"))

	long := strings.Repeat("a", 60)
	require.Equal(t, long[:45]+"-"+routerNameHash("ns/" + long)[:8]+"-redirect", gatewayObjectName(long, "ns/"+long, "redirect"))
	require.LessOrEqual(t, len(gatewayObjectName(long, "ns/"+long, "redirect")), 63)

	dashed := strings.Repeat("b", 44) + "-.c" + strings.Repeat("d", 20)
	require.Equal(t, strings.Repeat("b", 44)+"-"+routerNameHash("k")[:8]+"-redirect", gatewayObjectName(dashed, "k", "redirect"))

	require.Equal(t, "host-"+routerNameHash("router/*.example.net")[:16], listenerSetName("router", "*.example.net"))
	require.Len(t, routerNameHash("x"), 64)
}

func TestEnvoyLiteral(t *testing.T) {
	require.Equal(t, "100%%", envoyLiteral("100%"))
	require.Equal(t, "plain", envoyLiteral("plain"))
	require.Equal(t, "%%REQ(x)%%", envoyLiteral("%REQ(x)%"))
}

func TestEnvoyProxyService(t *testing.T) {
	require.Equal(t, "envoy-gateway", envoyProxyService(routerGatewayPublic))
	require.Equal(t, "envoy-gateway-internal", envoyProxyService(routerGatewayInternal))
}

func TestIngressGatewayDeleting(t *testing.T) {
	now := am.Now()
	ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{DeletionTimestamp: &now}}
	require.Equal(t, routerGatewayPublic, ingressGateway(ing))
	require.False(t, ingressInScope(ing))
	require.True(t, ingressInScope(&networkingv1.Ingress{}))
}

func TestParseIngressSettings(t *testing.T) {
	p := nginxAnnotationPrefix

	tests := []struct {
		name        string
		annotations map[string]string
		want        ingressSettings
		blocked     []string
	}{
		{
			name: "rendered",
			annotations: map[string]string{
				p + "backend-protocol": "http", p + "proxy-connect-timeout": "60", p + "proxy-read-timeout": "60", p + "proxy-send-timeout": "60",
				p + "server-snippet": "keepalive_timeout 60s;\nclient_body_timeout 60s;\n", p + "ssl-redirect": "true", "convox.com/idles": "false",
				"cert-manager.io/cluster-issuer": "letsencrypt",
			},
			want: ingressSettings{Protocol: "http", ConnectTimeout: 60, ReadTimeout: 60, Redirect: true},
		},
		{
			name: "empty",
			want: ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "https and long read",
			annotations: map[string]string{p + "backend-protocol": "https", p + "proxy-read-timeout": "99999"},
			want:        ingressSettings{Protocol: "https", ConnectTimeout: 5, ReadTimeout: 99999, Redirect: true},
		},
		{
			name:        "bad timeouts",
			annotations: map[string]string{p + "proxy-connect-timeout": "0", p + "proxy-read-timeout": "10s"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "grpc upper case",
			annotations: map[string]string{p + "backend-protocol": "GRPC"},
			want:        ingressSettings{Protocol: "grpc", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "grpcs",
			annotations: map[string]string{p + "backend-protocol": "grpcs"},
			want:        ingressSettings{Protocol: "grpcs", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "unknown protocol",
			annotations: map[string]string{p + "backend-protocol": "foo"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "protocol typo",
			annotations: map[string]string{p + "backend-protocol": "htps"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "ajp",
			annotations: map[string]string{p + "backend-protocol": "AJP"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "h2c",
			annotations: map[string]string{p + "backend-protocol": "h2c"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "auto_http",
			annotations: map[string]string{p + "backend-protocol": "AUTO_HTTP"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "http upper case",
			annotations: map[string]string{p + "backend-protocol": " HTTP "},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "https upper case",
			annotations: map[string]string{p + "backend-protocol": "HTTPS"},
			want:        ingressSettings{Protocol: "https", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "protocol blank",
			annotations: map[string]string{p + "backend-protocol": " "},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "fcgi",
			annotations: map[string]string{p + "backend-protocol": "fcgi"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
			blocked:     []string{"annotation nginx.ingress.kubernetes.io/backend-protocol value fcgi is not supported"},
		},
		{
			name:        "sticky",
			annotations: map[string]string{p + "affinity": "cookie", p + "session-cookie-name": "CONVOXSESSION"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, StickyCookie: "CONVOXSESSION"},
		},
		{
			name:        "sticky default name",
			annotations: map[string]string{p + "affinity": "cookie"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, StickyCookie: "INGRESSCOOKIE"},
		},
		{
			name:        "cookie name without affinity",
			annotations: map[string]string{p + "session-cookie-name": "CONVOXSESSION"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "other affinity",
			annotations: map[string]string{p + "affinity": "ip"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
			blocked:     []string{"annotation nginx.ingress.kubernetes.io/affinity value ip is not supported"},
		},
		{
			name:        "redirect off",
			annotations: map[string]string{p + "ssl-redirect": "false"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60},
		},
		{
			name:        "redirect unparsable",
			annotations: map[string]string{p + "ssl-redirect": "nope"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "regex",
			annotations: map[string]string{p + "use-regex": "true"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, Regex: true},
		},
		{
			name:        "whitelist",
			annotations: map[string]string{p + "whitelist-source-range": "10.1.0.0/8, 192.168.1.5,::1"},
			want: ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, WhitelistSet: true,
				Whitelist: []string{"10.0.0.0/8", "192.168.1.5/32", "::1/128"}},
		},
		{
			name:        "whitelist with a bad entry",
			annotations: map[string]string{p + "whitelist-source-range": "10.0.0.0/8,bogus"},
			want: ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, WhitelistSet: true,
				Whitelist: []string{"10.0.0.0/8"}},
			blocked: []string{"annotation nginx.ingress.kubernetes.io/whitelist-source-range entry bogus is not a CIDR"},
		},
		{
			name:        "whitelist with only bad entries",
			annotations: map[string]string{p + "whitelist-source-range": "bogus, 300.1.1.1"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true, WhitelistSet: true},
			blocked: []string{"annotation nginx.ingress.kubernetes.io/whitelist-source-range entry 300.1.1.1 is not a CIDR",
				"annotation nginx.ingress.kubernetes.io/whitelist-source-range entry bogus is not a CIDR"},
		},
		{
			name:        "whitelist blank",
			annotations: map[string]string{p + "whitelist-source-range": " "},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
		},
		{
			name:        "custom server snippet",
			annotations: map[string]string{p + "server-snippet": "more_set_headers \"X: y\";"},
			want:        ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
			blocked:     []string{"annotation nginx.ingress.kubernetes.io/server-snippet is not supported"},
		},
		{
			name: "unmapped",
			annotations: map[string]string{p + "proxy-body-size": "0", p + "limit-rpm": "10", p + "configuration-snippet": "x", p + "enable-access-log": "false",
				"other.example.com/thing": "x"},
			want: ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true},
			blocked: []string{
				"annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported",
				"annotation nginx.ingress.kubernetes.io/enable-access-log is not supported",
				"annotation nginx.ingress.kubernetes.io/limit-rpm is not supported",
				"annotation nginx.ingress.kubernetes.io/proxy-body-size is not supported",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Annotations: tt.annotations}}
			got, blocked := parseIngressSettings(ing)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.blocked, blocked)
		})
	}
}

func TestIngressPathMatch(t *testing.T) {
	is := networkingv1.PathTypeImplementationSpecific
	prefix := networkingv1.PathTypePrefix
	exact := networkingv1.PathTypeExact
	mixed := networkingv1.PathType("Mixed")

	tests := []struct {
		pathType *networkingv1.PathType
		path     string
		regex    bool
		want     map[string]interface{}
		blocked  string
	}{
		{&is, "", false, map[string]interface{}{"type": "PathPrefix", "value": "/"}, ""},
		{nil, "", false, map[string]interface{}{"type": "PathPrefix", "value": "/"}, ""},
		{&is, "/api", false, map[string]interface{}{"type": "PathPrefix", "value": "/api"}, ""},
		{&is, "/kubernetes/.*", true, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/kubernetes/.*"}, ""},
		{&is, "/", true, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/.*"}, ""},
		{&is, "/api", true, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/api.*"}, ""},
		{&is, "/Api", true, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/Api.*"}, ""},
		{&is, "/v[0-9]+/items$", true, map[string]interface{}{"type": "RegularExpression", "value": "(?i)/v[0-9]+/items$"}, ""},
		{&is, `/price\$`, true, map[string]interface{}{"type": "RegularExpression", "value": `(?i)/price\$.*`}, ""},
		{&is, `/dots\.*`, true, map[string]interface{}{"type": "RegularExpression", "value": `(?i)/dots\.*.*`}, ""},
		{&is, "", true, map[string]interface{}{"type": "PathPrefix", "value": "/"}, ""},
		{&prefix, "/v1", true, map[string]interface{}{"type": "PathPrefix", "value": "/v1"}, ""},
		{&prefix, "", false, map[string]interface{}{"type": "PathPrefix", "value": "/"}, ""},
		{&exact, "/.well-known/acme-challenge/tok", false, map[string]interface{}{"type": "Exact", "value": "/.well-known/acme-challenge/tok"}, ""},
		{&mixed, "/x", false, nil, "path type Mixed is not supported"},
	}

	for _, tt := range tests {
		got, blocked := ingressPathMatch(networkingv1.HTTPIngressPath{Path: tt.path, PathType: tt.pathType}, tt.regex)
		require.Equal(t, tt.want, got, "%v %q %v", tt.pathType, tt.path, tt.regex)
		require.Equal(t, tt.blocked, blocked)
	}
}

func rgFixture(t *testing.T, name string) ([]*networkingv1.Ingress, gatewayEnv) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "router-gateway", name+".yml"))
	require.NoError(t, err)

	ings := []*networkingv1.Ingress{}
	secrets := map[string]bool{}
	external := map[string]string{}

	for _, doc := range strings.Split(string(data), "\n---\n") {
		if strings.TrimSpace(doc) == "" {
			continue
		}

		var meta am.TypeMeta
		require.NoError(t, yaml.Unmarshal([]byte(doc), &meta))

		switch meta.Kind {
		case "Ingress":
			var ing networkingv1.Ingress
			require.NoError(t, yaml.Unmarshal([]byte(doc), &ing))
			ings = append(ings, &ing)
		case "Secret":
			var s corev1.Secret
			require.NoError(t, yaml.Unmarshal([]byte(doc), &s))
			secrets[s.Namespace+"/"+s.Name] = true
		case "Service":
			var s corev1.Service
			require.NoError(t, yaml.Unmarshal([]byte(doc), &s))
			if s.Spec.Type == corev1.ServiceTypeExternalName {
				external[s.Namespace+"/"+s.Name] = s.Spec.ExternalName
			}
		default:
			t.Fatalf("unexpected kind %q in %s", meta.Kind, name)
		}
	}

	return ings, rgEnv(secrets, external)
}

func rgEnv(secrets map[string]bool, external map[string]string) gatewayEnv {
	return gatewayEnv{
		RackNamespace: "rack-system",
		SecretExists:  func(namespace, name string) bool { return secrets[namespace+"/"+name] },
		ExternalName:  func(namespace, service string) string { return external[namespace+"/"+service] },
	}
}

func rgAt(t *testing.T, o *unstructured.Unstructured, path string) interface{} {
	t.Helper()

	var cur interface{} = o.Object

	for _, part := range strings.Split(path, ".") {
		name, index := part, -1
		if i := strings.Index(part, "["); i >= 0 {
			n, err := strconv.Atoi(strings.TrimSuffix(part[i+1:], "]"))
			require.NoError(t, err, path)
			name, index = part[:i], n
		}

		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		if cur, ok = m[name]; !ok {
			return nil
		}

		if index >= 0 {
			l, ok := cur.([]interface{})
			if !ok || index >= len(l) {
				return nil
			}
			cur = l[index]
		}
	}

	return cur
}

func rgObject(t *testing.T, plan gatewayPlan, kind, namespace, name string) *unstructured.Unstructured {
	t.Helper()

	if o := rgFind(plan, kind, namespace, name); o != nil {
		return o
	}

	t.Fatalf("no %s %s/%s in plan", kind, namespace, name)
	return nil
}

func rgFind(plan gatewayPlan, kind, namespace, name string) *unstructured.Unstructured {
	for _, o := range plan.Objects {
		if o.GetKind() == kind && o.GetNamespace() == namespace && o.GetName() == name {
			return o
		}
	}
	return nil
}

func rgResult(t *testing.T, plan gatewayPlan, namespace, name string) ingressResult {
	t.Helper()

	for _, r := range plan.Ingresses {
		if r.Namespace == namespace && r.Name == name {
			return r
		}
	}

	t.Fatalf("no result for %s/%s", namespace, name)
	return ingressResult{}
}

func TestGatewayHostnames(t *testing.T) {
	ings, env := rgFixture(t, "contested")
	hosts, blocked := gatewayHostnames(ings, env)

	require.Equal(t, "app-a", hosts["router/shop.example.com"].Namespace)
	require.Equal(t, "app-a/web", hosts["router/shop.example.com"].Owner)
	require.Equal(t, "cert-web", hosts["router/shop.example.com"].Secret)
	require.Equal(t, "app-c", hosts["router/tie.example.com"].Namespace)
	require.Equal(t, "", hosts["router/tie.example.com"].Secret)
	require.Equal(t, []string{"hostname shop.example.com is served by app-a/web"}, blocked["app-b/web"])
	require.Equal(t, []string{"hostname tie.example.com is served by app-c/x"}, blocked["app-d/x"])
	require.Empty(t, blocked["app-a/web"])
	require.Empty(t, blocked["app-c/x"])

	require.Equal(t, []string{
		"hostname * is not a hostname envoy-gateway can serve",
		"hostname 10.1.2.3 is not a hostname envoy-gateway can serve",
		"hostname a.*.example.com is not a hostname envoy-gateway can serve",
		"hostname under_score.example.com is not a hostname envoy-gateway can serve",
	}, blocked["app-e/odd"])
	require.NotNil(t, hosts["router/shop.example.org"])
	require.Nil(t, hosts["router/10.1.2.3"])

	rev := append([]*networkingv1.Ingress{}, ings...)
	slices.Reverse(rev)
	hostsRev, blockedRev := gatewayHostnames(rev, env)
	require.Equal(t, hosts, hostsRev)
	require.Equal(t, blocked, blockedRev)
}

func TestGatewayHostnamesSecrets(t *testing.T) {
	ts := func(sec int) am.Time { return am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC)) }
	ing := func(name string, sec int, class, secret string, hosts ...string) *networkingv1.Ingress {
		i := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Namespace: "app", Name: name, CreationTimestamp: ts(sec)}}
		i.Spec.IngressClassName = options.String(class)
		if secret != "" {
			i.Spec.TLS = []networkingv1.IngressTLS{{Hosts: hosts, SecretName: secret}}
		}
		for _, h := range hosts {
			i.Spec.Rules = append(i.Spec.Rules, networkingv1.IngressRule{Host: h})
		}
		return i
	}

	ings := []*networkingv1.Ingress{
		ing("a", 1, "nginx", "cert-missing", "one.example.com"),
		ing("b", 2, "nginx", "cert-b", "one.example.com"),
		ing("c", 3, "nginx", "cert-gone", "two.example.com"),
		ing("d", 4, "nginx-internal", "cert-d", "one.example.com"),
		ing("e", 5, "contour", "cert-e", "three.example.com"),
	}
	hosts, blocked := gatewayHostnames(ings, rgEnv(map[string]bool{"app/cert-b": true, "app/cert-d": true}, nil))

	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "one.example.com", Namespace: "app", Owner: "app/a", Secret: "cert-b"}, hosts["router/one.example.com"])
	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "two.example.com", Namespace: "app", Owner: "app/c", Missing: "cert-gone"}, hosts["router/two.example.com"])
	require.Equal(t, &gatewayHost{Gateway: "router-internal", Hostname: "one.example.com", Namespace: "app", Owner: "app/d", Secret: "cert-d"}, hosts["router-internal/one.example.com"])
	require.Nil(t, hosts["router/three.example.com"])
	require.Empty(t, blocked)
}

func rgRenderApp(t testing.TB, tlsOn bool) []*networkingv1.Ingress {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "router-gateway", "app.yml"))
	require.NoError(t, err)

	m, err := manifest.Load(data, map[string]string{})
	require.NoError(t, err)

	p := &Provider{Engine: &mock.TestEngine{}, Name: "rack", Domain: "example.org", DomainInternal: "internal.example.org"}
	p.templater = templater.New(ktmpl.TemplatesFS)

	ings := []*networkingv1.Ingress{}

	for i := range m.Services {
		s := m.Services[i]

		name, class := "app/ingress", "nginx"
		if s.InternalRouter {
			name, class = "app/ingress-internal", "nginx-internal"
		}

		d, err := p.RenderTemplate(name, map[string]interface{}{
			"Annotations": map[string]string{"cert-manager.io/cluster-issuer": "letsencrypt", "cert-manager.io/private-key-rotation-policy": "Never"},
			"App":         "myapp", "Class": class, "ConvoxDomainTLSCertDisable": tlsOn, "Host": p.ServiceHost("myapp", s), "Idles": false,
			"Namespace": "rack-myapp", "Rack": "rack", "Service": s,
		})
		require.NoError(t, err, s.Name)

		var ing networkingv1.Ingress
		require.NoError(t, yaml.Unmarshal(d, &ing), s.Name)
		ing.CreationTimestamp = am.NewTime(time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC))
		ings = append(ings, &ing)
	}

	return ings
}

func rgSecrets(missing ...string) gatewayEnv {
	return gatewayEnv{
		RackNamespace: "rack-system",
		SecretExists:  func(namespace, name string) bool { return !slices.Contains(missing, namespace+"/"+name) },
		ExternalName:  func(namespace, service string) string { return "" },
	}
}

func rgByAnnotation(plan gatewayPlan, ingress string) []*unstructured.Unstructured {
	out := []*unstructured.Unstructured{}
	for _, o := range plan.Objects {
		if o.GetAnnotations()[routerIngressAnnotation] == ingress {
			out = append(out, o)
		}
	}
	return out
}

func TestRenderedIngressAnnotations(t *testing.T) {
	ings := rgRenderApp(t, true)
	require.Len(t, ings, 12)

	for _, ing := range ings {
		s, blocked := parseIngressSettings(ing)
		require.Empty(t, blocked, ing.Name)
		require.True(t, convoxServerSnippet.MatchString(ing.Annotations[nginxAnnotationPrefix+"server-snippet"]), ing.Name)
		require.NotZero(t, s.ConnectTimeout)
	}
}

func TestTranslateRoutes(t *testing.T) {
	gwRef := func(gw, section string) map[string]interface{} {
		return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gw, "namespace": "rack-system", "sectionName": section}
	}

	t.Run("web", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())

		ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "web.myapp.example.org"))
		require.Equal(t, gatewayAPIVersion, ls.GetAPIVersion())
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, ls.GetLabels())
		require.Equal(t, map[string]string{routerIngressAnnotation: "rack-myapp/web"}, ls.GetAnnotations())
		require.Equal(t, map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system"}, rgAt(t, ls, "spec.parentRef"))
		require.Equal(t, map[string]interface{}{"name": "https", "hostname": "web.myapp.example.org", "port": int64(443), "protocol": "HTTPS", "tls": map[string]interface{}{
			"mode": "Terminate", "certificateRefs": []interface{}{map[string]interface{}{"kind": "Secret", "name": "cert-web"}}}}, rgAt(t, ls, "spec.listeners[0]"))
		require.Len(t, rgAt(t, ls, "spec.listeners"), 1)

		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, r.GetLabels())
		require.Equal(t, map[string]string{routerIngressAnnotation: "rack-myapp/web"}, r.GetAnnotations())
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": ls.GetName(), "sectionName": "https"}}, rgAt(t, r, "spec.parentRefs"))
		require.Equal(t, []interface{}{"web.myapp.example.org"}, rgAt(t, r, "spec.hostnames"))
		require.Equal(t, []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/"}}}, rgAt(t, r, "spec.rules[0].matches"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "web", "port": int64(3000)}}, rgAt(t, r, "spec.rules[0].backendRefs"))
		require.Equal(t, []interface{}{map[string]interface{}{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]interface{}{
			"set": []interface{}{
				map[string]interface{}{"name": "X-Forwarded-Port", "value": "443"},
				map[string]interface{}{"name": "X-Forwarded-Scheme", "value": "%REQ(X-FORWARDED-PROTO)%"},
				map[string]interface{}{"name": "X-Scheme", "value": "%REQ(X-FORWARDED-PROTO)%"},
			},
			"remove": []interface{}{"X-Envoy-External-Address"},
		}}}, rgAt(t, r, "spec.rules[0].filters"))
		require.Equal(t, "443", rgAt(t, r, "spec.rules[0].filters[0].requestHeaderModifier.set[0].value"))
		require.Nil(t, rgAt(t, r, "spec.timeouts"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))
		require.Equal(t, "RequestRedirect", rgAt(t, rd, "spec.rules[0].filters[0].type"))
		require.Equal(t, []interface{}{gwRef("router", "http")}, rgAt(t, rd, "spec.parentRefs"))
		require.Equal(t, []interface{}{"web.myapp.example.org"}, rgAt(t, rd, "spec.hostnames"))
		require.Nil(t, rgAt(t, rd, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

		res := rgResult(t, plan, "rack-myapp", "web")
		require.Equal(t, "router", res.Gateway)
		require.Equal(t, []string{"web-https"}, res.Routes)
		require.Empty(t, res.Blocked)
		require.Empty(t, res.Warnings)
	})

	withoutTLSRow := func(t *testing.T, plan gatewayPlan) {
		require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "web.myapp.example.org")))
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, []interface{}{gwRef("router", "https")}, rgAt(t, r, "spec.parentRefs"))
		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-http")
		require.Equal(t, []interface{}{gwRef("router", "http")}, rgAt(t, h, "spec.parentRefs"))
		require.Equal(t, []interface{}{"web.myapp.example.org"}, rgAt(t, h, "spec.hostnames"))
		require.Equal(t, "80", rgAt(t, h, "spec.rules[0].filters[0].requestHeaderModifier.set[0].value"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "web", "port": int64(3000)}}, rgAt(t, h, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-redirect"))
		require.Equal(t, []string{"web-http", "web-https"}, rgResult(t, plan, "rack-myapp", "web").Routes)
	}

	t.Run("web secret missing", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets("rack-myapp/cert-web"))
		require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "web.myapp.example.org")))
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, []interface{}{gwRef("router", "https")}, rgAt(t, r, "spec.parentRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		withSecret := rgObject(t, translateIngresses(rgRenderApp(t, true), rgSecrets()), "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, rgAt(t, withSecret, "spec"), rgAt(t, rd, "spec"))
		require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))

		res := rgResult(t, plan, "rack-myapp", "web")
		require.Equal(t, []string{"web-https"}, res.Routes)
		require.Equal(t, []string{"certificate cert-web for web.myapp.example.org does not exist yet: served with the default certificate"}, res.Warnings)
	})

	t.Run("secret missing without ssl redirect", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets("rack-myapp/cert-plain"))
		require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "plain.myapp.example.org")))
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "plain-https")
		require.Equal(t, []interface{}{gwRef("router", "https")}, rgAt(t, r, "spec.parentRefs"))
		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "plain-http")
		require.Equal(t, []interface{}{gwRef("router", "http")}, rgAt(t, h, "spec.parentRefs"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "plain", "port": int64(3000)}}, rgAt(t, h, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "plain-redirect"))

		res := rgResult(t, plan, "rack-myapp", "plain")
		require.Equal(t, []string{"plain-http", "plain-https"}, res.Routes)
		require.Equal(t, []string{"certificate cert-plain for plain.myapp.example.org does not exist yet: served with the default certificate"}, res.Warnings)
	})

	t.Run("grpc secret missing", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets("rack-myapp/cert-rpc"))
		r := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpc-https")
		require.Equal(t, []interface{}{gwRef("router", "https")}, rgAt(t, r, "spec.parentRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-http"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "rpc-redirect")
		withSecret := rgObject(t, translateIngresses(rgRenderApp(t, true), rgSecrets()), "HTTPRoute", "rack-myapp", "rpc-redirect")
		require.Equal(t, rgAt(t, withSecret, "spec"), rgAt(t, rd, "spec"))
		require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))

		require.Equal(t, []string{"rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)
	})

	t.Run("web without tls", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, false), rgSecrets())
		withoutTLSRow(t, plan)
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Warnings)
	})

	t.Run("plain", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "plain.myapp.example.org"))
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "plain-https")
		require.Equal(t, ls.GetName(), rgAt(t, r, "spec.parentRefs[0].name"))
		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "plain-http")
		require.Equal(t, []interface{}{"plain.myapp.example.org"}, rgAt(t, h, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "plain-redirect"))
		require.Equal(t, []string{"plain-http", "plain-https"}, rgResult(t, plan, "rack-myapp", "plain").Routes)
	})

	t.Run("rpc", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		g := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpc-https")
		require.Equal(t, gatewayAPIVersion, g.GetAPIVersion())
		require.Equal(t, []interface{}{map[string]interface{}{"name": "rpc", "port": int64(50051)}}, rgAt(t, g, "spec.rules[0].backendRefs"))
		require.Nil(t, rgAt(t, g, "spec.rules[0].matches"))
		require.Equal(t, "443", rgAt(t, g, "spec.rules[0].filters[0].requestHeaderModifier.set[0].value"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-https"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-http"))
		rgObject(t, plan, "HTTPRoute", "rack-myapp", "rpc-redirect")
		require.Equal(t, []string{"rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)
	})

	t.Run("inner", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		objs := rgByAnnotation(plan, "rack-myapp/inner-internal")
		require.NotEmpty(t, objs)
		for _, o := range objs {
			require.Equal(t, "router-internal", o.GetLabels()[routerGatewayLabel], o.GetName())
		}

		ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router-internal", "c.example.io"))
		require.Equal(t, "router-internal", rgAt(t, ls, "spec.parentRef.name"))
		require.Equal(t, "cert-inner-domains", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router-internal", "inner.myapp.internal.example.org")))

		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "inner-internal-https")
		require.Equal(t, []interface{}{
			map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": ls.GetName(), "sectionName": "https"},
			gwRef("router-internal", "https"),
		}, rgAt(t, r, "spec.parentRefs"))
		require.Equal(t, []interface{}{"c.example.io", "inner.myapp.internal.example.org"}, rgAt(t, r, "spec.hostnames"))

		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "inner-internal-http"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "inner-internal-redirect")
		require.Equal(t, []interface{}{"c.example.io", "inner.myapp.internal.example.org"}, rgAt(t, rd, "spec.hostnames"))
		require.Equal(t, []interface{}{gwRef("router-internal", "http")}, rgAt(t, rd, "spec.parentRefs"))

		res := rgResult(t, plan, "rack-myapp", "inner-internal")
		require.Equal(t, "router-internal", res.Gateway)
		require.Equal(t, []string{"inner-internal-https"}, res.Routes)
		require.Empty(t, res.Warnings)
	})

	t.Run("many", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		r1 := rgObject(t, plan, "HTTPRoute", "rack-myapp", "many-https")
		r2 := rgObject(t, plan, "HTTPRoute", "rack-myapp", "many-https-2")
		require.Len(t, rgAt(t, r1, "spec.hostnames"), 16)
		require.Len(t, rgAt(t, r1, "spec.parentRefs"), 16)
		require.Len(t, rgAt(t, r2, "spec.hostnames"), 5)
		require.Equal(t, "d01.example.com", rgAt(t, r1, "spec.hostnames[0]"))
		require.Equal(t, "many.myapp.example.org", rgAt(t, r2, "spec.hostnames[4]"))
		require.Len(t, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "many-redirect"), "spec.hostnames"), 16)
		require.Len(t, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "many-redirect-2"), "spec.hostnames"), 5)
		require.Equal(t, []string{"many-https", "many-https-2"}, rgResult(t, plan, "rack-myapp", "many").Routes)
	})

	t.Run("dom", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		wild := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "*.example.net"))
		require.Equal(t, "*.example.net", rgAt(t, wild, "spec.listeners[0].hostname"))
		require.Equal(t, "cert-dom-domains", rgAt(t, wild, "spec.listeners[0].tls.certificateRefs[0].name"))
		a := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com"))
		require.Equal(t, "cert-dom-domains", rgAt(t, a, "spec.listeners[0].tls.certificateRefs[0].name"))
		own := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "dom.myapp.example.org"))
		require.Equal(t, "cert-dom", rgAt(t, own, "spec.listeners[0].tls.certificateRefs[0].name"))
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "dom-https")
		require.Equal(t, []interface{}{"*.example.net", "a.example.com", "dom.myapp.example.org"}, rgAt(t, r, "spec.hostnames"))
		require.Equal(t, []interface{}{
			map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": wild.GetName(), "sectionName": "https"},
			map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": a.GetName(), "sectionName": "https"},
			map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": own.GetName(), "sectionName": "https"},
		}, rgAt(t, r, "spec.parentRefs"))
		require.Empty(t, rgResult(t, plan, "rack-myapp", "dom").Warnings)
	})

	t.Run("certid", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		for _, host := range []string{"certid.myapp.example.org", "b.example.com"} {
			ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", host))
			require.Equal(t, "my-cert", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"), host)
		}
		require.Empty(t, rgResult(t, plan, "rack-myapp", "certid").Warnings)
	})

	t.Run("contested", func(t *testing.T) {
		ings, env := rgFixture(t, "contested")
		plan := translateIngresses(ings, env)
		res := rgResult(t, plan, "app-b", "web")
		require.Empty(t, res.Routes)
		require.Equal(t, []string{"hostname shop.example.com is served by app-a/web"}, res.Blocked)
		for _, o := range plan.Objects {
			require.NotEqual(t, "app-b", o.GetNamespace(), "%s %s", o.GetKind(), o.GetName())
		}
		require.Equal(t, []string{"web-https"}, rgResult(t, plan, "app-a", "web").Routes)
		require.Equal(t, []string{"x-http", "x-https"}, rgResult(t, plan, "app-c", "x").Routes)
		require.Empty(t, rgResult(t, plan, "app-d", "x").Routes)

		odd := rgResult(t, plan, "app-e", "odd")
		require.Equal(t, []string{"odd-http", "odd-https"}, odd.Routes)
		require.Equal(t, []interface{}{"shop.example.org"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "app-e", "odd-https"), "spec.hostnames"))
	})
}

func TestTranslateTLSHosts(t *testing.T) {
	ings, env := rgFixture(t, "tls")
	plan := translateIngresses(ings, env)

	t.Run("wildcard tls host", func(t *testing.T) {
		ls := rgObject(t, plan, "ListenerSet", "app-t", listenerSetName("router", "a.example.com"))
		require.Equal(t, "a.example.com", rgAt(t, ls, "spec.listeners[0].hostname"))
		require.Equal(t, "wild-cert", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Nil(t, rgFind(plan, "ListenerSet", "app-t", listenerSetName("router", "x.y.example.com")))

		require.Equal(t, []interface{}{"a.example.com", "x.y.example.com"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "app-t", "wild-redirect"), "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "app-t", "wild-http"))

		res := rgResult(t, plan, "app-t", "wild")
		require.Empty(t, res.Blocked)
		require.Empty(t, res.Warnings)
	})

	t.Run("wildcard tls host without its secret", func(t *testing.T) {
		require.Nil(t, rgFind(plan, "ListenerSet", "app-t", listenerSetName("router", "c.example.org")))
		require.Equal(t, []interface{}{"c.example.org"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "app-t", "wild-missing-redirect"), "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "app-t", "wild-missing-http"))
		require.Equal(t, []string{"certificate gone-cert for c.example.org does not exist yet: served with the default certificate"},
			rgResult(t, plan, "app-t", "wild-missing").Warnings)
	})

	t.Run("exact tls host before a wildcard", func(t *testing.T) {
		ls := rgObject(t, plan, "ListenerSet", "app-t", listenerSetName("router", "d.example.io"))
		require.Equal(t, "d-cert", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))
		require.Empty(t, rgResult(t, plan, "app-t", "exact-first").Blocked)
	})

	t.Run("tls block without hosts", func(t *testing.T) {
		require.Equal(t, []string{"tls block any-cert without hosts is not supported"}, rgResult(t, plan, "app-t", "hostless").Blocked)
		require.Nil(t, rgFind(plan, "ListenerSet", "app-t", listenerSetName("router", "b.example.net")))
	})
}

func TestTranslateSharedPath(t *testing.T) {
	prefix := networkingv1.PathTypePrefix

	ingress := func(name string, sec int, paths ...string) *networkingv1.Ingress {
		ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Namespace: "rack-myapp", Name: name, CreationTimestamp: am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC))}}
		ing.Spec.IngressClassName = options.String("nginx")
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"shop.example.com"}, SecretName: "cert-shop"}}
		rule := networkingv1.IngressRule{Host: "shop.example.com", IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{}}}
		for _, p := range paths {
			rule.HTTP.Paths = append(rule.HTTP.Paths, networkingv1.HTTPIngressPath{Path: p, PathType: &prefix, Backend: networkingv1.IngressBackend{
				Service: &networkingv1.IngressServiceBackend{Name: name, Port: networkingv1.ServiceBackendPort{Number: 3000}},
			}})
		}
		ing.Spec.Rules = []networkingv1.IngressRule{rule}
		return ing
	}

	ings := []*networkingv1.Ingress{ingress("api", 50, "/"), ingress("web", 1, "/"), ingress("admin", 60, "/admin"), ingress("mixed", 70, "/", "/v2")}
	env := rgEnv(map[string]bool{"rack-myapp/cert-shop": true}, nil)
	plan := translateIngresses(ings, env)

	matches := func(path string) []interface{} {
		return []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": path}}}
	}

	web := rgResult(t, plan, "rack-myapp", "web")
	require.Equal(t, []string{"web-https"}, web.Routes)
	require.Empty(t, web.Warnings)
	require.Equal(t, matches("/"), rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https"), "spec.rules[0].matches"))
	require.Equal(t, matches("/"), rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect"), "spec.rules[0].matches"))

	api := rgResult(t, plan, "rack-myapp", "api")
	require.Empty(t, api.Routes)
	require.Empty(t, api.Blocked)
	require.Equal(t, []string{"path / of shop.example.com is served by rack-myapp/web"}, api.Warnings)
	require.Empty(t, rgByAnnotation(plan, "rack-myapp/api"))

	admin := rgResult(t, plan, "rack-myapp", "admin")
	require.Equal(t, []string{"admin-https"}, admin.Routes)
	require.Empty(t, admin.Warnings)
	require.Equal(t, matches("/admin"), rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "admin-https"), "spec.rules[0].matches"))

	mixed := rgResult(t, plan, "rack-myapp", "mixed")
	require.Equal(t, []string{"mixed-https"}, mixed.Routes)
	require.Equal(t, []string{"path / of shop.example.com is served by rack-myapp/web"}, mixed.Warnings)
	require.Equal(t, matches("/v2"), rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "mixed-https"), "spec.rules[0].matches"))
	require.Equal(t, matches("/v2"), rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "mixed-redirect"), "spec.rules[0].matches"))

	require.Len(t, rgAt(t, rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "shop.example.com")), "spec.listeners"), 1)

	rev := append([]*networkingv1.Ingress{}, ings...)
	slices.Reverse(rev)
	require.Equal(t, plan, translateIngresses(rev, env))
}

func TestTranslateHostOutsideTLS(t *testing.T) {
	gateway := func(section string) map[string]interface{} {
		return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": section}
	}
	listenerSet := func(host string) map[string]interface{} {
		return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": listenerSetName("router", host), "sectionName": "https"}
	}

	ingress := func(name string, sec int, annotations map[string]string, tls []networkingv1.IngressTLS, hosts ...string) *networkingv1.Ingress {
		ing := passTestIngress("rack-myapp", name, "nginx", hosts[0], annotations)
		ing.CreationTimestamp = am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC))
		for _, host := range hosts[1:] {
			rule := *ing.Spec.Rules[0].DeepCopy()
			rule.Host = host
			ing.Spec.Rules = append(ing.Spec.Rules, rule)
		}
		ing.Spec.TLS = tls
		return ing
	}

	tlsA := []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-a"}}
	env := rgEnv(map[string]bool{"rack-myapp/cert-a": true}, nil)

	redirected := func(t *testing.T, plan gatewayPlan, kind string) {
		t.Helper()

		r := rgObject(t, plan, kind, "rack-myapp", "web-https")
		require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, r, "spec.hostnames"))
		require.Equal(t, []interface{}{listenerSet("a.example.com"), gateway("https")}, rgAt(t, r, "spec.parentRefs"))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, rd, "spec.hostnames"))
		require.Equal(t, []interface{}{gateway("http")}, rgAt(t, rd, "spec.parentRefs"))
		require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))

		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))
		require.Nil(t, rgFind(plan, "GRPCRoute", "rack-myapp", "web-http"))
		require.NotNil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com")))
		require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "b.example.com")))

		res := rgResult(t, plan, "rack-myapp", "web")
		require.Equal(t, []string{"web-https"}, res.Routes)
		require.Empty(t, res.Blocked)
		require.Empty(t, res.Warnings)
	}

	t.Run("redirect on", func(t *testing.T) {
		ings := []*networkingv1.Ingress{ingress("web", 1, nil, tlsA, "a.example.com", "b.example.com")}
		redirected(t, translateIngresses(ings, env), "HTTPRoute")

		hosts, _ := gatewayHostnames(ings, env)
		require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "a.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Secret: "cert-a"}, hosts["router/a.example.com"])
		require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "b.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Default: true}, hosts["router/b.example.com"])
	})

	t.Run("tls entry without a secret name", func(t *testing.T) {
		tls := append(slices.Clone(tlsA), networkingv1.IngressTLS{Hosts: []string{"b.example.com"}})
		plan := translateIngresses([]*networkingv1.Ingress{ingress("web", 1, nil, tls, "a.example.com", "b.example.com")}, env)
		redirected(t, plan, "HTTPRoute")
	})

	t.Run("grpc", func(t *testing.T) {
		plan := translateIngresses([]*networkingv1.Ingress{ingress("web", 1, map[string]string{nginxAnnotationPrefix + "backend-protocol": "GRPC"}, tlsA, "a.example.com", "b.example.com")}, env)
		redirected(t, plan, "GRPCRoute")
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-https"))
	})

	t.Run("redirect off", func(t *testing.T) {
		plan := translateIngresses([]*networkingv1.Ingress{ingress("web", 1, map[string]string{nginxAnnotationPrefix + "ssl-redirect": "false"}, tlsA, "a.example.com", "b.example.com")}, env)

		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, []interface{}{listenerSet("a.example.com"), gateway("https")}, rgAt(t, r, "spec.parentRefs"))
		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-http")
		require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, h, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-redirect"))
		require.Equal(t, []string{"web-http", "web-https"}, rgResult(t, plan, "rack-myapp", "web").Routes)
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Warnings)
	})

	t.Run("no tls entry", func(t *testing.T) {
		plan := translateIngresses([]*networkingv1.Ingress{ingress("web", 1, nil, nil, "a.example.com", "b.example.com")}, env)

		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, []interface{}{gateway("https")}, rgAt(t, r, "spec.parentRefs"))
		h := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-http")
		require.Equal(t, []interface{}{"a.example.com", "b.example.com"}, rgAt(t, h, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-redirect"))
		require.Equal(t, []string{"web-http", "web-https"}, rgResult(t, plan, "rack-myapp", "web").Routes)
	})

	t.Run("named outside the tls block by another ingress", func(t *testing.T) {
		other := ingress("other", 2, nil, []networkingv1.IngressTLS{{Hosts: []string{"c.example.com"}, SecretName: "cert-c"}}, "c.example.com", "b.example.com")
		other.Spec.Rules[1].HTTP.Paths[0].Path = "/other"
		plan := translateIngresses([]*networkingv1.Ingress{ingress("web", 1, nil, nil, "b.example.com"), other}, rgEnv(map[string]bool{"rack-myapp/cert-c": true}, nil))

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, []interface{}{"b.example.com"}, rgAt(t, rd, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))
		require.Equal(t, []interface{}{gateway("https")}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
		require.Equal(t, []string{"web-https"}, rgResult(t, plan, "rack-myapp", "web").Routes)
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Warnings)
	})
}

func TestTranslateSharedPathAsWritten(t *testing.T) {
	specific := networkingv1.PathTypeImplementationSpecific

	ingress := func(name string, sec int, regex bool, path string) *networkingv1.Ingress {
		ing := passTestIngress("rack-myapp", name, "nginx", "shop.example.com", map[string]string{nginxAnnotationPrefix + "use-regex": strconv.FormatBool(regex)})
		ing.CreationTimestamp = am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC))
		ing.Spec.Rules[0].HTTP.Paths[0].Path = path
		ing.Spec.Rules[0].HTTP.Paths[0].PathType = &specific
		return ing
	}

	plan := translateIngresses([]*networkingv1.Ingress{
		ingress("first", 1, true, "/api"),
		ingress("second", 2, true, "/api.*"),
		ingress("root", 3, false, "/"),
		ingress("bare", 4, false, ""),
	}, rgEnv(nil, nil))

	require.Equal(t, []string{"first-http", "first-https"}, rgResult(t, plan, "rack-myapp", "first").Routes)
	require.Equal(t, []string{"path /api.* of shop.example.com is served by rack-myapp/first"}, rgResult(t, plan, "rack-myapp", "second").Warnings)
	require.Empty(t, rgResult(t, plan, "rack-myapp", "second").Routes)
	require.Equal(t, []string{"path / of shop.example.com is served by rack-myapp/root"}, rgResult(t, plan, "rack-myapp", "bare").Warnings)
}

func TestTranslateGRPCHTTP(t *testing.T) {
	gwRef := func(gw, section string) []interface{} {
		return []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gw, "namespace": "rack-system", "sectionName": section}}
	}

	plain := func(t *testing.T, g *unstructured.Unstructured, backends []interface{}) {
		t.Helper()
		require.Equal(t, gatewayAPIVersion, g.GetAPIVersion())
		require.Nil(t, rgAt(t, g, "spec.rules[0].matches"))
		require.Equal(t, backends, rgAt(t, g, "spec.rules[0].backendRefs"))
		require.Equal(t, "80", rgAt(t, g, "spec.rules[0].filters[0].requestHeaderModifier.set[0].value"))
	}

	t.Run("host without a tls block", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, false), rgSecrets())

		g := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpc-http")
		plain(t, g, []interface{}{map[string]interface{}{"name": "rpc", "port": int64(50051)}})
		require.Equal(t, gwRef("router", "http"), rgAt(t, g, "spec.parentRefs"))
		require.Equal(t, []interface{}{"rpc.myapp.example.org"}, rgAt(t, g, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-http"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-redirect"))
		require.Equal(t, []string{"rpc-http", "rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)

		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "rpc-http")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "GRPCRoute", "name": "rpc-http"}}, rgAt(t, b, "spec.targetRefs"))
		require.Nil(t, rgAt(t, b, "spec.httpUpgrade"))

		s := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpcs-http")
		plain(t, s, []interface{}{map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": "rpcs-50051-grpcs"}})
		require.Equal(t, rgAt(t, rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpcs-https"), "spec.rules[0].backendRefs"), rgAt(t, s, "spec.rules[0].backendRefs"))
	})

	t.Run("internal host without a tls block", func(t *testing.T) {
		ing := passTestIngress("rack-myapp", "rpc", "nginx-internal", "rpc.myapp.internal.example.org", map[string]string{nginxAnnotationPrefix + "backend-protocol": "GRPC"})
		plan := translateIngresses([]*networkingv1.Ingress{ing}, rgSecrets())

		g := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpc-http")
		plain(t, g, []interface{}{map[string]interface{}{"name": "web", "port": int64(3000)}})
		require.Equal(t, gwRef("router-internal", "http"), rgAt(t, g, "spec.parentRefs"))
		require.Equal(t, "router-internal", g.GetLabels()[routerGatewayLabel])
		require.Equal(t, []string{"rpc-http", "rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)
	})

	t.Run("tls block with ssl redirect off", func(t *testing.T) {
		ings := rgRenderApp(t, true)
		for _, ing := range ings {
			if ing.Name == "rpc" {
				ing.Annotations[nginxAnnotationPrefix+"ssl-redirect"] = "false"
			}
		}
		plan := translateIngresses(ings, rgSecrets())

		g := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpc-http")
		require.Equal(t, gwRef("router", "http"), rgAt(t, g, "spec.parentRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-redirect"))
		require.Equal(t, []string{"rpc-http", "rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)
	})

	t.Run("tls block with ssl redirect on", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())

		require.Nil(t, rgFind(plan, "GRPCRoute", "rack-myapp", "rpc-http"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "rpc-http"))
		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "rpc-redirect")
		require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))
		require.Equal(t, []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/"}}}, rgAt(t, rd, "spec.rules[0].matches"))
		require.Equal(t, []string{"rpc-https"}, rgResult(t, plan, "rack-myapp", "rpc").Routes)
	})
}

func TestTranslateACMESolver(t *testing.T) {
	gwRef := func(section string) []interface{} {
		return []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": section}}
	}

	fixture := func(t *testing.T, namespace string, created time.Time, app bool) ([]*networkingv1.Ingress, gatewayEnv) {
		ings, env := rgFixture(t, "acme")
		require.Equal(t, "cm-acme-http-solver-abcde", ings[1].Name)
		ings[1].Namespace = namespace
		ings[1].CreationTimestamp = am.NewTime(created)
		if !app {
			ings = ings[1:]
		}
		return ings, env
	}

	solverOnly := func(t *testing.T, plan gatewayPlan, namespace string) {
		t.Helper()

		res := rgResult(t, plan, namespace, "cm-acme-http-solver-abcde")
		require.Equal(t, []string{"cm-acme-http-solver-abcde-http"}, res.Routes)
		require.Empty(t, res.Blocked)
		require.Empty(t, res.Warnings)

		h := rgObject(t, plan, "HTTPRoute", namespace, "cm-acme-http-solver-abcde-http")
		require.Equal(t, gwRef("http"), rgAt(t, h, "spec.parentRefs"))
		require.Equal(t, []interface{}{"shop.example.com"}, rgAt(t, h, "spec.hostnames"))
		require.Equal(t, []interface{}{map[string]interface{}{"path": map[string]interface{}{"type": "Exact", "value": "/.well-known/acme-challenge/tok123"}}}, rgAt(t, h, "spec.rules[0].matches"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "cm-acme-http-solver-x7k2p", "port": int64(8089)}}, rgAt(t, h, "spec.rules[0].backendRefs"))
		require.Nil(t, rgFind(plan, "HTTPRoute", namespace, "cm-acme-http-solver-abcde-https"))
		require.Nil(t, rgFind(plan, "HTTPRoute", namespace, "cm-acme-http-solver-abcde-redirect"))
		require.Nil(t, rgFind(plan, "ListenerSet", namespace, listenerSetName("router", "shop.example.com")))
	}

	appServes := func(t *testing.T, plan gatewayPlan) {
		t.Helper()

		web := rgResult(t, plan, "rack-myapp", "web")
		require.Equal(t, []string{"web-https"}, web.Routes)
		require.Empty(t, web.Blocked)
		require.Empty(t, web.Warnings)

		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
		require.Equal(t, gwRef("http"), rgAt(t, rd, "spec.parentRefs"))
		require.Equal(t, []interface{}{"shop.example.com", "web.myapp.example.org"}, rgAt(t, rd, "spec.hostnames"))
		require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

		ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "shop.example.com"))
		require.Equal(t, "rack-myapp/web", ls.GetAnnotations()[routerIngressAnnotation])
	}

	t.Run("same namespace", func(t *testing.T) {
		ings, env := rgFixture(t, "acme")
		plan := translateIngresses(ings, env)

		appServes(t, plan)
		require.Equal(t, []string{"cm-acme-http-solver-abcde-http", "cm-acme-http-solver-abcde-https"}, rgResult(t, plan, "rack-myapp", "cm-acme-http-solver-abcde").Routes)
		rgObject(t, plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-http")
		rgObject(t, plan, "HTTPRoute", "rack-myapp", "cm-acme-http-solver-abcde-https")
	})

	t.Run("host owned by another namespace", func(t *testing.T) {
		ings, env := fixture(t, "rack-system", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), true)
		plan := translateIngresses(ings, env)

		appServes(t, plan)
		solverOnly(t, plan, "rack-system")
	})

	t.Run("host owned by nobody else", func(t *testing.T) {
		ings, env := fixture(t, "rack-system", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), false)
		plan := translateIngresses(ings, env)

		solverOnly(t, plan, "rack-system")
		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
	})

	t.Run("solver older than the app in another namespace", func(t *testing.T) {
		ings, env := fixture(t, "rack-system", time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC), true)
		plan := translateIngresses(ings, env)

		appServes(t, plan)
		solverOnly(t, plan, "rack-system")

		hosts, blocked := gatewayHostnames(ings, env)
		require.Equal(t, "rack-myapp/web", hosts["router/shop.example.com"].Owner)
		require.Empty(t, blocked)
	})

	t.Run("solver with a tls block", func(t *testing.T) {
		ings, env := fixture(t, "rack-system", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), true)
		ings[1].Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"shop.example.com"}, SecretName: "cert-solver"}}
		plan := translateIngresses(ings, env)

		res := rgResult(t, plan, "rack-system", "cm-acme-http-solver-abcde")
		require.Empty(t, res.Routes)
		require.Equal(t, []string{"hostname shop.example.com is served by rack-myapp/web"}, res.Blocked)
	})

	t.Run("solver with a path outside the challenge", func(t *testing.T) {
		ings, env := fixture(t, "rack-system", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), true)
		paths := &ings[1].Spec.Rules[0].HTTP.Paths
		extra := (*paths)[0]
		extra.Path = "/"
		*paths = append(*paths, extra)
		plan := translateIngresses(ings, env)

		res := rgResult(t, plan, "rack-system", "cm-acme-http-solver-abcde")
		require.Empty(t, res.Routes)
		require.Equal(t, []string{"hostname shop.example.com is served by rack-myapp/web"}, res.Blocked)
	})
}

func TestTranslateRouteLimits(t *testing.T) {
	ingress := func(name string, backends, paths int) *networkingv1.Ingress {
		host := name + ".example.com"
		rule := networkingv1.IngressRule{Host: host, IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{}}}
		for b := 0; b < backends; b++ {
			for p := 0; p < paths; p++ {
				rule.HTTP.Paths = append(rule.HTTP.Paths, networkingv1.HTTPIngressPath{
					Path: fmt.Sprintf("/s%02d/p%02d", b, p),
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: fmt.Sprintf("s%02d", b), Port: networkingv1.ServiceBackendPort{Number: 3000},
					}},
				})
			}
		}

		ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Namespace: "app-l", Name: name}}
		ing.Spec.IngressClassName = options.String("nginx")
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: "cert-" + name}}
		ing.Spec.Rules = []networkingv1.IngressRule{rule}
		return ing
	}

	count := func(t *testing.T, o *unstructured.Unstructured) (int, int) {
		rules, ok := rgAt(t, o, "spec.rules").([]interface{})
		require.True(t, ok, o.GetName())
		n := 0
		for i := range rules {
			matches, ok := rgAt(t, o, fmt.Sprintf("spec.rules[%d].matches", i)).([]interface{})
			require.True(t, ok, o.GetName())
			n += len(matches)
		}
		return len(rules), n
	}

	tests := []struct {
		name            string
		backends, paths int
		rules, matches  int
		blocked         bool
	}{
		{"backends", 17, 1, 16, 16, true},
		{"paths", 2, 40, 2, 64, true},
		{"wide", 3, 64, 1, 64, true},
		{"fits", 16, 4, 16, 64, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := translateIngresses([]*networkingv1.Ingress{ingress(tt.name, tt.backends, tt.paths)}, rgEnv(map[string]bool{"app-l/cert-" + tt.name: true}, nil))

			res := rgResult(t, plan, "app-l", tt.name)
			if tt.blocked {
				require.Equal(t, []string{fmt.Sprintf("hostname %s.example.com needs more than 16 backends or 64 paths", tt.name)}, res.Blocked)
			} else {
				require.Empty(t, res.Blocked)
			}

			for _, suffix := range []string{"https", "redirect"} {
				rules, matches := count(t, rgObject(t, plan, "HTTPRoute", "app-l", tt.name+"-"+suffix))
				require.Equal(t, tt.rules, rules, suffix)
				require.Equal(t, tt.matches, matches, suffix)
			}
		})
	}
}

func TestTranslateBlockedPaths(t *testing.T) {
	is := networkingv1.PathTypeImplementationSpecific
	exact := networkingv1.PathTypeExact

	service := func(name string) networkingv1.IngressBackend {
		return networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: name, Port: networkingv1.ServiceBackendPort{Number: 50051}}}
	}

	ingress := func(name, protocol string, paths ...networkingv1.HTTPIngressPath) *networkingv1.Ingress {
		host := name + ".example.com"
		ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Namespace: "app-b", Name: name, Annotations: map[string]string{}}}
		if protocol != "" {
			ing.Annotations[nginxAnnotationPrefix+"backend-protocol"] = protocol
		}
		ing.Spec.IngressClassName = options.String("nginx")
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: "cert-" + name}}
		ing.Spec.Rules = []networkingv1.IngressRule{{Host: host, IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: paths}}}}
		return ing
	}

	regex := func(ing *networkingv1.Ingress) *networkingv1.Ingress {
		ing.Annotations[nginxAnnotationPrefix+"use-regex"] = "true"
		return ing
	}

	root := map[string]interface{}{"path": map[string]interface{}{"type": "PathPrefix", "value": "/"}}

	tests := []struct {
		name    string
		ing     *networkingv1.Ingress
		blocked []string
		kind    string
		matches []interface{}
	}{
		{
			name:    "grpc path below the root",
			ing:     ingress("rpc", "GRPC", networkingv1.HTTPIngressPath{Path: "/", PathType: &is, Backend: service("rpc")}, networkingv1.HTTPIngressPath{Path: "/api", PathType: &is, Backend: service("rpc")}),
			blocked: []string{"path /api is not supported with backend-protocol grpc"},
			kind:    "GRPCRoute",
		},
		{
			name:    "grpcs exact root",
			ing:     ingress("rpcs", "grpcs", networkingv1.HTTPIngressPath{PathType: &is, Backend: service("rpcs")}, networkingv1.HTTPIngressPath{Path: "/", PathType: &exact, Backend: service("rpcs")}),
			blocked: []string{"path / is not supported with backend-protocol grpcs"},
			kind:    "GRPCRoute",
		},
		{
			name:    "grpc regex paths",
			ing:     regex(ingress("rpcre", "GRPC", networkingv1.HTTPIngressPath{PathType: &is, Backend: service("rpcre")}, networkingv1.HTTPIngressPath{Path: "/api", PathType: &is, Backend: service("rpcre")}, networkingv1.HTTPIngressPath{Path: "/", PathType: &is, Backend: service("rpcre")})),
			blocked: []string{"path / with use-regex is not supported with backend-protocol grpc", "path /api with use-regex is not supported with backend-protocol grpc"},
			kind:    "GRPCRoute",
		},
		{
			name: "resource backend",
			ing: ingress("res", "", networkingv1.HTTPIngressPath{Path: "/", PathType: &is, Backend: service("web")}, networkingv1.HTTPIngressPath{Path: "/static", PathType: &is, Backend: networkingv1.IngressBackend{
				Resource: &corev1.TypedLocalObjectReference{APIGroup: options.String("k8s.example.com"), Kind: "StorageBucket", Name: "static"},
			}}),
			blocked: []string{"backend resource StorageBucket static is not supported"},
			kind:    "HTTPRoute",
			matches: []interface{}{root},
		},
		{
			name:    "path without a backend service",
			ing:     ingress("nosvc", "", networkingv1.HTTPIngressPath{Path: "/", PathType: &is, Backend: service("web")}, networkingv1.HTTPIngressPath{Path: "/empty", PathType: &is}),
			blocked: []string{"a path without a backend service is not supported"},
			kind:    "HTTPRoute",
			matches: []interface{}{root},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := translateIngresses([]*networkingv1.Ingress{tt.ing}, rgEnv(map[string]bool{"app-b/cert-" + tt.ing.Name: true}, nil))

			res := rgResult(t, plan, "app-b", tt.ing.Name)
			require.Equal(t, tt.blocked, res.Blocked)
			require.Equal(t, []string{tt.ing.Name + "-https"}, res.Routes)

			r := rgObject(t, plan, tt.kind, "app-b", tt.ing.Name+"-https")
			require.Len(t, rgAt(t, r, "spec.rules"), 1)
			if tt.matches == nil {
				require.Nil(t, rgAt(t, r, "spec.rules[0].matches"))
			} else {
				require.Equal(t, tt.matches, rgAt(t, r, "spec.rules[0].matches"))
			}
		})
	}
}

func TestGatewayDuration(t *testing.T) {
	crds, _, err := embeddedRouterGatewayCRDs()
	require.NoError(t, err)

	crd := manifestObject(t, decodeManifestDocuments(t, crds), "CustomResourceDefinition", "backendtrafficpolicies.gateway.envoyproxy.io")

	patterns := []string{}
	for _, field := range []string{"tcp.properties.connectTimeout", "http.properties.streamIdleTimeout"} {
		pattern, ok := rgAt(t, crd, "spec.versions[0].schema.openAPIV3Schema.properties.spec.properties.timeout.properties."+field+".pattern").(string)
		require.True(t, ok, field)
		patterns = append(patterns, pattern)
	}

	for seconds, want := range map[int64]string{
		0:         "0s",
		60:        "60s",
		99999:     "99999s",
		100000:    "27h46m40s",
		100020:    "27h47m",
		108000:    "30h",
		604800:    "168h",
		360000000: "99999h",
		360003661: "99999h",
	} {
		got := gatewayDuration(seconds)
		require.Equal(t, want, got, seconds)
		for _, pattern := range patterns {
			require.Regexp(t, pattern, got, seconds)
		}
	}
}

func TestTranslatePolicies(t *testing.T) {
	cb := int64(4294967295)

	t.Run("web", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())

		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "web-https")
		require.Equal(t, envoyGatewayAPIVersion, b.GetAPIVersion())
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, b.GetLabels())
		require.Equal(t, map[string]string{routerIngressAnnotation: "rack-myapp/web"}, b.GetAnnotations())
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": "web-https"}}, rgAt(t, b, "spec.targetRefs"))
		require.Equal(t, map[string]interface{}{"tcp": map[string]interface{}{"connectTimeout": "60s"}, "http": map[string]interface{}{
			"requestTimeout": "0s", "streamIdleTimeout": "60s", "connectionIdleTimeout": "1s"}}, rgAt(t, b, "spec.timeout"))
		require.Equal(t, map[string]interface{}{"numRetries": int64(2), "retryOn": map[string]interface{}{"triggers": []interface{}{"connect-failure", "refused-stream"}}}, rgAt(t, b, "spec.retry"))
		require.Equal(t, map[string]interface{}{"maxConnections": cb, "maxPendingRequests": cb, "maxParallelRequests": cb}, rgAt(t, b, "spec.circuitBreaker"))
		require.Equal(t, []interface{}{map[string]interface{}{"type": "websocket"}, map[string]interface{}{"type": "spdy/3.1"}}, rgAt(t, b, "spec.httpUpgrade"))
		require.Nil(t, rgAt(t, b, "spec.requestBuffer"))
		require.Nil(t, rgAt(t, b, "spec.loadBalancer"))
		require.Nil(t, rgFind(plan, "BackendTrafficPolicy", "rack-myapp", "web-redirect"))
		require.Nil(t, rgFind(plan, "SecurityPolicy", "rack-myapp", "web-https"))
	})

	t.Run("slow", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "slow-https")
		require.Equal(t, "120s", rgAt(t, b, "spec.timeout.tcp.connectTimeout"))
		require.Equal(t, "120s", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
	})

	t.Run("week", func(t *testing.T) {
		ing := passTestIngress("rack-myapp", "week", "nginx", "week.example.com", map[string]string{
			nginxAnnotationPrefix + "proxy-read-timeout":    "604800",
			nginxAnnotationPrefix + "proxy-connect-timeout": "604800",
		})
		plan := translateIngresses([]*networkingv1.Ingress{ing}, rgSecrets())
		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "week-https")
		require.Equal(t, "168h", rgAt(t, b, "spec.timeout.tcp.connectTimeout"))
		require.Equal(t, "168h", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
		require.Empty(t, rgResult(t, plan, "rack-myapp", "week").Blocked)
	})

	t.Run("sticky", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, false), rgSecrets())
		https := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "sticky-https")
		require.Equal(t, map[string]interface{}{"type": "ConsistentHash", "consistentHash": map[string]interface{}{"type": "Cookie", "cookie": map[string]interface{}{
			"name": "CONVOXSESSION", "ttl": "0s", "attributes": map[string]interface{}{"Path": "/", "Secure": ""}}}}, rgAt(t, https, "spec.loadBalancer"))
		http := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "sticky-http")
		require.Equal(t, map[string]interface{}{"Path": "/"}, rgAt(t, http, "spec.loadBalancer.consistentHash.cookie.attributes"))
		require.Equal(t, "CONVOXSESSION", rgAt(t, http, "spec.loadBalancer.consistentHash.cookie.name"))
	})

	t.Run("wl", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		s := rgObject(t, plan, "SecurityPolicy", "rack-myapp", "wl-https")
		require.Equal(t, envoyGatewayAPIVersion, s.GetAPIVersion())
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": "wl-https"}}, rgAt(t, s, "spec.targetRefs"))
		require.Equal(t, map[string]interface{}{"defaultAction": "Deny", "rules": []interface{}{map[string]interface{}{"action": "Allow", "principal": map[string]interface{}{
			"clientCIDRs": []interface{}{"10.0.0.0/8", "192.168.0.0/16"}}}}}, rgAt(t, s, "spec.authorization"))
		require.Nil(t, rgFind(plan, "SecurityPolicy", "rack-myapp", "wl-redirect"))
		require.Empty(t, rgResult(t, plan, "rack-myapp", "wl").Blocked)
	})

	t.Run("wl without a valid entry", func(t *testing.T) {
		ings := rgRenderApp(t, true)
		for _, ing := range ings {
			if ing.Name == "wl" {
				ing.Annotations[nginxAnnotationPrefix+"whitelist-source-range"] = "bogus"
			}
		}
		plan := translateIngresses(ings, rgSecrets())
		s := rgObject(t, plan, "SecurityPolicy", "rack-myapp", "wl-https")
		require.Equal(t, map[string]interface{}{"defaultAction": "Deny"}, rgAt(t, s, "spec.authorization"))
		require.Equal(t, []string{"annotation nginx.ingress.kubernetes.io/whitelist-source-range entry bogus is not a CIDR"}, rgResult(t, plan, "rack-myapp", "wl").Blocked)
	})

	t.Run("secure", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		be := rgObject(t, plan, "Backend", "rack-myapp", "secure-3000-https")
		require.Equal(t, envoyGatewayAPIVersion, be.GetAPIVersion())
		require.Equal(t, map[string]string{routerIngressAnnotation: "rack-myapp/secure"}, be.GetAnnotations())
		require.Equal(t, map[string]interface{}{"type": "KubernetesService", "kubernetesService": map[string]interface{}{"name": "secure", "port": int64(3000)},
			"tls": map[string]interface{}{"insecureSkipVerify": true, "alpnProtocols": []interface{}{"http/1.1"}}}, be.Object["spec"])
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "secure-https")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": "secure-3000-https"}}, rgAt(t, r, "spec.rules[0].backendRefs"))
		rd := rgObject(t, plan, "HTTPRoute", "rack-myapp", "secure-redirect")
		require.Nil(t, rgAt(t, rd, "spec.rules[0].backendRefs"))
	})

	t.Run("rpcs", func(t *testing.T) {
		plan := translateIngresses(rgRenderApp(t, true), rgSecrets())
		be := rgObject(t, plan, "Backend", "rack-myapp", "rpcs-50051-grpcs")
		require.Equal(t, map[string]interface{}{"type": "KubernetesService", "kubernetesService": map[string]interface{}{"name": "rpcs", "port": int64(50051)},
			"tls": map[string]interface{}{"insecureSkipVerify": true}}, be.Object["spec"])
		g := rgObject(t, plan, "GRPCRoute", "rack-myapp", "rpcs-https")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": "rpcs-50051-grpcs"}}, rgAt(t, g, "spec.rules[0].backendRefs"))
		b := rgObject(t, plan, "BackendTrafficPolicy", "rack-myapp", "rpcs-https")
		require.Equal(t, "GRPCRoute", rgAt(t, b, "spec.targetRefs[0].kind"))
		require.Nil(t, rgAt(t, b, "spec.httpUpgrade"))
		require.NotNil(t, rgAt(t, b, "spec.timeout"))
		require.Nil(t, rgFind(plan, "Backend", "rack-myapp", "rpc-50051-grpcs"))
	})

	t.Run("externalname", func(t *testing.T) {
		ings, env := rgFixture(t, "externalname")
		plan := translateIngresses(ings, env)
		be := rgObject(t, plan, "Backend", "rack-myapp", "web-http-8080-ext")
		require.Equal(t, map[string]interface{}{"endpoints": []interface{}{map[string]interface{}{"fqdn": map[string]interface{}{
			"hostname": "keda-add-ons-http-interceptor-proxy.keda.svc.cluster.local", "port": int64(8080)}}}}, be.Object["spec"])
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
		require.Equal(t, []interface{}{map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": "web-http-8080-ext"}}, rgAt(t, r, "spec.rules[0].backendRefs"))
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Blocked)
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Warnings)
	})

	t.Run("externalname https on the internal gateway", func(t *testing.T) {
		ings, _ := rgFixture(t, "externalname")
		ings[0].Spec.IngressClassName = options.String("nginx-internal")
		ings[0].Annotations[nginxAnnotationPrefix+"backend-protocol"] = "https"
		plan := translateIngresses(ings, rgEnv(map[string]bool{"rack-myapp/cert-web": true}, map[string]string{"rack-myapp/web-http": "web.other.svc.cluster.local"}))
		be := rgObject(t, plan, "Backend", "rack-myapp", "web-http-8080-ext-https-internal")
		require.Equal(t, "router-internal", be.GetLabels()[routerGatewayLabel])
		require.Equal(t, map[string]interface{}{
			"endpoints": []interface{}{map[string]interface{}{"fqdn": map[string]interface{}{"hostname": "web.other.svc.cluster.local", "port": int64(8080)}}},
			"tls":       map[string]interface{}{"insecureSkipVerify": true, "alpnProtocols": []interface{}{"http/1.1"}},
		}, be.Object["spec"])
	})

	t.Run("externalname with a trailing dot", func(t *testing.T) {
		ings, _ := rgFixture(t, "externalname")
		plan := translateIngresses(ings, rgEnv(map[string]bool{"rack-myapp/cert-web": true}, map[string]string{"rack-myapp/web-http": "web.other.svc.cluster.local."}))
		be := rgObject(t, plan, "Backend", "rack-myapp", "web-http-8080-ext")
		require.Equal(t, map[string]interface{}{"endpoints": []interface{}{map[string]interface{}{"fqdn": map[string]interface{}{
			"hostname": "web.other.svc.cluster.local", "port": int64(8080)}}}}, be.Object["spec"])
		require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Blocked)
	})

	t.Run("externalname ip address", func(t *testing.T) {
		for _, address := range []string{"10.1.2.3", "fd00::1"} {
			ings, _ := rgFixture(t, "externalname")
			plan := translateIngresses(ings, rgEnv(map[string]bool{"rack-myapp/cert-web": true}, map[string]string{"rack-myapp/web-http": address}))
			be := rgObject(t, plan, "Backend", "rack-myapp", "web-http-8080-ext")
			require.Equal(t, map[string]interface{}{"endpoints": []interface{}{map[string]interface{}{"ip": map[string]interface{}{
				"address": address, "port": int64(8080)}}}}, be.Object["spec"], address)
			require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Blocked, address)
		}
	})

	t.Run("whole app plan", func(t *testing.T) {
		ings := rgRenderApp(t, true)
		plan := translateIngresses(ings, rgSecrets("rack-myapp/cert-sticky"))

		firstRoute := -1
		seen := map[string]bool{}
		for i, o := range plan.Objects {
			switch o.GetKind() {
			case "HTTPRoute", "GRPCRoute":
				if firstRoute < 0 {
					firstRoute = i
				}
			default:
				require.Equal(t, -1, firstRoute, "%s %s after a route", o.GetKind(), o.GetName())
			}
			key := strings.Join([]string{o.GetAPIVersion(), o.GetKind(), o.GetNamespace(), o.GetName()}, "/")
			require.False(t, seen[key], key)
			seen[key] = true
			require.NotPanics(t, func() { o.DeepCopy() }, key)
		}
		require.Positive(t, firstRoute)

		for _, kind := range []string{"Backend", "BackendTrafficPolicy", "SecurityPolicy", "ListenerSet", "HTTPRoute", "GRPCRoute"} {
			found := false
			for _, o := range plan.Objects {
				found = found || o.GetKind() == kind
			}
			require.True(t, found, kind)
		}

		for _, o := range plan.Objects {
			switch o.GetKind() {
			case "HTTPRoute", "GRPCRoute":
				if strings.HasSuffix(o.GetName(), "-redirect") || strings.Contains(o.GetName(), "-redirect-") {
					require.Nil(t, rgFind(plan, "BackendTrafficPolicy", o.GetNamespace(), o.GetName()), o.GetName())
					continue
				}
				require.NotNil(t, rgFind(plan, "BackendTrafficPolicy", o.GetNamespace(), o.GetName()), o.GetName())
			}
		}

		rev := append([]*networkingv1.Ingress{}, ings...)
		slices.Reverse(rev)
		require.Equal(t, plan, translateIngresses(rev, rgSecrets("rack-myapp/cert-sticky")))
	})
}

func BenchmarkTranslateIngresses(b *testing.B) {
	base := rgRenderApp(b, true)

	ings := []*networkingv1.Ingress{}
	for i := 0; i < 1000; i++ {
		for _, ing := range base {
			if ing.Name != "web" && ing.Name != "dom" {
				continue
			}
			c := ing.DeepCopy()
			c.Namespace = fmt.Sprintf("rack-app%04d", i)
			for j := range c.Spec.Rules {
				if strings.HasSuffix(c.Spec.Rules[j].Host, ".myapp.example.org") {
					c.Spec.Rules[j].Host = strings.Replace(c.Spec.Rules[j].Host, ".myapp.", fmt.Sprintf(".app%04d.", i), 1)
				}
			}
			ings = append(ings, c)
		}
	}
	env := rgSecrets()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan := translateIngresses(ings, env)
		if len(plan.Ingresses) != 2000 {
			b.Fatalf("translated %d Ingresses", len(plan.Ingresses))
		}
	}
}

func rgCertificateIngress(name string, sec int, tls []networkingv1.IngressTLS, hosts ...string) *networkingv1.Ingress {
	ing := passTestIngress("rack-myapp", name, "nginx", hosts[0], nil)
	ing.CreationTimestamp = am.NewTime(time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC))
	for _, host := range hosts[1:] {
		rule := *ing.Spec.Rules[0].DeepCopy()
		rule.Host = host
		ing.Spec.Rules = append(ing.Spec.Rules, rule)
	}
	ing.Spec.TLS = tls
	return ing
}

func rgCertificateEnv(now time.Time, certs map[string]*gatewayCertificate) gatewayEnv {
	return gatewayEnv{
		RackNamespace: "rack-system",
		Now:           now,
		SecretExists:  func(namespace, name string) bool { _, ok := certs[namespace+"/"+name]; return ok },
		Certificate:   func(namespace, name string) *gatewayCertificate { return certs[namespace+"/"+name] },
		SecretCopy:    func(namespace, name string) string { return name + "-envoy-tls" },
		ExternalName:  func(namespace, service string) string { return "" },
	}
}

func TestTranslateUnusableCertificate(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gateway := func(section string) map[string]interface{} {
		return map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": section}
	}
	listenerSet := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": listenerSetName("router", "a.example.com"), "sectionName": "https"}
	tlsA := []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-a"}}
	ings := []*networkingv1.Ingress{rgCertificateIngress("web", 1, tlsA, "a.example.com")}

	for _, tt := range []struct {
		name    string
		cert    *gatewayCertificate
		usable  bool
		missing bool
		line    string
	}{
		{name: "usable", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: []string{"a.example.com"}}, usable: true},
		{name: "expires at the pass time", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now, Names: []string{"a.example.com"}}, usable: true},
		{name: "valid from the pass time", cert: &gatewayCertificate{Valid: true, NotBefore: now, NotAfter: now.Add(time.Hour), Names: []string{"a.example.com"}}, usable: true},
		{name: "no record", usable: true},
		{name: "expired", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(-2 * time.Hour), NotAfter: now.Add(-time.Second), Names: []string{"a.example.com"}}, missing: true,
			line: "certificate cert-a for a.example.com has expired: served with the default certificate"},
		{name: "not yet valid", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(time.Second), NotAfter: now.Add(time.Hour), Names: []string{"a.example.com"}}, missing: true,
			line: "certificate cert-a for a.example.com is not valid: served with the default certificate"},
		{name: "not valid", cert: &gatewayCertificate{}, missing: true,
			line: "certificate cert-a for a.example.com is not valid: served with the default certificate"},
		{name: "expired and not valid", cert: &gatewayCertificate{NotAfter: now.Add(-time.Hour)}, missing: true,
			line: "certificate cert-a for a.example.com is not valid: served with the default certificate"},
		{name: "valid for another hostname", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: []string{"b.example.com"}}},
		{name: "expired for another hostname", cert: &gatewayCertificate{Valid: true, NotBefore: now.Add(-2 * time.Hour), NotAfter: now.Add(-time.Hour), Names: []string{"b.example.com"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			certs := map[string]*gatewayCertificate{"rack-myapp/cert-a": tt.cert}
			env := rgCertificateEnv(now, certs)
			if tt.cert == nil {
				env.Certificate = func(string, string) *gatewayCertificate { return nil }
			}

			plan := translateIngresses(ings, env)
			require.Equal(t, plan, translateIngresses(ings, env))

			https := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
			redirect := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect")
			require.Equal(t, []interface{}{"a.example.com"}, rgAt(t, redirect, "spec.hostnames"))
			require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, redirect, "spec.rules[0].filters[0].requestRedirect"))
			require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

			res := rgResult(t, plan, "rack-myapp", "web")
			require.Equal(t, []string{"web-https"}, res.Routes)
			require.Empty(t, res.Blocked)

			hosts, blocked := gatewayHostnames(ings, env)
			require.Empty(t, blocked)
			host := hosts["router/a.example.com"]

			if tt.usable {
				require.Equal(t, []interface{}{listenerSet}, rgAt(t, https, "spec.parentRefs"))
				ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com"))
				require.Equal(t, "cert-a-envoy-tls", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))
				require.Empty(t, res.Warnings)
				require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "a.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Secret: "cert-a", Copy: "cert-a-envoy-tls"}, host)
				return
			}

			require.Equal(t, []interface{}{gateway("https")}, rgAt(t, https, "spec.parentRefs"))
			require.Nil(t, rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com")))
			require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))

			if tt.missing {
				require.Equal(t, []string{tt.line}, res.Warnings)
				require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "a.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Missing: "cert-a"}, host)
				return
			}

			require.Empty(t, res.Warnings)
			require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "a.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Default: true}, host)
		})
	}
}

func TestTranslateCertificateHostnameCoverage(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	record := func(cn string, names ...string) *gatewayCertificate {
		return &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: names, CommonName: cn}
	}

	for _, tt := range []struct {
		name   string
		host   string
		cert   *gatewayCertificate
		covers bool
	}{
		{"exact name", "a.example.com", record("", "a.example.com"), true},
		{"name in another case", "a.example.com", record("", "A.Example.COM"), true},
		{"one of several names", "a.example.com", record("", "b.example.com", "a.example.com"), true},
		{"wildcard name", "a.example.com", record("", "*.example.com"), true},
		{"wildcard name one label only", "a.b.example.com", record("", "*.example.com"), false},
		{"wildcard name does not cover the apex", "example.com", record("", "*.example.com"), false},
		{"wildcard host against a wildcard name", "*.example.com", record("", "*.example.com"), true},
		{"wildcard host against a single name", "*.example.com", record("", "a.example.com"), false},
		{"other name", "a.example.com", record("", "b.example.com"), false},
		{"common name without names", "a.example.com", record("a.example.com"), true},
		{"wildcard common name without names", "a.example.com", record("*.example.com"), true},
		{"other common name without names", "a.example.com", record("b.example.com"), false},
		{"common name ignored beside names", "a.example.com", record("a.example.com", "b.example.com"), false},
		{"no names", "a.example.com", record(""), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ings := []*networkingv1.Ingress{rgCertificateIngress("web", 1, []networkingv1.IngressTLS{{Hosts: []string{tt.host}, SecretName: "cert-a"}}, tt.host)}
			env := rgCertificateEnv(now, map[string]*gatewayCertificate{"rack-myapp/cert-a": tt.cert})

			plan := translateIngresses(ings, env)
			ls := rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName("router", tt.host))
			require.Equal(t, tt.covers, ls != nil)
			require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Warnings)
			require.Empty(t, rgResult(t, plan, "rack-myapp", "web").Blocked)

			hosts, _ := gatewayHostnames(ings, env)
			require.Equal(t, !tt.covers, hosts["router/"+tt.host].Default)
		})
	}
}

func TestTranslateCertificateCoversOneOfTwoHosts(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gateway := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": "https"}
	listenerSet := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": listenerSetName("router", "a.example.com"), "sectionName": "https"}

	tls := []networkingv1.IngressTLS{{Hosts: []string{"a.example.com", "web.rack.example.org"}, SecretName: "cert-a"}}
	ings := []*networkingv1.Ingress{rgCertificateIngress("web", 1, tls, "a.example.com", "web.rack.example.org")}
	env := rgCertificateEnv(now, map[string]*gatewayCertificate{
		"rack-myapp/cert-a": {Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: []string{"a.example.com"}},
	})

	plan := translateIngresses(ings, env)

	require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
	ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com"))
	require.Equal(t, "cert-a-envoy-tls", rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name"))

	https := rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https")
	require.Equal(t, []interface{}{"a.example.com", "web.rack.example.org"}, rgAt(t, https, "spec.hostnames"))
	require.Equal(t, []interface{}{listenerSet, gateway}, rgAt(t, https, "spec.parentRefs"))
	require.Equal(t, []interface{}{"a.example.com", "web.rack.example.org"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect"), "spec.hostnames"))
	require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))

	res := rgResult(t, plan, "rack-myapp", "web")
	require.Empty(t, res.Warnings)
	require.Empty(t, res.Blocked)

	hosts, _ := gatewayHostnames(ings, env)
	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "a.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/web", Secret: "cert-a", Copy: "cert-a-envoy-tls"}, hosts["router/a.example.com"])
	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "web.rack.example.org", Namespace: "rack-myapp", Owner: "rack-myapp/web", Default: true}, hosts["router/web.rack.example.org"])
}

func TestTranslateCertificatePrecedence(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	usable := &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: []string{"a.example.com"}}
	expired := &gatewayCertificate{Valid: true, NotBefore: now.Add(-2 * time.Hour), NotAfter: now.Add(-time.Hour), Names: []string{"a.example.com"}}
	uncovered := &gatewayCertificate{Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Names: []string{"b.example.com"}}

	pair := func(older, newer *gatewayCertificate) (gatewayPlan, map[string]*gatewayHost) {
		first := rgCertificateIngress("first", 1, []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-first"}}, "a.example.com")
		second := rgCertificateIngress("second", 2, []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-second"}}, "a.example.com")
		second.Spec.Rules[0].HTTP.Paths[0].Path = "/second"

		ings := []*networkingv1.Ingress{second, first}
		env := rgCertificateEnv(now, map[string]*gatewayCertificate{"rack-myapp/cert-first": older, "rack-myapp/cert-second": newer})
		hosts, _ := gatewayHostnames(ings, env)

		return translateIngresses(ings, env), hosts
	}

	certificate := func(t *testing.T, plan gatewayPlan) string {
		t.Helper()
		ls := rgObject(t, plan, "ListenerSet", "rack-myapp", listenerSetName("router", "a.example.com"))
		name, ok := rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name").(string)
		require.True(t, ok)
		return name
	}

	for _, tt := range []struct {
		name         string
		older, newer *gatewayCertificate
		want         string
	}{
		{"expired on the older ingress", expired, usable, "cert-second-envoy-tls"},
		{"uncovering on the older ingress", uncovered, usable, "cert-second-envoy-tls"},
		{"expired on the newer ingress", usable, expired, "cert-first-envoy-tls"},
		{"uncovering on the newer ingress", usable, uncovered, "cert-first-envoy-tls"},
		{"usable on both", usable, usable, "cert-first-envoy-tls"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan, hosts := pair(tt.older, tt.newer)

			require.Equal(t, tt.want, certificate(t, plan))
			require.Equal(t, "rack-myapp/first", hosts["router/a.example.com"].Owner)
			require.Empty(t, hosts["router/a.example.com"].Missing)
			for _, name := range []string{"first", "second"} {
				require.Empty(t, rgResult(t, plan, "rack-myapp", name).Warnings, name)
				require.Empty(t, rgResult(t, plan, "rack-myapp", name).Blocked, name)
			}
		})
	}

	t.Run("expired on both", func(t *testing.T) {
		plan, hosts := pair(expired, expired)
		require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
		require.Equal(t, "cert-first", hosts["router/a.example.com"].Missing)
		require.Equal(t, []string{"certificate cert-first for a.example.com has expired: served with the default certificate"}, rgResult(t, plan, "rack-myapp", "first").Warnings)
		require.Equal(t, []string{"certificate cert-second for a.example.com has expired: served with the default certificate"}, rgResult(t, plan, "rack-myapp", "second").Warnings)
	})
}

func TestTranslateCertificatePassTime(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	certs := map[string]*gatewayCertificate{
		"rack-myapp/cert-a": {Valid: true, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Minute), Names: []string{"a.example.com"}},
	}
	ings := []*networkingv1.Ingress{rgCertificateIngress("web", 1, []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-a"}}, "a.example.com")}

	before := translateIngresses(ings, rgCertificateEnv(now, certs))
	after := translateIngresses(ings, rgCertificateEnv(now.Add(2*time.Minute), certs))

	require.Equal(t, 1, rgKindCount(before, "ListenerSet"))
	require.Empty(t, rgResult(t, before, "rack-myapp", "web").Warnings)
	require.Equal(t, 0, rgKindCount(after, "ListenerSet"))
	require.Equal(t, []string{"certificate cert-a for a.example.com has expired: served with the default certificate"}, rgResult(t, after, "rack-myapp", "web").Warnings)
	require.Equal(t, after, translateIngresses(ings, rgCertificateEnv(now.Add(2*time.Minute), certs)))
}

func TestTranslateCertificateChainWindow(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gateway := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router", "namespace": "rack-system", "sectionName": "https"}
	ings := []*networkingv1.Ingress{rgCertificateIngress("web", 1, []networkingv1.IngressTLS{{Hosts: []string{"a.example.com"}, SecretName: "cert-a"}}, "a.example.com")}

	record := func(leafNotAfter, chainNotBefore, chainNotAfter time.Time, names ...string) *gatewayCertificate {
		return &gatewayCertificate{Valid: true, NotBefore: now.Add(-3 * time.Hour), NotAfter: leafNotAfter, ChainNotBefore: chainNotBefore, ChainNotAfter: chainNotAfter, Names: names}
	}

	for _, tt := range []struct {
		name     string
		cert     *gatewayCertificate
		usable   bool
		blocked  []string
		warnings []string
	}{
		{name: "chain inside its window", cert: record(now.Add(time.Hour), now.Add(-time.Hour), now.Add(time.Hour), "a.example.com"), usable: true},
		{name: "chain expires at the pass time", cert: record(now.Add(time.Hour), now.Add(-time.Hour), now, "a.example.com"), usable: true},
		{name: "chain valid from the pass time", cert: record(now.Add(time.Hour), now, now.Add(time.Hour), "a.example.com"), usable: true},
		{name: "expired certificate in the chain", cert: record(now.Add(time.Hour), now.Add(-2*time.Hour), now.Add(-time.Second), "a.example.com"),
			blocked: []string{"certificate cert-a for a.example.com has an expired certificate in its chain"}},
		{name: "certificate in the chain not yet valid", cert: record(now.Add(time.Hour), now.Add(time.Second), now.Add(time.Hour), "a.example.com"),
			blocked: []string{"certificate cert-a for a.example.com has a certificate in its chain that is not yet valid"}},
		{name: "expired leaf and chain", cert: record(now.Add(-time.Second), now.Add(-2*time.Hour), now.Add(-time.Second), "a.example.com"),
			warnings: []string{"certificate cert-a for a.example.com has expired: served with the default certificate"}},
		{name: "expired chain for another hostname", cert: record(now.Add(time.Hour), now.Add(-2*time.Hour), now.Add(-time.Second), "b.example.com")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := rgCertificateEnv(now, map[string]*gatewayCertificate{"rack-myapp/cert-a": tt.cert})

			plan := translateIngresses(ings, env)
			res := rgResult(t, plan, "rack-myapp", "web")
			hosts, hostBlocked := gatewayHostnames(ings, env)
			require.Empty(t, hostBlocked)

			if tt.usable {
				require.Equal(t, 1, rgKindCount(plan, "ListenerSet"))
				require.Empty(t, res.Blocked)
				require.Empty(t, res.Warnings)
				return
			}

			require.Equal(t, 0, rgKindCount(plan, "ListenerSet"))
			require.Equal(t, []interface{}{gateway}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-https"), "spec.parentRefs"))
			require.Equal(t, []interface{}{"a.example.com"}, rgAt(t, rgObject(t, plan, "HTTPRoute", "rack-myapp", "web-redirect"), "spec.hostnames"))
			require.Nil(t, rgFind(plan, "HTTPRoute", "rack-myapp", "web-http"))
			require.Equal(t, tt.blocked, res.Blocked)
			require.Equal(t, tt.warnings, res.Warnings)

			if tt.blocked == nil && tt.warnings == nil {
				require.True(t, hosts["router/a.example.com"].Default)
				require.Empty(t, hosts["router/a.example.com"].Missing)
				return
			}

			require.Equal(t, "cert-a", hosts["router/a.example.com"].Missing)
		})
	}
}
