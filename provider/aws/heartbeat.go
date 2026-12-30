package aws

import (
	"context"

	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (p *Provider) Heartbeat() (map[string]interface{}, error) {
	ns, err := p.Cluster.CoreV1().Nodes().List(context.TODO(), am.ListOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	instanceType := ""
	if len(ns.Items) > 0 {
		instanceType = ns.Items[0].Labels[ac.LabelInstanceTypeStable]
	}

	onDemandCnt, spotCnt := getInstanceTypeWiseCnt(ns.Items)

	hs := map[string]interface{}{
		"instance_type":            instanceType,
		"region":                   p.Region,
		"on_demand_instance_count": onDemandCnt,
		"spot_instance_count":      spotCnt,
	}

	return hs, nil
}

func getInstanceTypeWiseCnt(nodes []ac.Node) (int, int) {
	spotCnt := 0
	onDemandCnt := 0

	for i := range nodes {
		switch nodes[i].Annotations["eks.amazonaws.com/capacityType"] {
		case "ON_DEMAND":
			onDemandCnt++
		case "SPOT":
			spotCnt++
		}
	}
	return onDemandCnt, spotCnt
}
