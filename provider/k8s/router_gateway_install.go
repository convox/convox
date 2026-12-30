package k8s

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/pkg/errors"
	yaml "gopkg.in/yaml.v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/tools/cache"
)

const (
	routerGatewayCertgenJob    = "convox-gateway-helm-certgen"
	routerGatewayDeployment    = "envoy-gateway"
	routerGatewayCertgenSecret = "envoy-gateway"

	routerGatewayCRDFile      = "system/envoy-gateway-crds.yml"
	routerGatewayManifestFile = "system/envoy-gateway.yml.tmpl"
	routerGatewayManifest     = "system/envoy-gateway"

	routerGatewayBundleAnnotation  = "gateway.networking.k8s.io/bundle-version"
	routerGatewayChannelAnnotation = "gateway.networking.k8s.io/channel"

	routerGatewayEstablishWait = 60 * time.Second
	routerGatewayJobWait       = 30 * time.Second
)

var routerGatewayCRDGVRs = map[string]schema.GroupVersionResource{
	"CustomResourceDefinition":         {Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"},
	"ValidatingAdmissionPolicy":        {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicies"},
	"ValidatingAdmissionPolicyBinding": {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicybindings"},
}

var routerGatewayBundleVersion = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

var (
	routerGatewayKubectlTimeout   = 2 * time.Minute
	routerGatewayKubectlWaitDelay = 5 * time.Second
)

var routerGatewayKubectlDone = regexp.MustCompile(`^(\S+/\S+ (serverside-applied|configured|created|unchanged)|\S+ "\S+" deleted( from \S+ namespace)?)$`)

type routerGatewayState struct {
	leaderSince   time.Time
	now           func() time.Time
	wake          chan struct{}
	kubectlApply  func(ctx context.Context, data []byte, args ...string) error
	kubectlDelete func(ctx context.Context, data []byte, args ...string) error
	prober        gatewayProber
	stores        map[schema.GroupVersionResource]cache.Store
	ingresses     cache.Store
	secrets       cache.Store
	services      cache.Store
	stopInformers context.CancelFunc
	translated    map[string]string
	routeChanged  map[string]time.Time
	requested     map[gatewaySecretRef]time.Time
	synced        []cache.InformerSynced
}

func newRouterGatewayState(now time.Time) *routerGatewayState {
	return &routerGatewayState{
		leaderSince:   now,
		now:           time.Now,
		wake:          make(chan struct{}, 1),
		kubectlApply:  routerGatewayKubectl("apply"),
		kubectlDelete: routerGatewayKubectl("delete"),
		prober:        tlsGatewayProber{},
		stores:        map[schema.GroupVersionResource]cache.Store{},
		translated:    map[string]string{},
		routeChanged:  map[string]time.Time{},
	}
}

type crdMeta struct {
	Kind, Name, BundleVersion, Channel string
	Labeled                            bool
}

func (m crdMeta) key() string {
	return m.Kind + "/" + m.Name
}

func (m crdMeta) display() string {
	if m.Kind == "CustomResourceDefinition" {
		return "crd " + m.Name
	}

	return strings.ToLower(m.Kind) + " " + m.Name
}

func crdMetaFrom(kind, name string, labels, annotations map[string]string) crdMeta {
	return crdMeta{
		Kind:          kind,
		Name:          name,
		BundleVersion: annotations[routerGatewayBundleAnnotation],
		Channel:       annotations[routerGatewayChannelAnnotation],
		Labeled:       labels[routerGatewayLabel] == routerGatewayCRDLabelValue,
	}
}

var (
	routerGatewayCRDsOnce  sync.Once
	routerGatewayCRDsData  []byte
	routerGatewayCRDsMetas []crdMeta
	routerGatewayCRDsErr   error
)

func embeddedRouterGatewayCRDs() ([]byte, []crdMeta, error) {
	routerGatewayCRDsOnce.Do(func() {
		routerGatewayCRDsData, routerGatewayCRDsMetas, routerGatewayCRDsErr = parseRouterGatewayCRDs()
	})

	return routerGatewayCRDsData, routerGatewayCRDsMetas, routerGatewayCRDsErr
}

func parseRouterGatewayCRDs() ([]byte, []crdMeta, error) {
	data, err := template.TemplatesFS.ReadFile(routerGatewayCRDFile)
	if err != nil {
		return nil, nil, errors.WithStack(err)
	}

	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))

	metas := []crdMeta{}

	for {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, errors.WithStack(err)
		}

		var o struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name        string            `yaml:"name"`
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
		}

		if err := yaml.Unmarshal(doc, &o); err != nil {
			return nil, nil, errors.WithStack(err)
		}

		if o.Kind == "" {
			continue
		}

		if _, ok := routerGatewayCRDGVRs[o.Kind]; !ok {
			return nil, nil, errors.Errorf("unexpected %s %s in %s", o.Kind, o.Metadata.Name, routerGatewayCRDFile)
		}

		metas = append(metas, crdMetaFrom(o.Kind, o.Metadata.Name, o.Metadata.Labels, o.Metadata.Annotations))
	}

	return data, metas, nil
}

func parseBundleVersion(v string) ([3]int, bool) {
	var out [3]int

	m := routerGatewayBundleVersion.FindStringSubmatch(v)
	if m == nil {
		return out, false
	}

	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}

	return out, true
}

func checkRouterGatewayCRDs(embedded []crdMeta, existing map[string]crdMeta) (force bool, refusal string) {
	for _, e := range embedded {
		x, ok := existing[e.key()]
		if !ok {
			continue
		}

		if !x.Labeled {
			return false, fmt.Sprintf("%s exists and was not installed by this rack", x.display())
		}

		if e.BundleVersion != "" {
			if x.Channel == "experimental" {
				return false, fmt.Sprintf("%s is from the Gateway API experimental channel", x.display())
			}

			have, ok := parseBundleVersion(x.BundleVersion)
			if !ok {
				return false, fmt.Sprintf("%s has an unknown Gateway API bundle version %q", x.display(), x.BundleVersion)
			}

			if want, ok := parseBundleVersion(e.BundleVersion); ok && slices.Compare(have[:], want[:]) > 0 {
				return false, fmt.Sprintf("%s is Gateway API %s, newer than %s", x.display(), x.BundleVersion, e.BundleVersion)
			}
		}

		force = true
	}

	return force, ""
}

func routerGatewayApplyArgs(force bool) []string {
	args := []string{"--server-side", "--field-manager=" + routerGatewayFieldManager}

	if force {
		args = append(args, "--force-conflicts")
	}

	return args
}

func routerGatewayManifestParams(params routerParams, rack gatewayRack) map[string]interface{} { //nolint:gocritic // by-value params matches readRouterParams
	replicas := 1
	if params.ReplicasMin >= 2 {
		replicas = 2
	}

	return map[string]interface{}{
		"Namespace":        rack.Namespace,
		"Rack":             rack.Rack,
		"Replicas":         replicas,
		"PullSecret":       rack.PullSecret,
		"KarpenterEnabled": params.KarpenterEnabled,
		"SetPriorityClass": params.SetPriorityClass,
		"Spread":           slices.Contains([]string{"aws", "azure", "gcp"}, params.CloudProvider),
	}
}

func routerGatewayManifestHash(crds, tmpl []byte, params map[string]interface{}) string {
	h := sha256.New()

	pj, err := json.Marshal(params)
	if err != nil {
		pj = []byte(err.Error())
	}

	for _, part := range [][]byte{crds, tmpl, pj} {
		fmt.Fprintf(h, "%d:", len(part))
		h.Write(part)
	}

	return hex.EncodeToString(h.Sum(nil))
}

func routerGatewayCurrentHash(mparams map[string]interface{}) (string, error) {
	crds, _, err := embeddedRouterGatewayCRDs()
	if err != nil {
		return "", err
	}

	tmpl, err := template.TemplatesFS.ReadFile(routerGatewayManifestFile)
	if err != nil {
		return "", errors.WithStack(err)
	}

	return routerGatewayManifestHash(crds, tmpl, mparams), nil
}

func (p *Provider) routerGatewayInstall(ctx context.Context, st *routerGatewayState, params routerParams, rack gatewayRack) error { //nolint:gocritic // by-value params matches readRouterParams and the controller pass
	crds, embedded, err := embeddedRouterGatewayCRDs()
	if err != nil {
		return err
	}

	mparams := routerGatewayManifestParams(params, rack)

	hash, err := routerGatewayCurrentHash(mparams)
	if err != nil {
		return err
	}

	current := false

	d, err := p.Cluster.AppsV1().Deployments(p.Namespace).Get(ctx, routerGatewayDeployment, am.GetOptions{})
	switch {
	case ae.IsNotFound(err):
	case err != nil:
		return errors.WithStack(err)
	default:
		current = d.Annotations[routerGatewayManifestAnnotation] == hash && (d.Spec.Replicas == nil || *d.Spec.Replicas != 0)
	}

	if current {
		lost, err := p.routerGatewayCertgenLost(ctx)
		if err != nil {
			return err
		}

		if lost {
			if err := p.routerGatewayApplyManifest(ctx, st, mparams); err != nil {
				return err
			}
		}
	} else {
		if err := p.routerGatewayApplyCRDs(ctx, st, crds, embedded); err != nil {
			return err
		}

		if err := p.routerGatewayApplyManifest(ctx, st, mparams); err != nil {
			return err
		}

		if err := p.routerGatewayMarkManifest(ctx, hash); err != nil {
			return err
		}
	}

	return p.ensureRouterDefaultCert(ctx)
}

func (p *Provider) routerGatewayApplyCRDs(ctx context.Context, st *routerGatewayState, crds []byte, embedded []crdMeta) error {
	if p.DynamicClient == nil {
		return errors.New("dynamic client unavailable")
	}

	existing := map[string]crdMeta{}

	for _, e := range embedded {
		u, err := p.DynamicClient.Resource(routerGatewayCRDGVRs[e.Kind]).Get(ctx, e.Name, am.GetOptions{})
		if ae.IsNotFound(err) {
			continue
		}
		if err != nil {
			return errors.WithStack(err)
		}

		m := crdMetaFrom(e.Kind, e.Name, u.GetLabels(), u.GetAnnotations())
		existing[m.key()] = m
	}

	force, refusal := checkRouterGatewayCRDs(embedded, existing)
	if refusal != "" {
		return errors.New(refusal)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := st.kubectlApply(ctx, crds, routerGatewayApplyArgs(force)...); err != nil {
		return routerGatewayKubectlError(err)
	}

	return p.waitRouterGatewayCRDs(ctx, embedded)
}

// kubectl uses the pod's service account only while no client flag (--request-timeout, --server, --context) is passed.
func routerGatewayKubectl(verb string) func(ctx context.Context, data []byte, args ...string) error {
	return func(ctx context.Context, data []byte, args ...string) error {
		kctx, cancel := context.WithTimeout(ctx, routerGatewayKubectlTimeout)
		defer cancel()

		cmd := exec.CommandContext(kctx, "kubectl", append([]string{verb, "-f", "-"}, args...)...) //nolint:gosec // the arguments are fixed by the callers
		cmd.Stdin = bytes.NewReader(data)
		cmd.WaitDelay = routerGatewayKubectlWaitDelay

		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}

		if kctx.Err() != nil {
			return errors.Errorf("kubectl %s timed out after %s", verb, routerGatewayKubectlTimeout)
		}

		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}

		return errors.WithStack(err)
	}
}

func routerGatewayKubectlError(err error) error {
	kept := []string{}

	for _, line := range strings.Split(err.Error(), "\n") {
		if routerGatewayKubectlDone.MatchString(strings.TrimSpace(line)) {
			continue
		}
		kept = append(kept, line)
	}

	msg := strings.TrimSpace(strings.Join(kept, "\n"))
	if msg == "" {
		return err
	}

	return errors.New(msg)
}

func (p *Provider) waitRouterGatewayCRDs(ctx context.Context, embedded []crdMeta) error {
	if p.DynamicClient == nil {
		return errors.New("dynamic client unavailable")
	}

	pending := []string{}
	for _, e := range embedded {
		if e.Kind == "CustomResourceDefinition" {
			pending = append(pending, e.Name)
		}
	}

	deadline := time.Now().Add(routerGatewayEstablishWait)
	gvr := routerGatewayCRDGVRs["CustomResourceDefinition"]

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		waiting := []string{}

		for _, name := range pending {
			u, err := p.DynamicClient.Resource(gvr).Get(ctx, name, am.GetOptions{})
			switch {
			case ae.IsNotFound(err):
				waiting = append(waiting, name)
			case err != nil:
				return errors.WithStack(err)
			case !crdEstablished(u):
				waiting = append(waiting, name)
			}
		}

		if len(waiting) == 0 {
			return nil
		}

		if !time.Now().Before(deadline) {
			return errors.Errorf("crd %s not established after %s", waiting[0], routerGatewayEstablishWait)
		}

		pending = waiting

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func crdEstablished(u *unstructured.Unstructured) bool {
	conditions, _, err := unstructured.NestedSlice(u.Object, "status", "conditions")
	if err != nil {
		return false
	}

	for _, c := range conditions {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}

		if cm["type"] == "Established" && cm["status"] == "True" {
			return true
		}
	}

	return false
}

func (p *Provider) routerGatewayCertgenLost(ctx context.Context) (bool, error) {
	_, err := p.Cluster.CoreV1().Secrets(p.Namespace).Get(ctx, routerGatewayCertgenSecret, am.GetOptions{})
	if err == nil {
		return false, nil
	}
	if !ae.IsNotFound(err) {
		return false, errors.WithStack(err)
	}

	j, err := p.Cluster.BatchV1().Jobs(p.Namespace).Get(ctx, routerGatewayCertgenJob, am.GetOptions{})
	if ae.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	for _, c := range j.Status.Conditions {
		if c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue {
			return true, nil
		}
	}

	return false, nil
}

func (p *Provider) routerGatewayApplyManifest(ctx context.Context, st *routerGatewayState, mparams map[string]interface{}) error {
	if err := p.deleteRouterGatewayCertgenJob(ctx); err != nil {
		return err
	}

	data, err := p.RenderTemplate(routerGatewayManifest, mparams)
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := st.kubectlApply(ctx, data, routerGatewayApplyArgs(true)...); err != nil {
		return routerGatewayKubectlError(err)
	}

	return nil
}

func (p *Provider) deleteRouterGatewayCertgenJob(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	jobs := p.Cluster.BatchV1().Jobs(p.Namespace)

	background := am.DeletePropagationBackground

	if err := jobs.Delete(ctx, routerGatewayCertgenJob, am.DeleteOptions{PropagationPolicy: &background}); err != nil && !ae.IsNotFound(err) {
		return errors.WithStack(err)
	}

	deadline := time.Now().Add(routerGatewayJobWait)

	for {
		_, err := jobs.Get(ctx, routerGatewayCertgenJob, am.GetOptions{})
		if ae.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return errors.WithStack(err)
		}

		if !time.Now().Before(deadline) {
			return errors.Errorf("job %s still present after %s", routerGatewayCertgenJob, routerGatewayJobWait)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (p *Provider) routerGatewayMarkManifest(ctx context.Context, hash string) error {
	patch, err := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{
			"annotations": map[string]string{routerGatewayManifestAnnotation: hash},
		},
	})
	if err != nil {
		return errors.WithStack(err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if _, err := p.Cluster.AppsV1().Deployments(p.Namespace).Patch(ctx, routerGatewayDeployment, types.MergePatchType, patch, am.PatchOptions{FieldManager: routerGatewayFieldManager}); err != nil {
		return errors.WithStack(err)
	}

	return nil
}

func (p *Provider) ensureRouterDefaultCert(ctx context.Context) error {
	secrets := p.Cluster.CoreV1().Secrets(p.Namespace)

	_, err := secrets.Get(ctx, routerDefaultCertSecret, am.GetOptions{})
	if err == nil {
		return nil
	}
	if !ae.IsNotFound(err) {
		return errors.WithStack(err)
	}

	cert, key, err := routerDefaultCertificate(time.Now())
	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	_, err = secrets.Create(ctx, &corev1.Secret{
		ObjectMeta: am.ObjectMeta{Name: routerDefaultCertSecret, Namespace: p.Namespace},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: key},
	}, am.CreateOptions{FieldManager: routerGatewayFieldManager})
	if ae.IsAlreadyExists(err) {
		return nil
	}

	return errors.WithStack(err)
}

func routerDefaultCertificate(now time.Time) (cert, key []byte, err error) {
	pk, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		return nil, nil, errors.WithStack(err)
	}

	serial, err := crand.Int(crand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, errors.WithStack(err)
	}

	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: routerDefaultCertCN},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(crand.Reader, tmpl, tmpl, &pk.PublicKey, pk)
	if err != nil {
		return nil, nil, errors.WithStack(err)
	}

	kder, err := x509.MarshalECPrivateKey(pk)
	if err != nil {
		return nil, nil, errors.WithStack(err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), nil
}

const (
	routerGatewayProxyPods       = "app.kubernetes.io/managed-by=envoy-gateway,app.kubernetes.io/component=proxy"
	routerGatewayControllerPods  = "control-plane=envoy-gateway,app.kubernetes.io/name=gateway-helm,app.kubernetes.io/instance=convox"
	routerGatewayProxyBudgets    = "system=convox,service in (envoy-gateway,envoy-gateway-internal)"
	routerGatewayControllerLease = "5b9825d2.gateway.envoyproxy.io"
)

var routerGatewayControllerSecrets = []string{"envoy", "envoy-gateway", "envoy-rate-limit", "envoy-oidc-hmac"}

func (p *Provider) routerGatewayUninstallStep(ctx context.Context, st *routerGatewayState, status *routerStatus, servingEnvoy bool, now time.Time) (bool, error) {
	if servingEnvoy || status == nil || !routerDrained(*status, now) {
		return false, nil
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	if p.DynamicClient == nil {
		return false, errors.New("dynamic client unavailable")
	}

	if pending, err := p.routerGatewayDeleteLabeled(ctx, routerGatewayStaleKinds...); err != nil || pending {
		return false, err
	}

	if err := p.routerGatewayDeleteCopies(ctx); err != nil {
		return false, err
	}

	if pending, err := p.routerGatewayDeleteLabeled(ctx, "Gateway"); err != nil || pending {
		return false, err
	}

	pods, err := p.Cluster.CoreV1().Pods(p.Namespace).List(ctx, am.ListOptions{LabelSelector: routerGatewayProxyPods})
	if err != nil {
		return false, errors.WithStack(err)
	}
	if len(pods.Items) > 0 {
		return false, nil
	}

	classPending, err := p.routerGatewayDeleteClass(ctx)
	if err != nil {
		return false, err
	}

	pending, err := p.routerGatewayDeleteLabeled(ctx, "EnvoyProxy", "ClientTrafficPolicy")
	if err != nil || pending || classPending {
		return false, err
	}

	if pending, err := p.routerGatewayDeleteController(ctx, st); err != nil || pending {
		return false, err
	}

	*status = routerStatus{}

	routerGatewayStopInformers(st)

	fmt.Printf("ns=router_gateway at=uninstalled\n")

	return true, nil
}

func (p *Provider) routerGatewayDeleteLabeled(ctx context.Context, kinds ...string) (bool, error) {
	pending := false

	for _, kind := range kinds {
		items, err := p.routerGatewayLabeled(ctx, nil, routerGatewayGVRs[kind])
		if err != nil {
			return false, fmt.Errorf("list %s: %w", kind, err)
		}

		slices.SortFunc(items, func(a, b *unstructured.Unstructured) int {
			return strings.Compare(a.GetNamespace()+"/"+a.GetName(), b.GetNamespace()+"/"+b.GetName())
		})

		for _, u := range items {
			if _, ok := u.GetLabels()[routerGatewayLabel]; !ok {
				continue
			}

			pending = true

			if u.GetDeletionTimestamp() != nil {
				continue
			}

			if err := p.routerGatewayDeleteObject(ctx, kind, u.GetNamespace(), u.GetName()); err != nil {
				return false, err
			}
		}
	}

	return pending, nil
}

func (p *Provider) routerGatewayDeleteClass(ctx context.Context) (bool, error) {
	u, err := p.DynamicClient.Resource(routerGatewayGVRs["GatewayClass"]).Get(ctx, routerGatewayClassName, am.GetOptions{})
	if ae.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get GatewayClass %s: %w", routerGatewayClassName, err)
	}

	if _, ok := u.GetLabels()[routerGatewayLabel]; !ok {
		return false, nil
	}

	if u.GetDeletionTimestamp() != nil {
		return true, nil
	}

	return true, p.routerGatewayDeleteObject(ctx, "GatewayClass", "", routerGatewayClassName)
}

func (p *Provider) routerGatewayDeleteObject(ctx context.Context, kind, namespace, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	err := p.routerGatewayResource(routerGatewayGVRs[kind], namespace).Delete(ctx, name, am.DeleteOptions{})
	if ae.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete %s %s/%s: %w", kind, namespace, name, err)
	}

	fmt.Printf("ns=router_gateway at=uninstall kind=%s namespace=%s name=%s\n", kind, namespace, name)

	return nil
}

func (p *Provider) routerGatewayDeleteController(ctx context.Context, st *routerGatewayState) (bool, error) {
	deployments := p.Cluster.AppsV1().Deployments(p.Namespace)

	d, err := deployments.Get(ctx, routerGatewayDeployment, am.GetOptions{})
	switch {
	case ae.IsNotFound(err):
	case err != nil:
		return false, errors.WithStack(err)
	case d.Spec.Replicas == nil || *d.Spec.Replicas != 0:
		stop := []byte(`{"metadata":{"annotations":{"` + routerGatewayManifestAnnotation + `":null}},"spec":{"replicas":0}}`)
		if _, err := deployments.Patch(ctx, routerGatewayDeployment, types.MergePatchType, stop, am.PatchOptions{}); err != nil && !ae.IsNotFound(err) {
			return false, errors.WithStack(err)
		}
	}

	pods, err := p.Cluster.CoreV1().Pods(p.Namespace).List(ctx, am.ListOptions{LabelSelector: routerGatewayControllerPods})
	if err != nil {
		return false, errors.WithStack(err)
	}
	for i := range pods.Items {
		if phase := pods.Items[i].Status.Phase; phase != corev1.PodSucceeded && phase != corev1.PodFailed {
			return true, nil
		}
	}

	budgets, err := p.Cluster.PolicyV1().PodDisruptionBudgets(p.Namespace).List(ctx, am.ListOptions{LabelSelector: routerGatewayProxyBudgets})
	if err != nil {
		return false, errors.WithStack(err)
	}

	data, err := p.RenderTemplate(routerGatewayManifest, routerGatewayManifestParams(routerParams{}, gatewayRack{Namespace: p.Namespace, Rack: p.Name}))
	if err != nil {
		return false, err
	}

	docs := slices.DeleteFunc(atom.SplitDocuments(data), func(doc []byte) bool {
		return bytes.Contains(doc, []byte("\nkind: Deployment\n"))
	})

	deletes := []func() error{}

	for _, name := range routerGatewayControllerSecrets {
		deletes = append(deletes, func() error {
			return p.Cluster.CoreV1().Secrets(p.Namespace).Delete(ctx, name, am.DeleteOptions{})
		})
	}

	for i := range budgets.Items {
		deletes = append(deletes, func() error {
			return p.Cluster.PolicyV1().PodDisruptionBudgets(p.Namespace).Delete(ctx, budgets.Items[i].Name, am.DeleteOptions{})
		})
	}

	deletes = append(deletes,
		func() error {
			return p.Cluster.CoordinationV1().Leases(p.Namespace).Delete(ctx, routerGatewayControllerLease, am.DeleteOptions{})
		},
		func() error {
			if err := st.kubectlDelete(ctx, bytes.Join(docs, []byte("---\n")), "--ignore-not-found", "--wait=false"); err != nil {
				return routerGatewayKubectlError(err)
			}
			return nil
		},
		// a later pass retries only while the Deployment exists
		func() error {
			return deployments.Delete(ctx, routerGatewayDeployment, am.DeleteOptions{})
		},
		func() error {
			return p.Cluster.CoreV1().ConfigMaps(p.Namespace).Delete(ctx, routerStatusConfigMap, am.DeleteOptions{})
		},
	)

	for _, del := range deletes {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if err := del(); err != nil && !ae.IsNotFound(err) {
			return false, errors.WithStack(err)
		}
	}

	return false, nil
}

func routerGatewayStopInformers(st *routerGatewayState) {
	if st.stopInformers != nil {
		st.stopInformers()
	}

	st.stopInformers = nil
	st.stores = map[schema.GroupVersionResource]cache.Store{}
	st.ingresses = nil
	st.secrets = nil
	st.services = nil
	st.synced = nil
	st.translated = map[string]string{}
	st.requested = nil
}
