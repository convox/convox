package k8s

import (
	"context"
	"encoding/pem"
	"fmt"
	"testing"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func certSecretActions(p *Provider, verb string) int {
	cs, ok := p.Cluster.(*fake.Clientset)
	if !ok {
		return -1
	}

	n := 0
	for _, a := range cs.Actions() {
		if a.GetVerb() == verb && a.GetResource().Resource == "secrets" {
			n++
		}
	}

	return n
}

func certSecretExists(t *testing.T, p *Provider, namespace, name string) bool {
	t.Helper()

	_, err := p.Cluster.CoreV1().Secrets(namespace).Get(context.Background(), name, am.GetOptions{})
	if kerr.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)

	return true
}

func certSecretParts(t *testing.T, domain string) (string, string) {
	t.Helper()

	c, err := common.CertificateSelfSigned(domain)
	require.NoError(t, err)

	pub, key, err := common.CertificateParts(c)
	require.NoError(t, err)

	return string(pub), string(key)
}

func TestCertificateDeleteRemovesCertificate(t *testing.T) {
	p := certListTestProvider(certListTestSecret(t, "rack-system", "cert-abc12", map[string]string{"system": "convox", "rack": "rack1", "type": "certificate"}))

	require.NoError(t, p.CertificateDelete("cert-abc12"))
	require.False(t, certSecretExists(t, p, "rack-system", "cert-abc12"))
}

func TestCertificateDeleteRemovesUnlabeledTLSSecret(t *testing.T) {
	p := certListTestProvider(certListTestSecret(t, "rack-system", "cert-0123456789abcdef", map[string]string{"system": "convox", "type": "letsencrypt-certificate"}))

	require.NoError(t, p.CertificateDelete("cert-0123456789abcdef"))
	require.False(t, certSecretExists(t, p, "rack-system", "cert-0123456789abcdef"))
}

func TestCertificateDeleteAnswersNotFoundForSecretsThatAreNotCertificates(t *testing.T) {
	p := certListTestProvider(
		&corev1.Secret{
			ObjectMeta: am.ObjectMeta{Namespace: "rack-system", Name: "api-password"},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{"password": []byte("secret")},
		},
		&corev1.Secret{
			ObjectMeta: am.ObjectMeta{Namespace: "rack-system", Name: "docker-hub-authentication"},
			Type:       corev1.SecretTypeDockerConfigJson,
			Data:       map[string][]byte{corev1.DockerConfigJsonKey: []byte("{}")},
		},
	)

	missing := p.CertificateDelete("cert-missing")
	require.Error(t, missing)
	require.True(t, kerr.IsNotFound(missing))
	require.Equal(t, `secrets "cert-missing" not found`, missing.Error())

	for _, id := range []string{"api-password", "docker-hub-authentication"} {
		err := p.CertificateDelete(id)
		require.Error(t, err, id)
		require.True(t, kerr.IsNotFound(err), id)
		require.Equal(t, fmt.Sprintf("secrets %q not found", id), err.Error())
		require.Equal(t, fmt.Sprintf("%T", missing), fmt.Sprintf("%T", err), id)
		require.True(t, certSecretExists(t, p, "rack-system", id), id)
	}

	require.Equal(t, 0, certSecretActions(p, "delete"))
}

func TestCertificateDeleteRefusesRouterSecrets(t *testing.T) {
	envoyGateway := map[string]string{"control-plane": "envoy-gateway"}

	p := certListTestProvider(
		certListTestSecret(t, "rack-system", "router-default-cert", nil),
		certListTestSecret(t, "rack-system", "envoy", envoyGateway),
		certListTestSecret(t, "rack-system", "envoy-gateway", envoyGateway),
		certListTestSecret(t, "rack-system", "envoy-rate-limit", envoyGateway),
		certListTestSecret(t, "rack-system", "web-envoy-tls", map[string]string{routerGatewayLabel: routerGatewayPublic}),
	)

	for _, id := range []string{"router-default-cert", "envoy", "envoy-gateway", "envoy-rate-limit", "web-envoy-tls"} {
		err := p.CertificateDelete(id)
		require.EqualError(t, err, fmt.Sprintf("certificate %s belongs to the router", id))
		require.True(t, certSecretExists(t, p, "rack-system", id), id)
	}

	require.Equal(t, 0, certSecretActions(p, "delete"))
}

func TestCertificateCreateRefusesBodyThatIsNotACertificate(t *testing.T) {
	_, key := certSecretParts(t, "example.com")

	for name, pub := range map[string]string{
		"not pem":     "this is not a certificate",
		"empty":       "",
		"private key": key,
		"bad der":     string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not der")})),
	} {
		t.Run(name, func(t *testing.T) {
			p := certListTestProvider()

			c, err := p.CertificateCreate(pub, key, structs.CertificateCreateOptions{})
			require.Error(t, err)
			require.Nil(t, c)
			require.Equal(t, 0, certSecretActions(p, "create"))

			ss, err := p.Cluster.CoreV1().Secrets("rack-system").List(context.Background(), am.ListOptions{})
			require.NoError(t, err)
			require.Empty(t, ss.Items)
		})
	}
}

func TestCertificateCreateStoresCertificate(t *testing.T) {
	pub, key := certSecretParts(t, "example.com")

	p := certListTestProvider()
	cs, ok := p.Cluster.(*fake.Clientset)
	require.True(t, ok)
	cs.PrependReactor("create", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if s, ok := a.(k8stesting.CreateAction).GetObject().(*corev1.Secret); ok && s.Name == "" {
			s.Name = s.GenerateName + "abc12"
		}
		return false, nil, nil
	})

	c, err := p.CertificateCreate(pub, key, structs.CertificateCreateOptions{})
	require.NoError(t, err)
	require.Equal(t, "cert-abc12", c.Id)
	require.Equal(t, "example.com", c.Domain)

	s, err := p.Cluster.CoreV1().Secrets("rack-system").Get(context.Background(), "cert-abc12", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.SecretTypeTLS, s.Type)
	require.Equal(t, pub+"\n", string(s.Data[corev1.TLSCertKey]))
	require.Equal(t, key, string(s.Data[corev1.TLSPrivateKeyKey]))
	require.Equal(t, map[string]string{"system": "convox", "rack": "rack1", "type": "certificate"}, s.Labels)
}

func TestCertificateListSkipsSecretsThatAreNotCertificates(t *testing.T) {
	_, key := certSecretParts(t, "example.com")

	malformed := func(namespace, name string, crt []byte) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{corev1.TLSCertKey: crt, corev1.TLSPrivateKeyKey: []byte(key)},
		}
	}

	p := certListTestProvider(
		certListTestSecret(t, "rack-system", "cert-abc12", map[string]string{"system": "convox", "rack": "rack1", "type": "certificate"}),
		malformed("rack-system", "cert-garbage", []byte("this is not a certificate")),
		malformed("rack-system", "cert-key", []byte(key)),
		malformed("rack-system", "cert-bad-der", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not der")})),
		&corev1.Secret{ObjectMeta: am.ObjectMeta{Namespace: "rack-system", Name: "cert-empty"}, Type: corev1.SecretTypeTLS},
		malformed("rack-myapp", "cert-web", []byte("this is not a certificate")),
	)

	require.Equal(t, []string{"cert-abc12"}, certListTestIDs(t, p, false))
	require.Equal(t, []string{"cert-abc12"}, certListTestIDs(t, p, true))
}
