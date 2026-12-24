package k8s

import (
	"context"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	policyv1 "k8s.io/api/policy/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func proxyBudgetSelector() map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "envoy",
		"app.kubernetes.io/component":  "proxy",
		"app.kubernetes.io/managed-by": "envoy-gateway",
		routerGatewayOwnerName:         routerGatewayPublic,
		routerGatewayOwnerNamespace:    "ns1",
	}
}

func proxyBudgetLabels() map[string]string {
	return map[string]string{
		"app":                                    "system",
		"name":                                   "router",
		"rack":                                   "test",
		"service":                                "router",
		"system":                                 "convox",
		"type":                                   "service",
		"gateway.networking.k8s.io/gateway-name": routerGatewayPublic,
	}
}

func proxyBudgetDeployment() *apps.Deployment {
	d := syncPDBFixture("envoy-router", 1, map[string]string{AnnotationPdbMinAvailable: "1"})
	d.Labels = proxyBudgetLabels()
	maps.Copy(d.Labels, proxyBudgetSelector())
	d.Spec.Selector = &am.LabelSelector{MatchLabels: proxyBudgetSelector()}

	return d
}

func proxyBudgetGet(t *testing.T, c *DeployController, name string) *policyv1.PodDisruptionBudget {
	t.Helper()

	pdb, err := c.Provider.Cluster.PolicyV1().PodDisruptionBudgets("ns1").Get(context.Background(), name, am.GetOptions{})
	require.NoError(t, err)

	return pdb
}

func TestSyncPDBEnvoyProxyLabels(t *testing.T) {
	c := syncPDBController(t)
	require.NoError(t, c.SyncPDB(proxyBudgetDeployment(), false))

	pdb := proxyBudgetGet(t, c, "envoy-router")
	require.Equal(t, proxyBudgetLabels(), pdb.Labels)
	require.False(t, labels.SelectorFromSet(proxyBudgetSelector()).Matches(labels.Set(pdb.Labels)))

	pods := proxyBudgetSelector()
	pods["type"] = "service"
	require.Equal(t, &am.LabelSelector{MatchLabels: pods}, pdb.Spec.Selector)

	one := intstr.FromInt32(1)
	require.Equal(t, &one, pdb.Spec.MinAvailable)
	require.Nil(t, pdb.Spec.MaxUnavailable)
}

func TestSyncPDBEnvoyProxyExistingBudget(t *testing.T) {
	c := syncPDBController(t)
	d := proxyBudgetDeployment()

	_, err := c.Provider.Cluster.PolicyV1().PodDisruptionBudgets("ns1").Create(context.Background(), &policyv1.PodDisruptionBudget{
		ObjectMeta: am.ObjectMeta{Name: d.Name, Namespace: d.Namespace, Labels: maps.Clone(d.Labels), UID: "before"},
	}, am.CreateOptions{})
	require.NoError(t, err)

	require.NoError(t, c.SyncPDB(d, false))

	pdb := proxyBudgetGet(t, c, "envoy-router")
	require.Equal(t, proxyBudgetLabels(), pdb.Labels)
	require.EqualValues(t, "before", pdb.UID)
}

func TestSyncPDBKeepsUserLabels(t *testing.T) {
	c := syncPDBController(t)
	d := syncPDBFixture("web", 3, nil)
	d.Labels["app.kubernetes.io/name"] = "web"
	d.Labels["app.kubernetes.io/managed-by"] = "helm"
	want := maps.Clone(d.Labels)

	require.NoError(t, c.SyncPDB(d, false))
	require.Equal(t, want, proxyBudgetGet(t, c, "web").Labels)
}

func TestSyncPDBKeepsDeploymentLabels(t *testing.T) {
	c := syncPDBController(t)
	d := proxyBudgetDeployment()
	want := maps.Clone(d.Labels)

	require.NoError(t, c.SyncPDB(d, false))
	require.Equal(t, want, d.Labels)
}
