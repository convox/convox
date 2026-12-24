package k8s

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	cmapiutil "github.com/cert-manager/cert-manager/pkg/api/util"
	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	cmv1 "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned/typed/certmanager/v1"
	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	labIssuer        = "self-signed"
	labServiceCert   = "cert-web"
	labDomainsCert   = "cert-web-domains"
	labCertAbsence   = 2 * time.Minute
	labCertRecreated = time.Minute
)

var labNginxDeployments = []string{"ingress-nginx", "ingress-nginx-internal"}

var labIssuerCertificates = []string{labServiceCert, labDomainsCert}

// ingress-shim retries a failed sync by namespace and name, so every round has its own app.
var labIssuerRounds = map[string]time.Duration{"app21": 3 * time.Second, "app22": 2 * time.Second, "app23": time.Second, "app24": 12 * time.Second}

func labIssuerDomain(app string) string {
	return "d." + app + ".lab.test"
}

func labIssuerApp(name string) labApp {
	return labApp{
		Name: name, Image: "eglab/backend:2", Port: 8080, Target: 8080, Issuer: labIssuer,
		Service: manifest.Service{
			Name:    "web",
			Port:    manifest.ServicePortScheme{Port: 8080, Scheme: "http"},
			Timeout: 60,
			Tls:     manifest.ServiceTls{Redirect: true},
			Domains: manifest.ServiceDomains{labIssuerDomain(name)},
		},
	}
}

func (r *labRack) stepCertificatesAfterContour(t *testing.T) {
	require.Equal(t, labAll(routerTypeEnvoy), r.serving(t))

	r.installCertManager(t)
	r.setParams(t, "migration", routerMigrationComplete)
	restore := r.removeNginx(t)
	r.setRouterAddresses(t)

	names := slices.Sorted(maps.Keys(labIssuerRounds))

	for _, name := range names {
		app := labIssuerApp(name)
		r.createWorkload(t, &app)
	}
	r.waitAvailable(t, 3*time.Minute)

	for _, name := range names {
		app := labIssuerApp(name)
		r.checkCertificatesAfterContour(t, &app, labIssuerRounds[name])
		r.checkIssuerServed(t, name)
	}

	r.checkCertificateRenew(t, names[0])

	for _, name := range names {
		r.deleteIssuerIngress(t, name)
		require.NoError(t, r.p.Cluster.CoreV1().Namespaces().Delete(r.ctx(), r.p.AppNamespace(name), am.DeleteOptions{}))
	}

	restore()
	r.clearRouterAddresses(t)
	r.setParams(t, "migration", routerMigrationAuto)

	require.Equal(t, labAll(routerTypeEnvoy), r.serving(t))
	require.Equal(t, r.nodePorts, r.routerNodePorts(t))
	labStepLog(t, "certificates after contour: status %s", labStatusString(r.status(t)))
}

func (r *labRack) installCertManager(t *testing.T) {
	t.Helper()

	params := map[string]interface{}{"Role": "", "KarpenterEnabled": false}

	t.Cleanup(func() {
		if os.Getenv("ROUTER_GATEWAY_LAB_KEEP") != "" {
			return
		}

		data, err := r.p.RenderTemplate("system/cert-manager", params)
		if err == nil {
			err = Delete(data, "--ignore-not-found", "--timeout=3m")
		}
		if serr := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Delete(r.ctx(), "ca", am.DeleteOptions{}); err == nil && !ae.IsNotFound(serr) {
			err = serr
		}
		labStepLog(t, "cert-manager removed, error %v", err)
	})

	start := time.Now()
	require.NoError(t, r.p.applySystemTemplate("cert-manager", params))

	labEventually(t, 3*time.Minute, time.Second, "cert-manager available", func() (bool, string) {
		for _, name := range []string{"cert-manager", "cert-manager-cainjector", "cert-manager-webhook"} {
			d, err := r.p.Cluster.AppsV1().Deployments(CERT_MANAGER_NAMESPACE).Get(r.ctx(), name, am.GetOptions{})
			if err != nil {
				return false, err.Error()
			}
			if !labDeploymentAvailable(d) {
				return false, name + " not available"
			}
		}
		return true, ""
	})

	require.NoError(t, r.p.EnsureSelfSignedCA())

	ca, err := r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Get(r.ctx(), "ca", am.GetOptions{})
	require.NoError(t, err)

	labEventually(t, 2*time.Minute, 2*time.Second, "self-signed ClusterIssuer", func() (bool, string) {
		err := r.p.applySystemTemplate("cert-manager-self-signed", map[string]interface{}{
			"CaPublic":  base64.StdEncoding.EncodeToString(ca.Data[corev1.TLSCertKey]),
			"CaPrivate": base64.StdEncoding.EncodeToString(ca.Data[corev1.TLSPrivateKeyKey]),
		})
		if err != nil {
			return false, err.Error()
		}

		issuer, err := r.p.CertManagerClient.CertmanagerV1().ClusterIssuers().Get(r.ctx(), labIssuer, am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}

		return cmapiutil.IssuerHasCondition(issuer, cmapi.IssuerCondition{Type: cmapi.IssuerConditionReady, Status: cmmeta.ConditionTrue}), fmt.Sprintf("conditions %v", issuer.Status.Conditions)
	})

	labStepLog(t, "cert-manager %s and ClusterIssuer %s ready in %s", CERT_MANAGER_IMAGE, labIssuer, time.Since(start).Round(time.Second))
}

func (r *labRack) removeNginx(t *testing.T) (restore func()) {
	t.Helper()

	deployments := r.p.Cluster.AppsV1().Deployments(r.p.Namespace)
	saved := []*appsv1.Deployment{}
	start := time.Now()

	for _, name := range labNginxDeployments {
		d, err := deployments.Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)

		annotations := maps.Clone(d.Annotations)
		delete(annotations, "deployment.kubernetes.io/revision")

		saved = append(saved, &appsv1.Deployment{ObjectMeta: am.ObjectMeta{Name: name, Namespace: d.Namespace, Labels: d.Labels, Annotations: annotations}, Spec: d.Spec})

		require.NoError(t, deployments.Delete(r.ctx(), name, am.DeleteOptions{}))
	}

	labEventually(t, 11*time.Minute, time.Second, "nginx pods gone", func() (bool, string) {
		pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "system=convox,service in (" + strings.Join(labNginxDeployments, ",") + ")"})
		if err != nil {
			return false, err.Error()
		}
		return len(pods.Items) == 0, fmt.Sprintf("%d pods left", len(pods.Items))
	})

	labStepLog(t, "nginx Deployments %v deleted, the last pod gone %s later", labNginxDeployments, time.Since(start).Round(time.Second))

	return func() {
		for _, d := range saved {
			_, err := deployments.Create(r.ctx(), d, am.CreateOptions{})
			require.NoError(t, err)
		}

		r.waitNginxRolledOut(t)
		labStepLog(t, "nginx Deployments %v back", labNginxDeployments)
	}
}

func (r *labRack) updateRouterService(t *testing.T, name string, update func(svc *corev1.Service) error) {
	t.Helper()

	labEventually(t, 30*time.Second, time.Second, "update service "+name, func() (bool, string) {
		svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		if err == nil {
			err = update(svc)
		}
		return err == nil, fmt.Sprint(err)
	})
}

func (r *labRack) routerAddress(service string) string {
	return service + "." + r.p.Domain
}

func (r *labRack) setRouterAddresses(t *testing.T) {
	t.Helper()

	services := r.p.Cluster.CoreV1().Services(r.p.Namespace)

	for _, name := range routerGatewayGateways {
		r.updateRouterService(t, name, func(svc *corev1.Service) error {
			svc.Spec.Type = corev1.ServiceTypeLoadBalancer
			_, err := services.Update(r.ctx(), svc, am.UpdateOptions{})
			return err
		})
		r.updateRouterService(t, name, func(svc *corev1.Service) error {
			svc.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{Hostname: r.routerAddress(name)}}
			_, err := services.UpdateStatus(r.ctx(), svc, am.UpdateOptions{})
			return err
		})

		svc, err := services.Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, r.routerAddress(name), svc.Status.LoadBalancer.Ingress[0].Hostname)
	}

	labStepLog(t, "router Services %v are type LoadBalancer with addresses under %s", routerGatewayGateways, r.p.Domain)
}

func (r *labRack) clearRouterAddresses(t *testing.T) {
	t.Helper()

	for _, name := range routerGatewayGateways {
		r.updateRouterService(t, name, func(svc *corev1.Service) error {
			svc.Spec.Type = corev1.ServiceTypeNodePort
			_, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Update(r.ctx(), svc, am.UpdateOptions{})
			return err
		})
	}
}

func (r *labRack) issuerCertificates(app string) cmv1.CertificateInterface {
	return r.p.CertManagerClient.CertmanagerV1().Certificates(r.p.AppNamespace(app))
}

func labCertificateReady(crt *cmapi.Certificate) bool {
	return cmapiutil.CertificateHasCondition(crt, cmapi.CertificateCondition{Type: cmapi.CertificateConditionReady, Status: cmmeta.ConditionTrue}) &&
		!cmapiutil.CertificateHasCondition(crt, cmapi.CertificateCondition{Type: cmapi.CertificateConditionIssuing, Status: cmmeta.ConditionTrue})
}

func labCertificateState(crt *cmapi.Certificate, err error) string {
	if err != nil {
		return err.Error()
	}

	owner := "none"
	if o := am.GetControllerOf(crt); o != nil {
		owner = fmt.Sprintf("%s/%s %s", o.Kind, o.Name, o.UID)
	}

	revision := 0
	if crt.Status.Revision != nil {
		revision = *crt.Status.Revision
	}

	return fmt.Sprintf("%s uid %s created %s controller owner %s ready %t revision %d", crt.Name, crt.UID, crt.CreationTimestamp.UTC().Format(time.RFC3339), owner, labCertificateReady(crt), revision)
}

func (r *labRack) waitIssuerCertificates(t *testing.T, app, what string, timeout time.Duration, check func(crt *cmapi.Certificate) bool) map[string]*cmapi.Certificate {
	t.Helper()

	out := map[string]*cmapi.Certificate{}

	labEventually(t, timeout, 200*time.Millisecond, what, func() (bool, string) {
		states := []string{}
		ok := true

		for _, name := range labIssuerCertificates {
			crt, err := r.issuerCertificates(app).Get(r.ctx(), name, am.GetOptions{})
			states = append(states, labCertificateState(crt, err))
			ok = ok && err == nil && check(crt)
			out[name] = crt
		}

		return ok, strings.Join(states, "; ")
	})

	return out
}

func (r *labRack) logIssuerState(t *testing.T, app string, since time.Time) {
	t.Helper()

	ns := r.p.AppNamespace(app)

	for _, name := range labIssuerCertificates {
		labStepLog(t, "certificate %s", labCertificateState(r.issuerCertificates(app).Get(r.ctx(), name, am.GetOptions{})))
	}

	ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), "web", am.GetOptions{})
	if err != nil {
		labStepLog(t, "ingress %s/web: %v", ns, err)
		return
	}

	writers := []string{}
	for _, f := range ing.ManagedFields {
		writers = append(writers, fmt.Sprintf("%s %s %q at %s", f.Manager, f.Operation, f.Subresource, f.Time.UTC().Format(time.RFC3339)))
	}

	labStepLog(t, "ingress %s/web uid %s created %s address %v writers %q", ns, ing.UID, ing.CreationTimestamp.UTC().Format(time.RFC3339), ing.Status.LoadBalancer.Ingress, writers)

	for _, l := range r.outputLines("ns=router_gateway at=ingress_status", since) {
		if strings.Contains(l.text, "ingress="+ns+"/web") {
			labStepLog(t, "controller %s %s", labStamp(l.at), l.text)
		}
	}

	for _, l := range r.shimLines(t, app, since) {
		labStepLog(t, "ingress-shim %s", l)
	}

	events, err := r.p.Cluster.CoreV1().Events(ns).List(r.ctx(), am.ListOptions{FieldSelector: "involvedObject.uid=" + string(ing.UID)})
	if err != nil {
		return
	}

	for i := range events.Items {
		e := &events.Items[i]
		labStepLog(t, "event %s %s: %s", e.CreationTimestamp.UTC().Format(time.RFC3339), e.Reason, e.Message)
	}
}

func (r *labRack) shimLines(t *testing.T, app string, since time.Time) []string {
	t.Helper()

	pods, err := r.p.Cluster.CoreV1().Pods(CERT_MANAGER_NAMESPACE).List(r.ctx(), am.ListOptions{LabelSelector: "app=cert-manager"})
	require.NoError(t, err)

	from := am.NewTime(since)
	out := []string{}

	for i := range pods.Items {
		raw, err := r.p.Cluster.CoreV1().Pods(CERT_MANAGER_NAMESPACE).GetLogs(pods.Items[i].Name, &corev1.PodLogOptions{SinceTime: &from}).DoRaw(r.ctx())
		if err != nil {
			continue
		}

		for _, l := range strings.Split(string(raw), "\n") {
			if strings.Contains(l, "refusing to update non-owned") && strings.Contains(l, r.p.AppNamespace(app)) {
				out = append(out, l)
			}
		}
	}

	return out
}

func (r *labRack) checkCertificatesAfterContour(t *testing.T, a *labApp, delay time.Duration) {
	t.Helper()

	ns := r.p.AppNamespace(a.Name)
	round := fmt.Sprintf("round %s", delay)

	data, err := r.p.RenderTemplate("app/certificate", map[string]interface{}{
		"App":          a.Name,
		"CertDuration": a.Service.Certificate.Duration,
		"CertIssuer":   a.Issuer,
		"HasDomains":   len(a.Service.Domains) > 0,
		"Host":         "web." + a.Name + "." + r.p.Domain,
		"Namespace":    ns,
		"Service":      a.Service,
	})
	require.NoError(t, err)
	r.create(t, data)

	unowned := r.waitIssuerCertificates(t, a.Name, round+": certificates without an owner ready", 2*time.Minute, labCertificateReady)

	for _, name := range labIssuerCertificates {
		require.Empty(t, unowned[name].OwnerReferences, name)

		_, err := r.p.Cluster.CoreV1().Secrets(ns).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err, name)

		labStepLog(t, "%s: before the ingress %s", round, labCertificateState(unowned[name], nil))
	}

	created := time.Now()

	defer func() {
		if t.Failed() {
			r.logIssuerState(t, a.Name, created)
		}
	}()

	r.create(t, r.renderIngress(t, a))

	time.Sleep(time.Until(created.Add(delay)))

	pruned := time.Now()
	for _, name := range labIssuerCertificates {
		require.NoError(t, r.issuerCertificates(a.Name).Delete(r.ctx(), name, am.DeleteOptions{}))
	}

	labStepLog(t, "%s: ingress created at %s, both certificates deleted at %s", round, labStamp(created), labStamp(pruned))

	ing, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), "web", am.GetOptions{})
	require.NoError(t, err)

	r.waitIssuerCertificates(t, a.Name, round+": certificates of the ingress", labCertAbsence, func(crt *cmapi.Certificate) bool {
		owner := am.GetControllerOf(crt)
		return crt.UID != unowned[crt.Name].UID && owner != nil && owner.Kind == "Ingress" && owner.UID == ing.UID
	})

	seen := time.Now()
	recreated := seen.Sub(pruned)

	r.waitIssuerCertificates(t, a.Name, round+": certificates of the ingress ready", labCertRecreated, labCertificateReady)

	labEventually(t, 30*time.Second, 200*time.Millisecond, round+": ingress address", func() (bool, string) {
		ing, err = r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), "web", am.GetOptions{})
		return err == nil && len(ing.Status.LoadBalancer.Ingress) == 1 && ing.Status.LoadBalancer.Ingress[0].Hostname == r.routerAddress(routerGatewayPublic), fmt.Sprintf("%v %v", ing.Status.LoadBalancer.Ingress, err)
	})

	waits, writes := []labOutputLine{}, []labOutputLine{}

	for _, l := range r.outputLines("ns=router_gateway at=ingress_status", created) {
		switch {
		case strings.HasPrefix(l.text, "ns=router_gateway at=ingress_status_wait ingress="+ns+"/web "):
			waits = append(waits, l)
		case l.text == "ns=router_gateway at=ingress_status ingress="+ns+"/web":
			writes = append(writes, l)
		}
	}

	r.logIssuerState(t, a.Name, created)
	require.Len(t, writes, 1, round)

	labStepLog(t, "%s: %d ingress_status_wait lines, address written %s after the delete, certificates of the ingress seen %s after it", round, len(waits), writes[0].at.Sub(pruned).Round(time.Millisecond), recreated.Round(time.Millisecond))

	require.Less(t, recreated, labCertRecreated, round)
	require.True(t, writes[0].at.After(pruned), "%s: address written at %s, certificates deleted at %s", round, writes[0].at, pruned)
	require.True(t, writes[0].at.Before(seen.Add(100*time.Millisecond)), "%s: the certificates came back before the address was written, at %s and %s", round, seen, writes[0].at)

	if delay >= 3*time.Second {
		require.NotEmpty(t, waits, "%s: no ingress_status_wait line", round)
	}
}

func (r *labRack) deleteIssuerIngress(t *testing.T, app string) {
	t.Helper()

	ns := r.p.AppNamespace(app)
	require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), "web", am.DeleteOptions{}))

	labEventually(t, 2*time.Minute, time.Second, "objects of ingress "+ns+"/web gone", func() (bool, string) {
		for _, name := range labIssuerCertificates {
			if _, err := r.issuerCertificates(app).Get(r.ctx(), name, am.GetOptions{}); !ae.IsNotFound(err) {
				return false, fmt.Sprintf("certificate %s: %v", name, err)
			}
		}

		for _, kind := range []string{"HTTPRoute", "ListenerSet"} {
			list, err := r.dyn.Resource(routerGatewayGVRs[kind]).Namespace(ns).List(r.ctx(), am.ListOptions{})
			if err != nil {
				return false, err.Error()
			}
			if len(list.Items) > 0 {
				return false, fmt.Sprintf("%d %s left", len(list.Items), kind)
			}
		}

		return true, ""
	})
}

func (r *labRack) checkIssuerServed(t *testing.T, app string) {
	t.Helper()

	ns := r.p.AppNamespace(app)
	addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts["router"][1])))

	for name, host := range map[string]string{labServiceCert: "web." + app + "." + r.p.Domain, labDomainsCert: labIssuerDomain(app)} {
		cert := r.secretCert(t, ns, name)

		var q labTLSResult

		labEventually(t, time.Minute, time.Second, "envoy serves https://"+host, func() (bool, string) {
			q = labTLSGet(addr, host, host, "/")
			return q.Err == "" && q.Status == 200 && q.presents(cert) && requestRouter([]byte(q.Body)) == routerTypeEnvoy, q.String()
		})

		labStepLog(t, "envoy serves https://%s/ with %s/%s: %s", host, ns, name, q)
	}
}

func (r *labRack) recordRenewals(t *testing.T, app string) (stop func() []string) {
	t.Helper()

	ctx, cancel := context.WithCancel(r.ctx())

	list, err := r.issuerCertificates(app).List(ctx, am.ListOptions{})
	require.NoError(t, err)

	w, err := r.issuerCertificates(app).Watch(ctx, am.ListOptions{ResourceVersion: list.ResourceVersion})
	require.NoError(t, err)

	seen := []string{}
	done := make(chan struct{})

	go func() {
		defer close(done)

		for ev := range w.ResultChan() {
			crt, ok := ev.Object.(*cmapi.Certificate)
			if !ok {
				continue
			}

			c := cmapiutil.GetCertificateCondition(crt, cmapi.CertificateConditionIssuing)
			if c != nil && c.Status == cmmeta.ConditionTrue && c.Reason == "ManuallyTriggered" && !slices.Contains(seen, crt.Name) {
				seen = append(seen, crt.Name)
			}
		}
	}()

	return func() []string {
		cancel()
		w.Stop()
		<-done

		return seen
	}
}

func labCertificateRevision(crt *cmapi.Certificate) int {
	if crt.Status.Revision == nil {
		return 0
	}

	return *crt.Status.Revision
}

func (r *labRack) requireRenewed(t *testing.T, app, when string) {
	t.Helper()

	before := r.waitIssuerCertificates(t, app, when+": certificates ready", labCertRecreated, labCertificateReady)

	stop := r.recordRenewals(t, app)
	require.NoError(t, r.p.CertificateRenew(app), when)

	want := labCertificateRevision(before[labDomainsCert]) + 1

	after := r.waitIssuerCertificates(t, app, when+": "+labDomainsCert+" at the next revision", labCertRecreated, func(crt *cmapi.Certificate) bool {
		return labCertificateReady(crt) && (crt.Name != labDomainsCert || labCertificateRevision(crt) == want)
	})

	issuing := stop()

	labStepLog(t, "%s: certs renew returns no error, Issuing (ManuallyTriggered) seen on %v, %s revision %d to %d, %s revision %d to %d", when, issuing,
		labDomainsCert, labCertificateRevision(before[labDomainsCert]), labCertificateRevision(after[labDomainsCert]),
		labServiceCert, labCertificateRevision(before[labServiceCert]), labCertificateRevision(after[labServiceCert]))

	require.Equal(t, []string{labDomainsCert}, issuing, when)
	require.Equal(t, labCertificateRevision(before[labServiceCert]), labCertificateRevision(after[labServiceCert]), when)
}

func (r *labRack) checkCertificateRenew(t *testing.T, app string) {
	t.Helper()

	r.requireRenewed(t, app, "renew")

	uid := r.deleteDomainsCertificate(t, app)
	r.waitDomainsCertificate(t, app, "after a delete by hand", uid)

	r.scaleDeployment(t, CERT_MANAGER_NAMESPACE, "cert-manager", 0)

	labEventually(t, 2*time.Minute, time.Second, "cert-manager stopped", func() (bool, string) {
		pods, err := r.p.Cluster.CoreV1().Pods(CERT_MANAGER_NAMESPACE).List(r.ctx(), am.ListOptions{LabelSelector: "app=cert-manager"})
		if err != nil {
			return false, err.Error()
		}
		return len(pods.Items) == 0, fmt.Sprintf("%d pods left", len(pods.Items))
	})

	uid = r.deleteDomainsCertificate(t, app)

	err := r.p.CertificateRenew(app)
	labStepLog(t, "renew without %s: %v", labDomainsCert, err)
	require.EqualError(t, err, "certificate cert-web-domains is missing, promote a new release to create it")

	r.scaleDeployment(t, CERT_MANAGER_NAMESPACE, "cert-manager", 1)
	r.waitDomainsCertificate(t, app, "after cert-manager started again", uid)
	r.requireRenewed(t, app, "renew after the certificate is back")
}

func (r *labRack) deleteDomainsCertificate(t *testing.T, app string) types.UID {
	t.Helper()

	crt, err := r.issuerCertificates(app).Get(r.ctx(), labDomainsCert, am.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, r.issuerCertificates(app).Delete(r.ctx(), labDomainsCert, am.DeleteOptions{}))

	return crt.UID
}

func (r *labRack) waitDomainsCertificate(t *testing.T, app, when string, old types.UID) {
	t.Helper()

	start := time.Now()

	crts := r.waitIssuerCertificates(t, app, labDomainsCert+" "+when, 2*time.Minute, func(crt *cmapi.Certificate) bool {
		return crt.UID != old && am.GetControllerOf(crt) != nil
	})

	labStepLog(t, "%s %s: %s after %s", labDomainsCert, when, labCertificateState(crts[labDomainsCert], nil), time.Since(start).Round(100*time.Millisecond))
}
