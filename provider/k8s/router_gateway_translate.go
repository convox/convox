package k8s

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	gatewayAPIVersion      = "gateway.networking.k8s.io/v1"
	envoyGatewayAPIVersion = "gateway.envoyproxy.io/v1alpha1"

	gatewayCertificateWait = time.Hour
)

type gatewayEnv struct {
	RackNamespace string
	Now           time.Time
	SecretExists  func(namespace, name string) bool
	Certificate   func(namespace, name string) *gatewayCertificate
	Requested     func(namespace, name string) time.Time
	SecretCopy    func(namespace, name string) string
	ExternalName  func(namespace, service string) string
}

type gatewayCertificate struct {
	Valid          bool      `json:"valid"`
	NotBefore      time.Time `json:"notBefore,omitzero"`
	NotAfter       time.Time `json:"notAfter,omitzero"`
	ChainNotBefore time.Time `json:"chainNotBefore,omitzero"`
	ChainNotAfter  time.Time `json:"chainNotAfter,omitzero"`
	Names          []string  `json:"names,omitempty"`
	CommonName     string    `json:"commonName,omitempty"`
	Fingerprint    string    `json:"fingerprint,omitempty"`
}

type gatewayCertificateUse int

const (
	gatewayCertificateUsable gatewayCertificateUse = iota
	gatewayCertificateMissing
	gatewayCertificateExpired
	gatewayCertificateInvalid
	gatewayCertificateUncovered
	gatewayCertificateChainExpired
	gatewayCertificateChainNotYetValid
)

func (env *gatewayEnv) certificateUse(namespace, secret, host string) gatewayCertificateUse {
	if env.SecretExists == nil || !env.SecretExists(namespace, secret) {
		return gatewayCertificateMissing
	}

	var c *gatewayCertificate
	if env.Certificate != nil {
		c = env.Certificate(namespace, secret)
	}

	switch {
	case c == nil:
		return gatewayCertificateUsable
	case !c.Valid:
		return gatewayCertificateInvalid
	case !c.covers(host):
		return gatewayCertificateUncovered
	case env.Now.After(c.NotAfter):
		return gatewayCertificateExpired
	case env.Now.Before(c.NotBefore):
		return gatewayCertificateInvalid
	case !c.ChainNotAfter.IsZero() && env.Now.After(c.ChainNotAfter):
		return gatewayCertificateChainExpired
	case env.Now.Before(c.ChainNotBefore):
		return gatewayCertificateChainNotYetValid
	}

	return gatewayCertificateUsable
}

func (env *gatewayEnv) missingCertificate(namespace, secret string) string {
	if env.Requested != nil {
		if at := env.Requested(namespace, secret); !at.IsZero() && env.Now.Sub(at) >= gatewayCertificateWait {
			return "is still not issued, requested " + at.UTC().Format(time.DateOnly)
		}
	}

	return "does not exist yet"
}

func (c *gatewayCertificate) covers(host string) bool {
	if (&x509.Certificate{DNSNames: c.Names}).VerifyHostname(host) == nil {
		return true
	}

	patterns := c.Names
	if len(patterns) == 0 {
		patterns = []string{c.CommonName}
	}

	for _, pattern := range patterns {
		if gatewayHostnameMatches(pattern, host) {
			return true
		}
	}

	return false
}

func gatewayHostnameMatches(pattern, host string) bool {
	pattern = strings.TrimSuffix(lowerASCII(pattern), ".")
	host = strings.TrimSuffix(lowerASCII(host), ".")

	if pattern == "" || host == "" {
		return false
	}

	patternParts, hostParts := strings.Split(pattern, "."), strings.Split(host, ".")
	if len(patternParts) != len(hostParts) {
		return false
	}

	for i, part := range patternParts {
		if i == 0 && part == "*" {
			continue
		}
		if part != hostParts[i] {
			return false
		}
	}

	return true
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

type ingressResult struct {
	Namespace string
	Name      string
	Gateway   string
	Routes    []string
	Blocked   []string
	Warnings  []string
}

type gatewayPlan struct {
	Objects      []*unstructured.Unstructured
	Ingresses    []ingressResult
	Certificates map[string][]gatewaySecretRef
	Shared       map[string]string
}

func ingressGateway(ing *networkingv1.Ingress) string {
	class := ""
	if ing.Spec.IngressClassName != nil && *ing.Spec.IngressClassName != "" {
		class = *ing.Spec.IngressClassName
	} else {
		class = ing.Annotations["kubernetes.io/ingress.class"]
	}

	switch class {
	case "", "nginx":
		return routerGatewayPublic
	case "nginx-internal":
		return routerGatewayInternal
	default:
		return ""
	}
}

func ingressInScope(ing *networkingv1.Ingress) bool {
	return ing.DeletionTimestamp == nil && ingressGateway(ing) != ""
}

func gatewayObjectName(base, key, suffix string) string {
	if name := base + "-" + suffix; len(name) <= 63 {
		return name
	}

	cut := 63 - len(suffix) - 10
	if cut > len(base) {
		cut = len(base)
	}
	if cut < 0 {
		cut = 0
	}

	return strings.TrimRight(base[:cut], "-.") + "-" + routerNameHash(key)[:8] + "-" + suffix
}

func listenerSetName(gateway, hostname string) string {
	return "host-" + routerNameHash(gateway + "/" + hostname)[:16]
}

func routerNameHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func envoyLiteral(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

func envoyProxyService(gateway string) string {
	if gateway == routerGatewayInternal {
		return "envoy-gateway-internal"
	}
	return "envoy-gateway"
}

type ingressSettings struct {
	Protocol                    string
	ConnectTimeout, ReadTimeout int64
	Redirect, Regex             bool
	StickyCookie                string
	Whitelist                   []string
	WhitelistSet                bool
}

var convoxServerSnippet = regexp.MustCompile("^keepalive_timeout [0-9]+s;\nclient_body_timeout [0-9]+s;\n?$")

func parseIngressSettings(ing *networkingv1.Ingress) (ingressSettings, []string) {
	s := ingressSettings{Protocol: "http", ConnectTimeout: 5, ReadTimeout: 60, Redirect: true}
	blocked := []string{}

	for key, value := range ing.Annotations {
		name, ok := strings.CutPrefix(key, nginxAnnotationPrefix)
		if !ok {
			continue
		}

		switch name {
		case "backend-protocol":
			switch v := strings.ToLower(strings.TrimSpace(value)); v {
			case "https", "grpc", "grpcs":
				s.Protocol = v
			case "fcgi":
				blocked = append(blocked, fmt.Sprintf("annotation %s value %s is not supported", key, value))
			}
		case "proxy-connect-timeout":
			s.ConnectTimeout = annotationSeconds(value, s.ConnectTimeout)
		case "proxy-read-timeout":
			s.ReadTimeout = annotationSeconds(value, s.ReadTimeout)
		case "proxy-send-timeout", "session-cookie-name":
		case "proxy-next-upstream-timeout", "proxy-request-buffering":
			if ing.Name != "api-ing-v1" {
				blocked = append(blocked, fmt.Sprintf("annotation %s is not supported", key))
			}
		case "server-snippet":
			if !convoxServerSnippet.MatchString(value) {
				blocked = append(blocked, fmt.Sprintf("annotation %s is not supported", key))
			}
		case "affinity":
			switch v := strings.TrimSpace(value); v {
			case "":
			case "cookie":
				s.StickyCookie = strings.TrimSpace(ing.Annotations[nginxAnnotationPrefix+"session-cookie-name"])
				if s.StickyCookie == "" {
					s.StickyCookie = "INGRESSCOOKIE"
				}
			default:
				blocked = append(blocked, fmt.Sprintf("annotation %s value %s is not supported", key, value))
			}
		case "ssl-redirect":
			if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
				s.Redirect = b
			}
		case "use-regex":
			if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
				s.Regex = b
			}
		case "whitelist-source-range":
			for _, entry := range strings.Split(value, ",") {
				entry = strings.TrimSpace(entry)
				if entry == "" {
					continue
				}
				s.WhitelistSet = true
				cidr, ok := normalizeCIDR(entry)
				if !ok {
					blocked = append(blocked, fmt.Sprintf("annotation %s entry %s is not a CIDR", key, entry))
					continue
				}
				if !slices.Contains(s.Whitelist, cidr) {
					s.Whitelist = append(s.Whitelist, cidr)
				}
			}
		default:
			blocked = append(blocked, fmt.Sprintf("annotation %s is not supported", key))
		}
	}

	return s, sortedUnique(blocked)
}

func annotationSeconds(value string, def int64) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || n < 1 {
		return def
	}
	return n
}

func gatewayDuration(seconds int64) string {
	if seconds <= 99999 {
		return fmt.Sprintf("%ds", seconds)
	}

	hours := seconds / 3600
	if hours > 99999 {
		return "99999h"
	}

	out := fmt.Sprintf("%dh", hours)
	if m := seconds / 60 % 60; m > 0 {
		out += fmt.Sprintf("%dm", m)
	}
	if s := seconds % 60; s > 0 {
		out += fmt.Sprintf("%ds", s)
	}

	return out
}

func normalizeCIDR(entry string) (string, bool) {
	if !strings.Contains(entry, "/") {
		ip := net.ParseIP(entry)
		if ip == nil {
			return "", false
		}
		if strings.Contains(entry, ":") {
			entry += "/128"
		} else {
			entry += "/32"
		}
	}

	_, network, err := net.ParseCIDR(entry)
	if err != nil {
		return "", false
	}

	return network.String(), true
}

func ingressPathMatch(path networkingv1.HTTPIngressPath, regex bool) (map[string]interface{}, string) {
	value := path.Path
	if value == "" {
		value = "/"
	}

	kind := networkingv1.PathTypeImplementationSpecific
	if path.PathType != nil {
		kind = *path.PathType
	}

	switch kind {
	case networkingv1.PathTypeImplementationSpecific:
		if regex && path.Path != "" {
			return map[string]interface{}{"type": "RegularExpression", "value": "(?i)" + regexPrefixMatch(value)}, ""
		}
		return map[string]interface{}{"type": "PathPrefix", "value": value}, ""
	case networkingv1.PathTypePrefix:
		return map[string]interface{}{"type": "PathPrefix", "value": value}, ""
	case networkingv1.PathTypeExact:
		return map[string]interface{}{"type": "Exact", "value": value}, ""
	default:
		return nil, fmt.Sprintf("path type %s is not supported", kind)
	}
}

func regexPrefixMatch(value string) string {
	for _, suffix := range []string{".*", "$"} {
		if rest, ok := strings.CutSuffix(value, suffix); ok && !strings.HasSuffix(rest, `\`) {
			return value
		}
	}

	return value + ".*"
}

func sortedUnique(items []string) []string {
	if len(items) == 0 {
		return nil
	}

	slices.Sort(items)

	return slices.Compact(items)
}

type gatewayHost struct {
	Gateway, Hostname, Namespace, Owner string
	Secret                              string
	Copy                                string
	Missing                             string
	Default                             bool
	Shared                              bool
}

func (h *gatewayHost) hasTLS() bool {
	return h.Secret != "" || h.Missing != "" || h.Default
}

const gatewayHostServedBy = " is served by "

var gatewayHostnamePattern = regexp.MustCompile(`^(\*\.)?[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

func gatewayHostnames(ings []*networkingv1.Ingress, env gatewayEnv) (map[string]*gatewayHost, map[string][]string) {
	hosts := map[string]*gatewayHost{}
	blocked := map[string][]string{}

	for _, ing := range sortedIngresses(ings) {
		gw := ingressGateway(ing)
		key := ingressKey(ing)
		tls := ingressTLSSecrets(ing)
		settings, _ := parseIngressSettings(ing)

		for _, host := range ingressHosts(ing) {
			if !gatewayHostnameValid(host) {
				blocked[key] = append(blocked[key], fmt.Sprintf("hostname %s is not a hostname envoy-gateway can serve", host))
				continue
			}

			if ingressACMEOnly(ing, host, settings.Regex) {
				continue
			}

			h := hosts[gw+"/"+host]
			if h == nil {
				h = &gatewayHost{Gateway: gw, Hostname: host, Namespace: ing.Namespace, Owner: key}
				hosts[gw+"/"+host] = h
			}

			if h.Namespace != ing.Namespace {
				blocked[key] = append(blocked[key], "hostname "+host+gatewayHostServedBy+h.Owner)
				continue
			}

			secret := ingressTLSSecret(tls, host)
			if secret == "" && len(ing.Spec.TLS) > 0 {
				h.Default = true
			}
			if secret == "" || h.Secret != "" {
				continue
			}

			switch env.certificateUse(ing.Namespace, secret, host) {
			case gatewayCertificateUsable:
				h.Secret = secret
				h.Missing = ""
				if env.SecretCopy != nil {
					h.Copy = env.SecretCopy(ing.Namespace, secret)
				}
			case gatewayCertificateUncovered:
				h.Default = true
			default:
				if h.Missing == "" {
					h.Missing = secret
				}
			}
		}
	}

	for key := range blocked {
		blocked[key] = sortedUnique(blocked[key])
	}

	return hosts, blocked
}

func gatewayHostnameValid(host string) bool {
	if len(host) > 253 || net.ParseIP(host) != nil || !gatewayHostnamePattern.MatchString(host) {
		return false
	}

	for _, label := range strings.Split(host, ".") {
		if len(label) > 63 {
			return false
		}
	}

	return true
}

func normalizeHostname(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

func ingressKey(ing *networkingv1.Ingress) string {
	return ing.Namespace + "/" + ing.Name
}

func ingressHosts(ing *networkingv1.Ingress) []string {
	hosts := []string{}

	for _, rule := range ing.Spec.Rules {
		if host := normalizeHostname(rule.Host); host != "" && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}

	return hosts
}

func ingressTLSSecrets(ing *networkingv1.Ingress) map[string]string {
	secrets := map[string]string{}

	for _, tls := range ing.Spec.TLS {
		secret := strings.TrimSpace(tls.SecretName)
		if secret == "" {
			continue
		}
		for _, host := range tls.Hosts {
			if host = normalizeHostname(host); secrets[host] == "" {
				secrets[host] = secret
			}
		}
	}

	return secrets
}

func ingressTLSSecret(secrets map[string]string, host string) string {
	if secret := secrets[host]; secret != "" {
		return secret
	}

	if _, rest, ok := strings.Cut(host, "."); ok && !strings.HasPrefix(host, "*.") {
		return secrets["*."+rest]
	}

	return ""
}

func sortedIngresses(ings []*networkingv1.Ingress) []*networkingv1.Ingress {
	out := []*networkingv1.Ingress{}

	for _, ing := range ings {
		if ing != nil && ingressInScope(ing) {
			out = append(out, ing)
		}
	}

	slices.SortStableFunc(out, func(a, b *networkingv1.Ingress) int {
		if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
			return c
		}
		return strings.Compare(ingressKey(a), ingressKey(b))
	})

	return out
}

const routerACMEPath = "/.well-known/acme-challenge"

var gatewayObjectKinds = []string{"ReferenceGrant", "Backend", "BackendTrafficPolicy", "SecurityPolicy", "ListenerSet", "HTTPRoute", "GRPCRoute"}

type gatewayPathMatch struct {
	Type, Value string
}

type gatewayBackend struct {
	Service string
	Port    int64
}

type gatewayRule struct {
	Backend gatewayBackend
	Matches []gatewayPathMatch
}

type gatewayHostGroup struct {
	Hosts []string
	Rules []gatewayRule
	ACME  bool
}

type gatewayPlanBuilder struct {
	env     gatewayEnv
	hosts   map[string]*gatewayHost
	paths   map[string]string
	objects map[string]*unstructured.Unstructured
}

func translateIngresses(ings []*networkingv1.Ingress, env gatewayEnv) gatewayPlan {
	plan, _ := translateIngressesShared(ings, env, gatewaySharedInput{})
	return plan
}

func translateIngressesShared(ings []*networkingv1.Ingress, env gatewayEnv, in gatewaySharedInput) (gatewayPlan, []gatewaySharedGroup) {
	sorted := sortedIngresses(ings)
	hosts, hostBlocked := gatewayHostnames(sorted, env)

	b := &gatewayPlanBuilder{env: env, hosts: hosts, paths: map[string]string{}, objects: map[string]*unstructured.Unstructured{}}
	plan := gatewayPlan{}

	var groups []gatewaySharedGroup
	plan.Certificates, groups = gatewaySharedCertificates(sorted, hosts, env, in)

	for _, ing := range sorted {
		plan.Ingresses = append(plan.Ingresses, b.ingress(ing, hostBlocked[ingressKey(ing)]))
	}

	for key, h := range hosts {
		switch {
		case h.Shared:
			if plan.Shared == nil {
				plan.Shared = map[string]string{}
			}
			plan.Shared[key] = h.Owner
		case h.Secret != "":
			b.listenerSet(h)
		}
	}

	for gw, refs := range plan.Certificates {
		b.referenceGrants(gw, slices.Concat(refs, in.Stored[gw]))
	}
	for gw, refs := range in.Stored {
		if _, ok := plan.Certificates[gw]; !ok {
			b.referenceGrants(gw, refs)
		}
	}

	plan.Objects = b.sortedObjects()

	return plan, groups
}

func (b *gatewayPlanBuilder) ingress(ing *networkingv1.Ingress, hostBlocked []string) ingressResult {
	gw := ingressGateway(ing)
	settings, blocked := parseIngressSettings(ing)
	blocked = append(blocked, hostBlocked...)
	warnings := []string{}

	if ing.Spec.DefaultBackend != nil {
		blocked = append(blocked, "spec.defaultBackend is not supported")
	}

	for _, block := range ing.Spec.TLS {
		if secret := strings.TrimSpace(block.SecretName); secret != "" && len(block.Hosts) == 0 {
			blocked = append(blocked, fmt.Sprintf("tls block %s without hosts is not supported", secret))
		}
	}

	grpc := settings.Protocol == "grpc" || settings.Protocol == "grpcs"
	tls := ingressTLSSecrets(ing)
	order := []string{}
	entries := map[string][]gatewayRule{}
	acme := map[string]bool{}

	for _, rule := range ing.Spec.Rules {
		host := normalizeHostname(rule.Host)
		if host == "" {
			blocked = append(blocked, "a rule without host is not supported")
			continue
		}

		if rule.HTTP == nil {
			continue
		}

		if h := b.hosts[gw+"/"+host]; h == nil || h.Namespace != ing.Namespace {
			if !gatewayHostnameValid(host) || !ingressACMEOnly(ing, host, settings.Regex) {
				continue
			}
			acme[host] = true
		}

		if _, ok := entries[host]; !ok {
			order = append(order, host)
			entries[host] = nil
		}

		for _, path := range rule.HTTP.Paths {
			m, msg := ingressPathMatch(path, settings.Regex)
			if msg != "" {
				blocked = append(blocked, msg)
				continue
			}
			match := gatewayPathMatch{Type: fmt.Sprint(m["type"]), Value: fmt.Sprint(m["value"])}

			backend, msg := ingressRouteBackend(path.Backend)
			if msg != "" {
				blocked = append(blocked, msg)
				continue
			}

			written := path.Path
			if written == "" {
				written = "/"
			}

			if grpc && match != (gatewayPathMatch{Type: "PathPrefix", Value: "/"}) {
				if match.Type == "RegularExpression" {
					written += " with use-regex"
				}
				blocked = append(blocked, fmt.Sprintf("path %s is not supported with backend-protocol %s", written, settings.Protocol))
				continue
			}

			claim := strings.Join([]string{gw, host, match.Type, match.Value}, "\x00")
			if owner, ok := b.paths[claim]; ok && owner != ingressKey(ing) {
				warnings = append(warnings, "path "+written+" of "+host+gatewayHostServedBy+owner)
				continue
			}
			b.paths[claim] = ingressKey(ing)

			entries[host] = addGatewayRule(entries[host], backend, match)
		}
	}

	groups := map[string]*gatewayHostGroup{}

	for _, host := range order {
		rules, limited := limitGatewayRules(entries[host])
		if limited {
			blocked = append(blocked, fmt.Sprintf("hostname %s needs more than 16 backends or 64 paths", host))
		}
		if len(rules) == 0 {
			continue
		}

		if secret := ingressTLSSecret(tls, host); secret != "" && b.hosts[gw+"/"+host].Secret == "" {
			switch b.env.certificateUse(ing.Namespace, secret, host) {
			case gatewayCertificateUncovered:
			case gatewayCertificateExpired:
				warnings = append(warnings, fmt.Sprintf("certificate %s for %s has expired: served with the default certificate", secret, host))
			case gatewayCertificateInvalid:
				warnings = append(warnings, fmt.Sprintf("certificate %s for %s is not valid: served with the default certificate", secret, host))
			case gatewayCertificateChainExpired:
				blocked = append(blocked, fmt.Sprintf("certificate %s for %s has an expired certificate in its chain", secret, host))
			case gatewayCertificateChainNotYetValid:
				blocked = append(blocked, fmt.Sprintf("certificate %s for %s has a certificate in its chain that is not yet valid", secret, host))
			default:
				warnings = append(warnings, fmt.Sprintf("certificate %s for %s %s: served with the default certificate", secret, host, b.env.missingCertificate(ing.Namespace, secret)))
			}
		}

		sig := gatewayRulesSignature(rules)
		if groups[sig] == nil {
			groups[sig] = &gatewayHostGroup{Rules: rules, ACME: gatewayRulesACME(rules)}
		}
		groups[sig].Hosts = append(groups[sig].Hosts, host)
	}

	sortedGroups := []*gatewayHostGroup{}
	for _, g := range groups {
		slices.Sort(g.Hosts)
		sortedGroups = append(sortedGroups, g)
	}
	slices.SortFunc(sortedGroups, func(a, c *gatewayHostGroup) int { return strings.Compare(a.Hosts[0], c.Hosts[0]) })

	routes := []string{}

	n := 0
	for _, g := range sortedGroups {
		hosts := []string{}
		for _, host := range g.Hosts {
			if !acme[host] {
				hosts = append(hosts, host)
			}
		}
		for _, chunk := range gatewayHostChunks(hosts) {
			n++
			routes = append(routes, b.route(ing, gw, &settings, "https", n, chunk, g.Rules))
		}
	}

	n = 0
	for _, g := range sortedGroups {
		hosts := []string{}
		for _, host := range g.Hosts {
			if g.ACME || !settings.Redirect || !b.hosts[gw+"/"+host].hasTLS() {
				hosts = append(hosts, host)
			}
		}
		for _, chunk := range gatewayHostChunks(hosts) {
			n++
			routes = append(routes, b.route(ing, gw, &settings, "http", n, chunk, g.Rules))
		}
	}

	n = 0
	for _, g := range sortedGroups {
		hosts := []string{}
		for _, host := range g.Hosts {
			if settings.Redirect && !g.ACME && b.hosts[gw+"/"+host].hasTLS() {
				hosts = append(hosts, host)
			}
		}
		for _, chunk := range gatewayHostChunks(hosts) {
			n++
			b.route(ing, gw, &settings, "redirect", n, chunk, g.Rules)
		}
	}

	slices.Sort(routes)

	res := ingressResult{
		Namespace: ing.Namespace,
		Name:      ing.Name,
		Gateway:   gw,
		Blocked:   sortedUnique(blocked),
		Warnings:  sortedUnique(warnings),
	}
	if len(routes) > 0 {
		res.Routes = routes
	}

	return res
}

func ingressRouteBackend(backend networkingv1.IngressBackend) (gatewayBackend, string) {
	if backend.Resource != nil {
		return gatewayBackend{}, fmt.Sprintf("backend resource %s %s is not supported", backend.Resource.Kind, backend.Resource.Name)
	}

	if backend.Service == nil {
		return gatewayBackend{}, "a path without a backend service is not supported"
	}

	if backend.Service.Port.Number == 0 {
		return gatewayBackend{}, fmt.Sprintf("backend %s port %s must be a port number", backend.Service.Name, backend.Service.Port.Name)
	}

	return gatewayBackend{Service: backend.Service.Name, Port: int64(backend.Service.Port.Number)}, ""
}

func addGatewayRule(rules []gatewayRule, backend gatewayBackend, match gatewayPathMatch) []gatewayRule {
	for _, r := range rules {
		if slices.Contains(r.Matches, match) {
			return rules
		}
	}

	for i := range rules {
		if rules[i].Backend == backend {
			rules[i].Matches = append(rules[i].Matches, match)
			return rules
		}
	}

	return append(rules, gatewayRule{Backend: backend, Matches: []gatewayPathMatch{match}})
}

func limitGatewayRules(rules []gatewayRule) ([]gatewayRule, bool) {
	limited := len(rules) > 16
	if limited {
		rules = rules[:16]
	}

	out := []gatewayRule{}
	left := 64

	for _, r := range rules {
		if len(r.Matches) > left {
			r.Matches = r.Matches[:left]
			limited = true
		}
		if len(r.Matches) > 0 {
			out = append(out, r)
			left -= len(r.Matches)
		}
	}

	return out, limited
}

func gatewayRulesSignature(rules []gatewayRule) string {
	var sb strings.Builder

	for _, r := range rules {
		fmt.Fprintf(&sb, "%s:%d", r.Backend.Service, r.Backend.Port)
		for _, m := range r.Matches {
			fmt.Fprintf(&sb, "\x00%s\x00%s", m.Type, m.Value)
		}
		sb.WriteString("\x01")
	}

	return sb.String()
}

func gatewayRulesACME(rules []gatewayRule) bool {
	for _, r := range rules {
		for _, m := range r.Matches {
			if !gatewayMatchACME(m) {
				return false
			}
		}
	}

	return len(rules) > 0
}

func gatewayMatchACME(m gatewayPathMatch) bool {
	return m.Type != "RegularExpression" && (m.Value == routerACMEPath || strings.HasPrefix(m.Value, routerACMEPath+"/"))
}

func ingressACMEOnly(ing *networkingv1.Ingress, host string, regex bool) bool {
	if ingressTLSSecret(ingressTLSSecrets(ing), host) != "" {
		return false
	}

	for _, block := range ing.Spec.TLS {
		for _, h := range block.Hosts {
			if normalizeHostname(h) == host {
				return false
			}
		}
	}

	found := false

	for _, rule := range ing.Spec.Rules {
		if normalizeHostname(rule.Host) != host || rule.HTTP == nil {
			continue
		}

		for _, path := range rule.HTTP.Paths {
			m, msg := ingressPathMatch(path, regex)
			if msg != "" || !gatewayMatchACME(gatewayPathMatch{Type: fmt.Sprint(m["type"]), Value: fmt.Sprint(m["value"])}) {
				return false
			}
			found = true
		}
	}

	return found
}

func gatewayHostChunks(hosts []string) [][]string {
	chunks := [][]string{}

	for len(hosts) > 16 {
		chunks = append(chunks, hosts[:16])
		hosts = hosts[16:]
	}

	if len(hosts) > 0 {
		chunks = append(chunks, hosts)
	}

	return chunks
}

func (b *gatewayPlanBuilder) route(ing *networkingv1.Ingress, gw string, settings *ingressSettings, kind string, n int, hosts []string, rules []gatewayRule) string {
	suffix := kind
	if n > 1 {
		suffix = fmt.Sprintf("%s-%d", kind, n)
	}

	name := gatewayObjectName(ing.Name, ingressKey(ing), suffix)
	grpc := kind != "redirect" && (settings.Protocol == "grpc" || settings.Protocol == "grpcs")

	routeKind := "HTTPRoute"
	if grpc {
		routeKind = "GRPCRoute"
	}

	parents := []interface{}{}
	switch kind {
	case "https":
		bare := false
		for _, host := range hosts {
			if h := b.hosts[gw+"/"+host]; h.Secret == "" || h.Shared {
				bare = true
				continue
			}
			parents = append(parents, map[string]interface{}{
				"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": listenerSetName(gw, host), "sectionName": "https",
			})
		}
		if bare {
			parents = append(parents, b.gatewayParent(gw, "https"))
		}
	default:
		parents = append(parents, b.gatewayParent(gw, "http"))
	}

	out := []interface{}{}

	for _, r := range rules {
		rule := map[string]interface{}{}

		if !grpc {
			matches := []interface{}{}
			for _, m := range r.Matches {
				matches = append(matches, map[string]interface{}{"path": map[string]interface{}{"type": m.Type, "value": m.Value}})
			}
			rule["matches"] = matches
		}

		if kind == "redirect" {
			rule["filters"] = []interface{}{map[string]interface{}{
				"type":            "RequestRedirect",
				"requestRedirect": map[string]interface{}{"scheme": "https", "statusCode": int64(308)},
			}}
		} else {
			port := "443"
			if kind == "http" {
				port = "80"
			}
			rule["filters"] = []interface{}{gatewayForwardedHeaders(port)}
			rule["backendRefs"] = []interface{}{b.backendRef(ing, gw, settings, r.Backend)}
		}

		out = append(out, rule)
	}

	hostnames := []interface{}{}
	for _, host := range hosts {
		hostnames = append(hostnames, host)
	}

	b.add(gatewayObject(gatewayAPIVersion, routeKind, ing.Namespace, name, gw, ingressKey(ing), map[string]interface{}{
		"parentRefs": parents,
		"hostnames":  hostnames,
		"rules":      out,
	}))

	if kind != "redirect" {
		b.policies(ing, gw, settings, kind, routeKind, name)
	}

	return name
}

func (b *gatewayPlanBuilder) policies(ing *networkingv1.Ingress, gw string, settings *ingressSettings, kind, routeKind, name string) {
	targets := []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": routeKind, "name": name}}
	limit := int64(4294967295)

	spec := map[string]interface{}{
		"targetRefs": targets,
		"timeout": map[string]interface{}{
			"tcp": map[string]interface{}{"connectTimeout": gatewayDuration(settings.ConnectTimeout)},
			"http": map[string]interface{}{
				"requestTimeout":        "0s",
				"streamIdleTimeout":     gatewayDuration(settings.ReadTimeout),
				"connectionIdleTimeout": "1s",
			},
		},
		"retry": map[string]interface{}{
			"numRetries": int64(2),
			"retryOn":    map[string]interface{}{"triggers": []interface{}{"connect-failure", "refused-stream"}},
		},
		"circuitBreaker": map[string]interface{}{"maxConnections": limit, "maxPendingRequests": limit, "maxParallelRequests": limit},
	}

	if routeKind == "HTTPRoute" {
		spec["httpUpgrade"] = []interface{}{map[string]interface{}{"type": "websocket"}, map[string]interface{}{"type": "spdy/3.1"}}
	}

	if settings.StickyCookie != "" {
		attributes := map[string]interface{}{"Path": "/"}
		if kind == "https" {
			attributes["Secure"] = ""
		}
		spec["loadBalancer"] = map[string]interface{}{
			"type": "ConsistentHash",
			"consistentHash": map[string]interface{}{
				"type":   "Cookie",
				"cookie": map[string]interface{}{"name": settings.StickyCookie, "ttl": "0s", "attributes": attributes},
			},
		}
	}

	b.add(gatewayObject(envoyGatewayAPIVersion, "BackendTrafficPolicy", ing.Namespace, name, gw, ingressKey(ing), spec))

	if !settings.WhitelistSet {
		return
	}

	authorization := map[string]interface{}{"defaultAction": "Deny"}
	if len(settings.Whitelist) > 0 {
		cidrs := []interface{}{}
		for _, cidr := range settings.Whitelist {
			cidrs = append(cidrs, cidr)
		}
		authorization["rules"] = []interface{}{map[string]interface{}{
			"action":    "Allow",
			"principal": map[string]interface{}{"clientCIDRs": cidrs},
		}}
	}

	b.add(gatewayObject(envoyGatewayAPIVersion, "SecurityPolicy", ing.Namespace, name, gw, ingressKey(ing), map[string]interface{}{
		"targetRefs":    []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": routeKind, "name": name}},
		"authorization": authorization,
	}))
}

func (b *gatewayPlanBuilder) gatewayParent(gw, section string) map[string]interface{} {
	return map[string]interface{}{
		"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gw, "namespace": b.env.RackNamespace, "sectionName": section,
	}
}

func gatewayForwardedHeaders(port string) map[string]interface{} {
	return map[string]interface{}{
		"type": "RequestHeaderModifier",
		"requestHeaderModifier": map[string]interface{}{
			"set": []interface{}{
				map[string]interface{}{"name": "X-Forwarded-Port", "value": envoyLiteral(port)},
				map[string]interface{}{"name": "X-Forwarded-Scheme", "value": "%REQ(X-FORWARDED-PROTO)%"},
				map[string]interface{}{"name": "X-Scheme", "value": "%REQ(X-FORWARDED-PROTO)%"},
			},
			"remove": []interface{}{"X-Envoy-External-Address"},
		},
	}
}

func (b *gatewayPlanBuilder) backendRef(ing *networkingv1.Ingress, gw string, settings *ingressSettings, backend gatewayBackend) map[string]interface{} {
	external := ""
	if b.env.ExternalName != nil {
		external = strings.TrimSuffix(b.env.ExternalName(ing.Namespace, backend.Service), ".")
	}

	flavor := ""
	if settings.Protocol == "https" || settings.Protocol == "grpcs" {
		flavor = settings.Protocol
	}

	switch {
	case external != "" && flavor != "":
		flavor = "ext-" + flavor
	case external != "":
		flavor = "ext"
	case flavor == "":
		return map[string]interface{}{"name": backend.Service, "port": backend.Port}
	}

	if gw == routerGatewayInternal {
		flavor += "-internal"
	}

	port := strconv.FormatInt(backend.Port, 10)
	name := gatewayObjectName(backend.Service, ing.Namespace+"/"+backend.Service+"/"+port+"/"+flavor, port+"-"+flavor)

	spec := map[string]interface{}{}

	switch {
	case external != "" && net.ParseIP(external) != nil:
		spec["endpoints"] = []interface{}{map[string]interface{}{"ip": map[string]interface{}{"address": external, "port": backend.Port}}}
	case external != "":
		spec["endpoints"] = []interface{}{map[string]interface{}{"fqdn": map[string]interface{}{"hostname": external, "port": backend.Port}}}
	default:
		spec["type"] = "KubernetesService"
		spec["kubernetesService"] = map[string]interface{}{"name": backend.Service, "port": backend.Port}
	}

	switch settings.Protocol {
	case "https":
		spec["tls"] = map[string]interface{}{"insecureSkipVerify": true, "alpnProtocols": []interface{}{"http/1.1"}}
	case "grpcs":
		spec["tls"] = map[string]interface{}{"insecureSkipVerify": true}
	}

	b.add(gatewayObject(envoyGatewayAPIVersion, "Backend", ing.Namespace, name, gw, ingressKey(ing), spec))

	return map[string]interface{}{"group": "gateway.envoyproxy.io", "kind": "Backend", "name": name}
}

func (b *gatewayPlanBuilder) listenerSet(h *gatewayHost) {
	certificate := h.Secret
	if h.Copy != "" {
		certificate = h.Copy
	}

	b.add(gatewayObject(gatewayAPIVersion, "ListenerSet", h.Namespace, listenerSetName(h.Gateway, h.Hostname), h.Gateway, h.Owner, map[string]interface{}{
		"parentRef": map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": h.Gateway, "namespace": b.env.RackNamespace},
		"listeners": []interface{}{map[string]interface{}{
			"name":     "https",
			"hostname": h.Hostname,
			"port":     int64(443),
			"protocol": "HTTPS",
			"tls": map[string]interface{}{
				"mode":            "Terminate",
				"certificateRefs": []interface{}{map[string]interface{}{"kind": "Secret", "name": certificate}},
			},
		}},
	}))
}

func (b *gatewayPlanBuilder) referenceGrants(gw string, refs []gatewaySecretRef) {
	names := map[string][]string{}
	for _, ref := range refs {
		if ref.Namespace != b.env.RackNamespace {
			names[ref.Namespace] = append(names[ref.Namespace], ref.Name)
		}
	}

	for ns, list := range names {
		for i, chunk := range slices.Collect(slices.Chunk(sortedUnique(list), gatewayGrantNames)) {
			to := []interface{}{}
			for _, name := range chunk {
				to = append(to, map[string]interface{}{"group": "", "kind": "Secret", "name": name})
			}

			b.add(gatewayObject(gatewayAPIVersion, "ReferenceGrant", ns, gatewayGrantName(gw, ns, i), gw, "", map[string]interface{}{
				"from": []interface{}{map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "Gateway", "namespace": b.env.RackNamespace}},
				"to":   to,
			}))
		}
	}
}

func gatewayGrantName(gw, ns string, i int) string {
	if i == 0 {
		return gatewayObjectName(gw, ns+"/"+gw, "certificates")
	}

	n := strconv.Itoa(i + 1)

	return gatewayObjectName(gw, ns+"/"+gw+"/"+n, "certificates-"+n)
}

func gatewayObject(apiVersion, kind, namespace, name, gateway, ingress string, spec map[string]interface{}) *unstructured.Unstructured {
	metadata := map[string]interface{}{
		"name":   name,
		"labels": map[string]interface{}{routerGatewayLabel: gateway},
	}
	if namespace != "" {
		metadata["namespace"] = namespace
	}
	if ingress != "" {
		metadata["annotations"] = map[string]interface{}{routerIngressAnnotation: ingress}
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": apiVersion,
		"kind":       kind,
		"metadata":   metadata,
		"spec":       spec,
	}}
}

func (b *gatewayPlanBuilder) add(o *unstructured.Unstructured) {
	key := strings.Join([]string{o.GetAPIVersion(), o.GetKind(), o.GetNamespace(), o.GetName()}, "/")
	if _, ok := b.objects[key]; !ok {
		b.objects[key] = o
	}
}

func (b *gatewayPlanBuilder) sortedObjects() []*unstructured.Unstructured {
	out := make([]*unstructured.Unstructured, 0, len(b.objects))
	for _, o := range b.objects {
		out = append(out, o)
	}

	rank := func(kind string) int {
		if i := slices.Index(gatewayObjectKinds, kind); i >= 0 {
			return i
		}
		return len(gatewayObjectKinds)
	}

	slices.SortFunc(out, func(a, c *unstructured.Unstructured) int {
		if d := rank(a.GetKind()) - rank(c.GetKind()); d != 0 {
			return d
		}
		if d := strings.Compare(a.GetNamespace(), c.GetNamespace()); d != 0 {
			return d
		}
		if d := strings.Compare(a.GetName(), c.GetName()); d != 0 {
			return d
		}
		return strings.Compare(a.GetAPIVersion(), c.GetAPIVersion())
	})

	return out
}
