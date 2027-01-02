package k8s

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"maps"
	"math/big"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apimachinery/pkg/watch"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

var certTestSecrets = corev1.SchemeGroupVersion.WithResource("secrets")

type certTestPair struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	crt  string
	pem  string
}

func certTestIssue(t *testing.T, parent *certTestPair, notBefore, notAfter time.Time, cn string, names ...string) *certTestPair {
	t.Helper()

	pk, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	require.NoError(t, err)

	serial, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              names,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}

	issuer, signer := tmpl, pk
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}

	der, err := x509.CreateCertificate(crand.Reader, tmpl, issuer, &pk.PublicKey, signer)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	kder, err := x509.MarshalECPrivateKey(pk)
	require.NoError(t, err)

	return &certTestPair{
		cert: cert,
		key:  pk,
		crt:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		pem:  string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})),
	}
}

func certTestValid(t *testing.T, names ...string) *certTestPair {
	t.Helper()
	return certTestIssue(t, nil, passTestNow.Add(-24*time.Hour), passTestNow.AddDate(1, 0, 0), names[0], names...)
}

func certTestData(p *certTestPair) map[string]string {
	return map[string]string{corev1.TLSCertKey: p.crt, corev1.TLSPrivateKeyKey: p.pem}
}

func certTestSecret(namespace, name, rv string, kind corev1.SecretType, data map[string]string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name, ResourceVersion: rv}, Type: kind, Data: map[string][]byte{}}
	for k, v := range data {
		s.Data[k] = []byte(v)
	}
	return s
}

func certTestStore(t *testing.T, secrets ...*corev1.Secret) cache.Store {
	t.Helper()

	store := cache.NewStore(cache.MetaNamespaceKeyFunc)
	for _, s := range secrets {
		obj, err := routerGatewaySecretTransform(s.DeepCopy())
		require.NoError(t, err)
		require.NoError(t, store.Add(obj))
	}

	return store
}

func certTestSync(t *testing.T, h *passTestHarness) {
	t.Helper()

	obj, err := h.kk.Tracker().List(certTestSecrets, corev1.SchemeGroupVersion.WithKind("Secret"), "")
	require.NoError(t, err)

	list, ok := obj.(*corev1.SecretList)
	require.True(t, ok)

	secrets := []*corev1.Secret{}
	for i := range list.Items {
		secrets = append(secrets, &list.Items[i])
	}

	h.st.secrets = certTestStore(t, secrets...)
}

func certTestStored(t *testing.T, h *passTestHarness, namespace, name string) (*corev1.Secret, bool) {
	t.Helper()

	obj, err := h.kk.Tracker().Get(certTestSecrets, namespace, name)
	if ae.IsNotFound(err) {
		return nil, false
	}
	require.NoError(t, err)

	s, ok := obj.(*corev1.Secret)
	require.True(t, ok)

	return s, true
}

func certTestCalls(h *passTestHarness, names ...string) []string {
	out := []string{}

	for _, a := range h.kk.Actions() {
		if a.GetResource().Resource == "secrets" && slices.Contains(names, applyActionName(a)) {
			out = append(out, a.GetVerb()+" "+applyActionName(a))
		}
	}

	return out
}

func certTestSameData(t *testing.T, copied *corev1.Secret, crt, key string) {
	t.Helper()

	require.Equal(t, 2, len(copied.Data))
	require.True(t, bytes.Equal([]byte(crt), copied.Data[corev1.TLSCertKey]), "tls.crt differs")
	require.True(t, bytes.Equal([]byte(key), copied.Data[corev1.TLSPrivateKeyKey]), "tls.key differs")
}

func certTestListenerSetSecret(t *testing.T, h *passTestHarness, host string) (string, bool) {
	t.Helper()

	u, err := h.dc.Resource(routerGatewayGVRs["ListenerSet"]).Namespace("rack-myapp").Get(context.Background(), listenerSetName(routerGatewayPublic, host), am.GetOptions{})
	if ae.IsNotFound(err) {
		return "", false
	}
	require.NoError(t, err)

	name, ok := rgAt(t, u, "spec.listeners[0].tls.certificateRefs[0].name").(string)
	require.True(t, ok)

	return name, true
}

func certTestRack(t *testing.T) (*passTestHarness, *certTestPair) {
	t.Helper()

	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com"}, SecretName: "my-cert"}}
	h.ingress(web)

	one := certTestValid(t, "web.example.com")
	h.add(certTestSecret("rack-myapp", "my-cert", "11", "", map[string]string{corev1.TLSCertKey: one.crt, corev1.TLSPrivateKeyKey: one.pem, "ca.crt": "ca-1"}))
	certTestSync(t, h)

	return h, one
}

func TestRouterGatewaySecretTransform(t *testing.T) {
	in := certTestSecret("rack-myapp", "my-cert", "7", corev1.SecretTypeOpaque, map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key", "empty": ""})
	in.StringData = map[string]string{"extra": "value"}
	in.Labels = map[string]string{"app": "myapp"}
	in.Annotations = map[string]string{
		"kubectl.kubernetes.io/last-applied-configuration": `{"data":{"tls.key":"a2V5"}}`,
		routerGatewaySourceVersion:                         "6",
	}
	in.ManagedFields = []am.ManagedFieldsEntry{{Manager: "kubectl"}}

	obj, err := routerGatewaySecretTransform(in)
	require.NoError(t, err)

	out, ok := obj.(*corev1.Secret)
	require.True(t, ok)

	keys := []string{}
	for k, v := range out.Data {
		keys = append(keys, k)
		require.Zero(t, len(v), k)
	}
	slices.Sort(keys)
	require.Equal(t, []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey}, keys)

	require.Nil(t, out.StringData)
	require.Nil(t, out.ManagedFields)
	require.Len(t, out.Annotations, 2)
	require.Equal(t, "6", out.Annotations[routerGatewaySourceVersion])
	require.Equal(t, &gatewayCertificate{}, routerSecretCertificate(out))
	require.Equal(t, map[string]string{"app": "myapp"}, out.Labels)
	require.Equal(t, "7", out.ResourceVersion)
	require.Equal(t, corev1.SecretTypeOpaque, out.Type)

	none, err := routerGatewaySecretTransform(certTestSecret("rack-myapp", "plain", "8", "", nil))
	require.NoError(t, err)
	plain, ok := none.(*corev1.Secret)
	require.True(t, ok)
	require.Empty(t, plain.Data)
	require.Nil(t, plain.Annotations)

	other, err := routerGatewaySecretTransform("not a secret")
	require.NoError(t, err)
	require.Equal(t, "not a secret", other)
}

func TestRouterGatewaySecretTransformReplace(t *testing.T) {
	temp := cache.NewStore(cache.MetaNamespaceKeyFunc, cache.WithTransformer(routerGatewaySecretTransform))
	require.NoError(t, temp.Add(certTestSecret("rack-myapp", "my-cert", "7", corev1.SecretTypeTLS, map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"})))
	require.NoError(t, temp.Add(certTestSecret("rack-myapp", "no-key", "8", "", map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: ""})))

	store := cache.NewStore(cache.MetaNamespaceKeyFunc, cache.WithTransformer(routerGatewaySecretTransform))
	require.NoError(t, store.Replace(temp.List(), "8"))

	s := routerGatewaySecret(store, "rack-myapp", "my-cert")
	require.NotNil(t, s)
	require.True(t, routerSecretUsable(s), "keys %v", slices.Sorted(maps.Keys(s.Data)))
	for k, v := range s.Data {
		require.Zero(t, len(v), k)
	}

	missing := routerGatewaySecret(store, "rack-myapp", "no-key")
	require.NotNil(t, missing)
	require.False(t, routerSecretUsable(missing))
	require.Equal(t, []string{corev1.TLSCertKey}, slices.Sorted(maps.Keys(missing.Data)))
}

func TestRouterGatewayCertificateCopyName(t *testing.T) {
	require.Equal(t, "my-cert-envoy-tls", routerGatewayCertificateCopy("rack-myapp", "my-cert"))

	long := strings.Repeat("c", 70)
	name := routerGatewayCertificateCopy("rack-myapp", long)
	require.LessOrEqual(t, len(name), 63)
	require.True(t, strings.HasSuffix(name, "-envoy-tls"), name)
	require.NotEqual(t, name, routerGatewayCertificateCopy("rack-other", long))
}

func TestTranslateCertificateSecretTypes(t *testing.T) {
	cert := certTestValid(t, "typed.example.com", "untyped.example.com", "opaque.example.com", "nokey.example.com", "emptykey.example.com")
	untyped := certTestValid(t, "untyped.example.com")

	st := newRouterGatewayState(passTestNow)
	st.secrets = certTestStore(t,
		certTestSecret("rack-myapp", "typed", "1", corev1.SecretTypeTLS, certTestData(certTestValid(t, "typed.example.com"))),
		certTestSecret("rack-myapp", "untyped", "2", "", map[string]string{corev1.TLSCertKey: untyped.crt, corev1.TLSPrivateKeyKey: untyped.pem, "ca.crt": "ca"}),
		certTestSecret("rack-myapp", "opaque", "3", corev1.SecretTypeOpaque, certTestData(certTestValid(t, "opaque.example.com"))),
		certTestSecret("rack-myapp", "nokey", "4", "", map[string]string{corev1.TLSCertKey: cert.crt}),
		certTestSecret("rack-myapp", "emptykey", "5", "", map[string]string{corev1.TLSCertKey: cert.crt, corev1.TLSPrivateKeyKey: ""}),
	)

	ings := []*networkingv1.Ingress{}
	for _, name := range []string{"typed", "untyped", "opaque", "nokey", "emptykey", "absent"} {
		ing := passTestIngress("rack-myapp", name, "nginx", name+".example.com", nil)
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{name + ".example.com"}, SecretName: name}}
		ings = append(ings, ing)
	}

	certificate := func(t *testing.T, plan gatewayPlan, host string) string {
		t.Helper()
		ls := rgFind(plan, "ListenerSet", "rack-myapp", listenerSetName(routerGatewayPublic, host))
		if ls == nil {
			return ""
		}
		name, ok := rgAt(t, ls, "spec.listeners[0].tls.certificateRefs[0].name").(string)
		require.True(t, ok)
		return name
	}

	plan := translateIngresses(ings, routerGatewayEnv("rack-system", st, nil, passTestNow))

	require.Equal(t, "typed", certificate(t, plan, "typed.example.com"))
	require.Equal(t, "untyped-envoy-tls", certificate(t, plan, "untyped.example.com"))
	require.Equal(t, "opaque-envoy-tls", certificate(t, plan, "opaque.example.com"))

	for _, name := range []string{"typed", "untyped", "opaque"} {
		require.Empty(t, rgResult(t, plan, "rack-myapp", name).Warnings, name)
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", name+"-https")
		require.Equal(t, listenerSetName(routerGatewayPublic, name+".example.com"), rgAt(t, r, "spec.parentRefs[0].name"), name)
	}

	for _, name := range []string{"nokey", "emptykey", "absent"} {
		require.Empty(t, certificate(t, plan, name+".example.com"), name)
		require.Equal(t, []string{"certificate " + name + " for " + name + ".example.com does not exist yet: served with the default certificate"},
			rgResult(t, plan, "rack-myapp", name).Warnings, name)
		r := rgObject(t, plan, "HTTPRoute", "rack-myapp", name+"-https")
		require.Len(t, rgAt(t, r, "spec.parentRefs"), 1, name)
		require.Equal(t, "Gateway", rgAt(t, r, "spec.parentRefs[0].kind"), name)
	}

	failed := translateIngresses(ings, routerGatewayEnv("rack-system", st, map[string]bool{"rack-myapp/untyped": true}, passTestNow))
	require.Empty(t, certificate(t, failed, "untyped.example.com"))
	require.Equal(t, []string{"certificate untyped for untyped.example.com does not exist yet: served with the default certificate"},
		rgResult(t, failed, "rack-myapp", "untyped").Warnings)
	require.Equal(t, "opaque-envoy-tls", certificate(t, failed, "opaque.example.com"))

	hosts, _ := gatewayHostnames(ings, routerGatewayEnv("rack-system", st, nil, passTestNow))
	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "typed.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/typed", Secret: "typed"}, hosts["router/typed.example.com"])
	require.Equal(t, &gatewayHost{Gateway: "router", Hostname: "untyped.example.com", Namespace: "rack-myapp", Owner: "rack-myapp/untyped", Secret: "untyped", Copy: "untyped-envoy-tls"}, hosts["router/untyped.example.com"])
}

func TestRouterGatewayPassCertificateCopy(t *testing.T) {
	h, one := certTestRack(t)
	two := certTestValid(t, "web.example.com")
	three := certTestValid(t, "web.example.com")

	order := []string{}
	h.kk.PrependReactor("create", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		order = append(order, "secret "+applyActionName(a))
		return false, nil, nil
	})
	h.dc.PrependReactor("create", "listenersets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		order = append(order, "listenerset "+applyActionName(a))
		return false, nil, nil
	})

	require.NoError(t, h.pass())

	require.Equal(t, []string{"get my-cert", "create my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	require.Equal(t, []string{"secret my-cert-envoy-tls", "listenerset " + listenerSetName(routerGatewayPublic, "web.example.com")}, order)

	copied, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
	require.True(t, ok)
	require.Equal(t, corev1.SecretTypeTLS, copied.Type)
	require.Equal(t, map[string]string{routerGatewayLabel: routerGatewayPublic}, copied.Labels)
	require.Equal(t, map[string]string{routerGatewaySourceVersion: "11"}, copied.Annotations)
	certTestSameData(t, copied, one.crt, one.pem)

	name, ok := certTestListenerSetSecret(t, h, "web.example.com")
	require.True(t, ok)
	require.Equal(t, "my-cert-envoy-tls", name)

	st, ok := h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)

	t.Run("source unchanged", func(t *testing.T) {
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))

		name, ok := certTestListenerSetSecret(t, h, "web.example.com")
		require.True(t, ok)
		require.Equal(t, "my-cert-envoy-tls", name)
	})

	t.Run("source changed", func(t *testing.T) {
		require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "12", "", certTestData(two)), "rack-myapp"))
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.Equal(t, []string{"get my-cert", "update my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))

		copied, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
		require.True(t, ok)
		require.Equal(t, map[string]string{routerGatewaySourceVersion: "12"}, copied.Annotations)
		certTestSameData(t, copied, two.crt, two.pem)

		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	})

	t.Run("typed source is referenced directly", func(t *testing.T) {
		require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "13", corev1.SecretTypeTLS, certTestData(three)), "rack-myapp"))
		certTestSync(t, h)
		h.settle()

		require.NoError(t, h.pass())
		require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))

		name, ok := certTestListenerSetSecret(t, h, "web.example.com")
		require.True(t, ok)
		require.Equal(t, "my-cert", name)

		_, ok = certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
		require.True(t, ok, "the stored ListenerSet still names the copy")

		h.settle()

		require.NoError(t, h.pass())
		require.Equal(t, []string{"delete my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))

		_, ok = certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
		require.False(t, ok)
	})
}

func TestRouterGatewayPassCertificateCopyDeletedAfterListenerSet(t *testing.T) {
	h, _ := certTestRack(t)

	require.NoError(t, h.pass())
	certTestSync(t, h)
	h.settle()

	h.ingress(passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil))

	require.NoError(t, h.pass())

	require.Contains(t, h.deleted(), "delete listenersets rack-myapp/"+listenerSetName(routerGatewayPublic, "web.example.com"))
	require.NotContains(t, h.deleted(), "delete secrets rack-myapp/my-cert-envoy-tls")
	_, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
	require.True(t, ok)

	h.settle()

	require.NoError(t, h.pass())
	require.Equal(t, []string{"delete secrets rack-myapp/my-cert-envoy-tls"}, h.deleted())
	_, ok = certTestStored(t, h, "rack-myapp", "my-cert")
	require.True(t, ok)

	certTestSync(t, h)
	h.settle()

	require.NoError(t, h.pass())
	require.Empty(t, h.deleted())
}

func TestRouterGatewayPassCertificateCopyFailures(t *testing.T) {
	missing := "certificate my-cert for web.example.com does not exist yet: served with the default certificate"

	warned := func(t *testing.T, h *passTestHarness) {
		t.Helper()
		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, []string{"myapp/web: " + missing}, st.Warnings)
		_, ok = certTestListenerSetSecret(t, h, "web.example.com")
		require.False(t, ok)
	}

	t.Run("get fails", func(t *testing.T) {
		h, _ := certTestRack(t)
		h.kk.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
			if applyActionName(a) == "my-cert" {
				return true, nil, ae.NewForbidden(certTestSecrets.GroupResource(), "my-cert", errors.New("denied"))
			}
			return false, nil, nil
		})

		out := captureStdout(t, func() { require.NoError(t, h.pass()) })

		require.Equal(t, []string{"get my-cert"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
		require.Contains(t, out, "at=certificate_copy_error namespace=rack-myapp secret=my-cert copy=my-cert-envoy-tls error=\"get: Forbidden\"")
		warned(t, h)

		h.kk.ReactionChain = h.kk.ReactionChain[1:]
		h.settle()

		require.NoError(t, h.pass())
		require.Equal(t, []string{"get my-cert", "create my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
		name, ok := certTestListenerSetSecret(t, h, "web.example.com")
		require.True(t, ok)
		require.Equal(t, "my-cert-envoy-tls", name)
	})

	t.Run("fetched data lacks a key", func(t *testing.T) {
		h, one := certTestRack(t)
		require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "11", "", map[string]string{corev1.TLSCertKey: one.crt}), "rack-myapp"))

		require.NoError(t, h.pass())

		require.Equal(t, []string{"get my-cert"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
		_, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
		require.False(t, ok)
		warned(t, h)
	})

	t.Run("copy name taken", func(t *testing.T) {
		h, _ := certTestRack(t)
		h.add(certTestSecret("rack-myapp", "my-cert-envoy-tls", "3", corev1.SecretTypeTLS, map[string]string{corev1.TLSCertKey: "theirs", corev1.TLSPrivateKeyKey: "theirs"}))
		certTestSync(t, h)

		require.NoError(t, h.pass())

		require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
		warned(t, h)

		h.settle()
		require.NoError(t, h.pass())
		require.Empty(t, h.deleted())
	})

	t.Run("write refused", func(t *testing.T) {
		h, one := certTestRack(t)
		keyLine, crtLine := strings.Split(one.pem, "\n")[1], strings.Split(one.crt, "\n")[1]
		h.kk.PrependReactor("create", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, ae.NewInvalid(schema.GroupKind{Kind: "Secret"}, "my-cert-envoy-tls", field.ErrorList{field.Invalid(field.NewPath("data"), keyLine, crtLine)})
		})

		out := captureStdout(t, func() { require.NoError(t, h.pass()) })

		require.Contains(t, out, "error=\"create: Invalid\"")
		warned(t, h)

		st, ok := h.status()
		require.True(t, ok)
		for _, line := range slices.Concat(st.Blocked, st.Warnings, []string{st.Message, out}) {
			require.False(t, strings.Contains(line, keyLine) || strings.Contains(line, crtLine), "certificate data in output")
		}
	})
}

func TestRouterGatewayPassCertificateRefreshFailureKeepsCopy(t *testing.T) {
	cases := []struct {
		name, verb, target, text string
		err                      error
	}{
		{"get fails", "get", "my-cert", "get: ServiceUnavailable", ae.NewServiceUnavailable("unavailable")},
		{"update fails", "update", "my-cert-envoy-tls", "update: Conflict", ae.NewConflict(certTestSecrets.GroupResource(), "my-cert-envoy-tls", errors.New("changed"))},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, one := certTestRack(t)
			two := certTestValid(t, "web.example.com")

			require.NoError(t, h.pass())
			certTestSync(t, h)
			h.settle()

			require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "12", "", certTestData(two)), "rack-myapp"))
			certTestSync(t, h)

			h.kk.PrependReactor(c.verb, "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
				if applyActionName(a) == c.target {
					return true, nil, c.err
				}
				return false, nil, nil
			})

			out := captureStdout(t, func() { require.NoError(t, h.pass()) })

			require.Contains(t, out, "at=certificate_copy_error namespace=rack-myapp secret=my-cert copy=my-cert-envoy-tls error=\""+c.text+"\"")
			require.Empty(t, h.deleted())

			name, ok := certTestListenerSetSecret(t, h, "web.example.com")
			require.True(t, ok)
			require.Equal(t, "my-cert-envoy-tls", name)

			copied, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
			require.True(t, ok)
			require.Equal(t, map[string]string{routerGatewaySourceVersion: "11"}, copied.Annotations)
			certTestSameData(t, copied, one.crt, one.pem)

			st, ok := h.status()
			require.True(t, ok)
			require.Empty(t, st.Warnings)

			h.kk.ReactionChain = h.kk.ReactionChain[1:]
			h.settle()

			require.NoError(t, h.pass())
			require.Equal(t, []string{"get my-cert", "update my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))

			copied, ok = certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
			require.True(t, ok)
			require.Equal(t, map[string]string{routerGatewaySourceVersion: "12"}, copied.Annotations)
			certTestSameData(t, copied, two.crt, two.pem)

			name, ok = certTestListenerSetSecret(t, h, "web.example.com")
			require.True(t, ok)
			require.Equal(t, "my-cert-envoy-tls", name)
		})
	}
}

func TestRouterGatewaySecretSelector(t *testing.T) {
	selector, err := fields.ParseSelector(routerGatewaySecretSelector)
	require.NoError(t, err)

	for secretType, want := range map[corev1.SecretType]bool{
		corev1.SecretTypeOpaque:              true,
		corev1.SecretTypeTLS:                 true,
		corev1.SecretTypeServiceAccountToken: false,
		"helm.sh/release.v1":                 false,
	} {
		require.Equal(t, want, selector.Matches(fields.Set{"type": string(secretType)}), secretType)
	}
}

func TestRouterGatewayInformerSecretsByType(t *testing.T) {
	p, kk := rsSystemProvider(
		certTestSecret("rack-myapp", "my-cert", "4", "", map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"}),
		certTestSecret("rack-myapp", "token", "5", corev1.SecretTypeOpaque, map[string]string{"token": "value"}),
	)

	var mu sync.Mutex
	selectors := map[string][]string{}
	record := func(verb, selector string) {
		mu.Lock()
		defer mu.Unlock()
		selectors[verb] = append(selectors[verb], selector)
	}
	kk.PrependReactor("list", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if l, ok := a.(k8stesting.ListAction); ok {
			record("list", l.GetListRestrictions().Fields.String())
		}
		return false, nil, nil
	})
	kk.PrependWatchReactor("secrets", func(a k8stesting.Action) (bool, watch.Interface, error) {
		if w, ok := a.(k8stesting.WatchAction); ok {
			record("watch", w.GetWatchRestrictions().Fields.String())
		}
		return false, nil, nil
	})
	recorded := func(verb string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(selectors[verb])
	}

	st := newRouterGatewayState(passTestNow)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	require.True(t, p.routerGatewayInformers(ctx, st))
	require.Eventually(t, func() bool { return len(recorded("watch")) > 0 }, 5*time.Second, 10*time.Millisecond)
	for _, verb := range []string{"list", "watch"} {
		require.NotEmpty(t, recorded(verb), verb)
		for _, s := range recorded(verb) {
			require.Equal(t, "type!=helm.sh/release.v1,type!=kubernetes.io/service-account-token", s, verb)
		}
	}

	for _, name := range []string{"my-cert", "token"} {
		item, exists, err := st.secrets.GetByKey("rack-myapp/" + name)
		require.NoError(t, err)
		require.True(t, exists, name)
		s, ok := item.(*corev1.Secret)
		require.True(t, ok)
		for k, v := range s.Data {
			require.Zero(t, len(v), k)
		}
	}

	env := routerGatewayEnv("rack-system", st, nil, passTestNow)
	require.True(t, env.SecretExists("rack-myapp", "my-cert"))
	require.Equal(t, "my-cert-envoy-tls", env.SecretCopy("rack-myapp", "my-cert"))
	require.False(t, env.SecretExists("rack-myapp", "token"))

	create := func(s *corev1.Secret) {
		_, err := kk.CoreV1().Secrets(s.Namespace).Create(context.Background(), s, am.CreateOptions{})
		require.NoError(t, err)
	}

	require.Eventually(t, func() bool {
		select {
		case <-st.wake:
			return false
		case <-time.After(100 * time.Millisecond):
			return true
		}
	}, 5*time.Second, 10*time.Millisecond)

	create(certTestSecret("rack-myapp", "env", "6", corev1.SecretTypeOpaque, map[string]string{"DATABASE_URL": "value"}))
	require.Eventually(t, func() bool {
		_, exists, _ := st.secrets.GetByKey("rack-myapp/env")
		return exists
	}, 5*time.Second, 10*time.Millisecond)
	require.Never(t, func() bool { return passTestWoken(st) }, 300*time.Millisecond, 20*time.Millisecond)

	create(certTestSecret("rack-myapp", "other-cert", "7", "", map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"}))
	require.Eventually(t, func() bool { return passTestWoken(st) }, 5*time.Second, 10*time.Millisecond)
}

func TestRouterGatewaySecretRelevant(t *testing.T) {
	both := map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"}
	transformed := func(s *corev1.Secret) interface{} {
		obj, err := routerGatewaySecretTransform(s)
		require.NoError(t, err)
		return obj
	}

	copied := certTestSecret("rack-myapp", "my-cert-envoy-tls", "2", corev1.SecretTypeOpaque, nil)
	copied.Labels = map[string]string{routerGatewayLabel: routerGatewayPublic}
	copied.Annotations = map[string]string{routerGatewaySourceVersion: "1"}

	require.True(t, routerGatewaySecretRelevant(transformed(certTestSecret("rack-myapp", "typed", "1", corev1.SecretTypeTLS, nil))))
	require.True(t, routerGatewaySecretRelevant(transformed(certTestSecret("rack-myapp", "untyped", "1", "", both))))
	require.True(t, routerGatewaySecretRelevant(transformed(certTestSecret("rack-myapp", "half", "1", "", map[string]string{corev1.TLSCertKey: "crt"}))))
	require.True(t, routerGatewaySecretRelevant(transformed(copied)))
	require.True(t, routerGatewaySecretRelevant(cache.DeletedFinalStateUnknown{Key: "rack-myapp/untyped", Obj: transformed(certTestSecret("rack-myapp", "untyped", "1", "", both))}))
	require.True(t, routerGatewaySecretRelevant("unknown"))

	require.False(t, routerGatewaySecretRelevant(transformed(certTestSecret("rack-myapp", "env", "1", corev1.SecretTypeOpaque, map[string]string{"DATABASE_URL": "value"}))))
	require.False(t, routerGatewaySecretRelevant(transformed(certTestSecret("rack-myapp", "blank", "1", "", map[string]string{corev1.TLSCertKey: ""}))))
	require.False(t, routerGatewaySecretRelevant(cache.DeletedFinalStateUnknown{Key: "rack-myapp/env", Obj: transformed(certTestSecret("rack-myapp", "env", "1", "", nil))}))
}

func TestRouterGatewayUninstallDeletesCertificateCopies(t *testing.T) {
	copied := certTestSecret("rack-app", "my-cert-envoy-tls", "9", corev1.SecretTypeTLS, map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"})
	copied.Labels = map[string]string{routerGatewayLabel: routerGatewayPublic}
	copied.Annotations = map[string]string{routerGatewaySourceVersion: "8"}

	labeled := certTestSecret("rack-app", "labeled", "10", corev1.SecretTypeTLS, nil)
	labeled.Labels = map[string]string{routerGatewayLabel: routerGatewayPublic}

	source := certTestSecret("rack-app", "my-cert", "8", "", map[string]string{corev1.TLSCertKey: "crt", corev1.TLSPrivateKeyKey: "key"})

	h := newUninstallHarness(t, append(uninstallTestTyped(true), copied, labeled, source), uninstallTestObjects()...)
	status := uninstallTestStatus(time.Hour)

	done, err := h.step(status, false)
	require.NoError(t, err)
	require.False(t, done)
	require.NotContains(t, h.take(), "delete secrets rack-app/my-cert-envoy-tls")

	done, err = h.step(status, false)
	require.NoError(t, err)
	require.False(t, done)
	require.Equal(t, []string{
		"delete secrets rack-app/my-cert-envoy-tls",
		"delete gateways rack-ns/router",
		"delete gateways rack-ns/router-internal",
	}, h.take())

	for _, name := range []string{"labeled", "my-cert"} {
		_, err := h.kk.CoreV1().Secrets("rack-app").Get(context.Background(), name, am.GetOptions{})
		require.NoError(t, err, name)
	}
}

func certTestRecord(t *testing.T, crt, key string) *gatewayCertificate {
	t.Helper()

	obj, err := routerGatewaySecretTransform(certTestSecret("rack-myapp", "my-cert", "1", corev1.SecretTypeTLS, map[string]string{corev1.TLSCertKey: crt, corev1.TLSPrivateKeyKey: key}))
	require.NoError(t, err)

	s, ok := obj.(*corev1.Secret)
	require.True(t, ok)

	return routerSecretCertificate(s)
}

func certTestFingerprint(p *certTestPair) string {
	sum := sha256.Sum256(p.cert.Raw)
	return hex.EncodeToString(sum[:])
}

func TestRouterGatewaySecretTransformFingerprint(t *testing.T) {
	root := certTestIssue(t, nil, passTestNow.Add(-72*time.Hour), passTestNow.AddDate(5, 0, 0), "root")
	intermediate := certTestIssue(t, root, passTestNow.Add(-48*time.Hour), passTestNow.AddDate(2, 0, 0), "intermediate")
	leaf := certTestIssue(t, intermediate, passTestNow.Add(-24*time.Hour), passTestNow.AddDate(1, 0, 0), "web.example.com", "web.example.com")
	same := certTestIssue(t, intermediate, passTestNow.Add(-24*time.Hour), passTestNow.AddDate(1, 0, 0), "web.example.com", "web.example.com")

	alone := certTestRecord(t, leaf.crt, leaf.pem)
	chained := certTestRecord(t, leaf.crt+intermediate.crt+root.crt, leaf.pem)

	require.Len(t, alone.Fingerprint, 64)
	require.Equal(t, certTestFingerprint(leaf), alone.Fingerprint)
	require.Equal(t, alone.Fingerprint, chained.Fingerprint)
	require.NotEqual(t, alone.Fingerprint, certTestRecord(t, same.crt, same.pem).Fingerprint)
	require.Empty(t, certTestRecord(t, leaf.crt, same.pem).Fingerprint)

	obj, err := routerGatewaySecretTransform(certTestSecret("rack-myapp", "my-cert", "1", corev1.SecretTypeTLS, certTestData(leaf)))
	require.NoError(t, err)
	s, ok := obj.(*corev1.Secret)
	require.True(t, ok)
	require.Contains(t, s.Annotations[routerGatewayCertificateRecord], `"fingerprint":"`+alone.Fingerprint+`"`)
}

func TestRouterGatewaySecretTransformRecordsCertificate(t *testing.T) {
	year := passTestNow.AddDate(1, 0, 0)

	valid := certTestValid(t, "web.example.com", "*.web.example.com")
	other := certTestValid(t, "web.example.com")
	expired := certTestIssue(t, nil, passTestNow.Add(-48*time.Hour), passTestNow.Add(-time.Hour), "web.example.com", "web.example.com")
	future := certTestIssue(t, nil, passTestNow.Add(time.Hour), year, "web.example.com", "web.example.com")
	root := certTestIssue(t, nil, passTestNow.Add(-72*time.Hour), passTestNow.AddDate(5, 0, 0), "root")
	intermediate := certTestIssue(t, root, passTestNow.Add(-48*time.Hour), passTestNow.Add(-time.Hour), "intermediate")
	leaf := certTestIssue(t, intermediate, passTestNow.Add(-24*time.Hour), year, "web.example.com", "web.example.com")
	current := certTestIssue(t, root, passTestNow.Add(-36*time.Hour), year, "intermediate")
	pending := certTestIssue(t, root, passTestNow.Add(time.Hour), year, "intermediate")
	expiredRoot := certTestIssue(t, nil, passTestNow.Add(-96*time.Hour), passTestNow.Add(-2*time.Hour), "root")
	commonName := certTestIssue(t, nil, passTestNow.Add(-24*time.Hour), year, "web.example.com")

	pkcs8, err := x509.MarshalPKCS8PrivateKey(valid.key)
	require.NoError(t, err)

	block := func(kind string, data []byte, headers map[string]string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Headers: headers, Bytes: data}))
	}

	ecParameters := block("EC PARAMETERS", []byte{0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}, nil)
	legacyEncrypted := block("EC PRIVATE KEY", []byte("encrypted bytes"), map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-256-CBC,00112233445566778899AABBCCDDEEFF"})

	window := func(p *certTestPair, names ...string) *gatewayCertificate {
		return &gatewayCertificate{Valid: true, NotBefore: p.cert.NotBefore, NotAfter: p.cert.NotAfter, Names: names, Fingerprint: certTestFingerprint(p)}
	}

	for _, tt := range []struct {
		name     string
		crt, key string
		want     *gatewayCertificate
	}{
		{"valid", valid.crt, valid.pem, window(valid, "web.example.com", "*.web.example.com")},
		{"pkcs8 key", valid.crt, block("PRIVATE KEY", pkcs8, nil), window(valid, "web.example.com", "*.web.example.com")},
		{"ec parameters before the key", valid.crt, ecParameters + valid.pem, window(valid, "web.example.com", "*.web.example.com")},
		{"text around the blocks", "leaf\n" + valid.crt + "trailing", valid.pem, window(valid, "web.example.com", "*.web.example.com")},
		{"expired leaf", expired.crt, expired.pem, window(expired, "web.example.com")},
		{"not yet valid", future.crt, future.pem, window(future, "web.example.com")},
		{"expired intermediate", leaf.crt + intermediate.crt, leaf.pem, &gatewayCertificate{Valid: true, NotBefore: leaf.cert.NotBefore, NotAfter: leaf.cert.NotAfter, ChainNotBefore: intermediate.cert.NotBefore, ChainNotAfter: intermediate.cert.NotAfter, Names: []string{"web.example.com"}, Fingerprint: certTestFingerprint(leaf)}},
		{"intermediate not yet valid", leaf.crt + pending.crt, leaf.pem, &gatewayCertificate{Valid: true, NotBefore: leaf.cert.NotBefore, NotAfter: leaf.cert.NotAfter, ChainNotBefore: pending.cert.NotBefore, ChainNotAfter: pending.cert.NotAfter, Names: []string{"web.example.com"}, Fingerprint: certTestFingerprint(leaf)}},
		{"expired root after a current intermediate", leaf.crt + current.crt + expiredRoot.crt, leaf.pem, &gatewayCertificate{Valid: true, NotBefore: leaf.cert.NotBefore, NotAfter: leaf.cert.NotAfter, ChainNotBefore: current.cert.NotBefore, ChainNotAfter: expiredRoot.cert.NotAfter, Names: []string{"web.example.com"}, Fingerprint: certTestFingerprint(leaf)}},
		{"common name only", commonName.crt, commonName.pem, &gatewayCertificate{Valid: true, NotBefore: commonName.cert.NotBefore, NotAfter: commonName.cert.NotAfter, CommonName: "web.example.com", Fingerprint: certTestFingerprint(commonName)}},
		{"garbage", "not a certificate", valid.pem, &gatewayCertificate{}},
		{"key block in tls.crt", valid.pem, valid.pem, &gatewayCertificate{}},
		{"key block after the certificate", valid.crt + valid.pem, valid.pem, &gatewayCertificate{}},
		{"certificate block that does not parse", block("CERTIFICATE", []byte("not der"), nil), valid.pem, &gatewayCertificate{}},
		{"empty certificate block", block("CERTIFICATE", nil, nil), valid.pem, &gatewayCertificate{}},
		{"no key block", valid.crt, "not a key", &gatewayCertificate{}},
		{"encrypted key", valid.crt, block("ENCRYPTED PRIVATE KEY", pkcs8, nil), &gatewayCertificate{}},
		{"legacy encrypted key", valid.crt, legacyEncrypted, &gatewayCertificate{}},
		{"unsupported key", valid.crt, block("DSA PRIVATE KEY", []byte("key"), nil), &gatewayCertificate{}},
		{"key that does not parse", valid.crt, block("EC PRIVATE KEY", []byte("not a key"), nil), &gatewayCertificate{}},
		{"key that does not match", valid.crt, other.pem, &gatewayCertificate{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, certTestRecord(t, tt.crt, tt.key))
		})
	}
}

func TestRouterGatewaySecretTransformCertificateRecordIsKept(t *testing.T) {
	cert := certTestValid(t, "web.example.com")

	in := certTestSecret("rack-myapp", "my-cert", "1", "", certTestData(cert))
	in.Annotations = map[string]string{routerGatewaySourceVersion: "6"}

	first, err := routerGatewaySecretTransform(in)
	require.NoError(t, err)
	s, ok := first.(*corev1.Secret)
	require.True(t, ok)
	once := s.DeepCopy()

	require.Equal(t, &gatewayCertificate{Valid: true, NotBefore: cert.cert.NotBefore, NotAfter: cert.cert.NotAfter, Names: []string{"web.example.com"}, Fingerprint: certTestFingerprint(cert)}, routerSecretCertificate(once))
	require.Len(t, once.Annotations, 2)
	for _, line := range strings.Split(strings.TrimSpace(cert.pem), "\n") {
		for _, v := range once.Annotations {
			require.NotContains(t, v, line)
		}
	}

	second, err := routerGatewaySecretTransform(s)
	require.NoError(t, err)
	require.Equal(t, once, second)

	temp := cache.NewStore(cache.MetaNamespaceKeyFunc, cache.WithTransformer(routerGatewaySecretTransform))
	require.NoError(t, temp.Add(certTestSecret("rack-myapp", "my-cert", "1", "", certTestData(cert))))
	store := cache.NewStore(cache.MetaNamespaceKeyFunc, cache.WithTransformer(routerGatewaySecretTransform))
	require.NoError(t, store.Replace(temp.List(), "1"))
	require.Equal(t, routerSecretCertificate(once), routerSecretCertificate(routerGatewaySecret(store, "rack-myapp", "my-cert")))
}

func TestRouterGatewaySecretTransformComputesCertificateFromBytes(t *testing.T) {
	cert := certTestValid(t, "web.example.com")
	claimed := `{"valid":true,"notBefore":"2020-01-01T00:00:00Z","notAfter":"2099-01-01T00:00:00Z","names":["web.example.com"]}`

	for name, data := range map[string]map[string]string{
		"unparseable data": {corev1.TLSCertKey: "not a certificate", corev1.TLSPrivateKeyKey: cert.pem},
		"no key":           {corev1.TLSCertKey: cert.crt},
		"empty key":        {corev1.TLSCertKey: cert.crt, corev1.TLSPrivateKeyKey: ""},
		"no certificate":   {"password": "value"},
	} {
		t.Run(name, func(t *testing.T) {
			in := certTestSecret("rack-myapp", "my-cert", "1", "", data)
			in.Annotations = map[string]string{routerGatewayCertificateRecord: claimed}

			obj, err := routerGatewaySecretTransform(in)
			require.NoError(t, err)
			s, ok := obj.(*corev1.Secret)
			require.True(t, ok)

			if name == "unparseable data" {
				require.Equal(t, &gatewayCertificate{}, routerSecretCertificate(s))
				return
			}
			require.Nil(t, routerSecretCertificate(s))
			require.Nil(t, s.Annotations)
		})
	}
}

func TestRouterGatewayPassCertificateExpiresBetweenPasses(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com"}, SecretName: "my-cert"}}
	h.ingress(web)

	expiring := certTestIssue(t, nil, passTestNow.Add(-24*time.Hour), passTestNow.Add(time.Minute), "web.example.com", "web.example.com")
	h.add(certTestSecret("rack-myapp", "my-cert", "11", "", certTestData(expiring)))
	certTestSync(t, h)

	require.NoError(t, h.pass())

	name, ok := certTestListenerSetSecret(t, h, "web.example.com")
	require.True(t, ok)
	require.Equal(t, "my-cert-envoy-tls", name)
	st, ok := h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)
	require.Empty(t, st.Blocked)

	certTestSync(t, h)
	h.settle()
	h.st.now = func() time.Time { return passTestNow.Add(2 * time.Minute) }

	require.NoError(t, h.pass())

	require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	require.Contains(t, h.deleted(), "delete listenersets rack-myapp/"+listenerSetName(routerGatewayPublic, "web.example.com"))
	st, ok = h.status()
	require.True(t, ok)
	require.Equal(t, []string{"myapp/web: certificate my-cert for web.example.com has expired: served with the default certificate"}, st.Warnings)
	require.Empty(t, st.Blocked)

	route, err := h.dc.Resource(routerGatewayGVRs["HTTPRoute"]).Namespace("rack-myapp").Get(context.Background(), "web-https", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "Gateway", rgAt(t, route, "spec.parentRefs[0].kind"))
	_, err = h.dc.Resource(routerGatewayGVRs["HTTPRoute"]).Namespace("rack-myapp").Get(context.Background(), "web-redirect", am.GetOptions{})
	require.NoError(t, err)

	h.settle()

	require.NoError(t, h.pass())
	require.Equal(t, []string{"delete secrets rack-myapp/my-cert-envoy-tls"}, h.deleted())

	renewed := certTestIssue(t, nil, passTestNow, passTestNow.AddDate(1, 0, 0), "web.example.com", "web.example.com")
	require.NoError(t, h.kk.Tracker().Update(certTestSecrets, certTestSecret("rack-myapp", "my-cert", "12", "", certTestData(renewed)), "rack-myapp"))
	certTestSync(t, h)
	h.settle()

	require.NoError(t, h.pass())

	require.Equal(t, []string{"get my-cert", "create my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	name, ok = certTestListenerSetSecret(t, h, "web.example.com")
	require.True(t, ok)
	require.Equal(t, "my-cert-envoy-tls", name)
	copied, ok := certTestStored(t, h, "rack-myapp", "my-cert-envoy-tls")
	require.True(t, ok)
	certTestSameData(t, copied, renewed.crt, renewed.pem)
	st, ok = h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)
}

func TestRouterGatewayPassCertificateCopyForCoveredHostOnly(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
	rule := *web.Spec.Rules[0].DeepCopy()
	rule.Host = "myapp.rack.example.org"
	web.Spec.Rules = append(web.Spec.Rules, rule)
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com", "myapp.rack.example.org"}, SecretName: "my-cert"}}
	h.ingress(web)

	cert := certTestValid(t, "web.example.com")
	h.add(certTestSecret("rack-myapp", "my-cert", "11", "", certTestData(cert)))
	certTestSync(t, h)

	require.NoError(t, h.pass())

	require.Equal(t, []string{"get my-cert", "create my-cert-envoy-tls"}, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	name, ok := certTestListenerSetSecret(t, h, "web.example.com")
	require.True(t, ok)
	require.Equal(t, "my-cert-envoy-tls", name)
	_, ok = certTestListenerSetSecret(t, h, "myapp.rack.example.org")
	require.False(t, ok)

	st, ok := h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)
	require.Empty(t, st.Blocked)
}

func TestRouterGatewayPassCertificateUsableForNoHost(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")

	web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
	web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com"}, SecretName: "my-cert"}}
	h.ingress(web)

	cert := certTestValid(t, "other.example.com")
	h.add(certTestSecret("rack-myapp", "my-cert", "11", "", certTestData(cert)))
	certTestSync(t, h)

	require.NoError(t, h.pass())

	require.Empty(t, certTestCalls(h, "my-cert", "my-cert-envoy-tls"))
	_, ok := certTestListenerSetSecret(t, h, "web.example.com")
	require.False(t, ok)
	st, ok := h.status()
	require.True(t, ok)
	require.Empty(t, st.Warnings)
	require.Empty(t, st.Blocked)
}

func TestRouterGatewayPassCertificateChainHoldsAuto(t *testing.T) {
	year := passTestNow.AddDate(1, 0, 0)
	root := certTestIssue(t, nil, passTestNow.Add(-72*time.Hour), passTestNow.AddDate(5, 0, 0), "root")

	for _, tt := range []struct {
		name         string
		intermediate *certTestPair
		blocked      string
	}{
		{"current intermediate", certTestIssue(t, root, passTestNow.Add(-48*time.Hour), year, "intermediate"), ""},
		{"expired intermediate", certTestIssue(t, root, passTestNow.Add(-48*time.Hour), passTestNow.Add(-time.Hour), "intermediate"),
			"myapp/web: certificate my-cert for web.example.com has an expired certificate in its chain"},
		{"intermediate not yet valid", certTestIssue(t, root, passTestNow.Add(time.Hour), year, "intermediate"),
			"myapp/web: certificate my-cert for web.example.com has a certificate in its chain that is not yet valid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			kv := []string{"type", "envoy-gateway"}
			h := passTestReadyRack(t, passTestKeys(kv, "migration", "hold")...)

			web := passTestIngress("rack-myapp", "web", "nginx", "web.example.com", nil)
			web.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{"web.example.com"}, SecretName: "my-cert"}}
			h.ingress(web)

			leaf := certTestIssue(t, tt.intermediate, passTestNow.Add(-24*time.Hour), year, "web.example.com", "web.example.com")
			h.add(certTestSecret("rack-myapp", "my-cert", "11", corev1.SecretTypeTLS, map[string]string{corev1.TLSCertKey: leaf.crt + tt.intermediate.crt, corev1.TLSPrivateKeyKey: leaf.pem}))
			certTestSync(t, h)

			require.NoError(t, h.pass())
			h.settle()

			h.params(passTestKeys(kv, "migration", "auto")...)
			require.NoError(t, h.pass())

			st, ok := h.status()
			require.True(t, ok)
			require.Empty(t, st.Warnings)

			if tt.blocked == "" {
				name, ok := certTestListenerSetSecret(t, h, "web.example.com")
				require.True(t, ok)
				require.Equal(t, "my-cert", name)
				require.Empty(t, st.Blocked)
				require.Equal(t, []string{"router"}, h.patched())
				return
			}

			_, ok = certTestListenerSetSecret(t, h, "web.example.com")
			require.False(t, ok)
			require.Equal(t, []string{tt.blocked}, st.Blocked)
			require.Equal(t, "1 blocked item", st.Message)
			require.Empty(t, h.probes)
			require.Empty(t, h.patched())
			require.Equal(t, routerSelector(routerTypeNginx, routerGatewayPublic), h.service("router").Spec.Selector)
		})
	}
}
