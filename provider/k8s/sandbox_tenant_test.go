package k8s

import (
	"context"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func tenantSandboxProvider(t *testing.T) (*Provider, *fake.Clientset, string) {
	t.Helper()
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
	return tp, kk, ns
}

func TestProcessRun_TenantSandboxNeedsNetworkPolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		enabled bool
		egress  *string
		plain   bool
		err     string
	}{
		"Off":            {err: "sandboxes on this rack need network_policy_enable"},
		"OffWithEgress":  {egress: options.String(sandboxNetworkEgressBlockAll), err: "sandboxes on this rack need network_policy_enable"},
		"OffOrdinaryRun": {plain: true},
		"On":             {enabled: true},
		"OnWithEgress":   {enabled: true, egress: options.String(sandboxNetworkEgressBlockAll)},
	} {
		t.Run(name, func(t *testing.T) {
			p, kk, ns := tenantSandboxProvider(t)
			p.NetworkPolicyEnabled = tc.enabled
			opts := sandboxRunOptions()
			opts.NetworkEgress = tc.egress
			if tc.plain {
				opts.Labels = nil
			}

			_, err := p.ProcessRun(sandboxHostApp, "sbx", opts)

			n, nerr := kk.CoreV1().Namespaces().Get(context.TODO(), ns, am.GetOptions{})
			require.NoError(t, nerr)
			pods, perr := kk.CoreV1().Pods(ns).List(context.TODO(), am.ListOptions{})
			require.NoError(t, perr)

			if tc.err != "" {
				var he *structs.HttpError
				require.ErrorAs(t, err, &he)
				assert.Equal(t, 400, he.Code())
				assert.EqualError(t, err, tc.err)
				assert.Empty(t, n.Labels[SandboxLabel])
				assert.Empty(t, pods.Items)
				return
			}
			require.NoError(t, err)
			require.Len(t, pods.Items, 1)
		})
	}
}

func TestProcessRun_SandboxWithoutTenantRunsWithoutNetworkPolicy(t *testing.T) {
	p, kk := sandboxHostProvider(t)
	require.False(t, p.NetworkPolicyEnabled)

	pod := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", sandboxRunOptions())
	assert.Equal(t, "true", pod.Labels[SandboxLabel])
}

func TestSandboxDNSRules_ReachBothResolverServices(t *testing.T) {
	services := map[string]map[string]string{
		"resolver":       {"system": "convox", "service": "resolver"},
		"resolver-cloud": {"app": "system", "name": "resolver", "service": "resolver-cloud"},
	}
	restricted := sandboxNetworkPolicy("rack1-sandboxes", "rack1-system", "sbx-1", &SandboxNetworkEgress{Allow: []networkingv1.IPBlock{{CIDR: "203.0.113.0/24"}}})

	for name, np := range map[string]*networkingv1.NetworkPolicy{
		"shared":     sandboxEgressPolicy("rack1-sandboxes", "rack1-system"),
		"restricted": restricted,
	} {
		t.Run(name, func(t *testing.T) {
			require.GreaterOrEqual(t, len(np.Spec.Egress), 2)
			rule := np.Spec.Egress[1]
			require.Len(t, rule.Ports, 1)
			assert.Equal(t, ac.ProtocolUDP, *rule.Ports[0].Protocol)
			assert.Equal(t, int32(5454), rule.Ports[0].Port.IntVal)

			selectors := []map[string]string{}
			for _, peer := range rule.To {
				assert.Equal(t, map[string]string{"kubernetes.io/metadata.name": "rack1-system"}, peer.NamespaceSelector.MatchLabels)
				selectors = append(selectors, peer.PodSelector.MatchLabels)
			}
			assert.Equal(t, []map[string]string{services["resolver"], services["resolver-cloud"]}, selectors)
		})
	}
}

func TestReconcileNetworkPolicy_TenantSandboxNamespace(t *testing.T) {
	ns := newTenantNamespace("rack1-ab12-sandboxes", "rack1", "ab12")
	ns.Labels[SandboxLabel] = "true"
	kk := fake.NewSimpleClientset(ns)
	p := &Provider{Cluster: kk, Name: "rack1", Namespace: "rack1-system", NetworkPolicyEnabled: true}

	require.NoError(t, p.reconcileNetworkPolicy(context.Background(), ""))

	sandbox := map[string]string{SandboxLabel: "true"}
	for name, selects := range map[string]bool{
		sandboxIngressPolicyName:   true,
		sandboxEgressPolicyName:    true,
		networkIsolationPolicyName: false,
	} {
		np, err := getPolicy(t, kk, ns.Name, name)
		require.NoError(t, err, name)
		assert.Equal(t, selects, policySelects(t, np, sandbox), name)
	}
}
