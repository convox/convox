package k8s

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/pkg/errors"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type routerGatewayPassResult struct {
	plan     gatewayPlan
	desired  []*unstructured.Unstructured
	observed map[string]string
	rejected map[string][]string
}

type routerGatewayName struct {
	Namespace, Name string
}

type routerGatewayOut struct {
	gateway string
	refs    []gatewaySecretRef
	sets    []string
}

type routerGatewayMoves struct {
	in       map[string]routerGatewayName
	deferred map[string]*unstructured.Unstructured
	existing map[string]bool
	moving   map[string]bool
	routers  map[string][]string
	out      []routerGatewayOut
}

type routerGatewayPass struct {
	p        *Provider
	st       *routerGatewayState
	w        *routerGatewayWrites
	hashes   map[string]string
	results  map[string]error
	checked  map[string]string
	gateways []string
	rack     gatewayRack
	stored   map[string][]gatewaySecretRef
	hold     map[string]bool
	frozen   map[string]bool

	env      gatewayEnv
	hosts    map[string]*gatewayHost
	plan     gatewayPlan
	groups   []gatewaySharedGroup
	objects  []*unstructured.Unstructured
	moves    routerGatewayMoves
	held     map[string]bool
	complete []bool
	created  map[string]bool
	kept     map[string][]gatewaySecretRef
}

func (a *routerGatewayPass) write(ctx context.Context, u *unstructured.Unstructured) error {
	key := routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())
	hash := routerGatewayObjectHash(u)

	prev, seen := a.hashes[key]
	if seen && prev == hash {
		return a.results[key]
	}

	var changed bool
	var err error

	if seen {
		changed, err = a.p.routerGatewayRewrite(ctx, u, false)
	} else {
		changed, err = a.p.routerGatewayWrite(ctx, a.st, u)
	}

	a.hashes[key] = hash
	a.results[key] = err

	if err != nil {
		a.w.record(u, err)
		return err
	}

	if changed && routerGatewayIsRoute(u.GetKind()) {
		routerGatewayRouteChanged(a.st, u.GetLabels()[routerGatewayLabel])
	}

	return nil
}

func (a *routerGatewayPass) check(ctx context.Context, u *unstructured.Unstructured) error {
	key := routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())
	hash := routerGatewayObjectHash(u)

	if prev, seen := a.hashes[key]; seen && prev == hash {
		return a.results[key]
	}

	if a.checked[key] == hash {
		return nil
	}

	if stored := routerGatewayStoreGet(a.st, u.GetKind(), u.GetNamespace(), u.GetName()); stored != nil && stored.GetAnnotations()[routerGatewayHashAnnotation] == hash {
		return nil
	}

	if _, err := a.p.routerGatewayRewrite(ctx, u, true); err != nil {
		a.hashes[key] = hash
		a.results[key] = err
		a.w.record(u, err)
		return err
	}

	a.checked[key] = hash

	return nil
}

func (a *routerGatewayPass) checkMoves(ctx context.Context, pending []*unstructured.Unstructured) error {
	for _, u := range pending {
		ingress := routerGatewayIngressOf(u)
		if !routerGatewayIsRoute(u.GetKind()) || !a.moves.moving[ingress] || a.held[ingress] {
			continue
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		union, _ := routerGatewayUnionRoute(a.st, u)
		_ = a.check(ctx, union)
	}

	planRack := a.rack
	planRack.Certificates = a.plan.Certificates

	for _, gw := range a.gateways {
		if a.frozen[gw] || slices.Equal(a.plan.Certificates[gw], a.stored[gw]) {
			continue
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if a.check(ctx, gatewayResource(planRack, gw)) != nil {
			a.frozen[gw] = true
		}
	}

	return nil
}

func (a *routerGatewayPass) ok(u *unstructured.Unstructured) bool {
	key := routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())
	_, seen := a.hashes[key]

	return seen && a.results[key] == nil
}

func (a *routerGatewayPass) routesOK(ingress string) bool {
	if a.held[ingress] {
		return false
	}

	for _, u := range a.objects {
		if !routerGatewayIsRoute(u.GetKind()) || routerGatewayIngressOf(u) != ingress {
			continue
		}
		if a.results[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] != nil {
			return false
		}
	}

	return true
}

func (a *routerGatewayPass) grantsOK(gw, namespace string) bool {
	for _, u := range a.objects {
		if u.GetKind() != "ReferenceGrant" || u.GetNamespace() != namespace || u.GetLabels()[routerGatewayLabel] != gw {
			continue
		}
		if a.results[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] != nil {
			return false
		}
	}

	return true
}

func (a *routerGatewayPass) added(g *gatewaySharedGroup) bool {
	return slices.ContainsFunc(g.Refs, func(r gatewaySecretRef) bool { return !slices.Contains(a.stored[g.Gateway], r) })
}

func (a *routerGatewayPass) hostRoutesOK(host string) bool {
	for _, ingress := range a.moves.routers[host] {
		if !a.routesOK(ingress) {
			return false
		}
	}

	return true
}

func (a *routerGatewayPass) blocked(g *gatewaySharedGroup) bool {
	if a.frozen[g.Gateway] && a.added(g) {
		return true
	}

	for _, r := range g.Refs {
		if r.Namespace != a.env.RackNamespace && !slices.Contains(a.stored[g.Gateway], r) && !a.grantsOK(g.Gateway, r.Namespace) {
			return true
		}
	}

	for _, host := range g.Hosts {
		if _, ok := a.moves.in[host]; ok && !a.hostRoutesOK(host) {
			return true
		}
	}

	return false
}

func (a *routerGatewayPass) holdBlocked() bool {
	grew := false

	for i := range a.groups {
		g := &a.groups[i]
		if !slices.Contains(a.gateways, g.Gateway) || !a.added(g) || !a.blocked(g) {
			continue
		}

		for _, fp := range g.Fingerprints {
			if key := gatewayHoldKey(g.Gateway, fp); !a.hold[key] {
				a.hold[key] = true
				grew = true
			}
		}
	}

	return grew
}

func (a *routerGatewayPass) movesDone(ingress string) bool {
	for i := range a.groups {
		for _, host := range a.groups[i].Hosts {
			if _, ok := a.moves.in[host]; ok && slices.Contains(a.moves.routers[host], ingress) && !a.complete[i] {
				return false
			}
		}
	}

	for key, u := range a.moves.deferred {
		if slices.Contains(a.moves.routers[routerGatewayHostKey(u)], ingress) && !a.created[key] {
			return false
		}
	}

	return true
}

func routerGatewayHostKey(ls *unstructured.Unstructured) string {
	return ls.GetLabels()[routerGatewayLabel] + "/" + routerGatewayListenerHost(ls)
}

func (a *routerGatewayPass) finalRefs() map[string][]gatewaySecretRef {
	final := map[string][]gatewaySecretRef{}

	for _, gw := range a.gateways {
		if a.frozen[gw] {
			if len(a.stored[gw]) > 0 {
				final[gw] = a.stored[gw]
			}
			continue
		}

		refs := []gatewaySecretRef{}

		for _, r := range a.plan.Certificates[gw] {
			if slices.Contains(a.stored[gw], r) {
				refs = append(refs, r)
			}
		}

		for i := range a.groups {
			if a.groups[i].Gateway == gw && a.complete[i] {
				refs = append(refs, a.groups[i].Refs...)
			}
		}

		slices.SortFunc(refs, gatewayCompareRefs)
		refs = slices.Compact(refs)

		for _, r := range a.kept[gw] {
			if len(refs) < gatewaySharedLimit && !slices.Contains(refs, r) {
				refs = append(refs, r)
			}
		}

		slices.SortFunc(refs, gatewayCompareRefs)
		if len(refs) > 0 {
			final[gw] = refs
		}
	}

	return final
}

func (p *Provider) routerGatewayStoredRefs(ctx context.Context, st *routerGatewayState, gateways []string) (map[string][]gatewaySecretRef, error) {
	gvr := routerGatewayGVRs["Gateway"]
	if st.stores[gvr] == nil && p.DynamicClient == nil {
		return nil, nil
	}

	var out map[string][]gatewaySecretRef

	for _, gw := range gateways {
		u, err := p.routerGatewayStored(ctx, st, gvr, p.Namespace, gw)
		if err != nil {
			return nil, err
		}
		if u == nil {
			continue
		}

		refs := routerGatewayHTTPSRefs(u, p.Namespace)
		if len(refs) == 0 {
			continue
		}

		if out == nil {
			out = map[string][]gatewaySecretRef{}
		}
		out[gw] = refs
	}

	return out, nil
}

func routerGatewayHTTPSRefs(u *unstructured.Unstructured, namespace string) []gatewaySecretRef {
	refs := []gatewaySecretRef{}

	for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
		if name, _ := l["name"].(string); name != "https" {
			continue
		}

		tls, _ := l["tls"].(map[string]interface{})
		for _, ref := range routerNestedMaps(tls, "certificateRefs") {
			name, _ := ref["name"].(string)
			ns, _ := ref["namespace"].(string)
			if ns == "" {
				ns = namespace
			}
			if ns == namespace && name == routerDefaultCertSecret {
				continue
			}
			refs = append(refs, gatewaySecretRef{Namespace: ns, Name: name})
		}
	}

	slices.SortFunc(refs, gatewayCompareRefs)

	return slices.Compact(refs)
}

func routerGatewayListenerHost(u *unstructured.Unstructured) string {
	for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
		if host, _ := l["hostname"].(string); host != "" {
			return host
		}
	}

	return ""
}

func routerGatewayRefsCover(refs []gatewaySecretRef, host string, env gatewayEnv) bool {
	if host == "" || env.Certificate == nil {
		return false
	}

	for _, r := range refs {
		if c := env.Certificate(r.Namespace, r.Name); c != nil && c.Valid && c.covers(host) {
			return true
		}
	}

	return false
}

func routerGatewayCertificateNames(env gatewayEnv, namespace, name string) []string {
	if env.Certificate == nil {
		return nil
	}

	if c := env.Certificate(namespace, name); c != nil && c.Valid {
		return c.Names
	}

	return nil
}

func routerGatewayListenerSetNames(u *unstructured.Unstructured, env gatewayEnv, hosts map[string]*gatewayHost) []string {
	if h := hosts[routerGatewayHostKey(u)]; h != nil && h.Secret != "" {
		if names := routerGatewayCertificateNames(env, h.Namespace, h.Secret); names != nil {
			return names
		}
	}

	for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
		tls, _ := l["tls"].(map[string]interface{})
		if refs := routerNestedMaps(tls, "certificateRefs"); len(refs) > 0 {
			name, _ := refs[0]["name"].(string)
			return routerGatewayCertificateNames(env, u.GetNamespace(), name)
		}
	}

	return nil
}

func routerGatewayListenerSetServes(u *unstructured.Unstructured, env gatewayEnv) bool {
	for _, l := range routerNestedMaps(u.Object, "spec", "listeners") {
		tls, _ := l["tls"].(map[string]interface{})
		if refs := routerNestedMaps(tls, "certificateRefs"); len(refs) > 0 {
			name, _ := refs[0]["name"].(string)
			return env.certificateUse(u.GetNamespace(), name, routerGatewayListenerHost(u)) == gatewayCertificateUsable
		}
	}

	return false
}

func routerGatewayNamesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}

	g := gatewayOverlapGroups([][]string{a, b})

	return g[0] == g[1]
}

func routerGatewayOutMoves(gw string, leaving []gatewaySecretRef, created map[string]*unstructured.Unstructured, env gatewayEnv, hosts map[string]*gatewayHost) []routerGatewayOut {
	names := make([][]string, len(leaving))
	parent := make([]int, len(leaving))
	for i, r := range leaving {
		names[i] = routerGatewayCertificateNames(env, r.Namespace, r.Name)
		parent[i] = i
	}

	find := func(i int) int {
		for parent[i] != i {
			i = parent[i]
		}
		return i
	}

	owner := map[string]int{}

	for _, key := range slices.Sorted(maps.Keys(created)) {
		u := created[key]
		host := routerGatewayListenerHost(u)
		own := routerGatewayListenerSetNames(u, env, hosts)
		first := -1

		for i, r := range leaving {
			if !routerGatewayRefsCover([]gatewaySecretRef{r}, host, env) && !routerGatewayNamesOverlap(names[i], own) {
				continue
			}
			if first < 0 {
				first = i
				continue
			}
			if a, b := find(first), find(i); a != b {
				parent[max(a, b)] = min(a, b)
			}
		}

		if first >= 0 {
			owner[key] = first
		}
	}

	byRoot := map[int]*routerGatewayOut{}
	out := []routerGatewayOut{}

	for _, key := range slices.Sorted(maps.Keys(owner)) {
		root := find(owner[key])
		if byRoot[root] == nil {
			byRoot[root] = &routerGatewayOut{gateway: gw}
		}
		byRoot[root].sets = append(byRoot[root].sets, key)
	}

	for i, r := range leaving {
		if o := byRoot[find(i)]; o != nil {
			o.refs = append(o.refs, r)
		}
	}

	for _, root := range slices.Sorted(maps.Keys(byRoot)) {
		out = append(out, *byRoot[root])
	}

	return out
}

func routerGatewayFindMoves(st *routerGatewayState, plan gatewayPlan, objects []*unstructured.Unstructured, env gatewayEnv, stored map[string][]gatewaySecretRef, gateways []string, known map[string]*gatewayHost) routerGatewayMoves {
	m := routerGatewayMoves{in: map[string]routerGatewayName{}, deferred: map[string]*unstructured.Unstructured{}, existing: map[string]bool{}, moving: map[string]bool{}, routers: map[string][]string{}}

	hosts := map[string]bool{}

	for key, owner := range plan.Shared {
		gw, host, _ := strings.Cut(key, "/")
		ns, _, _ := strings.Cut(owner, "/")
		name := listenerSetName(gw, host)

		if !slices.Contains(gateways, gw) || routerGatewayStoreGet(st, "ListenerSet", ns, name) == nil {
			continue
		}

		m.in[key] = routerGatewayName{Namespace: ns, Name: name}
		hosts[key] = true
	}

	created := []*unstructured.Unstructured{}
	changed := []*unstructured.Unstructured{}

	for _, u := range objects {
		if u.GetKind() != "ListenerSet" {
			continue
		}

		if stored := routerGatewayStoreGet(st, "ListenerSet", u.GetNamespace(), u.GetName()); stored != nil {
			if stored.GetAnnotations()[routerGatewayHashAnnotation] != routerGatewayObjectHash(u) && routerGatewayListenerSetServes(stored, env) {
				changed = append(changed, u)
				m.existing[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] = true
			}
			continue
		}

		created = append(created, u)

		if !routerGatewayRefsCover(stored[u.GetLabels()[routerGatewayLabel]], routerGatewayListenerHost(u), env) {
			continue
		}

		m.deferred[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] = u
		hosts[routerGatewayHostKey(u)] = true
	}

	for _, gw := range gateways {
		leaving := []gatewaySecretRef{}
		for _, r := range stored[gw] {
			if !slices.Contains(plan.Certificates[gw], r) {
				leaving = append(leaving, r)
			}
		}
		if len(leaving) == 0 {
			continue
		}

		mine := map[string]*unstructured.Unstructured{}
		for _, u := range slices.Concat(created, changed) {
			if u.GetLabels()[routerGatewayLabel] == gw {
				mine[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] = u
			}
		}

		for _, o := range routerGatewayOutMoves(gw, leaving, mine, env, known) {
			for _, key := range o.sets {
				m.deferred[key] = mine[key]
				hosts[routerGatewayHostKey(mine[key])] = true
			}
			o.sets = slices.Concat(
				slices.DeleteFunc(slices.Clone(o.sets), func(key string) bool { return m.existing[key] }),
				slices.DeleteFunc(slices.Clone(o.sets), func(key string) bool { return !m.existing[key] }),
			)
			m.out = append(m.out, o)
		}
	}

	if len(hosts) == 0 {
		return m
	}

	for _, u := range objects {
		if !routerGatewayIsRoute(u.GetKind()) {
			continue
		}

		names, _, _ := unstructured.NestedStringSlice(u.Object, "spec", "hostnames")
		ingress := routerGatewayIngressOf(u)

		for _, name := range names {
			key := u.GetLabels()[routerGatewayLabel] + "/" + name
			if hosts[key] && !slices.Contains(m.routers[key], ingress) {
				m.routers[key] = append(m.routers[key], ingress)
				m.moving[ingress] = true
			}
		}
	}

	for key := range m.routers {
		slices.Sort(m.routers[key])
	}

	return m
}

func routerGatewayParentKey(m map[string]interface{}, namespace string) string {
	kind, _ := m["kind"].(string)
	name, _ := m["name"].(string)
	section, _ := m["sectionName"].(string)

	ns, _ := m["namespace"].(string)
	if ns == "" {
		ns = namespace
	}

	return kind + "/" + ns + "/" + name + "/" + section
}

func routerGatewayUnionRoute(st *routerGatewayState, u *unstructured.Unstructured) (*unstructured.Unstructured, bool) {
	stored := routerGatewayStoreGet(st, u.GetKind(), u.GetNamespace(), u.GetName())
	if stored == nil {
		return u, false
	}

	parents := []interface{}{}
	seen := map[string]bool{}

	for _, m := range routerNestedMaps(u.Object, "spec", "parentRefs") {
		seen[routerGatewayParentKey(m, u.GetNamespace())] = true
		parents = append(parents, m)
	}

	extra := false

	for _, m := range routerNestedMaps(stored.Object, "spec", "parentRefs") {
		if key := routerGatewayParentKey(m, u.GetNamespace()); !seen[key] {
			seen[key] = true
			parents = append(parents, m)
			extra = true
		}
	}

	if !extra {
		return u, false
	}

	out := u.DeepCopy()
	if err := unstructured.SetNestedSlice(out.Object, parents, "spec", "parentRefs"); err != nil {
		return u, false
	}

	return out, true
}

func routerGatewayGatewayObjects(base []*unstructured.Unstructured, rack gatewayRack) []*unstructured.Unstructured {
	out := make([]*unstructured.Unstructured, 0, len(base))

	for _, u := range base {
		if u.GetKind() == "Gateway" {
			u = gatewayResource(rack, u.GetName())
		}
		out = append(out, u)
	}

	return out
}

func (p *Provider) routerGatewayDeleteListenerSet(ctx context.Context, w *routerGatewayWrites, name routerGatewayName) error {
	err := p.routerGatewayResource(routerGatewayGVRs["ListenerSet"], name.Namespace).Delete(ctx, name.Name, am.DeleteOptions{})

	switch {
	case err == nil:
		fmt.Printf("ns=router_gateway at=deleted kind=ListenerSet namespace=%s name=%s\n", name.Namespace, name.Name)
	case ae.IsNotFound(err):
		return nil
	default:
		fmt.Printf("ns=router_gateway at=delete_error kind=ListenerSet namespace=%s name=%s error=%q\n", name.Namespace, name.Name, err)
		if w.first == nil {
			w.first = fmt.Errorf("delete ListenerSet %s/%s: %w", name.Namespace, name.Name, err)
		}
	}

	return err
}

func (a *routerGatewayPass) translate(ings []*networkingv1.Ingress, base []*unstructured.Unstructured, versions map[string]string, res *routerGatewayPassResult) {
	a.plan, a.groups = translateIngressesShared(ings, a.env, gatewaySharedInput{Hold: a.hold, Stored: a.stored})
	a.hosts, _ = gatewayHostnames(sortedIngresses(ings), a.env)

	a.objects = make([]*unstructured.Unstructured, 0, len(a.plan.Objects))
	for _, u := range a.plan.Objects {
		if slices.Contains(a.gateways, u.GetLabels()[routerGatewayLabel]) {
			a.objects = append(a.objects, u)
		}
	}

	res.plan = a.plan
	res.desired = slices.Concat(base, a.objects)
	res.observed = map[string]string{}

	for i := range a.plan.Ingresses {
		if r := a.plan.Ingresses[i]; slices.Contains(a.gateways, r.Gateway) {
			res.observed[r.Namespace+"/"+r.Name] = versions[r.Namespace+"/"+r.Name]
		}
	}
}

func (a *routerGatewayPass) writeRound(ctx context.Context, pending []*unstructured.Unstructured) (bool, error) {
	for _, grants := range []bool{false, true} {
		for _, u := range pending {
			if routerGatewayIsRoute(u.GetKind()) || (u.GetKind() == "ReferenceGrant") != grants || a.moves.deferred[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] != nil {
				continue
			}

			if err := ctx.Err(); err != nil {
				return false, err
			}

			_ = a.write(ctx, u)
		}

		a.held = routerGatewayHeldIngresses(a.objects, a.w.failed)

		if a.holdBlocked() {
			return true, nil
		}

		if grants {
			continue
		}

		if err := a.checkMoves(ctx, pending); err != nil {
			return false, err
		}

		if a.holdBlocked() {
			return true, nil
		}
	}

	for _, u := range pending {
		if !routerGatewayIsRoute(u.GetKind()) {
			continue
		}

		ingress := routerGatewayIngressOf(u)
		if a.held[ingress] {
			a.w.involved[ingress] = true
			continue
		}

		if a.moves.moving[ingress] {
			u, _ = routerGatewayUnionRoute(a.st, u)
		}

		if err := ctx.Err(); err != nil {
			return false, err
		}

		_ = a.write(ctx, u)
	}

	return a.holdBlocked(), nil
}

func (a *routerGatewayPass) setRoutesOK(u *unstructured.Unstructured) bool {
	return a.routesOK(routerGatewayIngressOf(u)) && a.hostRoutesOK(routerGatewayHostKey(u))
}

func (a *routerGatewayPass) moveOut(ctx context.Context, o *routerGatewayOut) (bool, error) {
	if a.frozen[o.gateway] {
		return false, nil
	}

	for _, key := range o.sets {
		if !a.setRoutesOK(a.moves.deferred[key]) {
			return false, nil
		}
	}

	refused := false

	for _, key := range o.sets {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		refused = a.check(ctx, a.moves.deferred[key]) != nil || refused
	}

	if refused {
		return false, nil
	}

	done := []string{}

	for _, key := range o.sets {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		if a.write(ctx, a.moves.deferred[key]) == nil {
			done = append(done, key)
			continue
		}

		for _, k := range done {
			if a.moves.existing[k] {
				continue
			}
			u := a.moves.deferred[k]
			_ = a.p.routerGatewayDeleteListenerSet(ctx, a.w, routerGatewayName{Namespace: u.GetNamespace(), Name: u.GetName()})
		}

		return false, nil
	}

	for _, key := range done {
		a.created[key] = true
	}

	return true, nil
}

func (a *routerGatewayPass) transition(ctx context.Context) (map[string]bool, error) {
	a.created = map[string]bool{}
	a.kept = map[string][]gatewaySecretRef{}
	grouped := map[string]bool{}

	for i := range a.moves.out {
		o := &a.moves.out[i]
		for _, key := range o.sets {
			grouped[key] = true
		}

		done, err := a.moveOut(ctx, o)
		if err != nil {
			return nil, err
		}
		if !done {
			a.kept[o.gateway] = append(a.kept[o.gateway], o.refs...)
		}
	}

	for _, key := range slices.Sorted(maps.Keys(a.moves.deferred)) {
		u := a.moves.deferred[key]
		if grouped[key] || !a.setRoutesOK(u) {
			continue
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if a.write(ctx, u) == nil {
			a.created[key] = true
		}
	}

	a.complete = make([]bool, len(a.groups))
	moved := map[string]bool{}

	for i := range a.groups {
		g := &a.groups[i]
		if !slices.Contains(a.gateways, g.Gateway) || a.blocked(g) {
			continue
		}

		a.complete[i] = true

		for _, host := range g.Hosts {
			name, ok := a.moves.in[host]
			if !ok {
				continue
			}

			if err := ctx.Err(); err != nil {
				return nil, err
			}

			if err := a.p.routerGatewayDeleteListenerSet(ctx, a.w, name); err != nil {
				a.complete[i] = false
				break
			}

			moved[routerGatewayObjectKey("ListenerSet", name.Namespace, name.Name)] = true
		}
	}

	return moved, nil
}

func (p *Provider) routerGatewayApplyPass(ctx context.Context, st *routerGatewayState, ings []*networkingv1.Ingress, gateways []string, now time.Time, rack gatewayRack, base []*unstructured.Unstructured) (*routerGatewayPassResult, error) {
	a := &routerGatewayPass{
		p:        p,
		st:       st,
		w:        newRouterGatewayWrites(),
		hashes:   map[string]string{},
		results:  map[string]error{},
		checked:  map[string]string{},
		gateways: gateways,
		rack:     rack,
		stored:   rack.Certificates,
		hold:     map[string]bool{},
		frozen:   map[string]bool{},
	}

	res := &routerGatewayPassResult{rejected: a.w.rejected}

	versions := map[string]string{}
	for _, ing := range ings {
		versions[ingressKey(ing)] = ing.ResourceVersion
	}

	for round := 0; ; round++ {
		env, err := p.routerGatewayCertificates(ctx, st, ings, gateways, now, gatewaySharedInput{Hold: a.hold, Stored: a.stored})
		if err != nil {
			if round == 0 {
				return nil, err
			}
			return res, err
		}

		a.env = env
		a.translate(ings, base, versions, res)

		if err := ctx.Err(); err != nil {
			return res, err
		}

		if p.DynamicClient == nil {
			return res, errors.New("dynamic client unavailable")
		}

		a.moves = routerGatewayFindMoves(st, a.plan, a.objects, a.env, a.stored, gateways, a.hosts)

		pending := slices.Clone(a.objects)
		if round == 0 {
			pending = slices.Concat(base, a.objects)
		}

		slices.SortStableFunc(pending, func(x, y *unstructured.Unstructured) int {
			return routerGatewayRank(x.GetKind()) - routerGatewayRank(y.GetKind())
		})

		again, err := a.writeRound(ctx, pending)
		if err != nil {
			return res, err
		}
		if !again {
			break
		}
	}

	moved, err := a.transition(ctx)
	if err != nil {
		return res, err
	}

	finalRack := rack
	finalRack.Certificates = a.finalRefs()
	res.desired = slices.Concat(routerGatewayGatewayObjects(base, finalRack), a.objects)

	gatewayOK := map[string]bool{}

	for _, gw := range gateways {
		if a.frozen[gw] || slices.Equal(finalRack.Certificates[gw], a.stored[gw]) {
			gatewayOK[gw] = true
			continue
		}

		if err := ctx.Err(); err != nil {
			return res, err
		}

		gatewayOK[gw] = a.write(ctx, gatewayResource(finalRack, gw)) == nil
	}

	for _, u := range a.objects {
		ingress := routerGatewayIngressOf(u)

		if !routerGatewayIsRoute(u.GetKind()) || !a.moves.moving[ingress] || !gatewayOK[u.GetLabels()[routerGatewayLabel]] {
			continue
		}

		union, differs := routerGatewayUnionRoute(st, u)
		if !differs || !a.ok(union) || !a.movesDone(ingress) {
			continue
		}

		if err := ctx.Err(); err != nil {
			return res, err
		}

		_ = a.write(ctx, u)
	}

	if a.w.first != nil {
		return res, a.w.first
	}

	wanted := map[string]bool{}
	for _, u := range res.desired {
		wanted[routerGatewayObjectKey(u.GetKind(), u.GetNamespace(), u.GetName())] = true
	}
	for i := range a.groups {
		for _, host := range a.groups[i].Hosts {
			if name, ok := a.moves.in[host]; ok && !a.complete[i] {
				wanted[routerGatewayObjectKey("ListenerSet", name.Namespace, name.Name)] = true
			}
		}
	}
	for key := range moved {
		wanted[key] = true
	}

	planRack := rack
	planRack.Certificates = a.plan.Certificates
	named := slices.Concat(res.desired, routerGatewayGatewayObjects(base, planRack))

	return res, p.routerGatewayFinish(ctx, st, named, wanted, a.w.involved, res.observed)
}
