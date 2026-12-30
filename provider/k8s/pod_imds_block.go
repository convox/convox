package k8s

import (
	"context"
	"fmt"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/pkg/errors"
	networkingv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	imdsBlockPolicyName           = "convox-imds-block"
	buildImdsBlockPolicyName      = "convox-build-imds-block"
	podImdsBlockReconcileInterval = 2 * time.Minute
)

func imdsBlockNetworkPolicy(namespace string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: am.ObjectMeta{
			Name:      imdsBlockPolicyName,
			Namespace: namespace,
			Labels:    map[string]string{"system": "convox"},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: am.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{{
					IPBlock: &networkingv1.IPBlock{
						CIDR:   "0.0.0.0/0",
						Except: []string{"169.254.169.254/32"},
					},
				}},
			}},
		},
	}
}

func apiImdsBlockNetworkPolicy(namespace string) *networkingv1.NetworkPolicy {
	np := imdsBlockNetworkPolicy(namespace)
	np.Spec.PodSelector = am.LabelSelector{MatchLabels: map[string]string{"system": "convox", "service": "api"}}
	return np
}

func buildImdsBlockNetworkPolicy(namespace, rack string) *networkingv1.NetworkPolicy {
	np := imdsBlockNetworkPolicy(namespace)
	np.Name = buildImdsBlockPolicyName
	np.Labels = map[string]string{"system": "convox", "rack": rack, "type": "build-imds-block"}
	np.Spec.PodSelector = am.LabelSelector{MatchLabels: map[string]string{"service-type": "build"}}
	return np
}

func (p *Provider) reconcilePodImdsBlock(ctx context.Context) error {
	if !p.BuildImdsBlockEnabled {
		if err := p.removeBuildImdsBlockPolicies(ctx); err != nil {
			fmt.Printf("ns=pod_imds_block at=warn kind=reconcile_build rack=%s err=%q\n", p.Name, err)
		}
	}

	if err := p.reconcileApiImdsBlock(ctx); err != nil {
		fmt.Printf("ns=pod_imds_block at=warn kind=reconcile_api rack=%s err=%q\n", p.Name, err)
	}

	nss, err := p.ListNamespacesFromInformer(fmt.Sprintf("system=convox,rack=%s,type=app", p.Name))
	if err != nil {
		return errors.WithStack(err)
	}

	for i := range nss.Items {
		ns := nss.Items[i].Name

		var rerr error
		if p.PodImdsBlockEnabled {
			rerr = p.reconcileImdsBlockPolicy(ctx, ns, nss.Items[i].Labels[SandboxLabel] == "true")
		} else {
			rerr = p.removeImdsBlockPolicy(ctx, ns)
		}

		if rerr != nil {
			fmt.Printf("ns=pod_imds_block at=warn kind=reconcile rack=%s namespace=%s err=%q\n", p.Name, ns, rerr)
		}
	}

	return nil
}

func (p *Provider) reconcileApiImdsBlock(ctx context.Context) error {
	if !p.PodImdsBlockEnabled {
		return p.removeImdsBlockPolicy(ctx, p.Namespace)
	}

	_, err := p.ensureNetworkPolicy(ctx, apiImdsBlockNetworkPolicy(p.Namespace))
	return err
}

// imdsBlockPolicyFor leaves sandbox pods to the sandbox egress policy, which denies 169.254.0.0/16 too.
func (p *Provider) imdsBlockPolicyFor(namespace string, sandbox bool) *networkingv1.NetworkPolicy {
	np := imdsBlockNetworkPolicy(namespace)
	if sandbox && p.NetworkPolicyEnabled {
		np.Spec.PodSelector = nonSandboxPodSelector()
	}
	return np
}

// The VPC CNI policy agent keeps a policy's rules on running pods after its selector stops matching them,
// so a policy that selected sandbox pods while network_policy_enable was off is replaced, not narrowed.
func (p *Provider) reconcileImdsBlockPolicy(ctx context.Context, namespace string, sandbox bool) error {
	if !sandbox || !p.NetworkPolicyEnabled {
		return p.ensureImdsBlockPolicyFor(ctx, namespace, sandbox)
	}

	nps := p.Cluster.NetworkingV1().NetworkPolicies(namespace)

	existing, err := nps.Get(ctx, imdsBlockPolicyName, am.GetOptions{})
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}

	if err == nil && !apiequality.Semantic.DeepEqual(existing.Spec.PodSelector, nonSandboxPodSelector()) {
		if _, serr := nps.Get(ctx, sandboxIngressPolicyName, am.GetOptions{}); serr != nil {
			if k8serrors.IsNotFound(serr) {
				return nil
			}
			return serr
		}
		if derr := nps.Delete(ctx, imdsBlockPolicyName, am.DeleteOptions{}); derr != nil && !k8serrors.IsNotFound(derr) {
			return derr
		}
	}

	return p.ensureImdsBlockPolicyFor(ctx, namespace, true)
}

func (p *Provider) ensureImdsBlockPolicy(ctx context.Context, namespace string) error {
	return p.ensureImdsBlockPolicyFor(ctx, namespace, false)
}

func (p *Provider) ensureImdsBlockPolicyFor(ctx context.Context, namespace string, sandbox bool) error {
	_, err := p.ensureNetworkPolicy(ctx, p.imdsBlockPolicyFor(namespace, sandbox))
	return err
}

func (p *Provider) removeImdsBlockPolicy(ctx context.Context, namespace string) error {
	err := p.Cluster.NetworkingV1().NetworkPolicies(namespace).Delete(ctx, imdsBlockPolicyName, am.DeleteOptions{})
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}

	return nil
}

func (p *Provider) ensureBuildImdsBlockPolicy(ctx context.Context, namespace string) error {
	_, err := p.Cluster.NetworkingV1().NetworkPolicies(namespace).Create(ctx, buildImdsBlockNetworkPolicy(namespace, p.Name), am.CreateOptions{})
	if err != nil && !k8serrors.IsAlreadyExists(err) {
		return err
	}

	return nil
}

func (p *Provider) removeBuildImdsBlockPolicies(ctx context.Context) error {
	nps, err := p.Cluster.NetworkingV1().NetworkPolicies("").List(ctx, am.ListOptions{
		LabelSelector: fmt.Sprintf("system=convox,rack=%s,type=build-imds-block", p.Name),
	})
	if err != nil {
		return err
	}

	for i := range nps.Items {
		np := &nps.Items[i]
		if err := p.Cluster.NetworkingV1().NetworkPolicies(np.Namespace).Delete(ctx, np.Name, am.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
			fmt.Printf("ns=pod_imds_block at=warn kind=reconcile_build rack=%s namespace=%s err=%q\n", p.Name, np.Namespace, err)
		}
	}

	return nil
}

func (p *Provider) syncBuildImdsBlock(namespace string) error {
	if !p.FeatureGates[options.FeatureGateTid] {
		return nil
	}

	if p.PodImdsBlockEnabled {
		return errors.WithStack(p.ensureImdsBlockPolicy(context.TODO(), namespace))
	}

	if err := p.removeImdsBlockPolicy(context.TODO(), namespace); err != nil {
		fmt.Printf("ns=pod_imds_block at=warn kind=build rack=%s namespace=%s err=%q\n", p.Name, namespace, err)
	}

	return nil
}

func (p *Provider) reconcilePodImdsBlockSafe(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("ns=pod_imds_block at=error kind=panic_recovered rack=%s recovered=%v\n", p.Name, r)
		}
	}()

	if err := p.reconcilePodImdsBlock(ctx); err != nil {
		fmt.Printf("ns=pod_imds_block at=warn kind=reconcile rack=%s err=%q\n", p.Name, err)
	}
}

func (p *Provider) runPodImdsBlockReconciler(ctx context.Context) {
	p.reconcilePodImdsBlockSafe(ctx)

	tick := time.NewTicker(podImdsBlockReconcileInterval)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			p.reconcilePodImdsBlockSafe(ctx)
		}
	}
}
