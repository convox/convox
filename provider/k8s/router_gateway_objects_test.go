package k8s

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
)

var (
	rgAWSHA = routerParams{Present: true, Type: routerTypeEnvoy, Migration: "auto", InternalRouter: true, ReplicasMin: 2, ReplicasMax: 10, ProxyProtocol: true,
		SSLProtocols: "TLSv1.2 TLSv1.3", SSLCiphers: "ECDHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES128-GCM-SHA256", NginxAdditionalConfig: true,
		KarpenterEnabled: true, SetPriorityClass: true, CloudProvider: "aws"}
	rgRackHA     = gatewayRack{Namespace: "rack-system", Rack: "rack", PullSecret: true, ProxyMin: map[string]int{routerGatewayPublic: 4}}
	rgDOSingle   = routerParams{Present: true, Type: routerTypeEnvoy, ReplicasMin: 1, ReplicasMax: 1, CloudProvider: "do"}
	rgRackSingle = gatewayRack{Namespace: "rack-system", Rack: "rack"}
)

const (
	rgKube       = "spec.provider.kubernetes."
	rgDeployment = rgKube + "envoyDeployment."
)

func rgPodLabels(service string) map[string]interface{} {
	return map[string]interface{}{"app": "system", "name": service, "rack": "rack", "system": "convox", "service": service, "type": "service"}
}

func rgStringMap(t *testing.T, v interface{}) map[string]string {
	t.Helper()

	if v == nil {
		return nil
	}

	m, ok := v.(map[string]interface{})
	require.True(t, ok, "%T is not a map", v)

	out := map[string]string{}
	for k, x := range m {
		s, ok := x.(string)
		require.True(t, ok, "%s is %T", k, x)
		out[k] = s
	}

	return out
}

func rgBasePlan(params *routerParams, rack gatewayRack) gatewayPlan {
	objs, _, _ := gatewayBaseObjects(*params, rack)
	return gatewayPlan{Objects: objs}
}

func TestEnvoyProxyObject(t *testing.T) {
	toleration := []interface{}{map[string]interface{}{"key": "convox.io/system-node", "operator": "Equal", "value": "true", "effect": "NoSchedule"}}
	spread := func(service string) []interface{} {
		out := []interface{}{}
		for _, key := range []string{"topology.kubernetes.io/zone", "kubernetes.io/hostname"} {
			out = append(out, map[string]interface{}{
				"maxSkew": int64(1), "topologyKey": key, "whenUnsatisfiable": "ScheduleAnyway", "matchLabelKeys": []interface{}{"pod-template-hash"},
				"labelSelector": map[string]interface{}{"matchLabels": map[string]interface{}{"system": "convox", "service": service}},
			})
		}
		return out
	}

	t.Run("public", func(t *testing.T) {
		p := rgAWSHA
		ep := envoyProxyObject(&p, rgRackHA, routerGatewayPublic)

		require.Equal(t, envoyGatewayAPIVersion, ep.GetAPIVersion())
		require.Equal(t, "EnvoyProxy", ep.GetKind())
		require.Equal(t, "rack-system", ep.GetNamespace())
		require.Equal(t, "router", ep.GetName())
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, ep.GetLabels())
		require.Empty(t, ep.GetAnnotations())

		require.Equal(t, int64(2), rgAt(t, ep, "spec.concurrency"))
		require.Equal(t, map[string]interface{}{"drainTimeout": "540s", "minDrainDuration": "10s"}, rgAt(t, ep, "spec.shutdown"))
		require.Equal(t, "Kubernetes", rgAt(t, ep, "spec.provider.type"))
		require.Equal(t, map[string]interface{}{"type": "ClusterIP"}, rgAt(t, ep, rgKube+"envoyService"))

		require.Equal(t, int64(4), rgAt(t, ep, rgKube+"envoyHpa.minReplicas"))
		require.Equal(t, int64(10), rgAt(t, ep, rgKube+"envoyHpa.maxReplicas"))
		require.Equal(t, []interface{}{map[string]interface{}{
			"type":     "Resource",
			"resource": map[string]interface{}{"name": "cpu", "target": map[string]interface{}{"type": "Utilization", "averageUtilization": int64(90)}},
		}}, rgAt(t, ep, rgKube+"envoyHpa.metrics"))
		require.Equal(t, int64(90), rgAt(t, ep, rgKube+"envoyHpa.metrics[0].resource.target.averageUtilization"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"replicas"))

		require.Equal(t, rgPodLabels("envoy-gateway"), rgAt(t, ep, rgDeployment+"pod.labels"))
		require.Equal(t, map[string]interface{}{AnnotationPrimaryContainer: "envoy"}, rgAt(t, ep, rgDeployment+"pod.annotations"))
		require.Equal(t, rgPodLabels("envoy-gateway"), rgAt(t, ep, rgDeployment+"patch.value.metadata.labels"))
		require.Equal(t, "StrategicMerge", rgAt(t, ep, rgDeployment+"patch.type"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations"))
		require.Equal(t, map[string]interface{}{"convox.io/system-node": "true"}, rgAt(t, ep, rgDeployment+"pod.nodeSelector"))
		require.Equal(t, toleration, rgAt(t, ep, rgDeployment+"pod.tolerations"))
		require.Equal(t, spread("envoy-gateway"), rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"))
		require.Equal(t, "system-cluster-critical", rgAt(t, ep, rgDeployment+"pod.priorityClassName"))
		require.Equal(t, []interface{}{map[string]interface{}{"name": "docker-hub-authentication"}}, rgAt(t, ep, rgDeployment+"pod.imagePullSecrets"))

		require.Equal(t, routerEnvoyImage, rgAt(t, ep, rgDeployment+"container.image"))
		require.Equal(t, map[string]interface{}{"requests": map[string]interface{}{"cpu": "100m", "memory": "128Mi"}}, rgAt(t, ep, rgDeployment+"container.resources"))

		require.Equal(t, []interface{}{map[string]interface{}{"type": "File", "file": map[string]interface{}{"path": "/dev/stdout"}}},
			rgAt(t, ep, "spec.telemetry.accessLog.settings[0].sinks"))
		require.Equal(t, "JSON", rgAt(t, ep, "spec.telemetry.accessLog.settings[0].format.type"))
		duration := "%CEL(double(request.duration.getSeconds()) + double(request.duration.getMilliseconds()) / 1000.0)%"
		require.Equal(t, map[string]interface{}{
			"time":            "%START_TIME(%Y-%m-%dT%H:%M:%S%Ez)%",
			"remote_addr":     "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%",
			"x_forwarded_for": "%CEL('x-original-forwarded-for' in request.headers ? request.headers['x-original-forwarded-for'] : '')%%CEL('x-original-forwarded-for' in request.headers ? ', ' : '')%%REQ(X-FORWARDED-FOR)%",
			"request_id":      "%REQ(X-REQUEST-ID)%",
			"remote_user":     "-",
			"bytes_sent":      "%DOWNSTREAM_WIRE_BYTES_SENT%",
			"request_time":    duration,
			"status":          "%RESPONSE_CODE%",
			"vhost":           "%REQ(:AUTHORITY)%",
			"request_proto":   "%PROTOCOL%",
			"path":            "%PATH(NQ)%",
			"request_query":   "%CEL(request.query)%",
			"request_length":  "%DOWNSTREAM_WIRE_BYTES_RECEIVED%",
			"duration":        duration,
			"method":          "%REQ(:METHOD)%",
			"http_referrer":   "%REQ(REFERER)%",
			"http_user_agent": "%REQ(USER-AGENT)%",
		}, rgAt(t, ep, "spec.telemetry.accessLog.settings[0].format.json"))
		require.Len(t, rgAt(t, ep, "spec.telemetry.accessLog.settings[0].format.json"), 17)

		require.NotPanics(t, func() { ep.DeepCopy() })
	})

	t.Run("internal", func(t *testing.T) {
		p := rgAWSHA
		ep := envoyProxyObject(&p, rgRackHA, routerGatewayInternal)

		require.Equal(t, "router-internal", ep.GetName())
		require.Equal(t, map[string]string{routerGatewayLabel: "router-internal"}, ep.GetLabels())
		require.Equal(t, int64(2), rgAt(t, ep, rgKube+"envoyHpa.minReplicas"))
		require.Equal(t, int64(10), rgAt(t, ep, rgKube+"envoyHpa.maxReplicas"))
		require.Equal(t, rgPodLabels("envoy-gateway-internal"), rgAt(t, ep, rgDeployment+"pod.labels"))
		require.Equal(t, map[string]interface{}{AnnotationPrimaryContainer: "envoy"}, rgAt(t, ep, rgDeployment+"pod.annotations"))
		require.Equal(t, rgPodLabels("envoy-gateway-internal"), rgAt(t, ep, rgDeployment+"patch.value.metadata.labels"))
		require.Equal(t, toleration, rgAt(t, ep, rgDeployment+"pod.tolerations"))
		require.Equal(t, map[string]interface{}{"convox.io/system-node": "true"}, rgAt(t, ep, rgDeployment+"pod.nodeSelector"))
		require.Equal(t, spread("envoy-gateway-internal"), rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"))
	})

	t.Run("without karpenter", func(t *testing.T) {
		p := rgAWSHA
		p.KarpenterEnabled = false

		internal := envoyProxyObject(&p, rgRackHA, routerGatewayInternal)
		require.Nil(t, rgAt(t, internal, rgDeployment+"pod.tolerations"))
		require.Nil(t, rgAt(t, internal, rgDeployment+"pod.nodeSelector"))

		public := envoyProxyObject(&p, rgRackHA, routerGatewayPublic)
		require.Equal(t, toleration, rgAt(t, public, rgDeployment+"pod.tolerations"))
		require.Nil(t, rgAt(t, public, rgDeployment+"pod.nodeSelector"))
	})

	t.Run("single replica", func(t *testing.T) {
		p := rgDOSingle
		ep := envoyProxyObject(&p, rgRackSingle, routerGatewayPublic)

		require.Equal(t, int64(1), rgAt(t, ep, rgKube+"envoyHpa.minReplicas"))
		require.Equal(t, int64(1), rgAt(t, ep, rgKube+"envoyHpa.maxReplicas"))
		require.Equal(t, map[string]interface{}{AnnotationPdbMinAvailable: "1"}, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations"))
		require.Equal(t, rgPodLabels("envoy-gateway"), rgAt(t, ep, rgDeployment+"patch.value.metadata.labels"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"pod.priorityClassName"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"pod.imagePullSecrets"))
		require.Nil(t, rgAt(t, ep, rgDeployment+"pod.nodeSelector"))
		require.Equal(t, toleration, rgAt(t, ep, rgDeployment+"pod.tolerations"))
	})

	t.Run("spread per cloud", func(t *testing.T) {
		for _, tt := range []struct {
			cloud  string
			spread bool
		}{
			{"aws", true},
			{"azure", true},
			{"gcp", true},
			{"do", false},
			{"metal", false},
		} {
			p := rgAWSHA
			p.CloudProvider = tt.cloud

			for _, gw := range []string{routerGatewayPublic, routerGatewayInternal} {
				ep := envoyProxyObject(&p, rgRackHA, gw)
				if tt.spread {
					require.Equal(t, spread(envoyProxyService(gw)), rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"), "%s %s", tt.cloud, gw)
				} else {
					require.Nil(t, rgAt(t, ep, rgDeployment+"pod.topologySpreadConstraints"), "%s %s", tt.cloud, gw)
				}
			}
		}
	})

	t.Run("rack label from the rack name", func(t *testing.T) {
		p := rgDOSingle
		ep := envoyProxyObject(&p, gatewayRack{Namespace: "rack1-system", Rack: "rack1"}, routerGatewayPublic)
		require.Equal(t, "rack1", rgAt(t, ep, rgDeployment+"pod.labels.rack"))
		require.Equal(t, "rack1", rgAt(t, ep, rgDeployment+"patch.value.metadata.labels.rack"))
		require.Equal(t, "rack1-system", ep.GetNamespace())
	})
}

func TestEnvoyProxyReplicas(t *testing.T) {
	tests := []struct {
		min, max, proxyMin int
		wantMin, wantMax   int64
		pdb                bool
	}{
		{2, 10, 0, 2, 10, false},
		{2, 10, 4, 4, 10, false},
		{2, 10, 12, 10, 10, false},
		{3, 5, 1, 3, 5, false},
		{1, 2, 0, 1, 2, false},
		{1, 10, 0, 1, 10, false},
		{1, 1, 3, 1, 1, true},
		{0, 0, 0, 1, 1, true},
	}

	for _, tt := range tests {
		p := routerParams{ReplicasMin: tt.min, ReplicasMax: tt.max, CloudProvider: "aws"}
		ep := envoyProxyObject(&p, gatewayRack{Namespace: "rack-system", Rack: "rack", ProxyMin: map[string]int{routerGatewayPublic: tt.proxyMin}}, routerGatewayPublic)

		require.Equal(t, tt.wantMin, rgAt(t, ep, rgKube+"envoyHpa.minReplicas"), "%+v", tt)
		require.Equal(t, tt.wantMax, rgAt(t, ep, rgKube+"envoyHpa.maxReplicas"), "%+v", tt)
		if tt.pdb {
			require.Equal(t, map[string]interface{}{AnnotationPdbMinAvailable: "1"}, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations"), "%+v", tt)
		} else {
			require.Nil(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations"), "%+v", tt)
		}
	}
}

func TestEnvoyProxyPatchConvoxManaged(t *testing.T) {
	p := rgDOSingle
	ep := envoyProxyObject(&p, rgRackSingle, routerGatewayPublic)

	d := &appsv1.Deployment{ObjectMeta: am.ObjectMeta{
		Labels:      rgStringMap(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.labels")),
		Annotations: rgStringMap(t, rgAt(t, ep, rgDeployment+"patch.value.metadata.annotations")),
	}}
	podLabels := rgStringMap(t, rgAt(t, ep, rgDeployment+"pod.labels"))

	require.True(t, (&DeployController{}).isConvoxManaged(d))
	require.True(t, labels.SelectorFromSet(labels.Set{"system": "convox", "rack": "rack"}).Matches(labels.Set(d.Labels)))
	require.Equal(t, "1", d.Annotations[AnnotationPdbMinAvailable])
	for _, k := range []string{"app", "service", "system"} {
		require.NotEmpty(t, podLabels[k], k)
	}
	require.Equal(t, "service", podLabels["type"])
}

func TestGatewayObjects(t *testing.T) {
	rank := map[string]int{"GatewayClass": 0, "EnvoyProxy": 1, "ClientTrafficPolicy": 2, "Gateway": 3}

	gatewaySpec := func(gw string) map[string]interface{} {
		routes := func() map[string]interface{} {
			return map[string]interface{}{"namespaces": map[string]interface{}{"from": "All"}}
		}
		return map[string]interface{}{
			"gatewayClassName": "convox",
			"infrastructure":   map[string]interface{}{"parametersRef": map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "EnvoyProxy", "name": gw}},
			"allowedListeners": map[string]interface{}{"namespaces": map[string]interface{}{"from": "All"}},
			"listeners": []interface{}{
				map[string]interface{}{"name": "http", "port": int64(80), "protocol": "HTTP", "allowedRoutes": routes()},
				map[string]interface{}{"name": "https", "port": int64(443), "protocol": "HTTPS", "allowedRoutes": routes(), "tls": map[string]interface{}{
					"mode": "Terminate", "certificateRefs": []interface{}{map[string]interface{}{"kind": "Secret", "name": "router-default-cert"}},
				}},
			},
		}
	}

	t.Run("aws ha", func(t *testing.T) {
		plan := rgBasePlan(&rgAWSHA, rgRackHA)

		gc := rgObject(t, plan, "GatewayClass", "", "convox")
		require.Equal(t, gatewayAPIVersion, gc.GetAPIVersion())
		require.Equal(t, map[string]interface{}{"controllerName": "convox.com/gateway-controller"}, gc.Object["spec"])
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, gc.GetLabels())

		for _, gw := range []string{"router", "router-internal"} {
			g := rgObject(t, plan, "Gateway", "rack-system", gw)
			require.Equal(t, gatewayAPIVersion, g.GetAPIVersion())
			require.Equal(t, gatewaySpec(gw), g.Object["spec"])
			require.Equal(t, map[string]string{routerGatewayLabel: gw}, g.GetLabels())
			rgObject(t, plan, "EnvoyProxy", "rack-system", gw)
		}

		last := -1
		for _, o := range plan.Objects {
			r, ok := rank[o.GetKind()]
			require.True(t, ok, o.GetKind())
			require.GreaterOrEqual(t, r, last, "%s %s", o.GetKind(), o.GetName())
			last = r

			gw := o.GetLabels()[routerGatewayLabel]
			require.Contains(t, []string{"router", "router-internal"}, gw)
			if o.GetKind() != "GatewayClass" {
				require.Equal(t, "rack-system", o.GetNamespace())
				require.Contains(t, []string{gw, gw + "-http"}, o.GetName())
			}
			require.Empty(t, o.GetAnnotations())
			require.NotPanics(t, func() { o.DeepCopy() })
		}
	})

	t.Run("do single", func(t *testing.T) {
		plan := rgBasePlan(&rgDOSingle, rgRackSingle)

		rgObject(t, plan, "GatewayClass", "", "convox")
		rgObject(t, plan, "EnvoyProxy", "rack-system", "router")
		require.Equal(t, gatewaySpec("router"), rgObject(t, plan, "Gateway", "rack-system", "router").Object["spec"])

		for _, o := range plan.Objects {
			require.Equal(t, "router", o.GetLabels()[routerGatewayLabel], "%s %s", o.GetKind(), o.GetName())
		}
		require.Nil(t, rgFind(plan, "Gateway", "rack-system", "router-internal"))
		require.Nil(t, rgFind(plan, "EnvoyProxy", "rack-system", "router-internal"))
	})

	t.Run("same input same objects", func(t *testing.T) {
		a, _, _ := gatewayBaseObjects(rgAWSHA, rgRackHA)
		b, _, _ := gatewayBaseObjects(rgAWSHA, rgRackHA)
		require.Equal(t, rgObjectsDump(a), rgObjectsDump(b))
	})
}

func rgObjectsDump(objs []*unstructured.Unstructured) []map[string]interface{} {
	out := []map[string]interface{}{}
	for _, o := range objs {
		out = append(out, o.Object)
	}
	return out
}

func TestEnvoyTLSVersions(t *testing.T) {
	tests := []struct {
		protocols, min, max string
		ignored             []string
	}{
		{"", "", "", nil},
		{"TLSv1.2 TLSv1.3", "1.2", "1.3", nil},
		{"TLSv1 TLSv1.1 TLSv1.2", "1.0", "1.2", nil},
		{"TLSv1.3", "1.3", "1.3", nil},
		{"SSLv3 TLSv1.2", "1.2", "1.2", []string{"SSLv3"}},
		{" TLSv1.3  TLSv1.2 ", "1.2", "1.3", nil},
		{"SSLv2 SSLv3 SSLv2", "", "", []string{"SSLv2", "SSLv3"}},
		{"null", "", "", nil},
	}

	for _, tt := range tests {
		lo, hi, ignored := envoyTLSVersions(tt.protocols)
		require.Equal(t, tt.min, lo, tt.protocols)
		require.Equal(t, tt.max, hi, tt.protocols)
		require.Equal(t, tt.ignored, ignored, tt.protocols)
	}
}

func TestGatewayObjectsRackItems(t *testing.T) {
	objs, blocked, warnings := gatewayBaseObjects(rgAWSHA, rgRackHA)
	require.NotEmpty(t, objs)
	require.Equal(t, []string{"nginx_additional_config is not applied by envoy-gateway", "ssl_ciphers DHE-RSA-AES128-GCM-SHA256 is not supported by envoy-gateway"}, blocked)
	require.Empty(t, warnings)

	_, blocked, warnings = gatewayBaseObjects(rgDOSingle, rgRackSingle)
	require.Empty(t, blocked)
	require.Empty(t, warnings)

	p := rgAWSHA
	p.NginxAdditionalConfig = false
	p.SSLCiphers = "DHE-RSA-AES256-GCM-SHA384:ECDHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES256-GCM-SHA384:AES128-SHA"
	p.SSLProtocols = "SSLv3 SSLv2 TLSv1.2"
	_, blocked, warnings = gatewayBaseObjects(p, rgRackHA)
	require.Equal(t, []string{"ssl_ciphers DHE-RSA-AES256-GCM-SHA384 is not supported by envoy-gateway"}, blocked)
	require.Equal(t, []string{
		"ssl_protocols SSLv2 is not supported by envoy-gateway and is ignored",
		"ssl_protocols SSLv3 is not supported by envoy-gateway and is ignored",
	}, warnings)
}

func TestClientTrafficPolicies(t *testing.T) {
	early := map[string]interface{}{
		"set": []interface{}{
			map[string]interface{}{"name": "X-Original-Forwarded-For", "value": "%REQ(X-FORWARDED-FOR)%"},
			map[string]interface{}{"name": "X-Original-Forwarded-Host", "value": "%REQ(X-FORWARDED-HOST)%"},
			map[string]interface{}{"name": "X-Real-IP", "value": "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"},
			map[string]interface{}{"name": "X-Forwarded-Host", "value": "%REQ(:AUTHORITY)%"},
		},
		"remove": []interface{}{"X-Forwarded-For", "X-Forwarded-Port", "X-Forwarded-Scheme", "X-Scheme", "Proxy"},
	}
	headers := func(late map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{
			"withUnderscoresAction": "DropHeader", "requestID": "PreserveOrGenerate", "earlyRequestHeaders": early, "lateResponseHeaders": late,
			"host": map[string]interface{}{"stripTrailingHostDot": true},
		}
	}
	hsts := map[string]interface{}{
		"set":    []interface{}{map[string]interface{}{"name": "Strict-Transport-Security", "value": "max-age=31536000; includeSubDomains"}},
		"remove": []interface{}{"Server"},
	}
	noServer := map[string]interface{}{"remove": []interface{}{"Server"}}
	target := func(gw, section string) []interface{} {
		ref := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gw}
		if section != "" {
			ref["sectionName"] = section
		}
		return []interface{}{ref}
	}
	spec := func(gw, section string, late map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{
			"targetRefs": target(gw, section),
			"headers":    headers(late),
			"path":       map[string]interface{}{"escapedSlashesAction": "KeepUnchanged", "disableMergeSlashes": true},
			"http1":      map[string]interface{}{"http10": map[string]interface{}{}, "preserveHeaderCase": true},
			"timeout":    map[string]interface{}{"http": map[string]interface{}{"idleTimeout": "60s"}},
			"connection": map[string]interface{}{"connectionLimit": map[string]interface{}{"maxRequestsPerConnection": int64(1000)}},
		}
	}
	tlsHA := map[string]interface{}{"minVersion": "1.2", "maxVersion": "1.3", "ciphers": []interface{}{"ECDHE-RSA-AES128-GCM-SHA256"}}

	plan := rgBasePlan(&rgAWSHA, rgRackHA)

	t.Run("public", func(t *testing.T) {
		c := rgObject(t, plan, "ClientTrafficPolicy", "rack-system", "router")
		want := spec("router", "", hsts)
		want["proxyProtocol"] = map[string]interface{}{}
		want["tls"] = tlsHA
		require.Equal(t, want, c.Object["spec"])
		require.Equal(t, envoyGatewayAPIVersion, c.GetAPIVersion())
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, c.GetLabels())
		require.Equal(t, map[string]interface{}{}, rgAt(t, c, "spec.proxyProtocol"))
	})

	t.Run("public http", func(t *testing.T) {
		c := rgObject(t, plan, "ClientTrafficPolicy", "rack-system", "router-http")
		want := spec("router", "http", noServer)
		want["proxyProtocol"] = map[string]interface{}{}
		require.Equal(t, want, c.Object["spec"])
		require.Nil(t, rgAt(t, c, "spec.tls"))
		require.Equal(t, map[string]string{routerGatewayLabel: "router"}, c.GetLabels())
	})

	t.Run("internal", func(t *testing.T) {
		c := rgObject(t, plan, "ClientTrafficPolicy", "rack-system", "router-internal")
		want := spec("router-internal", "", hsts)
		want["tls"] = tlsHA
		require.Equal(t, want, c.Object["spec"])
		require.Equal(t, map[string]string{routerGatewayLabel: "router-internal"}, c.GetLabels())
	})

	t.Run("internal http", func(t *testing.T) {
		c := rgObject(t, plan, "ClientTrafficPolicy", "rack-system", "router-internal-http")
		require.Equal(t, spec("router-internal", "http", noServer), c.Object["spec"])
		require.Nil(t, rgAt(t, c, "spec.proxyProtocol"))
	})

	t.Run("tls 1.3 only", func(t *testing.T) {
		p := rgAWSHA
		p.SSLProtocols = "TLSv1.3"
		c := rgObject(t, rgBasePlan(&p, rgRackHA), "ClientTrafficPolicy", "rack-system", "router")
		require.Equal(t, map[string]interface{}{"minVersion": "1.3", "maxVersion": "1.3"}, rgAt(t, c, "spec.tls"))
	})

	t.Run("ignored ssl protocol", func(t *testing.T) {
		p := rgAWSHA
		p.SSLProtocols = "SSLv3 TLSv1.2"
		objs, _, warnings := gatewayBaseObjects(p, rgRackHA)
		require.Equal(t, []string{"ssl_protocols SSLv3 is not supported by envoy-gateway and is ignored"}, warnings)
		c := rgObject(t, gatewayPlan{Objects: objs}, "ClientTrafficPolicy", "rack-system", "router")
		require.Equal(t, "1.2", rgAt(t, c, "spec.tls.minVersion"))
		require.Equal(t, "1.2", rgAt(t, c, "spec.tls.maxVersion"))
	})

	t.Run("no tls settings", func(t *testing.T) {
		single := rgBasePlan(&rgDOSingle, rgRackSingle)
		for _, name := range []string{"router", "router-http"} {
			c := rgObject(t, single, "ClientTrafficPolicy", "rack-system", name)
			require.Nil(t, rgAt(t, c, "spec.tls"), name)
			require.Nil(t, rgAt(t, c, "spec.proxyProtocol"), name)
		}
		require.Nil(t, rgFind(single, "ClientTrafficPolicy", "rack-system", "router-internal"))
		require.Nil(t, rgFind(single, "ClientTrafficPolicy", "rack-system", "router-internal-http"))
	})

	t.Run("ciphers only", func(t *testing.T) {
		p := rgDOSingle
		p.SSLCiphers = "ECDHE-ECDSA-AES128-GCM-SHA256:AES128-SHA"
		c := rgObject(t, rgBasePlan(&p, rgRackSingle), "ClientTrafficPolicy", "rack-system", "router")
		require.Equal(t, map[string]interface{}{"ciphers": []interface{}{"ECDHE-ECDSA-AES128-GCM-SHA256", "AES128-SHA"}}, rgAt(t, c, "spec.tls"))
	})

	t.Run("only unsupported ciphers", func(t *testing.T) {
		p := rgDOSingle
		p.SSLCiphers = "DHE-RSA-AES128-GCM-SHA256"
		objs, blocked, _ := gatewayBaseObjects(p, rgRackSingle)
		require.Equal(t, []string{"ssl_ciphers DHE-RSA-AES128-GCM-SHA256 is not supported by envoy-gateway"}, blocked)
		require.Nil(t, rgAt(t, rgObject(t, gatewayPlan{Objects: objs}, "ClientTrafficPolicy", "rack-system", "router"), "spec.tls"))
	})

	t.Run("order", func(t *testing.T) {
		got := []string{}
		for _, o := range plan.Objects {
			got = append(got, o.GetKind()+"/"+o.GetName())
		}
		require.Equal(t, []string{
			"GatewayClass/convox",
			"EnvoyProxy/router", "EnvoyProxy/router-internal",
			"ClientTrafficPolicy/router", "ClientTrafficPolicy/router-http", "ClientTrafficPolicy/router-internal", "ClientTrafficPolicy/router-internal-http",
			"Gateway/router", "Gateway/router-internal",
		}, got)
	})

	t.Run("policies do not share values", func(t *testing.T) {
		objs, _, _ := gatewayBaseObjects(rgAWSHA, rgRackHA)
		c := rgObject(t, gatewayPlan{Objects: objs}, "ClientTrafficPolicy", "rack-system", "router")
		set, ok := rgAt(t, c, "spec.headers.earlyRequestHeaders.set").([]interface{})
		require.True(t, ok)
		first, ok := set[0].(map[string]interface{})
		require.True(t, ok)
		first["value"] = "changed"
		require.Equal(t, "%REQ(X-FORWARDED-FOR)%", rgAt(t, rgObject(t, gatewayPlan{Objects: objs}, "ClientTrafficPolicy", "rack-system", "router-http"),
			"spec.headers.earlyRequestHeaders.set[0].value"))
	})
}

func rgUnescapedHeaderValues(objs []*unstructured.Unstructured) (checked int, bad []string) {
	known := []string{"%%", "%REQ(X-FORWARDED-FOR)%", "%REQ(X-FORWARDED-HOST)%", "%REQ(:AUTHORITY)%", "%REQ(X-FORWARDED-PROTO)%", "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"}
	blocks := []string{"earlyRequestHeaders", "lateResponseHeaders", "requestHeaderModifier", "responseHeaderModifier"}

	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			for k, child := range x {
				if m, ok := child.(map[string]interface{}); ok && slices.Contains(blocks, k) {
					for _, op := range []string{"set", "add"} {
						list, _ := m[op].([]interface{})
						for _, h := range list {
							hm, _ := h.(map[string]interface{})
							value, _ := hm["value"].(string)
							rest := value
							for _, s := range known {
								rest = strings.ReplaceAll(rest, s, "")
							}
							if strings.Contains(rest, "%") {
								bad = append(bad, value)
							}
							checked++
						}
					}
				}
				walk(child)
			}
		case []interface{}:
			for _, c := range x {
				walk(c)
			}
		}
	}

	for _, o := range objs {
		walk(o.Object)
	}

	return checked, bad
}

func TestRouterGatewayHeaderValuesEscaped(t *testing.T) {
	objs := []*unstructured.Unstructured{}

	for _, base := range [][]*unstructured.Unstructured{rgBasePlan(&rgAWSHA, rgRackHA).Objects, rgBasePlan(&rgDOSingle, rgRackSingle).Objects} {
		for _, o := range base {
			if o.GetKind() == "ClientTrafficPolicy" {
				objs = append(objs, o)
			}
		}
	}
	require.Len(t, objs, 6)

	plans := []gatewayPlan{translateIngresses(rgRenderApp(t, true), rgSecrets()), translateIngresses(rgRenderApp(t, false), rgSecrets("rack-myapp/cert-web"))}
	for _, fixture := range []string{"api", "registry", "acme", "externalname", "contested", "unsupported", "tls"} {
		ings, env := rgFixture(t, fixture)
		plans = append(plans, translateIngresses(ings, env))
	}

	routes := 0
	for _, plan := range plans {
		for _, o := range plan.Objects {
			if o.GetKind() == "HTTPRoute" || o.GetKind() == "GRPCRoute" {
				objs = append(objs, o)
				routes++
			}
		}
	}
	require.NotZero(t, routes)

	checked, bad := rgUnescapedHeaderValues(objs)
	require.Empty(t, bad)
	require.Greater(t, checked, 6*5)

	probe := gatewayObject(envoyGatewayAPIVersion, "ClientTrafficPolicy", "rack-system", "probe", routerGatewayPublic, "", map[string]interface{}{
		"headers": map[string]interface{}{"lateResponseHeaders": map[string]interface{}{"add": []interface{}{
			map[string]interface{}{"name": "X-Load", "value": "100%"},
			map[string]interface{}{"name": "X-Ok", "value": envoyLiteral("100%")},
		}}},
	})
	checked, bad = rgUnescapedHeaderValues([]*unstructured.Unstructured{probe})
	require.Equal(t, 2, checked)
	require.Equal(t, []string{"100%"}, bad)
}
