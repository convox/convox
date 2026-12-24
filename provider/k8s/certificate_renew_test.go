package k8s

import (
	"testing"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestCertificateRenew(t *testing.T) {
	web := issuerTestIngress("web", time.Hour, "cert-web", "cert-web-domains")
	internal := issuerTestIngress("web-internal", time.Hour, "cert-web-domains")
	api := issuerTestIngress("api", time.Hour, "cert-api", "cert-api-domains")

	own := issuerTestIngress("own", time.Hour, "my-domains-cert")
	own.Annotations = nil

	otherApp := issuerTestIngress("web", time.Hour, "cert-web-domains")
	otherApp.Namespace = "rack-other"

	tests := []struct {
		name    string
		ings    []*networkingv1.Ingress
		certs   []cmapi.Certificate
		renewed []string
		err     string
	}{
		{
			name:  "no custom domains",
			ings:  []*networkingv1.Ingress{issuerTestIngress("web", time.Hour, "cert-web")},
			certs: []cmapi.Certificate{issuerTestCertificate("cert-web", web)},
		},
		{name: "no custom domains, no certificate", ings: []*networkingv1.Ingress{issuerTestIngress("web", time.Hour, "cert-web")}},
		{
			name:    "no ingress",
			certs:   []cmapi.Certificate{issuerTestCertificate("cert-web", nil), issuerTestCertificate("cert-web-domains", nil)},
			renewed: []string{"rack-app/cert-web-domains"},
		},
		{name: "no ingress, no certificate"},
		{
			name:    "custom domains",
			ings:    []*networkingv1.Ingress{web, internal},
			certs:   []cmapi.Certificate{issuerTestCertificate("cert-web", web), issuerTestCertificate("cert-web-domains", web)},
			renewed: []string{"rack-app/cert-web-domains"},
		},
		{name: "certificate of the user", ings: []*networkingv1.Ingress{own}},
		{name: "another app", ings: []*networkingv1.Ingress{otherApp}},
		{
			name: "missing certificate",
			ings: []*networkingv1.Ingress{web, internal},
			err:  "certificate cert-web-domains is missing, promote a new release to create it",
		},
		{
			name:    "one of two missing",
			ings:    []*networkingv1.Ingress{web, api},
			certs:   []cmapi.Certificate{issuerTestCertificate("cert-api-domains", api)},
			renewed: []string{"rack-app/cert-api-domains"},
			err:     "certificate cert-web-domains is missing, promote a new release to create it",
		},
		{
			name: "two missing",
			ings: []*networkingv1.Ingress{issuerTestIngress("a", time.Hour, "cert-web-domains"), issuerTestIngress("b", time.Hour, "cert-api-domains")},
			err:  "certificate cert-api-domains, cert-web-domains is missing, promote a new release to create it",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objs := []runtime.Object{}
			for _, ing := range tt.ings {
				objs = append(objs, ing.DeepCopy())
			}

			store := &certListTestStore{certs: tt.certs}
			p := newApplyHarness(t, objs...).p
			p.Name = "rack"
			p.CertManagerClient = certListTestCM{store: store}

			err := p.CertificateRenew("app")
			if tt.err != "" {
				require.EqualError(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.renewed, store.renewed)
		})
	}
}
