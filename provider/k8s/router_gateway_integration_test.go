package k8s

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/logger"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
)

func TestRouterGatewayLab(t *testing.T) {
	kubeconfig := os.Getenv("ROUTER_GATEWAY_KUBECONFIG")
	inCluster := os.Getenv("ROUTER_GATEWAY_IN_CLUSTER") != ""

	switch {
	case inCluster && kubeconfig != "":
		t.Fatal("set ROUTER_GATEWAY_KUBECONFIG or ROUTER_GATEWAY_IN_CLUSTER, not both")
	case !inCluster && kubeconfig == "":
		t.Skip("ROUTER_GATEWAY_KUBECONFIG and ROUTER_GATEWAY_IN_CLUSTER are not set")
	case !inCluster:
		t.Setenv("KUBECONFIG", kubeconfig)
	}

	r := newLabRack(t, kubeconfig)
	r.preflight(t)
	r.registerCleanup(t)
	r.recordOutput(t)
	r.watchStatus(t)
	r.watchBudgets(t)

	labStepLog(t, "rack %s namespace %s domain %s nodes %v", r.rack, r.p.Namespace, r.p.Domain, r.nodes)

	s := &labSteps{t: t}

	var observed time.Time

	s.run("setup", true, r.stepSetup)
	s.run("install", true, r.stepInstall)
	s.run("translate", true, r.stepTranslate)
	s.run("hold", false, r.stepHold)
	s.run("overrides", false, r.stepOverrides)
	s.run("spdy", false, r.stepSPDY)
	s.run("reschedule", false, r.stepReschedule)
	s.run("switch_under_load", true, r.stepSwitchUnderLoad)
	s.run("timeout_change_under_load", false, r.stepTimeoutChange)
	s.run("certificates_after_contour", true, r.stepCertificatesAfterContour)
	s.run("go_back_held_connections", true, func(t *testing.T) { observed = r.stepGoBack(t) })
	s.run("blocked_force_proxy_protocol", false, func(t *testing.T) { observed = r.stepBlockedForce(t) })
	s.run("uninstall", true, func(t *testing.T) { r.stepUninstall(t, observed) })
}

func (r *labRack) stepSetup(t *testing.T) {
	if r.inCluster {
		r.namespaces = append(r.namespaces, r.p.Namespace)
	} else {
		r.createNamespace(t, r.p.Namespace, map[string]string{"rack": r.rack, "system": "convox", "type": "rack"})
	}

	r.createRackObjects(t)
	r.importWildcard(t)

	apps := labApps(r.p.Domain)
	for i := range apps {
		r.createApp(t, &apps[i])
	}

	r.createFixtures(t)

	r.waitAvailable(t, 5*time.Minute)
	r.recordServices(t)
	r.waitNginxEndpoints(t)

	expect := map[string]int{}
	targets := r.routerTargets()

	for i := range targets {
		tg := &targets[i]

		labEventually(t, 2*time.Minute, time.Second, "nginx serves "+labTargetKey(tg)+" on "+tg.Addr, func() (bool, string) {
			q := labOnce(tg)
			return q.Err == "" && (q.Status == 200 || q.Status == 308), fmt.Sprintf("class=%s status=%d err=%s", q.Class, q.Status, q.Err)
		})

		seen := map[int]int{}
		for range 3 {
			q := labOnce(tg)
			require.Empty(t, q.Err, "%s on %s", labTargetKey(tg), tg.Addr)
			seen[q.Status]++
		}

		require.Len(t, seen, 1, "%s on %s answered %v", labTargetKey(tg), tg.Addr, seen)

		for status := range seen {
			require.Contains(t, []int{200, 308}, status, labTargetKey(tg))

			if prev, ok := expect[labTargetKey(tg)]; ok {
				require.Equal(t, prev, status, "%s answers differently per node", labTargetKey(tg))
			}
			expect[labTargetKey(tg)] = status
		}
	}

	r.targets = r.withExpect(targets, expect)
	r.envoy = r.withExpect(r.mirrorTargets(), expect)

	keys := make([]string, 0, len(expect))
	for k := range expect {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		labStepLog(t, "warm-up %s %d", k, expect[k])
	}

	labStepLog(t, "load targets %d, node ports %v, mirrors %v", len(r.targets), r.nodePorts, r.mirrors)

	require.Nil(t, r.status(t))

	r.checkCertificateList(t, "before the install", false)
}

func (r *labRack) stepInstall(t *testing.T) {
	r.startController(t)

	time.Sleep(20 * time.Second)

	_, err := r.p.Cluster.CoreV1().ConfigMaps(r.p.Namespace).Get(r.ctx(), routerStatusConfigMap, am.GetOptions{})
	require.True(t, ae.IsNotFound(err), "router-status on a rack that wants nginx: %v", err)

	_, err = r.dyn.Resource(routerGatewayGVRs["GatewayClass"]).Get(r.ctx(), routerGatewayClassName, am.GetOptions{})
	require.True(t, ae.IsNotFound(err), "GatewayClass on a rack that wants nginx: %v", err)

	require.Nil(t, r.status(t))

	start := time.Now()
	r.setParams(t, "type", routerTypeEnvoy, "migration", routerMigrationHold)

	labEventually(t, 5*time.Minute, 3*time.Second, "envoy-gateway installed", func() (bool, string) {
		return r.installed(t)
	})

	labStepLog(t, "installed in %s", time.Since(start).Round(time.Second))

	crds, err := r.dyn.Resource(labCRDGVR).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel + "=" + routerGatewayCRDLabelValue})
	require.NoError(t, err)
	require.Len(t, crds.Items, 18)

	created := []time.Time{}
	for i := range crds.Items {
		conditions, _, _ := unstructured.NestedSlice(crds.Items[i].Object, "status", "conditions")
		require.True(t, labConditionTrue(conditions, "Established"), crds.Items[i].GetName())
		created = append(created, crds.Items[i].GetCreationTimestamp().Time)
	}
	slices.SortFunc(created, time.Time.Compare)

	gc, err := r.dyn.Resource(routerGatewayGVRs["GatewayClass"]).Get(r.ctx(), routerGatewayClassName, am.GetOptions{})
	require.NoError(t, err)
	controller, _, _ := unstructured.NestedString(gc.Object, "spec", "controllerName")
	require.Equal(t, "convox.com/gateway-controller", controller)

	d, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).Get(r.ctx(), routerGatewayDeployment, am.GetOptions{})
	require.NoError(t, err)
	require.Subset(t, d.Spec.Template.Labels, map[string]string{"system": "convox", "service": "envoy-gateway-controller"})
	require.Equal(t, int32(1), *d.Spec.Replicas)
	require.True(t, labDeploymentAvailable(d))

	labStepLog(t, "parameter change at %s, crds created from %s to %s, controller deployment created at %s", start.UTC().Format(time.RFC3339), created[0].UTC().Format(time.RFC3339), created[len(created)-1].UTC().Format(time.RFC3339), d.CreationTimestamp.UTC().Format(time.RFC3339))

	for _, gw := range routerGatewayGateways {
		proxy := r.proxyDeployment(t, gw)
		require.NotNil(t, proxy, gw)
		require.Equal(t, int32(1), proxy.Status.ReadyReplicas, gw)
		require.Equal(t, int32(1), proxy.Status.Replicas, gw)
		require.True(t, (&DeployController{Provider: r.p}).isConvoxManaged(proxy), "%s labels %v", proxy.Name, proxy.Labels)
	}

	proxy := r.proxyDeployment(t, routerGatewayPublic)

	sel, err := am.LabelSelectorAsSelector(proxy.Spec.Selector)
	require.NoError(t, err)

	pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: sel.String()})
	require.NoError(t, err)
	require.NotEmpty(t, pods.Items)

	pod := &pods.Items[0]
	require.Subset(t, pod.Labels, map[string]string{"app": "system", "rack": r.rack, "system": "convox", "service": "envoy-gateway", "type": "service"})

	envoyArgs := []string{}
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == "envoy" {
			envoyArgs = pod.Spec.Containers[i].Args
		}
	}
	require.Contains(t, strings.Join(envoyArgs, " "), "--concurrency 2")
	require.NotNil(t, pod.Spec.TerminationGracePeriodSeconds)
	require.Equal(t, int64(840), *pod.Spec.TerminationGracePeriodSeconds)

	_, err = r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)

	require.Equal(t, labAll(routerTypeNginx), r.serving(t))

	leases, err := r.p.Cluster.CoordinationV1().Leases(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	names := []string{}
	controllerLease := ""
	for i := range leases.Items {
		holder := ""
		if leases.Items[i].Spec.HolderIdentity != nil {
			holder = *leases.Items[i].Spec.HolderIdentity
		}
		names = append(names, leases.Items[i].Name+" (holder "+holder+")")
		if strings.HasPrefix(holder, routerGatewayDeployment+"-") {
			controllerLease = leases.Items[i].Name
		}
	}
	sort.Strings(names)

	labStepLog(t, "leases in %s: %s", r.p.Namespace, strings.Join(names, ", "))
	require.Equal(t, routerGatewayControllerLease, controllerLease, "the envoy-gateway controller holds lease %q, the uninstall deletes %q", controllerLease, routerGatewayControllerLease)
	labStepLog(t, "status %s", labStatusString(r.status(t)))
}

func (r *labRack) installed(t *testing.T) (bool, string) {
	crds, err := r.dyn.Resource(labCRDGVR).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel + "=" + routerGatewayCRDLabelValue})
	if err != nil {
		return false, err.Error()
	}

	established := 0
	for i := range crds.Items {
		conditions, _, _ := unstructured.NestedSlice(crds.Items[i].Object, "status", "conditions")
		if labConditionTrue(conditions, "Established") {
			established++
		}
	}
	if established != 18 {
		return false, fmt.Sprintf("%d crds established, status %s", established, labStatusString(r.status(t)))
	}

	gc, err := r.dyn.Resource(routerGatewayGVRs["GatewayClass"]).Get(r.ctx(), routerGatewayClassName, am.GetOptions{})
	if err != nil {
		return false, "GatewayClass: " + err.Error()
	}
	conditions, _, _ := unstructured.NestedSlice(gc.Object, "status", "conditions")
	if !labConditionTrue(conditions, "Accepted") {
		return false, "GatewayClass not Accepted"
	}

	for _, gw := range routerGatewayGateways {
		u, err := r.object("Gateway", r.p.Namespace, gw)
		if err != nil {
			return false, "Gateway " + gw + ": " + err.Error()
		}
		conditions, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
		if !labConditionTrue(conditions, "Programmed") {
			return false, "Gateway " + gw + " not Programmed"
		}

		proxy := r.proxyDeployment(t, gw)
		if proxy == nil || proxy.Status.ReadyReplicas != 1 || proxy.Status.Replicas != 1 {
			return false, "proxy " + gw + " not 1/1"
		}
	}

	d, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).Get(r.ctx(), routerGatewayDeployment, am.GetOptions{})
	if err != nil {
		return false, "controller: " + err.Error()
	}
	if !labDeploymentAvailable(d) {
		return false, "controller not available"
	}

	if _, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), routerDefaultCertSecret, am.GetOptions{}); err != nil {
		return false, "default certificate: " + err.Error()
	}

	return true, ""
}

func (r *labRack) routeAccepted(u *unstructured.Unstructured) bool {
	refs, _, _ := unstructured.NestedSlice(u.Object, "spec", "parentRefs")
	parents, _, _ := unstructured.NestedSlice(u.Object, "status", "parents")

	if len(parents) < len(refs) || len(parents) == 0 {
		return false
	}

	for _, p := range parents {
		m, ok := p.(map[string]interface{})
		if !ok {
			return false
		}
		conditions, _ := m["conditions"].([]interface{})
		if !labConditionTrue(conditions, "Accepted") || !labConditionTrue(conditions, "ResolvedRefs") {
			return false
		}
	}

	return true
}

func (r *labRack) translated(t *testing.T, plan gatewayPlan) (bool, string) {
	for _, res := range plan.Ingresses {
		for _, name := range res.Routes {
			u, err := r.object("HTTPRoute", res.Namespace, name)
			if ae.IsNotFound(err) {
				u, err = r.object("GRPCRoute", res.Namespace, name)
			}
			if err != nil {
				return false, fmt.Sprintf("route %s/%s: %v", res.Namespace, name, err)
			}
			if !r.routeAccepted(u) {
				return false, fmt.Sprintf("route %s/%s not Accepted with ResolvedRefs", res.Namespace, name)
			}
		}
	}

	for _, ns := range r.namespaces {
		list, err := r.dyn.Resource(routerGatewayGVRs["ListenerSet"]).Namespace(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		if err != nil {
			return false, err.Error()
		}

		for i := range list.Items {
			ls := &list.Items[i]
			specs, _, _ := unstructured.NestedSlice(ls.Object, "spec", "listeners")
			listeners, _, _ := unstructured.NestedSlice(ls.Object, "status", "listeners")

			if len(listeners) < len(specs) {
				return false, fmt.Sprintf("ListenerSet %s/%s has %d of %d listener statuses", ns, ls.GetName(), len(listeners), len(specs))
			}

			for _, l := range listeners {
				m, ok := l.(map[string]interface{})
				if !ok {
					return false, "listener status"
				}
				conditions, _ := m["conditions"].([]interface{})
				if !labConditionTrue(conditions, "Programmed") || labConditionStatus(conditions, "Conflicted") != "False" {
					return false, fmt.Sprintf("ListenerSet %s/%s listener %v: Programmed=%s Conflicted=%s", ns, ls.GetName(), m["name"], labConditionStatus(conditions, "Programmed"), labConditionStatus(conditions, "Conflicted"))
				}
			}
		}
	}

	sr := r.status(t)
	if sr == nil {
		return false, "status nil"
	}

	for _, name := range []string{"public", "internal"} {
		g := labGateway(sr, name)
		if g == nil || g.RoutesTotal == 0 || g.RoutesReady != g.RoutesTotal || g.Blocked != 0 || g.Serving != routerTypeNginx {
			return false, "status " + labStatusString(sr)
		}
	}

	if len(sr.Blocked) > 0 {
		return false, "status " + labStatusString(sr)
	}

	for _, want := range r.expectedWarnings() {
		if !labHasPrefix(sr.Warnings, want) {
			return false, fmt.Sprintf("no warning %q: %s", want, labStatusString(sr))
		}
	}

	return true, ""
}

func (r *labRack) expectedWarnings() []string {
	return []string{"app05/web: "}
}

func labHasPrefix(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}

	return false
}

func (r *labRack) stepTranslate(t *testing.T) {
	ings := r.ingresses(t)
	plan, _ := translateIngressesShared(ings, r.liveEnv(), gatewaySharedInput{Stored: r.liveStored(t)})

	routes := 0
	for _, res := range plan.Ingresses {
		routes += len(res.Routes)
		labStepLog(t, "ingress %s/%s gateway %s routes %v blocked %q warnings %q", res.Namespace, res.Name, res.Gateway, res.Routes, res.Blocked, res.Warnings)
	}
	require.Len(t, plan.Ingresses, len(ings))
	require.Positive(t, routes)

	start := time.Now()

	labEventually(t, 3*time.Minute, 2*time.Second, "translated and accepted", func() (bool, string) {
		return r.translated(t, plan)
	})

	labStepLog(t, "translated and accepted in %s, status %s", time.Since(start).Round(time.Second), labStatusString(r.status(t)))

	r.requireCacheSynced(t)

	labEventually(t, time.Minute, 2*time.Second, "envoy serves every target", func() (bool, string) {
		wrong := []string{}
		for i := range r.envoy {
			tg := &r.envoy[i]
			if q := labOnce(tg); q.Class != "ok" {
				wrong = append(wrong, fmt.Sprintf("%s on %s: class=%s status=%d router=%s expect=%d", labTargetKey(tg), tg.Addr, q.Class, q.Status, q.Router, tg.Expect))
			}
		}
		return len(wrong) == 0, strings.Join(wrong, "; ")
	})

	public := r.mirrors[labMirrorPublic]
	httpAddr := fmt.Sprintf("%s:%d", r.nodes[0], public[0])
	httpsAddr := fmt.Sprintf("%s:%d", r.nodes[0], public[1])
	app01 := r.apps["app01"]

	for _, via := range [][2]string{{"nginx", fmt.Sprintf("%s:%d", r.nodes[0], r.nodePorts["router"][0])}, {"envoy", httpAddr}} {
		status, header, _, err := labResponseVia(via[1], r.apps["app05"], "http", "/")
		require.NoError(t, err, via[0])
		location := header.Get("Location")
		require.Equal(t, 308, status, "missing certificate on %s http", via[0])
		require.True(t, strings.HasPrefix(location, "https://"), "missing certificate on %s http: location %q", via[0], location)
		labStepLog(t, "missing certificate http://%s/ on %s: %d %s", r.apps["app05"], via[0], status, location)
	}

	status, _, err := labRequestVia(httpAddr, app01, "http", "/.well-known/acme-challenge/token")
	require.NoError(t, err)
	require.Equal(t, 200, status, "acme path on envoy")

	status, _, err = labRequestVia(httpAddr, app01, "http", "/")
	require.NoError(t, err)
	require.Equal(t, 308, status, "root on envoy http")

	status, _, err = labRequestVia(httpsAddr, "unknown."+r.p.Domain, "https", "/")
	require.NoError(t, err)
	require.Equal(t, 404, status, "unknown sni on envoy")

	nginx := r.nodePorts["router"]
	r.checkAPIRoutes(t, "nginx", fmt.Sprintf("%s:%d", r.nodes[0], nginx[1]))
	r.checkAPIRoutes(t, "envoy", httpsAddr)

	r.checkInformerWake(t)

	r.checkCertificateCopy(t)
	r.checkSolver(t, plan)
	r.checkSharedPath(t, plan)
	r.checkGRPCCleartext(t)
	r.checkLongTimeout(t, plan)
	r.checkOutsideTLS(t, plan)
	r.checkCertificateList(t, "after the install", true)
	r.checkDefaultCertificates(t, plan)
	r.checkCoveredHost(t, plan)
	r.checkShared(t, plan)
	r.checkCertificateDelete(t)
}

func labResult(plan gatewayPlan, namespace, name string) *ingressResult {
	for i := range plan.Ingresses {
		if plan.Ingresses[i].Namespace == namespace && plan.Ingresses[i].Name == name {
			return &plan.Ingresses[i]
		}
	}

	return nil
}

func labParents(u *unstructured.Unstructured) []string {
	out := []string{}

	for _, ref := range routerNestedMaps(u.Object, "spec", "parentRefs") {
		out = append(out, fmt.Sprintf("%v/%v/%v", ref["kind"], ref["name"], ref["sectionName"]))
	}

	return out
}

func labSecretKeys(s *corev1.Secret) []string {
	keys := []string{}
	for k := range s.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	return keys
}

func labLinesFor(sr *structs.SystemRouter, prefix string) []string {
	out := []string{}
	if sr == nil {
		return out
	}

	for _, l := range slices.Concat(sr.Blocked, sr.Warnings) {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}

	return out
}

func (r *labRack) appCertificate(t *testing.T, app string) *corev1.Secret {
	t.Helper()

	s, err := r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace(app)).Get(r.ctx(), labAppCertificate, am.GetOptions{})
	require.NoError(t, err)

	return s
}

func (r *labRack) checkCopy(t *testing.T, app string, source *corev1.Secret) *corev1.Secret {
	t.Helper()

	ns := r.p.AppNamespace(app)
	name := routerGatewayCertificateCopy(ns, labAppCertificate)

	var cp *corev1.Secret

	labEventually(t, 30*time.Second, time.Second, "certificate copy "+ns+"/"+name+" at source version "+source.ResourceVersion, func() (bool, string) {
		s, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), name, am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}
		cp = s
		same := bytes.Equal(s.Data[corev1.TLSCertKey], source.Data[corev1.TLSCertKey]) && bytes.Equal(s.Data[corev1.TLSPrivateKeyKey], source.Data[corev1.TLSPrivateKeyKey])
		return s.Annotations[routerGatewaySourceVersion] == source.ResourceVersion && same, fmt.Sprintf("source version %q, data equal %t", s.Annotations[routerGatewaySourceVersion], same)
	})

	labStepLog(t, "certificate copy %s/%s: type %s, label %s=%s, annotation %s=%s (source version %s), keys %v, data equal to the source", ns, cp.Name, cp.Type, routerGatewayLabel, cp.Labels[routerGatewayLabel], routerGatewaySourceVersion, cp.Annotations[routerGatewaySourceVersion], source.ResourceVersion, labSecretKeys(cp))

	require.Equal(t, corev1.SecretTypeTLS, cp.Type)
	require.Equal(t, routerGatewayPublic, cp.Labels[routerGatewayLabel])
	require.Equal(t, []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey}, labSecretKeys(cp))

	return cp
}

func (r *labRack) checkCertificateCopy(t *testing.T) {
	app := "app10"
	host := r.apps[app]
	ns := r.p.AppNamespace(app)

	source := r.appCertificate(t, app)
	labStepLog(t, "certificate %s/%s: type %q, keys %v, annotation %s=%s", ns, source.Name, source.Type, labSecretKeys(source), AnnotationSecretDataHash, source.Annotations[AnnotationSecretDataHash])

	require.Contains(t, []corev1.SecretType{"", corev1.SecretTypeOpaque}, source.Type)
	require.Equal(t, []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey}, labSecretKeys(source))
	require.NotEmpty(t, source.Annotations[AnnotationSecretDataHash])

	cp := r.checkCopy(t, app, source)

	ls, err := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, host))
	require.NoError(t, err)

	refs := []string{}
	for _, l := range routerNestedMaps(ls.Object, "spec", "listeners") {
		tls, _ := l["tls"].(map[string]interface{})
		for _, ref := range routerNestedMaps(tls, "certificateRefs") {
			refs = append(refs, fmt.Sprint(ref["name"]))
		}
	}

	programmed := []string{}
	for _, l := range routerNestedMaps(ls.Object, "status", "listeners") {
		conditions, _ := l["conditions"].([]interface{})
		programmed = append(programmed, labConditionStatus(conditions, "Programmed"))
	}

	labStepLog(t, "certificate ListenerSet %s/%s: certificateRefs %v, listener Programmed %v", ns, ls.GetName(), refs, programmed)
	require.Equal(t, []string{cp.Name}, refs)
	require.Equal(t, []string{"True"}, programmed)

	sr := r.status(t)
	require.Empty(t, labLinesFor(sr, app+"/"), labStatusString(sr))

	for _, v := range r.vias() {
		var q labTLSResult

		labEventually(t, 30*time.Second, time.Second, v.router+" presents the certificate of "+host, func() (bool, string) {
			q = labTLSGet(v.https, host, host, "/")
			return q.Err == "" && q.Status == 200 && q.presents(source.Data[corev1.TLSCertKey]), q.String()
		})

		labStepLog(t, "certificate %s via %s SNI %s: %s, leaf equal to the fixture", v.router, v.https, host, q)
		require.Equal(t, v.router, requestRouter([]byte(q.Body)))
	}
}

func (r *labRack) checkSolver(t *testing.T, plan gatewayPlan) {
	host := r.solverHost()
	ns := r.p.Namespace

	res := labResult(plan, ns, labSolver)
	require.NotNil(t, res)
	require.Equal(t, []string{labSolver + "-http"}, res.Routes)
	require.Empty(t, res.Blocked)

	route, err := r.object("HTTPRoute", ns, labSolver+"-http")
	require.NoError(t, err)

	hostnames, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	labStepLog(t, "solver %s/%s for %s: route %s parents %v hostnames %v accepted %t", ns, labSolver, host, route.GetName(), labParents(route), hostnames, r.routeAccepted(route))

	require.Equal(t, []string{"Gateway/" + routerGatewayPublic + "/http"}, labParents(route))
	require.Equal(t, []string{host}, hostnames)

	for _, suffix := range []string{"-https", "-redirect"} {
		_, err := r.object("HTTPRoute", ns, labSolver+suffix)
		require.True(t, ae.IsNotFound(err), "HTTPRoute %s%s: %v", labSolver, suffix, err)
	}

	sr := r.status(t)
	require.Empty(t, sr.Blocked, labStatusString(sr))
	require.Empty(t, labLinesFor(sr, labSolver), labStatusString(sr))

	for _, v := range r.vias() {
		status, body := rawHTTP1(t, v.http, "GET "+labSolverPath+" HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
		labStepLog(t, "solver %s http://%s%s: %d, backend got %q", v.router, host, labSolverPath, status, labFirstLine(body))

		require.Equal(t, 200, status, v.router)
		require.Equal(t, "GET "+labSolverPath+" HTTP/1.1", labFirstLine(body), v.router)

		status, header, _, err := labResponseVia(v.http, host, "http", "/")
		require.NoError(t, err, v.router)
		labStepLog(t, "solver %s http://%s/: %d %s", v.router, host, status, header.Get("Location"))

		require.Equal(t, 308, status, v.router)
		require.True(t, strings.HasPrefix(header.Get("Location"), "https://"+host), "%s: %s", v.router, header.Get("Location"))
	}
}

func (r *labRack) checkSharedPath(t *testing.T, plan gatewayPlan) {
	host := r.sharedHost()
	ns := r.p.AppNamespace("app11")

	for _, name := range []string{"zeta", "alpha", "beta"} {
		ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)

		res := labResult(plan, ns, name)
		require.NotNil(t, res, name)
		labStepLog(t, "shared path ingress %s/%s created %s: routes %v warnings %q blocked %q", ns, name, ing.CreationTimestamp.UTC().Format(time.RFC3339), res.Routes, res.Warnings, res.Blocked)
	}

	require.Equal(t, []string{"zeta-http", "zeta-https"}, labResult(plan, ns, "zeta").Routes)
	require.Empty(t, labResult(plan, ns, "alpha").Routes)
	require.Equal(t, []string{"beta-http", "beta-https"}, labResult(plan, ns, "beta").Routes)

	for _, suffix := range []string{"-http", "-https"} {
		_, err := r.object("HTTPRoute", ns, "alpha"+suffix)
		require.True(t, ae.IsNotFound(err), "HTTPRoute alpha%s: %v", suffix, err)
	}

	beta, err := r.object("HTTPRoute", ns, "beta-http")
	require.NoError(t, err)

	paths := []string{}
	for _, rule := range routerNestedMaps(beta.Object, "spec", "rules") {
		for _, m := range routerNestedMaps(rule, "matches") {
			path, _ := m["path"].(map[string]interface{})
			paths = append(paths, fmt.Sprintf("%v %v", path["type"], path["value"]))
		}
	}
	require.Equal(t, []string{"PathPrefix /c"}, paths)

	want := "app11/alpha: path / of " + host + " is served by app11/zeta"

	sr := r.status(t)
	lines := labLinesFor(sr, "app11/")
	labStepLog(t, "shared path status lines %q", lines)

	require.Contains(t, sr.Warnings, want, labStatusString(sr))
	require.Equal(t, []string{want}, lines)

	for _, v := range r.vias() {
		status, body := rawHTTP1(t, v.http, "GET / HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
		labStepLog(t, "shared path %s http://%s/: %d, first line %q", v.router, host, status, labFirstLine(body))

		require.Equal(t, 200, status, v.router)
		require.Equal(t, "GET / HTTP/1.1", labFirstLine(body), "%s: / is not served by the older Ingress zeta", v.router)

		status, body = rawHTTP1(t, v.http, "GET /c HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
		labStepLog(t, "shared path %s http://%s/c: %d, request id from %q", v.router, host, status, requestRouter([]byte(body)))

		require.Equal(t, 200, status, v.router)
		require.Equal(t, v.router, requestRouter([]byte(body)), "%s: /c is not served by beta's backend", v.router)
	}
}

func (r *labRack) checkGRPCCleartext(t *testing.T) {
	for _, c := range []struct {
		app, ingress, gateway string
		nginx, envoy          int32
	}{
		{"app12", "web-internal", routerGatewayInternal, r.nodePorts["router-internal"][0], r.mirrors[labMirrorInternal][0]},
		{"app13", "web", routerGatewayPublic, r.nodePorts["router"][0], r.mirrors[labMirrorPublic][0]},
	} {
		ns := r.p.AppNamespace(c.app)
		host := r.apps[c.app]

		ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), c.ingress, am.GetOptions{})
		require.NoError(t, err)

		route, err := r.object("GRPCRoute", ns, c.ingress+"-http")
		require.NoError(t, err)
		labStepLog(t, "grpc cleartext %s: ingress %s tls %v, GRPCRoute %s parents %v accepted %t", c.app, c.ingress, ing.Spec.TLS, route.GetName(), labParents(route), r.routeAccepted(route))
		require.Equal(t, []string{"Gateway/" + c.gateway + "/http"}, labParents(route))

		for _, via := range []struct {
			router string
			port   int32
		}{{routerTypeNginx, c.nginx}, {routerTypeEnvoy, c.envoy}} {
			addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(via.port)))
			g := labGRPCCleartext(addr, host)
			labStepLog(t, "grpc cleartext %s %s via %s: %s", c.app, via.router, addr, g)

			if !g.serving() && via.router == routerTypeNginx {
				t.Fatalf("grpc cleartext: the nginx control failed for %s (fixture fault): %s", c.app, g)
			}
			require.True(t, g.serving(), "%s on %s: %s", c.app, via.router, g)
			require.NotEmpty(t, g.Pod, "%s on %s", c.app, via.router)
		}
	}
}

const labNginxFakeCertificate = "Kubernetes Ingress Controller Fake Certificate"

func labAncestorsAccepted(u *unstructured.Unstructured) (bool, string) {
	ancestors := routerNestedMaps(u.Object, "status", "ancestors")
	states := []string{}
	ok := len(ancestors) > 0

	for _, a := range ancestors {
		c := routerCondition(a, "Accepted")
		if c == nil {
			ok = false
			states = append(states, "Accepted missing")
			continue
		}
		states = append(states, fmt.Sprintf("Accepted=%v(%v) generation %d/%d", c["status"], c["reason"], routerConditionGeneration(c), u.GetGeneration()))
		if c["status"] != "True" || routerConditionGeneration(c) != u.GetGeneration() {
			ok = false
		}
	}

	return ok, strings.Join(states, ", ")
}

func labBodyRouter(body string) string {
	if router := requestRouter([]byte(body)); router != "" {
		return router
	}

	return labHeadRouter(body)
}

func (r *labRack) internalVias() []labVia {
	node := r.nodes[0]
	router := r.nodePorts["router-internal"]
	mirror := r.mirrors[labMirrorInternal]

	addr := func(port int32) string { return net.JoinHostPort(node, strconv.Itoa(int(port))) }

	return []labVia{
		{router: routerTypeNginx, http: addr(router[0]), https: addr(router[1])},
		{router: routerTypeEnvoy, http: addr(mirror[0]), https: addr(mirror[1])},
	}
}

func (r *labRack) checkLongTimeout(t *testing.T, plan gatewayPlan) {
	app := "app14"
	ns := r.p.AppNamespace(app)
	host := r.apps[app]
	key := ns + "/web"
	want := gatewayDuration(labLongTimeout)

	ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), "web", am.GetOptions{})
	require.NoError(t, err)

	connect, read := ing.Annotations[nginxAnnotationPrefix+"proxy-connect-timeout"], ing.Annotations[nginxAnnotationPrefix+"proxy-read-timeout"]
	labStepLog(t, "long timeout %s: proxy-connect-timeout %s, proxy-read-timeout %s", key, connect, read)
	require.Equal(t, strconv.Itoa(labLongTimeout), connect)
	require.Equal(t, strconv.Itoa(labLongTimeout), read)
	require.Equal(t, "168h", want)

	res := labResult(plan, ns, "web")
	require.NotNil(t, res)
	require.Equal(t, []string{"web-http", "web-https"}, res.Routes)
	require.Empty(t, res.Blocked)

	found := []string{}

	labEventually(t, time.Minute, time.Second, "backend policies of "+key+" accepted with "+want, func() (bool, string) {
		list, err := r.dyn.Resource(routerGatewayGVRs["BackendTrafficPolicy"]).Namespace(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		if err != nil {
			return false, err.Error()
		}

		found = []string{}
		ok := true

		for i := range list.Items {
			u := &list.Items[i]
			if u.GetAnnotations()[routerIngressAnnotation] != key {
				continue
			}
			connect, _, _ := unstructured.NestedString(u.Object, "spec", "timeout", "tcp", "connectTimeout")
			idle, _, _ := unstructured.NestedString(u.Object, "spec", "timeout", "http", "streamIdleTimeout")
			accepted, states := labAncestorsAccepted(u)
			found = append(found, fmt.Sprintf("%s connectTimeout=%s streamIdleTimeout=%s %s", u.GetName(), connect, idle, states))
			if !accepted || connect != want || idle != want {
				ok = false
			}
		}

		return ok && len(found) == 2, strings.Join(found, "; ")
	})

	labStepLog(t, "long timeout BackendTrafficPolicies: %s", strings.Join(found, "; "))

	sr := r.status(t)
	for _, l := range slices.Concat(sr.Blocked, sr.Warnings) {
		require.NotContains(t, l, app+"/", labStatusString(sr))
		require.NotContains(t, l, host, labStatusString(sr))
	}

	for _, v := range r.vias() {
		for _, c := range [][2]string{{"http", v.http}, {"https", v.https}} {
			status, body, err := labRequestVia(c[1], host, c[0], "/")
			labStepLog(t, "long timeout %s %s://%s/: %d %v router %s", v.router, c[0], host, status, err, requestRouter([]byte(body)))

			require.NoError(t, err, "%s %s", v.router, c[0])
			require.Equal(t, 200, status, "%s %s", v.router, c[0])
			require.Equal(t, v.router, requestRouter([]byte(body)), "%s %s", v.router, c[0])
		}
	}
}

type labOutsideCase struct {
	app, ingress, gateway string
	outside               []string
	secretHost, secret    string
	vias                  []labVia
}

func (r *labRack) checkOutsideTLS(t *testing.T, plan gatewayPlan) {
	hosts := r.outsideHosts()

	def, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)

	cases := []labOutsideCase{
		{"app07", labOutside, routerGatewayPublic, hosts[1:], hosts[0], labOutsideSecret, r.vias()},
		{"app15", "web-internal", routerGatewayInternal, []string{r.apps["app15"]}, "d.app15.lab.test", "cert-web-domains", r.internalVias()},
		{"app16", "web", routerGatewayPublic, []string{r.apps["app16"]}, "d.app16.lab.test", "cert-web-domains", r.vias()},
	}

	for i := range cases {
		c := &cases[i]
		ns := r.p.AppNamespace(c.app)
		key := c.app + "/" + c.ingress

		ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), c.ingress, am.GetOptions{})
		require.NoError(t, err)

		res := labResult(plan, ns, c.ingress)
		require.NotNil(t, res, key)
		labStepLog(t, "outside tls %s: tls %v, routes %v, blocked %q, warnings %q", key, ing.Spec.TLS, res.Routes, res.Blocked, res.Warnings)

		require.Equal(t, []string{c.ingress + "-https"}, res.Routes, key)
		require.Empty(t, res.Blocked, key)
		require.Empty(t, res.Warnings, key)

		_, err = r.object("HTTPRoute", ns, c.ingress+"-http")
		require.True(t, ae.IsNotFound(err), "%s: HTTPRoute %s-http: %v", key, c.ingress, err)

		redirect, err := r.object("HTTPRoute", ns, c.ingress+"-redirect")
		require.NoError(t, err, key)
		https, err := r.object("HTTPRoute", ns, c.ingress+"-https")
		require.NoError(t, err, key)

		redirectHosts, _, _ := unstructured.NestedStringSlice(redirect.Object, "spec", "hostnames")
		httpsHosts, _, _ := unstructured.NestedStringSlice(https.Object, "spec", "hostnames")
		labStepLog(t, "outside tls %s: %s parents %v hostnames %v accepted %t; %s parents %v hostnames %v accepted %t", key,
			redirect.GetName(), labParents(redirect), redirectHosts, r.routeAccepted(redirect), https.GetName(), labParents(https), httpsHosts, r.routeAccepted(https))

		require.Equal(t, []string{"Gateway/" + c.gateway + "/http"}, labParents(redirect), key)
		require.ElementsMatch(t, []string{"ListenerSet/" + listenerSetName(c.gateway, c.secretHost) + "/https", "Gateway/" + c.gateway + "/https"}, labParents(https), key)

		for _, host := range c.outside {
			require.Contains(t, redirectHosts, host, key)
			require.Contains(t, httpsHosts, host, key)

			_, err := r.object("ListenerSet", ns, listenerSetName(c.gateway, host))
			require.True(t, ae.IsNotFound(err), "%s: ListenerSet for %s: %v", key, host, err)
		}

		sr := r.status(t)
		require.Empty(t, labLinesFor(sr, key+": "), labStatusString(sr))

		secret, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), c.secret, am.GetOptions{})
		require.NoError(t, err, key)

		for _, v := range c.vias {
			for _, host := range append(slices.Clone(c.outside), c.secretHost) {
				status, header, _, err := labResponseVia(v.http, host, "http", "/")
				labStepLog(t, "outside tls %s %s http://%s/: %d %s %v", key, v.router, host, status, header.Get("Location"), err)

				require.NoError(t, err, "%s %s", v.router, host)
				require.Equal(t, 308, status, "%s http://%s/", v.router, host)
				require.True(t, strings.HasPrefix(header.Get("Location"), "https://"+host), "%s http://%s/: location %s", v.router, host, header.Get("Location"))

				q := labTLSGet(v.https, host, host, "/")
				router := labBodyRouter(q.Body)
				labStepLog(t, "outside tls %s %s https://%s/ SNI %s: %s, body router %s", key, v.router, host, host, q, router)

				require.Empty(t, q.Err, "%s %s", v.router, host)
				require.Equal(t, 200, q.Status, "%s https://%s/", v.router, host)
				require.Equal(t, v.router, router, "%s https://%s/ is not answered by the app", v.router, host)
				require.NotNil(t, q.Leaf, "%s %s", v.router, host)

				switch {
				case host == c.secretHost:
					require.True(t, q.presents(secret.Data[corev1.TLSCertKey]), "%s %s: %s", v.router, host, q)
				case v.router == routerTypeNginx:
					require.Equal(t, labNginxFakeCertificate, q.Leaf.Subject.CommonName, "%s %s: %s", v.router, host, q)
				default:
					require.True(t, q.presents(def.Data[corev1.TLSCertKey]), "%s %s: %s", v.router, host, q)
				}
			}
		}
	}
}

func (r *labRack) labCertificateIDs() (all, rack []string) {
	rack = []string{"api-certificate"}

	apps := labApps(r.p.Domain)
	for i := range apps {
		if id := apps[i].Service.Certificate.Id; id != "" {
			rack = append(rack, id)
		}
	}

	rack = append(rack, r.wildcard)

	all = append(slices.Clone(rack), labOutsideSecret, labExpiredCert, labMismatchCert, labMoveCert)

	for i := range apps {
		for name := range apps[i].Secrets {
			all = append(all, name)
		}
	}

	sort.Strings(all)
	sort.Strings(rack)

	return all, rack
}

func (r *labRack) certificateIDs(t *testing.T, generated bool) []string {
	t.Helper()

	p := *r.p
	p.CertManagerClient = certListTestCM{}

	cs, err := p.CertificateList(structs.CertificateListOptions{Generated: options.Bool(generated)})
	require.NoError(t, err, "certificate list generated=%t", generated)

	ids := []string{}
	for _, c := range cs {
		ids = append(ids, c.Id)
	}
	sort.Strings(ids)

	return ids
}

func (r *labRack) checkCertificateList(t *testing.T, when string, installed bool) {
	all, rack := r.labCertificateIDs()

	if installed {
		present := []string{}

		for _, name := range []string{routerDefaultCertSecret, "envoy", "envoy-gateway", "envoy-rate-limit"} {
			s, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
			require.NoError(t, err, name)
			require.Equal(t, corev1.SecretTypeTLS, s.Type, name)
			present = append(present, fmt.Sprintf("%s/%s labels %v", r.p.Namespace, name, s.Labels))
		}

		ns := r.p.AppNamespace("app10")
		name := routerGatewayCertificateCopy(ns, labAppCertificate)
		s, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, corev1.SecretTypeTLS, s.Type)
		present = append(present, fmt.Sprintf("%s/%s labels %v", ns, name, s.Labels))

		labStepLog(t, "certificates %s: kubernetes.io/tls Secrets of the router: %s", when, strings.Join(present, "; "))
	}

	got := r.certificateIDs(t, false)
	generated := r.certificateIDs(t, true)

	labStepLog(t, "certificates %s: CertificateList %v", when, got)
	labStepLog(t, "certificates %s: CertificateList generated %v", when, generated)

	require.Equal(t, all, got, when)
	require.Equal(t, rack, generated, when)
}

type labDefaultCase struct {
	ingress, secret, host, line string
	nginxLeaf                   []byte
}

func (c *labDefaultCase) key() string {
	return "app03/" + c.ingress
}

func (c *labDefaultCase) status() string {
	return c.key() + ": " + c.line
}

func labExpiredLine(secret, host string) string {
	return fmt.Sprintf("certificate %s for %s has expired: served with the default certificate", secret, host)
}

func labNotValidLine(secret, host string) string {
	return fmt.Sprintf("certificate %s for %s is not valid: served with the default certificate", secret, host)
}

func (r *labRack) defaultCertificateCases(t *testing.T) []labDefaultCase {
	t.Helper()

	expired, err := r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace("app03")).Get(r.ctx(), labExpiredCert, am.GetOptions{})
	require.NoError(t, err)

	expiredHost, mismatchHost := r.certificateHost(labExpired), r.certificateHost(labMismatch)

	return []labDefaultCase{
		{labExpired, labExpiredCert, expiredHost, labExpiredLine(labExpiredCert, expiredHost), expired.Data[corev1.TLSCertKey]},
		{labMismatch, labMismatchCert, mismatchHost, labNotValidLine(labMismatchCert, mismatchHost), nil},
	}
}

func (r *labRack) defaultCertificate(t *testing.T) []byte {
	t.Helper()

	def, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)

	return def.Data[corev1.TLSCertKey]
}

func (r *labRack) checkDefaultCertificates(t *testing.T, plan gatewayPlan) {
	for _, c := range r.defaultCertificateCases(t) {
		res := labResult(plan, r.p.AppNamespace("app03"), c.ingress)
		require.NotNil(t, res, c.key())
		labStepLog(t, "default certificate %s: routes %v, blocked %q, warnings %q", c.key(), res.Routes, res.Blocked, res.Warnings)

		require.Equal(t, []string{c.ingress + "-https"}, res.Routes, c.key())
		require.Empty(t, res.Blocked, c.key())
		require.Equal(t, []string{c.line}, res.Warnings, c.key())

		r.checkDefaultCertificate(t, &c)
	}
}

func (r *labRack) checkDefaultCertificate(t *testing.T, c *labDefaultCase) {
	t.Helper()

	ns := r.p.AppNamespace("app03")

	var sr *structs.SystemRouter

	labEventually(t, time.Minute, time.Second, "status line "+c.status(), func() (bool, string) {
		sr = r.status(t)
		return slices.Equal([]string{c.status()}, labLinesFor(sr, c.key()+": ")), labStatusString(sr)
	})

	labStepLog(t, "default certificate %s: status lines %q", c.key(), labLinesFor(sr, c.key()+": "))
	require.Contains(t, sr.Warnings, c.status(), labStatusString(sr))

	_, err := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, c.host))
	require.True(t, ae.IsNotFound(err), "%s: ListenerSet for %s: %v", c.key(), c.host, err)

	_, err = r.object("HTTPRoute", ns, c.ingress+"-http")
	require.True(t, ae.IsNotFound(err), "%s: HTTPRoute %s-http: %v", c.key(), c.ingress, err)

	https, err := r.object("HTTPRoute", ns, c.ingress+"-https")
	require.NoError(t, err, c.key())
	redirect, err := r.object("HTTPRoute", ns, c.ingress+"-redirect")
	require.NoError(t, err, c.key())

	labStepLog(t, "default certificate %s: %s parents %v accepted %t; %s parents %v accepted %t", c.key(), https.GetName(), labParents(https), r.routeAccepted(https), redirect.GetName(), labParents(redirect), r.routeAccepted(redirect))

	require.Equal(t, []string{"Gateway/" + routerGatewayPublic + "/https"}, labParents(https), c.key())
	require.Equal(t, []string{"Gateway/" + routerGatewayPublic + "/http"}, labParents(redirect), c.key())

	def := r.defaultCertificate(t)
	fixture := "nginx fake certificate"
	if c.nginxLeaf != nil {
		fixture = labLeafString(labLeaf(c.nginxLeaf))
	}

	for _, v := range r.vias() {
		status, header, _, err := labResponseVia(v.http, c.host, "http", "/")
		labStepLog(t, "default certificate %s %s http://%s/: %d %s %v", c.key(), v.router, c.host, status, header.Get("Location"), err)

		require.NoError(t, err, "%s %s", v.router, c.host)
		require.Equal(t, 308, status, "%s http://%s/", v.router, c.host)
		require.True(t, strings.HasPrefix(header.Get("Location"), "https://"+c.host), "%s http://%s/: location %s", v.router, c.host, header.Get("Location"))

		want := func(q labTLSResult) bool {
			switch {
			case v.router == routerTypeEnvoy:
				return q.presents(def)
			case c.nginxLeaf != nil:
				return q.presents(c.nginxLeaf)
			default:
				return q.Leaf != nil && q.Leaf.Subject.CommonName == labNginxFakeCertificate
			}
		}

		var q labTLSResult

		labEventually(t, 30*time.Second, time.Second, v.router+" serves https://"+c.host, func() (bool, string) {
			q = labTLSGet(v.https, c.host, c.host, "/")
			return q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == v.router && want(q), q.String()
		})

		labStepLog(t, "default certificate %s %s https://%s/ SNI %s: %s (fixture %s, router-default-cert %s)", c.key(), v.router, c.host, c.host, q, fixture, labLeafString(labLeaf(def)))
	}
}

func (r *labRack) checkCoveredHost(t *testing.T, plan gatewayPlan) {
	app := "app17"
	ns := r.p.AppNamespace(app)
	covered, uncovered := labCoveredHost, r.apps[app]

	ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), "web", am.GetOptions{})
	require.NoError(t, err)

	res := labResult(plan, ns, "web")
	require.NotNil(t, res)
	labStepLog(t, "covered host %s/web: tls %v, routes %v, blocked %q, warnings %q", app, ing.Spec.TLS, res.Routes, res.Blocked, res.Warnings)

	require.Equal(t, []string{"web-https"}, res.Routes)
	require.Empty(t, res.Blocked)
	require.Empty(t, res.Warnings)

	sr := r.status(t)
	require.Empty(t, labLinesFor(sr, app+"/"), labStatusString(sr))
	for _, l := range slices.Concat(sr.Blocked, sr.Warnings) {
		require.NotContains(t, l, covered, labStatusString(sr))
		require.NotContains(t, l, uncovered, labStatusString(sr))
	}

	_, err = r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, uncovered))
	require.True(t, ae.IsNotFound(err), "ListenerSet for %s: %v", uncovered, err)

	name := listenerSetName(routerGatewayPublic, covered)

	ls, err := r.object("ListenerSet", ns, name)
	require.NoError(t, err)

	hostnames, refs := []string{}, []string{}
	for _, l := range routerNestedMaps(ls.Object, "spec", "listeners") {
		hostnames = append(hostnames, fmt.Sprint(l["hostname"]))
		tls, _ := l["tls"].(map[string]interface{})
		for _, ref := range routerNestedMaps(tls, "certificateRefs") {
			refs = append(refs, fmt.Sprint(ref["name"]))
		}
	}

	conditions, overlapping, programmed := labListenerConditions(ls)

	labStepLog(t, "covered host ListenerSet %s/%s: hostnames %v, certificateRefs %v, listener conditions %v, OverlappingTLSConfig %q", ns, name, hostnames, refs, conditions, overlapping)

	require.Equal(t, []string{covered}, hostnames)
	require.Equal(t, []string{routerGatewayCertificateCopy(ns, labCoveredCertificate)}, refs)
	require.Equal(t, []string{"True"}, programmed)
	require.Empty(t, labOverlappingCertificates(overlapping))

	control := "a.app02.lab.test"
	_, controlErr := r.object("ListenerSet", r.p.AppNamespace("app02"), listenerSetName(routerGatewayPublic, control))
	_, controlProto, err := labHandshake(r.envoyVia().https, control, []string{"h2", "http/1.1"})
	require.NoError(t, err)
	labStepLog(t, "covered host control %s (certificate shared with b.app02.lab.test, on the Gateway https listener): ListenerSet %v, envoy ALPN %q", control, controlErr, controlProto)
	require.True(t, ae.IsNotFound(controlErr), "ListenerSet for %s: %v", control, controlErr)
	require.Equal(t, "h2", controlProto)

	https, err := r.object("HTTPRoute", ns, "web-https")
	require.NoError(t, err)
	httpsHosts, _, _ := unstructured.NestedStringSlice(https.Object, "spec", "hostnames")
	labStepLog(t, "covered host %s parents %v hostnames %v accepted %t", https.GetName(), labParents(https), httpsHosts, r.routeAccepted(https))

	require.ElementsMatch(t, []string{"ListenerSet/" + name + "/https", "Gateway/" + routerGatewayPublic + "/https"}, labParents(https))
	require.ElementsMatch(t, []string{uncovered, covered}, httpsHosts)

	source, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), labCoveredCertificate, am.GetOptions{})
	require.NoError(t, err)
	fixture := source.Data[corev1.TLSCertKey]
	labStepLog(t, "covered host certificate %s/%s: type %q, %s, DNS names %v", ns, source.Name, source.Type, labLeafString(labLeaf(fixture)), labLeaf(fixture).DNSNames)
	require.Equal(t, []string{covered}, labLeaf(fixture).DNSNames)

	def := r.defaultCertificate(t)

	for _, v := range r.vias() {
		for _, host := range []string{covered, uncovered} {
			status, header, _, err := labResponseVia(v.http, host, "http", "/")
			labStepLog(t, "covered host %s http://%s/: %d %s %v", v.router, host, status, header.Get("Location"), err)

			require.NoError(t, err, "%s %s", v.router, host)
			require.Equal(t, 308, status, "%s http://%s/", v.router, host)
			require.True(t, strings.HasPrefix(header.Get("Location"), "https://"+host), "%s http://%s/: location %s", v.router, host, header.Get("Location"))

			want := func(q labTLSResult) bool {
				switch {
				case host == covered:
					return q.presents(fixture)
				case v.router == routerTypeEnvoy:
					return q.presents(def)
				default:
					return q.Leaf != nil && q.Leaf.Subject.CommonName == labNginxFakeCertificate
				}
			}

			var q labTLSResult

			labEventually(t, 30*time.Second, time.Second, v.router+" serves https://"+host, func() (bool, string) {
				q = labTLSGet(v.https, host, host, "/")
				return q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == v.router && want(q), q.String()
			})

			leaf, proto, err := labHandshake(v.https, host, []string{"h2", "http/1.1"})
			require.NoError(t, err, "%s %s", v.router, host)
			labStepLog(t, "covered host %s https://%s/ SNI %s: %s; handshake offering h2 and http/1.1: ALPN %q, leaf %s", v.router, host, host, q, proto, labLeafString(leaf))

			if host != covered || v.router != routerTypeEnvoy {
				continue
			}

			require.Equal(t, "h2", proto)

			h2 := labKeepaliveH2(v.https, host, 1)
			labStepLog(t, "covered host %s https://%s/ over HTTP/2: %s", v.router, host, h2)
			require.Empty(t, h2.Err)
			require.Equal(t, map[int]int{200: 1}, h2.Statuses)
			require.Equal(t, map[string]int{routerTypeEnvoy: 1}, h2.Routers)
		}
	}
}

func labListenerConditions(ls *unstructured.Unstructured) (conditions, overlapping, programmed []string) {
	conditions, overlapping, programmed = []string{}, []string{}, []string{}

	for _, l := range routerNestedMaps(ls.Object, "status", "listeners") {
		list, _ := l["conditions"].([]interface{})
		programmed = append(programmed, labConditionStatus(list, "Programmed"))

		for _, c := range routerNestedMaps(l, "conditions") {
			conditions = append(conditions, fmt.Sprintf("%v=%v(%v)", c["type"], c["status"], c["reason"]))
			if c["type"] == "OverlappingTLSConfig" {
				overlapping = append(overlapping, fmt.Sprintf("%v %v: %v", c["status"], c["reason"], c["message"]))
			}
		}
	}

	return conditions, overlapping, programmed
}

func labOverlappingCertificates(overlapping []string) []string {
	out := []string{}

	for _, o := range overlapping {
		if strings.HasPrefix(o, "True OverlappingCertificates:") {
			out = append(out, o)
		}
	}

	return out
}

const (
	labOpaqueID = "lab-opaque"
	labAbsentID = "lab-absent"
)

func (r *labRack) checkCertificateDelete(t *testing.T) {
	secrets := r.p.Cluster.CoreV1().Secrets(r.p.Namespace)

	cert, key, err := labCertificate("opaque." + r.p.Domain)
	require.NoError(t, err)

	_, err = secrets.Create(r.ctx(), &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Name: labOpaqueID, Namespace: r.p.Namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key},
	}, am.CreateOptions{})
	require.NoError(t, err)

	err = r.p.CertificateDelete(labAbsentID)
	labStepLog(t, "certificate delete %s (no such Secret): %v", labAbsentID, err)
	require.EqualError(t, err, fmt.Sprintf("secrets %q not found", labAbsentID))

	for _, c := range []struct{ id, want string }{
		{labOpaqueID, fmt.Sprintf("secrets %q not found", labOpaqueID)},
		{routerDefaultCertSecret, "certificate " + routerDefaultCertSecret + " belongs to the router"},
		{"envoy", "certificate envoy belongs to the router"},
	} {
		before, err := secrets.Get(r.ctx(), c.id, am.GetOptions{})
		require.NoError(t, err, c.id)

		err = r.p.CertificateDelete(c.id)
		labStepLog(t, "certificate delete %s (type %s, labels %v): %v", c.id, before.Type, before.Labels, err)
		require.EqualError(t, err, c.want, c.id)
		require.Equal(t, c.id == labOpaqueID, ae.IsNotFound(err), c.id)

		after, err := secrets.Get(r.ctx(), c.id, am.GetOptions{})
		require.NoError(t, err, "%s after the refused delete", c.id)
		require.Equal(t, before.ResourceVersion, after.ResourceVersion, c.id)
	}

	certificates := func() int {
		list, err := secrets.List(r.ctx(), am.ListOptions{LabelSelector: "type=certificate"})
		require.NoError(t, err)
		return len(list.Items)
	}

	count := certificates()

	_, err = r.p.CertificateCreate("not a certificate", string(key), structs.CertificateCreateOptions{})
	labStepLog(t, "certificate import of text that is not a certificate: %v", err)
	require.EqualError(t, err, "invalid certificate")
	require.Equal(t, count, certificates())

	imported, err := r.p.CertificateCreate(string(cert), string(key), structs.CertificateCreateOptions{})
	require.NoError(t, err)

	s, err := secrets.Get(r.ctx(), imported.Id, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.SecretTypeTLS, s.Type)

	err = r.p.CertificateDelete(imported.Id)
	labStepLog(t, "certificate delete %s (imported, type %s, domain %s): %v", imported.Id, s.Type, imported.Domain, err)
	require.NoError(t, err)

	_, err = secrets.Get(r.ctx(), imported.Id, am.GetOptions{})
	require.True(t, ae.IsNotFound(err), "%s after the delete: %v", imported.Id, err)

	require.NoError(t, secrets.Delete(r.ctx(), labOpaqueID, am.DeleteOptions{}))
}

type labSharedHost struct {
	app, host string
	grpc      bool
	cert      []byte
}

func (r *labRack) secretCert(t *testing.T, namespace, name string) []byte {
	t.Helper()

	s, err := r.p.Cluster.CoreV1().Secrets(namespace).Get(r.ctx(), name, am.GetOptions{})
	require.NoError(t, err, "%s/%s", namespace, name)

	return s.Data[corev1.TLSCertKey]
}

func (r *labRack) sharedHosts(t *testing.T) []labSharedHost {
	t.Helper()

	app02 := r.secretCert(t, r.p.AppNamespace("app02"), "cert-web-domains")
	exact := r.secretCert(t, r.p.AppNamespace("app20"), "cert-web-domains")

	return []labSharedHost{
		{"app18", labWildHTTP, false, r.wildcardPEM},
		{"app19", labWildGRPC, true, r.wildcardPEM},
		{"app20", labWildExact, false, exact},
		{"app02", "a.app02.lab.test", false, app02},
		{"app02", "b.app02.lab.test", false, app02},
	}
}

func labGatewayRefsOf(u *unstructured.Unstructured) []string {
	refs := []string{}

	for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
		if name, _ := l["name"].(string); name != "https" {
			continue
		}

		tls, _ := l["tls"].(map[string]interface{})
		for _, ref := range routerNestedMaps(tls, "certificateRefs") {
			ns, _ := ref["namespace"].(string)
			if ns == "" {
				ns = u.GetNamespace()
			}
			refs = append(refs, fmt.Sprintf("%s/%v", ns, ref["name"]))
		}
	}

	return refs
}

func labGatewayListener(u *unstructured.Unstructured, name string) (conditions, overlapping []string, resolved bool) {
	conditions, overlapping = []string{}, []string{}

	for _, l := range routerNestedMaps(u.Object, "status", "listeners") {
		if n, _ := l["name"].(string); n != name {
			continue
		}

		for _, c := range routerNestedMaps(l, "conditions") {
			conditions = append(conditions, fmt.Sprintf("%v=%v(%v)", c["type"], c["status"], c["reason"]))
			if c["type"] == "OverlappingTLSConfig" {
				overlapping = append(overlapping, fmt.Sprintf("%v %v: %v", c["status"], c["reason"], c["message"]))
			}
		}

		c := routerCondition(l, "ResolvedRefs")
		resolved = c != nil && c["status"] == "True" && routerConditionGeneration(c) == u.GetGeneration()
	}

	return conditions, overlapping, resolved
}

func (r *labRack) gatewayRefs(t *testing.T, gw string) ([]string, *unstructured.Unstructured) {
	t.Helper()

	u, err := r.object("Gateway", r.p.Namespace, gw)
	require.NoError(t, err, gw)

	return labGatewayRefsOf(u), u
}

type labGrant struct {
	namespace, name, label string
	from, to               []string
}

func (r *labRack) referenceGrants(t *testing.T) []labGrant {
	t.Helper()

	out := []labGrant{}

	for _, ns := range r.namespaces {
		list, err := r.dyn.Resource(routerGatewayGVRs["ReferenceGrant"]).Namespace(ns).List(r.ctx(), am.ListOptions{})
		require.NoError(t, err, ns)

		for i := range list.Items {
			u := &list.Items[i]
			g := labGrant{namespace: ns, name: u.GetName(), label: u.GetLabels()[routerGatewayLabel], from: []string{}, to: []string{}}

			for _, f := range routerNestedMaps(u.Object, "spec", "from") {
				g.from = append(g.from, fmt.Sprintf("%v/%v/%v", f["group"], f["kind"], f["namespace"]))
			}
			for _, to := range routerNestedMaps(u.Object, "spec", "to") {
				g.to = append(g.to, fmt.Sprintf("%v/%v", to["kind"], to["name"]))
			}

			out = append(out, g)
		}
	}

	return out
}

func labGrantNames(grants []labGrant) map[string][]string {
	out := map[string][]string{}

	for i := range grants {
		for _, to := range grants[i].to {
			out[grants[i].namespace] = append(out[grants[i].namespace], strings.TrimPrefix(to, "Secret/"))
		}
	}

	for ns := range out {
		sort.Strings(out[ns])
	}

	return out
}

func (r *labRack) refNames(refs []string) map[string][]string {
	out := map[string][]string{}

	for _, ref := range refs {
		ns, name, _ := strings.Cut(ref, "/")
		if ns != r.p.Namespace {
			out[ns] = append(out[ns], name)
		}
	}

	for ns := range out {
		sort.Strings(out[ns])
	}

	return out
}

func labSameNames(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}

	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}

	return true
}

func (r *labRack) checkGrants(t *testing.T, when string, apps ...string) []labGrant {
	t.Helper()

	start := time.Now()

	var grants []labGrant
	var refs []string

	labEventually(t, time.Minute, 500*time.Millisecond, "ReferenceGrants "+when, func() (bool, string) {
		refs = []string{}
		for _, gw := range routerGatewayGateways {
			list, _ := r.gatewayRefs(t, gw)
			refs = append(refs, list...)
		}

		grants = r.referenceGrants(t)

		namespaces := []string{}
		for ns := range labGrantNames(grants) {
			namespaces = append(namespaces, ns)
		}
		sort.Strings(namespaces)

		want := []string{}
		for _, app := range apps {
			want = append(want, r.p.AppNamespace(app))
		}
		sort.Strings(want)

		return labSameNames(r.refNames(refs), labGrantNames(grants)) && slices.Equal(want, namespaces), fmt.Sprintf("Gateway refs %v, grants %v", refs, grants)
	})

	for i := range grants {
		g := &grants[i]
		labStepLog(t, "reference grants %s: %s/%s label %s=%s from %v to %v", when, g.namespace, g.name, routerGatewayLabel, g.label, g.from, g.to)
		require.Equal(t, []string{"gateway.networking.k8s.io/Gateway/" + r.p.Namespace}, g.from, g.name)
		require.Equal(t, routerGatewayPublic, g.label, g.name)
	}

	labStepLog(t, "reference grants %s: namespaces %v match the Gateway certificate refs %v outside %s (%s)", when, apps, refs, r.p.Namespace, time.Since(start).Round(100*time.Millisecond))

	return grants
}

func (r *labRack) sharedCertificateLabel(t *testing.T, extra map[string][]byte) func(*x509.Certificate) string {
	t.Helper()

	labels := map[string]string{
		string(labLeaf(r.wildcardPEM).Raw):           "wildcard",
		string(labLeaf(r.defaultCertificate(t)).Raw): "default",
	}

	for name, pem := range extra {
		labels[string(labLeaf(pem).Raw)] = name
	}

	return func(c *x509.Certificate) string {
		if name, ok := labels[string(c.Raw)]; ok {
			return name
		}
		return labLeafString(c)
	}
}

func (r *labRack) checkShared(t *testing.T, plan gatewayPlan) {
	hosts := r.sharedHosts(t)

	shared := slices.Sorted(maps.Keys(plan.Shared))
	labStepLog(t, "shared: plan shared hostnames %v, Gateway certificates %v", shared, plan.Certificates)

	want := []string{}
	for i := range hosts {
		want = append(want, routerGatewayPublic+"/"+hosts[i].host)
	}
	sort.Strings(want)
	require.Equal(t, want, shared)

	wildcard := r.p.Namespace + "/" + r.wildcard
	planRefs := []string{r.p.AppNamespace("app02") + "/cert-web-domains", r.p.AppNamespace("app20") + "/cert-web-domains", wildcard}

	got := []string{}
	for _, ref := range plan.Certificates[routerGatewayPublic] {
		got = append(got, ref.Namespace+"/"+ref.Name)
	}
	require.Equal(t, planRefs, got)
	require.Empty(t, plan.Certificates[routerGatewayInternal])

	var refs []string
	var gw *unstructured.Unstructured

	labEventually(t, time.Minute, time.Second, "Gateway "+routerGatewayPublic+" names the shared certificates", func() (bool, string) {
		refs, gw = r.gatewayRefs(t, routerGatewayPublic)
		_, _, resolved := labGatewayListener(gw, "https")
		return slices.Equal(refs, slices.Concat([]string{r.p.Namespace + "/" + routerDefaultCertSecret}, planRefs)) && resolved, fmt.Sprintf("refs %v, https ResolvedRefs at generation %d: %t", refs, gw.GetGeneration(), resolved)
	})

	conditions, overlapping, _ := labGatewayListener(gw, "https")
	labStepLog(t, "shared: Gateway %s generation %d https certificateRefs %v; listener conditions %v; OverlappingTLSConfig %q", routerGatewayPublic, gw.GetGeneration(), refs, conditions, overlapping)

	wild := 0
	for _, ref := range refs {
		if ref == wildcard {
			wild++
		}
	}
	require.Equal(t, 1, wild, "certificateRefs naming the wildcard %s: %v", wildcard, refs)
	require.Empty(t, labOverlappingCertificates(overlapping), "OverlappingCertificates on the Gateway https listener")

	internal, _ := r.gatewayRefs(t, routerGatewayInternal)
	labStepLog(t, "shared: Gateway %s https certificateRefs %v", routerGatewayInternal, internal)
	require.Equal(t, []string{r.p.Namespace + "/" + routerDefaultCertSecret}, internal)

	for i := range hosts {
		h := &hosts[i]
		ns := r.p.AppNamespace(h.app)

		_, err := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, h.host))
		require.True(t, ae.IsNotFound(err), "ListenerSet for %s: %v", h.host, err)

		route := r.route(t, ns, "web-https")
		hostnames, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
		labStepLog(t, "shared %s: %s %s/%s parents %v hostnames %v accepted %t, no ListenerSet", h.host, route.GetKind(), ns, route.GetName(), labParents(route), hostnames, r.routeAccepted(route))

		require.Contains(t, labParents(route), "Gateway/"+routerGatewayPublic+"/https", h.host)
		require.Contains(t, hostnames, h.host)
		require.True(t, r.routeAccepted(route), h.host)
		require.Equal(t, h.grpc, route.GetKind() == "GRPCRoute", h.host)
	}

	sr := r.status(t)
	for _, app := range []string{"app02", "app18", "app19", "app20"} {
		require.Empty(t, labLinesFor(sr, app+"/"), labStatusString(sr))
	}
	for _, l := range slices.Concat(sr.Warnings, sr.Blocked) {
		require.NotContains(t, l, "served over HTTP/1.1", labStatusString(sr))
	}
	require.Empty(t, sr.Blocked, labStatusString(sr))
	labStepLog(t, "shared: no status line for app02, app18, app19, app20, no served over HTTP/1.1 line, no blocked line")

	r.checkGrants(t, "after translate", "app02", "app20")

	for _, v := range r.vias() {
		for i := range hosts {
			h := &hosts[i]

			var res labH2Result

			labEventually(t, 30*time.Second, time.Second, v.router+" HTTP/2 to "+h.host, func() (bool, string) {
				res = labH2Check(v.https, h.host, h.grpc)
				return res.ok(v.router, h.grpc) && res.Leaf != nil && bytes.Equal(res.Leaf.Raw, labLeaf(h.cert).Raw), res.String()
			})

			labStepLog(t, "shared %s https://%s/ SNI %s: %s", v.router, h.host, h.host, res.String())

			if h.grpc {
				g := labGRPCHealth(v.https, h.host)
				labStepLog(t, "shared %s grpc health %s: %s", v.router, h.host, g)
				require.True(t, g.serving(), "%s %s: %s", v.router, h.host, g)
			}
		}
	}

	def := r.defaultCertificate(t)
	name := func(q *labTLSResult) string {
		switch {
		case q.presents(def):
			return "router-default-cert"
		case q.Leaf != nil && q.Leaf.Subject.CommonName == labNginxFakeCertificate:
			return "nginx fake certificate"
		case q.presents(r.wildcardPEM):
			return "wildcard"
		}
		return labLeafString(q.Leaf)
	}

	for _, v := range r.vias() {
		for _, app := range []string{"app18", "app19"} {
			q := labTLSGet(v.https, r.apps[app], r.apps[app], "/")
			labStepLog(t, "shared %s uncovered rack host %s: status %d router %s certificate %s err %q", v.router, r.apps[app], q.Status, requestRouter([]byte(q.Body)), name(&q), q.Err)
		}

		for _, host := range []string{labWildHTTP, labWildExact, "a.app02.lab.test", r.apps["app01"]} {
			q := labTLSGet(v.https, "", host, "/")
			labStepLog(t, "shared %s no SNI, Host %s: status %d router %s certificate %s err %q", v.router, host, q.Status, requestRouter([]byte(q.Body)), name(&q), q.Err)
		}
	}
}

func (r *labRack) route(t *testing.T, namespace, name string) *unstructured.Unstructured {
	t.Helper()

	u, err := r.routeObject(namespace, name)
	require.NoError(t, err, "%s/%s", namespace, name)

	return u
}

func (r *labRack) routeObject(namespace, name string) (*unstructured.Unstructured, error) {
	u, err := r.object("HTTPRoute", namespace, name)
	if ae.IsNotFound(err) {
		u, err = r.object("GRPCRoute", namespace, name)
	}

	return u, err
}

func (r *labRack) requireSharedClean(t *testing.T, when string) {
	t.Helper()

	sr := r.status(t)

	for _, app := range []string{"app02", "app18", "app19", "app20"} {
		require.Empty(t, labLinesFor(sr, app+"/"), "%s: %s", when, labStatusString(sr))
	}
	for _, l := range slices.Concat(sr.Warnings, sr.Blocked) {
		require.NotContains(t, l, "served over HTTP/1.1", "%s: %s", when, labStatusString(sr))
	}

	refs, _ := r.gatewayRefs(t, routerGatewayPublic)
	require.Contains(t, refs, r.p.Namespace+"/"+r.wildcard, when)

	labStepLog(t, "shared certificates %s: Gateway %s certificateRefs %v; no status line for app02, app18, app19, app20", when, routerGatewayPublic, refs)
}

func (r *labRack) checkSharedAfterSwitch(t *testing.T) {
	addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))
	hosts := r.sharedHosts(t)

	for i := range hosts {
		h := &hosts[i]

		res := labH2Check(addr, h.host, h.grpc)
		labStepLog(t, "shared after the switch via %s https://%s/: %s", addr, h.host, res.String())

		require.True(t, res.ok(routerTypeEnvoy, h.grpc), "%s: %s", h.host, res.String())
		require.NotNil(t, res.Leaf, h.host)
		require.Equal(t, labLeaf(h.cert).Raw, res.Leaf.Raw, h.host)
	}
}

type labWrite struct {
	At     time.Duration
	RV     int64
	Type   string
	Kind   string
	Key    string
	Detail []string
}

func (w *labWrite) String() string {
	return fmt.Sprintf("+%.3fs rv %d %s %s %s %v", w.At.Seconds(), w.RV, w.Type, w.Kind, w.Key, w.Detail)
}

func labWriteDetail(kind string, u *unstructured.Unstructured) []string {
	switch kind {
	case "HTTPRoute", "GRPCRoute":
		return labParents(u)
	case "Gateway":
		return labGatewayRefsOf(u)
	case "ListenerSet":
		hosts := []string{}
		for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
			hosts = append(hosts, fmt.Sprint(l["hostname"]))
		}
		return hosts
	case "ReferenceGrant":
		names := []string{}
		for _, to := range routerNestedMaps(u.Object, "spec", "to") {
			names = append(names, fmt.Sprint(to["name"]))
		}
		return names
	}

	return nil
}

func (r *labRack) recordWrites(t *testing.T, t0 time.Time, namespaces []string) func() []labWrite {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())

	var mu sync.Mutex
	var wg sync.WaitGroup

	out := []labWrite{}
	watchers := []watch.Interface{}

	for _, kind := range []string{"ReferenceGrant", "Gateway", "ListenerSet", "HTTPRoute", "GRPCRoute"} {
		ri := r.dyn.Resource(routerGatewayGVRs[kind])

		list, err := ri.List(ctx, am.ListOptions{LabelSelector: routerGatewayLabel})
		require.NoError(t, err, kind)

		generations := map[string]int64{}
		for i := range list.Items {
			generations[list.Items[i].GetNamespace()+"/"+list.Items[i].GetName()] = list.Items[i].GetGeneration()
		}

		w, err := ri.Watch(ctx, am.ListOptions{LabelSelector: routerGatewayLabel, ResourceVersion: list.GetResourceVersion()})
		require.NoError(t, err, kind)

		watchers = append(watchers, w)
		wg.Add(1)

		go func() {
			defer wg.Done()

			for ev := range w.ResultChan() {
				u, ok := ev.Object.(*unstructured.Unstructured)
				if !ok || !slices.Contains(namespaces, u.GetNamespace()) {
					continue
				}

				key := u.GetNamespace() + "/" + u.GetName()
				if ev.Type == watch.Modified && generations[key] == u.GetGeneration() {
					continue
				}
				generations[key] = u.GetGeneration()

				rv, _ := strconv.ParseInt(u.GetResourceVersion(), 10, 64)

				mu.Lock()
				out = append(out, labWrite{At: time.Since(t0), RV: rv, Type: string(ev.Type), Kind: kind, Key: key, Detail: labWriteDetail(kind, u)})
				mu.Unlock()
			}
		}()
	}

	var once sync.Once
	var res []labWrite

	stop := func() []labWrite {
		once.Do(func() {
			cancel()
			for _, w := range watchers {
				w.Stop()
			}
			wg.Wait()

			mu.Lock()
			res = slices.Clone(out)
			mu.Unlock()

			sort.SliceStable(res, func(i, j int) bool { return res[i].RV < res[j].RV })
		})

		return res
	}

	t.Cleanup(func() { stop() })

	return stop
}

func labWriteIndex(writes []labWrite, from time.Duration, match func(w *labWrite) bool) int {
	for i := range writes {
		if writes[i].At >= from && match(&writes[i]) {
			return i
		}
	}

	return -1
}

type labMover struct {
	app, host, label string
	grpc             bool
	cert             []byte
	ref              string
}

func (m *labMover) listenerSet() string {
	return listenerSetName(routerGatewayPublic, m.host)
}

func (r *labRack) moved(t *testing.T, movers []labMover, shared bool, refs []string) (bool, string) {
	t.Helper()

	gw, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	if err != nil {
		return false, err.Error()
	}

	got := labGatewayRefsOf(gw)
	_, overlapping, resolved := labGatewayListener(gw, "https")
	states := []string{fmt.Sprintf("Gateway refs %v resolved %t overlapping %q", got, resolved, overlapping)}
	ok := slices.Equal(got, refs) && resolved

	for i := range movers {
		m := &movers[i]
		ns := r.p.AppNamespace(m.app)

		ls, lerr := r.object("ListenerSet", ns, m.listenerSet())
		route, rerr := r.routeObject(ns, "web-https")
		if rerr != nil {
			return false, rerr.Error()
		}

		parents := labParents(route)
		want := []string{"Gateway/" + routerGatewayPublic + "/https"}

		if shared {
			ok = ok && ae.IsNotFound(lerr)
		} else {
			want = []string{"ListenerSet/" + m.listenerSet() + "/https"}
			programmed := []string{}
			if lerr == nil {
				_, _, programmed = labListenerConditions(ls)
			}
			ok = ok && lerr == nil && slices.Equal(programmed, []string{"True"})
		}

		ok = ok && slices.Equal(parents, want) && r.routeAccepted(route)
		states = append(states, fmt.Sprintf("%s: ListenerSet %v, route parents %v accepted %t", m.host, lerr, parents, r.routeAccepted(route)))
	}

	return ok, strings.Join(states, "; ")
}

func (r *labRack) checkSharedMove(t *testing.T) {
	envoy := r.envoyVia()
	app08, app14 := r.p.AppNamespace("app08"), r.p.AppNamespace("app14")

	movers := []labMover{
		{"app14", r.apps["app14"], "web.app14", false, r.secretCert(t, app14, "cert-web"), app14 + "/cert-web"},
		{"app08", r.apps["app08"], "web.app08", true, r.secretCert(t, app08, "cert-web"), app08 + "/cert-web"},
	}

	before, _ := r.gatewayRefs(t, routerGatewayPublic)
	into := slices.Concat(before[1:], []string{app08 + "/cert-web", app14 + "/" + labMoveCert, app14 + "/cert-web"})
	sort.Strings(into)
	into = slices.Concat(before[:1], into)

	labEventually(t, time.Minute, time.Second, "moving hostnames on their ListenerSets", func() (bool, string) {
		return r.moved(t, movers, false, before)
	})

	extra := map[string][]byte{}
	for i := range movers {
		extra[movers[i].label] = movers[i].cert
	}
	label := r.sharedCertificateLabel(t, extra)

	hosts := []labConnHost{
		{Label: "web.app14", Host: r.apps["app14"]},
		{Label: "web.app08", Host: r.apps["app08"], GRPC: true},
		{Label: "a.wild", Host: labWildHTTP},
		{Label: "g.wild", Host: labWildGRPC, GRPC: true},
	}
	wants := map[string]string{"web.app14": "web.app14", "web.app08": "web.app08", "a.wild": "wildcard", "g.wild": "wildcard"}

	trigger := labMoveIngress + ".app14." + r.p.Domain

	l := startLabConnLoad(t, envoy.https, routerTypeEnvoy, hosts, label)
	writes := r.recordWrites(t, l.t0, []string{r.p.Namespace, app08, app14})
	_, stopMirror := startLabLoad(t, r.envoy, 200)

	time.Sleep(5 * time.Second)

	in := l.since()
	r.createPathIngress(t, app14, labMoveIngress, trigger, "/", "web", 8080, labMoveCert)

	labEventually(t, time.Minute, 100*time.Millisecond, "both hostnames on the Gateway https listener", func() (bool, string) {
		return r.moved(t, movers, true, into)
	})

	inDone := l.since()
	labStepLog(t, "shared move: Ingress %s/%s for %s created at +%.3fs; web.app14 and web.app08 on the Gateway https listener, Gateway refs %v, %s later", app14, labMoveIngress, trigger, in.Seconds(), into, (inDone - in).Round(100*time.Millisecond))

	gw, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	require.NoError(t, err)
	conditions, overlapping, _ := labGatewayListener(gw, "https")
	labStepLog(t, "shared move: in the shared set: Gateway https listener conditions %v, OverlappingTLSConfig %q", conditions, overlapping)
	require.Empty(t, labOverlappingCertificates(overlapping))

	r.checkGrants(t, "after the move into the shared set", "app02", "app08", "app14", "app20")

	labPokeAt(l, inDone+5*time.Second, inDone+10*time.Second)
	time.Sleep(time.Until(l.t0.Add(inDone + 15*time.Second)))

	kept := slices.DeleteFunc(slices.Clone(into), func(ref string) bool { return ref == app14+"/"+labMoveCert })

	_, gw = r.gatewayRefs(t, routerGatewayPublic)
	generation := gw.GetGeneration()

	out := l.since()
	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(app14).Delete(r.ctx(), labMoveIngress, am.DeleteOptions{}))

	labEventually(t, time.Minute, 100*time.Millisecond, "both hostnames kept on the Gateway https listener", func() (bool, string) {
		return r.moved(t, movers, true, kept)
	})

	outDone := l.since()
	labStepLog(t, "shared move: Ingress %s/%s deleted at +%.3fs; both hostnames still on the Gateway https listener, Gateway refs %v, %s later", app14, labMoveIngress, out.Seconds(), kept, (outDone - out).Round(100*time.Millisecond))

	labPokeAt(l, outDone+5*time.Second, outDone+15*time.Second)
	time.Sleep(time.Until(l.t0.Add(outDone + 17*time.Second)))

	events := l.stop()
	mirror := stopMirror()

	_, gw = r.gatewayRefs(t, routerGatewayPublic)
	labStepLog(t, "shared move: Gateway %s generation %d before the delete, %d after", routerGatewayPublic, generation, gw.GetGeneration())

	for _, m := range movers {
		_, err := r.object("ListenerSet", r.p.AppNamespace(m.app), m.listenerSet())
		require.True(t, ae.IsNotFound(err), "ListenerSet for %s after the delete: %v", m.host, err)
	}

	r.checkGrants(t, "after the Ingress that made the certificates shared is deleted", "app02", "app08", "app14", "app20")

	ws := writes()

	writeLabConnCSV(t, "shared_move", events)
	writeLabCSV(t, "shared_move_mirror", mirror)

	for i := range ws {
		labStepLog(t, "shared move write %s", ws[i].String())
	}

	r.checkMoveOrder(t, ws, movers, in, out)

	labStepLog(t, "shared move mirror load %s", mirror.Summary())
	require.Empty(t, mirror.Failed(), mirror.Summary())

	for i := range hosts {
		h := &hosts[i]
		want := wants[h.Label]

		windows := []struct {
			name     string
			from, to time.Duration
		}{{"before", 0, in}, {"into", in, out}, {"after the delete", out, time.Hour}}

		for _, w := range windows {
			s := labConnAnalyze(events, h.Label, w.from, w.to, want)
			labStepLog(t, "shared move %s %s", w.name, s.String())

			require.Positive(t, s.Sent, "%s %s", w.name, h.Label)
			require.Empty(t, s.Failed, "%s %s", w.name, s.String())
			require.Empty(t, s.Wrong, "%s %s", w.name, s.String())
			require.Empty(t, s.NotH2, "%s %s", w.name, s.String())
			if w.from > 0 {
				require.Positive(t, s.Idle, "%s: no idle connection used: %s", w.name, s.String())
			}
		}
	}

	require.Equal(t, generation+1, gw.GetGeneration(), "Gateway generation across the delete")

	labStepLog(t, "shared move: 0 failed requests on every hostname, into the shared set and after the Ingress that made the certificates shared was deleted")
}

func (r *labRack) checkMoveOrder(t *testing.T, ws []labWrite, movers []labMover, in, out time.Duration) {
	t.Helper()

	gatewayKey := r.p.Namespace + "/" + routerGatewayPublic
	gatewayParent := "Gateway/" + routerGatewayPublic + "/https"

	after := []string{}
	for i := range ws {
		if ws[i].At >= out && ws[i].Kind == "Gateway" && ws[i].Key == gatewayKey {
			after = append(after, ws[i].String())
		}
	}
	require.Len(t, after, 1, "Gateway writes after the delete: %v", after)

	for i := range movers {
		m := &movers[i]
		ns := r.p.AppNamespace(m.app)
		routeKey := ns + "/web-https"
		lsKey := ns + "/" + m.listenerSet()
		lsParent := "ListenerSet/" + m.listenerSet() + "/https"

		route := func(parents ...string) func(w *labWrite) bool {
			return func(w *labWrite) bool {
				return (w.Kind == "HTTPRoute" || w.Kind == "GRPCRoute") && w.Key == routeKey && w.Type == string(watch.Modified) && slices.Equal(w.Detail, parents)
			}
		}
		union := func(w *labWrite) bool {
			return (w.Kind == "HTTPRoute" || w.Kind == "GRPCRoute") && w.Key == routeKey && w.Type == string(watch.Modified) && len(w.Detail) == 2 && slices.Contains(w.Detail, gatewayParent) && slices.Contains(w.Detail, lsParent)
		}
		listenerSet := func(typ watch.EventType) func(w *labWrite) bool {
			return func(w *labWrite) bool { return w.Kind == "ListenerSet" && w.Key == lsKey && w.Type == string(typ) }
		}
		gateway := func(named bool) func(w *labWrite) bool {
			return func(w *labWrite) bool {
				return w.Kind == "Gateway" && w.Key == gatewayKey && slices.Contains(w.Detail, m.ref) == named
			}
		}
		grant := func(typ watch.EventType) func(w *labWrite) bool {
			return func(w *labWrite) bool {
				return w.Kind == "ReferenceGrant" && strings.HasPrefix(w.Key, ns+"/") && w.Type == string(typ)
			}
		}

		steps := []struct {
			name  string
			from  time.Duration
			match func(w *labWrite) bool
		}{
			{"into: grant created", in, grant(watch.Added)},
			{"into: route with both parents", in, union},
			{"into: ListenerSet deleted", in, listenerSet(watch.Deleted)},
			{"into: Gateway names the certificate", in, gateway(true)},
			{"into: route on the Gateway only", in, route(gatewayParent)},
		}

		order := []string{}
		last := -1

		for _, s := range steps {
			at := labWriteIndex(ws, s.from, s.match)
			if at >= 0 {
				order = append(order, fmt.Sprintf("%s at rv %d (+%.3fs)", s.name, ws[at].RV, ws[at].At.Seconds()))
			} else {
				order = append(order, s.name+" not seen")
			}

			require.GreaterOrEqual(t, at, 0, "%s: %s; order %v", m.host, s.name, order)
			require.Greater(t, at, last, "%s: %s out of order; order %v", m.host, s.name, order)

			last = at
		}

		labStepLog(t, "shared move write order %s: %s", m.host, strings.Join(order, ", "))

		moveRef := r.p.AppNamespace("app14") + "/" + labMoveCert
		dropped := labWriteIndex(ws, out, func(w *labWrite) bool {
			return w.Kind == "Gateway" && w.Key == gatewayKey && !slices.Contains(w.Detail, moveRef) && slices.Contains(w.Detail, m.ref)
		})
		require.GreaterOrEqual(t, dropped, 0, "%s: no Gateway write after the delete drops %s and keeps %s", m.host, moveRef, m.ref)

		touched := labWriteIndex(ws, out, func(w *labWrite) bool {
			return (w.Kind == "ListenerSet" && w.Key == lsKey) || ((w.Kind == "HTTPRoute" || w.Kind == "GRPCRoute") && w.Key == routeKey) || (w.Kind == "ReferenceGrant" && strings.HasPrefix(w.Key, ns+"/") && w.Type == string(watch.Deleted))
		})
		if touched >= 0 {
			require.Failf(t, "write after the delete", "%s: %s", m.host, ws[touched].String())
		}

		labStepLog(t, "shared move after the delete %s: Gateway drops %s and keeps %s at rv %d (+%.3fs); no ListenerSet, route or grant delete for %s", m.host, moveRef, m.ref, ws[dropped].RV, ws[dropped].At.Seconds(), m.host)
	}
}

func (r *labRack) checkSharedReplace(t *testing.T) {
	envoy := r.envoyVia()
	ns := r.p.AppNamespace("app02")
	secrets := r.p.Cluster.CoreV1().Secrets(ns)

	cur, err := secrets.Get(r.ctx(), "cert-web-domains", am.GetOptions{})
	require.NoError(t, err)

	old := cur.Data[corev1.TLSCertKey]

	cert, key, err := labCertificate("a.app02.lab.test", "b.app02.lab.test")
	require.NoError(t, err)

	label := r.sharedCertificateLabel(t, map[string][]byte{"old": old, "new": cert})

	hosts := []labConnHost{
		{Label: "a.app02", Host: "a.app02.lab.test"},
		{Label: "b.app02", Host: "b.app02.lab.test"},
		{Label: "g.wild", Host: labWildGRPC, GRPC: true},
	}

	refs, gw := r.gatewayRefs(t, routerGatewayPublic)
	generation := gw.GetGeneration()

	l := startLabConnLoad(t, envoy.https, routerTypeEnvoy, hosts, label)
	writes := r.recordWrites(t, l.t0, []string{r.p.Namespace, ns})
	_, stopMirror := startLabLoad(t, r.envoy, 200)

	time.Sleep(5 * time.Second)

	at := l.since()
	cur.Data = map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key}
	_, err = secrets.Update(r.ctx(), cur, am.UpdateOptions{})
	require.NoError(t, err)

	labStepLog(t, "shared replace: %s/cert-web-domains replaced in place at +%.3fs, %s to %s", ns, at.Seconds(), labLeafString(labLeaf(old)), labLeafString(labLeaf(cert)))

	time.Sleep(20 * time.Second)

	events := l.stop()
	mirror := stopMirror()
	ws := writes()

	writeLabConnCSV(t, "shared_replace", events)
	writeLabCSV(t, "shared_replace_mirror", mirror)

	for i := range ws {
		labStepLog(t, "shared replace write %s", ws[i].String())
		require.NotEqual(t, "Gateway", ws[i].Kind, ws[i].String())
		require.NotEqual(t, "ReferenceGrant", ws[i].Kind, ws[i].String())
	}

	after, gw := r.gatewayRefs(t, routerGatewayPublic)
	labStepLog(t, "shared replace: Gateway %s generation %d before, %d after; certificateRefs %v before, %v after", routerGatewayPublic, generation, gw.GetGeneration(), refs, after)
	require.Equal(t, refs, after)

	labStepLog(t, "shared replace mirror load %s", mirror.Summary())
	require.Empty(t, mirror.Failed(), mirror.Summary())

	for i := range hosts {
		h := &hosts[i]

		want := []string{"old", "new"}
		if h.GRPC {
			want = []string{"wildcard"}
		}

		before := labConnAnalyze(events, h.Label, 0, at, want...)
		post := labConnAnalyze(events, h.Label, at, time.Hour, want...)
		labStepLog(t, "shared replace before %s", before.String())
		labStepLog(t, "shared replace after %s", post.String())

		for _, s := range []*labConnStats{&before, &post} {
			require.Empty(t, s.Failed, s.String())
			require.Empty(t, s.Wrong, s.String())
			require.Empty(t, s.NotH2, s.String())
		}

		if h.GRPC {
			continue
		}

		require.Zero(t, before.Certs["new"], before.String())

		first, ok := post.First["new"]
		require.True(t, ok, "no new connection to %s presented the new leaf: %s", h.Label, post.String())
		require.Less(t, first-at, 30*time.Second, post.String())

		lastOld, seen := post.Last["old"]
		if seen {
			require.Less(t, lastOld, first+5*time.Second, post.String())
		}

		labStepLog(t, "shared replace %s: first new connection with the new leaf %.3fs after the update, last with the old leaf %.3fs after it (seen %t); new connections of the long-lived clients after the update h1 %d h2 %d", h.Label, (first - at).Seconds(), (lastOld - at).Seconds(), seen, post.Conns["h1"], post.Conns["h2"])
	}

	nginx := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))

	for _, host := range []string{"a.app02.lab.test", "b.app02.lab.test"} {
		var q labTLSResult

		labEventually(t, time.Minute, time.Second, "nginx presents the new leaf for "+host, func() (bool, string) {
			q = labTLSGet(nginx, host, host, "/")
			return q.Err == "" && q.Status == 200 && q.presents(cert), q.String()
		})

		labStepLog(t, "shared replace nginx %s: %s", host, q.String())
	}
}

func (r *labRack) requireCacheSynced(t *testing.T) {
	t.Helper()

	messages := r.statusMessages()
	labStepLog(t, "router-status messages so far: %v", messages)

	for _, m := range messages {
		require.NotContains(t, m, "waiting for the cluster cache")
	}
}

func labAPIBackend(status int, body string) string {
	switch {
	case strings.Contains(body, `"gitVersion"`):
		return fmt.Sprintf("kubernetes stand-in (%d)", status)
	case strings.Contains(body, "404 page not found"):
		return fmt.Sprintf("kubernetes stand-in (%d, %s)", status, strings.TrimSpace(body))
	case strings.Contains(body, `"headers"`) && strings.Contains(body, `"uri"`):
		return fmt.Sprintf("api stand-in (%d)", status)
	}

	if len(body) > 80 {
		body = body[:80]
	}

	return fmt.Sprintf("other (%d, %q)", status, body)
}

func (r *labRack) apiRoutes(t *testing.T, addr string) map[string]string {
	t.Helper()

	out := map[string]string{}

	for _, path := range []string{"/kubernetes/version", "/check", "/apps", "/KUBERNETES/version", "/Kubernetes/version"} {
		status, body, err := labRequestVia(addr, "api."+r.p.Domain, "https", path)
		require.NoError(t, err, path)
		out[path] = labAPIBackend(status, body)
	}

	return out
}

func (r *labRack) checkAPIRoutes(t *testing.T, router, addr string) {
	t.Helper()

	got := r.apiRoutes(t, addr)

	paths := make([]string, 0, len(got))
	for p := range got {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		labStepLog(t, "api host on %s via %s: %s -> %s", router, addr, p, got[p])
	}

	require.Equal(t, "kubernetes stand-in (200)", got["/kubernetes/version"], router)
	require.Equal(t, "api stand-in (200)", got["/check"], router)
	require.Equal(t, "api stand-in (200)", got["/apps"], router)

	if r.upperCase == nil {
		r.upperCase = map[string]map[string]string{}
	}
	r.upperCase[router] = map[string]string{"/KUBERNETES/version": got["/KUBERNETES/version"], "/Kubernetes/version": got["/Kubernetes/version"]}

	if nginx, ok := r.upperCase["nginx"]; ok && router != "nginx" {
		require.Equal(t, nginx, r.upperCase[router], "upper case /kubernetes/ prefix: nginx %v, %s %v", nginx, router, r.upperCase[router])
	}
}

func (r *labRack) checkInformerWake(t *testing.T) {
	ns := r.p.AppNamespace("app03")
	class := "nginx"
	prefix := networkingv1.PathTypePrefix

	latencies := []time.Duration{}

	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("late-%d", i)

		ing := &networkingv1.Ingress{
			ObjectMeta: am.ObjectMeta{Name: name, Namespace: ns},
			Spec: networkingv1.IngressSpec{
				IngressClassName: &class,
				Rules: []networkingv1.IngressRule{{
					Host: name + ".app03." + r.p.Domain,
					IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
						Path:     "/",
						PathType: &prefix,
						Backend:  networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "web", Port: networkingv1.ServiceBackendPort{Number: 8080}}},
					}}}},
				}},
			},
		}

		created := time.Now()
		_, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Create(r.ctx(), ing, am.CreateOptions{})
		require.NoError(t, err)

		route := name + "-http"

		labEventually(t, 30*time.Second, 100*time.Millisecond, "route "+route, func() (bool, string) {
			_, err := r.object("HTTPRoute", ns, route)
			return err == nil, fmt.Sprint(err)
		})

		latencies = append(latencies, time.Since(created).Round(10*time.Millisecond))

		time.Sleep(2700 * time.Millisecond)
	}

	labStepLog(t, "new ingress to route latencies %v", latencies)

	for _, l := range latencies {
		require.Less(t, l, 4500*time.Millisecond, "route latency %v: a pass waited for the tick instead of the informer event", latencies)
	}

	for i := 1; i <= 5; i++ {
		require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), fmt.Sprintf("late-%d", i), am.DeleteOptions{}))
	}

	labEventually(t, time.Minute, time.Second, "late routes removed", func() (bool, string) {
		for i := 1; i <= 5; i++ {
			for _, suffix := range []string{"-http", "-https"} {
				if _, err := r.object("HTTPRoute", ns, fmt.Sprintf("late-%d%s", i, suffix)); !ae.IsNotFound(err) {
					return false, fmt.Sprintf("late-%d%s: %v", i, suffix, err)
				}
			}
		}
		return true, ""
	})
}

func (r *labRack) stepSwitchUnderLoad(t *testing.T) {
	r.raiseNginx(t)

	t0, stop := startLabLoad(t, r.targets, 200)

	time.Sleep(10 * time.Second)
	r.requireDefaultCertificateLines(t, "before migration=auto")
	r.requireSharedClean(t, "before migration=auto")
	r.setParams(t, "migration", routerMigrationAuto)

	at := r.waitServing(t, labAll(routerTypeEnvoy), 3*time.Minute)
	labStepLog(t, "switched %s after the parameter change", at.Sub(t0)-10*time.Second)
	r.requireDefaultCertificateLines(t, "at the switch")
	r.requireSharedClean(t, "at the switch")

	r.checkProxyMin(t, "at the switch")

	time.Sleep(time.Until(at.Add(30 * time.Second)))

	r.checkProxyMin(t, "at the end of the load window")

	res := stop()
	writeLabCSV(t, "switch_under_load", res)
	labStepLog(t, "switch_under_load %s", res.Summary())
	labStepLog(t, "switch_under_load %s", res.TargetSummary("http", r.apps["app05"]))

	share := res.RouterShare(at.Sub(t0) + 2*time.Second)
	labStepLog(t, "switch_under_load router share after switch+2s %v", share)

	require.Empty(t, res.Failed(), res.Summary())
	require.GreaterOrEqual(t, share[routerTypeEnvoy], 0.99, "%v", share)
	require.Equal(t, r.nodePorts, r.routerNodePorts(t))

	sr := r.status(t)
	require.NotNil(t, sr)
	require.Equal(t, routerTypeEnvoy, sr.Type, labStatusString(sr))

	for _, name := range []string{"public", "internal"} {
		g := labGateway(sr, name)
		require.NotNil(t, g, labStatusString(sr))
		require.Equal(t, routerTypeEnvoy, g.Serving, labStatusString(sr))
	}

	labStepLog(t, "status %s", labStatusString(sr))

	r.checkLiveRequest(t, routerGatewayPublic, t0)
	r.checkLiveRequest(t, routerGatewayInternal, t0)

	router := r.nodePorts["router"]
	r.checkAPIRoutes(t, "envoy-router", fmt.Sprintf("%s:%d", r.nodes[0], router[1]))

	r.checkCertificateAfterSwitch(t)
	r.checkDefaultCertificatesAfterSwitch(t)
	r.checkSharedAfterSwitch(t)
}

func (r *labRack) checkLiveRequest(t *testing.T, gateway string, since time.Time) {
	t.Helper()

	if !r.inCluster {
		return
	}

	host, status := "api."+r.p.Domain, "200"
	if gateway == routerGatewayInternal {
		host, status = routerGatewayInternalProbe, "404"
	}

	src := r.logSource(routerTypeEnvoy, gateway)

	labEventually(t, time.Minute, 2*time.Second, "live request from "+r.podIP+" in the access log of "+gateway, func() (bool, string) {
		statuses := labLiveRequests(r.podLogs(t, src.selector, src.container), host, r.podIP, since)
		if len(statuses) == 0 {
			return false, "no line for https://" + host + "/check"
		}

		labStepLog(t, "live request %s: https://%s/check from the pod address %s, statuses %v", gateway, host, r.podIP, statuses)
		require.Contains(t, statuses, status, gateway)

		return true, ""
	})
}

func (r *labRack) requireDefaultCertificateLines(t *testing.T, when string) {
	t.Helper()

	sr := r.status(t)

	for _, c := range r.defaultCertificateCases(t) {
		_, err := r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace("app03")).Get(r.ctx(), c.secret, am.GetOptions{})
		require.NoError(t, err, "%s: %s", when, c.secret)
		require.Contains(t, sr.Warnings, c.status(), "%s: %s", when, labStatusString(sr))
	}

	require.Empty(t, sr.Blocked, "%s: %s", when, labStatusString(sr))
	labStepLog(t, "default certificate lines %s: blocked %q, warnings %q", when, sr.Blocked, sr.Warnings)
}

func (r *labRack) checkDefaultCertificatesAfterSwitch(t *testing.T) {
	addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))
	def := r.defaultCertificate(t)

	for _, c := range r.defaultCertificateCases(t) {
		q := labTLSGet(addr, c.host, c.host, "/")
		labStepLog(t, "default certificate after the switch %s via %s SNI %s: %s, router-default-cert %t", c.key(), addr, c.host, q, q.presents(def))

		require.Empty(t, q.Err, c.key())
		require.Equal(t, 200, q.Status, c.key())
		require.Equal(t, routerTypeEnvoy, requestRouter([]byte(q.Body)), c.key())
		require.True(t, q.presents(def), "%s: %s", c.key(), q)
	}
}

type labProxyMin struct {
	gateway                      string
	nginx, hpaMin, hpaMax, proxy int32
	envoyProxyMin                int64
}

func (m labProxyMin) String() string {
	return fmt.Sprintf("gateway %s: nginx replicas %d, EnvoyProxy minReplicas %d, HPA minReplicas %d maxReplicas %d, proxy replicas %d", m.gateway, m.nginx, m.envoyProxyMin, m.hpaMin, m.hpaMax, m.proxy)
}

func (r *labRack) proxyMins(t *testing.T) map[string]labProxyMin {
	t.Helper()

	ds, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	hpas, err := r.p.Cluster.AutoscalingV2().HorizontalPodAutoscalers(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	out := map[string]labProxyMin{}

	for _, gw := range routerGatewayGateways {
		m := labProxyMin{gateway: gw, nginx: -1, hpaMin: -1, hpaMax: -1, proxy: -1}

		for i := range ds.Items {
			if routerSelectorMatches(routerSelector(routerTypeNginx, gw), ds.Items[i].Spec.Template.Labels) {
				m.nginx = routerDeploymentReplicas(&ds.Items[i])
			}
		}

		ep, err := r.object("EnvoyProxy", r.p.Namespace, gw)
		require.NoError(t, err)
		m.envoyProxyMin, _, _ = unstructured.NestedInt64(ep.Object, "spec", "provider", "kubernetes", "envoyHpa", "minReplicas")

		if proxy := r.proxyDeployment(t, gw); proxy != nil {
			m.proxy = routerDeploymentReplicas(proxy)

			for i := range hpas.Items {
				h := &hpas.Items[i]
				if h.Spec.ScaleTargetRef.Name == proxy.Name && h.Spec.MinReplicas != nil {
					m.hpaMin, m.hpaMax = *h.Spec.MinReplicas, h.Spec.MaxReplicas
				}
			}
		}

		out[gw] = m
	}

	return out
}

func (r *labRack) raiseNginx(t *testing.T) {
	r.scaleDeployment(t, r.p.Namespace, "ingress-nginx", 2)
	r.setParams(t, "replicas_max", "2")
	start := time.Now()

	labEventually(t, 3*time.Minute, 2*time.Second, "nginx at 2 replicas and the public proxy minimum at 2", func() (bool, string) {
		d, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).Get(r.ctx(), "ingress-nginx", am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}

		public := r.proxyMins(t)[routerGatewayPublic]
		proxy := r.proxyDeployment(t, routerGatewayPublic)
		ready := int32(0)
		if proxy != nil {
			ready = proxy.Status.ReadyReplicas
		}

		ok := d.Status.ReadyReplicas == 2 && public.envoyProxyMin == 2 && public.hpaMin == 2 && ready == 2
		return ok, fmt.Sprintf("nginx ready %d; %s; proxy ready %d", d.Status.ReadyReplicas, public, ready)
	})

	labStepLog(t, "proxy minimum before the switch (%s after replicas_max=2 and nginx at 2):", time.Since(start).Round(time.Second))

	for _, gw := range routerGatewayGateways {
		labStepLog(t, "proxy minimum before the switch: %s", r.proxyMins(t)[gw])
	}
}

func (r *labRack) checkProxyMin(t *testing.T, when string) {
	t.Helper()

	for _, gw := range routerGatewayGateways {
		m := r.proxyMins(t)[gw]
		labStepLog(t, "proxy minimum %s: %s", when, m)

		require.Positive(t, m.nginx, m.String())
		require.GreaterOrEqual(t, m.envoyProxyMin, int64(m.nginx), m.String())
		require.GreaterOrEqual(t, m.hpaMin, m.nginx, m.String())
		require.GreaterOrEqual(t, m.proxy, m.nginx, m.String())

		if gw == routerGatewayPublic {
			require.Equal(t, int32(2), m.nginx, m.String())
		}
	}
}

func (r *labRack) checkCertificateAfterSwitch(t *testing.T) {
	app := "app10"
	host := r.apps[app]
	ns := r.p.AppNamespace(app)
	addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))

	source := r.appCertificate(t, app)

	q := labTLSGet(addr, host, host, "/")
	labStepLog(t, "certificate after the switch via %s SNI %s: %s, leaf equal to the fixture %t", addr, host, q, q.presents(source.Data[corev1.TLSCertKey]))

	require.Empty(t, q.Err)
	require.Equal(t, 200, q.Status)
	require.True(t, q.presents(source.Data[corev1.TLSCertKey]), q.String())
	require.Equal(t, routerTypeEnvoy, requestRouter([]byte(q.Body)))

	cert, replaced := r.rotateAppCertificate(t, app)
	start := time.Now()

	labEventually(t, 30*time.Second, 500*time.Millisecond, "envoy presents the replaced certificate of "+host+" on 8 connections in a row", func() (bool, string) {
		for i := range 8 {
			q = labTLSGet(addr, host, host, "/")
			if q.Err != "" || q.Status != 200 || !q.presents(cert) {
				return false, fmt.Sprintf("connection %d: %s", i, q)
			}
		}
		return true, ""
	})

	labStepLog(t, "certificate replaced in %s/%s: envoy presents the new leaf on 8 connections in a row %s after the update: %s", ns, labAppCertificate, time.Since(start).Round(100*time.Millisecond), q)

	cp := r.checkCopy(t, app, replaced)
	ls := listenerSetName(routerGatewayPublic, host)

	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), "web", am.DeleteOptions{}))
	deleted := time.Now()

	var lsGone, cpGone time.Duration

	labEventually(t, 2*time.Minute, time.Second, "ListenerSet and certificate copy removed", func() (bool, string) {
		_, lerr := r.object("ListenerSet", ns, ls)
		if ae.IsNotFound(lerr) && lsGone == 0 {
			lsGone = time.Since(deleted)
		}

		_, serr := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), cp.Name, am.GetOptions{})
		if ae.IsNotFound(serr) && cpGone == 0 {
			cpGone = time.Since(deleted)
		}

		return lsGone > 0 && cpGone > 0, fmt.Sprintf("ListenerSet: %v; copy: %v", lerr, serr)
	})

	labStepLog(t, "certificate: Ingress %s/web deleted, ListenerSet %s gone after %s, copy %s gone after %s", ns, ls, lsGone.Round(100*time.Millisecond), cp.Name, cpGone.Round(100*time.Millisecond))

	_, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), labAppCertificate, am.GetOptions{})
	require.NoError(t, err, "the app's own certificate Secret")
}

func (r *labRack) stepGoBack(t *testing.T) time.Time {
	router := r.nodePorts["router"]
	addr := fmt.Sprintf("%s:%d", r.nodes[0], router[1])

	snapshot, stopHeld := startLabHeld(t, addr, r.apps["app01"], 90*time.Second)

	time.Sleep(10 * time.Second)

	first := snapshot()
	labStepLog(t, "held after 10s: %s", first)
	require.Positive(t, first.H1.Routers[routerTypeEnvoy], first.String())
	require.Zero(t, first.H1.Routers[routerTypeNginx], first.String())

	t0, stopLoad := startLabLoad(t, r.targets, 200)

	time.Sleep(10 * time.Second)
	r.setParams(t, "type", routerTypeNginx)

	at := r.waitServing(t, labAll(routerTypeNginx), 90*time.Second)
	labStepLog(t, "back on nginx %s after the parameter change", at.Sub(t0)-10*time.Second)

	time.Sleep(time.Until(at.Add(60 * time.Second)))

	res := stopLoad()
	held := stopHeld()

	writeLabCSV(t, "go_back_held_connections", res)
	labStepLog(t, "go_back_held_connections %s", res.Summary())
	labStepLog(t, "go_back_held_connections %s", res.TargetSummary("http", r.apps["app05"]))
	labStepLog(t, "held %s", held)

	share := res.RouterShare(at.Sub(t0) + 2*time.Second)
	labStepLog(t, "go_back router share after switch+2s %v", share)

	require.Empty(t, res.Failed(), res.Summary())
	require.GreaterOrEqual(t, share[routerTypeNginx], 0.99, "%v", share)

	for _, s := range []labStream{held.H1, held.H2} {
		require.Zero(t, s.Errors, held.String())
		require.Equal(t, 1, s.Conns, held.String())
		require.Equal(t, map[string]int{routerTypeEnvoy: s.Requests}, s.Routers, held.String())
	}

	require.Zero(t, held.WS.Errors, held.String())
	require.Equal(t, held.WS.Sent, held.WS.Echoes, held.String())
	require.True(t, held.Download.Done, held.String())

	_, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	require.NoError(t, err)

	labStepLog(t, "status %s", labStatusString(r.status(t)))

	return at
}

func (r *labRack) stepHold(t *testing.T) {
	labEventually(t, 2*time.Minute, time.Second, "routes ready on both gateways", func() (bool, string) {
		sr := r.status(t)
		for _, name := range []string{"public", "internal"} {
			if g := labGateway(sr, name); g == nil || g.RoutesTotal == 0 || g.RoutesReady != g.RoutesTotal {
				return false, labStatusString(sr)
			}
		}
		return true, ""
	})

	expiring := r.createExpiring(t)

	ready := time.Now()
	before := len(r.statusMessages())

	labStepLog(t, "hold: routes ready, status %s", labStatusString(r.status(t)))

	r.checkRackProcesses(t)

	checks := 0

	for time.Since(ready) < 60*time.Second {
		require.Equal(t, labAll(routerTypeNginx), r.serving(t))

		sr := r.status(t)
		require.NotNil(t, sr)
		require.Equal(t, routerMigrationHold, sr.Migration, labStatusString(sr))
		require.Empty(t, sr.Message, labStatusString(sr))

		if time.Now().Before(expiring.leaf.NotAfter) {
			require.Empty(t, labLinesFor(sr, expiring.key()+": "), labStatusString(sr))
		}

		checks++
		time.Sleep(2 * time.Second)
	}

	for _, m := range r.statusMessages()[before:] {
		require.True(t, strings.HasSuffix(m, `""`), "router-status message during hold: %s", m)
	}

	labStepLog(t, "hold: %d checks over %s: every router Service on nginx, migration hold, no message", checks, time.Since(ready).Round(time.Second))

	r.checkExpiring(t, expiring)
	r.checkRenewal(t, expiring)
	r.checkNotAccepted(t)
	r.checkSharedMove(t)
	r.checkSharedReplace(t)
	r.checkSharedKept(t)
}

func (r *labRack) keptShared(t *testing.T, hosts map[string]string, present []string, refs []string) (bool, string) {
	t.Helper()

	gw, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	if err != nil {
		return false, err.Error()
	}

	got := labGatewayRefsOf(gw)
	_, overlapping, resolved := labGatewayListener(gw, "https")
	ok := slices.Equal(got, refs) && resolved
	states := []string{fmt.Sprintf("Gateway generation %d refs %v resolved %t overlapping %q", gw.GetGeneration(), got, resolved, overlapping)}

	for _, app := range present {
		ns := r.p.AppNamespace(app)

		_, lerr := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, hosts[app]))
		route, rerr := r.routeObject(ns, labKeptIngress+"-https")
		if rerr != nil {
			return false, fmt.Sprintf("%s: %v", hosts[app], rerr)
		}

		parents := labParents(route)
		ok = ok && ae.IsNotFound(lerr) && slices.Equal(parents, []string{"Gateway/" + routerGatewayPublic + "/https"}) && r.routeAccepted(route)
		states = append(states, fmt.Sprintf("%s: ListenerSet %v, route parents %v accepted %t", hosts[app], lerr, parents, r.routeAccepted(route)))
	}

	return ok, strings.Join(states, "; ")
}

func (r *labRack) checkSharedKept(t *testing.T) {
	envoy := r.envoyVia()
	hosts := map[string]string{"app11": "a." + labKeptDomain, "app16": "b." + labKeptDomain, "app05": "c." + labKeptDomain}

	cert, key, err := labCertificate("*." + labKeptDomain)
	require.NoError(t, err)

	for _, app := range []string{"app05", "app11", "app16"} {
		r.createSecretPEM(t, r.p.AppNamespace(app), labKeptCert, corev1.SecretTypeOpaque, cert, key)
	}

	app11 := r.p.AppNamespace("app11")
	copyName := routerGatewayCertificateCopy(app11, labKeptCert)
	ref := app11 + "/" + copyName
	ls := listenerSetName(routerGatewayPublic, hosts["app11"])

	labStepLog(t, "shared kept: Opaque Secret %s holding %s in %s, %s and %s", labKeptCert, labLeafString(labLeaf(cert)), r.p.AppNamespace("app05"), app11, r.p.AppNamespace("app16"))

	before, _ := r.gatewayRefs(t, routerGatewayPublic)
	with := slices.Concat(before[1:], []string{ref})
	sort.Strings(with)
	with = slices.Concat(before[:1], with)

	add := func(app string) {
		r.createPathIngress(t, r.p.AppNamespace(app), labKeptIngress, hosts[app], "/", "web", 8080, labKeptCert)
	}

	remove := func(app string) {
		ns := r.p.AppNamespace(app)
		require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), labKeptIngress, am.DeleteOptions{}))

		labEventually(t, time.Minute, 200*time.Millisecond, "routes of "+hosts[app]+" deleted", func() (bool, string) {
			_, err := r.routeObject(ns, labKeptIngress+"-https")
			return ae.IsNotFound(err), fmt.Sprint(err)
		})
	}

	generation := func() int64 {
		_, gw := r.gatewayRefs(t, routerGatewayPublic)
		return gw.GetGeneration()
	}

	add("app11")

	labEventually(t, 2*time.Minute, time.Second, hosts["app11"]+" on its own ListenerSet", func() (bool, string) {
		refs, _ := r.gatewayRefs(t, routerGatewayPublic)
		u, err := r.object("ListenerSet", app11, ls)
		if err != nil {
			return false, err.Error()
		}
		_, _, programmed := labListenerConditions(u)
		route, err := r.routeObject(app11, labKeptIngress+"-https")
		if err != nil {
			return false, err.Error()
		}
		return slices.Equal(refs, before) && slices.Equal(programmed, []string{"True"}) && slices.Equal(labParents(route), []string{"ListenerSet/" + ls + "/https"}) && r.routeAccepted(route), fmt.Sprintf("refs %v, ListenerSet programmed %v, route parents %v", refs, programmed, labParents(route))
	})

	labStepLog(t, "shared kept: %s alone on its ListenerSet %s/%s, Gateway refs %v", hosts["app11"], app11, ls, before)

	label := r.sharedCertificateLabel(t, map[string][]byte{"kept": cert})
	load := []labConnHost{{Label: "a.kept", Host: hosts["app11"]}, {Label: "a.wild", Host: labWildHTTP}, {Label: "g.wild", Host: labWildGRPC, GRPC: true}}
	wants := map[string]string{"a.kept": "kept", "a.wild": "wildcard", "g.wild": "wildcard"}
	namespaces := []string{r.p.Namespace, r.p.AppNamespace("app05"), app11, r.p.AppNamespace("app16")}

	l := startLabConnLoad(t, envoy.https, routerTypeEnvoy, load, label)
	writes := r.recordWrites(t, l.t0, namespaces)
	_, stopMirror := startLabLoad(t, r.envoy, 200)

	time.Sleep(5 * time.Second)

	shared := l.since()
	add("app16")

	labEventually(t, time.Minute, 200*time.Millisecond, hosts["app11"]+" and "+hosts["app16"]+" on the Gateway https listener", func() (bool, string) {
		return r.keptShared(t, hosts, []string{"app11", "app16"}, with)
	})

	sharedDone := l.since()
	labStepLog(t, "shared kept: Ingress %s/%s for %s created at +%.3fs; %s and %s on the Gateway https listener %s later, Gateway generation %d refs %v", r.p.AppNamespace("app16"), labKeptIngress, hosts["app16"], shared.Seconds(), hosts["app11"], hosts["app16"], (sharedDone - shared).Round(100*time.Millisecond), generation(), with)

	r.checkGrants(t, "with the kept certificate shared", "app02", "app08", "app11", "app14", "app20")

	labPokeAt(l, sharedDone+5*time.Second, sharedDone+10*time.Second)
	time.Sleep(time.Until(l.t0.Add(sharedDone + 15*time.Second)))

	g0 := generation()
	joined := l.since()
	add("app05")

	labEventually(t, time.Minute, 200*time.Millisecond, hosts["app05"]+" on the Gateway https listener", func() (bool, string) {
		return r.keptShared(t, hosts, []string{"app11", "app16", "app05"}, with)
	})

	joinDone := l.since()

	labPokeAt(l, joinDone+5*time.Second, joinDone+15*time.Second)
	time.Sleep(time.Until(l.t0.Add(joinDone + 17*time.Second)))

	require.Equal(t, g0, generation(), "Gateway generation when a hostname in another namespace started using the shared wildcard")
	r.checkGrants(t, "after a hostname in another namespace joined", "app02", "app08", "app11", "app14", "app20")

	_, err = r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace("app05")).Get(r.ctx(), routerGatewayCertificateCopy(r.p.AppNamespace("app05"), labKeptCert), am.GetOptions{})
	labStepLog(t, "shared kept: Ingress %s/%s for %s created at +%.3fs, on the Gateway https listener %s later; Gateway generation %d before and after, refs %v; copy in %s: %v", r.p.AppNamespace("app05"), labKeptIngress, hosts["app05"], joined.Seconds(), (joinDone - joined).Round(100*time.Millisecond), g0, with, r.p.AppNamespace("app05"), err)

	left := l.since()
	remove("app05")

	labEventually(t, time.Minute, 200*time.Millisecond, hosts["app11"]+" and "+hosts["app16"]+" kept on the Gateway https listener", func() (bool, string) {
		return r.keptShared(t, hosts, []string{"app11", "app16"}, with)
	})

	leftDone := l.since()

	labPokeAt(l, leftDone+5*time.Second)
	time.Sleep(time.Until(l.t0.Add(leftDone + 10*time.Second)))

	deleted := l.since()
	remove("app16")

	labEventually(t, time.Minute, 200*time.Millisecond, hosts["app11"]+" kept on the Gateway https listener", func() (bool, string) {
		return r.keptShared(t, hosts, []string{"app11"}, with)
	})

	deletedDone := l.since()

	labPokeAt(l, deletedDone+5*time.Second, deletedDone+15*time.Second)
	time.Sleep(time.Until(l.t0.Add(deletedDone + 17*time.Second)))

	g1 := generation()
	_, lerr := r.object("ListenerSet", app11, ls)
	labStepLog(t, "shared kept: Ingress %s/%s for %s deleted at +%.3fs; %s still on the Gateway https listener %s later, Gateway generation %d before and %d after, ListenerSet %s: %v", r.p.AppNamespace("app16"), labKeptIngress, hosts["app16"], deleted.Seconds(), hosts["app11"], (deletedDone - deleted).Round(100*time.Millisecond), g0, g1, ls, lerr)

	require.Equal(t, g0, g1, "Gateway generation when the Ingress that made the wildcard shared was deleted")
	require.True(t, ae.IsNotFound(lerr), "ListenerSet %s: %v", ls, lerr)

	events := l.stop()
	mirror := stopMirror()
	ws := writes()

	writeLabConnCSV(t, "shared_kept", events)
	writeLabCSV(t, "shared_kept_mirror", mirror)

	for i := range ws {
		labStepLog(t, "shared kept write %s", ws[i].String())
	}

	at := labWriteIndex(ws, joined, func(w *labWrite) bool {
		return w.Kind == "Gateway" || w.Kind == "ListenerSet" || w.Kind == "ReferenceGrant"
	})
	if at >= 0 {
		require.Failf(t, "write while the wildcard stays shared", "%s", ws[at].String())
	}

	labStepLog(t, "shared kept mirror load %s", mirror.Summary())
	require.Empty(t, mirror.Failed(), mirror.Summary())

	windows := []struct {
		name     string
		from, to time.Duration
		quiet    bool
	}{
		{"before", 0, shared, false},
		{"the certificate becomes shared", shared, joined, false},
		{"another namespace joins", joined, left, true},
		{"the joining hostname removed", left, deleted, false},
		{"the Ingress that made it shared deleted", deleted, time.Hour, false},
	}

	for i := range load {
		h := &load[i]

		for _, w := range windows {
			s := labConnAnalyze(events, h.Label, w.from, w.to, wants[h.Label])
			labStepLog(t, "shared kept %s %s", w.name, s.String())

			require.Positive(t, s.Sent, "%s %s", w.name, h.Label)
			require.Empty(t, s.Failed, "%s %s", w.name, s.String())
			require.Empty(t, s.Wrong, "%s %s", w.name, s.String())
			require.Empty(t, s.NotH2, "%s %s", w.name, s.String())
			if w.from > 0 {
				require.Positive(t, s.Idle, "%s: no idle connection used: %s", w.name, s.String())
			}
			if w.quiet {
				require.Zero(t, s.closed(), "%s: connections closed: %s", w.name, s.String())
			}
		}
	}

	others := []labConnHost{{Label: "a.wild", Host: labWildHTTP}, {Label: "g.wild", Host: labWildGRPC, GRPC: true}}

	l = startLabConnLoad(t, envoy.https, routerTypeEnvoy, others, label)
	writes = r.recordWrites(t, l.t0, namespaces)
	_, stopMirror = startLabLoad(t, r.envoy, 200)

	time.Sleep(5 * time.Second)

	last := l.since()
	remove("app11")

	labEventually(t, time.Minute, 200*time.Millisecond, ref+" leaves the Gateway https listener", func() (bool, string) {
		refs, _ := r.gatewayRefs(t, routerGatewayPublic)
		return slices.Equal(refs, before), fmt.Sprintf("refs %v", refs)
	})

	gone := l.since()

	r.checkGrants(t, "after the last hostname using the kept certificate was deleted", "app02", "app08", "app14", "app20")

	labEventually(t, time.Minute, 200*time.Millisecond, "copy "+ref+" deleted", func() (bool, string) {
		_, err := r.p.Cluster.CoreV1().Secrets(app11).Get(r.ctx(), copyName, am.GetOptions{})
		return ae.IsNotFound(err), fmt.Sprint(err)
	})

	copied := l.since()

	labPokeAt(l, gone+5*time.Second, gone+15*time.Second)
	time.Sleep(time.Until(l.t0.Add(gone + 17*time.Second)))

	events = l.stop()
	mirror = stopMirror()
	ws = writes()

	writeLabConnCSV(t, "shared_kept_last", events)
	writeLabCSV(t, "shared_kept_last_mirror", mirror)

	for i := range ws {
		labStepLog(t, "shared kept last write %s", ws[i].String())
	}

	gwAt := labWriteIndex(ws, last, func(w *labWrite) bool {
		return w.Kind == "Gateway" && !slices.Contains(w.Detail, ref)
	})
	grantAt := labWriteIndex(ws, last, func(w *labWrite) bool {
		return w.Kind == "ReferenceGrant" && strings.HasPrefix(w.Key, app11+"/") && w.Type == string(watch.Deleted)
	})
	require.GreaterOrEqual(t, gwAt, 0, "no Gateway write dropping %s", ref)
	require.GreaterOrEqual(t, grantAt, 0, "no ReferenceGrant delete in %s", app11)

	labStepLog(t, "shared kept: Ingress %s/%s for %s, the last hostname using the certificate, deleted at +%.3fs; Gateway write dropping %s %.3fs later, ReferenceGrant %s deleted %.3fs later, copy gone %s later", app11, labKeptIngress, hosts["app11"], last.Seconds(), ref, (ws[gwAt].At - last).Seconds(), ws[grantAt].Key, (ws[grantAt].At - last).Seconds(), (copied - last).Round(100*time.Millisecond))

	require.Less(t, ws[gwAt].At-last, 30*time.Second)
	require.Less(t, ws[grantAt].At-last, 30*time.Second)

	labStepLog(t, "shared kept last mirror load %s", mirror.Summary())
	require.Empty(t, mirror.Failed(), mirror.Summary())

	for i := range others {
		h := &others[i]

		s := labConnAnalyze(events, h.Label, last, time.Hour, "wildcard")
		labStepLog(t, "shared kept last hostname deleted %s", s.String())

		require.Positive(t, s.Sent, h.Label)
		require.Positive(t, s.Idle, s.String())
		require.Empty(t, s.Failed, s.String())
		require.Empty(t, s.Wrong, s.String())
		require.Empty(t, s.NotH2, s.String())
	}

	for _, app := range []string{"app05", "app11", "app16"} {
		require.NoError(t, r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace(app)).Delete(r.ctx(), labKeptCert, am.DeleteOptions{}))
	}
}

type labExpiringCase struct {
	host    string
	leaf    *x509.Certificate
	secret  *corev1.Secret
	ingress *networkingv1.Ingress
	created time.Time
}

func (e labExpiringCase) key() string {
	return "app03/" + labExpiring
}

func (r *labRack) envoyVia() labVia {
	for _, v := range r.vias() {
		if v.router == routerTypeEnvoy {
			return v
		}
	}

	return labVia{}
}

func (r *labRack) createExpiring(t *testing.T) labExpiringCase {
	ns := r.p.AppNamespace("app03")
	host := r.certificateHost(labExpiring)

	created := time.Now()
	cert, key, err := labCertificateWindow(created.Add(-time.Hour), created.Add(90*time.Second), host)
	require.NoError(t, err)

	e := labExpiringCase{host: host, leaf: labLeaf(cert), created: created}
	require.NotNil(t, e.leaf)

	e.secret = r.createTLSSecretPEM(t, ns, labExpiringCert, cert, key)
	e.ingress = r.createPathIngress(t, ns, labExpiring, host, "/", "web", 8080, labExpiringCert)

	envoy := r.envoyVia()
	name := listenerSetName(routerGatewayPublic, host)

	var q labTLSResult

	labEventually(t, time.Minute, 500*time.Millisecond, "envoy presents the certificate of "+host, func() (bool, string) {
		q = labTLSGet(envoy.https, host, host, "/")
		return q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == routerTypeEnvoy && q.presents(cert), q.String()
	})

	at := time.Now()

	sr := r.status(t)
	lines := labLinesFor(sr, e.key()+": ")

	_, err = r.object("ListenerSet", ns, name)

	labStepLog(t, "expiring %s: certificate %s NotAfter %s; before: %s after creation and %s before NotAfter, envoy %s, ListenerSet %s %v, status lines %q", host, labLeafString(e.leaf), e.leaf.NotAfter.UTC().Format(time.RFC3339), at.Sub(created).Round(100*time.Millisecond), e.leaf.NotAfter.Sub(at).Round(100*time.Millisecond), q, name, err, lines)

	require.True(t, at.Before(e.leaf.NotAfter), "before check ended after NotAfter")
	require.NoError(t, err)
	require.Empty(t, lines, labStatusString(sr))

	return e
}

func (r *labRack) checkExpiring(t *testing.T, e labExpiringCase) {
	ns := r.p.AppNamespace("app03")
	envoy := r.envoyVia()
	def := r.defaultCertificate(t)
	want := e.key() + ": " + labExpiredLine(labExpiringCert, e.host)

	require.True(t, time.Now().Before(e.leaf.NotAfter), "the hold checks ran past NotAfter %s", e.leaf.NotAfter)
	labStepLog(t, "expiring %s: waiting %s for NotAfter, no object changed by the test since the before check", e.host, time.Until(e.leaf.NotAfter).Round(100*time.Millisecond))

	time.Sleep(time.Until(e.leaf.NotAfter))

	deadline := e.leaf.NotAfter.Add(30 * time.Second)
	presented, warned := time.Duration(-1), time.Duration(-1)
	seen := []string{}

	var q labTLSResult
	var sr *structs.SystemRouter

	for {
		q = labTLSGet(envoy.https, e.host, e.host, "/")
		if presented < 0 && q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == routerTypeEnvoy && q.presents(def) {
			presented = time.Since(e.leaf.NotAfter)
		}

		sr = r.status(t)
		lines := labLinesFor(sr, e.key()+": ")
		for _, l := range lines {
			if !slices.Contains(seen, l) {
				seen = append(seen, l)
			}
		}
		if warned < 0 && slices.Equal([]string{want}, lines) && slices.Contains(sr.Warnings, want) {
			warned = time.Since(e.leaf.NotAfter)
		}

		if (presented >= 0 && warned >= 0) || time.Now().After(deadline) {
			break
		}

		time.Sleep(500 * time.Millisecond)
	}

	_, lerr := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, e.host))

	labStepLog(t, "expiring %s: after NotAfter: envoy presents router-default-cert after %s (%s), warning after %s, status lines seen %q, ListenerSet %v", e.host, presented.Round(100*time.Millisecond), q, warned.Round(100*time.Millisecond), seen, lerr)

	require.GreaterOrEqual(t, presented, time.Duration(0), "router-default-cert not presented within 30s of NotAfter: %s", q)
	require.GreaterOrEqual(t, warned, time.Duration(0), "no expired warning within 30s of NotAfter: %s", labStatusString(sr))
	require.True(t, ae.IsNotFound(lerr), "ListenerSet after expiry: %v", lerr)
	require.NotContains(t, sr.Blocked, want)

	secret, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), labExpiringCert, am.GetOptions{})
	require.NoError(t, err)
	ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), labExpiring, am.GetOptions{})
	require.NoError(t, err)

	writers := []string{}
	for _, mf := range ing.ManagedFields {
		writers = append(writers, fmt.Sprintf("%s %s subresource=%q at %s", mf.Manager, mf.Operation, mf.Subresource, mf.Time.UTC().Format(time.RFC3339)))
	}

	labStepLog(t, "expiring %s: Secret resourceVersion %s (created %s); Ingress generation %d (created %d), resourceVersion %s (created %s), writers %v", e.host, secret.ResourceVersion, e.secret.ResourceVersion, ing.Generation, e.ingress.Generation, ing.ResourceVersion, e.ingress.ResourceVersion, writers)
	require.Equal(t, e.secret.ResourceVersion, secret.ResourceVersion)
	require.Equal(t, e.ingress.Generation, ing.Generation)
	require.Equal(t, e.ingress.Spec, ing.Spec)
	require.Equal(t, e.ingress.Labels, ing.Labels)
	require.Equal(t, e.ingress.Annotations, ing.Annotations)
}

func (r *labRack) checkRenewal(t *testing.T, e labExpiringCase) {
	ns := r.p.AppNamespace("app03")
	envoy := r.envoyVia()
	secrets := r.p.Cluster.CoreV1().Secrets(ns)

	cert, key, err := labCertificate(e.host)
	require.NoError(t, err)

	s, err := secrets.Get(r.ctx(), labExpiringCert, am.GetOptions{})
	require.NoError(t, err)

	s.Data = map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key}

	_, err = secrets.Update(r.ctx(), s, am.UpdateOptions{})
	require.NoError(t, err)

	updated := time.Now()
	deadline := updated.Add(30 * time.Second)
	presented, cleared := time.Duration(-1), time.Duration(-1)

	var q labTLSResult
	var sr *structs.SystemRouter

	for {
		q = labTLSGet(envoy.https, e.host, e.host, "/")
		if presented < 0 && q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == routerTypeEnvoy && q.presents(cert) {
			presented = time.Since(updated)
		}

		sr = r.status(t)
		if cleared < 0 && len(labLinesFor(sr, e.key()+": ")) == 0 {
			cleared = time.Since(updated)
		}

		if (presented >= 0 && cleared >= 0) || time.Now().After(deadline) {
			break
		}

		time.Sleep(500 * time.Millisecond)
	}

	_, lerr := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, e.host))

	labStepLog(t, "renewal %s: Secret replaced with %s; envoy presents it after %s (%s), status line gone after %s, ListenerSet %v", e.host, labLeafString(labLeaf(cert)), presented.Round(100*time.Millisecond), q, cleared.Round(100*time.Millisecond), lerr)

	require.GreaterOrEqual(t, presented, time.Duration(0), "renewed certificate not presented within 30s: %s", q)
	require.GreaterOrEqual(t, cleared, time.Duration(0), "status line still present 30s after the renewal: %s", labStatusString(sr))
	require.NoError(t, lerr)
}

func (r *labRack) checkNotAccepted(t *testing.T) {
	ns := r.p.AppNamespace("app03")
	missing := "missing.app03." + r.p.Domain
	bad := "badcert.app03." + r.p.Domain

	_, err := r.p.Cluster.CoreV1().Secrets(ns).Create(r.ctx(), &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Name: "bad-cert", Namespace: ns},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       []byte("-----BEGIN CERTIFICATE-----\nbm90IGEgY2VydGlmaWNhdGU=\n-----END CERTIFICATE-----\n"),
			corev1.TLSPrivateKeyKey: []byte("-----BEGIN EC PRIVATE KEY-----\nbm90IGEga2V5\n-----END EC PRIVATE KEY-----\n"),
		},
	}, am.CreateOptions{})
	require.NoError(t, err)

	r.createPathIngress(t, ns, "missing", missing, "/", "missing", 8080, "")
	r.createPathIngress(t, ns, "badcert", bad, "/", "web", 8080, "bad-cert")
	created := time.Now()

	wantMissing := "app03/missing: HTTPRoute missing-http was not accepted: BackendNotFound: "
	badcert := labDefaultCase{"badcert", "bad-cert", bad, labNotValidLine("bad-cert", bad), nil}

	seen := []string{}

	labEventually(t, 2*time.Minute, 2*time.Second, "not accepted lines for app03/missing and the app03/badcert warning", func() (bool, string) {
		sr := r.status(t)
		for _, l := range labLinesFor(sr, badcert.key()+": ") {
			if !slices.Contains(seen, l) {
				seen = append(seen, l)
			}
		}
		return labHasPrefix(sr.Blocked, wantMissing) && slices.Contains(sr.Warnings, badcert.status()), labStatusString(sr)
	})

	sr := r.status(t)
	labStepLog(t, "not accepted: lines %s after the Ingresses were created", time.Since(created).Round(100*time.Millisecond))
	labStepLog(t, "not accepted: app03/badcert lines seen while waiting %q", seen)

	for _, prefix := range []string{"app03/missing: ", "app03/badcert: "} {
		for _, l := range labLinesFor(sr, prefix) {
			labStepLog(t, "not accepted: line %q", l)
		}
	}

	require.Equal(t, []string{badcert.status()}, labLinesFor(sr, badcert.key()+": "), labStatusString(sr))
	require.NotContains(t, sr.Blocked, badcert.status())

	labStepLog(t, "not accepted: status %s", labStatusString(sr))

	public := labGateway(sr, "public")
	require.NotNil(t, public, labStatusString(sr))
	require.GreaterOrEqual(t, public.Blocked, 2, labStatusString(sr))
	require.Equal(t, routerTypeNginx, public.Serving, labStatusString(sr))
	require.Equal(t, labAll(routerTypeNginx), r.serving(t))

	ids := r.certificateIDs(t, false)
	labStepLog(t, "not accepted: CertificateList with %s/bad-cert present: %v", ns, ids)
	require.NotContains(t, ids, "bad-cert")
	require.Contains(t, ids, labExpiringCert)

	for _, v := range r.vias() {
		status, _, err := labRequestVia(v.http, missing, "http", "/")
		labStepLog(t, "not accepted: %s http://%s/: %d %v", v.router, missing, status, err)
		require.NoError(t, err, v.router)

		if v.router == routerTypeNginx {
			require.Equal(t, 503, status)
		}
	}

	r.checkDefaultCertificate(t, &badcert)

	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), "missing", am.DeleteOptions{}))
	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), "badcert", am.DeleteOptions{}))
	require.NoError(t, r.p.Cluster.CoreV1().Secrets(ns).Delete(r.ctx(), "bad-cert", am.DeleteOptions{}))
	removed := time.Now()

	labEventually(t, 2*time.Minute, 2*time.Second, "status clear after the Ingresses were removed", func() (bool, string) {
		sr := r.status(t)
		if len(sr.Blocked) > 0 || len(labLinesFor(sr, "app03/missing: ")) > 0 || len(labLinesFor(sr, "app03/badcert: ")) > 0 {
			return false, labStatusString(sr)
		}
		for _, name := range []string{"public", "internal"} {
			if g := labGateway(sr, name); g == nil || g.RoutesTotal == 0 || g.RoutesReady != g.RoutesTotal || g.Blocked != 0 {
				return false, labStatusString(sr)
			}
		}
		return true, ""
	})

	labStepLog(t, "not accepted: Ingresses removed, status clear %s later: %s", time.Since(removed).Round(100*time.Millisecond), labStatusString(r.status(t)))
}

func (r *labRack) checkRackProcesses(t *testing.T) {
	t.Helper()

	selector := fmt.Sprintf("system=convox,rack=%s,service", r.p.Name)

	for _, all := range []bool{false, true} {
		ns := r.p.Namespace
		if all {
			ns = ""
		}

		ps, err := r.p.SystemProcesses(structs.SystemProcessesOptions{All: options.Bool(all)})
		require.NoError(t, err, "rack ps all=%t", all)

		pods, err := r.p.Cluster.CoreV1().Pods(ns).List(r.ctx(), am.ListOptions{LabelSelector: selector})
		require.NoError(t, err)
		require.Len(t, ps, len(pods.Items), "rack ps all=%t", all)

		byName := map[string]*corev1.Pod{}
		services := map[string]int{}

		for i := range pods.Items {
			byName[pods.Items[i].Name] = &pods.Items[i]
			services[pods.Items[i].Labels["service"]]++
		}

		names := map[string]int{}

		for i := range ps {
			p := &ps[i]
			names[p.Name]++

			labStepLog(t, "rack ps all=%t id=%s name=%s image=%s command=%q", all, p.Id, p.Name, p.Image, p.Command)

			pod := byName[p.Id]
			require.NotNil(t, pod, p.Id)
			require.Equal(t, pod.Labels["service"], p.Name, p.Id)

			image := ""
			switch p.Name {
			case "envoy-gateway", "envoy-gateway-internal":
				image = routerEnvoyImage
			case "envoy-gateway-controller":
				image = routerGatewayImage
			default:
				continue
			}

			require.Equal(t, image, p.Image, p.Id)
			require.NotContains(t, p.Command, "\n", p.Id)
			require.NotEmpty(t, p.Command, p.Id)

			primary := pod.Annotations[AnnotationPrimaryContainer]
			found := false
			containers := []string{}
			for i := range pod.Spec.Containers {
				containers = append(containers, pod.Spec.Containers[i].Name)
				if pod.Spec.Containers[i].Name == primary {
					found = true
				}
			}

			if !all {
				labStepLog(t, "rack ps pod %s annotation %s=%q containers %v", p.Id, AnnotationPrimaryContainer, primary, containers)
			}
			require.True(t, found, "pod %s annotation %s=%q names no container", p.Id, AnnotationPrimaryContainer, primary)
		}

		require.Equal(t, services, names, "rack ps all=%t", all)

		for _, name := range []string{"envoy-gateway", "envoy-gateway-internal", "envoy-gateway-controller", "ingress-nginx", "ingress-nginx-internal"} {
			require.Positive(t, names[name], "rack ps all=%t has no %s row", all, name)
		}

		if all {
			require.Equal(t, len(labApps(r.p.Domain)), names["web"], "rack ps all=true app rows")
		} else {
			require.Zero(t, names["web"], "rack ps without all lists app pods")
		}
	}
}

type labVia struct {
	router, http, https string
}

func (r *labRack) vias() []labVia {
	node := r.nodes[0]
	router := r.nodePorts["router"]
	mirror := r.mirrors[labMirrorPublic]

	addr := func(port int32) string { return net.JoinHostPort(node, strconv.Itoa(int(port))) }

	return []labVia{
		{router: routerTypeNginx, http: addr(router[0]), https: addr(router[1])},
		{router: routerTypeEnvoy, http: addr(mirror[0]), https: addr(mirror[1])},
	}
}

func labFirstLine(body string) string {
	line, _, _ := strings.Cut(body, "\r\n")
	return line
}

func (r *labRack) stepOverrides(t *testing.T) {
	proxy := r.proxyDeployment(t, routerGatewayPublic)
	require.NotNil(t, proxy)
	require.Equal(t, int32(1), proxy.Status.ReadyReplicas)

	for _, v := range r.vias() {
		tg := labTarget{Addr: v.https, Host: r.apps["app01"], Scheme: "https", Path: "/silent?secs=20"}

		res := labBurst(tg, 1100, 4*time.Second, 60*time.Second)
		labStepLog(t, "override connections_over_1024 %s: %s", v.router, res)

		require.Equal(t, 1100, res.Requests, "%s: %s", v.router, res)
		require.Equal(t, map[string]int{"200": 1100}, res.Statuses, "%s: %s", v.router, res)
		require.Equal(t, 1100, res.Conns, "%s: %s", v.router, res)
		require.LessOrEqual(t, res.Spread, 5*time.Second, "%s: %s", v.router, res)
		require.Equal(t, map[string]int{v.router: 1100}, res.Routers, "%s: %s", v.router, res)
	}

	host := r.apps["app07"]

	cases := []struct {
		name, head string
		check      func(status int, body string) bool
	}{
		{"escaped_slash", "GET /a%2Fb HTTP/1.1\r\nHost: " + host + "\r\nConnection: close\r\n\r\n", func(status int, body string) bool {
			return status == 200 && labFirstLine(body) == "GET /a%2Fb HTTP/1.1"
		}},
		{"adjacent_slashes", "GET /a//b HTTP/1.1\r\nHost: " + host + "\r\nConnection: close\r\n\r\n", func(status int, body string) bool {
			return status == 200 && labFirstLine(body) == "GET /a//b HTTP/1.1"
		}},
		{"http10", "GET / HTTP/1.0\r\nHost: " + host + "\r\n\r\n", func(status int, _ string) bool {
			return status == 200
		}},
		{"header_case", "GET / HTTP/1.1\r\nHost: " + host + "\r\nX-MiXeD-CaSe: lab\r\nConnection: close\r\n\r\n", func(status int, body string) bool {
			return status == 200 && slices.Contains(strings.Split(body, "\r\n"), "X-MiXeD-CaSe: lab")
		}},
	}

	for _, c := range cases {
		for _, v := range r.vias() {
			for _, scheme := range []string{"http", "https"} {
				var status int
				var body string

				if scheme == "http" {
					status, body = rawHTTP1(t, v.http, c.head)
				} else {
					status, body = rawHTTP1TLS(t, v.https, host, c.head)
				}

				ok := c.check(status, body)
				labStepLog(t, "override %s %s %s: pass=%t status=%d first line %q", c.name, v.router, scheme, ok, status, labFirstLine(body))

				if !ok && v.router == routerTypeNginx {
					t.Fatalf("override %s: the nginx control failed on %s (fixture fault): status %d body %q", c.name, scheme, status, body)
				}
				require.True(t, ok, "override %s on %s %s: status %d body %q", c.name, v.router, scheme, status, body)
			}
		}
	}

	for _, v := range r.vias() {
		g := labGRPCHealth(v.https, r.apps["app08"])
		labStepLog(t, "override grpc %s: %s", v.router, g)

		ok := g.Err == "" && g.Status == 200 && g.Proto == "HTTP/2.0" && bytes.Equal(g.Body, []byte{0, 0, 0, 0, 2, 8, 1}) && g.GRPCStatus == "0"
		if !ok && v.router == routerTypeNginx {
			t.Fatalf("override grpc: the nginx control failed (fixture fault): %s", g)
		}
		require.True(t, ok, "override grpc on %s: %s", v.router, g)
	}

	r.checkForwardedFor(t)
	r.checkClientPolicies(t)
	r.checkProxyHeader(t)
	r.checkKeepalive(t)
	r.checkTrailingDot(t)
	r.measureDifferences(t)
}

func (r *labRack) checkClientPolicies(t *testing.T) {
	for _, name := range []string{routerGatewayPublic, routerGatewayPublic + "-http", routerGatewayInternal, routerGatewayInternal + "-http"} {
		u, err := r.object("ClientTrafficPolicy", r.p.Namespace, name)
		require.NoError(t, err, name)

		limit, _, _ := unstructured.NestedInt64(u.Object, "spec", "connection", "connectionLimit", "maxRequestsPerConnection")
		accept, _, _ := unstructured.NestedInt64(u.Object, "spec", "connection", "maxAcceptPerSocketEvent")
		remove, _, _ := unstructured.NestedStringSlice(u.Object, "spec", "headers", "earlyRequestHeaders", "remove")
		strip, _, _ := unstructured.NestedBool(u.Object, "spec", "headers", "host", "stripTrailingHostDot")
		accepted, states := labAncestorsAccepted(u)

		labStepLog(t, "client policy %s: maxRequestsPerConnection %d, maxAcceptPerSocketEvent %d, earlyRequestHeaders.remove %v, stripTrailingHostDot %t, %s", name, limit, accept, remove, strip, states)

		require.True(t, accepted, "%s: %s", name, states)
		require.Equal(t, int64(1000), limit, name)
		require.Contains(t, remove, "Proxy", name)
		require.True(t, strip, name)
	}
}

func (r *labRack) checkProxyHeader(t *testing.T) {
	const proxy = "http://127.0.0.1:9"

	public := r.apps["app07"]
	internal := r.apps["app06"]

	for i, v := range r.vias() {
		for _, c := range []struct{ scheme, addr, sni string }{{"http", v.http, ""}, {"https", v.https, public}} {
			status, body, err := labRawExchange(c.addr, c.sni, "GET /proxy HTTP/1.1\r\nHost: "+public+"\r\nProxy: "+proxy+"\r\nConnection: close\r\n\r\n")
			labStepLog(t, "proxy header %s public %s: status %d, backend got %q, Proxy lines %q, err %v", v.router, c.scheme, status, labFirstLine(body), labHeadValues(body, "Proxy"), err)

			require.NoError(t, err, "%s %s", v.router, c.scheme)
			require.Equal(t, 200, status, "%s %s", v.router, c.scheme)
			require.Equal(t, "GET /proxy HTTP/1.1", labFirstLine(body), "%s %s", v.router, c.scheme)
			require.Equal(t, v.router, labHeadRouter(body), "%s %s", v.router, c.scheme)
			require.Empty(t, labHeadValues(body, "Proxy"), "%s %s", v.router, c.scheme)
		}

		in := r.internalVias()[i]
		require.Equal(t, v.router, in.router)

		status, body, err := labRawExchange(in.http, "", "GET /proxy HTTP/1.1\r\nHost: "+internal+"\r\nProxy: "+proxy+"\r\nConnection: close\r\n\r\n")
		require.NoError(t, err, "%s internal", v.router)

		headers := labEchoHeaders(t, body)
		labStepLog(t, "proxy header %s internal http: status %d, Proxy header at the app %q", v.router, status, headers["Proxy"])

		require.Equal(t, 200, status, "%s internal", v.router)
		require.Equal(t, v.router, requestRouter([]byte(body)), "%s internal", v.router)
		require.NotContains(t, headers, "Proxy", "%s internal", v.router)
	}
}

func (r *labRack) checkKeepalive(t *testing.T) {
	host := r.apps["app01"]

	for _, v := range r.vias() {
		h1 := labKeepaliveH1(v.https, host, 1001)
		labStepLog(t, "keepalive %s HTTP/1.1 https://%s/: %s", v.router, host, h1)

		h2 := labKeepaliveH2(v.https, host, 1001)
		labStepLog(t, "keepalive %s HTTP/2 https://%s/: %s", v.router, host, h2)

		for proto, k := range map[string]labKeepalive{"HTTP/1.1": h1, "HTTP/2": h2} {
			require.Empty(t, k.Err, "%s %s: %s", v.router, proto, k)
			require.Equal(t, 1001, k.Requests, "%s %s: %s", v.router, proto, k)
			require.Equal(t, map[int]int{200: 1001}, k.Statuses, "%s %s: %s", v.router, proto, k)
			require.Equal(t, map[string]int{v.router: 1001}, k.Routers, "%s %s: %s", v.router, proto, k)
			require.Equal(t, []int{1000, 1}, k.Conns, "%s %s: %s", v.router, proto, k)
		}

		require.Equal(t, []string{"Connection: close", "open"}, h1.Ends, "%s: %s", v.router, h1)
	}
}

func (r *labRack) checkTrailingDot(t *testing.T) {
	host := r.apps["app07"]

	for _, v := range r.vias() {
		for _, c := range []struct{ scheme, addr, sni string }{{"http", v.http, ""}, {"https", v.https, host}} {
			status, body, err := labRawExchange(c.addr, c.sni, "GET /dot HTTP/1.1\r\nHost: "+host+".\r\nConnection: close\r\n\r\n")
			labStepLog(t, "trailing dot %s %s Host %s.: status %d, backend got %q, Host %q, X-Forwarded-Host %q, err %v", v.router, c.scheme, host, status, labFirstLine(body), labHeadValues(body, "Host"), labHeadValues(body, "X-Forwarded-Host"), err)

			require.NoError(t, err, "%s %s", v.router, c.scheme)
			require.Equal(t, 200, status, "%s %s", v.router, c.scheme)
			require.Equal(t, "GET /dot HTTP/1.1", labFirstLine(body), "%s %s", v.router, c.scheme)
			require.Equal(t, v.router, labHeadRouter(body), "%s %s", v.router, c.scheme)
		}
	}
}

func (r *labRack) measureDifferences(t *testing.T) {
	host := r.apps["app07"]

	for _, v := range r.vias() {
		for _, c := range []struct{ name, head string }{
			{"TRACE", "TRACE /trace HTTP/1.1\r\nHost: " + host + "\r\nConnection: close\r\n\r\n"},
			{"Upgrade: tcp", "GET /upgrade HTTP/1.1\r\nHost: " + host + "\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n"},
		} {
			for _, s := range []struct{ scheme, addr, sni string }{{"http", v.http, ""}, {"https", v.https, host}} {
				status, body, err := labRawExchange(s.addr, s.sni, c.head)

				answer := fmt.Sprintf("body %q", labFirstLine(body))
				if router := labHeadRouter(body); router != "" {
					answer = fmt.Sprintf("the app got %q, Upgrade %q, Connection %q", labFirstLine(body), labHeadValues(body, "Upgrade"), labHeadValues(body, "Connection"))
				}

				labStepLog(t, "difference %s %s %s: status %d, %s, err %v", c.name, v.router, s.scheme, status, answer, err)
			}
		}
	}
}

func (r *labRack) podLogs(t *testing.T, selector, container string) string {
	t.Helper()

	pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: selector})
	require.NoError(t, err)

	since := int64(600)

	var sb strings.Builder

	for i := range pods.Items {
		raw, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).GetLogs(pods.Items[i].Name, &corev1.PodLogOptions{Container: container, SinceSeconds: &since}).DoRaw(r.ctx())
		if err != nil {
			continue
		}
		sb.Write(raw)
		sb.WriteString("\n")
	}

	return sb.String()
}

type labLogSource struct {
	router, gateway, selector, container string
}

func (r *labRack) logSource(router, gateway string) labLogSource {
	if router == routerTypeEnvoy {
		return labLogSource{router, gateway, fmt.Sprintf("%s=%s,%s=%s", routerGatewayOwnerName, gateway, routerGatewayOwnerNamespace, r.p.Namespace), "envoy"}
	}

	selector := []string{}
	for k, v := range routerSelector(routerTypeNginx, gateway) {
		selector = append(selector, k+"="+v)
	}
	sort.Strings(selector)

	return labLogSource{router, gateway, strings.Join(selector, ","), "system"}
}

func (r *labRack) checkForwardedFor(t *testing.T) {
	type sent struct {
		src                labLogSource
		target, client, id string
	}

	internal, internalMirror := r.nodePorts["router-internal"], r.mirrors[labMirrorInternal]
	addr := func(port int32) string { return net.JoinHostPort(r.nodes[0], strconv.Itoa(int(port))) }

	requests := []sent{}

	for _, v := range r.vias() {
		internalHTTP := addr(internal[0])
		if v.router == routerTypeEnvoy {
			internalHTTP = addr(internalMirror[0])
		}

		for _, target := range []struct {
			name, gateway, host, scheme, addr string
		}{
			{"public http", routerGatewayPublic, r.apps["app07"], "http", v.http},
			{"public https", routerGatewayPublic, r.apps["app07"], "https", v.https},
			{"internal http", routerGatewayInternal, r.apps["app06"], "http", internalHTTP},
		} {
			for _, client := range []string{"1.2.3.4", ""} {
				id := fmt.Sprintf("xff-%s-%d", v.router, time.Now().UnixNano())

				head := "GET /forwarded HTTP/1.1\r\nHost: " + target.host + "\r\nX-Request-ID: " + id + "\r\n"
				if client != "" {
					head += "X-Forwarded-For: " + client + "\r\n"
				}
				head += "Connection: close\r\n\r\n"

				var status int
				if target.scheme == "https" {
					status, _ = rawHTTP1TLS(t, target.addr, target.host, head)
				} else {
					status, _ = rawHTTP1(t, target.addr, head)
				}
				require.Equal(t, 200, status, "%s %s", v.router, target.name)

				requests = append(requests, sent{src: r.logSource(v.router, target.gateway), target: target.name, client: client, id: id})
			}
		}
	}

	lines := map[string]map[string]json.RawMessage{}

	labEventually(t, time.Minute, 2*time.Second, "access log lines for every request", func() (bool, string) {
		logs := map[labLogSource]string{}
		missing := []string{}

		for _, q := range requests {
			if lines[q.id] != nil {
				continue
			}
			if _, ok := logs[q.src]; !ok {
				logs[q.src] = r.podLogs(t, q.src.selector, q.src.container)
			}
			if line := labLogLine(logs[q.src], q.id); line != nil {
				lines[q.id] = line
				continue
			}
			missing = append(missing, q.id)
		}

		return len(missing) == 0, strings.Join(missing, ", ")
	})

	for _, q := range requests {
		line := lines[q.id]
		remote := labLogField(line, "remote_addr")
		got := labLogField(line, "x_forwarded_for")

		want := remote
		if q.client != "" {
			want = q.client + ", " + remote
		}

		labStepLog(t, "x_forwarded_for %s %s, client header %q: logged %s, remote_addr %s", q.src.router, q.target, q.client, line["x_forwarded_for"], line["remote_addr"])

		require.NotEmpty(t, remote, "%s %s: %s", q.src.router, q.target, line["remote_addr"])
		require.Equal(t, want, got, "%s %s client header %q", q.src.router, q.target, q.client)
	}
}

func (r *labRack) apiPod(t *testing.T) string {
	t.Helper()

	pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "system=convox,service=api"})
	require.NoError(t, err)

	for i := range pods.Items {
		if pods.Items[i].DeletionTimestamp == nil && pods.Items[i].Status.Phase == corev1.PodRunning {
			return pods.Items[i].Name
		}
	}

	t.Fatalf("no running api pod in %s", r.p.Namespace)

	return ""
}

func (r *labRack) stepSPDY(t *testing.T) {
	pod := r.apiPod(t)

	for _, v := range r.vias() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := labExec(ctx, v.https, "api."+r.p.Domain, r.p.Namespace, pod, "kubernetes", "/kubectl", "version", "--client")
		cancel()

		labStepLog(t, "spdy %s: err=%v output %q", v.router, err, strings.TrimSpace(out))

		if v.router == routerTypeNginx && (err != nil || !strings.Contains(out, "Client Version:")) {
			t.Fatalf("spdy: the nginx control failed (fixture fault): %v %q", err, out)
		}

		require.NoError(t, err, "%s: %s", v.router, out)
		require.Contains(t, out, "Client Version:", v.router)
	}
}

const labRescheduleAnnotation = "convox.com/triggered-reschedule-for-node"

func (r *labRack) proxyPods(t *testing.T, gateway string) []corev1.Pod {
	t.Helper()

	pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s,%s=%s", routerGatewayOwnerName, gateway, routerGatewayOwnerNamespace, r.p.Namespace),
	})
	require.NoError(t, err)

	out := []corev1.Pod{}
	for i := range pods.Items {
		if pods.Items[i].DeletionTimestamp == nil {
			out = append(out, pods.Items[i])
		}
	}

	return out
}

func labPodReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}

	return false
}

func (r *labRack) rolledOut(t *testing.T, gateway string) (*appsv1.Deployment, bool, string) {
	t.Helper()

	d := r.proxyDeployment(t, gateway)
	if d == nil {
		return nil, false, "no proxy deployment"
	}

	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}

	pods := r.proxyPods(t, gateway)
	ready := 0
	for i := range pods {
		if labPodReady(&pods[i]) {
			ready++
		}
	}

	detail := fmt.Sprintf("generation %d observed %d replicas %d updated %d ready %d available %d pods %d ready pods %d",
		d.Generation, d.Status.ObservedGeneration, d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.ReadyReplicas, d.Status.AvailableReplicas, len(pods), ready)

	done := d.Status.ObservedGeneration >= d.Generation && d.Status.Replicas == want && d.Status.UpdatedReplicas == want &&
		d.Status.ReadyReplicas == want && d.Status.AvailableReplicas == want && len(pods) == int(want) && ready == int(want)

	return d, done, detail
}

func (r *labRack) logBudgetHistory(t *testing.T, name string) {
	t.Helper()

	for _, e := range r.budgetHistory(name) {
		labStepLog(t, "budget %s: %s labels %v", name, e.String(), e.labels)
	}
}

func (r *labRack) proxyBudgetAtStart(t *testing.T, d *appsv1.Deployment) (*policyv1.PodDisruptionBudget, bool) {
	t.Helper()

	budgets := r.p.Cluster.PolicyV1().PodDisruptionBudgets(d.Namespace)

	pdb, err := budgets.Get(r.ctx(), d.Name, am.GetOptions{})
	if err == nil {
		return pdb, true
	}
	require.True(t, ae.IsNotFound(err), "%v", err)

	labStepLog(t, "budget %s: absent at the start of the step, updating the Deployment so that the deployment controller creates it", d.Name)
	r.logBudgetHistory(t, d.Name)

	_, err = r.p.Cluster.AppsV1().Deployments(d.Namespace).Patch(r.ctx(), d.Name, types.MergePatchType, []byte(`{"metadata":{"annotations":{"convox.com/lab-event":"1"}}}`), am.PatchOptions{})
	require.NoError(t, err)

	labEventually(t, 30*time.Second, 200*time.Millisecond, "disruption budget "+d.Name, func() (bool, string) {
		pdb, err = budgets.Get(r.ctx(), d.Name, am.GetOptions{})
		return err == nil, fmt.Sprint(err)
	})

	return pdb, false
}

func (r *labRack) checkProxyBudget(t *testing.T, when, gateway, name string, uid types.UID) {
	t.Helper()

	defer func() {
		if t.Failed() {
			r.logBudgetHistory(t, name)
		}
	}()

	var pdb *policyv1.PodDisruptionBudget

	labEventually(t, 30*time.Second, time.Second, "disruption budget "+name+" "+when, func() (bool, string) {
		var err error

		pdb, err = r.p.Cluster.PolicyV1().PodDisruptionBudgets(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		if ae.IsNotFound(err) {
			history := r.budgetHistory(name)
			last := ""
			if len(history) > 0 {
				last = history[len(history)-1].String()
			}
			return false, fmt.Sprintf("the budget is gone, last event %s, before it had uid %s", last, uid)
		}
		if err != nil {
			return false, err.Error()
		}

		ok := pdb.UID == uid && pdb.Spec.MinAvailable != nil && pdb.Spec.MinAvailable.IntValue() == 1 && pdb.Status.ObservedGeneration == pdb.Generation &&
			pdb.Status.ExpectedPods == 1 && pdb.Status.CurrentHealthy == 1 && pdb.Status.DisruptionsAllowed == 0

		return ok, fmt.Sprintf("uid %s (want %s) minAvailable %v expected pods %d healthy %d disruptions allowed %d", pdb.UID, uid, pdb.Spec.MinAvailable, pdb.Status.ExpectedPods, pdb.Status.CurrentHealthy, pdb.Status.DisruptionsAllowed)
	})

	service := envoyProxyService(gateway)

	require.Equal(t, map[string]string{
		"app": "system", "name": service, "rack": r.rack, "service": service, "system": "convox", "type": "service",
		"gateway.networking.k8s.io/gateway-name": gateway,
	}, pdb.Labels, when)

	labStepLog(t, "budget %s %s: uid %s created %s minAvailable %v expected pods %d healthy %d disruptions allowed %d labels %v", name, when, pdb.UID, pdb.CreationTimestamp.UTC().Format(time.RFC3339), pdb.Spec.MinAvailable, pdb.Status.ExpectedPods, pdb.Status.CurrentHealthy, pdb.Status.DisruptionsAllowed, pdb.Labels)
}

func (r *labRack) requireBudgetsKept(t *testing.T, when string) {
	t.Helper()

	for _, gw := range routerGatewayGateways {
		d := r.proxyDeployment(t, gw)
		require.NotNil(t, d, gw)

		history := r.budgetHistory(d.Name)

		pdb, err := r.p.Cluster.PolicyV1().PodDisruptionBudgets(d.Namespace).Get(r.ctx(), d.Name, am.GetOptions{})
		require.NoError(t, err, "%s: history %v", when, history)

		require.Len(t, history, 1, "%s: %s", when, d.Name)
		require.Equal(t, history[0].uid, pdb.UID, "%s: %s", when, d.Name)

		labStepLog(t, "budget %s %s: uid %s since %s, never deleted, minAvailable %v maxUnavailable %v expected pods %d disruptions allowed %d", d.Name, when, pdb.UID, history[0].at.UTC().Format(time.RFC3339), pdb.Spec.MinAvailable, pdb.Spec.MaxUnavailable, pdb.Status.ExpectedPods, pdb.Status.DisruptionsAllowed)
	}
}

func (r *labRack) restartGatewayController(t *testing.T) {
	t.Helper()

	old := ""

	labEventually(t, 2*time.Minute, time.Second, "one Envoy Gateway controller pod", func() (bool, string) {
		controllers, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "system=convox,service=envoy-gateway-controller"})
		if err != nil {
			return false, err.Error()
		}

		names := []string{}
		for i := range controllers.Items {
			if controllers.Items[i].DeletionTimestamp == nil {
				old = controllers.Items[i].Name
				names = append(names, old)
			}
		}

		return len(names) == 1, strings.Join(names, ", ")
	})

	require.NoError(t, r.p.Cluster.CoreV1().Pods(r.p.Namespace).Delete(r.ctx(), old, am.DeleteOptions{}))
	deleted := time.Now()

	holder := ""

	labEventually(t, 3*time.Minute, time.Second, "controller lease moves to the new pod", func() (bool, string) {
		lease, err := r.p.Cluster.CoordinationV1().Leases(r.p.Namespace).Get(r.ctx(), routerGatewayControllerLease, am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}
		holder = ""
		if lease.Spec.HolderIdentity != nil {
			holder = *lease.Spec.HolderIdentity
		}
		name, _, _ := strings.Cut(holder, "_")
		if name == "" || name == old {
			return false, "holder " + holder
		}
		_, err = r.p.Cluster.CoreV1().Pods(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		return err == nil, fmt.Sprintf("holder %s: %v", holder, err)
	})

	labStepLog(t, "reschedule: controller pod %s deleted at %s, lease %s held by %s %s later", old, deleted.UTC().Format(time.RFC3339), routerGatewayControllerLease, holder, time.Since(deleted).Round(100*time.Millisecond))

	time.Sleep(30 * time.Second)
}

func (r *labRack) priorityClassRollout(t *testing.T, enabled bool) *appsv1.Deployment {
	t.Helper()

	want := ""
	if enabled {
		want = "system-cluster-critical"
	}

	r.setParams(t, "set_priority_class", strconv.FormatBool(enabled))
	start := time.Now()

	var after *appsv1.Deployment

	labEventually(t, 5*time.Minute, 2*time.Second, "priority class rollout", func() (bool, string) {
		d, done, detail := r.rolledOut(t, routerGatewayPublic)
		if d == nil {
			return false, detail
		}
		if d.Spec.Template.Spec.PriorityClassName != want {
			return false, "priority class " + d.Spec.Template.Spec.PriorityClassName
		}
		after = d
		return done, detail
	})

	labStepLog(t, "reschedule: priority class %q rolled out in %s, generation %d", want, time.Since(start).Round(time.Second), after.Generation)

	return after
}

func (r *labRack) stepReschedule(t *testing.T) {
	d := r.proxyDeployment(t, routerGatewayPublic)
	require.NotNil(t, d)
	require.Equal(t, "1", common.CoalesceString(d.Annotations[AnnotationPdbMinAvailable], d.Spec.Template.Annotations[AnnotationPdbMinAvailable]))

	budget, found := r.proxyBudgetAtStart(t, d)
	labStepLog(t, "budget %s before the controller restart: uid %s created %s labels %v", d.Name, budget.UID, budget.CreationTimestamp.UTC().Format(time.RFC3339), budget.Labels)

	r.restartGatewayController(t)
	r.checkProxyBudget(t, "after the Envoy Gateway controller restart", routerGatewayPublic, d.Name, budget.UID)

	d = r.priorityClassRollout(t, true)
	r.checkProxyBudget(t, "after the proxy update", routerGatewayPublic, d.Name, budget.UID)

	require.True(t, found, "the budget was absent at the start of the step")
	r.requireBudgetsKept(t, "before the drain")

	pods := r.proxyPods(t, routerGatewayPublic)
	require.Len(t, pods, 1)

	node := pods[0].Spec.NodeName
	want := node + "/" + pods[0].Labels["pod-template-hash"]
	before := d.Generation

	nc := &NodeController{provider: r.p, logger: logger.New("ns=node-controller")}
	triggered := time.Now()
	nc.findAndRescheduleDeploymentWithOneReplica(node)

	var after *appsv1.Deployment

	labEventually(t, 3*time.Minute, time.Second, "reschedule rollout", func() (bool, string) {
		d, done, detail := r.rolledOut(t, routerGatewayPublic)
		if d == nil {
			return false, detail
		}
		if got := d.Spec.Template.Annotations[labRescheduleAnnotation]; got != want {
			return false, fmt.Sprintf("annotation %q, want %q", got, want)
		}
		after = d
		return done, detail
	})

	pod := r.proxyPods(t, routerGatewayPublic)[0]
	labStepLog(t, "reschedule: annotation %s=%s, generation %d before, %d after the rollout (%s), pod %s on %s (was on %s)", labRescheduleAnnotation, want, before, after.Generation, time.Since(triggered).Round(time.Second), pod.Name, pod.Spec.NodeName, node)

	value, generation := after.Spec.Template.Annotations[labRescheduleAnnotation], after.Generation

	r.restartGatewayController(t)

	d = r.proxyDeployment(t, routerGatewayPublic)
	require.NotNil(t, d)

	labStepLog(t, "reschedule: after the controller restart annotation %q generation %d", d.Spec.Template.Annotations[labRescheduleAnnotation], d.Generation)
	require.Equal(t, value, d.Spec.Template.Annotations[labRescheduleAnnotation], "the reschedule annotation was reverted by the envoy-gateway controller restart")
	require.Equal(t, generation, d.Generation, "the proxy deployment changed after the envoy-gateway controller restart")

	after = r.priorityClassRollout(t, false)

	labStepLog(t, "reschedule: after the priority class rollout annotation %q generation %d", after.Spec.Template.Annotations[labRescheduleAnnotation], after.Generation)
	require.Equal(t, value, after.Spec.Template.Annotations[labRescheduleAnnotation], "the reschedule annotation was reverted by the envoy-gateway proxy update")

	r.checkProxyBudget(t, "after the reschedule and the second proxy update", routerGatewayPublic, d.Name, budget.UID)
	r.requireBudgetsKept(t, "at the end of the step")
	r.waitNginxRolledOut(t)

	labStepLog(t, "reschedule: kept")
}

func (r *labRack) waitNginxRolledOut(t *testing.T) {
	t.Helper()

	labEventually(t, 3*time.Minute, time.Second, "nginx rollouts", func() (bool, string) {
		for _, name := range labNginxDeployments {
			d, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
			if err != nil {
				return false, err.Error()
			}

			want := routerDeploymentReplicas(d)
			if d.Status.ObservedGeneration < d.Generation || d.Status.Replicas != want || d.Status.UpdatedReplicas != want || d.Status.AvailableReplicas != want {
				return false, fmt.Sprintf("%s: replicas %d updated %d available %d, want %d", name, d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.AvailableReplicas, want)
			}
		}

		return true, ""
	})
}

func (r *labRack) publicTargets() []labTarget {
	internal := r.nodePorts["router-internal"]
	ports := []string{strconv.Itoa(int(internal[0])), strconv.Itoa(int(internal[1]))}

	out := []labTarget{}
	for _, tg := range r.targets {
		if _, port, err := net.SplitHostPort(tg.Addr); err == nil && !slices.Contains(ports, port) {
			out = append(out, tg)
		}
	}

	return out
}

func (r *labRack) stepTimeoutChange(t *testing.T) {
	targets := r.publicTargets()
	require.NotEmpty(t, targets)
	require.Less(t, len(targets), len(r.targets))

	t0, stop := startLabLoad(t, targets, 200)

	time.Sleep(20 * time.Second)

	var app02 labApp
	apps := labApps(r.p.Domain)
	for i := range apps {
		if apps[i].Name == "app02" {
			app02 = apps[i]
		}
	}
	require.Equal(t, "app02", app02.Name)

	app02.Service.Timeout = 30
	r.updateIngress(t, &app02)
	changed := time.Now()

	ns := r.p.AppNamespace("app02")
	key := ns + "/web"

	labEventually(t, 30*time.Second, 500*time.Millisecond, "backend policy timeouts of "+key, func() (bool, string) {
		list, err := r.dyn.Resource(routerGatewayGVRs["BackendTrafficPolicy"]).Namespace(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		if err != nil {
			return false, err.Error()
		}

		found := []string{}
		for i := range list.Items {
			u := &list.Items[i]
			if u.GetAnnotations()[routerIngressAnnotation] != key {
				continue
			}
			connect, _, _ := unstructured.NestedString(u.Object, "spec", "timeout", "tcp", "connectTimeout")
			idle, _, _ := unstructured.NestedString(u.Object, "spec", "timeout", "http", "streamIdleTimeout")
			found = append(found, fmt.Sprintf("%s connect=%s idle=%s", u.GetName(), connect, idle))
			if connect != "30s" || idle != "30s" {
				return false, strings.Join(found, "; ")
			}
		}

		return len(found) > 0, strings.Join(found, "; ")
	})

	labStepLog(t, "timeout change: BackendTrafficPolicy of %s at 30s %s after the Ingress update", key, time.Since(changed).Round(100*time.Millisecond))

	time.Sleep(time.Until(t0.Add(60 * time.Second)))

	res := stop()
	writeLabCSV(t, "timeout_change_under_load", res)
	labStepLog(t, "timeout_change_under_load %s", res.Summary())
	labStepLog(t, "timeout_change_under_load %s", res.TargetSummary("http", r.apps["app05"]))

	require.Empty(t, res.Failed(), res.Summary())
}

func labEchoHeaders(t *testing.T, body string) map[string][]string {
	t.Helper()

	var echo struct {
		Headers map[string][]string `json:"headers"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &echo), body)

	return echo.Headers
}

func labBlockedLines(sr *structs.SystemRouter) (grpc, annotation bool) {
	if sr == nil {
		return false, false
	}

	for _, l := range sr.Blocked {
		if strings.HasPrefix(l, "app09/web: ") && strings.Contains(l, "grpc needs HTTP/2") {
			grpc = true
		}
		if strings.HasPrefix(l, "app03/blocked: ") {
			annotation = true
		}
	}

	return grpc, annotation
}

func (r *labRack) stepBlockedForce(t *testing.T) time.Time {
	r.setParams(t, "type", routerTypeEnvoy, "migration", routerMigrationHold, "proxy_protocol", "true")

	app09 := labApp09(r.p.Domain)
	r.createApp(t, &app09)
	r.createBlockedIngress(t)
	chain := r.createChainFixture(t)
	r.waitAvailable(t, 3*time.Minute)

	labEventually(t, 3*time.Minute, 2*time.Second, "blocked lines for app03/blocked and app03/chain, app09 on the Gateway https listener", func() (bool, string) {
		sr := r.status(t)
		_, annotation := labBlockedLines(sr)
		shared, state := r.app09Shared(t)
		return annotation && slices.Contains(sr.Blocked, chain.status()) && shared, labStatusString(sr) + "; " + state
	})

	sr := r.status(t)
	_, state := r.app09Shared(t)
	labStepLog(t, "blocked: status under hold %s", labStatusString(sr))
	labStepLog(t, "blocked: app09 %s", state)

	grpc, _ := labBlockedLines(sr)
	require.False(t, grpc, labStatusString(sr))
	require.Empty(t, labLinesFor(sr, "app09/"), labStatusString(sr))

	r.checkGrants(t, "with app09", "app02", "app08", "app09", "app14", "app20")

	r.checkChain(t, &chain)

	r.setParams(t, "migration", routerMigrationAuto)
	auto := time.Now()

	split := map[string]string{"router": routerTypeNginx, "router-extra": routerTypeNginx, "router-internal": routerTypeEnvoy}
	at := r.waitServing(t, split, 3*time.Minute)

	labStepLog(t, "blocked: router-internal on envoy %s after migration=auto, status %s", at.Sub(auto).Round(100*time.Millisecond), labStatusString(r.status(t)))

	for time.Since(at) < 60*time.Second {
		require.Equal(t, split, r.serving(t))
		time.Sleep(2 * time.Second)
	}

	sr = r.status(t)
	grpc, annotation := labBlockedLines(sr)
	require.True(t, !grpc && annotation, labStatusString(sr))
	require.Contains(t, sr.Blocked, chain.status(), labStatusString(sr))
	public := labGateway(sr, "public")
	require.NotNil(t, public, labStatusString(sr))
	require.GreaterOrEqual(t, public.Blocked, 1, labStatusString(sr))
	require.Equal(t, routerTypeNginx, public.Serving, labStatusString(sr))

	labStepLog(t, "blocked: 60s under auto, router and router-extra stayed on nginx, status %s", labStatusString(sr))

	r.setParams(t, "migration", routerMigrationForce)
	forced := time.Now()

	r.waitServing(t, labAll(routerTypeEnvoy), 3*time.Minute)
	labStepLog(t, "blocked: every router Service on envoy %s after migration=force", time.Since(forced).Round(100*time.Millisecond))

	r.waitEndpoints(t, []string{"router", "router-extra"}, routerTypeEnvoy)
	labStepLog(t, "blocked: EndpointSlices of router and router-extra on envoy %s after migration=force", time.Since(forced).Round(100*time.Millisecond))
	time.Sleep(3 * time.Second)

	sr = r.status(t)
	grpc, annotation = labBlockedLines(sr)
	require.True(t, !grpc && annotation, labStatusString(sr))
	labStepLog(t, "blocked: status under force %s", labStatusString(sr))

	r.checkLiveRequest(t, routerGatewayInternal, auto)
	r.checkLiveRequest(t, routerGatewayPublic, forced)

	router := r.nodePorts["router"]
	httpAddr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(router[0])))
	httpsAddr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(router[1])))
	src := &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 51000}
	blocked := "blocked.app03." + r.p.Domain

	for _, c := range []struct{ scheme, addr, host string }{
		{"https", httpsAddr, r.apps["app01"]},
		{"https", httpsAddr, r.apps["app03"]},
		{"http", httpAddr, blocked},
	} {
		status, _, body, err := labProxyRequest(c.addr, c.host, c.scheme, "/", src)
		if err != nil {
			r.logEndpoints(t, "router")
			q := labOnce(&labTarget{Addr: c.addr, Host: c.host, Scheme: c.scheme, Path: "/"})
			labStepLog(t, "proxy protocol %s://%s failed: %v; the same request without the header: class %s status %d router %q err %q", c.scheme, c.host, err, q.Class, q.Status, q.Router, q.Err)
		}
		require.NoError(t, err, "%s://%s with a PROXY header", c.scheme, c.host)

		headers := labEchoHeaders(t, body)
		labStepLog(t, "proxy protocol %s://%s: status %d X-Forwarded-For %v X-Real-Ip %v router %s", c.scheme, c.host, status, headers["X-Forwarded-For"], headers["X-Real-Ip"], requestRouter([]byte(body)))

		require.Equal(t, 200, status, "%s://%s", c.scheme, c.host)
		require.Equal(t, []string{"203.0.113.7"}, headers["X-Forwarded-For"], "%s://%s", c.scheme, c.host)
		require.Equal(t, []string{"203.0.113.7"}, headers["X-Real-Ip"], "%s://%s", c.scheme, c.host)
		require.Equal(t, routerTypeEnvoy, requestRouter([]byte(body)), "%s://%s", c.scheme, c.host)
	}

	status, header, _, err := labProxyRequest(httpAddr, r.apps["app03"], "http", "/", src)
	require.NoError(t, err)
	labStepLog(t, "proxy protocol http://%s: status %d location %s", r.apps["app03"], status, header.Get("Location"))
	require.Equal(t, 308, status)
	require.True(t, strings.HasPrefix(header.Get("Location"), "https://"+r.apps["app03"]), header.Get("Location"))

	for _, c := range []struct{ scheme, addr string }{{"https", httpsAddr}, {"http", httpAddr}} {
		status, _, _, err := labProxyRequest(c.addr, r.apps["app01"], c.scheme, "/", nil)
		class := labClassify(err)
		labStepLog(t, "proxy protocol %s without the header: status %d class %s err %v", c.scheme, status, class, err)
		require.Error(t, err, c.scheme)
		require.Contains(t, []string{"reset", "eof", "tls"}, class, "%s: %v", c.scheme, err)
	}

	r.setParams(t, "proxy_protocol", "false")

	labEventually(t, time.Minute, time.Second, "client traffic policies without proxyProtocol", func() (bool, string) {
		for _, name := range []string{routerGatewayPublic, routerGatewayPublic + "-http"} {
			u, err := r.object("ClientTrafficPolicy", r.p.Namespace, name)
			if err != nil {
				return false, err.Error()
			}
			if _, found, _ := unstructured.NestedFieldNoCopy(u.Object, "spec", "proxyProtocol"); found {
				return false, name + " still sets proxyProtocol"
			}
		}
		return true, ""
	})

	time.Sleep(15 * time.Second)

	for _, node := range r.nodes {
		for _, tg := range []labTarget{
			{Addr: net.JoinHostPort(node, strconv.Itoa(int(router[0]))), Host: blocked, Scheme: "http", Path: "/"},
			{Addr: net.JoinHostPort(node, strconv.Itoa(int(router[1]))), Host: r.apps["app01"], Scheme: "https", Path: "/"},
		} {
			q := labOnce(&tg)
			labStepLog(t, "proxy protocol off: %s via %s: class %s status %d router %s", labTargetKey(&tg), tg.Addr, q.Class, q.Status, q.Router)
			require.Equal(t, "ok", q.Class, "%s via %s: %s", labTargetKey(&tg), tg.Addr, q.Err)
			require.Equal(t, routerTypeEnvoy, q.Router, "%s via %s", labTargetKey(&tg), tg.Addr)
		}
	}

	app09Cert := r.secretCert(t, r.p.AppNamespace("app09"), "cert-web-domains")

	for _, host := range []string{"a.app09.lab.test", "b.app09.lab.test"} {
		res := labH2Check(httpsAddr, host, true)
		labStepLog(t, "blocked: app09 grpc via %s https://%s/: %s", httpsAddr, host, res.String())
		require.True(t, res.ok(routerTypeEnvoy, true), "%s: %s", host, res.String())
		require.NotNil(t, res.Leaf, host)
		require.Equal(t, labLeaf(app09Cert).Raw, res.Leaf.Raw, host)
	}

	r.setParams(t, "type", routerTypeNginx, "migration", routerMigrationAuto)

	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(r.p.AppNamespace("app03")).Delete(r.ctx(), "blocked", am.DeleteOptions{}))
	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(r.p.AppNamespace("app03")).Delete(r.ctx(), labChain, am.DeleteOptions{}))
	require.NoError(t, r.p.Cluster.CoreV1().Namespaces().Delete(r.ctx(), r.p.AppNamespace("app09"), am.DeleteOptions{}))

	observed := r.waitServing(t, labAll(routerTypeNginx), 90*time.Second)
	labStepLog(t, "blocked: back on nginx, status %s", labStatusString(r.status(t)))

	return observed
}

func (r *labRack) app09Shared(t *testing.T) (bool, string) {
	t.Helper()

	ns := r.p.AppNamespace("app09")
	ref := ns + "/cert-web-domains"

	gw, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	if err != nil {
		return false, err.Error()
	}

	refs := labGatewayRefsOf(gw)
	_, overlapping, resolved := labGatewayListener(gw, "https")
	ok := slices.Contains(refs, ref) && resolved && len(labOverlappingCertificates(overlapping)) == 0
	states := []string{fmt.Sprintf("Gateway refs %v resolved %t overlapping %q", refs, resolved, overlapping)}

	route, err := r.routeObject(ns, "web-https")
	if err != nil {
		return false, err.Error()
	}

	hostnames, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	ok = ok && route.GetKind() == "GRPCRoute" && slices.Contains(labParents(route), "Gateway/"+routerGatewayPublic+"/https") && r.routeAccepted(route)
	states = append(states, fmt.Sprintf("%s %s parents %v hostnames %v accepted %t", route.GetKind(), route.GetName(), labParents(route), hostnames, r.routeAccepted(route)))

	for _, host := range []string{"a.app09.lab.test", "b.app09.lab.test"} {
		_, err := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, host))
		ok = ok && ae.IsNotFound(err) && slices.Contains(hostnames, host)
		states = append(states, fmt.Sprintf("ListenerSet for %s: %v", host, err))
	}

	return ok, strings.Join(states, "; ")
}

type labChainCase struct {
	labDefaultCase
	root []byte
}

func (r *labRack) createChainFixture(t *testing.T) labChainCase {
	t.Helper()

	ns := r.p.AppNamespace("app03")
	host := r.certificateHost(labChain)

	chain, key, root, err := labChainCertificate(host)
	require.NoError(t, err)

	r.createTLSSecretPEM(t, ns, labChainCert, chain, key)
	r.createPathIngress(t, ns, labChain, host, "/", "web", 8080, labChainCert)

	line := fmt.Sprintf("certificate %s for %s has an expired certificate in its chain", labChainCert, host)

	return labChainCase{labDefaultCase: labDefaultCase{labChain, labChainCert, host, line, chain}, root: root}
}

func (r *labRack) checkChain(t *testing.T, c *labChainCase) {
	ns := r.p.AppNamespace("app03")

	sr := r.status(t)
	labStepLog(t, "chain %s: status lines %q", c.key(), labLinesFor(sr, c.key()+": "))
	require.Equal(t, []string{c.status()}, labLinesFor(sr, c.key()+": "), labStatusString(sr))
	require.Contains(t, sr.Blocked, c.status())

	_, err := r.object("ListenerSet", ns, listenerSetName(routerGatewayPublic, c.host))
	require.True(t, ae.IsNotFound(err), "%s: ListenerSet for %s: %v", c.key(), c.host, err)

	https, err := r.object("HTTPRoute", ns, c.ingress+"-https")
	require.NoError(t, err)
	labStepLog(t, "chain %s: %s parents %v accepted %t", c.key(), https.GetName(), labParents(https), r.routeAccepted(https))
	require.Equal(t, []string{"Gateway/" + routerGatewayPublic + "/https"}, labParents(https))

	leaf, intermediate := labLeaf(c.nginxLeaf), labLeaf(bytes.TrimPrefix(c.nginxLeaf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: labLeaf(c.nginxLeaf).Raw})))
	labStepLog(t, "chain %s: tls.crt leaf %s NotAfter %s, then %s NotAfter %s", c.key(), labLeafString(leaf), leaf.NotAfter.UTC().Format(time.RFC3339), labLeafString(intermediate), intermediate.NotAfter.UTC().Format(time.RFC3339))

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(c.root))

	addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))
	require.Equal(t, routerTypeNginx, r.serving(t)["router"])

	var q labTLSResult

	labEventually(t, 30*time.Second, time.Second, "nginx serves https://"+c.host+" to a verifying client", func() (bool, string) {
		q = labTLSGetConfig(addr, &tls.Config{RootCAs: roots, ServerName: c.host, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}, c.host, "/")
		return q.Err == "" && q.Status == 200 && requestRouter([]byte(q.Body)) == routerTypeNginx && q.presents(c.nginxLeaf), q.String()
	})

	labStepLog(t, "chain %s nginx https://%s/ verified against the lab root: %s", c.key(), c.host, q)
}

func (r *labRack) waitEndpoints(t *testing.T, services []string, router string) {
	t.Helper()

	_, https := routerTargetPorts(router)

	labEventually(t, time.Minute, 200*time.Millisecond, "EndpointSlices of "+strings.Join(services, ", ")+" on "+router, func() (bool, string) {
		for _, name := range services {
			list, err := r.p.Cluster.DiscoveryV1().EndpointSlices(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "kubernetes.io/service-name=" + name})
			if err != nil {
				return false, err.Error()
			}

			ready := 0

			for i := range list.Items {
				s := &list.Items[i]
				if len(s.Endpoints) == 0 {
					continue
				}

				for _, p := range s.Ports {
					if p.Name != nil && *p.Name == "https" && (p.Port == nil || *p.Port != https.IntVal) {
						return false, fmt.Sprintf("%s: EndpointSlice %s https port %v", name, s.Name, p.Port)
					}
				}

				for _, e := range s.Endpoints {
					if e.Conditions.Ready == nil || *e.Conditions.Ready {
						ready++
					}
				}
			}

			if ready == 0 {
				return false, name + ": no ready endpoint"
			}
		}

		return true, ""
	})
}

func (r *labRack) logEndpoints(t *testing.T, service string) {
	t.Helper()

	list, err := r.p.Cluster.DiscoveryV1().EndpointSlices(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "kubernetes.io/service-name=" + service})
	if err != nil {
		labStepLog(t, "EndpointSlices of %s: %v", service, err)
		return
	}

	for i := range list.Items {
		s := &list.Items[i]

		ports := []string{}
		for _, p := range s.Ports {
			if p.Name != nil && p.Port != nil {
				ports = append(ports, fmt.Sprintf("%s=%d", *p.Name, *p.Port))
			}
		}

		endpoints := []string{}
		for _, e := range s.Endpoints {
			pod := ""
			if e.TargetRef != nil {
				pod = e.TargetRef.Name
			}
			endpoints = append(endpoints, fmt.Sprintf("%v %s ready=%v", e.Addresses, pod, e.Conditions.Ready != nil && *e.Conditions.Ready))
		}

		labStepLog(t, "EndpointSlice %s of %s: ports %v endpoints %v", s.Name, service, ports, endpoints)
	}
}

func (r *labRack) uninstallLeft(t *testing.T) []string {
	left := []string{}

	kinds := make([]string, 0, len(routerGatewayGVRs))
	for kind := range routerGatewayGVRs {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)

	for _, kind := range kinds {
		list, err := r.dyn.Resource(routerGatewayGVRs[kind]).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		if err != nil {
			left = append(left, fmt.Sprintf("%s: %v", kind, err))
			continue
		}
		for i := range list.Items {
			left = append(left, fmt.Sprintf("%s %s/%s", kind, list.Items[i].GetNamespace(), list.Items[i].GetName()))
		}
	}

	if _, err := r.dyn.Resource(routerGatewayGVRs["GatewayClass"]).Get(r.ctx(), routerGatewayClassName, am.GetOptions{}); !ae.IsNotFound(err) {
		left = append(left, fmt.Sprintf("GatewayClass %s (%v)", routerGatewayClassName, err))
	}

	ds, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	for i := range ds.Items {
		d := &ds.Items[i]
		if d.Name == routerGatewayDeployment || d.Labels[routerGatewayOwnerName] != "" {
			left = append(left, "Deployment "+d.Name)
		}
	}

	pdbs, err := r.p.Cluster.PolicyV1().PodDisruptionBudgets(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	for i := range pdbs.Items {
		if strings.HasPrefix(pdbs.Items[i].Labels["service"], "envoy-gateway") {
			left = append(left, "PodDisruptionBudget "+pdbs.Items[i].Name)
		}
	}

	for _, name := range routerGatewayControllerSecrets {
		if _, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{}); !ae.IsNotFound(err) {
			left = append(left, fmt.Sprintf("Secret %s (%v)", name, err))
		}
	}

	if _, err := r.p.Cluster.CoreV1().ConfigMaps(r.p.Namespace).Get(r.ctx(), routerStatusConfigMap, am.GetOptions{}); !ae.IsNotFound(err) {
		left = append(left, fmt.Sprintf("ConfigMap %s (%v)", routerStatusConfigMap, err))
	}

	leases, err := r.p.Cluster.CoordinationV1().Leases(r.p.Namespace).List(r.ctx(), am.ListOptions{})
	require.NoError(t, err)

	for i := range leases.Items {
		l := &leases.Items[i]

		switch l.Name {
		case routerGatewayLeaseName, "convox-k8s-deployment", "ingress-nginx-leader", "ingress-nginx-internal-leader":
		default:
			holder, renewed := "", ""
			if l.Spec.HolderIdentity != nil {
				holder = *l.Spec.HolderIdentity
			}
			if l.Spec.RenewTime != nil {
				renewed = l.Spec.RenewTime.UTC().Format(time.RFC3339Nano)
			}
			left = append(left, fmt.Sprintf("Lease %s (holder %q, created %s, renewed %s)", l.Name, holder, l.CreationTimestamp.UTC().Format(time.RFC3339), renewed))
		}
	}

	return left
}

func (r *labRack) stepUninstall(t *testing.T, observed time.Time) {
	require.False(t, observed.IsZero(), "the go back step did not record when nginx served")

	for _, name := range []string{labMirrorPublic, labMirrorInternal} {
		require.NoError(t, r.p.Cluster.CoreV1().Services(r.p.Namespace).Delete(r.ctx(), name, am.DeleteOptions{}))
	}

	grants := r.referenceGrants(t)
	labStepLog(t, "uninstall: ReferenceGrants before %v", grants)
	require.NotEmpty(t, grants)

	r.requireBudgetsKept(t, "before the uninstall")

	_, stop := startLabLoad(t, r.targets, 200)

	time.Sleep(time.Until(observed.Add(routerGatewayDrain - 15*time.Second)))

	_, err := r.object("Gateway", r.p.Namespace, routerGatewayPublic)
	require.NoError(t, err, "Gateway router deleted before the drain ended")
	labStepLog(t, "Gateway router present at drain-15s, status %s", labStatusString(r.status(t)))

	deadline := observed.Add(routerGatewayDrain + 4*time.Minute)

	var left []string

	for {
		left = r.uninstallLeft(t)
		if len(left) == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(2 * time.Second)
	}

	labStepLog(t, "uninstall finished %s after nginx served, left %v", time.Since(observed).Round(time.Second), left)

	res := stop()
	writeLabCSV(t, "uninstall", res)
	labStepLog(t, "uninstall %s", res.Summary())
	labStepLog(t, "uninstall %s", res.TargetSummary("http", r.apps["app05"]))

	require.Empty(t, left)

	grants = r.referenceGrants(t)
	labStepLog(t, "uninstall: ReferenceGrants after %v", grants)
	require.Empty(t, grants)

	crds, err := r.dyn.Resource(labCRDGVR).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel + "=" + routerGatewayCRDLabelValue})
	require.NoError(t, err)
	require.Len(t, crds.Items, 18)

	_, err = r.dyn.Resource(labVAPGVR).Get(r.ctx(), "safe-upgrades.gateway.networking.k8s.io", am.GetOptions{})
	require.NoError(t, err)

	_, err = r.dyn.Resource(labVAPGVR.GroupVersion().WithResource("validatingadmissionpolicybindings")).Get(r.ctx(), "safe-upgrades.gateway.networking.k8s.io", am.GetOptions{})
	require.NoError(t, err)

	r.requireCacheSynced(t)

	_, err = r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)

	_, err = r.p.Cluster.AppsV1().Deployments(r.p.Namespace).Get(r.ctx(), routerGatewayDeployment, am.GetOptions{})
	require.True(t, ae.IsNotFound(err), "deployment %s: %v", routerGatewayDeployment, err)

	_, err = r.p.Cluster.CoreV1().ConfigMaps(r.p.Namespace).Get(r.ctx(), routerStatusConfigMap, am.GetOptions{})
	require.True(t, ae.IsNotFound(err), "configmap %s: %v", routerStatusConfigMap, err)

	require.Nil(t, r.status(t))
	require.Empty(t, res.Failed(), res.Summary())

	for _, name := range labRouterServices {
		svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, r.selectors[name], svc.Spec.Selector, name)
		require.True(t, r.servingPorts(svc, routerTypeNginx), name)
	}

	require.Equal(t, r.nodePorts, r.routerNodePorts(t))

	for _, ns := range r.namespaces {
		cms, err := r.p.Cluster.CoreV1().ConfigMaps(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		require.NoError(t, err)
		require.Empty(t, cms.Items)

		secrets, err := r.p.Cluster.CoreV1().Secrets(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		require.NoError(t, err)
		require.Empty(t, secrets.Items)

		svcs, err := r.p.Cluster.CoreV1().Services(ns).List(r.ctx(), am.ListOptions{LabelSelector: routerGatewayLabel})
		require.NoError(t, err)
		require.Empty(t, svcs.Items, "services labeled %s in %s", routerGatewayLabel, ns)
	}
}
