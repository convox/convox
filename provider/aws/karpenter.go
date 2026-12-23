package aws

import (
	"fmt"

	k8s "github.com/convox/convox/provider/k8s"
	"github.com/pkg/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (p *Provider) KarpenterCleanup() error {
	ctx := p.Context()

	nodes, err := p.Cluster.CoreV1().Nodes().List(ctx, am.ListOptions{
		LabelSelector: k8s.KarpenterNodePoolLabel,
	})
	if err != nil {
		return errors.WithStack(fmt.Errorf("failed to list karpenter nodes: %s", err))
	}

	if len(nodes.Items) == 0 {
		return nil
	}

	// Terminate EC2 instances individually — batch TerminateInstances fails
	// atomically if any instance is already gone (InvalidInstanceID.NotFound).
	// Per-instance calls let us skip terminated instances and still clean up the rest.
	for i := range nodes.Items {
		if err := p.TerminateNodeInstance(&nodes.Items[i]); err != nil {
			return err
		}
	}

	// Now cordon, drain, and delete k8s node objects.
	// EC2 instances are already terminating, so pods will be evicted naturally,
	// but we drain explicitly to respect PDBs and ensure graceful shutdown.
	if err := p.Provider.KarpenterCleanup(); err != nil {
		return err
	}

	return nil
}
