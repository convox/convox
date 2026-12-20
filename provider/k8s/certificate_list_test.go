package k8s

import (
	"context"
	"testing"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmclient "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned"
	cmv1 "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned/typed/certmanager/v1"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

type certListTestCM struct{ cmclient.Interface }

func (certListTestCM) CertmanagerV1() cmv1.CertmanagerV1Interface { return certListTestCMV1{} }

type certListTestCMV1 struct{ cmv1.CertmanagerV1Interface }

func (certListTestCMV1) Certificates(string) cmv1.CertificateInterface { return certListTestCerts{} }

type certListTestCerts struct{ cmv1.CertificateInterface }

func (certListTestCerts) List(context.Context, am.ListOptions) (*cmapi.CertificateList, error) {
	return &cmapi.CertificateList{}, nil
}

func certListTestNamespace(name string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: am.ObjectMeta{Name: name, Labels: map[string]string{"system": "convox", "rack": "rack1"}}}
}

func certListTestSecret(t *testing.T, namespace, name string, labels map[string]string) *corev1.Secret {
	t.Helper()

	crt, key, err := routerDefaultCertificate(time.Now())
	require.NoError(t, err)

	return &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name, Labels: labels},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: crt, corev1.TLSPrivateKeyKey: key},
	}
}

func certListTestProvider(objs ...runtime.Object) *Provider {
	objs = append(objs, certListTestNamespace("rack-system"), certListTestNamespace("rack-myapp"))

	return &Provider{
		Cluster:           fake.NewSimpleClientset(objs...),
		CertManagerClient: certListTestCM{},
		Name:              "rack1",
		Namespace:         "rack-system",
		ctx:               context.Background(),
	}
}

func certListTestIDs(t *testing.T, p *Provider, generated bool) []string {
	t.Helper()

	cs, err := p.CertificateList(structs.CertificateListOptions{Generated: options.Bool(generated)})
	require.NoError(t, err)

	ids := []string{}
	for _, c := range cs {
		ids = append(ids, c.Id)
	}

	return ids
}

func TestCertificateListRouterGatewaySecrets(t *testing.T) {
	envoyGateway := map[string]string{"control-plane": "envoy-gateway"}

	copied := certListTestSecret(t, "rack-myapp", "my-cert-envoy-tls", map[string]string{routerGatewayLabel: routerGatewayPublic})
	copied.Annotations = map[string]string{routerGatewaySourceVersion: "7"}

	p := certListTestProvider(
		certListTestSecret(t, "rack-system", "cert-abc12", map[string]string{"system": "convox", "rack": "rack1", "type": "certificate"}),
		copied,
		certListTestSecret(t, "rack-system", "router-default-cert", nil),
		certListTestSecret(t, "rack-system", "envoy-gateway", envoyGateway),
		certListTestSecret(t, "rack-system", "envoy", envoyGateway),
		certListTestSecret(t, "rack-system", "envoy-rate-limit", envoyGateway),
	)

	require.Equal(t, []string{"cert-abc12"}, certListTestIDs(t, p, false))
	require.Equal(t, []string{"cert-abc12"}, certListTestIDs(t, p, true))
}

func TestCertificateListWithoutRouterGateway(t *testing.T) {
	p := certListTestProvider(
		certListTestSecret(t, "rack-system", "cert-abc12", map[string]string{"system": "convox", "rack": "rack1", "type": "certificate"}),
		certListTestSecret(t, "rack-system", "envoy", nil),
		certListTestSecret(t, "rack-myapp", "router-default-cert", nil),
		certListTestSecret(t, "rack-myapp", "envoy-gateway", map[string]string{"control-plane": "envoy-gateway"}),
		certListTestSecret(t, "rack-myapp", "cert-web", nil),
	)

	require.ElementsMatch(t, []string{"cert-abc12", "envoy", "router-default-cert", "envoy-gateway", "cert-web"}, certListTestIDs(t, p, false))
	require.ElementsMatch(t, []string{"cert-abc12", "envoy"}, certListTestIDs(t, p, true))
}
