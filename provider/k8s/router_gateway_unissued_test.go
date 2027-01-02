package k8s

import (
	"context"
	"errors"
	"testing"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func unissuedTestCertificate(namespace, name string, status cmmeta.ConditionStatus, since *am.Time) cmapi.Certificate {
	return cmapi.Certificate{
		ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name, CreationTimestamp: am.NewTime(passTestNow.AddDate(-1, 0, 0))},
		Status: cmapi.CertificateStatus{Conditions: []cmapi.CertificateCondition{
			{Type: cmapi.CertificateConditionIssuing, Status: cmmeta.ConditionTrue, LastTransitionTime: &am.Time{Time: passTestNow.AddDate(0, -6, 0)}},
			{Type: cmapi.CertificateConditionReady, Status: status, LastTransitionTime: since},
		}},
	}
}

func unissuedTestIngress(namespace, name, host, path, secret string) *networkingv1.Ingress {
	ing := passTestIngress(namespace, name, "nginx", host, nil)
	ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: secret}}
	ing.Spec.Rules[0].HTTP.Paths[0].Path = path
	return ing
}

func unissuedTestAPI() []*networkingv1.Ingress {
	return []*networkingv1.Ingress{
		unissuedTestIngress("rack-system", "api-ing-v1", "api.rack.test", "/", "api-certificate"),
		unissuedTestIngress("rack-system", "kubernetes-ing-v1", "api.rack.test", "/kubernetes/", "api-certificate"),
	}
}

func TestRouterGatewayUnissuedCertificateText(t *testing.T) {
	const (
		recent  = "myapp/web: certificate cert-web for web.example.com does not exist yet: served with the default certificate"
		overdue = "myapp/web: certificate cert-web for web.example.com is still not issued, requested 2026-12-19: served with the default certificate"
	)

	since := func(d time.Duration) *am.Time { return &am.Time{Time: passTestNow.Add(-d)} }
	noCondition := unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, since(48*time.Hour))
	noCondition.Status.Conditions = noCondition.Status.Conditions[:1]

	west := am.NewTime(time.Date(2026, 12, 18, 21, 30, 0, 0, time.FixedZone("west", -8*3600)))

	for _, tt := range []struct {
		name  string
		store *certListTestStore
		want  string
	}{
		{"just requested", &certListTestStore{certs: []cmapi.Certificate{unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, since(59*time.Minute))}}, recent},
		{"an hour ago", &certListTestStore{certs: []cmapi.Certificate{unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, since(time.Hour))}}, overdue},
		{"date in utc", &certListTestStore{certs: []cmapi.Certificate{unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, &west)}}, overdue},
		{"ready", &certListTestStore{certs: []cmapi.Certificate{unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionTrue, since(48*time.Hour))}}, recent},
		{"no time", &certListTestStore{certs: []cmapi.Certificate{unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, nil)}}, recent},
		{"no ready condition", &certListTestStore{certs: []cmapi.Certificate{noCondition}}, recent},
		{"no certificate", &certListTestStore{}, recent},
		{"read error", &certListTestStore{readErr: errors.New("unavailable")}, recent},
		{"no cert-manager client", nil, recent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
			if tt.store != nil {
				h.p.CertManagerClient = certListTestCM{store: tt.store}
			}
			h.ingress(unissuedTestIngress("rack-myapp", "web", "web.example.com", "/", "cert-web"))

			require.NoError(t, h.pass())

			st, ok := h.status()
			require.True(t, ok)
			require.Equal(t, []string{tt.want}, st.Warnings)
			require.Empty(t, st.Notes)
		})
	}
}

func TestRouterGatewayUnissuedCertificateReads(t *testing.T) {
	const read = "rack-myapp/cert-web"

	store := &certListTestStore{certs: []cmapi.Certificate{
		unissuedTestCertificate("rack-myapp", "cert-web", cmmeta.ConditionFalse, &am.Time{Time: passTestNow.Add(-48 * time.Hour)}),
	}}

	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	h.p.CertManagerClient = certListTestCM{store: store}

	ing := unissuedTestIngress("rack-myapp", "web", "web.example.com", "/", "cert-web")
	h.ingress(ing)

	warnings := func() []string {
		t.Helper()
		require.NoError(t, h.pass())
		st, ok := h.status()
		require.True(t, ok)
		return st.Warnings
	}

	overdue := func(date string) []string {
		return []string{"myapp/web: certificate cert-web for web.example.com is still not issued, requested " + date + ": served with the default certificate"}
	}

	require.Equal(t, overdue("2026-12-17"), warnings())
	require.Equal(t, overdue("2026-12-17"), warnings())
	require.Equal(t, []string{read}, store.reads)

	secret := &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Namespace: "rack-myapp", Name: "cert-web"},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: nil, corev1.TLSPrivateKeyKey: nil},
	}
	require.NoError(t, h.st.secrets.Add(secret))
	require.Empty(t, warnings())

	require.NoError(t, h.st.secrets.Delete(secret))
	store.certs[0].Status.Conditions[1].LastTransitionTime = &am.Time{Time: passTestNow.Add(-24 * time.Hour)}
	require.Equal(t, overdue("2026-12-18"), warnings())
	require.Equal(t, []string{read, read}, store.reads)

	routerGatewayStopInformers(h.st)
	require.Empty(t, h.st.requested)
}

func TestRouterGatewayAPICertificateNote(t *testing.T) {
	const suffix = ": served with the default certificate. The convox CLI and the Console do not check it, except for builds with --external"

	store := &certListTestStore{certs: []cmapi.Certificate{
		unissuedTestCertificate("rack-system", "api-certificate", cmmeta.ConditionFalse, &am.Time{Time: passTestNow.Add(-48 * time.Hour)}),
	}}

	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	h.p.CertManagerClient = certListTestCM{store: store}
	h.ingress(append(unissuedTestAPI(),
		unissuedTestIngress("rack-myapp", "web", "web.example.com", "/", "api-certificate"),
		unissuedTestIngress("rack-system", "registry", "registry.rack.test", "/", "registry-certificate"),
	)...)

	note := []string{"rack API certificate api-certificate for api.rack.test is still not issued, requested 2026-12-17" + suffix + ". If Let's Encrypt cannot reach port 80 of this rack, set api_cert_issuer=self-signed"}
	warnings := []string{
		"myapp/web: certificate api-certificate for web.example.com does not exist yet: served with the default certificate",
		"system/registry: certificate registry-certificate for registry.rack.test does not exist yet: served with the default certificate",
	}

	check := func() {
		t.Helper()
		st, ok := h.status()
		require.True(t, ok)
		require.Equal(t, note, st.Notes)
		require.ElementsMatch(t, warnings, st.Warnings)
		require.Zero(t, st.Gateways["public"].Blocked)
	}

	require.NoError(t, h.pass())
	check()

	sr, err := h.p.systemRouter()
	require.NoError(t, err)
	require.Equal(t, note, sr.Notes)

	h.p.APICertIssuer = ISSUER_SELF_SIGNED
	require.NoError(t, h.pass())
	st, _ := h.status()
	require.Equal(t, []string{"rack API certificate api-certificate for api.rack.test is still not issued, requested 2026-12-17" + suffix}, st.Notes)
	h.p.APICertIssuer = ""
	require.NoError(t, h.pass())

	t.Run("cache not synced", func(t *testing.T) {
		wait, synced := routerGatewaySyncWait, h.st.synced
		t.Cleanup(func() { routerGatewaySyncWait, h.st.synced = wait, synced })
		routerGatewaySyncWait = time.Millisecond
		h.st.synced = append(h.st.synced, func() bool { return false })

		require.NoError(t, h.pass())
		st, _ := h.status()
		require.Equal(t, "waiting for the cluster cache", st.Message)
		check()
	})

	t.Run("install fails", func(t *testing.T) {
		h.applyErr = errors.New("denied")

		d, err := h.kk.AppsV1().Deployments("rack-system").Get(context.Background(), routerGatewayDeployment, am.GetOptions{})
		require.NoError(t, err)
		d.Annotations[routerGatewayManifestAnnotation] = "stale"
		_, err = h.kk.AppsV1().Deployments("rack-system").Update(context.Background(), d, am.UpdateOptions{})
		require.NoError(t, err)

		require.NoError(t, h.pass())
		st, _ := h.status()
		require.Contains(t, st.Message, "envoy-gateway install: ")
		check()
	})
}

func TestRouterGatewayAPICertificateNoteExpired(t *testing.T) {
	h := passTestReadyRack(t, "type", "envoy-gateway", "migration", "hold")
	h.ingress(unissuedTestAPI()...)

	env := routerGatewayEnv("rack-system", h.st, nil, passTestNow)
	env.SecretExists = func(string, string) bool { return true }
	env.Certificate = func(string, string) *gatewayCertificate {
		return &gatewayCertificate{Valid: true, NotAfter: passTestNow.Add(-time.Hour), Names: []string{"api.rack.test"}}
	}

	tr := routerGatewayTranslation{gateways: []string{routerGatewayPublic}}
	h.p.routerGatewayCount(h.st, &tr, translateIngresses(unissuedTestAPI(), env).Ingresses, nil, nil, nil, nil, nil, nil)

	require.Empty(t, tr.warnings)
	require.Equal(t, []string{"rack API certificate api-certificate for api.rack.test has expired: served with the default certificate. The convox CLI and the Console do not check it, except for builds with --external"}, tr.notes)
}
