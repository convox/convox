package aws

import (
	"testing"

	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestHeartbeat(t *testing.T) {
	node := func(name, instance, capacity string) *ac.Node {
		return &ac.Node{ObjectMeta: am.ObjectMeta{
			Name:        name,
			Labels:      map[string]string{"node.kubernetes.io/instance-type": instance},
			Annotations: map[string]string{"eks.amazonaws.com/capacityType": capacity},
		}}
	}

	heartbeat := func(nodes ...runtime.Object) map[string]interface{} {
		p := &Provider{Provider: &k8s.Provider{Cluster: fake.NewSimpleClientset(nodes...)}, Region: "us-test-1"}
		hs, err := p.Heartbeat()
		require.NoError(t, err)
		return hs
	}

	require.Equal(t, map[string]interface{}{
		"instance_type":            "t3.small",
		"region":                   "us-test-1",
		"on_demand_instance_count": 2,
		"spot_instance_count":      1,
	}, heartbeat(node("a", "t3.small", "ON_DEMAND"), node("b", "c5.large", "SPOT"), node("c", "t3.small", "ON_DEMAND")))

	require.Equal(t, map[string]interface{}{
		"instance_type":            "",
		"region":                   "us-test-1",
		"on_demand_instance_count": 0,
		"spot_instance_count":      0,
	}, heartbeat())
}
