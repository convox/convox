package k8s

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"
)

const routerGatewaySourceVersion = "convox.com/router-gateway-source-version"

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

func (p *Provider) routerGatewayCertificates(ctx context.Context, st *routerGatewayState, ings []*networkingv1.Ingress, gateways []string) (gatewayEnv, error) {
	failed := map[string]bool{}
	tried := map[string]bool{}
	env := routerGatewayEnv(p.Namespace, st, failed)

	for {
		hosts, _ := gatewayHostnames(ings, env)

		keys := []string{}
		for key, h := range hosts {
			if h.Copy != "" && slices.Contains(gateways, h.Gateway) {
				keys = append(keys, key)
			}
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

	stored, err := p.routerGatewayLabeled(ctx, st, routerGatewayGVRs["ListenerSet"])
	if err != nil {
		return err
	}

	named := map[string]bool{}

	for _, ls := range slices.Concat(desired, stored) {
		if ls.GetKind() != "" && ls.GetKind() != "ListenerSet" {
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
