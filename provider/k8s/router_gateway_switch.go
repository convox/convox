package k8s

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

var routerServiceGateway = map[string]string{
	"router":          routerGatewayPublic,
	"router-extra":    routerGatewayPublic,
	"router-internal": routerGatewayInternal,
}

func routerSelector(router, gateway string) map[string]string {
	internal := gateway == routerGatewayInternal

	switch router {
	case routerTypeNginx:
		if internal {
			return map[string]string{"system": "convox", "service": "ingress-nginx-internal"}
		}
		return map[string]string{"system": "convox", "service": "ingress-nginx"}
	case routerTypeEnvoy:
		if internal {
			return map[string]string{"system": "convox", "service": "envoy-gateway-internal"}
		}
		return map[string]string{"system": "convox", "service": "envoy-gateway"}
	case routerTypeContour:
		instance := "contour"
		if internal {
			instance = "contour-internal"
		}
		return map[string]string{
			"app.kubernetes.io/component": "envoy",
			"app.kubernetes.io/instance":  instance,
			"app.kubernetes.io/name":      "contour",
		}
	}

	return nil
}

func routerTargetPorts(router string) (httpPort, httpsPort intstr.IntOrString) {
	switch router {
	case routerTypeEnvoy:
		return intstr.FromInt32(10080), intstr.FromInt32(10443)
	case routerTypeContour:
		return intstr.FromInt32(8080), intstr.FromInt32(8443)
	default:
		return intstr.FromInt32(80), intstr.FromInt32(443)
	}
}

func servingRouter(gateway string, selector map[string]string) string {
	if len(selector) == 0 {
		return ""
	}

	for _, router := range []string{routerTypeNginx, routerTypeEnvoy, routerTypeContour} {
		if apiequality.Semantic.DeepEqual(selector, routerSelector(router, gateway)) {
			return router
		}
	}

	return ""
}

func routerServicePatch(svc *corev1.Service, target string, portsOnly bool) ([]byte, error) {
	gateway, ok := routerServiceGateway[svc.Name]
	if !ok {
		return nil, fmt.Errorf("service %s is not a router service", svc.Name)
	}

	selector := routerSelector(target, gateway)
	if selector == nil {
		return nil, fmt.Errorf("unknown router %q", target)
	}

	if len(svc.Spec.Selector) == 0 {
		return nil, fmt.Errorf("service %s has no selector", svc.Name)
	}

	httpIndex, httpsIndex := routerServicePorts(svc)
	if httpIndex < 0 || httpsIndex < 0 {
		return nil, fmt.Errorf("service %s has no port 80 or 443", svc.Name)
	}

	httpPort, httpsPort := routerTargetPorts(target)

	ops := []map[string]interface{}{
		{"op": "test", "path": "/spec/selector", "value": svc.Spec.Selector},
	}

	if !portsOnly {
		ops = append(ops, map[string]interface{}{"op": "replace", "path": "/spec/selector", "value": selector})
	}

	ops = append(ops,
		map[string]interface{}{"op": "replace", "path": fmt.Sprintf("/spec/ports/%d/targetPort", httpIndex), "value": httpPort},
		map[string]interface{}{"op": "replace", "path": fmt.Sprintf("/spec/ports/%d/targetPort", httpsIndex), "value": httpsPort},
	)

	return json.Marshal(ops)
}

func (p *Provider) patchRouterService(ctx context.Context, svc *corev1.Service, target string, portsOnly bool) (bool, error) {
	doc, err := routerServicePatch(svc, target, portsOnly)
	if err != nil {
		fmt.Printf("ns=router_gateway at=patch_skipped service=%s error=%q\n", svc.Name, err)
		return false, nil
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	_, err = p.Cluster.CoreV1().Services(p.Namespace).Patch(ctx, svc.Name, types.JSONPatchType, doc, am.PatchOptions{FieldManager: routerGatewayFieldManager})
	if err != nil && (ae.IsInvalid(err) || strings.Contains(err.Error(), "testing value")) {
		fmt.Printf("ns=router_gateway at=patch_skipped service=%s\n", svc.Name)
		return false, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	fmt.Printf("ns=router_gateway at=patched service=%s router=%s ports_only=%t\n", svc.Name, target, portsOnly)

	return true, nil
}

type gatewayReadiness struct {
	ControllerAvailable                bool
	ProxyReplicas, ProxyReady          int32
	ProxyMin                           int
	Untranslated, NotAccepted, Blocked int
	Force                              bool
	LastRouteChange, Now               time.Time
	Live                               error
}

var errLivePending = errors.New("live request not run")

func gatewayNotReady(r gatewayReadiness) string { //nolint:gocritic // filled per Gateway by the pass and read once
	switch {
	case !r.ControllerAvailable:
		return "envoy-gateway controller not available"
	case r.ProxyReplicas == 0 || r.ProxyReady < r.ProxyReplicas:
		return fmt.Sprintf("proxies %d/%d ready", r.ProxyReady, r.ProxyReplicas)
	case int(r.ProxyReady) < r.ProxyMin:
		return fmt.Sprintf("proxies %d, need %d to match nginx", r.ProxyReady, r.ProxyMin)
	case r.Untranslated > 0:
		return routerCount(r.Untranslated, "ingress", "ingresses") + " not translated"
	case r.NotAccepted > 0 && !r.Force:
		return routerCount(r.NotAccepted, "route", "routes") + " not accepted"
	case r.Blocked > 0 && !r.Force:
		return routerCount(r.Blocked, "blocked item", "blocked items")
	case r.Now.Sub(r.LastRouteChange) < routerGatewaySettle:
		return "settling"
	case errors.Is(r.Live, errLivePending):
		return "live request pending"
	case r.Live != nil:
		return "live request failed: " + routerLiveError(r.Live)
	}

	return ""
}

func routerCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func routerLiveError(err error) string {
	var op *net.OpError
	if errors.As(err, &op) {
		inner := op.Err
		if sys, ok := inner.(*os.SyscallError); ok && sys.Err != nil {
			inner = sys.Err
		}
		return strings.Replace(err.Error(), op.Error(), op.Op+": "+inner.Error(), 1)
	}

	return err.Error()
}

type gatewayProbe struct {
	Address, ServerName     string
	ProxyProtocol, Internal bool
}

type gatewayProber interface {
	Probe(ctx context.Context, probe gatewayProbe) error
}

type tlsGatewayProber struct{}

var routerGatewayDial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext

func (tlsGatewayProber) Probe(ctx context.Context, probe gatewayProbe) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	conn, err := routerGatewayDial(ctx, "tcp", probe.Address)
	if err != nil {
		return err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}

	if probe.ProxyProtocol {
		src, sok := conn.LocalAddr().(*net.TCPAddr)
		dst, dok := conn.RemoteAddr().(*net.TCPAddr)
		if !sok || !dok {
			return errors.New("proxy protocol needs a tcp connection")
		}
		if _, err := conn.Write(proxyV2Header(src, dst)); err != nil {
			return err
		}
	}

	tc := tls.Client(conn, &tls.Config{ServerName: probe.ServerName, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // the router certificate is unknown at probe time
	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+probe.ServerName+"/check", nil)
	if err != nil {
		return err
	}
	req.Close = true

	if err := req.Write(tc); err != nil {
		return err
	}

	res, err := http.ReadResponse(bufio.NewReader(tc), req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if probe.Internal {
		certs := tc.ConnectionState().PeerCertificates
		if len(certs) == 0 || certs[0].Subject.CommonName != routerDefaultCertCN {
			cn := ""
			if len(certs) > 0 {
				cn = certs[0].Subject.CommonName
			}
			return fmt.Errorf("certificate %q is not the default certificate", cn)
		}
		if res.StatusCode != http.StatusNotFound {
			return fmt.Errorf("status %d", res.StatusCode)
		}
		return nil
	}

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}

	return nil
}

func proxyV2Header(src, dst *net.TCPAddr) []byte {
	header := []byte("\r\n\r\n\x00\r\nQUIT\n")

	src4, dst4 := src.IP.To4(), dst.IP.To4()
	if src4 != nil && dst4 != nil {
		header = append(header, 0x21, 0x11, 0x00, 0x0c)
		header = append(header, src4...)
		header = append(header, dst4...)
	} else {
		header = append(header, 0x21, 0x21, 0x00, 0x24)
		header = append(header, src.IP.To16()...)
		header = append(header, dst.IP.To16()...)
	}

	header = binary.BigEndian.AppendUint16(header, uint16(src.Port)) //nolint:gosec // a TCP port fits in 16 bits
	header = binary.BigEndian.AppendUint16(header, uint16(dst.Port)) //nolint:gosec // a TCP port fits in 16 bits

	return header
}

func routerListenerOverlaps(u *unstructured.Unstructured, listener string) bool {
	for _, l := range routerNestedMaps(u.Object, "status", "listeners") {
		if name, _ := l["name"].(string); name != listener {
			continue
		}
		c := routerCondition(l, "OverlappingTLSConfig")
		return c != nil && c["status"] == "True" && c["reason"] == "OverlappingCertificates" && routerConditionGeneration(c) >= u.GetGeneration()
	}

	return false
}

func routerSharedCertificates(listenerSets, gateways, grpcRoutes []*unstructured.Unstructured, hosts map[string]string) (warnings, blocked map[string][]string) {
	warnings = map[string][]string{}
	blocked = map[string][]string{}
	shared := map[string][]string{}
	overlapped := map[string]bool{}

	for _, gw := range gateways {
		if !routerListenerOverlaps(gw, "https") {
			continue
		}

		for key, ingress := range hosts {
			name, host, _ := strings.Cut(key, "/")
			if name != gw.GetName() {
				continue
			}
			overlapped[key] = true
			warnings[ingress] = append(warnings[ingress], fmt.Sprintf("hostname %s is served over HTTP/1.1: its certificate also covers another hostname on this router", host))
		}
	}

	for _, ls := range listenerSets {
		hostnames := map[string]string{}
		for _, l := range routerNestedMaps(ls.Object, "spec", "listeners") {
			name, _ := l["name"].(string)
			hostname, _ := l["hostname"].(string)
			hostnames[name] = hostname
		}

		hosts := []string{}
		for _, l := range routerNestedMaps(ls.Object, "status", "listeners") {
			name, _ := l["name"].(string)
			c := routerCondition(l, "OverlappingTLSConfig")
			if c == nil || c["status"] != "True" || c["reason"] != "OverlappingCertificates" || routerConditionGeneration(c) < ls.GetGeneration() {
				continue
			}
			if hostnames[name] != "" {
				hosts = append(hosts, hostnames[name])
			}
		}

		hosts = sortedUnique(hosts)
		if len(hosts) == 0 {
			continue
		}

		shared[ls.GetNamespace()+"/"+ls.GetName()] = hosts

		if key := ls.GetAnnotations()[routerIngressAnnotation]; key != "" {
			for _, host := range hosts {
				warnings[key] = append(warnings[key], fmt.Sprintf("hostname %s is served over HTTP/1.1: its certificate also covers another hostname on this router", host))
			}
		}
	}

	for _, route := range grpcRoutes {
		key := route.GetAnnotations()[routerIngressAnnotation]
		if key == "" {
			continue
		}

		for _, parent := range routerNestedMaps(route.Object, "spec", "parentRefs") {
			kind, _ := parent["kind"].(string)
			name, _ := parent["name"].(string)

			if section, _ := parent["sectionName"].(string); kind == "Gateway" && section == "https" {
				hostnames, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
				for _, host := range hostnames {
					if overlapped[name+"/"+host] {
						blocked[key] = append(blocked[key], fmt.Sprintf("hostname %s is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2", host))
					}
				}
				continue
			}

			if kind != "ListenerSet" {
				continue
			}

			namespace, _ := parent["namespace"].(string)
			if namespace == "" {
				namespace = route.GetNamespace()
			}

			for _, host := range shared[namespace+"/"+name] {
				blocked[key] = append(blocked[key], fmt.Sprintf("hostname %s is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2", host))
			}
		}
	}

	for key := range warnings {
		warnings[key] = sortedUnique(warnings[key])
	}
	for key := range blocked {
		blocked[key] = sortedUnique(blocked[key])
	}

	return warnings, blocked
}

func routerGatewayListenerRefusals(gateways []*unstructured.Unstructured) map[string][]string {
	out := map[string][]string{}

	for _, gw := range gateways {
		for _, l := range routerNestedMaps(gw.Object, "status", "listeners") {
			if name, _ := l["name"].(string); name != "https" {
				continue
			}

			c := routerCondition(l, "ResolvedRefs")
			if c == nil || c["status"] == "True" || routerConditionGeneration(c) != gw.GetGeneration() {
				continue
			}

			reason, _ := c["reason"].(string)
			message, _ := c["message"].(string)
			out[gw.GetName()] = append(out[gw.GetName()], fmt.Sprintf("Gateway %s was not accepted: %s: %s", gw.GetName(), routerGatewayFirstLine(reason, 64), routerGatewayFirstLine(message, 200)))
		}
	}

	return out
}

func gatewayObjectAccepted(u *unstructured.Unstructured) bool {
	generation := u.GetGeneration()

	current := func(entry map[string]interface{}, kind string) bool {
		c := routerCondition(entry, kind)
		return c != nil && c["status"] == "True" && routerConditionGeneration(c) == generation
	}

	switch u.GetKind() {
	case "HTTPRoute", "GRPCRoute":
		good := 0
		for _, parent := range routerNestedMaps(u.Object, "status", "parents") {
			if parent["controllerName"] != routerGatewayControllerName {
				continue
			}
			if !current(parent, "Accepted") || !current(parent, "ResolvedRefs") {
				return false
			}
			good++
		}
		return good > 0 && good >= len(routerNestedMaps(u.Object, "spec", "parentRefs"))
	case "ListenerSet":
		good := 0
		for _, listener := range routerNestedMaps(u.Object, "status", "listeners") {
			if !current(listener, "Programmed") {
				return false
			}
			if c := routerCondition(listener, "Conflicted"); c != nil && c["status"] == "True" {
				return false
			}
			good++
		}
		return good > 0 && good >= len(routerNestedMaps(u.Object, "spec", "listeners"))
	default:
		good := 0
		for _, ancestor := range routerNestedMaps(u.Object, "status", "ancestors") {
			if ancestor["controllerName"] != routerGatewayControllerName {
				continue
			}
			if !current(ancestor, "Accepted") {
				return false
			}
			good++
		}
		return good > 0
	}
}

func gatewayObjectRefusal(u *unstructured.Unstructured) (reason, message string, ok bool) {
	generation := u.GetGeneration()

	notTrue := func(status interface{}) bool { return status != "True" }
	isTrue := func(status interface{}) bool { return status == "True" }

	failed := func(entry map[string]interface{}, kind string, bad func(interface{}) bool) bool {
		c := routerCondition(entry, kind)
		if c == nil || !bad(c["status"]) || routerConditionGeneration(c) != generation {
			return false
		}
		reason, _ = c["reason"].(string)
		message, _ = c["message"].(string)
		return true
	}

	switch u.GetKind() {
	case "HTTPRoute", "GRPCRoute":
		for _, parent := range routerNestedMaps(u.Object, "status", "parents") {
			if parent["controllerName"] == routerGatewayControllerName && (failed(parent, "Accepted", notTrue) || failed(parent, "ResolvedRefs", notTrue)) {
				return reason, message, true
			}
		}
	case "ListenerSet":
		for _, listener := range routerNestedMaps(u.Object, "status", "listeners") {
			if failed(listener, "ResolvedRefs", notTrue) || failed(listener, "Programmed", notTrue) || failed(listener, "Conflicted", isTrue) {
				return reason, message, true
			}
		}
	default:
		for _, ancestor := range routerNestedMaps(u.Object, "status", "ancestors") {
			if ancestor["controllerName"] == routerGatewayControllerName && failed(ancestor, "Accepted", notTrue) {
				return reason, message, true
			}
		}
	}

	return "", "", false
}

func routerNestedMaps(obj map[string]interface{}, fields ...string) []map[string]interface{} {
	items, _, _ := unstructured.NestedSlice(obj, fields...)

	out := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}

	return out
}

func routerCondition(entry map[string]interface{}, kind string) map[string]interface{} {
	conditions, _ := entry["conditions"].([]interface{})
	for _, c := range conditions {
		if m, ok := c.(map[string]interface{}); ok && m["type"] == kind {
			return m
		}
	}

	return nil
}

func routerConditionGeneration(c map[string]interface{}) int64 {
	switch v := c["observedGeneration"].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}

	return 0
}

type routerSwitchInput struct {
	Params                                        routerParams
	Service                                       *corev1.Service
	Gateway                                       string
	WorkloadExists                                bool
	NginxAvailable, ContourReady, EnvoyProxyReady bool
	GatewayOnEnvoy                                bool
	Readiness                                     gatewayReadiness
}

type routerSwitch struct {
	Target      string
	RepairPorts bool
}

func decideRouterSwitch(in routerSwitchInput) routerSwitch { //nolint:gocritic // one input per Service, built by the pass
	selector := in.Service.Spec.Selector
	serving := servingRouter(in.Gateway, selector)

	if !in.Params.Present {
		if serving == routerTypeEnvoy && in.NginxAvailable {
			return routerSwitch{Target: routerTypeNginx}
		}
		return routerSwitch{}
	}

	target := ""

	switch {
	case !in.WorkloadExists && len(selector) > 0:
		switch {
		case in.NginxAvailable:
			target = routerTypeNginx
		case in.EnvoyProxyReady:
			target = routerTypeEnvoy
		}
	case in.Params.Type == routerTypeNginx:
		if in.NginxAvailable {
			target = routerTypeNginx
		}
	case in.Params.Type == routerTypeContour:
		if in.ContourReady {
			target = routerTypeContour
		}
	case in.Params.Type == routerTypeEnvoy && serving == routerTypeNginx:
		if routerEnvoyReady(&in) {
			target = routerTypeEnvoy
		}
	}

	if target != "" && target != serving {
		return routerSwitch{Target: target}
	}

	return routerSwitch{RepairPorts: routerPortsDrift(in.Service, serving)}
}

func routerEnvoyReady(in *routerSwitchInput) bool {
	if in.GatewayOnEnvoy && in.EnvoyProxyReady {
		return true
	}

	if in.Params.Migration == routerMigrationHold {
		return false
	}

	r := in.Readiness
	r.Force = r.Force || in.Params.Migration == routerMigrationForce

	return gatewayNotReady(r) == ""
}

func routerServicePorts(svc *corev1.Service) (httpIndex, httpsIndex int) {
	httpIndex, httpsIndex = -1, -1

	for i, port := range svc.Spec.Ports {
		switch {
		case port.Port == 80 && httpIndex < 0:
			httpIndex = i
		case port.Port == 443 && httpsIndex < 0:
			httpsIndex = i
		}
	}

	return httpIndex, httpsIndex
}

func routerPortsDrift(svc *corev1.Service, serving string) bool {
	if serving == "" {
		return false
	}

	httpIndex, httpsIndex := routerServicePorts(svc)
	if httpIndex < 0 || httpsIndex < 0 {
		return false
	}

	httpPort, httpsPort := routerTargetPorts(serving)

	return !routerTargetPortEqual(serving, svc.Spec.Ports[httpIndex].TargetPort, httpPort, "http") ||
		!routerTargetPortEqual(serving, svc.Spec.Ports[httpsIndex].TargetPort, httpsPort, "https")
}

func routerTargetPortEqual(router string, got, want intstr.IntOrString, name string) bool {
	if got.Type == intstr.String {
		return router == routerTypeNginx && got.StrVal == name
	}

	return got.IntVal == want.IntVal
}

func routerProxyMin(params routerParams, nginxReplicas map[string]int32) map[string]int { //nolint:gocritic // by-value params matches readRouterParams
	gateways := []string{routerGatewayPublic}
	if params.InternalRouter {
		gateways = append(gateways, routerGatewayInternal)
	}

	out := map[string]int{}

	for _, gw := range gateways {
		n := params.ReplicasMin

		if replicas, ok := nginxReplicas[gw]; ok {
			n = min(max(int(replicas), params.ReplicasMin), params.ReplicasMax)
		}

		out[gw] = n
	}

	return out
}
