package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestReconcilePodImdsBlockApi(t *testing.T) {
	ctx := context.Background()

	cs := fake.NewSimpleClientset(newAppNamespace("rack1-app1", "rack1"))
	p := &Provider{Cluster: cs, Name: "rack1", Namespace: "rack1-system", PodImdsBlockEnabled: true}

	require.NoError(t, p.reconcilePodImdsBlock(ctx))
	require.NoError(t, p.reconcilePodImdsBlock(ctx))

	np, err := cs.NetworkingV1().NetworkPolicies("rack1-system").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, am.LabelSelector{MatchLabels: map[string]string{"system": "convox", "service": "api"}}, np.Spec.PodSelector)

	app, err := cs.NetworkingV1().NetworkPolicies("rack1-app1").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
	require.NoError(t, err)
	require.Empty(t, app.Spec.PodSelector)
	require.Equal(t, app.Spec.Egress, np.Spec.Egress)
	require.Equal(t, app.Spec.PolicyTypes, np.Spec.PolicyTypes)

	p.PodImdsBlockEnabled = false
	require.NoError(t, p.reconcilePodImdsBlock(ctx))

	_, err = cs.NetworkingV1().NetworkPolicies("rack1-system").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
	require.True(t, k8serrors.IsNotFound(err))
}

func TestReconcilePodImdsBlockApiErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("system namespace", func(t *testing.T) {
		cs := fake.NewSimpleClientset(newAppNamespace("rack1-app1", "rack1"))
		cs.PrependReactor("create", "networkpolicies", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return action.GetNamespace() == "rack1-system", nil, k8serrors.NewInternalError(context.DeadlineExceeded)
		})
		p := &Provider{Cluster: cs, Name: "rack1", Namespace: "rack1-system", PodImdsBlockEnabled: true}

		require.NoError(t, p.reconcilePodImdsBlock(ctx))

		_, err := cs.NetworkingV1().NetworkPolicies("rack1-app1").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
		require.NoError(t, err)
	})

	t.Run("namespace list", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		cs.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, k8serrors.NewInternalError(context.DeadlineExceeded)
		})
		p := &Provider{Cluster: cs, Name: "rack1", Namespace: "rack1-system", PodImdsBlockEnabled: true}

		require.Error(t, p.reconcilePodImdsBlock(ctx))
		_, err := cs.NetworkingV1().NetworkPolicies("rack1-system").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
		require.NoError(t, err)

		p.PodImdsBlockEnabled = false
		require.Error(t, p.reconcilePodImdsBlock(ctx))
		_, err = cs.NetworkingV1().NetworkPolicies("rack1-system").Get(ctx, imdsBlockPolicyName, am.GetOptions{})
		require.True(t, k8serrors.IsNotFound(err))
	})
}
