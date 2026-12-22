package k8s

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes/fake"
)

func TestReconcileNetworkPolicyInterceptor(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(newTenantNamespace("rack1-app-a", "rack1", ""))
	p := &Provider{Cluster: cs, Name: "rack1", Namespace: "rack1-system", NetworkPolicyEnabled: true, IsKedaHttpEnabled: true}

	require.NoError(t, p.reconcileNetworkPolicy(ctx, ""))

	app, err := getIsolationPolicy(t, cs, "rack1-app-a")
	require.NoError(t, err)
	require.Contains(t, app.Spec.Ingress[0].From, interceptorPeer())

	keda, err := getIsolationPolicy(t, cs, "keda")
	require.NoError(t, err)
	require.Equal(t, interceptorLabels(), keda.Spec.PodSelector.MatchLabels)
	require.Equal(t, networkIsolationPolicy("keda", "rack1-system", "rack1", "").Spec.Ingress, keda.Spec.Ingress)

	p.NetworkPolicyEnabled = false
	require.NoError(t, p.reconcileNetworkPolicy(ctx, ""))

	for _, ns := range []string{"rack1-app-a", "keda"} {
		_, err = getIsolationPolicy(t, cs, ns)
		require.True(t, k8serrors.IsNotFound(err))
	}
}

func TestReconcileNetworkPolicyWithoutHttpAddOn(t *testing.T) {
	cs := fake.NewSimpleClientset(newTenantNamespace("rack1-app-a", "rack1", ""))
	p := &Provider{Cluster: cs, Name: "rack1", Namespace: "rack1-system", NetworkPolicyEnabled: true}

	require.NoError(t, p.reconcileNetworkPolicy(context.Background(), ""))

	app, err := getIsolationPolicy(t, cs, "rack1-app-a")
	require.NoError(t, err)
	require.Equal(t, networkIsolationPolicy("rack1-app-a", "rack1-system", "rack1", "").Spec, app.Spec)

	_, err = getIsolationPolicy(t, cs, "keda")
	require.True(t, k8serrors.IsNotFound(err))
}
