package k8s

import (
	"maps"
	"slices"
	"strings"

	networkingv1 "k8s.io/api/networking/v1"
)

type gatewaySecretRef struct {
	Namespace, Name string
}

func gatewayWildcardName(name string) bool {
	return len(name) > 1 && name[0] == '*'
}

func gatewayOverlapGroups(names [][]string) []int {
	parent := make([]int, len(names))
	for i := range parent {
		parent[i] = i
	}

	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}

	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra > rb {
			ra, rb = rb, ra
		}
		parent[rb] = ra
	}

	seen := map[string]int{}

	for i, list := range names {
		for _, name := range list {
			if j, ok := seen[name]; ok {
				union(i, j)
				continue
			}
			seen[name] = i
		}
	}

	for i, list := range names {
		for _, name := range list {
			if gatewayWildcardName(name) {
				continue
			}

			end := strings.IndexByte(name, '.')
			if end < 0 {
				end = len(name)
			}

			for k := 0; k <= end && k < len(name); k++ {
				if j, ok := seen["*"+name[k:]]; ok {
					union(i, j)
				}
			}
		}
	}

	out := make([]int, len(names))
	for i := range out {
		out[i] = find(i)
	}

	return out
}

const (
	gatewaySharedLimit = 63
	gatewayGrantNames  = 16
)

type gatewaySharedCertificate struct {
	fingerprint string
	cert        *gatewayCertificate
	hosts       []*gatewayHost
}

type gatewaySharedComponent struct {
	rank   int
	kept   int
	certs  []*gatewaySharedCertificate
	served []*gatewaySharedCertificate
}

type gatewaySharedGroup struct {
	Gateway      string
	Hosts        []string
	Refs         []gatewaySecretRef
	Fingerprints []string
}

type gatewaySharedInput struct {
	Hold   map[string]bool
	Stored map[string][]gatewaySecretRef
}

func gatewayHoldKey(gw, fingerprint string) string {
	return gw + "/" + fingerprint
}

func gatewaySharedCertificates(ings []*networkingv1.Ingress, hosts map[string]*gatewayHost, env gatewayEnv, in gatewaySharedInput) (map[string][]gatewaySecretRef, []gatewaySharedGroup) {
	if env.Certificate == nil {
		return nil, nil
	}

	owners := map[string]int{}
	for i, ing := range sortedIngresses(ings) {
		owners[ingressKey(ing)] = i
	}

	gateways := map[string][]*gatewayHost{}
	for _, key := range slices.Sorted(maps.Keys(hosts)) {
		if h := hosts[key]; h.Secret != "" {
			gateways[h.Gateway] = append(gateways[h.Gateway], h)
		}
	}

	var out map[string][]gatewaySecretRef
	var groups []gatewaySharedGroup

	for _, gw := range slices.Sorted(maps.Keys(gateways)) {
		refs, taken := gatewaySharedGateway(gw, gateways[gw], owners, env, in)
		if len(refs) == 0 {
			continue
		}
		if out == nil {
			out = map[string][]gatewaySecretRef{}
		}
		out[gw] = refs
		groups = append(groups, taken...)
	}

	return out, groups
}

func gatewaySharedGateway(gw string, hosts []*gatewayHost, owners map[string]int, env gatewayEnv, in gatewaySharedInput) ([]gatewaySecretRef, []gatewaySharedGroup) {
	certs := []*gatewaySharedCertificate{}
	byFingerprint := map[string]*gatewaySharedCertificate{}

	for _, h := range hosts {
		c := env.Certificate(h.Namespace, h.Secret)
		if c == nil || !c.Valid || c.Fingerprint == "" {
			continue
		}

		sc := byFingerprint[c.Fingerprint]
		if sc == nil {
			sc = &gatewaySharedCertificate{fingerprint: c.Fingerprint, cert: c}
			byFingerprint[c.Fingerprint] = sc
			certs = append(certs, sc)
		}
		sc.hosts = append(sc.hosts, h)
	}

	slices.SortFunc(certs, func(a, b *gatewaySharedCertificate) int { return strings.Compare(a.fingerprint, b.fingerprint) })

	kept := gatewaySharedKept(certs, in.Stored[gw], env)

	names := make([][]string, len(certs))
	for i, sc := range certs {
		names[i] = sc.cert.Names
	}

	groups := map[int][]*gatewaySharedCertificate{}
	for i, root := range gatewayOverlapGroups(names) {
		groups[root] = append(groups[root], certs[i])
	}

	components := []gatewaySharedComponent{}

	for _, root := range slices.Sorted(maps.Keys(groups)) {
		group := groups[root]

		mine := slices.DeleteFunc(slices.Clone(group), func(sc *gatewaySharedCertificate) bool { _, ok := kept[sc.fingerprint]; return !ok })

		if len(mine) == 0 && len(group) == 1 && (len(group[0].hosts) < 2 || len(group[0].cert.Names) == 0) {
			continue
		}

		if slices.ContainsFunc(group, func(sc *gatewaySharedCertificate) bool { return in.Hold[gatewayHoldKey(gw, sc.fingerprint)] }) {
			continue
		}

		served, ok := gatewaySharedServed(group)
		if !ok {
			continue
		}

		rank := len(owners)
		for _, sc := range group {
			for _, h := range sc.hosts {
				if r, ok := owners[h.Owner]; ok && r < rank {
					rank = r
				}
			}
		}

		c := gatewaySharedComponent{rank: rank, certs: group, served: served}
		if len(mine) > 0 {
			own, _ := gatewaySharedServed(mine)
			c.kept = len(own)
		}

		components = append(components, c)
	}

	slices.SortStableFunc(components, func(a, b gatewaySharedComponent) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return strings.Compare(a.certs[0].fingerprint, b.certs[0].fingerprint)
	})

	refs := []gatewaySecretRef{}
	taken := []gatewaySharedGroup{}
	placed := gatewaySharedPlace(components)

	for i, c := range components {
		if !placed[i] {
			continue
		}

		g := gatewaySharedGroup{Gateway: gw}

		for _, sc := range c.certs {
			g.Fingerprints = append(g.Fingerprints, sc.fingerprint)
			for _, h := range sc.hosts {
				h.Shared = true
				g.Hosts = append(g.Hosts, h.Gateway+"/"+h.Hostname)
			}
		}

		for _, sc := range c.served {
			ref, ok := kept[sc.fingerprint]
			if !ok {
				ref = gatewaySharedSecret(sc, env)
			}
			refs = append(refs, ref)
			g.Refs = append(g.Refs, ref)
		}

		g.Hosts = sortedUnique(g.Hosts)
		g.Fingerprints = sortedUnique(g.Fingerprints)
		slices.SortFunc(g.Refs, gatewayCompareRefs)
		taken = append(taken, g)
	}

	slices.SortFunc(refs, gatewayCompareRefs)
	slices.SortFunc(taken, func(a, b gatewaySharedGroup) int { return strings.Compare(a.Fingerprints[0], b.Fingerprints[0]) })

	return slices.Compact(refs), taken
}

func gatewaySharedPlace(components []gatewaySharedComponent) []bool {
	placed := make([]bool, len(components))
	decided := make([]bool, len(components))
	used := 0

	for i, c := range components {
		if c.kept > 0 && used+c.kept <= gatewaySharedLimit {
			placed[i], decided[i] = true, true
			used += c.kept
		}
	}

	for i, c := range components {
		if !placed[i] {
			continue
		}
		if extra := len(c.served) - c.kept; used+extra <= gatewaySharedLimit {
			used += extra
			continue
		}
		placed[i] = false
		used -= c.kept
	}

	for i, c := range components {
		if !decided[i] && used+len(c.served) <= gatewaySharedLimit {
			placed[i] = true
			used += len(c.served)
		}
	}

	return placed
}

func gatewaySharedKept(certs []*gatewaySharedCertificate, stored []gatewaySecretRef, env gatewayEnv) map[string]gatewaySecretRef {
	kept := map[string]gatewaySecretRef{}
	if len(stored) == 0 {
		return kept
	}

	byFingerprint := map[string]*gatewaySharedCertificate{}
	copies := map[gatewaySecretRef]*gatewaySharedCertificate{}
	sources := map[gatewaySecretRef]*gatewaySharedCertificate{}

	for _, sc := range certs {
		byFingerprint[sc.fingerprint] = sc
		for _, h := range sc.hosts {
			if h.Copy != "" {
				copies[gatewaySecretRef{Namespace: h.Namespace, Name: h.Copy}] = sc
			}
			sources[gatewaySecretRef{Namespace: env.RackNamespace, Name: h.Secret}] = sc
		}
	}

	for _, ref := range slices.SortedFunc(slices.Values(stored), gatewayCompareRefs) {
		sc, copied := copies[ref]

		switch {
		case copied:
			if env.SecretExists == nil || !env.SecretExists(ref.Namespace, ref.Name) {
				continue
			}
		default:
			c := env.Certificate(ref.Namespace, ref.Name)
			if c == nil {
				continue
			}
			if sc = byFingerprint[c.Fingerprint]; sc == nil || !gatewaySecretServes(sc, ref, env) {
				if sc = sources[ref]; sc == nil || c.NotAfter.Before(sc.cert.NotAfter) || !gatewaySourceServes(sc, ref, env) {
					continue
				}
			}
		}

		if _, ok := kept[sc.fingerprint]; !ok {
			kept[sc.fingerprint] = ref
		}
	}

	return kept
}

func gatewayCompareRefs(a, b gatewaySecretRef) int {
	if a.Namespace != b.Namespace {
		return strings.Compare(a.Namespace, b.Namespace)
	}
	return strings.Compare(a.Name, b.Name)
}

func gatewaySharedServed(group []*gatewaySharedCertificate) ([]*gatewaySharedCertificate, bool) {
	served := map[string]*gatewaySharedCertificate{}
	owner := map[string]string{}
	keys := []string{}

	for _, sc := range group {
		names := sortedUnique(slices.Clone(sc.cert.Names))
		key := strings.Join(names, "\x00")

		for _, name := range names {
			if k, ok := owner[name]; ok && k != key {
				return nil, false
			}
			owner[name] = key
		}

		switch cur := served[key]; {
		case cur == nil:
			served[key] = sc
			keys = append(keys, key)
		case sc.cert.NotAfter.After(cur.cert.NotAfter):
			served[key] = sc
		}
	}

	out := make([]*gatewaySharedCertificate, 0, len(keys))
	for _, key := range keys {
		out = append(out, served[key])
	}

	return out, true
}

func gatewaySharedSecret(sc *gatewaySharedCertificate, env gatewayEnv) gatewaySecretRef {
	names := []string{}
	for _, h := range sc.hosts {
		names = append(names, h.Secret)
	}

	for _, name := range sortedUnique(names) {
		if ref := (gatewaySecretRef{Namespace: env.RackNamespace, Name: name}); gatewaySecretServes(sc, ref, env) {
			return ref
		}
	}

	var best gatewaySecretRef

	for i, h := range sc.hosts {
		ref := gatewaySecretRef{Namespace: h.Namespace, Name: h.Secret}
		if h.Copy != "" {
			ref.Name = h.Copy
		}
		if i == 0 || ref.Namespace < best.Namespace || (ref.Namespace == best.Namespace && ref.Name < best.Name) {
			best = ref
		}
	}

	return best
}

func gatewaySecretServes(sc *gatewaySharedCertificate, ref gatewaySecretRef, env gatewayEnv) bool {
	if c := env.Certificate(ref.Namespace, ref.Name); c == nil || c.Fingerprint != sc.fingerprint {
		return false
	}

	return gatewaySourceServes(sc, ref, env)
}

func gatewaySourceServes(sc *gatewaySharedCertificate, ref gatewaySecretRef, env gatewayEnv) bool {
	if env.SecretCopy != nil && env.SecretCopy(ref.Namespace, ref.Name) != "" {
		return false
	}

	for _, h := range sc.hosts {
		if env.certificateUse(ref.Namespace, ref.Name, h.Hostname) != gatewayCertificateUsable {
			return false
		}
	}

	return true
}
