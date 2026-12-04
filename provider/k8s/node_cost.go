package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/convox/convox/pkg/billing"
	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/structs"
	"github.com/pkg/errors"
	v1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	nodeCostConfigMap   = "convox-node-cost"
	nodeCostStateKey    = "state.json"
	nodeCostDefaultPool = "default"
	nodeCostUnknownPool = "_unknown"
	nodeCostMixed       = "mixed"
)

type nodeCostAmounts struct {
	SpendUsd  float64 `json:"spend-usd"`
	AppsUsd   float64 `json:"apps-usd"`
	OtherUsd  float64 `json:"other-usd"`
	IdleUsd   float64 `json:"idle-usd"`
	NodeHours float64 `json:"node-hours"`
}

func (a *nodeCostAmounts) add(b nodeCostAmounts, share float64) {
	a.SpendUsd += b.SpendUsd * share
	a.AppsUsd += b.AppsUsd * share
	a.OtherUsd += b.OtherUsd * share
	a.IdleUsd += b.IdleUsd * share
	a.NodeHours += b.NodeHours * share
}

func (a nodeCostAmounts) rounded() nodeCostAmounts {
	return nodeCostAmounts{
		SpendUsd:  roundUsd(a.SpendUsd),
		AppsUsd:   roundUsd(a.AppsUsd),
		OtherUsd:  roundUsd(a.OtherUsd),
		IdleUsd:   roundUsd(a.IdleUsd),
		NodeHours: roundUsd(a.NodeHours),
	}
}

type nodeCostPool struct {
	nodeCostAmounts
	Nodes        int    `json:"nodes"`
	Label        string `json:"label,omitempty"`
	InstanceType string `json:"instance-type,omitempty"`
	CapacityType string `json:"capacity-type,omitempty"`
}

type nodeCostState struct {
	MonthStart   time.Time                `json:"month-start"`
	AsOf         time.Time                `json:"as-of"`
	WarningCount int                      `json:"warning-count,omitempty"`
	Pools        map[string]*nodeCostPool `json:"pools,omitempty"`
}

type nodeCostHistory map[string]map[string]nodeCostAmounts

func parseNodeCostHistory(raw string) (nodeCostHistory, error) {
	days := nodeCostHistory{}
	if raw == "" {
		return days, nil
	}
	if err := json.Unmarshal([]byte(raw), &days); err != nil || days == nil {
		return nodeCostHistory{}, err
	}
	return days, nil
}

func (p *Provider) accumulateNodeCost(ctx context.Context, now time.Time, appNamespaces map[string]bool) error {
	nodes, err := p.ListNodesFromInformer("")
	if err != nil {
		return errors.WithStack(err)
	}
	pods, err := p.ListPodsFromInformer("", "")
	if err != nil {
		return errors.WithStack(err)
	}

	cms := p.Cluster.CoreV1().ConfigMaps(p.Namespace)

	for i := 0; i < budgetWriteConflictRetries; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		cm, err := cms.Get(ctx, nodeCostConfigMap, am.GetOptions{})
		create := ae.IsNotFound(err)
		if err != nil && !create {
			return errors.WithStack(err)
		}
		if create {
			cm = &v1.ConfigMap{ObjectMeta: am.ObjectMeta{
				Name:      nodeCostConfigMap,
				Namespace: p.Namespace,
				Labels:    map[string]string{"system": "convox", "rack": p.Name, "type": "node-cost"},
			}}
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}

		changed, err := p.applyNodeCost(cm.Data, nodes.Items, pods.Items, appNamespaces, now)
		if err != nil || !changed {
			return err
		}

		if create {
			_, err = cms.Create(ctx, cm, am.CreateOptions{})
		} else {
			_, err = cms.Update(ctx, cm, am.UpdateOptions{})
		}
		if ae.IsConflict(err) || ae.IsAlreadyExists(err) {
			continue
		}
		return errors.WithStack(err)
	}

	return fmt.Errorf("failed to write node cost after %d retries", budgetWriteConflictRetries)
}

func (p *Provider) applyNodeCost(data map[string]string, nodes []v1.Node, pods []v1.Pod, appNamespaces map[string]bool, now time.Time) (bool, error) {
	baseline := nodeCostState{MonthStart: startOfMonth(now), AsOf: now}

	var state nodeCostState
	var history nodeCostHistory
	raw := data[nodeCostStateKey]
	err := json.Unmarshal([]byte(raw), &state)

	switch {
	case raw == "":
		state = baseline
	case err != nil:
		fmt.Printf("ns=budget_accumulator at=node_cost_state_parse error=%q\n", err)
		state = baseline
	case !now.After(state.AsOf):
		return false, nil
	case startOfMonth(now).After(state.MonthStart):
		state = baseline
	default:
		history = p.chargeNodeCost(data[costHistoryDataKey], &state, nodes, pods, appNamespaces, now)
	}

	sj, err := json.Marshal(state)
	if err != nil {
		return false, errors.WithStack(err)
	}
	data[nodeCostStateKey] = string(sj)

	if history == nil {
		return true, nil
	}

	trimmed, err := trimCostHistory(history, costHistoryCutoff(now), costHistoryMaxBytes-len(sj))
	if err != nil {
		return false, err
	}
	if trimmed > 0 {
		fmt.Printf("ns=budget_accumulator at=node_cost_history_trimmed days=%d\n", trimmed)
	}

	hj, err := json.Marshal(history)
	if err != nil {
		return false, errors.WithStack(err)
	}
	data[costHistoryDataKey] = string(hj)

	return true, nil
}

func (p *Provider) chargeNodeCost(rawHistory string, state *nodeCostState, nodes []v1.Node, pods []v1.Pod, appNamespaces map[string]bool, now time.Time) nodeCostHistory {
	elapsed := now.Sub(state.AsOf)
	if elapsed > budgetMaxPollInterval {
		elapsed = budgetMaxPollInterval
	}

	tick, warnings := p.nodeCostTick(nodes, pods, appNamespaces, elapsed.Hours())

	history, err := parseNodeCostHistory(rawHistory)
	if err != nil {
		fmt.Printf("ns=budget_accumulator at=node_cost_history_parse error=%q\n", err)
	}
	shares := costHistoryShares(state.AsOf, now)

	if state.Pools == nil {
		state.Pools = map[string]*nodeCostPool{}
	}
	for key, pool := range state.Pools {
		if pool == nil {
			delete(state.Pools, key)
			continue
		}
		pool.Nodes = 0
	}

	for key, t := range tick {
		pool := state.Pools[key]
		if pool == nil {
			pool = &nodeCostPool{}
			state.Pools[key] = pool
		}
		pool.add(t.nodeCostAmounts, 1)
		pool.Nodes = t.Nodes
		pool.Label = t.Label
		pool.InstanceType = t.InstanceType
		pool.CapacityType = t.CapacityType

		for date, share := range shares {
			if history[date] == nil {
				history[date] = map[string]nodeCostAmounts{}
			}
			day := history[date][key]
			day.add(t.nodeCostAmounts, share)
			history[date][key] = day.rounded()
		}
	}

	state.AsOf = now
	state.WarningCount = warnings

	return history
}

func (p *Provider) nodeCostTick(nodes []v1.Node, pods []v1.Pod, appNamespaces map[string]bool, hours float64) (map[string]*nodeCostPool, int) {
	running := map[string][]*v1.Pod{}
	for i := range pods {
		if pods[i].Status.Phase == v1.PodRunning && pods[i].Spec.NodeName != "" {
			running[pods[i].Spec.NodeName] = append(running[pods[i].Spec.NodeName], &pods[i])
		}
	}

	tick := map[string]*nodeCostPool{}
	warnings := 0

	for i := range nodes {
		n := &nodes[i]

		instanceType := nodeInstanceType(n)
		capacityType := nodeCapacityType(n)

		price, ok := billing.PriceForInstanceOn(p.Provider, instanceType)
		if !ok {
			warnings++
			logUnpricedOnce("unpriced", p.Provider, instanceType)
		}
		cost := price.EffectiveUsdPerHour(capacityType) * hours

		var apps, all float64
		for _, pod := range running[n.Name] {
			f := dominantResourceFraction(pod, n, price)
			all += f
			if appNamespaces[pod.Namespace] {
				apps += f
			}
		}
		apps = math.Min(apps, 1)
		all = math.Min(all, 1)

		if capacityType == "" {
			capacityType = structs.CapacityTypeUnknown
		}

		key := nodePoolKey(p.Name, n)
		pool := tick[key]
		if pool == nil {
			pool = &nodeCostPool{Label: n.Labels["convox.io/label"], InstanceType: instanceType, CapacityType: capacityType}
			tick[key] = pool
		} else {
			pool.Label = nodeCostSnapshot(pool.Label, n.Labels["convox.io/label"], "")
			pool.InstanceType = nodeCostSnapshot(pool.InstanceType, instanceType, nodeCostMixed)
			pool.CapacityType = nodeCostSnapshot(pool.CapacityType, capacityType, nodeCostMixed)
		}
		pool.add(nodeCostAmounts{
			SpendUsd:  cost,
			AppsUsd:   cost * apps,
			OtherUsd:  cost * (all - apps),
			IdleUsd:   cost * (1 - all),
			NodeHours: hours,
		}, 1)
		pool.Nodes++
	}

	return tick, warnings
}

func nodeCostSnapshot(current, value, differ string) string {
	if current == value {
		return current
	}
	return differ
}

func nodePoolKey(rack string, n *v1.Node) string {
	labels := n.Labels

	if v := labels[NodePoolLabel]; v != "" {
		return v
	}

	if v := labels["eks.amazonaws.com/nodegroup"]; v != "" {
		rest, ok := strings.CutPrefix(v, rack+"-")
		switch {
		case !ok:
			return v
		case strings.HasPrefix(rest, "build-additional-"), strings.HasPrefix(rest, "additional-"):
			return rest[:strings.LastIndex(rest, "-")]
		case strings.HasPrefix(rest, "build-"):
			return "build"
		}
		return nodeCostDefaultPool
	}

	if v := common.CoalesceString(labels["kubernetes.azure.com/agentpool"], labels["agentpool"]); v != "" {
		switch {
		case v == "defaulttemp":
			return nodeCostDefaultPool
		case strings.HasPrefix(v, "nptemp"):
			return "np" + strings.TrimPrefix(v, "nptemp")
		case strings.HasPrefix(v, "bptemp"):
			return "bp" + strings.TrimPrefix(v, "bptemp")
		}
		return v
	}

	if v := labels["cloud.google.com/gke-nodepool"]; v != "" {
		rest, ok := strings.CutPrefix(v, rack+"-")
		switch {
		case !ok:
			return v
		case strings.HasPrefix(rest, "nodes-"):
			return nodeCostDefaultPool
		}
		return rest
	}

	return nodeCostUnknownPool
}

func (p *Provider) SystemCost(opts structs.SystemCostOptions) (*structs.SystemCost, error) {
	start, err := parseCostHistoryDate(opts.Start, "start")
	if err != nil {
		return nil, err
	}
	end, err := parseCostHistoryDate(opts.End, "end")
	if err != nil {
		return nil, err
	}
	if start != "" && end != "" && start > end {
		return nil, errors.WithStack(structs.ErrBadRequest("start must not be after end"))
	}

	var state nodeCostState
	history := nodeCostHistory{}

	cm, err := p.Cluster.CoreV1().ConfigMaps(p.Namespace).Get(context.TODO(), nodeCostConfigMap, am.GetOptions{})
	switch {
	case ae.IsNotFound(err):
	case err != nil:
		return nil, errors.WithStack(err)
	default:
		if json.Unmarshal([]byte(cm.Data[nodeCostStateKey]), &state) != nil {
			state = nodeCostState{}
		}
		history, _ = parseNodeCostHistory(cm.Data[costHistoryDataKey])
	}

	now := time.Now().UTC()

	cost := &structs.SystemCost{
		MonthStart:          state.MonthStart,
		AsOf:                state.AsOf,
		Pools:               []structs.NodePoolCostLine{},
		PricingSource:       billing.PricingSourceStaticTable,
		PricingTableVersion: billing.PricingTableVersion(),
		WarningCount:        state.WarningCount,
		TrackingEnabled:     p.costTrackingEnabled(),
	}
	if cost.MonthStart.IsZero() {
		cost.MonthStart = startOfMonth(now)
	}

	amounts := map[string]nodeCostAmounts{}
	if opts.Start == nil && opts.End == nil {
		for key, pool := range state.Pools {
			if pool != nil {
				amounts[key] = pool.nodeCostAmounts
			}
		}
	} else {
		var dates []string
		cost.RangeStart, cost.RangeEnd, cost.HistoryStart, dates = costHistoryWindow(history, start, end, now)
		for _, date := range dates {
			for key, a := range history[date] {
				sum := amounts[key]
				sum.add(a, 1)
				amounts[key] = sum
			}
		}
		for key, a := range amounts {
			amounts[key] = a.rounded()
		}
	}

	for key, a := range amounts {
		line := structs.NodePoolCostLine{
			Pool:      key,
			NodeHours: a.NodeHours,
			SpendUsd:  a.SpendUsd,
			AppsUsd:   a.AppsUsd,
			OtherUsd:  a.OtherUsd,
			IdleUsd:   a.IdleUsd,
		}
		if pool := state.Pools[key]; pool != nil {
			line.Label = pool.Label
			line.InstanceType = pool.InstanceType
			line.CapacityType = pool.CapacityType
			line.Nodes = pool.Nodes
		}
		cost.Pools = append(cost.Pools, line)
		cost.SpendUsd += a.SpendUsd
	}
	if cost.RangeStart != "" {
		cost.SpendUsd = roundUsd(cost.SpendUsd)
	}

	sort.Slice(cost.Pools, func(i, j int) bool {
		if cost.Pools[i].SpendUsd != cost.Pools[j].SpendUsd {
			return cost.Pools[i].SpendUsd > cost.Pools[j].SpendUsd
		}
		return cost.Pools[i].Pool < cost.Pools[j].Pool
	})

	return cost, nil
}
