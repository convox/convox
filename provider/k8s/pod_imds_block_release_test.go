package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const storedBeforeReconcile = "test/stored-before-reconcile"

func sandboxNamespaceWithImdsBlock(t *testing.T, selector am.LabelSelector, sandboxPolicies bool) (*Provider, *fake.Clientset) {
	t.Helper()
	ns := newAppNamespace("app-a", "rack1")
	ns.Labels[SandboxLabel] = "true"
	cs := fake.NewSimpleClientset(ns)

	np := imdsBlockNetworkPolicy("app-a")
	np.Spec.PodSelector = selector
	np.Annotations = map[string]string{storedBeforeReconcile: "true"}
	_, err := cs.NetworkingV1().NetworkPolicies("app-a").Create(context.Background(), np, am.CreateOptions{})
	require.NoError(t, err)

	if sandboxPolicies {
		_, err := cs.NetworkingV1().NetworkPolicies("app-a").Create(context.Background(), sandboxIngressPolicy("app-a"), am.CreateOptions{})
		require.NoError(t, err)
	}

	return &Provider{Cluster: cs, Name: "rack1", PodImdsBlockEnabled: true, NetworkPolicyEnabled: true}, cs
}

func imdsBlockWrites(cs *fake.Clientset) []string {
	var verbs []string
	for _, a := range cs.Actions() {
		if a.GetResource().Resource == "networkpolicies" && (a.GetVerb() == "delete" || a.GetVerb() == "update") {
			verbs = append(verbs, a.GetVerb())
		}
	}
	return verbs
}

func TestReconcilePodImdsBlock_ReplacesAPolicyThatSelectedSandboxPods(t *testing.T) {
	p, cs := sandboxNamespaceWithImdsBlock(t, am.LabelSelector{}, true)

	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	got, err := cs.NetworkingV1().NetworkPolicies("app-a").Get(context.Background(), imdsBlockPolicyName, am.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, nonSandboxPodSelector(), got.Spec.PodSelector)
	assert.NotContains(t, got.Annotations, storedBeforeReconcile, "a narrowed copy of the old object leaves its rules on running sandbox pods")
	assert.Equal(t, []string{"delete"}, imdsBlockWrites(cs))
}

func TestReconcilePodImdsBlock_KeepsTheWidePolicyUntilSandboxPoliciesExist(t *testing.T) {
	p, cs := sandboxNamespaceWithImdsBlock(t, am.LabelSelector{}, false)

	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	got, err := cs.NetworkingV1().NetworkPolicies("app-a").Get(context.Background(), imdsBlockPolicyName, am.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, am.LabelSelector{}, got.Spec.PodSelector, "sandbox pods keep the metadata block until their own policies are back")
	assert.Empty(t, imdsBlockWrites(cs))
}

func TestReconcilePodImdsBlock_LeavesANarrowPolicyInPlace(t *testing.T) {
	p, cs := sandboxNamespaceWithImdsBlock(t, nonSandboxPodSelector(), true)

	require.NoError(t, p.reconcilePodImdsBlock(context.Background()))

	got, err := cs.NetworkingV1().NetworkPolicies("app-a").Get(context.Background(), imdsBlockPolicyName, am.GetOptions{})
	require.NoError(t, err)
	assert.Contains(t, got.Annotations, storedBeforeReconcile)
	assert.Empty(t, imdsBlockWrites(cs))
}
