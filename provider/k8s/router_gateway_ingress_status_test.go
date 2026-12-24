package k8s

import (
	"context"
	"testing"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func issuerTestIngress(name string, age time.Duration, secrets ...string) *networkingv1.Ingress {
	ing := applyTestIngress("rack-app", name, "nginx")
	ing.UID = "ingress-uid"
	ing.CreationTimestamp = am.NewTime(time.Now().Add(-age))
	ing.Annotations = map[string]string{"cert-manager.io/cluster-issuer": "letsencrypt"}
	for _, s := range secrets {
		ing.Spec.TLS = append(ing.Spec.TLS, networkingv1.IngressTLS{Hosts: []string{s + ".example.com"}, SecretName: s})
	}

	return ing
}

func issuerTestCertificate(name string, owner *networkingv1.Ingress) cmapi.Certificate {
	crt := cmapi.Certificate{ObjectMeta: am.ObjectMeta{Namespace: "rack-app", Name: name}}
	if owner != nil {
		crt.OwnerReferences = []am.OwnerReference{*am.NewControllerRef(owner, networkingv1.SchemeGroupVersion.WithKind("Ingress"))}
	}

	return crt
}

func TestRouterGatewayIngressStatusUnownedCertificate(t *testing.T) {
	address := []networkingv1.IngressLoadBalancerIngress{{Hostname: "lb.example.com"}}
	web := issuerTestIngress("web", time.Second, "cert-web", "cert-web-domains")

	plain := issuerTestIngress("web", time.Second, "cert-web")
	plain.Annotations = nil

	addressed := issuerTestIngress("web", time.Second, "cert-web")
	addressed.Status.LoadBalancer.Ingress = []networkingv1.IngressLoadBalancerIngress{{Hostname: "old.example.com"}}

	notController := issuerTestCertificate("cert-web", web)
	notController.OwnerReferences[0].Controller = nil

	elsewhere := issuerTestCertificate("cert-web", nil)
	elsewhere.Namespace = "rack-other"

	unowned := []cmapi.Certificate{issuerTestCertificate("cert-web", nil)}

	tests := []struct {
		name    string
		ing     *networkingv1.Ingress
		certs   []cmapi.Certificate
		readErr error
		nginx   bool
		lb      []networkingv1.IngressLoadBalancerIngress
		written bool
		waits   string
		reads   []string
	}{
		{name: "unowned certificate", ing: web, certs: unowned, lb: address, waits: "cert-web", reads: []string{"rack-app/cert-web"}},
		{
			name: "unowned certificate of the custom domains", ing: web, lb: address,
			certs: []cmapi.Certificate{issuerTestCertificate("cert-web", web), issuerTestCertificate("cert-web-domains", nil)},
			waits: "cert-web-domains", reads: []string{"rack-app/cert-web", "rack-app/cert-web-domains"},
		},
		{name: "owner is not a controller", ing: web, certs: []cmapi.Certificate{notController}, lb: address, waits: "cert-web", reads: []string{"rack-app/cert-web"}},
		{name: "just inside the limit", ing: issuerTestIngress("web", 4*time.Minute, "cert-web"), certs: unowned, lb: address, waits: "cert-web", reads: []string{"rack-app/cert-web"}},
		{name: "older than the limit", ing: issuerTestIngress("web", 5*time.Minute, "cert-web"), certs: unowned, lb: address, written: true},
		{
			name: "certificates owned by the ingress", ing: web, lb: address, written: true,
			certs: []cmapi.Certificate{issuerTestCertificate("cert-web", web), issuerTestCertificate("cert-web-domains", web)},
			reads: []string{"rack-app/cert-web", "rack-app/cert-web-domains"},
		},
		{name: "no certificate", ing: web, lb: address, written: true, reads: []string{"rack-app/cert-web", "rack-app/cert-web-domains"}},
		{name: "certificate in another namespace", ing: web, certs: []cmapi.Certificate{elsewhere}, lb: address, written: true, reads: []string{"rack-app/cert-web", "rack-app/cert-web-domains"}},
		{name: "no issuer annotation", ing: plain, certs: unowned, lb: address, written: true},
		{name: "nginx present", ing: web, certs: unowned, nginx: true, lb: address},
		{name: "address already set", ing: addressed, certs: unowned, lb: address},
		{name: "no address to write", ing: web, certs: unowned},
		{
			name: "read error", ing: web, certs: unowned, readErr: ae.NewInternalError(context.DeadlineExceeded), lb: address, written: true,
			reads: []string{"rack-app/cert-web", "rack-app/cert-web-domains"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &certListTestStore{certs: tt.certs, readErr: tt.readErr}
			h := newApplyHarness(t, tt.ing.DeepCopy())
			h.p.CertManagerClient = certListTestCM{store: store}

			var err error
			out := captureStdout(t, func() {
				err = h.p.routerGatewayIngressStatus(context.Background(), []*networkingv1.Ingress{tt.ing},
					map[string]bool{routerGatewayPublic: tt.nginx}, map[string][]networkingv1.IngressLoadBalancerIngress{routerGatewayPublic: tt.lb})
			})
			require.NoError(t, err)

			require.Equal(t, tt.written, len(h.kk.Actions()) > 0, "%v", h.kk.Actions())
			require.Equal(t, tt.reads, store.reads)

			if tt.waits != "" {
				require.Equal(t, "ns=router_gateway at=ingress_status_wait ingress=rack-app/web certificate="+tt.waits+"\n", out)
			} else {
				require.NotContains(t, out, "ingress_status_wait")
			}
		})
	}
}

func TestRouterGatewayIngressStatusAfterCertificateRemoved(t *testing.T) {
	web := issuerTestIngress("web", time.Second, "cert-web")
	other := applyTestIngress("rack-app", "other", "nginx")
	lb := map[string][]networkingv1.IngressLoadBalancerIngress{routerGatewayPublic: {{Hostname: "lb.example.com"}}}

	store := &certListTestStore{certs: []cmapi.Certificate{issuerTestCertificate("cert-web", nil)}}
	h := newApplyHarness(t, []runtime.Object{web.DeepCopy(), other.DeepCopy()}...)
	h.p.CertManagerClient = certListTestCM{store: store}

	address := func(name string) []networkingv1.IngressLoadBalancerIngress {
		ing, err := h.kk.NetworkingV1().Ingresses("rack-app").Get(context.Background(), name, am.GetOptions{})
		require.NoError(t, err)
		return ing.Status.LoadBalancer.Ingress
	}

	require.NoError(t, h.p.routerGatewayIngressStatus(context.Background(), []*networkingv1.Ingress{web, other}, nil, lb))
	require.Empty(t, address("web"))
	require.Equal(t, lb[routerGatewayPublic], address("other"))

	store.certs = nil

	require.NoError(t, h.p.routerGatewayIngressStatus(context.Background(), []*networkingv1.Ingress{web}, nil, lb))
	require.Equal(t, lb[routerGatewayPublic], address("web"))
}

func TestRouterGatewayIngressStatusWithoutCertManager(t *testing.T) {
	web := issuerTestIngress("web", time.Second, "cert-web")
	h := newApplyHarness(t, web.DeepCopy())

	require.NoError(t, h.p.routerGatewayIngressStatus(context.Background(), []*networkingv1.Ingress{web}, nil,
		map[string][]networkingv1.IngressLoadBalancerIngress{routerGatewayPublic: {{Hostname: "lb.example.com"}}}))
	require.Len(t, h.kk.Actions(), 1)
}
