package k8s

import (
	"fmt"
	"slices"
	"strings"

	"github.com/convox/convox/pkg/structs"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const routerProxyDuration = "%CEL(double(request.duration.getSeconds()) + double(request.duration.getMilliseconds()) / 1000.0)%"

var routerAccessLogFormat = map[string]string{
	"time":            "%START_TIME(%Y-%m-%dT%H:%M:%S%Ez)%",
	"remote_addr":     "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%",
	"x_forwarded_for": "%CEL('x-original-forwarded-for' in request.headers ? request.headers['x-original-forwarded-for'] : '')%%CEL('x-original-forwarded-for' in request.headers ? ', ' : '')%%REQ(X-FORWARDED-FOR)%",
	"request_id":      "%REQ(X-REQUEST-ID)%",
	"remote_user":     "-",
	"bytes_sent":      "%DOWNSTREAM_WIRE_BYTES_SENT%",
	"request_time":    routerProxyDuration,
	"status":          "%RESPONSE_CODE%",
	"vhost":           "%REQ(:AUTHORITY)%",
	"request_proto":   "%PROTOCOL%",
	"path":            "%PATH(NQ)%",
	"request_query":   "%CEL(request.query)%",
	"request_length":  "%DOWNSTREAM_WIRE_BYTES_RECEIVED%",
	"duration":        routerProxyDuration,
	"method":          "%REQ(:METHOD)%",
	"http_referrer":   "%REQ(REFERER)%",
	"http_user_agent": "%REQ(USER-AGENT)%",
}

func gatewayBaseObjects(params routerParams, rack gatewayRack) (objects []*unstructured.Unstructured, blocked []string, warnings []string) { //nolint:gocritic // by-value params matches readRouterParams and the controller pass
	gateways := []string{routerGatewayPublic}
	if params.InternalRouter {
		gateways = append(gateways, routerGatewayInternal)
	}

	objects = append(objects, gatewayObject(gatewayAPIVersion, "GatewayClass", "", routerGatewayClassName, routerGatewayPublic, "", map[string]interface{}{
		"controllerName": routerGatewayControllerName,
	}))

	for _, gw := range gateways {
		objects = append(objects, envoyProxyObject(&params, rack, gw))
	}

	for _, gw := range gateways {
		objects = append(objects, clientTrafficPolicies(&params, rack, gw)...)
	}

	for _, gw := range gateways {
		objects = append(objects, gatewayResource(rack, gw))
	}

	if params.NginxAdditionalConfig {
		blocked = append(blocked, "nginx_additional_config is not applied by envoy-gateway")
	}

	_, unsupported := structs.EnvoyCiphers(params.SSLCiphers)
	for _, name := range unsupported {
		blocked = append(blocked, fmt.Sprintf("ssl_ciphers %s is not supported by envoy-gateway", name))
	}

	_, _, ignored := envoyTLSVersions(params.SSLProtocols)
	for _, name := range ignored {
		warnings = append(warnings, fmt.Sprintf("ssl_protocols %s is not supported by envoy-gateway and is ignored", name))
	}

	return objects, sortedUnique(blocked), sortedUnique(warnings)
}

var envoyTLSVersionNames = map[string]string{"TLSv1": "1.0", "TLSv1.1": "1.1", "TLSv1.2": "1.2", "TLSv1.3": "1.3"}

func envoyTLSVersions(sslProtocols string) (min, max string, ignored []string) {
	if strings.TrimSpace(sslProtocols) == "null" {
		return "", "", nil
	}

	for _, name := range strings.Fields(sslProtocols) {
		v, ok := envoyTLSVersionNames[name]
		if !ok {
			if !slices.Contains(ignored, name) {
				ignored = append(ignored, name)
			}
			continue
		}
		if min == "" || v < min {
			min = v
		}
		if max == "" || v > max {
			max = v
		}
	}

	return min, max, ignored
}

func clientTrafficPolicies(params *routerParams, rack gatewayRack, gateway string) []*unstructured.Unstructured {
	out := []*unstructured.Unstructured{}

	for _, section := range []string{"", "http"} {
		name := gateway
		target := map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gateway}
		late := map[string]interface{}{"remove": []interface{}{"Server"}}

		if section == "" {
			late["set"] = []interface{}{map[string]interface{}{"name": "Strict-Transport-Security", "value": envoyLiteral("max-age=31536000; includeSubDomains")}}
		} else {
			name += "-" + section
			target["sectionName"] = section
		}

		spec := map[string]interface{}{
			"targetRefs": []interface{}{target},
			"headers": map[string]interface{}{
				"withUnderscoresAction": "DropHeader",
				"requestID":             "PreserveOrGenerate",
				"earlyRequestHeaders": map[string]interface{}{
					"set": []interface{}{
						map[string]interface{}{"name": "X-Original-Forwarded-For", "value": "%REQ(X-FORWARDED-FOR)%"},
						map[string]interface{}{"name": "X-Original-Forwarded-Host", "value": "%REQ(X-FORWARDED-HOST)%"},
						map[string]interface{}{"name": "X-Real-IP", "value": "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"},
						map[string]interface{}{"name": "X-Forwarded-Host", "value": "%REQ(:AUTHORITY)%"},
					},
					"remove": []interface{}{"X-Forwarded-For", "X-Forwarded-Port", "X-Forwarded-Scheme", "X-Scheme", "Proxy"},
				},
				"lateResponseHeaders": late,
				"host":                map[string]interface{}{"stripTrailingHostDot": true},
			},
			"path":    map[string]interface{}{"escapedSlashesAction": "KeepUnchanged", "disableMergeSlashes": true},
			"http1":   map[string]interface{}{"http10": map[string]interface{}{}, "preserveHeaderCase": true},
			"timeout": map[string]interface{}{"http": map[string]interface{}{"idleTimeout": "60s"}},
			"connection": map[string]interface{}{
				"connectionLimit": map[string]interface{}{"maxRequestsPerConnection": int64(1000)},
			},
		}

		if params.ProxyProtocol && gateway == routerGatewayPublic {
			spec["proxyProtocol"] = map[string]interface{}{}
		}

		if tls := clientTLS(params); section == "" && len(tls) > 0 {
			spec["tls"] = tls
		}

		out = append(out, gatewayObject(envoyGatewayAPIVersion, "ClientTrafficPolicy", rack.Namespace, name, gateway, "", spec))
	}

	return out
}

func clientTLS(params *routerParams) map[string]interface{} {
	tls := map[string]interface{}{}

	low, high, _ := envoyTLSVersions(params.SSLProtocols)
	if low != "" {
		tls["minVersion"] = low
		tls["maxVersion"] = high
	}

	if supported, _ := structs.EnvoyCiphers(params.SSLCiphers); len(supported) > 0 && low != "1.3" {
		ciphers := []interface{}{}
		for _, name := range supported {
			ciphers = append(ciphers, name)
		}
		tls["ciphers"] = ciphers
	}

	return tls
}

func envoyProxyObject(params *routerParams, rack gatewayRack, gateway string) *unstructured.Unstructured {
	service := envoyProxyService(gateway)

	podLabels := func() map[string]interface{} {
		return map[string]interface{}{"app": "system", "name": service, "rack": rack.Rack, "system": "convox", "service": service, "type": "service"}
	}

	pod := map[string]interface{}{
		"labels":      podLabels(),
		"annotations": map[string]interface{}{AnnotationPrimaryContainer: "envoy"},
	}

	if params.KarpenterEnabled {
		pod["nodeSelector"] = map[string]interface{}{"convox.io/system-node": "true"}
	}

	if gateway == routerGatewayPublic || params.KarpenterEnabled {
		pod["tolerations"] = []interface{}{map[string]interface{}{"key": "convox.io/system-node", "operator": "Equal", "value": "true", "effect": "NoSchedule"}}
	}

	if slices.Contains([]string{"aws", "azure", "gcp"}, params.CloudProvider) {
		spread := []interface{}{}
		for _, key := range []string{"topology.kubernetes.io/zone", "kubernetes.io/hostname"} {
			spread = append(spread, map[string]interface{}{
				"maxSkew":           int64(1),
				"topologyKey":       key,
				"whenUnsatisfiable": "ScheduleAnyway",
				"matchLabelKeys":    []interface{}{"pod-template-hash"},
				"labelSelector":     map[string]interface{}{"matchLabels": map[string]interface{}{"system": "convox", "service": service}},
			})
		}
		pod["topologySpreadConstraints"] = spread
	}

	if params.SetPriorityClass {
		pod["priorityClassName"] = "system-cluster-critical"
	}

	if rack.PullSecret {
		pod["imagePullSecrets"] = []interface{}{map[string]interface{}{"name": "docker-hub-authentication"}}
	}

	maxReplicas := max(params.ReplicasMax, 1)
	minReplicas := min(max(params.ReplicasMin, rack.ProxyMin[gateway], 1), maxReplicas)

	metadata := map[string]interface{}{"labels": podLabels()}
	if maxReplicas == 1 {
		metadata["annotations"] = map[string]interface{}{AnnotationPdbMinAvailable: "1"}
	}

	format := map[string]interface{}{}
	for k, v := range routerAccessLogFormat {
		format[k] = v
	}

	return gatewayObject(envoyGatewayAPIVersion, "EnvoyProxy", rack.Namespace, gateway, gateway, "", map[string]interface{}{
		"concurrency": int64(2),
		"shutdown":    map[string]interface{}{"drainTimeout": "540s", "minDrainDuration": "10s"},
		"provider": map[string]interface{}{
			"type": "Kubernetes",
			"kubernetes": map[string]interface{}{
				"envoyService": map[string]interface{}{"type": "ClusterIP"},
				"envoyHpa": map[string]interface{}{
					"minReplicas": int64(minReplicas),
					"maxReplicas": int64(maxReplicas),
					"metrics": []interface{}{map[string]interface{}{
						"type": "Resource",
						"resource": map[string]interface{}{
							"name":   "cpu",
							"target": map[string]interface{}{"type": "Utilization", "averageUtilization": int64(90)},
						},
					}},
				},
				"envoyDeployment": map[string]interface{}{
					"container": map[string]interface{}{
						"image":     routerEnvoyImage,
						"resources": map[string]interface{}{"requests": map[string]interface{}{"cpu": "100m", "memory": "128Mi"}},
					},
					"pod":   pod,
					"patch": map[string]interface{}{"type": "StrategicMerge", "value": map[string]interface{}{"metadata": metadata}},
				},
			},
		},
		"telemetry": map[string]interface{}{
			"accessLog": map[string]interface{}{
				"settings": []interface{}{map[string]interface{}{
					"sinks":  []interface{}{map[string]interface{}{"type": "File", "file": map[string]interface{}{"path": "/dev/stdout"}}},
					"format": map[string]interface{}{"type": "JSON", "json": format},
				}},
			},
		},
	})
}

func gatewayResource(rack gatewayRack, gateway string) *unstructured.Unstructured {
	fromAll := func() map[string]interface{} {
		return map[string]interface{}{"namespaces": map[string]interface{}{"from": "All"}}
	}

	refs := []interface{}{map[string]interface{}{"kind": "Secret", "name": routerDefaultCertSecret}}
	for _, ref := range rack.Certificates[gateway] {
		r := map[string]interface{}{"kind": "Secret", "name": ref.Name}
		if ref.Namespace != rack.Namespace {
			r["namespace"] = ref.Namespace
		}
		refs = append(refs, r)
	}

	return gatewayObject(gatewayAPIVersion, "Gateway", rack.Namespace, gateway, gateway, "", map[string]interface{}{
		"gatewayClassName": routerGatewayClassName,
		"infrastructure": map[string]interface{}{
			"parametersRef": map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "EnvoyProxy", "name": gateway},
		},
		"allowedListeners": fromAll(),
		"listeners": []interface{}{
			map[string]interface{}{"name": "http", "port": int64(80), "protocol": "HTTP", "allowedRoutes": fromAll()},
			map[string]interface{}{
				"name":     "https",
				"port":     int64(443),
				"protocol": "HTTPS",
				"tls": map[string]interface{}{
					"mode":            "Terminate",
					"certificateRefs": refs,
				},
				"allowedRoutes": fromAll(),
			},
		},
	})
}
