package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

var nodeCostNow = time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)

func nodeCostNode(name, instanceType string, labels map[string]string) *v1.Node {
	l := map[string]string{"node.kubernetes.io/instance-type": instanceType}
	for k, v := range labels {
		l[k] = v
	}
	return &v1.Node{
		ObjectMeta: am.ObjectMeta{Name: name, Labels: l},
		Status: v1.NodeStatus{Allocatable: v1.ResourceList{
			v1.ResourceCPU:    resource.MustParse("2"),
			v1.ResourceMemory: resource.MustParse("8Gi"),
		}},
	}
}

func nodeCostPod(ns, name, node, cpu string) *v1.Pod {
	return &v1.Pod{
		ObjectMeta: am.ObjectMeta{Namespace: ns, Name: name},
		Spec: v1.PodSpec{NodeName: node, Containers: []v1.Container{{
			Name:      "main",
			Resources: v1.ResourceRequirements{Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse(cpu)}},
		}}},
		Status: v1.PodStatus{Phase: v1.PodRunning},
	}
}

func nodeCostProvider(objs ...runtime.Object) (*Provider, *fake.Clientset) {
	kk := fake.NewSimpleClientset(objs...)
	return &Provider{Cluster: kk, Name: "rack1", Namespace: "ns1", Provider: "test"}, kk
}

func seedNodeCost(t *testing.T, kk *fake.Clientset, state nodeCostState, history nodeCostHistory) {
	t.Helper()
	cm := &v1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: nodeCostConfigMap, Namespace: "ns1"}, Data: nodeCostData(t, state, history)}
	_, err := kk.CoreV1().ConfigMaps("ns1").Create(context.TODO(), cm, am.CreateOptions{})
	require.NoError(t, err)
}

func nodeCostData(t *testing.T, state nodeCostState, history nodeCostHistory) map[string]string {
	t.Helper()
	sj, err := json.Marshal(state)
	require.NoError(t, err)
	data := map[string]string{nodeCostStateKey: string(sj)}
	if history != nil {
		hj, err := json.Marshal(history)
		require.NoError(t, err)
		data[costHistoryDataKey] = string(hj)
	}
	return data
}

func readNodeCost(t *testing.T, kk *fake.Clientset) (nodeCostState, nodeCostHistory, *v1.ConfigMap) {
	t.Helper()
	cm, err := kk.CoreV1().ConfigMaps("ns1").Get(context.TODO(), nodeCostConfigMap, am.GetOptions{})
	require.NoError(t, err)
	var state nodeCostState
	require.NoError(t, json.Unmarshal([]byte(cm.Data[nodeCostStateKey]), &state))
	history, err := parseNodeCostHistory(cm.Data[costHistoryDataKey])
	require.NoError(t, err)
	return state, history, cm
}

func countUpdates(kk *fake.Clientset) int {
	n := 0
	for _, a := range kk.Actions() {
		if a.GetVerb() == "update" && a.GetResource().Resource == "configmaps" {
			n++
		}
	}
	return n
}

func workloadNode() *v1.Node {
	return nodeCostNode("n1", "m5.large", map[string]string{NodePoolLabel: "workload"})
}

func TestNodeCostTickSplit(t *testing.T) {
	p, _ := nodeCostProvider()
	apps := map[string]bool{"rack1-app1": true}

	n1 := nodeCostNode("n1", "m5.large", map[string]string{NodePoolLabel: "batch"})
	n2 := nodeCostNode("n2", "m5.large", map[string]string{NodePoolLabel: "full"})
	pending := nodeCostPod("rack1-app1", "pending", "n1", "1")
	pending.Status.Phase = v1.PodPending

	n3 := nodeCostNode("n3", "m5.large", map[string]string{NodePoolLabel: "appsover"})
	mem := nodeCostPod("rack1-app1", "mem", "n3", "100m")
	mem.Spec.Containers[0].Resources.Requests[v1.ResourceMemory] = resource.MustParse("7Gi")

	pods := []v1.Pod{
		*nodeCostPod("rack1-app1", "web", "n1", "500m"),
		*nodeCostPod("kube-system", "fluentd", "n1", "100m"),
		*pending,
		*nodeCostPod("rack1-app1", "big", "n2", "1500m"),
		*nodeCostPod("other", "big", "n2", "1500m"),
		*nodeCostPod("rack1-app1", "cpu", "n3", "1800m"),
		*mem,
	}

	tick, warnings := p.nodeCostTick([]v1.Node{*n1, *n2, *n3}, pods, apps, 1)
	require.Zero(t, warnings)

	batch := tick["batch"]
	assert.InDelta(t, 0.096, batch.SpendUsd, 1e-9)
	assert.InDelta(t, 0.024, batch.AppsUsd, 1e-9)
	assert.InDelta(t, 0.0048, batch.OtherUsd, 1e-9)
	assert.InDelta(t, 0.0672, batch.IdleUsd, 1e-9)
	assert.InDelta(t, 1, batch.NodeHours, 1e-9)

	full := tick["full"]
	assert.InDelta(t, 0.072, full.AppsUsd, 1e-9)
	assert.InDelta(t, 0.024, full.OtherUsd, 1e-9)
	assert.Zero(t, full.IdleUsd)

	over := tick["appsover"]
	assert.InDelta(t, 0.096, over.AppsUsd, 1e-9)
	assert.Zero(t, over.OtherUsd)
	assert.Zero(t, over.IdleUsd)

	for _, pool := range tick {
		assert.GreaterOrEqual(t, pool.OtherUsd, 0.0)
		assert.GreaterOrEqual(t, pool.IdleUsd, 0.0)
		assert.InDelta(t, pool.SpendUsd, pool.AppsUsd+pool.OtherUsd+pool.IdleUsd, 1e-12)
	}
}

func TestNodeCostTickUnpriced(t *testing.T) {
	p, _ := nodeCostProvider()

	unknown := nodeCostNode("n1", "zz.unknown", map[string]string{NodePoolLabel: "gpu"})
	unlabeled := nodeCostNode("n2", "", map[string]string{NodePoolLabel: "gpu"})

	tick, warnings := p.nodeCostTick([]v1.Node{*unknown, *unlabeled}, nil, nil, 1)

	require.Equal(t, 2, warnings)
	assert.Zero(t, tick["gpu"].SpendUsd)
	assert.InDelta(t, 2, tick["gpu"].NodeHours, 1e-9)
	assert.Equal(t, 2, tick["gpu"].Nodes)
}

func TestNodeCostTickSnapshots(t *testing.T) {
	p, _ := nodeCostProvider()

	nodes := []v1.Node{
		*nodeCostNode("a1", "m5.large", map[string]string{NodePoolLabel: "same", "convox.io/label": "batch", "karpenter.sh/capacity-type": "spot"}),
		*nodeCostNode("a2", "m5.large", map[string]string{NodePoolLabel: "same", "convox.io/label": "batch", "karpenter.sh/capacity-type": "spot"}),
		*nodeCostNode("b1", "m5.large", map[string]string{NodePoolLabel: "mixed", "convox.io/label": "x", "karpenter.sh/capacity-type": "spot"}),
		*nodeCostNode("b2", "m5.xlarge", map[string]string{NodePoolLabel: "mixed", "convox.io/label": "y", "karpenter.sh/capacity-type": "on-demand"}),
		*nodeCostNode("c1", "m5.large", map[string]string{NodePoolLabel: "plain"}),
	}

	tick, _ := p.nodeCostTick(nodes, nil, nil, 1)

	assert.Equal(t, nodeCostPool{Nodes: 2, Label: "batch", InstanceType: "m5.large", CapacityType: "spot"}, withoutAmounts(tick["same"]))
	assert.Equal(t, nodeCostPool{Nodes: 2, InstanceType: "mixed", CapacityType: "mixed"}, withoutAmounts(tick["mixed"]))
	assert.Equal(t, nodeCostPool{Nodes: 1, InstanceType: "m5.large", CapacityType: structs.CapacityTypeUnknown}, withoutAmounts(tick["plain"]))
}

func withoutAmounts(p *nodeCostPool) nodeCostPool {
	out := *p
	out.nodeCostAmounts = nodeCostAmounts{}
	return out
}

func TestNodePoolKey(t *testing.T) {
	tests := []struct {
		labels map[string]string
		key    string
	}{
		{map[string]string{NodePoolLabel: "gpu-pool", "eks.amazonaws.com/nodegroup": "rack1-us-east-1a-0abc"}, "gpu-pool"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-us-east-1a-00123456789abcdef"}, "default"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-us-east-1bm-10123456789abcdef"}, "default"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-us-east-1c-20123456789abcdef"}, "default"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-additional-3-0123456789abcdef"}, "additional-3"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-build-additional-1-0123456789abcdef"}, "build-additional-1"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "rack1-build-us-east-1a-00123456789abcdef"}, "build"},
		{map[string]string{"eks.amazonaws.com/nodegroup": "eksctl-spot-workers"}, "eksctl-spot-workers"},
		{map[string]string{"kubernetes.azure.com/agentpool": "nptemp101"}, "np101"},
		{map[string]string{"kubernetes.azure.com/agentpool": "np101"}, "np101"},
		{map[string]string{"kubernetes.azure.com/agentpool": "bptemp2"}, "bp2"},
		{map[string]string{"kubernetes.azure.com/agentpool": "defaulttemp"}, "default"},
		{map[string]string{"agentpool": "default"}, "default"},
		{map[string]string{"cloud.google.com/gke-nodepool": "rack1-nodes-n1-standard-2"}, "default"},
		{map[string]string{"cloud.google.com/gke-nodepool": "rack1-np2"}, "np2"},
		{map[string]string{"cloud.google.com/gke-nodepool": "default-pool"}, "default-pool"},
		{map[string]string{}, "_unknown"},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.key, nodePoolKey("rack1", &v1.Node{ObjectMeta: am.ObjectMeta{Labels: tt.labels}}), "%v", tt.labels)
	}

	rack := "my-build-additional-x"
	assert.Equal(t, "default", nodePoolKey(rack, &v1.Node{ObjectMeta: am.ObjectMeta{Labels: map[string]string{"eks.amazonaws.com/nodegroup": rack + "-us-east-1a-00123456789abcdef"}}}))
	assert.Equal(t, "build", nodePoolKey(rack, &v1.Node{ObjectMeta: am.ObjectMeta{Labels: map[string]string{"eks.amazonaws.com/nodegroup": rack + "-build-us-east-1a-00123456789abcdef"}}}))
}

func TestAccumulateNodeCostBaseline(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, _, cm := readNodeCost(t, kk)
	assert.Equal(t, map[string]string{"system": "convox", "rack": "rack1", "type": "node-cost"}, cm.Labels)
	assert.True(t, state.AsOf.Equal(nodeCostNow))
	assert.True(t, state.MonthStart.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)))
	assert.Empty(t, state.Pools)
	assert.NotContains(t, cm.Data, costHistoryDataKey)
}

func TestAccumulateNodeCostSamplesNodes(t *testing.T) {
	young := workloadNode()
	young.CreationTimestamp = am.NewTime(nodeCostNow.Add(-time.Minute))
	young.Labels["convox.io/label"] = "batch"

	p, kk := nodeCostProvider(young, nodeCostPod("rack1-app1", "web", "n1", "500m"))
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute)}, nil)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, map[string]bool{"rack1-app1": true}))

	state, history, _ := readNodeCost(t, kk)
	pool := state.Pools["workload"]
	require.NotNil(t, pool)
	assert.InDelta(t, 0.016, pool.SpendUsd, 1e-9)
	assert.InDelta(t, 0.004, pool.AppsUsd, 1e-9)
	assert.InDelta(t, 0.012, pool.IdleUsd, 1e-9)
	assert.InDelta(t, 1.0/6, pool.NodeHours, 1e-9)
	assert.Equal(t, 1, pool.Nodes)
	assert.Equal(t, "batch", pool.Label)
	assert.True(t, state.AsOf.Equal(nodeCostNow))
	assert.InDelta(t, 0.016, history["2026-04-15"]["workload"].SpendUsd, 1e-6)
	assert.InDelta(t, 0.166667, history["2026-04-15"]["workload"].NodeHours, 1e-6)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow.Add(3*time.Hour), nil))

	state, _, _ = readNodeCost(t, kk)
	assert.InDelta(t, 0.016+0.096, state.Pools["workload"].SpendUsd, 1e-9)
}

func TestAccumulateNodeCostSkipsStaleTick(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	seed := nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(time.Minute)}
	seedNodeCost(t, kk, seed, nil)
	kk.ClearActions()

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	assert.Zero(t, countUpdates(kk))
	state, _, _ := readNodeCost(t, kk)
	assert.True(t, state.AsOf.Equal(seed.AsOf))
}

func TestAccumulateNodeCostPoolScalesToZero(t *testing.T) {
	p, kk := nodeCostProvider()
	seedNodeCost(t, kk, nodeCostState{
		MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		AsOf:       nodeCostNow.Add(-10 * time.Minute),
		Pools: map[string]*nodeCostPool{"batch": {
			nodeCostAmounts: nodeCostAmounts{SpendUsd: 3, NodeHours: 30},
			Nodes:           2,
			Label:           "batch",
			InstanceType:    "m5.large",
			CapacityType:    "on-demand",
		}},
	}, nil)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, _, _ := readNodeCost(t, kk)
	assert.Equal(t, &nodeCostPool{
		nodeCostAmounts: nodeCostAmounts{SpendUsd: 3, NodeHours: 30},
		Label:           "batch",
		InstanceType:    "m5.large",
		CapacityType:    "on-demand",
	}, state.Pools["batch"])
}

func TestAccumulateNodeCostInstanceTypeFollowsNodes(t *testing.T) {
	p, kk := nodeCostProvider(nodeCostNode("n1", "m5.xlarge", map[string]string{NodePoolLabel: "workload"}))
	seedNodeCost(t, kk, nodeCostState{
		MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		AsOf:       nodeCostNow.Add(-10 * time.Minute),
		Pools:      map[string]*nodeCostPool{"workload": {Nodes: 1, InstanceType: "m5.large", CapacityType: structs.CapacityTypeUnknown}},
	}, nil)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, _, _ := readNodeCost(t, kk)
	assert.Equal(t, "m5.xlarge", state.Pools["workload"].InstanceType)
}

func TestAccumulateNodeCostUnpricedKeepsHours(t *testing.T) {
	p, kk := nodeCostProvider(nodeCostNode("n1", "zz.unknown", map[string]string{NodePoolLabel: "gpu"}))
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-time.Hour)}, nil)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, history, _ := readNodeCost(t, kk)
	assert.Equal(t, 1, state.WarningCount)
	assert.Zero(t, state.Pools["gpu"].SpendUsd)
	assert.InDelta(t, 1, history["2026-04-15"]["gpu"].NodeHours, 1e-9)
}

func concurrentNodeCost(t *testing.T, asOf time.Time) *v1.ConfigMap {
	return &v1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: nodeCostConfigMap, Namespace: "ns1"},
		Data: nodeCostData(t, nodeCostState{
			MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
			AsOf:       asOf,
			Pools:      map[string]*nodeCostPool{"workload": {nodeCostAmounts: nodeCostAmounts{SpendUsd: 1}, Nodes: 1}},
		}, nodeCostHistory{"2026-04-15": {"workload": {SpendUsd: 1}}}),
	}
}

func conflictOnFirstUpdate(t *testing.T, kk *fake.Clientset, copyAsOf time.Time) *int {
	updates := 0
	kk.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		updates++
		if updates > 1 {
			return false, nil, nil
		}
		require.NoError(t, kk.Tracker().Update(v1.SchemeGroupVersion.WithResource("configmaps"), concurrentNodeCost(t, copyAsOf), "ns1"))
		return true, nil, ae.NewConflict(schema.GroupResource{Resource: "configmaps"}, nodeCostConfigMap, errors.New("conflict"))
	})
	return &updates
}

func TestAccumulateNodeCostRetryRecomputes(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute)}, nodeCostHistory{})
	updates := conflictOnFirstUpdate(t, kk, nodeCostNow.Add(-4*time.Minute))

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, history, cm := readNodeCost(t, kk)
	assert.Equal(t, 2, *updates)
	assert.Contains(t, cm.Data, nodeCostStateKey)
	assert.Contains(t, cm.Data, costHistoryDataKey)
	assert.True(t, state.AsOf.Equal(nodeCostNow))
	assert.InDelta(t, 1+0.096*4/60, state.Pools["workload"].SpendUsd, 1e-9)
	assert.InDelta(t, 1+0.096*4/60, history["2026-04-15"]["workload"].SpendUsd, 1e-6)
}

func TestAccumulateNodeCostRetryAfterNewerTick(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute)}, nodeCostHistory{})
	updates := conflictOnFirstUpdate(t, kk, nodeCostNow)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, _, _ := readNodeCost(t, kk)
	assert.Equal(t, 1, *updates)
	assert.InDelta(t, 1, state.Pools["workload"].SpendUsd, 1e-9)
}

func TestAccumulateNodeCostCreateRace(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute)}, nodeCostHistory{"2026-04-14": {"workload": {SpendUsd: 2}}})

	gets := 0
	kk.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		gets++
		if gets > 1 {
			return false, nil, nil
		}
		return true, nil, ae.NewNotFound(schema.GroupResource{Resource: "configmaps"}, nodeCostConfigMap)
	})

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, history, _ := readNodeCost(t, kk)
	assert.InDelta(t, 0.016, state.Pools["workload"].SpendUsd, 1e-9)
	assert.InDelta(t, 2, history["2026-04-14"]["workload"].SpendUsd, 1e-9)
	assert.InDelta(t, 0.016, history["2026-04-15"]["workload"].SpendUsd, 1e-6)
}

func TestAccumulateNodeCostUnparseableState(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	_, err := kk.CoreV1().ConfigMaps("ns1").Create(context.TODO(), &v1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: nodeCostConfigMap, Namespace: "ns1"},
		Data:       map[string]string{nodeCostStateKey: "{", costHistoryDataKey: `{"2026-04-14":{"workload":{"spend-usd":2}}}`},
	}, am.CreateOptions{})
	require.NoError(t, err)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, history, _ := readNodeCost(t, kk)
	assert.True(t, state.AsOf.Equal(nodeCostNow))
	assert.Empty(t, state.Pools)
	assert.Equal(t, nodeCostHistory{"2026-04-14": {"workload": {SpendUsd: 2}}}, history)
}

func TestAccumulateNodeCostUnparseableHistory(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	data := nodeCostData(t, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute)}, nil)
	data[costHistoryDataKey] = "["
	_, err := kk.CoreV1().ConfigMaps("ns1").Create(context.TODO(), &v1.ConfigMap{ObjectMeta: am.ObjectMeta{Name: nodeCostConfigMap, Namespace: "ns1"}, Data: data}, am.CreateOptions{})
	require.NoError(t, err)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	_, history, _ := readNodeCost(t, kk)
	require.Len(t, history, 1)
	assert.InDelta(t, 0.016, history["2026-04-15"]["workload"].SpendUsd, 1e-6)
}

func TestAccumulateNodeCostMonthRollover(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	now := time.Date(2026, 4, 1, 0, 5, 0, 0, time.UTC)
	seedNodeCost(t, kk, nodeCostState{
		MonthStart: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		AsOf:       now.Add(-10 * time.Minute),
		Pools:      map[string]*nodeCostPool{"workload": {nodeCostAmounts: nodeCostAmounts{SpendUsd: 50}, Nodes: 1}},
	}, nodeCostHistory{"2026-03-31": {"workload": {SpendUsd: 2}}})

	require.NoError(t, p.accumulateNodeCost(context.Background(), now, nil))

	state, history, _ := readNodeCost(t, kk)
	assert.True(t, state.MonthStart.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)))
	assert.True(t, state.AsOf.Equal(now))
	assert.Empty(t, state.Pools)
	assert.Equal(t, nodeCostHistory{"2026-03-31": {"workload": {SpendUsd: 2}}}, history)
}

func TestAccumulateNodeCostMidnightSplit(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	now := time.Date(2026, 4, 15, 0, 5, 0, 0, time.UTC)
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: now.Add(-10 * time.Minute)}, nil)

	require.NoError(t, p.accumulateNodeCost(context.Background(), now, nil))

	_, history, _ := readNodeCost(t, kk)
	assert.InDelta(t, 0.008, history["2026-04-14"]["workload"].SpendUsd, 1e-6)
	assert.InDelta(t, 0.008, history["2026-04-15"]["workload"].SpendUsd, 1e-6)
	assert.InDelta(t, 1.0/12, history["2026-04-14"]["workload"].NodeHours, 1e-6)
}

func TestAccumulateNodeCostTrimsHistoryWithState(t *testing.T) {
	t.Setenv("COST_TRACKING_HISTORY_DAYS", "400")
	p, kk := nodeCostProvider(workloadNode())

	pools := map[string]*nodeCostPool{}
	day := map[string]nodeCostAmounts{}
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("pool-%02d-%s", i, strings.Repeat("x", 20))
		pools[name] = &nodeCostPool{nodeCostAmounts: nodeCostAmounts{SpendUsd: 123.456789, AppsUsd: 23.456789, OtherUsd: 1.234567, IdleUsd: 98.765433, NodeHours: 1234.5}, Label: "label"}
		day[name] = pools[name].nodeCostAmounts
	}
	history := nodeCostHistory{}
	for d := 1; d <= 300; d++ {
		history[nodeCostNow.AddDate(0, 0, -d).Format(costHistoryDayLayout)] = day
	}
	oldest := nodeCostNow.AddDate(0, 0, -300).Format(costHistoryDayLayout)
	seedNodeCost(t, kk, nodeCostState{MonthStart: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), AsOf: nodeCostNow.Add(-10 * time.Minute), Pools: pools}, history)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	_, got, cm := readNodeCost(t, kk)
	assert.LessOrEqual(t, len(cm.Data[nodeCostStateKey])+len(cm.Data[costHistoryDataKey]), costHistoryMaxBytes)
	assert.NotContains(t, got, oldest)
	assert.Contains(t, got, "2026-04-15")
}

func TestAccumulateBudgetTickNodeCostTid(t *testing.T) {
	t.Setenv("COST_TRACKING_ENABLE", "true")

	p, kk := nodeCostProvider(workloadNode())
	p.FeatureGates = map[string]bool{options.FeatureGateTid: true}
	require.NoError(t, p.accumulateBudgetTick(context.Background()))
	_, err := kk.CoreV1().ConfigMaps("ns1").Get(context.TODO(), nodeCostConfigMap, am.GetOptions{})
	assert.True(t, ae.IsNotFound(err), "got %v", err)

	p, kk = nodeCostProvider(workloadNode())
	require.NoError(t, p.accumulateBudgetTick(context.Background()))
	_, err = kk.CoreV1().ConfigMaps("ns1").Get(context.TODO(), nodeCostConfigMap, am.GetOptions{})
	assert.NoError(t, err)
}

func TestAccumulateBudgetTickCountsAppNamespaces(t *testing.T) {
	t.Setenv("COST_TRACKING_ENABLE", "true")
	ns := &v1.Namespace{ObjectMeta: am.ObjectMeta{Name: "rack1-app1", Labels: map[string]string{"system": "convox", "rack": "rack1", "type": "app", "app": "app1"}}}
	p, kk := nodeCostProvider(ns, workloadNode(), nodeCostPod("rack1-app1", "web", "n1", "500m"), nodeCostPod("kube-system", "fluentd", "n1", "100m"))
	now := time.Now().UTC()
	seedNodeCost(t, kk, nodeCostState{MonthStart: startOfMonth(now), AsOf: now.Add(-10 * time.Minute)}, nil)

	require.NoError(t, p.accumulateBudgetTick(context.Background()))

	state, _, _ := readNodeCost(t, kk)
	pool := state.Pools["workload"]
	require.NotNil(t, pool)
	require.Greater(t, pool.SpendUsd, 0.0)
	assert.InDelta(t, pool.SpendUsd*0.25, pool.AppsUsd, 1e-9)
	assert.InDelta(t, pool.SpendUsd*0.05, pool.OtherUsd, 1e-9)
}

func TestAccumulateNodeCostDropsNullPool(t *testing.T) {
	p, kk := nodeCostProvider(workloadNode())
	_, err := kk.CoreV1().ConfigMaps("ns1").Create(context.TODO(), &v1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: nodeCostConfigMap, Namespace: "ns1"},
		Data:       map[string]string{nodeCostStateKey: `{"month-start":"2026-04-01T00:00:00Z","as-of":"2026-04-15T11:50:00Z","pools":{"gone":null}}`},
	}, am.CreateOptions{})
	require.NoError(t, err)

	require.NoError(t, p.accumulateNodeCost(context.Background(), nodeCostNow, nil))

	state, _, _ := readNodeCost(t, kk)
	assert.True(t, state.AsOf.Equal(nodeCostNow))
	assert.NotContains(t, state.Pools, "gone")
	assert.Contains(t, state.Pools, "workload")
}

func TestSystemCostMonthToDate(t *testing.T) {
	p, kk := nodeCostProvider()
	seedNodeCost(t, kk, nodeCostState{
		MonthStart:   time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		AsOf:         nodeCostNow,
		WarningCount: 2,
		Pools: map[string]*nodeCostPool{
			"a": {nodeCostAmounts: nodeCostAmounts{SpendUsd: 2, AppsUsd: 1, IdleUsd: 1, NodeHours: 20}, Nodes: 1, Label: "l", InstanceType: "m5.large", CapacityType: "spot"},
			"b": {nodeCostAmounts: nodeCostAmounts{SpendUsd: 5, NodeHours: 50}, Nodes: 0, InstanceType: "mixed", CapacityType: "on-demand"},
		},
	}, nil)

	cost, err := p.SystemCost(structs.SystemCostOptions{})
	require.NoError(t, err)

	assert.InDelta(t, 7, cost.SpendUsd, 1e-9)
	assert.Equal(t, 2, cost.WarningCount)
	assert.False(t, cost.TrackingEnabled)
	assert.Empty(t, cost.RangeStart)
	assert.Equal(t, []structs.NodePoolCostLine{
		{Pool: "b", InstanceType: "mixed", CapacityType: "on-demand", NodeHours: 50, SpendUsd: 5},
		{Pool: "a", Label: "l", InstanceType: "m5.large", CapacityType: "spot", Nodes: 1, NodeHours: 20, SpendUsd: 2, AppsUsd: 1, IdleUsd: 1},
	}, cost.Pools)
}

func TestSystemCostRange(t *testing.T) {
	t.Setenv("COST_TRACKING_ENABLE", "true")
	p, kk := nodeCostProvider()

	today := time.Now().UTC()
	d0 := today.AddDate(0, 0, -2).Format(costHistoryDayLayout)
	d1 := today.AddDate(0, 0, -1).Format(costHistoryDayLayout)
	d2 := today.Format(costHistoryDayLayout)

	seedNodeCost(t, kk, nodeCostState{
		MonthStart: startOfMonth(today),
		AsOf:       today,
		Pools:      map[string]*nodeCostPool{"a": {Nodes: 3, Label: "l", InstanceType: "m5.large", CapacityType: "on-demand"}},
	}, nodeCostHistory{
		d0: {"a": {SpendUsd: 100}},
		d1: {"a": {SpendUsd: 1.1, AppsUsd: 1, IdleUsd: 0.1, NodeHours: 10}, "gone": {SpendUsd: 2, NodeHours: 4}},
		d2: {"a": {SpendUsd: 1.2, AppsUsd: 1, IdleUsd: 0.2, NodeHours: 10}},
	})

	cost, err := p.SystemCost(structs.SystemCostOptions{Start: &d1, End: &d2})
	require.NoError(t, err)

	assert.Equal(t, d1, cost.RangeStart)
	assert.Equal(t, d2, cost.RangeEnd)
	assert.Equal(t, d0, cost.HistoryStart)
	assert.True(t, cost.TrackingEnabled)
	assert.InDelta(t, 4.3, cost.SpendUsd, 1e-9)
	assert.Equal(t, []structs.NodePoolCostLine{
		{Pool: "a", Label: "l", InstanceType: "m5.large", CapacityType: "on-demand", Nodes: 3, NodeHours: 20, SpendUsd: 2.3, AppsUsd: 2, IdleUsd: 0.3},
		{Pool: "gone", NodeHours: 4, SpendUsd: 2},
	}, cost.Pools)
}

func TestSystemCostEmpty(t *testing.T) {
	p, _ := nodeCostProvider()

	cost, err := p.SystemCost(structs.SystemCostOptions{})
	require.NoError(t, err)

	assert.NotNil(t, cost.Pools)
	assert.Empty(t, cost.Pools)
	assert.True(t, cost.MonthStart.Equal(startOfMonth(time.Now().UTC())))
}

func TestSystemCostBadInput(t *testing.T) {
	p, _ := nodeCostProvider()
	bad, early, late := "04/01/2026", "2026-04-01", "2026-04-02"

	_, err := p.SystemCost(structs.SystemCostOptions{Start: &bad})
	assert.EqualError(t, err, "start must be YYYY-MM-DD")

	_, err = p.SystemCost(structs.SystemCostOptions{End: &bad})
	assert.EqualError(t, err, "end must be YYYY-MM-DD")

	_, err = p.SystemCost(structs.SystemCostOptions{Start: &late, End: &early})
	assert.EqualError(t, err, "start must not be after end")
}
