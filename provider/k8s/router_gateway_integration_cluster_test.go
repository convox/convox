package k8s

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	ttemplate "text/template"
	"time"

	cmapi "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmclient "github.com/cert-manager/cert-manager/pkg/client/clientset/versioned"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/convox/logger"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	pi "k8s.io/client-go/informers/policy/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	labNamespaceLabel = "convox.com/router-gateway-it"
	labNginxImage     = "convox/ingress-nginx:1.15.1-2@sha256:4edc14733b5901ccc80d3b9722eee9ddd7de1b6ce7ce434adcaf08980c427354"
	labMirrorPublic   = "it-envoy-public"
	labMirrorInternal = "it-envoy-internal"
)

var labRouterServices = []string{"router", "router-extra", "router-internal"}

var labImages = []string{"eglab/backend:2", "eglab/labsrv:2", "eglab/itraw:1", "eglab/kubectl:1"}

var labGVRs = map[string]schema.GroupVersionResource{
	"ConfigMap":      {Version: "v1", Resource: "configmaps"},
	"Namespace":      {Version: "v1", Resource: "namespaces"},
	"Secret":         {Version: "v1", Resource: "secrets"},
	"Service":        {Version: "v1", Resource: "services"},
	"ServiceAccount": {Version: "v1", Resource: "serviceaccounts"},
	"Certificate":    {Group: "cert-manager.io", Version: "v1", Resource: "certificates"},
	"Deployment":     {Group: "apps", Version: "v1", Resource: "deployments"},
	"Role":           {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"},
	"RoleBinding":    {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "rolebindings"},
	"Ingress":        {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
}

var (
	labCRDGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	labVAPGVR = schema.GroupVersionResource{Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicies"}
)

type labEngine struct {
	*mock.TestEngine
	domain string
}

func (e labEngine) SystemHost() string { return e.domain }

func (labEngine) IngressClass() string { return "nginx" }

func (labEngine) IngressInternalClass() string { return "nginx-internal" }

type labApp struct {
	Name             string
	Internal         bool
	Image            string
	Port             int
	Target           int
	Service          manifest.Service
	Secrets          map[string][]string
	Solver           bool
	LoadHost         bool
	NoRackCert       bool
	CertificateHosts []string
	Wildcard         bool
	Issuer           string
}

type labRack struct {
	p          *Provider
	rack       string
	id         string
	kubeconfig string
	inCluster  bool
	podIP      string
	dyn        dynamic.Interface
	nodes      []string
	apps       map[string]string
	nodePorts  map[string][2]int32
	mirrors    map[string][2]int32
	selectors  map[string]map[string]string
	targets    []labTarget
	envoy      []labTarget
	namespaces []string
	upperCase  map[string]map[string]string

	wildcard    string
	wildcardPEM []byte

	stopController func()

	messagesMu sync.Mutex
	messages   []string

	outputMu sync.Mutex
	output   []labOutputLine

	budgetsMu sync.Mutex
	budgets   []labBudgetEvent
}

type labOutputLine struct {
	at   time.Time
	text string
}

func (r *labRack) recordOutput(t *testing.T) {
	t.Helper()

	pr, pw, err := os.Pipe()
	require.NoError(t, err)

	stdout := os.Stdout
	os.Stdout = pw

	done := make(chan struct{})

	go func() {
		defer close(done)

		in := bufio.NewReader(pr)

		for {
			text, err := in.ReadString('\n')
			if text != "" {
				l := labOutputLine{at: time.Now(), text: strings.TrimSpace(text)}
				fmt.Fprint(stdout, text)
				labAppend("controller.log", labStamp(l.at)+" "+l.text)

				r.outputMu.Lock()
				r.output = append(r.output, l)
				r.outputMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	t.Cleanup(func() {
		os.Stdout = stdout
		_ = pw.Close()
		<-done
	})
}

func (r *labRack) outputLines(prefix string, since time.Time) []labOutputLine {
	r.outputMu.Lock()
	defer r.outputMu.Unlock()

	out := []labOutputLine{}
	for _, l := range r.output {
		if strings.HasPrefix(l.text, prefix) && !l.at.Before(since) {
			out = append(out, l)
		}
	}

	return out
}

type labBudgetEvent struct {
	at     time.Time
	action string
	name   string
	uid    types.UID
	labels map[string]string
}

func (e *labBudgetEvent) String() string {
	return fmt.Sprintf("%s %s uid %s", labStamp(e.at), e.action, e.uid)
}

func (r *labRack) watchBudgets(t *testing.T) {
	t.Helper()

	record := func(action string, obj interface{}) {
		if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
			obj = d.Obj
		}

		pdb, ok := obj.(*policyv1.PodDisruptionBudget)
		if !ok {
			return
		}

		e := labBudgetEvent{at: time.Now(), action: action, name: pdb.Name, uid: pdb.UID, labels: maps.Clone(pdb.Labels)}
		labAppend("budgets.log", fmt.Sprintf("%s %s labels %v", pdb.Name, e.String(), e.labels))

		r.budgetsMu.Lock()
		r.budgets = append(r.budgets, e)
		r.budgetsMu.Unlock()
	}

	informer := pi.NewPodDisruptionBudgetInformer(r.p.Cluster, r.p.Namespace, 0, cache.Indexers{})

	_, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj interface{}) { record("created", obj) },
		DeleteFunc: func(obj interface{}) { record("deleted", obj) },
	})
	require.NoError(t, err)

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })

	go informer.Run(stop)
}

func (r *labRack) budgetHistory(name string) []labBudgetEvent {
	r.budgetsMu.Lock()
	defer r.budgetsMu.Unlock()

	out := []labBudgetEvent{}
	for i := range r.budgets {
		if r.budgets[i].name == name {
			out = append(out, r.budgets[i])
		}
	}

	return out
}

var labStart = time.Now()

// labStamp adds the time since the start, which a clock step on the host does not change.
func labStamp(at time.Time) string {
	return fmt.Sprintf("%s +%.3fs", at.UTC().Format("2006-01-02T15:04:05.000Z"), at.Sub(labStart).Seconds())
}

func labAppend(name, line string) {
	dir := os.Getenv("ROUTER_GATEWAY_LAB_OUT")
	if dir == "" {
		return
	}

	f, err := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the output directory is chosen by whoever runs the lab
	if err != nil {
		return
	}
	defer f.Close()

	fmt.Fprintln(f, line)
}

func (r *labRack) watchStatus(t *testing.T) {
	t.Helper()

	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		last := ""

		for {
			select {
			case <-stop:
				return
			case <-time.After(500 * time.Millisecond):
			}

			st, err := r.p.readRouterStatus(r.ctx())
			if err != nil || st.Message == last {
				continue
			}

			last = st.Message

			r.messagesMu.Lock()
			r.messages = append(r.messages, fmt.Sprintf("%s %q", time.Now().UTC().Format("15:04:05.0"), st.Message))
			r.messagesMu.Unlock()
		}
	}()

	t.Cleanup(func() {
		close(stop)
		<-done
	})
}

func (r *labRack) statusMessages() []string {
	r.messagesMu.Lock()
	defer r.messagesMu.Unlock()

	return slices.Clone(r.messages)
}

func labApps(domain string) []labApp {
	web := func(s manifest.Service) manifest.Service {
		s.Name = "web"
		if s.Port.Port == 0 {
			s.Port = manifest.ServicePortScheme{Port: 8080, Scheme: "http"}
		}
		if s.Timeout == 0 {
			s.Timeout = 60
		}
		return s
	}

	host := func(app string) string { return "web." + app + "." + domain }

	return []labApp{
		{Name: "app01", Image: "eglab/backend:2", Port: 8080, Target: 8080, LoadHost: true, Solver: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{"www.app01.lab.test"}}),
			Secrets: map[string][]string{"cert-web": {host("app01")}, "cert-web-domains": {"www.app01.lab.test"}}},
		{Name: "app02", Image: "eglab/backend:2", Port: 8080, Target: 8080, LoadHost: true,
			Service: web(manifest.Service{Timeout: 600, Sticky: true, Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{"a.app02.lab.test", "b.app02.lab.test"}}),
			Secrets: map[string][]string{"cert-web": {host("app02")}, "cert-web-domains": {"a.app02.lab.test", "b.app02.lab.test"}}},
		{Name: "app03", Image: "eglab/backend:2", Port: 8080, Target: 8080, LoadHost: true,
			Service: web(manifest.Service{Whitelist: "0.0.0.0/0", Tls: manifest.ServiceTls{Redirect: true}}),
			Secrets: map[string][]string{"cert-web": {host("app03")}}},
		{Name: "app04", Image: "eglab/backend:2", Port: 8443, Target: 8443, LoadHost: true,
			Service: web(manifest.Service{Port: manifest.ServicePortScheme{Port: 8443, Scheme: "https"}, Tls: manifest.ServiceTls{Redirect: true}}),
			Secrets: map[string][]string{"cert-web": {host("app04")}}},
		{Name: "app05", Image: "eglab/backend:2", Port: 8080, Target: 8080, LoadHost: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}})},
		{Name: "app06", Image: "eglab/backend:2", Port: 8080, Target: 8080, LoadHost: true, Internal: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}})},
		{Name: "app07", Image: "eglab/itraw:1", Port: 8080, Target: 8080,
			Service: web(manifest.Service{}),
			Secrets: map[string][]string{"cert-web": {host("app07")}}},
		{Name: "app08", Image: "eglab/labsrv:2", Port: 50051, Target: 9000,
			Service: web(manifest.Service{Port: manifest.ServicePortScheme{Port: 50051, Scheme: "grpc"}, Tls: manifest.ServiceTls{Redirect: true}}),
			Secrets: map[string][]string{"cert-web": {host("app08")}}},
		{Name: "app10", Image: "eglab/backend:2", Port: 8080, Target: 8080,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Certificate: manifest.Certificate{Id: labAppCertificate}})},
		{Name: "app11", Image: "eglab/backend:2", Port: 8080, Target: 8080,
			Service: web(manifest.Service{}),
			Secrets: map[string][]string{"cert-web": {host("app11")}}},
		{Name: "app12", Image: "eglab/labsrv:2", Port: 50051, Target: 9000, Internal: true,
			Service: web(manifest.Service{Port: manifest.ServicePortScheme{Port: 50051, Scheme: "grpc"}, Tls: manifest.ServiceTls{Redirect: true}})},
		{Name: "app13", Image: "eglab/labsrv:2", Port: 50051, Target: 9000,
			Service: web(manifest.Service{Port: manifest.ServicePortScheme{Port: 50051, Scheme: "grpc"}}),
			Secrets: map[string][]string{"cert-web": {host("app13")}}},
		{Name: "app14", Image: "eglab/backend:2", Port: 8080, Target: 8080,
			Service: web(manifest.Service{Timeout: labLongTimeout}),
			Secrets: map[string][]string{"cert-web": {host("app14")}}},
		{Name: "app15", Image: "eglab/backend:2", Port: 8080, Target: 8080, Internal: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{"d.app15.lab.test"}}),
			Secrets: map[string][]string{"cert-web-domains": {"d.app15.lab.test"}}},
		{Name: "app16", Image: "eglab/backend:2", Port: 8080, Target: 8080, NoRackCert: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{"d.app16.lab.test"}}),
			Secrets: map[string][]string{"cert-web-domains": {"d.app16.lab.test"}}},
		{Name: "app17", Image: "eglab/backend:2", Port: 8080, Target: 8080, CertificateHosts: []string{labCoveredHost},
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{labCoveredHost}, Certificate: manifest.Certificate{Id: labCoveredCertificate}})},
		{Name: "app18", Image: "eglab/backend:2", Port: 8080, Target: 8080, Wildcard: true,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{labWildHTTP}})},
		{Name: "app19", Image: "eglab/labsrv:2", Port: 50051, Target: 9000, Wildcard: true,
			Service: web(manifest.Service{Port: manifest.ServicePortScheme{Port: 50051, Scheme: "grpc"}, Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{labWildGRPC}})},
		{Name: "app20", Image: "eglab/backend:2", Port: 8080, Target: 8080,
			Service: web(manifest.Service{Tls: manifest.ServiceTls{Redirect: true}, Domains: manifest.ServiceDomains{labWildExact}}),
			Secrets: map[string][]string{"cert-web": {host("app20")}, "cert-web-domains": {labWildExact}}},
	}
}

const (
	labAppCertificate     = "lab-cert-app10"
	labCoveredCertificate = "lab-cert-app17"
	labCoveredHost        = "d.app17.lab.test"
	labSolver             = "cm-acme-http-solver-rack"
	labSolverPath         = "/.well-known/acme-challenge/rack-token"
	labLongTimeout        = 604800
	labOutside            = "outside"
	labOutsideSecret      = "cert-outside"
	labExpired            = "expired"
	labExpiredCert        = "cert-expired"
	labMismatch           = "mismatch"
	labMismatchCert       = "cert-mismatch"
	labExpiring           = "expiring"
	labExpiringCert       = "cert-expiring"
	labChain              = "chain"
	labChainCert          = "cert-chain"
	labWildDomain         = "wild.lab.test"
	labWildHTTP           = "a.wild.lab.test"
	labWildGRPC           = "g.wild.lab.test"
	labWildExact          = "c.wild.lab.test"
	labMoveCert           = "cert-move"
	labMoveIngress        = "move"
	labKeptDomain         = "kept.lab.test"
	labKeptIngress        = "kept"
	labKeptCert           = "cert-kept"
)

const labFixtureObjects = `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Solver}}
  namespace: {{.Namespace}}
  labels: {app: {{.Solver}}}
spec:
  replicas: 1
  selector:
    matchLabels: {app: {{.Solver}}}
  template:
    metadata:
      labels: {app: {{.Solver}}}
    spec:
      containers:
      - name: solver
        image: eglab/itraw:1
        imagePullPolicy: IfNotPresent
        readinessProbe:
          httpGet: {path: /, port: 8080}
          periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata: {name: {{.Solver}}, namespace: {{.Namespace}}}
spec:
  selector: {app: {{.Solver}}}
  ports:
  - {name: http, port: 8089, protocol: TCP, targetPort: 8080}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: {{.Solver}}
  namespace: {{.Namespace}}
  labels: {acme.cert-manager.io/http-domain: "2345678", acme.cert-manager.io/http-token: "8765432", acme.cert-manager.io/http01-solver: "true"}
  annotations:
    kubernetes.io/ingress.class: nginx
    nginx.ingress.kubernetes.io/whitelist-source-range: 0.0.0.0/0,::/0
spec:
  rules:
  - host: {{.SolverHost}}
    http:
      paths:
      - path: {{.SolverPath}}
        pathType: ImplementationSpecific
        backend:
          service: {name: {{.Solver}}, port: {number: 8089}}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: first
  namespace: {{.SharedNamespace}}
  labels: {app: first}
spec:
  replicas: 1
  selector:
    matchLabels: {app: first}
  template:
    metadata:
      labels: {app: first}
    spec:
      containers:
      - name: first
        image: eglab/itraw:1
        imagePullPolicy: IfNotPresent
        readinessProbe:
          httpGet: {path: /, port: 8080}
          periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata: {name: first, namespace: {{.SharedNamespace}}}
spec:
  selector: {app: first}
  ports:
  - {name: http, port: 8080, protocol: TCP, targetPort: 8080}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: {{.Outside}}
  namespace: {{.OutsideNamespace}}
spec:
  ingressClassName: nginx
  tls:
  - hosts: [{{index .OutsideHosts 0}}]
    secretName: {{.OutsideSecret}}
  - hosts: [{{index .OutsideHosts 2}}]
  rules:
{{- range .OutsideHosts}}
  - host: {{.}}
    http:
      paths:
      - path: /
        pathType: Prefix
        backend:
          service: {name: web, port: {number: 8080}}
{{- end}}
`

func (r *labRack) solverHost() string {
	return r.apps["app03"]
}

func (r *labRack) sharedHost() string {
	return "shared.app11." + r.p.Domain
}

func (r *labRack) outsideHosts() []string {
	return []string{"tls-a.app07." + r.p.Domain, "tls-b.app07." + r.p.Domain, "tls-c.app07." + r.p.Domain}
}

func (r *labRack) certificateHost(name string) string {
	return name + ".app03." + r.p.Domain
}

func (r *labRack) createCertificateFixtures(t *testing.T) {
	t.Helper()

	ns := r.p.AppNamespace("app03")

	expired := r.certificateHost(labExpired)
	cert, key, err := labCertificateWindow(time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), expired)
	require.NoError(t, err)
	r.createTLSSecretPEM(t, ns, labExpiredCert, cert, key)
	r.createPathIngress(t, ns, labExpired, expired, "/", "web", 8080, labExpiredCert)

	mismatch := r.certificateHost(labMismatch)
	cert, _, err = labCertificate(mismatch)
	require.NoError(t, err)
	_, key, err = labCertificate(mismatch)
	require.NoError(t, err)
	r.createTLSSecretPEM(t, ns, labMismatchCert, cert, key)
	r.createPathIngress(t, ns, labMismatch, mismatch, "/", "web", 8080, labMismatchCert)
}

func (r *labRack) createFixtures(t *testing.T) {
	t.Helper()

	ns := r.p.AppNamespace("app11")
	outside := r.outsideHosts()

	r.createTLSSecret(t, r.p.AppNamespace("app07"), labOutsideSecret, outside[0])
	r.createTLSSecret(t, r.p.AppNamespace("app14"), labMoveCert, "*.app08."+r.p.Domain, "*.app14."+r.p.Domain)
	r.createCertificateFixtures(t)

	r.create(t, r.render(t, labFixtureObjects, map[string]interface{}{
		"Solver":           labSolver,
		"SolverHost":       r.solverHost(),
		"SolverPath":       labSolverPath,
		"SharedNamespace":  ns,
		"Outside":          labOutside,
		"OutsideNamespace": r.p.AppNamespace("app07"),
		"OutsideHosts":     outside,
		"OutsideSecret":    labOutsideSecret,
	}))

	var prev *networkingv1.Ingress

	for _, c := range []struct{ name, path, service string }{
		{"zeta", "/", "first"},
		{"alpha", "/", "web"},
		{"beta", "/c", "web"},
	} {
		for attempt := 1; ; attempt++ {
			if prev != nil {
				time.Sleep(1100 * time.Millisecond)
			}

			ing := r.createPathIngress(t, ns, c.name, r.sharedHost(), c.path, c.service, 8080, "")
			labStepLog(t, "shared path ingress %s/%s attempt %d created at %s, creationTimestamp %s", ns, ing.Name, attempt, time.Now().UTC().Format(time.RFC3339Nano), ing.CreationTimestamp.UTC().Format(time.RFC3339))

			if prev == nil || ing.CreationTimestamp.After(prev.CreationTimestamp.Time) {
				prev = ing
				break
			}

			require.Less(t, attempt, 5, "creationTimestamp of %s is not after %s", ing.Name, prev.Name)
			require.NoError(t, r.p.Cluster.NetworkingV1().Ingresses(ns).Delete(r.ctx(), ing.Name, am.DeleteOptions{}))

			labEventually(t, 30*time.Second, 200*time.Millisecond, "ingress "+ing.Name+" deleted", func() (bool, string) {
				_, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Get(r.ctx(), ing.Name, am.GetOptions{})
				return ae.IsNotFound(err), fmt.Sprint(err)
			})
		}
	}
}

func (r *labRack) createPathIngress(t *testing.T, ns, name, host, path, service string, port int32, secret string) *networkingv1.Ingress {
	t.Helper()

	class := "nginx"
	prefix := networkingv1.PathTypePrefix

	ing := &networkingv1.Ingress{
		ObjectMeta: am.ObjectMeta{Name: name, Namespace: ns},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &class,
			Rules: []networkingv1.IngressRule{{
				Host: host,
				IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
					Path:     path,
					PathType: &prefix,
					Backend:  networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: service, Port: networkingv1.ServiceBackendPort{Number: port}}},
				}}}},
			}},
		},
	}

	if secret != "" {
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: secret}}
	}

	created, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Create(r.ctx(), ing, am.CreateOptions{})
	require.NoError(t, err)

	return created
}

func (r *labRack) createAppCertificate(t *testing.T, a *labApp) {
	t.Helper()

	if !a.Wildcard {
		hosts := labHosts(a, r.p.Domain)
		if len(a.CertificateHosts) > 0 {
			hosts = a.CertificateHosts
		}

		cert, key, err := labCertificate(hosts...)
		require.NoError(t, err)

		_, err = r.p.Cluster.CoreV1().Secrets(r.p.Namespace).Create(r.ctx(), &corev1.Secret{
			ObjectMeta: am.ObjectMeta{Name: a.Service.Certificate.Id, Namespace: r.p.Namespace, Labels: map[string]string{"system": "convox", "type": "certificate"}},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key},
		}, am.CreateOptions{})
		require.NoError(t, err)
	}

	data, err := r.p.releaseTemplateCertSecret(&structs.App{Name: a.Name}, a.Service)
	require.NoError(t, err)

	r.create(t, data)
}

func (r *labRack) importWildcard(t *testing.T) {
	t.Helper()

	cert, key, err := labCertificate("*." + labWildDomain)
	require.NoError(t, err)

	c, err := r.p.CertificateCreate(string(cert), string(key), structs.CertificateCreateOptions{})
	require.NoError(t, err)

	r.wildcard, r.wildcardPEM = c.Id, cert

	labStepLog(t, "wildcard certificate imported into %s as %s: %s, domains %v", r.p.Namespace, c.Id, labLeafString(labLeaf(cert)), c.Domains)
}

func (r *labRack) rotateAppCertificate(t *testing.T, app string) (cert []byte, secret *corev1.Secret) {
	t.Helper()

	cert, key, err := labCertificate(r.apps[app])
	require.NoError(t, err)

	sources := r.p.Cluster.CoreV1().Secrets(r.p.Namespace)

	source, err := sources.Get(r.ctx(), labAppCertificate, am.GetOptions{})
	require.NoError(t, err)

	source.Data = map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key}

	source, err = sources.Update(r.ctx(), source, am.UpdateOptions{})
	require.NoError(t, err)

	hash, err := secretDataHash(source)
	require.NoError(t, err)

	secrets := r.p.Cluster.CoreV1().Secrets(r.p.AppNamespace(app))

	cur, err := secrets.Get(r.ctx(), labAppCertificate, am.GetOptions{})
	require.NoError(t, err)

	if cur.Annotations == nil {
		cur.Annotations = map[string]string{}
	}
	cur.Annotations[AnnotationSecretDataHash] = hash
	cur.Data = source.Data

	secret, err = secrets.Update(r.ctx(), cur, am.UpdateOptions{})
	require.NoError(t, err)

	return cert, secret
}

func (r *labRack) scaleDeployment(t *testing.T, ns, name string, replicas int32) {
	t.Helper()

	deployments := r.p.Cluster.AppsV1().Deployments(ns)

	labEventually(t, 30*time.Second, time.Second, "scale "+name, func() (bool, string) {
		d, err := deployments.Get(r.ctx(), name, am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}

		d.Spec.Replicas = &replicas

		if _, err := deployments.Update(r.ctx(), d, am.UpdateOptions{}); err != nil {
			return false, err.Error()
		}

		return true, ""
	})
}

func labApp09(domain string) labApp {
	return labApp{
		Name: "app09", Image: "eglab/labsrv:2", Port: 50051, Target: 9000,
		Service: manifest.Service{
			Name:    "web",
			Port:    manifest.ServicePortScheme{Port: 50051, Scheme: "grpc"},
			Timeout: 60,
			Tls:     manifest.ServiceTls{Redirect: true},
			Domains: manifest.ServiceDomains{"a.app09.lab.test", "b.app09.lab.test"},
		},
		Secrets: map[string][]string{"cert-web": {"web.app09." + domain}, "cert-web-domains": {"a.app09.lab.test", "b.app09.lab.test"}},
	}
}

func (r *labRack) createBlockedIngress(t *testing.T) {
	t.Helper()

	ns := r.p.AppNamespace("app03")
	class := "nginx"
	prefix := networkingv1.PathTypePrefix

	_, err := r.p.Cluster.NetworkingV1().Ingresses(ns).Create(r.ctx(), &networkingv1.Ingress{
		ObjectMeta: am.ObjectMeta{Name: "blocked", Namespace: ns, Annotations: map[string]string{"nginx.ingress.kubernetes.io/limit-rpm": "100000"}},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &class,
			Rules: []networkingv1.IngressRule{{
				Host: "blocked.app03." + r.p.Domain,
				IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
					Path:     "/",
					PathType: &prefix,
					Backend:  networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: "web", Port: networkingv1.ServiceBackendPort{Number: 8080}}},
				}}}},
			}},
		},
	}, am.CreateOptions{})
	require.NoError(t, err)
}

func (r *labRack) updateIngress(t *testing.T, a *labApp) {
	t.Helper()

	var ing networkingv1.Ingress
	require.NoError(t, utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(r.renderIngress(t, a)), 4096).Decode(&ing))

	ings := r.p.Cluster.NetworkingV1().Ingresses(ing.Namespace)

	cur, err := ings.Get(r.ctx(), ing.Name, am.GetOptions{})
	require.NoError(t, err)

	cur.Annotations = ing.Annotations
	cur.Labels = ing.Labels
	cur.Spec = ing.Spec

	_, err = ings.Update(r.ctx(), cur, am.UpdateOptions{})
	require.NoError(t, err)
}

func labHosts(a *labApp, domain string) []string {
	return append([]string{"web." + a.Name + "." + domain}, a.Service.Domains...)
}

func labRestConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig == "" {
		return rest.InClusterConfig()
	}

	return clientcmd.BuildConfigFromFlags("", kubeconfig)
}

func labRackID(t *testing.T, inCluster bool) string {
	t.Helper()

	if inCluster {
		ns := os.Getenv("NAMESPACE")
		id := strings.TrimSuffix(strings.TrimPrefix(ns, "rgwit-"), "-system")
		require.Equal(t, ns, "rgwit-"+id+"-system", "NAMESPACE is not a lab rack namespace")
		require.NotEmpty(t, id)

		return id
	}

	b := make([]byte, 3)
	_, err := crand.Read(b)
	require.NoError(t, err)

	return hex.EncodeToString(b)
}

func newLabRack(t *testing.T, kubeconfig string) *labRack {
	t.Helper()

	rc, err := labRestConfig(kubeconfig)
	require.NoError(t, err)

	rc.QPS = 25
	rc.Burst = 50

	cs, err := kubernetes.NewForConfig(rc)
	require.NoError(t, err)

	dyn, err := dynamic.NewForConfig(rc)
	require.NoError(t, err)

	mc, err := metricsclientset.NewForConfig(rc)
	require.NoError(t, err)

	cm, err := cmclient.NewForConfig(rc)
	require.NoError(t, err)

	id := labRackID(t, kubeconfig == "")
	rack := "rgwit-" + id

	p := &Provider{
		Cluster:                          cs,
		Config:                           rc,
		DynamicClient:                    dyn,
		DiscoveryClient:                  cs.Discovery(),
		MetricsClient:                    mc,
		CertManagerClient:                cm,
		Name:                             rack,
		RackName:                         rack + "-console",
		Namespace:                        rack + "-system",
		Provider:                         "aws",
		Domain:                           rack + ".lab.test",
		Engine:                           labEngine{&mock.TestEngine{}, rack + ".lab.test"},
		PdbDefaultMinAvailablePercentage: "50",
		RouterType:                       "nginx",
		Version:                          "3.26.3",
		ctx:                              context.Background(),
		logger:                           logger.New("ns=k8s"),
		templater:                        templater.New(template.TemplatesFS),
	}

	return &labRack{
		p:          p,
		rack:       rack,
		id:         id,
		kubeconfig: kubeconfig,
		inCluster:  kubeconfig == "",
		dyn:        dyn,
		apps:       map[string]string{},
		nodePorts:  map[string][2]int32{},
		mirrors:    map[string][2]int32{},
		selectors:  map[string]map[string]string{},
	}
}

func (r *labRack) ctx() context.Context {
	return context.Background()
}

func (r *labRack) preflightKubeconfig(t *testing.T) {
	t.Helper()

	out, err := exec.Command("kubectl", "config", "view", "--minify", "-o", "jsonpath={.clusters[0].cluster.server}").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != r.p.Config.Host {
		t.Fatalf("kubectl resolves %q (%v), the kubeconfig names %q: run kubectl with KUBECONFIG=%s, see the lab setup.sh", strings.TrimSpace(string(out)), err, r.p.Config.Host, r.kubeconfig)
	}
}

func (r *labRack) preflightPod(t *testing.T) {
	t.Helper()

	require.Empty(t, os.Getenv("KUBECONFIG"))

	for _, path := range clientcmd.NewDefaultClientConfigLoadingRules().Precedence {
		require.NoFileExists(t, path)
	}

	bin, err := exec.LookPath("kubectl")
	require.NoError(t, err)

	version, err := exec.Command("kubectl", "version").CombinedOutput()
	require.NoError(t, err, string(version))

	user, err := exec.Command("kubectl", "auth", "whoami", "-o", "jsonpath={.status.userInfo.username}").CombinedOutput()
	require.NoError(t, err, string(user))
	require.Equal(t, "system:serviceaccount:"+r.p.Namespace+":api", string(user))

	name, err := os.Hostname()
	require.NoError(t, err)

	pod, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, pod.Status.PodIP)

	r.podIP = pod.Status.PodIP

	labStepLog(t, "pod %s address %s node %s, api server %s, %s as %s, %s", name, r.podIP, pod.Spec.NodeName, r.p.Config.Host, bin, user, strings.Join(strings.Split(strings.TrimSpace(string(version)), "\n"), ", "))
}

func (r *labRack) preflight(t *testing.T) {
	t.Helper()

	const setup = "the lab setup.sh"
	const reset = "the lab reset.sh"

	if r.inCluster {
		r.preflightPod(t)
	} else {
		r.preflightKubeconfig(t)
	}

	nodes, err := r.p.Cluster.CoreV1().Nodes().List(r.ctx(), am.ListOptions{})
	if err != nil || len(nodes.Items) == 0 {
		t.Fatalf("cannot list nodes (%v): run %s", err, setup)
	}

	for i := range nodes.Items {
		n := &nodes.Items[i]

		if n.Labels["minikube.k8s.io/name"] == "" {
			t.Fatalf("node %s has no minikube.k8s.io/name label: this is not a lab cluster, see %s", n.Name, setup)
		}

		names := map[string]bool{}
		for _, img := range n.Status.Images {
			for _, name := range img.Names {
				names[strings.TrimPrefix(name, "docker.io/")] = true
			}
		}

		for _, img := range labImages {
			if !names[img] {
				t.Fatalf("node %s does not have image %s: run %s", n.Name, img, setup)
			}
		}

		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				r.nodes = append(r.nodes, a.Address)
			}
		}
	}

	sort.Strings(r.nodes)

	crds, err := r.dyn.Resource(labCRDGVR).List(r.ctx(), am.ListOptions{})
	if err != nil {
		t.Fatalf("cannot list crds (%v): run %s", err, setup)
	}

	for i := range crds.Items {
		c := &crds.Items[i]
		group, _, _ := unstructured.NestedString(c.Object, "spec", "group")
		if (group == "gateway.networking.k8s.io" || group == "gateway.envoyproxy.io") && c.GetLabels()[routerGatewayLabel] != routerGatewayCRDLabelValue {
			t.Fatalf("crd %s has no %s=%s label and the install would refuse it: run %s", c.GetName(), routerGatewayLabel, routerGatewayCRDLabelValue, reset)
		}
	}

	if _, err := r.dyn.Resource(routerGatewayGVRs["GatewayClass"]).Get(r.ctx(), routerGatewayClassName, am.GetOptions{}); err == nil {
		t.Fatalf("GatewayClass %s exists from an earlier run: run %s", routerGatewayClassName, reset)
	} else if !ae.IsNotFound(err) {
		t.Fatalf("cannot read GatewayClass %s (%v): run %s", routerGatewayClassName, err, setup)
	}

	for _, class := range []string{"nginx", "nginx-internal"} {
		if _, err := r.p.Cluster.NetworkingV1().IngressClasses().Get(r.ctx(), class, am.GetOptions{}); err != nil {
			t.Fatalf("IngressClass %s (%v): run %s", class, err, setup)
		}
	}

	require.Len(t, r.nodes, len(nodes.Items))
}

func (r *labRack) registerCleanup(t *testing.T) {
	t.Helper()

	drain, dial := routerGatewayDrain, routerGatewayDial

	t.Cleanup(func() {
		if t.Failed() {
			r.saveLogs(t)
		}

		if r.stopController != nil {
			r.stopController()
		}

		routerGatewayDrain, routerGatewayDial = drain, dial

		if os.Getenv("ROUTER_GATEWAY_LAB_KEEP") != "" {
			t.Logf("lab: ROUTER_GATEWAY_LAB_KEEP is set, leaving namespaces %v", r.namespaces)
			return
		}

		r.cleanup(t)
	})
}

func (r *labRack) saveLogs(t *testing.T) {
	t.Helper()

	pods, err := r.p.Cluster.CoreV1().Pods(r.p.Namespace).List(r.ctx(), am.ListOptions{LabelSelector: "system=convox"})
	if err != nil {
		t.Logf("lab: logs: %v", err)
		return
	}

	for i := range pods.Items {
		pod := &pods.Items[i]
		if !slices.Contains([]string{"ingress-nginx", "ingress-nginx-internal", "envoy-gateway-controller"}, pod.Labels["service"]) {
			continue
		}

		raw, err := r.p.Cluster.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(r.ctx())
		if err != nil {
			t.Logf("lab: logs of %s: %v", pod.Name, err)
			continue
		}
		labAppend("pod-"+pod.Name+".log", string(raw))
	}
}

func (r *labRack) waitNginxEndpoints(t *testing.T) {
	t.Helper()

	apps := labApps(r.p.Domain)
	touched := map[string]bool{}
	start := time.Now()

	labEventually(t, time.Minute, time.Second, "nginx has endpoints for every app", func() (bool, string) {
		stale := []string{}

		for i := range apps {
			service, name := "router", "web"
			if apps[i].Internal {
				service, name = "router-internal", "web-internal"
			}

			host := "web." + apps[i].Name + "." + r.p.Domain
			addr := net.JoinHostPort(r.nodes[0], strconv.Itoa(int(r.nodePorts[service][1])))

			status, _, err := labRequestVia(addr, host, "https", "/")
			if err == nil && status != http.StatusServiceUnavailable {
				continue
			}

			stale = append(stale, fmt.Sprintf("%s status %d error %v", host, status, err))

			if time.Since(start) < 10*time.Second || touched[apps[i].Name] {
				continue
			}

			touched[apps[i].Name] = true
			ns := r.p.AppNamespace(apps[i].Name)
			_, err = r.p.Cluster.NetworkingV1().Ingresses(ns).Patch(r.ctx(), name, types.MergePatchType, []byte(`{"metadata":{"annotations":{"convox.com/lab-event":"1"}}}`), am.PatchOptions{})
			labStepLog(t, "nginx has no endpoint for %s after 10s, ingress %s/%s updated so that it syncs again: %v", host, ns, name, err)
		}

		return len(stale) == 0, strings.Join(stale, ", ")
	})

	if len(touched) > 0 {
		r.saveLogs(t)
	}

	labStepLog(t, "nginx has endpoints for all %d apps after %s", len(apps), time.Since(start).Round(100*time.Millisecond))
}

func (r *labRack) cleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	gc := r.dyn.Resource(routerGatewayGVRs["GatewayClass"])
	if u, err := gc.Get(ctx, routerGatewayClassName, am.GetOptions{}); err == nil {
		if len(u.GetFinalizers()) > 0 {
			if _, err := gc.Patch(ctx, routerGatewayClassName, types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`), am.PatchOptions{}); err != nil {
				t.Logf("lab cleanup: GatewayClass finalizers: %v", err)
			}
		}
		if err := gc.Delete(ctx, routerGatewayClassName, am.DeleteOptions{}); err != nil && !ae.IsNotFound(err) {
			t.Logf("lab cleanup: GatewayClass: %v", err)
		}
	}

	ns := r.p.Namespace

	if hooks, err := r.p.Cluster.AdmissionregistrationV1().MutatingWebhookConfigurations().List(ctx, am.ListOptions{}); err == nil {
		for i := range hooks.Items {
			for j := range hooks.Items[i].Webhooks {
				if w := &hooks.Items[i].Webhooks[j]; w.ClientConfig.Service != nil && w.ClientConfig.Service.Namespace == ns {
					_ = r.p.Cluster.AdmissionregistrationV1().MutatingWebhookConfigurations().Delete(ctx, hooks.Items[i].Name, am.DeleteOptions{})
					break
				}
			}
		}
	}

	if hooks, err := r.p.Cluster.AdmissionregistrationV1().ValidatingWebhookConfigurations().List(ctx, am.ListOptions{}); err == nil {
		for i := range hooks.Items {
			for j := range hooks.Items[i].Webhooks {
				if w := &hooks.Items[i].Webhooks[j]; w.ClientConfig.Service != nil && w.ClientConfig.Service.Namespace == ns {
					_ = r.p.Cluster.AdmissionregistrationV1().ValidatingWebhookConfigurations().Delete(ctx, hooks.Items[i].Name, am.DeleteOptions{})
					break
				}
			}
		}
	}

	if crbs, err := r.p.Cluster.RbacV1().ClusterRoleBindings().List(ctx, am.ListOptions{}); err == nil {
		for i := range crbs.Items {
			for _, s := range crbs.Items[i].Subjects {
				if s.Namespace == ns && (!r.inCluster || crbs.Items[i].Name != r.rack+"-api") {
					_ = r.p.Cluster.RbacV1().ClusterRoleBindings().Delete(ctx, crbs.Items[i].Name, am.DeleteOptions{})
					break
				}
			}
		}
	}

	if crs, err := r.p.Cluster.RbacV1().ClusterRoles().List(ctx, am.ListOptions{}); err == nil {
		for i := range crs.Items {
			if strings.HasSuffix(crs.Items[i].Name, ":"+ns) {
				_ = r.p.Cluster.RbacV1().ClusterRoles().Delete(ctx, crs.Items[i].Name, am.DeleteOptions{})
			}
		}
	}

	namespaces := slices.DeleteFunc(slices.Clone(r.namespaces), func(name string) bool { return r.inCluster && name == ns })

	for _, name := range namespaces {
		if err := r.p.Cluster.CoreV1().Namespaces().Delete(ctx, name, am.DeleteOptions{}); err != nil && !ae.IsNotFound(err) {
			t.Logf("lab cleanup: namespace %s: %v", name, err)
		}
	}

	deadline := time.Now().Add(3 * time.Minute)

	for {
		left := []string{}
		for _, name := range namespaces {
			if _, err := r.p.Cluster.CoreV1().Namespaces().Get(ctx, name, am.GetOptions{}); err == nil {
				left = append(left, name)
			}
		}

		if len(left) == 0 {
			return
		}

		if time.Now().After(deadline) {
			t.Logf("lab cleanup: namespaces still present after 3m: %v", left)
			return
		}

		time.Sleep(2 * time.Second)
	}
}

func (r *labRack) render(t *testing.T, text string, extra map[string]interface{}) []byte {
	t.Helper()

	params := map[string]interface{}{
		"Rack":       r.rack,
		"ID":         r.id,
		"Namespace":  r.p.Namespace,
		"Domain":     r.p.Domain,
		"NginxImage": labNginxImage,
		"ITLabel":    labNamespaceLabel,
		"InCluster":  r.inCluster,
	}
	for k, v := range extra {
		params[k] = v
	}

	funcs := ttemplate.FuncMap{"list": func(v ...string) []string { return v }}

	tmpl, err := ttemplate.New("lab").Funcs(funcs).Option("missingkey=error").Parse(text)
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, tmpl.Execute(&buf, params))

	return buf.Bytes()
}

func (r *labRack) create(t *testing.T, data []byte) {
	t.Helper()

	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)

	for {
		var obj map[string]interface{}

		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			return
		}
		require.NoError(t, err)

		if len(obj) == 0 {
			continue
		}

		u := &unstructured.Unstructured{Object: obj}

		gvr, ok := labGVRs[u.GetKind()]
		require.True(t, ok, "no resource for kind %s", u.GetKind())

		var ri dynamic.ResourceInterface = r.dyn.Resource(gvr)
		if u.GetNamespace() != "" {
			ri = r.dyn.Resource(gvr).Namespace(u.GetNamespace())
		}

		_, err = ri.Create(r.ctx(), u, am.CreateOptions{})
		require.NoError(t, err, "create %s %s/%s", u.GetKind(), u.GetNamespace(), u.GetName())
	}
}

func (r *labRack) createNamespace(t *testing.T, name string, labels map[string]string) {
	t.Helper()

	all := map[string]string{labNamespaceLabel: r.id}
	for k, v := range labels {
		all[k] = v
	}

	_, err := r.p.Cluster.CoreV1().Namespaces().Create(r.ctx(), &corev1.Namespace{ObjectMeta: am.ObjectMeta{Name: name, Labels: all}}, am.CreateOptions{})
	require.NoError(t, err)

	r.namespaces = append(r.namespaces, name)
}

func labCertificate(hosts ...string) (cert, key []byte, err error) {
	return labCertificateWindow(time.Now().Add(-time.Hour), time.Now().Add(30*24*time.Hour), hosts...)
}

func labCertificateWindow(notBefore, notAfter time.Time, hosts ...string) (cert, key []byte, err error) {
	pk, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		return nil, nil, err
	}

	serial, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return nil, nil, err
	}

	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: hosts[0]},
		DNSNames:     hosts,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(crand.Reader, tmpl, tmpl, &pk.PublicKey, pk)
	if err != nil {
		return nil, nil, err
	}

	kder, err := x509.MarshalECPrivateKey(pk)
	if err != nil {
		return nil, nil, err
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), nil
}

func labSign(tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, signer *ecdsa.PrivateKey) (*x509.Certificate, []byte, error) {
	der, err := x509.CreateCertificate(crand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		return nil, nil, err
	}

	c, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}

	return c, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

func labChainCertificate(host string) (chain, key, root []byte, err error) {
	now := time.Now()

	keys := make([]*ecdsa.PrivateKey, 3)
	for i := range keys {
		if keys[i], err = ecdsa.GenerateKey(elliptic.P256(), crand.Reader); err != nil {
			return nil, nil, nil, err
		}
	}

	serial, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return nil, nil, nil, err
	}

	ca := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "lab root"},
		NotBefore:             now.Add(-72 * time.Hour),
		NotAfter:              now.Add(30 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	ca, root, err = labSign(ca, ca, &keys[0].PublicKey, keys[0])
	if err != nil {
		return nil, nil, nil, err
	}

	_, intermediate, err := labSign(&x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "lab expired intermediate"},
		NotBefore:             now.Add(-48 * time.Hour),
		NotAfter:              now.Add(-24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}, ca, &keys[1].PublicKey, keys[0])
	if err != nil {
		return nil, nil, nil, err
	}

	_, leaf, err := labSign(&x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca, &keys[2].PublicKey, keys[0])
	if err != nil {
		return nil, nil, nil, err
	}

	kder, err := x509.MarshalECPrivateKey(keys[2])
	if err != nil {
		return nil, nil, nil, err
	}

	return append(leaf, intermediate...), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), root, nil
}

func (r *labRack) createTLSSecret(t *testing.T, namespace, name string, hosts ...string) {
	t.Helper()

	cert, key, err := labCertificate(hosts...)
	require.NoError(t, err)

	r.createTLSSecretPEM(t, namespace, name, cert, key)
}

func (r *labRack) createTLSSecretPEM(t *testing.T, namespace, name string, cert, key []byte) *corev1.Secret {
	t.Helper()

	return r.createSecretPEM(t, namespace, name, corev1.SecretTypeTLS, cert, key)
}

func (r *labRack) createSecretPEM(t *testing.T, namespace, name string, typ corev1.SecretType, cert, key []byte) *corev1.Secret {
	t.Helper()

	s, err := r.p.Cluster.CoreV1().Secrets(namespace).Create(r.ctx(), &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Name: name, Namespace: namespace},
		Type:       typ,
		Data:       map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key},
	}, am.CreateOptions{})
	require.NoError(t, err)

	return s
}

const labRackObjects = `
{{- range list "nginx-configuration" "nginx-internal-configuration"}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: {{.}}, namespace: {{$.Namespace}}}
data:
  proxy-body-size: "0"
  use-proxy-protocol: "false"
  log-format-upstream: '{"time": "$time_iso8601", "remote_addr": "$remote_addr", "x_forwarded_for": "$proxy_add_x_forwarded_for", "request_id": "$req_id", "status": $status, "vhost": "$host", "path": "$uri", "request_time": $request_time, "upstream_addr": "$upstream_addr"}'
  allow-snippet-annotations: "true"
  annotations-risk-level: "Critical"
  worker-shutdown-timeout: "540s"
  forwarded-for-proxy-protocol-header: "proxy_protocol"
{{- end}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: tcp-services, namespace: {{.Namespace}}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: udp-services, namespace: {{.Namespace}}}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: ingress-nginx, namespace: {{.Namespace}}}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: ingress-nginx, namespace: {{.Namespace}}}
rules:
- apiGroups: [""]
  resources: ["namespaces"]
  verbs: ["get"]
- apiGroups: [""]
  resources: ["configmaps", "pods", "secrets", "endpoints", "services"]
  verbs: ["get", "list", "watch"]
- apiGroups: ["networking.k8s.io"]
  resources: ["ingresses", "ingressclasses"]
  verbs: ["get", "list", "watch"]
- apiGroups: ["networking.k8s.io"]
  resources: ["ingresses/status"]
  verbs: ["update"]
- apiGroups: [""]
  resources: ["configmaps"]
  verbs: ["create"]
- apiGroups: [""]
  resources: ["events"]
  verbs: ["create", "patch"]
- apiGroups: ["coordination.k8s.io"]
  resourceNames: ["ingress-nginx-leader", "ingress-nginx-internal-leader"]
  resources: ["leases"]
  verbs: ["get", "update"]
- apiGroups: ["coordination.k8s.io"]
  resources: ["leases"]
  verbs: ["create"]
- apiGroups: ["discovery.k8s.io"]
  resources: ["endpointslices"]
  verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: ingress-nginx, namespace: {{.Namespace}}}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: ingress-nginx}
subjects:
- {kind: ServiceAccount, name: ingress-nginx, namespace: {{.Namespace}}}
{{- range .Nginx}}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{.Name}}
  namespace: {{$.Namespace}}
  labels: {app: system, name: {{.Name}}, rack: {{$.Rack}}, system: convox, service: {{.Name}}, type: service}
  annotations: {convox.com/pdb-minavailable: "1"}
spec:
  replicas: 1
  selector:
    matchLabels: {system: convox, service: {{.Name}}}
  template:
    metadata:
      labels: {app: system, name: {{.Name}}, rack: {{$.Rack}}, system: convox, service: {{.Name}}, type: service, proxy_protocol: "false"}
    spec:
      terminationGracePeriodSeconds: 600
      serviceAccountName: ingress-nginx
      automountServiceAccountToken: true
      containers:
      - name: system
        image: {{$.NginxImage}}
        args:
        - /nginx-ingress-controller
        - --watch-ingress-without-class={{.WithoutClass}}
        - --election-id={{.Name}}-leader
        - --configmap=$(POD_NAMESPACE)/{{.ConfigMap}}
        - --tcp-services-configmap=$(POD_NAMESPACE)/tcp-services
        - --udp-services-configmap=$(POD_NAMESPACE)/udp-services
        - --publish-service=$(POD_NAMESPACE)/{{.Publish}}
        - --annotations-prefix=nginx.ingress.kubernetes.io
        - --controller-class={{.Controller}}
        - --ingress-class={{.Class}}
        env:
        - name: POD_NAME
          valueFrom: {fieldRef: {fieldPath: metadata.name}}
        - name: POD_NAMESPACE
          valueFrom: {fieldRef: {fieldPath: metadata.namespace}}
        - {name: LD_PRELOAD, value: /usr/local/lib/libmimalloc.so}
        ports:
        - {name: http, containerPort: 80}
        - {name: https, containerPort: 443}
        resources:
          requests: {cpu: 100m, memory: 90Mi}
        livenessProbe:
          httpGet: {path: /healthz, port: 10254, scheme: HTTP}
          initialDelaySeconds: 10
          periodSeconds: 10
          timeoutSeconds: 10
          failureThreshold: 3
        readinessProbe:
          httpGet: {path: /healthz, port: 10254, scheme: HTTP}
          periodSeconds: 10
          timeoutSeconds: 10
          failureThreshold: 3
        securityContext:
          allowPrivilegeEscalation: false
          capabilities: {add: ["NET_BIND_SERVICE"], drop: ["ALL"]}
          runAsGroup: 82
          runAsNonRoot: true
          runAsUser: 101
          seccompProfile: {type: RuntimeDefault}
        lifecycle:
          preStop:
            exec:
              command: ["/bin/sh", "-c", "sleep 10; exec /wait-shutdown"]
{{- end}}
{{- range .Services}}
---
apiVersion: v1
kind: Service
metadata:
  name: {{.Name}}
  namespace: {{$.Namespace}}
  labels: {system: convox, service: router}
spec:
  type: NodePort
  externalTrafficPolicy: Cluster
  selector: {system: convox, service: {{.Selector}}}
  ports:
  - {name: http, port: 80, protocol: TCP, targetPort: {{.HTTP}}}
  - {name: https, port: 443, protocol: TCP, targetPort: {{.HTTPS}}}
{{- end}}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: router-params, namespace: {{.Namespace}}}
data:
  type: nginx
  migration: auto
  internal_router: "true"
  replicas_min: "1"
  replicas_max: "1"
  proxy_protocol: "false"
  ssl_protocols: ""
  ssl_ciphers: ""
  nginx_additional_config: "false"
  karpenter_enabled: "false"
  set_priority_class: "false"
  cloud_provider: aws
{{- if not .InCluster}}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: api, namespace: {{.Namespace}}}
{{- end}}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: api-it, namespace: {{.Namespace}}}
rules:
- apiGroups: [""]
  resources: ["pods"]
  verbs: ["get", "list"]
- apiGroups: [""]
  resources: ["pods/exec"]
  verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: api-it, namespace: {{.Namespace}}}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: api-it}
subjects:
- {kind: ServiceAccount, name: api, namespace: {{.Namespace}}}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: {{.Namespace}}
  labels: {app: system, name: api, rack: {{.Rack}}, system: convox, service: api, type: service}
spec:
  replicas: 1
  selector:
    matchLabels: {system: convox, service: api}
  template:
    metadata:
      labels: {app: system, name: api, rack: {{.Rack}}, system: convox, service: api, type: service}
      annotations: {convox.com/primary-container: api}
    spec:
      serviceAccountName: api
      containers:
      - name: api
        image: eglab/backend:2
        imagePullPolicy: IfNotPresent
        env:
        - name: POD_NAME
          valueFrom: {fieldRef: {fieldPath: metadata.name}}
        ports:
        - {containerPort: 8443, name: https}
        readinessProbe:
          httpGet: {path: /check, port: 8080}
          periodSeconds: 2
      - name: kubernetes
        image: eglab/kubectl:1
        imagePullPolicy: IfNotPresent
        args: ["proxy", "--address=0.0.0.0", "--port=8001", "--api-prefix=/kubernetes/", "--accept-hosts=.*", "--disable-filter=true"]
        ports:
        - {containerPort: 8001, name: kubernetes}
        readinessProbe:
          tcpSocket: {port: 8001}
          periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata:
  name: api
  namespace: {{.Namespace}}
  labels: {system: convox, service: api}
spec:
  selector: {system: convox, service: api}
  ports:
  - {name: https, port: 5443, protocol: TCP, targetPort: 8443}
  - {name: kubernetes, port: 8001, protocol: TCP, targetPort: 8001}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: api-ing-v1
  namespace: {{.Namespace}}
  labels: {system: convox, service: api}
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    cert-manager.io/duration: 2160h
    convox.com/backend-protocol: https
    nginx.ingress.kubernetes.io/backend-protocol: https
    nginx.ingress.kubernetes.io/proxy-read-timeout: "99999"
    nginx.ingress.kubernetes.io/proxy-send-timeout: "99999"
spec:
  ingressClassName: nginx
  tls:
  - hosts: [api.{{.Domain}}]
    secretName: api-certificate
  rules:
  - host: api.{{.Domain}}
    http:
      paths:
      - pathType: ImplementationSpecific
        backend:
          service: {name: api, port: {number: 5443}}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: kubernetes-ing-v1
  namespace: {{.Namespace}}
  labels: {system: convox, service: api}
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
    cert-manager.io/duration: 2160h
    nginx.ingress.kubernetes.io/use-regex: "true"
spec:
  ingressClassName: nginx
  tls:
  - hosts: [api.{{.Domain}}]
    secretName: api-certificate
  rules:
  - host: api.{{.Domain}}
    http:
      paths:
      - path: /kubernetes/.*
        pathType: ImplementationSpecific
        backend:
          service: {name: api, port: {number: 8001}}
`

const labAppObjects = `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: {{.AppNamespace}}
  labels: {app: {{.App}}, rack: {{.Rack}}, service: web, system: convox, type: service}
spec:
  replicas: 1
  selector:
    matchLabels: {service: web}
  template:
    metadata:
      labels: {app: {{.App}}, rack: {{.Rack}}, service: web, system: convox, type: service}
    spec:
      containers:
      - name: {{.App}}
        image: {{.Image}}
        imagePullPolicy: IfNotPresent
        env:
        - name: POD_NAME
          valueFrom: {fieldRef: {fieldPath: metadata.name}}
        readinessProbe:
          httpGet: {path: /, port: 8080}
          periodSeconds: 2
---
apiVersion: v1
kind: Service
metadata:
  name: web
  namespace: {{.AppNamespace}}
  labels: {app: {{.App}}, service: web, system: convox}
spec:
  selector: {service: web}
  ports:
  - {name: main, port: {{.Port}}, protocol: TCP, targetPort: {{.Target}}}
{{- if .Solver}}
---
apiVersion: v1
kind: Service
metadata:
  name: cm-acme-http-solver-it
  namespace: {{.AppNamespace}}
spec:
  selector: {service: web}
  ports:
  - {name: http, port: 8089, protocol: TCP, targetPort: 8080}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: cm-acme-http-solver-it
  namespace: {{.AppNamespace}}
  labels: {acme.cert-manager.io/http-domain: "1234567", acme.cert-manager.io/http-token: "7654321", acme.cert-manager.io/http01-solver: "true"}
  annotations:
    kubernetes.io/ingress.class: nginx
    nginx.ingress.kubernetes.io/whitelist-source-range: 0.0.0.0/0,::/0
spec:
  rules:
  - host: web.{{.App}}.{{.Domain}}
    http:
      paths:
      - path: /.well-known/acme-challenge/token
        pathType: Exact
        backend:
          service: {name: cm-acme-http-solver-it, port: {number: 8089}}
{{- end}}
`

func (r *labRack) createRackObjects(t *testing.T) {
	t.Helper()

	type nginx struct{ Name, WithoutClass, ConfigMap, Publish, Controller, Class string }
	type service struct {
		Name, Selector string
		HTTP, HTTPS    int
	}

	r.create(t, r.render(t, labRackObjects, map[string]interface{}{
		"Nginx": []nginx{
			{"ingress-nginx", "true", "nginx-configuration", "router", "k8s.io/ingress-nginx", "nginx"},
			{"ingress-nginx-internal", "false", "nginx-internal-configuration", "router-internal", "k8s.io/ingress-nginx-internal", "nginx-internal"},
		},
		"Services": []service{
			{"router", "ingress-nginx", 80, 443},
			{"router-extra", "ingress-nginx", 80, 443},
			{"router-internal", "ingress-nginx-internal", 80, 443},
			{labMirrorPublic, "envoy-gateway", 10080, 10443},
			{labMirrorInternal, "envoy-gateway-internal", 10080, 10443},
		},
	}))

	r.createTLSSecret(t, r.p.Namespace, "api-certificate", "api."+r.p.Domain)
}

func (r *labRack) renderIngress(t *testing.T, a *labApp) []byte {
	t.Helper()

	s := a.Service

	ans, err := r.p.Engine.IngressAnnotations(s.Certificate.Duration)
	require.NoError(t, err)

	if a.Issuer != "" {
		ans[cmapi.IngressClusterIssuerNameAnnotationKey] = a.Issuer
		ans[cmapi.PrivateKeyRotationPolicyAnnotationKey] = string(cmapi.RotationPolicyNever)
	}

	reserved := r.p.reservedNginxAnnotations()
	for k, v := range s.IngressAnnotationsMap() {
		if !reserved[k] {
			ans[k] = v
		}
	}

	name, class := "app/ingress", r.p.Engine.IngressClass()
	if a.Internal {
		name, class = "app/ingress-internal", r.p.Engine.IngressInternalClass()
	}

	data, err := r.p.RenderTemplate(name, map[string]interface{}{
		"Annotations":                ans,
		"App":                        a.Name,
		"Class":                      class,
		"ConvoxDomainTLSCertDisable": !r.p.ConvoxDomainTLSCertDisable && !a.NoRackCert,
		"Host":                       "web." + a.Name + "." + r.p.Domain,
		"Idles":                      false,
		"Namespace":                  r.p.AppNamespace(a.Name),
		"Rack":                       r.p.Name,
		"Service":                    s,
	})
	require.NoError(t, err)

	return data
}

func (r *labRack) createApp(t *testing.T, a *labApp) {
	t.Helper()

	r.createWorkload(t, a)
	r.create(t, r.renderIngress(t, a))

	r.apps[a.Name] = "web." + a.Name + "." + r.p.Domain
}

func (r *labRack) createWorkload(t *testing.T, a *labApp) {
	t.Helper()

	ns := r.p.AppNamespace(a.Name)

	if a.Wildcard {
		require.NotEmpty(t, r.wildcard, "%s names the wildcard certificate before it was imported", a.Name)
		a.Service.Certificate.Id = r.wildcard
	}

	r.createNamespace(t, ns, map[string]string{"app": a.Name, "rack": r.rack, "system": "convox", "type": "app"})

	r.create(t, r.render(t, labAppObjects, map[string]interface{}{
		"App":          a.Name,
		"AppNamespace": ns,
		"Image":        a.Image,
		"Port":         a.Port,
		"Target":       a.Target,
		"Solver":       a.Solver,
	}))

	names := make([]string, 0, len(a.Secrets))
	for name := range a.Secrets {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		r.createTLSSecret(t, ns, name, a.Secrets[name]...)
	}

	if a.Service.Certificate.Id != "" {
		r.createAppCertificate(t, a)
	}
}

func labEventually(t *testing.T, timeout, every time.Duration, what string, cond func() (bool, string)) {
	t.Helper()

	deadline := time.Now().Add(timeout)

	for {
		ok, detail := cond()
		if ok {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("%s: not reached after %s: %s", what, timeout, detail)
		}

		time.Sleep(every)
	}
}

func labDeploymentAvailable(d *appsv1.Deployment) bool {
	if d.Spec.Replicas != nil && d.Status.ReadyReplicas < *d.Spec.Replicas {
		return false
	}

	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable {
			return c.Status == corev1.ConditionTrue && d.Status.ObservedGeneration >= d.Generation
		}
	}

	return false
}

func (r *labRack) waitAvailable(t *testing.T, timeout time.Duration) {
	t.Helper()

	labEventually(t, timeout, 2*time.Second, "deployments available", func() (bool, string) {
		waiting := []string{}

		for _, ns := range r.namespaces {
			ds, err := r.p.Cluster.AppsV1().Deployments(ns).List(r.ctx(), am.ListOptions{})
			if err != nil {
				return false, err.Error()
			}
			for i := range ds.Items {
				if !labDeploymentAvailable(&ds.Items[i]) {
					waiting = append(waiting, ns+"/"+ds.Items[i].Name)
				}
			}
		}

		return len(waiting) == 0, strings.Join(waiting, ", ")
	})
}

func (r *labRack) recordServices(t *testing.T) {
	t.Helper()

	for _, name := range append(slices.Clone(labRouterServices), labMirrorPublic, labMirrorInternal) {
		svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)

		ports := [2]int32{}
		for _, port := range svc.Spec.Ports {
			switch port.Port {
			case 80:
				ports[0] = port.NodePort
			case 443:
				ports[1] = port.NodePort
			}
		}
		require.NotZero(t, ports[0], name)
		require.NotZero(t, ports[1], name)

		if strings.HasPrefix(name, "router") {
			r.nodePorts[name] = ports
			r.selectors[name] = svc.Spec.Selector
		} else {
			r.mirrors[name] = ports
		}
	}
}

func (r *labRack) routerNodePorts(t *testing.T) map[string][2]int32 {
	t.Helper()

	out := map[string][2]int32{}

	for _, name := range labRouterServices {
		svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)

		ports := [2]int32{}
		for _, port := range svc.Spec.Ports {
			switch port.Port {
			case 80:
				ports[0] = port.NodePort
			case 443:
				ports[1] = port.NodePort
			}
		}
		out[name] = ports
	}

	return out
}

func (r *labRack) buildTargets(gateway func(internal bool) [2]int32) []labTarget {
	out := []labTarget{}

	apps := labApps(r.p.Domain)

	for i := range apps {
		a := &apps[i]
		if !a.LoadHost {
			continue
		}

		ports := gateway(a.Internal)

		for _, host := range labHosts(a, r.p.Domain) {
			for i, scheme := range []string{"http", "https"} {
				for _, node := range r.nodes {
					out = append(out, labTarget{Addr: net.JoinHostPort(node, strconv.Itoa(int(ports[i]))), Host: host, Scheme: scheme, Path: "/"})
				}
			}
		}
	}

	public := gateway(false)

	for _, node := range r.nodes {
		out = append(out, labTarget{Addr: net.JoinHostPort(node, strconv.Itoa(int(public[1]))), Host: "api." + r.p.Domain, Scheme: "https", Path: "/check"})
	}

	return out
}

func (r *labRack) routerTargets() []labTarget {
	return r.buildTargets(func(internal bool) [2]int32 {
		if internal {
			return r.nodePorts["router-internal"]
		}
		return r.nodePorts["router"]
	})
}

func (r *labRack) mirrorTargets() []labTarget {
	return r.buildTargets(func(internal bool) [2]int32 {
		if internal {
			return r.mirrors[labMirrorInternal]
		}
		return r.mirrors[labMirrorPublic]
	})
}

func labTargetKey(tg *labTarget) string {
	return tg.Scheme + "://" + tg.Host + tg.Path
}

func (r *labRack) withExpect(targets []labTarget, expect map[string]int) []labTarget {
	out := slices.Clone(targets)
	for i := range out {
		out[i].Expect = expect[labTargetKey(&out[i])]
	}

	return out
}

func labOnce(tg *labTarget) labRequest {
	return labDo(labTransport(), tg, time.Now())
}

func (r *labRack) setParams(t *testing.T, kv ...string) {
	t.Helper()

	require.Zero(t, len(kv)%2, "setParams takes key value pairs")

	labEventually(t, 30*time.Second, time.Second, "router-params update", func() (bool, string) {
		cms := r.p.Cluster.CoreV1().ConfigMaps(r.p.Namespace)

		cm, err := cms.Get(r.ctx(), routerParamsConfigMap, am.GetOptions{})
		if err != nil {
			return false, err.Error()
		}

		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		for i := 0; i < len(kv); i += 2 {
			cm.Data[kv[i]] = kv[i+1]
		}

		if _, err := cms.Update(r.ctx(), cm, am.UpdateOptions{}); err != nil {
			return false, err.Error()
		}

		return true, ""
	})

	t.Logf("lab: router-params %v", kv)
}

func (r *labRack) serving(t *testing.T) map[string]string {
	t.Helper()

	out := map[string]string{}

	for _, name := range labRouterServices {
		svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
		require.NoError(t, err)

		switch router := servingRouter(routerServiceGateway[name], svc.Spec.Selector); router {
		case routerTypeNginx, routerTypeEnvoy:
			out[name] = router
		default:
			out[name] = "other"
		}
	}

	return out
}

func labAll(router string) map[string]string {
	out := map[string]string{}
	for _, name := range labRouterServices {
		out[name] = router
	}

	return out
}

func (r *labRack) servingPorts(svc *corev1.Service, router string) bool {
	httpPort, httpsPort := routerTargetPorts(router)

	for _, port := range svc.Spec.Ports {
		switch port.Port {
		case 80:
			if port.TargetPort.IntValue() != httpPort.IntValue() {
				return false
			}
		case 443:
			if port.TargetPort.IntValue() != httpsPort.IntValue() {
				return false
			}
		}
	}

	return true
}

func (r *labRack) waitServing(t *testing.T, want map[string]string, timeout time.Duration) time.Time {
	t.Helper()

	deadline := time.Now().Add(timeout)
	last := ""

	for {
		matched := true
		states := []string{}

		for _, name := range labRouterServices {
			svc, err := r.p.Cluster.CoreV1().Services(r.p.Namespace).Get(r.ctx(), name, am.GetOptions{})
			require.NoError(t, err)

			router := servingRouter(routerServiceGateway[name], svc.Spec.Selector)
			ports := r.servingPorts(svc, router)
			states = append(states, fmt.Sprintf("%s=%s ports_match=%t", name, router, ports))

			if router != want[name] || !ports {
				matched = false
			}
		}

		if matched {
			at := time.Now()
			t.Logf("lab: serving %v at %s", want, at.Format(time.RFC3339Nano))
			return at
		}

		last = strings.Join(states, " ")

		if time.Now().After(deadline) {
			sr, err := r.p.systemRouter()
			t.Fatalf("services not serving %v after %s: %s; status %s %v", want, timeout, last, labStatusString(sr), err)
		}

		time.Sleep(200 * time.Millisecond)
	}
}

func (r *labRack) status(t *testing.T) *structs.SystemRouter {
	t.Helper()

	sr, err := r.p.systemRouter()
	require.NoError(t, err)

	return sr
}

func labStatusString(sr *structs.SystemRouter) string {
	if sr == nil {
		return "<nil>"
	}

	gws := []string{}
	for _, g := range sr.Gateways {
		gws = append(gws, fmt.Sprintf("%s serving=%s routes=%d/%d blocked=%d", g.Name, g.Serving, g.RoutesReady, g.RoutesTotal, g.Blocked))
	}

	return fmt.Sprintf("type=%s migration=%s gateways=[%s] message=%q blocked=%q warnings=%q", sr.Type, sr.Migration, strings.Join(gws, "; "), sr.Message, sr.Blocked, sr.Warnings)
}

func labGateway(sr *structs.SystemRouter, name string) *structs.SystemRouterGateway {
	if sr == nil {
		return nil
	}

	for i := range sr.Gateways {
		if sr.Gateways[i].Name == name {
			return &sr.Gateways[i]
		}
	}

	return nil
}

func (r *labRack) startController(t *testing.T) {
	t.Helper()

	routerGatewayDrain = 2 * time.Minute

	if !r.inCluster {
		routerGatewayDial = r.labDial
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	var once sync.Once

	err := RunUsingLeaderElection(ctx, r.p.Namespace, routerGatewayLeaseName, r.p.Cluster, func(lctx context.Context) {
		defer once.Do(func() { close(done) })
		r.p.runRouterGateway(lctx)
	}, func() {})
	require.NoError(t, err)

	dc, err := NewDeploymentController(r.p)
	require.NoError(t, err)

	go dc.Run()

	r.stopController = func() {
		cancel()

		select {
		case <-done:
		case <-time.After(3 * time.Minute):
			t.Logf("lab: controller did not stop within 3m")
		}
	}
}

func (r *labRack) labDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}

	ns := r.p.Namespace

	svcs, err := r.p.Cluster.CoreV1().Services(ns).List(ctx, am.ListOptions{LabelSelector: routerGatewayOwnerName})
	if err != nil {
		return nil, err
	}

	gateway := ""

	for i := range svcs.Items {
		s := &svcs.Items[i]

		names := []string{s.Name + "." + ns + ".svc", s.Name + "." + ns + ".svc.cluster.local"}
		if s.Spec.ClusterIP == host || slices.Contains(names, strings.TrimSuffix(host, ".")) {
			gateway = s.Labels[routerGatewayOwnerName]
			break
		}
	}

	mirror := ""

	switch gateway {
	case routerGatewayPublic:
		mirror = labMirrorPublic
	case routerGatewayInternal:
		mirror = labMirrorInternal
	default:
		return nil, fmt.Errorf("lab dial: %s is not an envoy proxy service in %s", addr, ns)
	}

	ports := r.mirrors[mirror]

	var nodePort int32

	switch port {
	case "80":
		nodePort = ports[0]
	case "443":
		nodePort = ports[1]
	default:
		return nil, fmt.Errorf("lab dial: %s port %s has no mirror port", addr, port)
	}

	if nodePort == 0 || len(r.nodes) == 0 {
		return nil, fmt.Errorf("lab dial: %s has no mirror %s", addr, mirror)
	}

	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(r.nodes[0], strconv.Itoa(int(nodePort))))
}

func (r *labRack) ingresses(t *testing.T) []*networkingv1.Ingress {
	t.Helper()

	out := []*networkingv1.Ingress{}

	for _, ns := range r.namespaces {
		list, err := r.p.Cluster.NetworkingV1().Ingresses(ns).List(r.ctx(), am.ListOptions{})
		require.NoError(t, err)

		for i := range list.Items {
			out = append(out, &list.Items[i])
		}
	}

	return out
}

func (r *labRack) liveEnv() gatewayEnv {
	return gatewayEnv{
		RackNamespace: r.p.Namespace,
		Now:           time.Now(),
		SecretExists: func(namespace, name string) bool {
			s, err := r.p.Cluster.CoreV1().Secrets(namespace).Get(r.ctx(), name, am.GetOptions{})
			return err == nil && len(s.Data[corev1.TLSCertKey]) > 0 && len(s.Data[corev1.TLSPrivateKeyKey]) > 0
		},
		Certificate: func(namespace, name string) *gatewayCertificate {
			s, err := r.p.Cluster.CoreV1().Secrets(namespace).Get(r.ctx(), name, am.GetOptions{})
			if err != nil {
				return nil
			}
			c := routerCertificateRecord(s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey])
			return &c
		},
		SecretCopy: func(namespace, name string) string {
			s, err := r.p.Cluster.CoreV1().Secrets(namespace).Get(r.ctx(), name, am.GetOptions{})
			if err != nil || s.Type == corev1.SecretTypeTLS {
				return ""
			}
			return routerGatewayCertificateCopy(namespace, name)
		},
		ExternalName: func(namespace, name string) string {
			s, err := r.p.Cluster.CoreV1().Services(namespace).Get(r.ctx(), name, am.GetOptions{})
			if err != nil || s.Spec.Type != corev1.ServiceTypeExternalName {
				return ""
			}
			return s.Spec.ExternalName
		},
	}
}

func (r *labRack) liveStored(t *testing.T) map[string][]gatewaySecretRef {
	t.Helper()

	var out map[string][]gatewaySecretRef

	for _, gw := range routerGatewayGateways {
		u, err := r.object("Gateway", r.p.Namespace, gw)
		if ae.IsNotFound(err) {
			continue
		}
		require.NoError(t, err, gw)

		if refs := routerGatewayHTTPSRefs(u, r.p.Namespace); len(refs) > 0 {
			if out == nil {
				out = map[string][]gatewaySecretRef{}
			}
			out[gw] = refs
		}
	}

	return out
}

func (r *labRack) object(kind, namespace, name string) (*unstructured.Unstructured, error) {
	gvr := routerGatewayGVRs[kind]

	var ri dynamic.ResourceInterface = r.dyn.Resource(gvr)
	if namespace != "" {
		ri = r.dyn.Resource(gvr).Namespace(namespace)
	}

	return ri.Get(r.ctx(), name, am.GetOptions{})
}

func labConditionTrue(conditions []interface{}, kind string) bool {
	for _, c := range conditions {
		m, ok := c.(map[string]interface{})
		if ok && m["type"] == kind {
			return m["status"] == "True"
		}
	}

	return false
}

func labConditionStatus(conditions []interface{}, kind string) string {
	for _, c := range conditions {
		m, ok := c.(map[string]interface{})
		if ok && m["type"] == kind {
			s, _ := m["status"].(string)
			return s
		}
	}

	return ""
}

func (r *labRack) proxyDeployment(t *testing.T, gateway string) *appsv1.Deployment {
	t.Helper()

	ds, err := r.p.Cluster.AppsV1().Deployments(r.p.Namespace).List(r.ctx(), am.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s,%s=%s", routerGatewayOwnerName, gateway, routerGatewayOwnerNamespace, r.p.Namespace),
	})
	require.NoError(t, err)

	if len(ds.Items) != 1 {
		return nil
	}

	return &ds.Items[0]
}

func labRequestVia(addr, host, scheme, path string) (int, string, error) {
	status, _, body, err := labResponseVia(addr, host, scheme, path)
	return status, body, err
}

func labResponseVia(addr, host, scheme, path string) (int, http.Header, string, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
		},
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, ServerName: host}, //nolint:gosec // lab certificates are self-signed
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+path, nil)
	if err != nil {
		return 0, nil, "", err
	}

	res, err := tr.RoundTrip(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))

	return res.StatusCode, res.Header, string(body), err
}

func labStepLog(t *testing.T, format string, args ...interface{}) {
	t.Helper()

	line := fmt.Sprintf(format, args...)
	t.Logf("lab: %s", line)

	labAppend("steps.log", fmt.Sprintf("%s %s %s", labStamp(time.Now()), t.Name(), line))
}

type labSteps struct {
	t      *testing.T
	failed string
}

func (s *labSteps) run(name string, short bool, fn func(t *testing.T)) {
	s.t.Run(name, func(t *testing.T) {
		if s.failed != "" {
			t.Skipf("skipped: step %s failed", s.failed)
		}
		if !short && testing.Short() {
			t.Skip("skipped in -short")
		}

		defer func() {
			if t.Failed() {
				s.failed = name
			}
		}()

		start := time.Now()
		fn(t)
		labStepLog(t, "step %s finished in %s", name, time.Since(start).Round(time.Second))
	})
}
