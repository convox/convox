package k8s

import (
	"context"
	"testing"
	"time"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func policySelects(t *testing.T, np *networkingv1.NetworkPolicy, podLabels map[string]string) bool {
	t.Helper()
	sel, err := am.LabelSelectorAsSelector(&np.Spec.PodSelector)
	require.NoError(t, err)
	return sel.Matches(labels.Set(podLabels))
}

func TestNamespaceWidePolicies_SandboxLabelFromAManifestStaysCovered(t *testing.T) {
	kk := fake.NewSimpleClientset(newTenantNamespace("rack1-app-a", "rack1", ""))
	p := &Provider{Cluster: kk, Name: "rack1", Namespace: "rack1-system", NetworkPolicyEnabled: true, PodImdsBlockEnabled: true}

	require.NoError(t, p.reconcileNetworkPolicy(context.Background(), ""))
	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	for _, name := range []string{networkIsolationPolicyName, imdsBlockPolicyName} {
		np, err := getPolicy(t, kk, "rack1-app-a", name)
		require.NoError(t, err)
		for _, v := range []string{"true", "x"} {
			assert.True(t, policySelects(t, np, map[string]string{"app": "app-a", SandboxLabel: v}), "%s must select a pod labelled %s=%s", name, SandboxLabel, v)
		}
	}
}

func TestNamespaceWidePolicies_SandboxNamespaceSplitsPodsExactly(t *testing.T) {
	kk := fake.NewSimpleClientset(newSandboxNamespace("rack1-sandboxes", "rack1"))
	p := &Provider{Cluster: kk, Name: "rack1", Namespace: "rack1-system", NetworkPolicyEnabled: true, PodImdsBlockEnabled: true}

	require.NoError(t, p.reconcileNetworkPolicy(context.Background(), ""))
	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	sandbox := map[string]string{SandboxLabel: "true"}
	other := map[string]string{SandboxLabel: "x"}
	plain := map[string]string{"app": "sandboxes"}

	for _, name := range []string{networkIsolationPolicyName, imdsBlockPolicyName} {
		np, err := getPolicy(t, kk, "rack1-sandboxes", name)
		require.NoError(t, err)
		assert.False(t, policySelects(t, np, sandbox), "%s must leave sandbox pods to the sandbox policies", name)
		assert.True(t, policySelects(t, np, other), "%s must keep a pod whose label is not \"true\"", name)
		assert.True(t, policySelects(t, np, plain), name)
	}

	ingress, err := getPolicy(t, kk, "rack1-sandboxes", sandboxIngressPolicyName)
	require.NoError(t, err)
	assert.True(t, policySelects(t, ingress, sandbox))
	assert.False(t, policySelects(t, ingress, other))
}

func TestEnsureNetworkPolicy_KeepsSandboxPodsOutWhenTheNamespaceCacheLags(t *testing.T) {
	narrowed := imdsBlockNetworkPolicy("app-a")
	narrowed.Spec.PodSelector = nonSandboxPodSelector()
	kk := fake.NewSimpleClientset(newAppNamespace("app-a", "rack1"), narrowed)
	p := &Provider{Cluster: kk, Name: "rack1", NetworkPolicyEnabled: true, PodImdsBlockEnabled: true}

	updates := 0
	kk.PrependReactor("update", "networkpolicies", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		updates++
		return false, nil, nil
	})

	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	np, err := getPolicy(t, kk, "app-a", imdsBlockPolicyName)
	require.NoError(t, err)
	assert.Equal(t, nonSandboxPodSelector(), np.Spec.PodSelector)
	assert.Zero(t, updates)

	p.NetworkPolicyEnabled = false
	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	np, err = getPolicy(t, kk, "app-a", imdsBlockPolicyName)
	require.NoError(t, err)
	assert.Equal(t, am.LabelSelector{}, np.Spec.PodSelector, "without the sandbox policies the IMDS block covers every pod again")
}

func TestProcessRun_SandboxVolumeClaimsRefusedOnTenantRack(t *testing.T) {
	p, kk := sandboxHostProvider(t)
	tp, ok := p.WithContext(context.WithValue(context.Background(), structs.ConvoxTIDCtxKey, "ab12")).(*Provider)
	require.True(t, ok)
	ns := tp.AppNamespace(sandboxHostApp)
	ma, ok := p.Atom.(*atom.MockInterface)
	require.True(t, ok)
	ma.On("Status", ns, "app").Return("Running", "", nil)
	_, err := kk.CoreV1().Namespaces().Create(context.TODO(), &ac.Namespace{ObjectMeta: am.ObjectMeta{
		Name:        ns,
		Annotations: map[string]string{"convox.com/lock": "false"},
		Labels:      map[string]string{"app": sandboxHostApp, "name": sandboxHostApp, "rack": "rack1", "system": "convox", "type": "app", "tid": "ab12"},
	}}, am.CreateOptions{})
	require.NoError(t, err)
	opts := sandboxRunOptions()
	opts.VolumeClaims = options.String(sandboxClaim)

	_, err = tp.ProcessRun(sandboxHostApp, "sbx", opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "volume claims are not available on this rack")

	pvcs, err := kk.CoreV1().PersistentVolumeClaims(ns).List(context.TODO(), am.ListOptions{})
	require.NoError(t, err)
	assert.Empty(t, pvcs.Items)
}

func TestProcessRun_SandboxIDMustBeADNSLabel(t *testing.T) {
	p, kk := sandboxHostProvider(t)
	opts := sandboxRunOptions()
	opts.Labels = options.String(SandboxLabel + "=true," + SandboxIDLabel + "=Sbx_1")

	_, err := p.ProcessRun(sandboxHostApp, "sbx", opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), SandboxIDLabel)

	n, err := kk.CoreV1().Namespaces().Get(context.TODO(), "rack1-"+sandboxHostApp, am.GetOptions{})
	require.NoError(t, err)
	assert.Empty(t, n.Labels[SandboxLabel], "refused before the namespace is touched")
}

func TestEnsureSandboxVolumeClaim_RefusesAClaimBeingDeleted(t *testing.T) {
	p, kk := sandboxHostProvider(t)
	ns := p.AppNamespace(sandboxHostApp)
	now := am.NewTime(time.Now())
	_, err := kk.CoreV1().PersistentVolumeClaims(ns).Create(context.TODO(), &ac.PersistentVolumeClaim{
		ObjectMeta: am.ObjectMeta{
			Name:              "sbx-1",
			Labels:            map[string]string{SandboxLabel: "true", SandboxIDLabel: "sbx-1"},
			DeletionTimestamp: &now,
			Finalizers:        []string{"kubernetes.io/pvc-protection"},
		},
	}, am.CreateOptions{})
	require.NoError(t, err)

	opts := sandboxRunOptions()
	opts.VolumeClaims = options.String(sandboxClaim)

	_, err = p.ProcessRun(sandboxHostApp, "sbx", opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is being deleted")
}

func TestEnsureNetworkPolicy_ReadsAgainWhenAnotherRunWroteFirst(t *testing.T) {
	kk := fake.NewSimpleClientset(newAppNamespace("app-a", "rack1"), imdsBlockNetworkPolicy("app-a"))
	p := &Provider{Cluster: kk, Name: "rack1", NetworkPolicyEnabled: true, PodImdsBlockEnabled: true}

	conflict := k8serrors.NewConflict(networkingv1.Resource("networkpolicies"), imdsBlockPolicyName, assert.AnError)
	refused, always := 0, false
	kk.PrependReactor("update", "networkpolicies", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		if refused > 0 && !always {
			return false, nil, nil
		}
		refused++
		return true, nil, conflict
	})

	require.NoError(t, p.ensureImdsBlockPolicyFor(context.Background(), "app-a", true))

	np, err := getPolicy(t, kk, "app-a", imdsBlockPolicyName)
	require.NoError(t, err)
	assert.Equal(t, nonSandboxPodSelector(), np.Spec.PodSelector)
	assert.Equal(t, 1, refused)

	refused, always = 0, true
	p.NetworkPolicyEnabled = false
	err = p.ensureImdsBlockPolicyFor(context.Background(), "app-a", false)
	assert.True(t, k8serrors.IsConflict(err), "a conflict that never clears is returned, got %v", err)
	assert.Equal(t, networkPolicyWriteAttempts, refused)
}
