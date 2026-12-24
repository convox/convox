package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const (
	routerGatewayRackKey         = "rack"
	routerGatewayRewriteAttempts = 3
)

var routerGatewayGVRs = map[string]schema.GroupVersionResource{
	"GatewayClass":         {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"},
	"Gateway":              {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"},
	"ListenerSet":          {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "listenersets"},
	"HTTPRoute":            {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
	"GRPCRoute":            {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "grpcroutes"},
	"EnvoyProxy":           {Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: "envoyproxies"},
	"ClientTrafficPolicy":  {Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: "clienttrafficpolicies"},
	"BackendTrafficPolicy": {Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: "backendtrafficpolicies"},
	"SecurityPolicy":       {Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: "securitypolicies"},
	"Backend":              {Group: "gateway.envoyproxy.io", Version: "v1alpha1", Resource: "backends"},
	"ReferenceGrant":       {Group: "gateway.networking.k8s.io", Version: "v1", Resource: "referencegrants"},
}

var routerGatewayStaleKinds = []string{"HTTPRoute", "GRPCRoute", "ListenerSet", "Backend", "BackendTrafficPolicy", "SecurityPolicy", "ReferenceGrant"}

func routerGatewayRank(kind string) int {
	switch kind {
	case "EnvoyProxy":
		return 0
	case "GatewayClass", "ReferenceGrant":
		return 1
	case "Gateway":
		return 2
	case "ClientTrafficPolicy":
		return 3
	case "BackendTrafficPolicy", "SecurityPolicy", "Backend":
		return 4
	case "ListenerSet":
		return 5
	case "HTTPRoute", "GRPCRoute":
		return 6
	}

	return 7
}

func routerGatewayIsRoute(kind string) bool {
	return kind == "HTTPRoute" || kind == "GRPCRoute"
}

func routerGatewayObjectHash(u *unstructured.Unstructured) string {
	annotations := map[string]string{}
	for k, v := range u.GetAnnotations() {
		if k != routerGatewayHashAnnotation {
			annotations[k] = v
		}
	}

	data, err := json.Marshal(map[string]interface{}{
		"labels":      u.GetLabels(),
		"annotations": annotations,
		"spec":        u.Object["spec"],
	})
	if err != nil {
		data = []byte(fmt.Sprintf("%#v", u.Object))
	}

	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func routerGatewayObjectKey(kind, namespace, name string) string {
	return kind + "/" + namespace + "/" + name
}

func routerGatewayIngressOf(u *unstructured.Unstructured) string {
	if key := u.GetAnnotations()[routerIngressAnnotation]; key != "" {
		return key
	}

	return routerGatewayRackKey
}

func routerGatewayFirstLine(s string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)

	if r := []rune(line); len(r) > n {
		return string(r[:n])
	}

	return line
}

func routerGatewayRefused(err error) bool {
	return ae.IsInvalid(err) || ae.IsForbidden(err) || ae.IsBadRequest(err) || ae.IsAlreadyExists(err)
}

func (p *Provider) routerGatewayResource(gvr schema.GroupVersionResource, namespace string) dynamic.ResourceInterface {
	if namespace == "" {
		return p.DynamicClient.Resource(gvr)
	}

	return p.DynamicClient.Resource(gvr).Namespace(namespace)
}

type routerGatewayWrites struct {
	rejected map[string][]string
	failed   map[string]bool
	involved map[string]bool
	first    error
}

func newRouterGatewayWrites() *routerGatewayWrites {
	return &routerGatewayWrites{rejected: map[string][]string{}, failed: map[string]bool{}, involved: map[string]bool{}}
}

func (w *routerGatewayWrites) record(u *unstructured.Unstructured, err error) {
	kind := u.GetKind()
	ingress := routerGatewayIngressOf(u)

	if routerGatewayRefused(err) {
		msg := fmt.Sprintf("%s %s was rejected: %s", kind, u.GetName(), routerGatewayFirstLine(err.Error(), 200))
		fmt.Printf("ns=router_gateway at=apply_rejected kind=%s namespace=%s name=%s error=%q\n", kind, u.GetNamespace(), u.GetName(), err)
		w.rejected[ingress] = append(w.rejected[ingress], msg)
		w.involved[ingress] = true
	} else {
		fmt.Printf("ns=router_gateway at=apply_error kind=%s namespace=%s name=%s error=%q\n", kind, u.GetNamespace(), u.GetName(), err)
		if w.first == nil {
			w.first = fmt.Errorf("%s %s/%s: %w", kind, u.GetNamespace(), u.GetName(), err)
		}
	}

	switch kind {
	case "ListenerSet", "Backend":
		w.failed[routerGatewayObjectKey(kind, u.GetNamespace(), u.GetName())] = true
	case "SecurityPolicy", "BackendTrafficPolicy":
		for _, ref := range routerGatewayPolicyTargets(u) {
			w.failed[ref] = true
		}
	}
}

func (p *Provider) routerGatewayApply(ctx context.Context, st *routerGatewayState, desired []*unstructured.Unstructured, observed map[string]string) (map[string][]string, error) {
	w := newRouterGatewayWrites()

	if err := ctx.Err(); err != nil {
		return w.rejected, err
	}

	if p.DynamicClient == nil {
		return w.rejected, errors.New("dynamic client unavailable")
	}

	objects := make([]*unstructured.Unstructured, 0, len(desired))
	wanted := map[string]bool{}

	for _, u := range desired {
		if u == nil {
			continue
		}
		objects = append(objects, u)
		wanted[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] = true
	}

	slices.SortStableFunc(objects, func(a, b *unstructured.Unstructured) int {
		return routerGatewayRank(a.GetKind()) - routerGatewayRank(b.GetKind())
	})

	var held map[string]bool

	for _, u := range objects {
		kind := u.GetKind()
		ingress := routerGatewayIngressOf(u)

		if routerGatewayIsRoute(kind) {
			if held == nil {
				held = routerGatewayHeldIngresses(objects, w.failed)
			}
			if held[ingress] {
				w.involved[ingress] = true
				continue
			}
		}

		if err := ctx.Err(); err != nil {
			return w.rejected, err
		}

		changed, err := p.routerGatewayWrite(ctx, st, u)
		if err != nil {
			w.record(u, err)
			continue
		}

		if changed && routerGatewayIsRoute(kind) {
			routerGatewayRouteChanged(st, u.GetLabels()[routerGatewayLabel])
		}
	}

	if w.first != nil {
		return w.rejected, w.first
	}

	return w.rejected, p.routerGatewayFinish(ctx, st, objects, wanted, w.involved, observed)
}

func (p *Provider) routerGatewayFinish(ctx context.Context, st *routerGatewayState, objects []*unstructured.Unstructured, wanted, involved map[string]bool, observed map[string]string) error {
	if err := p.routerGatewayDeleteStale(ctx, st, wanted, involved); err != nil {
		return err
	}

	if err := p.routerGatewayDeleteStaleCopies(ctx, st, objects); err != nil {
		return err
	}

	translated := make(map[string]string, len(observed))
	for k, v := range observed {
		translated[k] = v
	}
	st.translated = translated

	return nil
}

func routerGatewayRouteChanged(st *routerGatewayState, gateway string) {
	if st.routeChanged == nil {
		st.routeChanged = map[string]time.Time{}
	}

	now := time.Now
	if st.now != nil {
		now = st.now
	}

	st.routeChanged[gateway] = now()
}

func routerGatewayHeldIngresses(objects []*unstructured.Unstructured, failed map[string]bool) map[string]bool {
	held := map[string]bool{}

	if len(failed) == 0 {
		return held
	}

	for _, u := range objects {
		if !routerGatewayIsRoute(u.GetKind()) {
			continue
		}

		if failed[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] {
			held[routerGatewayIngressOf(u)] = true
			continue
		}

		for _, ref := range routerGatewayRouteRefs(u) {
			if failed[ref] {
				held[routerGatewayIngressOf(u)] = true
				break
			}
		}
	}

	return held
}

func routerGatewayRouteRefs(u *unstructured.Unstructured) []string {
	refs := []string{}

	ref := func(m map[string]interface{}, kind string) {
		if k, _ := m["kind"].(string); k != kind {
			return
		}

		name, _ := m["name"].(string)
		namespace, _ := m["namespace"].(string)
		if namespace == "" {
			namespace = u.GetNamespace()
		}

		refs = append(refs, routerGatewayObjectKey(kind, namespace, name))
	}

	for _, parent := range routerNestedMaps(u.Object, "spec", "parentRefs") {
		ref(parent, "ListenerSet")
	}

	for _, rule := range routerNestedMaps(u.Object, "spec", "rules") {
		for _, backend := range routerNestedMaps(rule, "backendRefs") {
			ref(backend, "Backend")
		}
	}

	return refs
}

func routerGatewayPolicyTargets(u *unstructured.Unstructured) []string {
	refs := []string{}

	for _, target := range routerNestedMaps(u.Object, "spec", "targetRefs") {
		kind, _ := target["kind"].(string)
		name, _ := target["name"].(string)
		refs = append(refs, routerGatewayObjectKey(kind, u.GetNamespace(), name))
	}

	return refs
}

func (p *Provider) routerGatewayWrite(ctx context.Context, st *routerGatewayState, u *unstructured.Unstructured) (bool, error) {
	gvr, ok := routerGatewayGVRs[u.GetKind()]
	if !ok {
		return false, errors.Errorf("unknown kind %s", u.GetKind())
	}

	hash := routerGatewayObjectHash(u)
	client := p.routerGatewayResource(gvr, u.GetNamespace())

	stored, err := p.routerGatewayStored(ctx, st, gvr, u.GetNamespace(), u.GetName())
	if err != nil {
		return false, err
	}

	if stored == nil {
		c := u.DeepCopy()
		annotations := c.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[routerGatewayHashAnnotation] = hash
		c.SetAnnotations(annotations)

		if err := ctx.Err(); err != nil {
			return false, err
		}

		_, err := client.Create(ctx, c, am.CreateOptions{FieldManager: routerGatewayFieldManager})
		if !ae.IsAlreadyExists(err) {
			return err == nil, err
		}

		stored, err = client.Get(ctx, u.GetName(), am.GetOptions{})
		if err != nil {
			return false, err
		}
	}

	if _, ok := stored.GetLabels()[routerGatewayLabel]; !ok {
		return false, ae.NewAlreadyExists(gvr.GroupResource(), u.GetName())
	}

	if stored.GetAnnotations()[routerGatewayHashAnnotation] == hash {
		return false, nil
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	if _, err := client.Update(ctx, routerGatewayMerged(stored, u, hash), am.UpdateOptions{FieldManager: routerGatewayFieldManager}); err != nil {
		return false, err
	}

	return true, nil
}

func (p *Provider) routerGatewayRewrite(ctx context.Context, u *unstructured.Unstructured, dryRun bool) (bool, error) {
	gvr, ok := routerGatewayGVRs[u.GetKind()]
	if !ok {
		return false, errors.Errorf("unknown kind %s", u.GetKind())
	}

	hash := routerGatewayObjectHash(u)
	client := p.routerGatewayResource(gvr, u.GetNamespace())

	var dry []string
	if dryRun {
		dry = []string{am.DryRunAll}
	}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		stored, err := client.Get(ctx, u.GetName(), am.GetOptions{})
		if ae.IsNotFound(err) {
			c := u.DeepCopy()
			annotations := c.GetAnnotations()
			if annotations == nil {
				annotations = map[string]string{}
			}
			annotations[routerGatewayHashAnnotation] = hash
			c.SetAnnotations(annotations)

			_, err = client.Create(ctx, c, am.CreateOptions{FieldManager: routerGatewayFieldManager, DryRun: dry})
			return err == nil, err
		}
		if err != nil {
			return false, err
		}

		if _, ok := stored.GetLabels()[routerGatewayLabel]; !ok {
			return false, ae.NewAlreadyExists(gvr.GroupResource(), u.GetName())
		}

		if stored.GetAnnotations()[routerGatewayHashAnnotation] == hash {
			return false, nil
		}

		_, err = client.Update(ctx, routerGatewayMerged(stored, u, hash), am.UpdateOptions{FieldManager: routerGatewayFieldManager, DryRun: dry})
		if ae.IsConflict(err) && attempt < routerGatewayRewriteAttempts {
			continue
		}

		return err == nil, err
	}
}

func (p *Provider) routerGatewayStored(ctx context.Context, st *routerGatewayState, gvr schema.GroupVersionResource, namespace, name string) (*unstructured.Unstructured, error) {
	if store := st.stores[gvr]; store != nil && namespace != "" {
		item, exists, err := store.GetByKey(namespace + "/" + name)
		if err != nil {
			return nil, errors.WithStack(err)
		}
		if !exists {
			return nil, nil
		}

		u, ok := item.(*unstructured.Unstructured)
		if !ok {
			return nil, errors.Errorf("unexpected %T in %s cache", item, gvr.Resource)
		}

		return u, nil
	}

	u, err := p.routerGatewayResource(gvr, namespace).Get(ctx, name, am.GetOptions{})
	if ae.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return u, nil
}

func routerGatewayMerged(stored, desired *unstructured.Unstructured, hash string) *unstructured.Unstructured {
	out := desired.DeepCopy()

	out.SetResourceVersion(stored.GetResourceVersion())
	out.SetFinalizers(stored.GetFinalizers())

	labels := map[string]string{}
	for k, v := range stored.GetLabels() {
		labels[k] = v
	}
	for k, v := range desired.GetLabels() {
		labels[k] = v
	}
	out.SetLabels(labels)

	annotations := map[string]string{}
	for k, v := range stored.GetAnnotations() {
		annotations[k] = v
	}
	for k, v := range desired.GetAnnotations() {
		annotations[k] = v
	}
	annotations[routerGatewayHashAnnotation] = hash
	out.SetAnnotations(annotations)

	return out
}

func (p *Provider) routerGatewayDeleteStale(ctx context.Context, st *routerGatewayState, wanted, involved map[string]bool) error {
	stale := []*unstructured.Unstructured{}

	for _, kind := range routerGatewayStaleKinds {
		items, err := p.routerGatewayLabeled(ctx, st, routerGatewayGVRs[kind])
		if err != nil {
			return err
		}

		for _, u := range items {
			if _, ok := u.GetLabels()[routerGatewayLabel]; !ok || u.GetDeletionTimestamp() != nil {
				continue
			}
			if wanted[routerGatewayObjectKey(kind, u.GetNamespace(), u.GetName())] || involved[routerGatewayIngressOf(u)] {
				continue
			}

			c := u.DeepCopy()
			c.SetKind(kind)
			stale = append(stale, c)
		}
	}

	slices.SortStableFunc(stale, func(a, b *unstructured.Unstructured) int {
		if d := routerGatewayRank(b.GetKind()) - routerGatewayRank(a.GetKind()); d != 0 {
			return d
		}
		return strings.Compare(routerGatewayObjectKey(a.GetKind(), a.GetNamespace(), a.GetName()), routerGatewayObjectKey(b.GetKind(), b.GetNamespace(), b.GetName()))
	})

	var first error

	for _, u := range stale {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := p.routerGatewayResource(routerGatewayGVRs[u.GetKind()], u.GetNamespace()).Delete(ctx, u.GetName(), am.DeleteOptions{})
		switch {
		case err == nil:
			fmt.Printf("ns=router_gateway at=deleted kind=%s namespace=%s name=%s\n", u.GetKind(), u.GetNamespace(), u.GetName())
		case ae.IsNotFound(err):
		default:
			fmt.Printf("ns=router_gateway at=delete_error kind=%s namespace=%s name=%s error=%q\n", u.GetKind(), u.GetNamespace(), u.GetName(), err)
			if first == nil {
				first = fmt.Errorf("delete %s %s/%s: %w", u.GetKind(), u.GetNamespace(), u.GetName(), err)
			}
		}
	}

	return first
}

func (p *Provider) routerGatewayLabeled(ctx context.Context, st *routerGatewayState, gvr schema.GroupVersionResource) ([]*unstructured.Unstructured, error) {
	if st != nil {
		if store := st.stores[gvr]; store != nil {
			out := []*unstructured.Unstructured{}
			for _, item := range store.List() {
				if u, ok := item.(*unstructured.Unstructured); ok {
					out = append(out, u)
				}
			}
			return out, nil
		}
	}

	list, err := p.DynamicClient.Resource(gvr).List(ctx, am.ListOptions{LabelSelector: routerGatewayLabel})
	if ae.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	out := make([]*unstructured.Unstructured, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, &list.Items[i])
	}

	return out, nil
}

func routerIngressLoadBalancer(svc *corev1.Service) []networkingv1.IngressLoadBalancerIngress {
	var out []networkingv1.IngressLoadBalancerIngress

	for _, e := range svc.Status.LoadBalancer.Ingress {
		if e.IP == "" && e.Hostname == "" {
			continue
		}
		out = append(out, networkingv1.IngressLoadBalancerIngress{IP: e.IP, Hostname: e.Hostname})
	}

	return out
}

var routerGatewayIngressStatusHold = 5 * time.Minute

// cert-manager skips a Certificate without an owner and looks again only when the Ingress changes,
// so the address has to be written after that Certificate is gone.
func (p *Provider) routerGatewayUnownedCertificate(ctx context.Context, ing *networkingv1.Ingress) string {
	if p.CertManagerClient == nil || ing.Annotations[cmapi.IngressClusterIssuerNameAnnotationKey] == "" || time.Since(ing.CreationTimestamp.Time) >= routerGatewayIngressStatusHold {
		return ""
	}

	for _, tls := range ing.Spec.TLS {
		crt, err := p.CertManagerClient.CertmanagerV1().Certificates(ing.Namespace).Get(ctx, tls.SecretName, am.GetOptions{})
		if err == nil && am.GetControllerOf(crt) == nil {
			return tls.SecretName
		}
	}

	return ""
}

func (p *Provider) routerGatewayIngressStatus(ctx context.Context, ings []*networkingv1.Ingress, nginx map[string]bool, lb map[string][]networkingv1.IngressLoadBalancerIngress) error {
	var first error

	for _, ing := range ings {
		if ing == nil || !ingressInScope(ing) || len(ing.Status.LoadBalancer.Ingress) > 0 {
			continue
		}

		gw := ingressGateway(ing)
		if nginx[gw] || len(lb[gw]) == 0 {
			continue
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if name := p.routerGatewayUnownedCertificate(ctx, ing); name != "" {
			fmt.Printf("ns=router_gateway at=ingress_status_wait ingress=%s/%s certificate=%s\n", ing.Namespace, ing.Name, name)
			continue
		}

		c := ing.DeepCopy()
		c.Status.LoadBalancer.Ingress = slices.Clone(lb[gw])

		_, err := p.Cluster.NetworkingV1().Ingresses(c.Namespace).UpdateStatus(ctx, c, am.UpdateOptions{FieldManager: routerGatewayFieldManager})
		switch {
		case err == nil:
			fmt.Printf("ns=router_gateway at=ingress_status ingress=%s/%s\n", c.Namespace, c.Name)
		case ae.IsNotFound(err), ae.IsConflict(err):
			fmt.Printf("ns=router_gateway at=ingress_status_skipped ingress=%s/%s error=%q\n", c.Namespace, c.Name, err)
		default:
			fmt.Printf("ns=router_gateway at=ingress_status_error ingress=%s/%s error=%q\n", c.Namespace, c.Name, err)
			if first == nil {
				first = fmt.Errorf("ingress status %s/%s: %w", c.Namespace, c.Name, err)
			}
		}
	}

	return first
}
