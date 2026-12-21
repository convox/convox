package k8s

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	installTestArgs      = "--server-side --field-manager=convox-router-gateway --request-timeout=2m"
	installTestArgsForce = installTestArgs + " --force-conflicts"
)

var (
	installTestParams = routerParams{Present: true, Type: routerTypeEnvoy, Migration: routerMigrationAuto, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true, CloudProvider: "aws"}
	installTestRack   = gatewayRack{Namespace: "rack-ns", Rack: "rack1"}
)

type installHarness struct {
	t        *testing.T
	p        *Provider
	kk       *fake.Clientset
	dc       *dynamicfake.FakeDynamicClient
	st       *routerGatewayState
	log      []string
	data     map[string][]byte
	applyErr map[string][]error
}

func newInstallHarness(t *testing.T, typed []runtime.Object, dynamic ...runtime.Object) *installHarness {
	t.Helper()

	h := &installHarness{
		t:        t,
		kk:       fake.NewSimpleClientset(typed...),
		dc:       dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), dynamic...),
		data:     map[string][]byte{},
		applyErr: map[string][]error{},
	}

	h.p = &Provider{Cluster: h.kk, DynamicClient: h.dc, Name: "rack1", Namespace: "rack-ns", Provider: "aws"}
	h.p.templater = templater.New(template.TemplatesFS)

	h.st = newRouterGatewayState(time.Now())
	h.st.kubectlApply = h.apply
	h.st.kubectlDelete = func([]byte, ...string) error {
		t.Fatal("unexpected kubectl delete")
		return nil
	}

	h.kk.PrependReactor("*", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		switch a.GetVerb() {
		case "create", "update", "patch", "delete":
			h.log = append(h.log, fmt.Sprintf("%s %s/%s", a.GetVerb(), a.GetResource().Resource, installActionName(a)))
		}
		return false, nil, nil
	})

	return h
}

func installActionName(a k8stesting.Action) string {
	if n, ok := a.(interface{ GetName() string }); ok {
		return n.GetName()
	}

	if o, ok := a.(interface{ GetObject() runtime.Object }); ok {
		if m, err := meta.Accessor(o.GetObject()); err == nil {
			return m.GetName()
		}
	}

	return ""
}

func (h *installHarness) apply(data []byte, args ...string) error {
	crds, metas, err := embeddedRouterGatewayCRDs()
	require.NoError(h.t, err)

	target := "manifest"
	if bytes.Equal(data, crds) {
		target = "crds"
	}

	h.log = append(h.log, fmt.Sprintf("apply %s %s", target, strings.Join(args, " ")))
	h.data[target] = data

	switch target {
	case "crds":
		for _, m := range metas {
			u := installTestBundleObject(m, true)
			_, err := h.dc.Resource(routerGatewayCRDGVRs[m.Kind]).Create(context.Background(), u, am.CreateOptions{})
			if !ae.IsAlreadyExists(err) {
				require.NoError(h.t, err)
			}
		}
	case "manifest":
		_, err := h.kk.AppsV1().Deployments("rack-ns").Get(context.Background(), "envoy-gateway", am.GetOptions{})
		if ae.IsNotFound(err) {
			require.NoError(h.t, h.kk.Tracker().Add(&appsv1.Deployment{ObjectMeta: am.ObjectMeta{Name: "envoy-gateway", Namespace: "rack-ns"}}))
		}
	}

	if errs := h.applyErr[target]; len(errs) > 0 {
		h.applyErr[target] = errs[1:]
		return errs[0]
	}

	return nil
}

func (h *installHarness) deployment() *appsv1.Deployment {
	d, err := h.kk.AppsV1().Deployments("rack-ns").Get(context.Background(), "envoy-gateway", am.GetOptions{})
	require.NoError(h.t, err)
	return d
}

func installTestBundleObject(m crdMeta, established bool) *unstructured.Unstructured {
	gvr := routerGatewayCRDGVRs[m.Kind]

	u := &unstructured.Unstructured{}
	u.SetAPIVersion(gvr.GroupVersion().String())
	u.SetKind(m.Kind)
	u.SetName(m.Name)

	if m.Labeled {
		u.SetLabels(map[string]string{routerGatewayLabel: routerGatewayCRDLabelValue})
	}

	annotations := map[string]string{}
	if m.BundleVersion != "" {
		annotations["gateway.networking.k8s.io/bundle-version"] = m.BundleVersion
	}
	if m.Channel != "" {
		annotations["gateway.networking.k8s.io/channel"] = m.Channel
	}
	if len(annotations) > 0 {
		u.SetAnnotations(annotations)
	}

	if established && m.Kind == "CustomResourceDefinition" {
		u.Object["status"] = map[string]interface{}{
			"conditions": []interface{}{map[string]interface{}{"type": "Established", "status": "True"}},
		}
	}

	return u
}

func installTestCurrentDeployment(t *testing.T) *appsv1.Deployment {
	t.Helper()

	hash, err := routerGatewayCurrentHash(routerGatewayManifestParams(installTestParams, installTestRack))
	require.NoError(t, err)

	return &appsv1.Deployment{ObjectMeta: am.ObjectMeta{
		Name:        "envoy-gateway",
		Namespace:   "rack-ns",
		Annotations: map[string]string{routerGatewayManifestAnnotation: hash},
	}}
}

func installTestSecret(name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: am.ObjectMeta{Name: name, Namespace: "rack-ns"}}
}

func TestEmbeddedRouterGatewayCRDs(t *testing.T) {
	data, metas, err := embeddedRouterGatewayCRDs()
	require.NoError(t, err)

	file, err := template.TemplatesFS.ReadFile("system/envoy-gateway-crds.yml")
	require.NoError(t, err)
	require.Equal(t, file, data)

	require.Len(t, metas, 20)

	kinds := map[string]int{}
	bundled := 0
	for _, m := range metas {
		kinds[m.Kind]++
		require.True(t, m.Labeled, m.Name)
		require.Contains(t, routerGatewayCRDGVRs, m.Kind)
		if m.BundleVersion != "" {
			bundled++
			require.Equal(t, "v1.6.1", m.BundleVersion, m.Name)
			require.Equal(t, "standard", m.Channel, m.Name)
		}
	}

	require.Equal(t, map[string]int{"CustomResourceDefinition": 18, "ValidatingAdmissionPolicy": 1, "ValidatingAdmissionPolicyBinding": 1}, kinds)
	require.Equal(t, 12, bundled)
}

func TestCheckRouterGatewayCRDs(t *testing.T) {
	_, embedded, err := embeddedRouterGatewayCRDs()
	require.NoError(t, err)

	crd := func(name, version, channel string, labeled bool) crdMeta {
		return crdMeta{Kind: "CustomResourceDefinition", Name: name, BundleVersion: version, Channel: channel, Labeled: labeled}
	}
	policy := func(kind, version string, labeled bool) crdMeta {
		return crdMeta{Kind: kind, Name: "safe-upgrades.gateway.networking.k8s.io", BundleVersion: version, Channel: "standard", Labeled: labeled}
	}

	tests := []struct {
		name     string
		existing []crdMeta
		force    bool
		refusal  string
	}{
		{name: "nothing exists"},
		{
			name:     "labeled current and older",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "v1.6.1", "standard", true), crd("httproutes.gateway.networking.k8s.io", "v1.5.1", "standard", true)},
			force:    true,
		},
		{
			name:     "unlabeled",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "v1.6.1", "standard", false)},
			refusal:  "crd gateways.gateway.networking.k8s.io exists and was not installed by this rack",
		},
		{
			name:     "labeled experimental",
			existing: []crdMeta{crd("httproutes.gateway.networking.k8s.io", "v1.6.1", "experimental", true)},
			refusal:  "crd httproutes.gateway.networking.k8s.io is from the Gateway API experimental channel",
		},
		{
			name:     "labeled newer",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "v1.7.0", "standard", true)},
			refusal:  "crd gateways.gateway.networking.k8s.io is Gateway API v1.7.0, newer than v1.6.1",
		},
		{
			name:     "labeled newer by minor number",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "v1.10.0", "standard", true)},
			refusal:  "crd gateways.gateway.networking.k8s.io is Gateway API v1.10.0, newer than v1.6.1",
		},
		{
			name:     "labeled unparseable",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "v0.0.0-dev", "standard", true)},
			refusal:  `crd gateways.gateway.networking.k8s.io has an unknown Gateway API bundle version "v0.0.0-dev"`,
		},
		{
			name:     "labeled without bundle version",
			existing: []crdMeta{crd("gateways.gateway.networking.k8s.io", "", "", true)},
			refusal:  `crd gateways.gateway.networking.k8s.io has an unknown Gateway API bundle version ""`,
		},
		{
			name:     "unlabeled policy",
			existing: []crdMeta{policy("ValidatingAdmissionPolicy", "v1.6.1", false)},
			refusal:  "validatingadmissionpolicy safe-upgrades.gateway.networking.k8s.io exists and was not installed by this rack",
		},
		{
			name:     "labeled envoy gateway crd without bundle annotations",
			existing: []crdMeta{crd("backends.gateway.envoyproxy.io", "", "", true)},
			force:    true,
		},
		{
			name:     "unlabeled envoy gateway crd",
			existing: []crdMeta{crd("backends.gateway.envoyproxy.io", "", "", false)},
			refusal:  "crd backends.gateway.envoyproxy.io exists and was not installed by this rack",
		},
		{
			name:     "labeled policy and binding",
			existing: []crdMeta{policy("ValidatingAdmissionPolicy", "v1.6.1", true), policy("ValidatingAdmissionPolicyBinding", "v1.6.1", true)},
			force:    true,
		},
		{
			name:     "unrelated crd",
			existing: []crdMeta{crd("xlistenersets.gateway.networking.x-k8s.io", "v1.6.1", "experimental", false)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existing := map[string]crdMeta{}
			for _, m := range tt.existing {
				existing[m.key()] = m
			}

			force, refusal := checkRouterGatewayCRDs(embedded, existing)
			require.Equal(t, tt.refusal, refusal)
			require.Equal(t, tt.force, force)
		})
	}
}

func TestRouterGatewayApplyArgs(t *testing.T) {
	require.Equal(t, []string{"--server-side", "--field-manager=convox-router-gateway", "--request-timeout=2m"}, routerGatewayApplyArgs(false))
	require.Equal(t, []string{"--server-side", "--field-manager=convox-router-gateway", "--request-timeout=2m", "--force-conflicts"}, routerGatewayApplyArgs(true))
}

func TestNewRouterGatewayState(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	st := newRouterGatewayState(now)

	require.Equal(t, now, st.leaderSince)
	require.NotNil(t, st.now)
	require.Equal(t, 1, cap(st.wake))
	require.NotNil(t, st.kubectlApply)
	require.NotNil(t, st.kubectlDelete)
	require.NotNil(t, st.prober)
	require.NotNil(t, st.stores)
	require.NotNil(t, st.translated)
	require.NotNil(t, st.routeChanged)
	require.Nil(t, st.ingresses)
	require.Nil(t, st.secrets)
	require.Nil(t, st.services)
	require.Nil(t, st.stopInformers)
	require.Empty(t, st.synced)
}

func TestRouterGatewayInstallOrder(t *testing.T) {
	h := newInstallHarness(t, nil)

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))

	require.Equal(t, []string{
		"apply crds " + installTestArgs,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
		"patch deployments/envoy-gateway",
		"create secrets/" + routerDefaultCertSecret,
	}, h.log)

	crds, _, err := embeddedRouterGatewayCRDs()
	require.NoError(t, err)
	require.Equal(t, crds, h.data["crds"])

	manifest, err := h.p.RenderTemplate("system/envoy-gateway", routerGatewayManifestParams(installTestParams, installTestRack))
	require.NoError(t, err)
	require.Equal(t, manifest, h.data["manifest"])

	hash, err := routerGatewayCurrentHash(routerGatewayManifestParams(installTestParams, installTestRack))
	require.NoError(t, err)
	require.Equal(t, hash, h.deployment().Annotations[routerGatewayManifestAnnotation])
}

func TestRouterGatewayInstallRefused(t *testing.T) {
	h := newInstallHarness(t, nil, installTestBundleObject(crdMeta{Kind: "CustomResourceDefinition", Name: "gateways.gateway.networking.k8s.io", BundleVersion: "v1.6.1", Channel: "standard"}, true))

	err := h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack)
	require.Error(t, err)
	require.Contains(t, err.Error(), "not installed by this rack")
	require.Empty(t, h.log)
}

func TestRouterGatewayInstallCurrentIsNoop(t *testing.T) {
	h := newInstallHarness(t, []runtime.Object{installTestCurrentDeployment(t), installTestSecret("envoy-gateway"), installTestSecret(routerDefaultCertSecret)})

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))
	require.Empty(t, h.log)

	h = newInstallHarness(t, []runtime.Object{installTestCurrentDeployment(t), installTestSecret("envoy-gateway")})

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))
	require.Equal(t, []string{"create secrets/" + routerDefaultCertSecret}, h.log)
}

func TestRouterGatewayInstallChangedParamsReapplies(t *testing.T) {
	h := newInstallHarness(t, []runtime.Object{installTestCurrentDeployment(t), installTestSecret("envoy-gateway"), installTestSecret(routerDefaultCertSecret)})

	params := installTestParams
	params.ReplicasMin = 1

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, params, installTestRack))
	require.Equal(t, []string{
		"apply crds " + installTestArgs,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
		"patch deployments/envoy-gateway",
	}, h.log)

	hash, err := routerGatewayCurrentHash(routerGatewayManifestParams(params, installTestRack))
	require.NoError(t, err)
	require.Equal(t, hash, h.deployment().Annotations[routerGatewayManifestAnnotation])
}

func TestRouterGatewayInstallScaledDownReapplies(t *testing.T) {
	d := installTestCurrentDeployment(t)
	zero := int32(0)
	d.Spec.Replicas = &zero

	h := newInstallHarness(t, []runtime.Object{d, installTestSecret("envoy-gateway"), installTestSecret(routerDefaultCertSecret)})

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))
	require.Equal(t, []string{
		"apply crds " + installTestArgs,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
		"patch deployments/envoy-gateway",
	}, h.log)
}

func TestRouterGatewayInstallPartialApplyRetried(t *testing.T) {
	h := newInstallHarness(t, nil)
	h.applyErr["manifest"] = []error{errors.New("error: the server was unable to return a response")}

	err := h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unable to return a response")
	require.Equal(t, []string{
		"apply crds " + installTestArgs,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
	}, h.log)
	require.NotContains(t, h.deployment().Annotations, routerGatewayManifestAnnotation)

	h.log = nil

	require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))
	require.Equal(t, []string{
		"apply crds " + installTestArgsForce,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
		"patch deployments/envoy-gateway",
		"create secrets/" + routerDefaultCertSecret,
	}, h.log)

	hash, err := routerGatewayCurrentHash(routerGatewayManifestParams(installTestParams, installTestRack))
	require.NoError(t, err)
	require.Equal(t, hash, h.deployment().Annotations[routerGatewayManifestAnnotation])
}

func TestRouterGatewayInstallLostCertgen(t *testing.T) {
	job := func(conditions ...batchv1.JobCondition) *batchv1.Job {
		return &batchv1.Job{
			ObjectMeta: am.ObjectMeta{Name: routerGatewayCertgenJob, Namespace: "rack-ns"},
			Status:     batchv1.JobStatus{Conditions: conditions},
		}
	}

	reapply := []string{
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
	}

	tests := []struct {
		name string
		objs []runtime.Object
		want []string
	}{
		{name: "no secret, no job", want: reapply},
		{name: "no secret, job failed", objs: []runtime.Object{job(batchv1.JobCondition{Type: batchv1.JobFailed, Status: corev1.ConditionTrue})}, want: reapply},
		{name: "no secret, job running", objs: []runtime.Object{job()}},
		{name: "no secret, job not failed", objs: []runtime.Object{job(batchv1.JobCondition{Type: batchv1.JobFailed, Status: corev1.ConditionFalse})}},
		{name: "secret present, no job", objs: []runtime.Object{installTestSecret("envoy-gateway")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objs := append([]runtime.Object{installTestCurrentDeployment(t), installTestSecret(routerDefaultCertSecret)}, tt.objs...)
			h := newInstallHarness(t, objs)

			require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack))
			require.Equal(t, tt.want, h.log)
		})
	}
}

func TestRouterGatewayInstallErrorReturned(t *testing.T) {
	crdsOnly := []string{"apply crds " + installTestArgs}
	throughManifest := []string{
		"apply crds " + installTestArgs,
		"delete jobs/" + routerGatewayCertgenJob,
		"apply manifest " + installTestArgsForce,
	}

	tests := []struct {
		name      string
		target    string
		output    string
		wantFirst string
		wantFull  string
		wantLog   []string
	}{
		{
			name:      "crd apply error only",
			target:    "crds",
			output:    "error: unable to recognize \"STDIN\"",
			wantFirst: "error: unable to recognize \"STDIN\"",
			wantLog:   crdsOnly,
		},
		{
			name:      "crd apply error after applied lines",
			target:    "crds",
			output:    "customresourcedefinition.apiextensions.k8s.io/backends.gateway.envoyproxy.io serverside-applied\ncustomresourcedefinition.apiextensions.k8s.io/envoyproxies.gateway.envoyproxy.io unchanged\nThe CustomResourceDefinition \"httproutes.gateway.networking.k8s.io\" is invalid: denied by safe-upgrades policy",
			wantFirst: "The CustomResourceDefinition \"httproutes.gateway.networking.k8s.io\" is invalid: denied by safe-upgrades policy",
			wantLog:   crdsOnly,
		},
		{
			name:      "manifest apply error after applied lines",
			target:    "manifest",
			output:    "serviceaccount/envoy-gateway serverside-applied\nconfigmap/envoy-gateway-config configured\ndeployment.apps/envoy-gateway created\nThe Job \"convox-gateway-helm-certgen\" is invalid: spec.template: field is immutable\nerror: second failure",
			wantFirst: "The Job \"convox-gateway-helm-certgen\" is invalid: spec.template: field is immutable",
			wantFull:  "The Job \"convox-gateway-helm-certgen\" is invalid: spec.template: field is immutable\nerror: second failure",
			wantLog:   throughManifest,
		},
		{
			name:      "manifest apply error with only applied lines",
			target:    "manifest",
			output:    "serviceaccount/envoy-gateway serverside-applied\ndeployment.apps/envoy-gateway serverside-applied",
			wantFirst: "serviceaccount/envoy-gateway serverside-applied",
			wantFull:  "serviceaccount/envoy-gateway serverside-applied\ndeployment.apps/envoy-gateway serverside-applied",
			wantLog:   throughManifest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newInstallHarness(t, nil)
			h.applyErr[tt.target] = []error{errors.New(tt.output)}

			var err error
			require.NotPanics(t, func() {
				err = h.p.routerGatewayInstall(context.Background(), h.st, installTestParams, installTestRack)
			})
			require.Error(t, err)
			require.Equal(t, tt.wantFirst, strings.SplitN(err.Error(), "\n", 2)[0])
			if tt.wantFull != "" {
				require.Equal(t, tt.wantFull, err.Error())
			}
			require.Equal(t, tt.wantLog, h.log)
		})
	}
}

func TestRouterGatewayInstallStopsAfterLeaderLoss(t *testing.T) {
	h := newInstallHarness(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := h.p.routerGatewayInstall(ctx, h.st, installTestParams, installTestRack)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, h.log)
}

func TestRouterGatewayInstallWaitsForEstablished(t *testing.T) {
	const slow = "gateways.gateway.networking.k8s.io"

	_, metas, err := embeddedRouterGatewayCRDs()
	require.NoError(t, err)

	objs := []runtime.Object{}
	for _, m := range metas {
		objs = append(objs, installTestBundleObject(m, m.Name != slow))
	}

	h := newInstallHarness(t, nil, objs...)

	gets := 0
	establishAfter := 2
	h.dc.PrependReactor("get", "customresourcedefinitions", func(a k8stesting.Action) (bool, runtime.Object, error) {
		ga, ok := a.(k8stesting.GetAction)
		require.True(t, ok)
		if ga.GetName() != slow {
			return false, nil, nil
		}
		gets++
		return true, installTestBundleObject(crdMeta{Kind: "CustomResourceDefinition", Name: slow, BundleVersion: "v1.6.1", Channel: "standard", Labeled: true}, establishAfter > 0 && gets >= establishAfter), nil
	})

	start := time.Now()
	require.NoError(t, h.p.waitRouterGatewayCRDs(context.Background(), metas))
	require.Equal(t, 2, gets)
	require.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	gets, establishAfter = 0, 0
	require.ErrorIs(t, h.p.waitRouterGatewayCRDs(ctx, metas), context.Canceled)
	require.Equal(t, 0, gets)
}

func TestEnsureRouterDefaultCert(t *testing.T) {
	kk := fake.NewSimpleClientset()
	p := &Provider{Cluster: kk, Namespace: "rack-ns"}

	require.NoError(t, p.ensureRouterDefaultCert(context.Background()))

	s, err := kk.CoreV1().Secrets("rack-ns").Get(context.Background(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.SecretTypeTLS, s.Type)

	_, err = tls.X509KeyPair(s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey])
	require.NoError(t, err)

	block, _ := pem.Decode(s.Data[corev1.TLSCertKey])
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	require.Equal(t, routerDefaultCertCN, cert.Subject.CommonName)
	require.WithinDuration(t, time.Now().AddDate(10, 0, 0), cert.NotAfter, 48*time.Hour)
	require.WithinDuration(t, time.Now(), cert.NotBefore, 2*time.Hour)

	writes := func() int {
		n := 0
		for _, a := range kk.Actions() {
			if a.GetVerb() == "create" || a.GetVerb() == "update" || a.GetVerb() == "patch" {
				n++
			}
		}
		return n
	}

	require.Equal(t, 1, writes())
	require.NoError(t, p.ensureRouterDefaultCert(context.Background()))
	require.Equal(t, 1, writes())

	existing := installTestSecret(routerDefaultCertSecret)
	existing.Data = map[string][]byte{"tls.crt": []byte("user"), "tls.key": []byte("user")}
	kk = fake.NewSimpleClientset(existing)
	p.Cluster = kk

	require.NoError(t, p.ensureRouterDefaultCert(context.Background()))
	require.Equal(t, 0, writes())

	s, err = kk.CoreV1().Secrets("rack-ns").Get(context.Background(), routerDefaultCertSecret, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, existing.Data, s.Data)
}
