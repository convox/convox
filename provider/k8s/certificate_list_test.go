package k8s

import (
	"context"
	"testing"
	"time"

	cmapiutil "github.com/cert-manager/cert-manager/pkg/api/util"
	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	cmclient "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned"
	cmv1 "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned/typed/certmanager/v1"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

type certListTestCM struct {
	cmclient.Interface
	store *certListTestStore
}

func (c certListTestCM) CertmanagerV1() cmv1.CertmanagerV1Interface {
	return certListTestCMV1{store: c.store}
}

type certListTestCMV1 struct {
	cmv1.CertmanagerV1Interface
	store *certListTestStore
}

func (c certListTestCMV1) Certificates(namespace string) cmv1.CertificateInterface {
	return certListTestCerts{namespace: namespace, store: c.store}
}

type certListTestCerts struct {
	cmv1.CertificateInterface
	namespace string
	store     *certListTestStore
}

type certListTestStore struct {
	certs   []cmapi.Certificate
	readErr error
	reads   []string
	renewed []string
}

func (c certListTestCerts) List(context.Context, am.ListOptions) (*cmapi.CertificateList, error) {
	list := &cmapi.CertificateList{}
	if c.store == nil {
		return list, nil
	}

	for i := range c.store.certs {
		if c.store.certs[i].Namespace == c.namespace {
			list.Items = append(list.Items, *c.store.certs[i].DeepCopy())
		}
	}

	return list, nil
}

func (c certListTestCerts) Get(_ context.Context, name string, _ am.GetOptions) (*cmapi.Certificate, error) {
	c.store.reads = append(c.store.reads, c.namespace+"/"+name)
	if c.store.readErr != nil {
		return nil, c.store.readErr
	}

	for i := range c.store.certs {
		if c.store.certs[i].Namespace == c.namespace && c.store.certs[i].Name == name {
			return c.store.certs[i].DeepCopy(), nil
		}
	}

	return nil, ae.NewNotFound(cmapi.Resource("certificates"), name)
}

func (c certListTestCerts) UpdateStatus(_ context.Context, crt *cmapi.Certificate, _ am.UpdateOptions) (*cmapi.Certificate, error) { //nolint:gocritic // signature of cmv1.CertificateInterface
	if cmapiutil.CertificateHasCondition(crt, cmapi.CertificateCondition{Type: cmapi.CertificateConditionIssuing, Status: cmmeta.ConditionTrue}) {
		c.store.renewed = append(c.store.renewed, crt.Namespace+"/"+crt.Name)
	}

	return crt, nil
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
