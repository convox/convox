package k8s

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"time"

	cmapiutil "github.com/cert-manager/cert-manager/pkg/api/util"
	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"
)

const (
	routerGatewaySourceVersion     = "convox.com/router-gateway-source-version"
	routerGatewayCertificateRecord = "convox.com/router-gateway-certificate"
)

func routerSecretCertificate(s *corev1.Secret) *gatewayCertificate {
	if s == nil {
		return nil
	}

	v, ok := s.Annotations[routerGatewayCertificateRecord]
	if !ok {
		return nil
	}

	c := &gatewayCertificate{}
	if err := json.Unmarshal([]byte(v), c); err != nil {
		return nil
	}

	return c
}

func routerSecretRecord(s *corev1.Secret) (string, bool) {
	crt, hasCrt := s.Data[corev1.TLSCertKey]
	key, hasKey := s.Data[corev1.TLSPrivateKeyKey]

	switch {
	case !hasCrt || !hasKey:
		return "", false
	case crt == nil && key == nil:
		v, ok := s.Annotations[routerGatewayCertificateRecord]
		return v, ok
	case len(crt) == 0 || len(key) == 0:
		return "", false
	}

	data, err := json.Marshal(routerCertificateRecord(crt, key))
	if err != nil {
		return "", false
	}

	return string(data), true
}

func routerCertificateRecord(crt, key []byte) gatewayCertificate {
	var c gatewayCertificate
	var leaf *x509.Certificate
	var chain []byte

	for rest := crt; len(rest) > 0; {
		block, remaining := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = remaining

		certs, err := x509.ParseCertificates(block.Bytes)
		if err != nil {
			return gatewayCertificate{}
		}

		if leaf == nil {
			if leaf, err = x509.ParseCertificate(block.Bytes); err != nil {
				return gatewayCertificate{}
			}
			c.NotBefore, c.NotAfter = leaf.NotBefore, leaf.NotAfter
		} else {
			for _, cert := range certs {
				if c.ChainNotAfter.IsZero() || cert.NotAfter.Before(c.ChainNotAfter) {
					c.ChainNotAfter = cert.NotAfter
				}
				if cert.NotBefore.After(c.ChainNotBefore) {
					c.ChainNotBefore = cert.NotBefore
				}
			}
		}

		chain = append(chain, pem.EncodeToMemory(block)...)
	}

	block := routerPrivateKeyBlock(key)
	if leaf == nil || block == nil {
		return gatewayCertificate{}
	}

	var err error

	switch block.Type {
	case "PRIVATE KEY":
		_, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "RSA PRIVATE KEY":
		_, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		_, err = x509.ParseECPrivateKey(block.Bytes)
	default:
		return gatewayCertificate{}
	}

	if err != nil {
		return gatewayCertificate{}
	}

	if _, err := tls.X509KeyPair(chain, pem.EncodeToMemory(block)); err != nil {
		return gatewayCertificate{}
	}

	sum := sha256.Sum256(leaf.Raw)

	c.Valid = true
	c.Fingerprint = hex.EncodeToString(sum[:])
	c.Names = leaf.DNSNames
	if len(c.Names) == 0 {
		c.CommonName = leaf.Subject.CommonName
	}

	return c
}

func routerPrivateKeyBlock(data []byte) *pem.Block {
	var first *pem.Block

	for len(data) > 0 {
		block, rest := pem.Decode(data)
		if block == nil {
			break
		}
		if first == nil {
			first = block
		}
		switch block.Type {
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY":
			return block
		}
		data = rest
	}

	return first
}

func routerGatewayCertificateCopy(namespace, source string) string {
	return gatewayObjectName(source, namespace+"/"+source, "envoy-tls")
}

func routerGatewaySecret(store cache.Store, namespace, name string) *corev1.Secret {
	if store == nil {
		return nil
	}

	item, exists, err := store.GetByKey(namespace + "/" + name)
	if err != nil || !exists {
		return nil
	}

	s, ok := item.(*corev1.Secret)
	if !ok {
		return nil
	}

	return s
}

func routerSecretUsable(s *corev1.Secret) bool {
	if s == nil {
		return false
	}

	_, crt := s.Data[corev1.TLSCertKey]
	_, key := s.Data[corev1.TLSPrivateKeyKey]

	return crt && key
}

func routerGatewayCopied(s *corev1.Secret) bool {
	if s == nil {
		return false
	}

	_, labeled := s.Labels[routerGatewayLabel]
	_, copied := s.Annotations[routerGatewaySourceVersion]

	return labeled && copied
}

func routerGatewayOwnedSecret(s *corev1.Secret, rackNamespace bool) bool {
	if _, ok := s.Labels[routerGatewayLabel]; ok {
		return true
	}

	return rackNamespace && (s.Name == routerDefaultCertSecret || s.Labels["control-plane"] == "envoy-gateway")
}

func routerGatewaySecretRelevant(obj interface{}) bool {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}

	s, ok := obj.(*corev1.Secret)
	if !ok {
		return true
	}

	_, crt := s.Data[corev1.TLSCertKey]
	_, key := s.Data[corev1.TLSPrivateKeyKey]

	return s.Type == corev1.SecretTypeTLS || crt || key || routerGatewayCopied(s)
}

func routerSecretError(verb string, err error) error {
	if reason := ae.ReasonForError(err); reason != am.StatusReasonUnknown {
		return errors.Errorf("%s: %s", verb, reason)
	}

	return errors.Errorf("%s failed", verb)
}

func (p *Provider) routerGatewayRequested(ctx context.Context, st *routerGatewayState) func(namespace, name string) time.Time {
	known := st.requested
	st.requested = map[gatewaySecretRef]time.Time{}

	return func(namespace, name string) time.Time {
		ref := gatewaySecretRef{Namespace: namespace, Name: name}

		at, asked := st.requested[ref]
		if asked {
			return at
		}

		if at = known[ref]; at.IsZero() {
			at = p.routerCertificateRequested(ctx, ref)
		}
		st.requested[ref] = at

		return at
	}
}

func (p *Provider) routerCertificateRequested(ctx context.Context, ref gatewaySecretRef) time.Time {
	if p.CertManagerClient == nil {
		return time.Time{}
	}

	crt, err := p.CertManagerClient.CertmanagerV1().Certificates(ref.Namespace).Get(ctx, ref.Name, am.GetOptions{})
	if err != nil {
		return time.Time{}
	}

	// cert-manager keeps this time while attempts fail and starts it again when an issued Secret goes missing.
	ready := cmapiutil.GetCertificateCondition(crt, cmapi.CertificateConditionReady)
	if ready == nil || ready.Status != cmmeta.ConditionFalse || ready.LastTransitionTime == nil {
		return time.Time{}
	}

	return ready.LastTransitionTime.Time
}

func (p *Provider) routerGatewayCertificates(ctx context.Context, st *routerGatewayState, ings []*networkingv1.Ingress, gateways []string, now time.Time, in gatewaySharedInput) (gatewayEnv, error) {
	failed := map[string]bool{}
	tried := map[string]bool{}
	env := routerGatewayEnv(p.Namespace, st, failed, now)
	env.Requested = p.routerGatewayRequested(ctx, st)

	for {
		hosts, _ := gatewayHostnames(ings, env)
		shared, _ := gatewaySharedCertificates(ings, hosts, env, in)

		keys := []string{}
		for key, h := range hosts {
			if h.Copy == "" || !slices.Contains(gateways, h.Gateway) {
				continue
			}
			if h.Shared && !slices.Contains(shared[h.Gateway], gatewaySecretRef{Namespace: h.Namespace, Name: h.Copy}) {
				continue
			}
			keys = append(keys, key)
		}
		slices.Sort(keys)

		retry := false

		for _, key := range keys {
			h := hosts[key]

			source := h.Namespace + "/" + h.Secret
			if tried[source] {
				continue
			}
			tried[source] = true

			if err := p.routerGatewayCopyCertificate(ctx, st, h); err != nil {
				if ctx.Err() != nil {
					return env, ctx.Err()
				}
				fmt.Printf("ns=router_gateway at=certificate_copy_error namespace=%s secret=%s copy=%s error=%q\n", h.Namespace, h.Secret, h.Copy, err)
				if cached := routerGatewaySecret(st.secrets, h.Namespace, h.Copy); routerGatewayCopied(cached) && routerSecretUsable(cached) {
					continue
				}
				failed[source] = true
				retry = true
			}
		}

		if !retry {
			return env, nil
		}
	}
}

func (p *Provider) routerGatewayCopyCertificate(ctx context.Context, st *routerGatewayState, h *gatewayHost) error {
	source := routerGatewaySecret(st.secrets, h.Namespace, h.Secret)
	if source == nil {
		return errors.New("source not found")
	}

	cached := routerGatewaySecret(st.secrets, h.Namespace, h.Copy)
	if cached != nil && !routerGatewayCopied(cached) {
		return errors.New("a secret with this name is not managed by the router")
	}
	if cached != nil && cached.Annotations[routerGatewaySourceVersion] == source.ResourceVersion {
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	secrets := p.Cluster.CoreV1().Secrets(h.Namespace)

	fetched, err := secrets.Get(ctx, h.Secret, am.GetOptions{})
	if err != nil {
		return routerSecretError("get", err)
	}

	crt, key := fetched.Data[corev1.TLSCertKey], fetched.Data[corev1.TLSPrivateKeyKey]
	if len(crt) == 0 || len(key) == 0 {
		return errors.New("tls.crt or tls.key is empty")
	}

	out := &corev1.Secret{
		ObjectMeta: am.ObjectMeta{
			Name:        h.Copy,
			Namespace:   h.Namespace,
			Labels:      map[string]string{routerGatewayLabel: h.Gateway},
			Annotations: map[string]string{routerGatewaySourceVersion: fetched.ResourceVersion},
		},
		Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{corev1.TLSCertKey: crt, corev1.TLSPrivateKeyKey: key},
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	verb := "update"

	if cached == nil {
		verb = "create"

		_, err = secrets.Create(ctx, out, am.CreateOptions{FieldManager: routerGatewayFieldManager})
		if ae.IsAlreadyExists(err) {
			verb = "update"

			existing, gerr := secrets.Get(ctx, h.Copy, am.GetOptions{})
			if gerr != nil {
				return routerSecretError("get", gerr)
			}
			if !routerGatewayCopied(existing) {
				return errors.New("a secret with this name is not managed by the router")
			}

			_, err = secrets.Update(ctx, out, am.UpdateOptions{FieldManager: routerGatewayFieldManager})
		}
	} else {
		_, err = secrets.Update(ctx, out, am.UpdateOptions{FieldManager: routerGatewayFieldManager})
	}

	if err != nil {
		return routerSecretError(verb, err)
	}

	fmt.Printf("ns=router_gateway at=certificate_copied namespace=%s secret=%s copy=%s\n", h.Namespace, h.Secret, h.Copy)

	return nil
}

func (p *Provider) routerGatewayDeleteStaleCopies(ctx context.Context, st *routerGatewayState, desired []*unstructured.Unstructured) error {
	if st == nil || st.secrets == nil {
		return nil
	}

	listenerSets, err := p.routerGatewayLabeled(ctx, st, routerGatewayGVRs["ListenerSet"])
	if err != nil {
		return err
	}

	gateways, err := p.routerGatewayLabeled(ctx, st, routerGatewayGVRs["Gateway"])
	if err != nil {
		return err
	}

	named := map[string]bool{}

	for _, ls := range slices.Concat(desired, listenerSets, gateways) {
		if kind := ls.GetKind(); kind != "" && kind != "ListenerSet" && kind != "Gateway" {
			continue
		}

		for _, l := range routerNestedMaps(ls.Object, "spec", "listeners") {
			tls, _ := l["tls"].(map[string]interface{})
			for _, ref := range routerNestedMaps(tls, "certificateRefs") {
				name, _ := ref["name"].(string)
				namespace, _ := ref["namespace"].(string)
				if namespace == "" {
					namespace = ls.GetNamespace()
				}
				named[namespace+"/"+name] = true
			}
		}
	}

	stale := []*corev1.Secret{}

	for _, item := range st.secrets.List() {
		s, ok := item.(*corev1.Secret)
		if !ok || s.DeletionTimestamp != nil || !routerGatewayCopied(s) || named[s.Namespace+"/"+s.Name] {
			continue
		}
		stale = append(stale, s)
	}

	slices.SortFunc(stale, func(a, b *corev1.Secret) int {
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})

	var first error

	for _, s := range stale {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := p.Cluster.CoreV1().Secrets(s.Namespace).Delete(ctx, s.Name, am.DeleteOptions{})
		switch {
		case err == nil:
			fmt.Printf("ns=router_gateway at=deleted kind=Secret namespace=%s name=%s\n", s.Namespace, s.Name)
		case ae.IsNotFound(err):
		default:
			derr := routerSecretError("delete", err)
			fmt.Printf("ns=router_gateway at=delete_error kind=Secret namespace=%s name=%s error=%q\n", s.Namespace, s.Name, derr)
			if first == nil {
				first = fmt.Errorf("delete Secret %s/%s: %w", s.Namespace, s.Name, derr)
			}
		}
	}

	return first
}

func (p *Provider) routerGatewayDeleteCopies(ctx context.Context) error {
	list, err := p.Cluster.CoreV1().Secrets(am.NamespaceAll).List(ctx, am.ListOptions{LabelSelector: routerGatewayLabel})
	if err != nil {
		return routerSecretError("list secrets", err)
	}

	for i := range list.Items {
		s := &list.Items[i]
		if !routerGatewayCopied(s) {
			continue
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := p.Cluster.CoreV1().Secrets(s.Namespace).Delete(ctx, s.Name, am.DeleteOptions{}); err != nil && !ae.IsNotFound(err) {
			return fmt.Errorf("delete Secret %s/%s: %w", s.Namespace, s.Name, routerSecretError("delete", err))
		}

		fmt.Printf("ns=router_gateway at=uninstall kind=Secret namespace=%s name=%s\n", s.Namespace, s.Name)
	}

	return nil
}
