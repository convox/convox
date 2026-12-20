package k8s

import (
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type rgParity struct {
	HA, Single            gatewayPlan
	HABlocked, HAWarnings []string
	SingleBlocked         []string
	App, API              gatewayPlan
}

func rgParityValues(t *testing.T) *rgParity {
	t.Helper()

	ha, haBlocked, haWarnings := gatewayBaseObjects(rgAWSHA, rgRackHA)
	single, singleBlocked, _ := gatewayBaseObjects(rgDOSingle, rgRackSingle)
	ings, env := rgFixture(t, "api")

	return &rgParity{
		HA:            gatewayPlan{Objects: ha},
		HABlocked:     haBlocked,
		HAWarnings:    haWarnings,
		Single:        gatewayPlan{Objects: single},
		SingleBlocked: singleBlocked,
		App:           translateIngresses(rgRenderApp(t, true), rgSecrets()),
		API:           translateIngresses(ings, env),
	}
}

func rgKind(plans []gatewayPlan, kind string) []*unstructured.Unstructured {
	out := []*unstructured.Unstructured{}
	for _, plan := range plans {
		for _, o := range plan.Objects {
			if o.GetKind() == kind {
				out = append(out, o)
			}
		}
	}
	return out
}

func rgHeaderNames(t *testing.T, v interface{}) []string {
	t.Helper()

	list, ok := v.([]interface{})
	require.True(t, ok, "%T", v)

	names := []string{}
	for _, h := range list {
		m, ok := h.(map[string]interface{})
		require.True(t, ok)
		name, ok := m["name"].(string)
		require.True(t, ok)
		names = append(names, name)
	}
	return names
}

func TestRouterGatewayNginxParity(t *testing.T) {
	ctps := func(t *testing.T, p *rgParity) []*unstructured.Unstructured {
		out := rgKind([]gatewayPlan{p.HA, p.Single}, "ClientTrafficPolicy")
		require.Len(t, out, 6)
		return out
	}
	btps := func(t *testing.T, p *rgParity) []*unstructured.Unstructured {
		out := rgKind([]gatewayPlan{p.App, p.API}, "BackendTrafficPolicy")
		require.NotEmpty(t, out)
		return out
	}
	ha := func(t *testing.T, p *rgParity, kind, name string) *unstructured.Unstructured {
		return rgObject(t, p.HA, kind, "rack-system", name)
	}
	single := func(t *testing.T, p *rgParity, kind, name string) *unstructured.Unstructured {
		return rgObject(t, p.Single, kind, "rack-system", name)
	}
	upgrades := []interface{}{map[string]interface{}{"type": "websocket"}, map[string]interface{}{"type": "spdy/3.1"}}

	rows := []struct {
		name   string
		group  string
		check  func(*testing.T, *rgParity)
		reason string
	}{
		{name: "router_type", group: "parameter", reason: "selects the router; the rack API reads it from router-params and the translator does not use it"},
		{name: "nginx_image", group: "parameter", reason: "no meaning on envoy-gateway; the promote-time snippet checks keep reading the nginx Deployment"},
		{name: "nginx_additional_config", group: "parameter", check: func(t *testing.T, p *rgParity) {
			require.Contains(t, p.HABlocked, "nginx_additional_config is not applied by envoy-gateway")
			require.NotContains(t, p.SingleBlocked, "nginx_additional_config is not applied by envoy-gateway")
		}},
		{name: "ssl_ciphers", group: "parameter", check: func(t *testing.T, p *rgParity) {
			for _, name := range []string{"router", "router-internal"} {
				require.Equal(t, []interface{}{"ECDHE-RSA-AES128-GCM-SHA256"}, rgAt(t, ha(t, p, "ClientTrafficPolicy", name), "spec.tls.ciphers"), name)
			}
			require.Contains(t, p.HABlocked, "ssl_ciphers DHE-RSA-AES128-GCM-SHA256 is not supported by envoy-gateway")
		}},
		{name: "ssl_protocols", group: "parameter", check: func(t *testing.T, p *rgParity) {
			for _, name := range []string{"router", "router-internal"} {
				c := ha(t, p, "ClientTrafficPolicy", name)
				require.Equal(t, "1.2", rgAt(t, c, "spec.tls.minVersion"), name)
				require.Equal(t, "1.3", rgAt(t, c, "spec.tls.maxVersion"), name)
			}
			require.Nil(t, rgAt(t, ha(t, p, "ClientTrafficPolicy", "router-http"), "spec.tls"))
			require.Empty(t, p.HAWarnings)
		}},
		{name: "proxy_protocol", group: "parameter", check: func(t *testing.T, p *rgParity) {
			for _, name := range []string{"router", "router-http"} {
				require.Equal(t, map[string]interface{}{}, rgAt(t, ha(t, p, "ClientTrafficPolicy", name), "spec.proxyProtocol"), name)
				require.Nil(t, rgAt(t, single(t, p, "ClientTrafficPolicy", name), "spec.proxyProtocol"), name)
			}
			for _, name := range []string{"router-internal", "router-internal-http"} {
				require.Nil(t, rgAt(t, ha(t, p, "ClientTrafficPolicy", name), "spec.proxyProtocol"), name)
			}
		}},
		{name: "idle_timeout", group: "parameter", reason: "configures the router Services, which stay as they are"},
		{name: "internal_router", group: "parameter", check: func(t *testing.T, p *rgParity) {
			ha(t, p, "Gateway", "router-internal")
			ha(t, p, "EnvoyProxy", "router-internal")
			require.Nil(t, rgFind(p.Single, "Gateway", "rack-system", "router-internal"))
			require.Nil(t, rgFind(p.Single, "EnvoyProxy", "rack-system", "router-internal"))
			r := rgObject(t, p.App, "HTTPRoute", "rack-myapp", "inner-internal-https")
			require.Equal(t, "router-internal", r.GetLabels()[routerGatewayLabel])
			require.Contains(t, rgAt(t, r, "spec.parentRefs"), map[string]interface{}{
				"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router-internal", "namespace": "rack-system", "sectionName": "https",
			})
		}},
		{name: "whitelist", group: "parameter", reason: "loadBalancerSourceRanges on the router Services, which stay as they are"},
		{name: "nlb_security_group", group: "parameter", reason: "annotation on the router Services, which stay as they are"},
		{name: "tags", group: "parameter", reason: "annotation on the router Services, which stay as they are"},
		{name: "high_availability", group: "parameter", check: func(t *testing.T, p *rgParity) {
			ep := ha(t, p, "EnvoyProxy", "router")
			require.Equal(t, int64(4), rgAt(t, ep, rgKube+"envoyHpa.minReplicas"))
			require.Equal(t, int64(10), rgAt(t, ep, rgKube+"envoyHpa.maxReplicas"))
			require.Nil(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations"))
			require.Equal(t, int64(2), rgAt(t, ha(t, p, "EnvoyProxy", "router-internal"), rgKube+"envoyHpa.minReplicas"))

			one := single(t, p, "EnvoyProxy", "router")
			require.Equal(t, int64(1), rgAt(t, one, rgKube+"envoyHpa.minReplicas"))
			require.Equal(t, int64(1), rgAt(t, one, rgKube+"envoyHpa.maxReplicas"))
			require.Equal(t, map[string]interface{}{AnnotationPdbMinAvailable: "1"}, rgAt(t, one, rgDeployment+"patch.value.metadata.annotations"))
		}},
		{name: "deploy_extra_nlb", group: "parameter", reason: "router-extra selects the same pods as router and follows the public Gateway"},
		{name: "convox_rack_domain", group: "parameter", reason: "sets the rack domain, which reaches the translator only as Ingress hostnames"},
		{name: "convox_domain_tls_cert_disable", group: "parameter", check: func(t *testing.T, p *rgParity) {
			host := listenerSetName("router", "web.myapp.example.org")
			rgObject(t, p.App, "ListenerSet", "rack-myapp", host)

			off := translateIngresses(rgRenderApp(t, false), rgSecrets())
			require.Nil(t, rgFind(off, "ListenerSet", "rack-myapp", host))
			require.Nil(t, rgFind(off, "HTTPRoute", "rack-myapp", "web-redirect"))
			require.Equal(t, []interface{}{"web.myapp.example.org"}, rgAt(t, rgObject(t, off, "HTTPRoute", "rack-myapp", "web-http"), "spec.hostnames"))
			require.Empty(t, rgResult(t, off, "rack-myapp", "web").Warnings)
		}},
		{name: "cert_duration", group: "parameter", reason: "cert-manager annotation on the rack API Ingress, which cert-manager reads as before"},
		{name: "router_user_snippets_disable", group: "parameter", reason: "promote-time check on ingressAnnotations, unchanged"},
		{name: "router_log_redact_params", group: "parameter", reason: "the fluentd redaction filter matches the envoy-gateway tags too"},
		{name: "syslog_access_logs", group: "parameter", reason: "the fluentd access log match takes the envoy-gateway tag"},
		{name: "syslog, syslog_tls_verify", group: "parameter", reason: "fluentd forwards every system pod line, the proxies included"},
		{name: "access_log_retention_in_days", group: "parameter", reason: "the fluentd access log output takes the envoy-gateway tag"},
		{name: "fluentd_disable, cloudwatch_disable, app_cloudwatch_disable, cloudwatch_retention_in_days", group: "parameter",
			reason: "log collection settings; the proxy pods carry the labels fluentd collects by"},
		{name: "disable_convox_resolver", group: "parameter", reason: "the resolver answers with the router Service address, which does not change"},
		{name: "karpenter_enabled", group: "parameter", check: func(t *testing.T, p *rgParity) {
			for _, name := range []string{"router", "router-internal"} {
				ep := ha(t, p, "EnvoyProxy", name)
				require.Equal(t, map[string]interface{}{"convox.io/system-node": "true"}, rgAt(t, ep, rgDeployment+"pod.nodeSelector"), name)
				require.NotNil(t, rgAt(t, ep, rgDeployment+"pod.tolerations"), name)
			}
			require.Nil(t, rgAt(t, single(t, p, "EnvoyProxy", "router"), rgDeployment+"pod.nodeSelector"))
		}},
		{name: "docker_hub_username / docker_hub_password", group: "parameter", check: func(t *testing.T, p *rgParity) {
			require.Equal(t, []interface{}{map[string]interface{}{"name": "docker-hub-authentication"}}, rgAt(t, ha(t, p, "EnvoyProxy", "router"), rgDeployment+"pod.imagePullSecrets"))
			require.Nil(t, rgAt(t, single(t, p, "EnvoyProxy", "router"), rgDeployment+"pod.imagePullSecrets"))
		}},
		{name: "pdb_default_min_available_percentage", group: "parameter", check: func(t *testing.T, p *rgParity) {
			ep := ha(t, p, "EnvoyProxy", "router")
			d := &appsv1.Deployment{ObjectMeta: am.ObjectMeta{
				Labels:      rgStringMap(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.labels")),
				Annotations: rgStringMap(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations")),
			}}
			require.True(t, (&DeployController{}).isConvoxManaged(d))
			require.Equal(t, "rack", d.Labels["rack"])
			require.Empty(t, d.Annotations[AnnotationPdbMinAvailable])
		}},
		{name: "private_eks_host", group: "parameter", check: func(t *testing.T, p *rgParity) {
			r := rgObject(t, p.API, "HTTPRoute", "rack-system", "kubernetes-ing-v1-https")
			require.Equal(t, []interface{}{map[string]interface{}{"name": "api", "port": int64(8001)}}, rgAt(t, r, "spec.rules[0].backendRefs"))
			b := rgObject(t, p.API, "BackendTrafficPolicy", "rack-system", "kubernetes-ing-v1-https")
			require.Equal(t, upgrades, rgAt(t, b, "spec.httpUpgrade"))
			require.Equal(t, "0s", rgAt(t, b, "spec.timeout.http.requestTimeout"))
			require.Equal(t, "60s", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
			require.Equal(t, "5s", rgAt(t, b, "spec.timeout.tcp.connectTimeout"))
		}},
		{name: "contour_*, envoy_*, contour_internal_tls", group: "parameter", reason: "Contour only"},
		{name: "No parameter", group: "parameter", check: func(t *testing.T, p *rgParity) {
			ep := ha(t, p, "EnvoyProxy", "router")
			require.Equal(t, map[string]interface{}{"requests": map[string]interface{}{"cpu": "100m", "memory": "128Mi"}}, rgAt(t, ep, rgDeployment+"container.resources"))
			require.Equal(t, int64(90), rgAt(t, ep, rgKube+"envoyHpa.metrics[0].resource.target.averageUtilization"))
			require.Equal(t, "540s", rgAt(t, ep, "spec.shutdown.drainTimeout"))
			require.Len(t, rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"), 2)
			require.Equal(t, "system-cluster-critical", rgAt(t, ep, rgDeployment+"pod.priorityClassName"))
		}},
		{name: "schedule_rack_scale_down / _up", group: "parameter", reason: "scales the rack's nodes; the proxies follow their autoscaler as nginx does"},

		{name: "Request body size limit", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, b := range btps(t, p) {
				require.Nil(t, rgAt(t, b, "spec.requestBuffer"), b.GetName())
			}
		}},
		{name: "Request body buffering", group: "behavior", reason: "Envoy streams request bodies to the app; with no requestBuffer nothing is spooled first"},
		{name: "Response buffering", group: "behavior", reason: "nginx runs with proxy-buffering off and Envoy streams responses too"},
		{name: "Client header limits", group: "behavior", reason: "Envoy's default request header limit is 60 KiB, above nginx's 32 KB"},
		{name: "Header name rules", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range ctps(t, p) {
				require.Equal(t, "DropHeader", rgAt(t, c, "spec.headers.withUnderscoresAction"), c.GetName())
			}
		}},
		{name: "Client keepalive", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range ctps(t, p) {
				require.Equal(t, "60s", rgAt(t, c, "spec.timeout.http.idleTimeout"), c.GetName())
				require.Equal(t, map[string]interface{}{"maxRequestsPerConnection": int64(1000)}, rgAt(t, c, "spec.connection.connectionLimit"), c.GetName())
			}
		}},
		{name: "Client body read timeout", group: "behavior", reason: "the per-service client_body_timeout is not carried; the 60 s client idle timeout applies on both Gateways"},
		{name: "Upstream timeouts", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for name, want := range map[string]string{"web-https": "60s", "slow-https": "120s"} {
				b := rgObject(t, p.App, "BackendTrafficPolicy", "rack-myapp", name)
				require.Equal(t, want, rgAt(t, b, "spec.timeout.tcp.connectTimeout"), name)
				require.Equal(t, want, rgAt(t, b, "spec.timeout.http.streamIdleTimeout"), name)
				require.Equal(t, "0s", rgAt(t, b, "spec.timeout.http.requestTimeout"), name)
			}
			for _, r := range rgKind([]gatewayPlan{p.App, p.API}, "HTTPRoute") {
				rules, ok := rgAt(t, r, "spec.rules").([]interface{})
				require.True(t, ok)
				for _, rule := range rules {
					m, ok := rule.(map[string]interface{})
					require.True(t, ok)
					require.NotContains(t, m, "timeouts", r.GetName())
				}
			}
		}},
		{name: "Upstream keepalive", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, b := range btps(t, p) {
				require.Equal(t, "1s", rgAt(t, b, "spec.timeout.http.connectionIdleTimeout"), b.GetName())
			}
		}},
		{name: "Retries", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, b := range btps(t, p) {
				require.Equal(t, map[string]interface{}{"numRetries": int64(2), "retryOn": map[string]interface{}{"triggers": []interface{}{"connect-failure", "refused-stream"}}},
					rgAt(t, b, "spec.retry"), b.GetName())
			}
		}},
		{name: "Load balancing", group: "behavior", reason: "Envoy balances across the Service's ready endpoints, as nginx does"},
		{name: "Client IP, proxy_protocol=true", group: "behavior", check: func(t *testing.T, p *rgParity) {
			c := ha(t, p, "ClientTrafficPolicy", "router")
			require.Equal(t, map[string]interface{}{}, rgAt(t, c, "spec.proxyProtocol"))
			require.Nil(t, rgAt(t, c, "spec.clientIPDetection"))
			require.Equal(t, map[string]interface{}{"name": "X-Real-IP", "value": "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"}, rgAt(t, c, "spec.headers.earlyRequestHeaders.set[2]"))
		}},
		{name: "Client IP, proxy_protocol=false", group: "behavior", check: func(t *testing.T, p *rgParity) {
			c := single(t, p, "ClientTrafficPolicy", "router")
			require.Nil(t, rgAt(t, c, "spec.proxyProtocol"))
			require.Nil(t, rgAt(t, c, "spec.clientIPDetection"))
			require.Equal(t, map[string]interface{}{"name": "X-Real-IP", "value": "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"}, rgAt(t, c, "spec.headers.earlyRequestHeaders.set[2]"))
		}},
		{name: "use-forwarded-headers", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range ctps(t, p) {
				require.Nil(t, rgAt(t, c, "spec.clientIPDetection"), c.GetName())
				require.Equal(t, []interface{}{"X-Forwarded-For", "X-Forwarded-Port", "X-Forwarded-Scheme", "X-Scheme", "Proxy"},
					rgAt(t, c, "spec.headers.earlyRequestHeaders.remove"), c.GetName())
			}
		}},
		{name: "compute-full-forwarded-for", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range ctps(t, p) {
				require.Equal(t, map[string]interface{}{"name": "X-Original-Forwarded-For", "value": "%REQ(X-FORWARDED-FOR)%"},
					rgAt(t, c, "spec.headers.earlyRequestHeaders.set[0]"), c.GetName())
				require.Contains(t, rgAt(t, c, "spec.headers.earlyRequestHeaders.remove"), "X-Forwarded-For", c.GetName())
			}
		}},
		{name: "forwarded-for-proxy-protocol-header", group: "behavior", reason: "reaches apps only with use-forwarded-headers set through nginx_additional_config, which is a blocked item"},
		{name: "Request headers added to app requests", group: "behavior", check: func(t *testing.T, p *rgParity) {
			c := ha(t, p, "ClientTrafficPolicy", "router")
			require.Equal(t, []string{"X-Original-Forwarded-For", "X-Original-Forwarded-Host", "X-Real-IP", "X-Forwarded-Host"},
				rgHeaderNames(t, rgAt(t, c, "spec.headers.earlyRequestHeaders.set")))
			require.Equal(t, "PreserveOrGenerate", rgAt(t, c, "spec.headers.requestID"))
			r := rgObject(t, p.App, "HTTPRoute", "rack-myapp", "web-https")
			require.Equal(t, []string{"X-Forwarded-Port", "X-Forwarded-Scheme", "X-Scheme"}, rgHeaderNames(t, rgAt(t, r, "spec.rules[0].filters[0].requestHeaderModifier.set")))
		}},
		{name: "HSTS", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, name := range []string{"router", "router-internal"} {
				require.Equal(t, []interface{}{map[string]interface{}{"name": "Strict-Transport-Security", "value": "max-age=31536000; includeSubDomains"}},
					rgAt(t, ha(t, p, "ClientTrafficPolicy", name), "spec.headers.lateResponseHeaders.set"), name)
				require.Nil(t, rgAt(t, ha(t, p, "ClientTrafficPolicy", name+"-http"), "spec.headers.lateResponseHeaders.set"), name)
			}
		}},
		{name: "HTTP to HTTPS", group: "behavior", check: func(t *testing.T, p *rgParity) {
			rd := rgObject(t, p.App, "HTTPRoute", "rack-myapp", "web-redirect")
			require.Equal(t, map[string]interface{}{"scheme": "https", "statusCode": int64(308)}, rgAt(t, rd, "spec.rules[0].filters[0].requestRedirect"))
			require.Equal(t, "http", rgAt(t, rd, "spec.parentRefs[0].sectionName"))
			require.Nil(t, rgFind(p.App, "HTTPRoute", "rack-myapp", "plain-redirect"))
		}},
		{name: "Compression", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, b := range btps(t, p) {
				require.Nil(t, rgAt(t, b, "spec.compressor"), b.GetName())
				require.Nil(t, rgAt(t, b, "spec.compression"), b.GetName())
			}
		}},
		{name: "Server header", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range ctps(t, p) {
				require.Equal(t, []interface{}{"Server"}, rgAt(t, c, "spec.headers.lateResponseHeaders.remove"), c.GetName())
			}
		}},
		{name: "TLS defaults", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, c := range rgKind([]gatewayPlan{p.Single}, "ClientTrafficPolicy") {
				require.Nil(t, rgAt(t, c, "spec.tls"), c.GetName())
			}
		}},
		{name: "HTTP/2", group: "behavior", reason: "Envoy offers h2 and http/1.1 on TLS listeners; overlapping certificates fall back to http/1.1 and the controller reports them"},
		{name: "WebSocket", group: "behavior", check: func(t *testing.T, p *rgParity) {
			b := rgObject(t, p.App, "BackendTrafficPolicy", "rack-myapp", "web-https")
			require.Equal(t, upgrades, rgAt(t, b, "spec.httpUpgrade"))
			require.Equal(t, "60s", rgAt(t, b, "spec.timeout.http.streamIdleTimeout"))
		}},
		{name: "gRPC", group: "behavior", check: func(t *testing.T, p *rgParity) {
			rgObject(t, p.App, "GRPCRoute", "rack-myapp", "rpc-https")
			rgObject(t, p.App, "GRPCRoute", "rack-myapp", "rpcs-https")
			require.Nil(t, rgFind(p.App, "HTTPRoute", "rack-myapp", "rpc-https"))
			require.Nil(t, rgFind(p.App, "HTTPRoute", "rack-myapp", "rpc-http"))
			require.Equal(t, map[string]interface{}{"insecureSkipVerify": true}, rgAt(t, rgObject(t, p.App, "Backend", "rack-myapp", "rpcs-50051-grpcs"), "spec.tls"))
		}},
		{name: "Unknown host", group: "behavior", check: func(t *testing.T, p *rgParity) {
			g := ha(t, p, "Gateway", "router")
			listeners, ok := rgAt(t, g, "spec.listeners").([]interface{})
			require.True(t, ok)
			require.Len(t, listeners, 2)
			for _, x := range listeners {
				l, ok := x.(map[string]interface{})
				require.True(t, ok)
				require.NotContains(t, l, "hostname")
			}
			require.Equal(t, "router-default-cert", rgAt(t, g, "spec.listeners[1].tls.certificateRefs[0].name"))
		}},
		{name: "Host without a certificate on 443", group: "behavior", check: func(t *testing.T, p *rgParity) {
			require.Equal(t, "router-default-cert", rgAt(t, ha(t, p, "Gateway", "router-internal"), "spec.listeners[1].tls.certificateRefs[0].name"))
			r := rgObject(t, p.App, "HTTPRoute", "rack-myapp", "inner-internal-https")
			require.Contains(t, rgAt(t, r, "spec.hostnames"), "inner.myapp.internal.example.org")
			require.Contains(t, rgAt(t, r, "spec.parentRefs"), map[string]interface{}{
				"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "router-internal", "namespace": "rack-system", "sectionName": "https",
			})
		}},
		{name: "Custom error pages", group: "behavior", reason: "nginx serves none and Envoy returns its own short bodies"},
		{name: "Rate limit status", group: "behavior", reason: "the limit annotations are blocked items"},
		{name: "Snippets allowed", group: "behavior", check: func(t *testing.T, p *rgParity) {
			ing := &networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Annotations: map[string]string{nginxAnnotationPrefix + "configuration-snippet": "more_set_headers \"X: y\";"}}}
			_, blocked := parseIngressSettings(ing)
			require.Equal(t, []string{"annotation nginx.ingress.kubernetes.io/configuration-snippet is not supported"}, blocked)
		}},
		{name: "Shutdown and reload", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, plan := range []gatewayPlan{p.HA, p.Single} {
				for _, ep := range rgKind([]gatewayPlan{plan}, "EnvoyProxy") {
					require.Equal(t, map[string]interface{}{"drainTimeout": "540s", "minDrainDuration": "10s"}, rgAt(t, ep, "spec.shutdown"), ep.GetName())
				}
			}
		}},
		{name: "Convox server snippet", group: "behavior", check: func(t *testing.T, p *rgParity) {
			require.Len(t, p.App.Ingresses, 12)
			for _, res := range p.App.Ingresses {
				require.Empty(t, res.Blocked, res.Name)
			}
			require.Equal(t, "60s", rgAt(t, ha(t, p, "ClientTrafficPolicy", "router"), "spec.timeout.http.idleTimeout"))
		}},
		{name: "Class-less Ingresses", group: "behavior", check: func(t *testing.T, p *rgParity) {
			require.Equal(t, routerGatewayPublic, ingressGateway(&networkingv1.Ingress{}))
		}},
		{name: "PROXY header read timeout", group: "behavior", reason: "Envoy's listener filter timeout applies to the PROXY header"},
		{name: "Workers", group: "behavior", check: func(t *testing.T, p *rgParity) {
			for _, ep := range rgKind([]gatewayPlan{p.HA, p.Single}, "EnvoyProxy") {
				require.Equal(t, int64(2), rgAt(t, ep, "spec.concurrency"), ep.GetName())
			}
		}},
	}

	counts := map[string]int{}
	names := map[string]bool{}

	for _, row := range rows {
		require.False(t, names[row.name], "duplicate row %s", row.name)
		names[row.name] = true
		counts[row.group]++
		require.True(t, row.check != nil || row.reason != "", "row %s has neither a check nor a reason", row.name)
	}

	require.Equal(t, map[string]int{"parameter": 30, "behavior": 35}, counts)

	p := rgParityValues(t)

	for _, row := range rows {
		if row.check == nil {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			row.check(t, p)
		})
	}
}
