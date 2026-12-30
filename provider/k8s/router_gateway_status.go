package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	routerStatusKey      = "status"
	routerStatusMaxLines = 500
)

var routerGatewayStatusName = map[string]string{
	routerGatewayPublic:   "public",
	routerGatewayInternal: "internal",
}

type routerStatus struct {
	LeftEnvoyAt *time.Time                     `json:"left-envoy-at,omitempty"`
	Message     string                         `json:"message,omitempty"`
	Gateways    map[string]routerStatusGateway `json:"gateways,omitempty"`
	Blocked     []string                       `json:"blocked,omitempty"`
	Warnings    []string                       `json:"warnings,omitempty"`
	Notes       []string                       `json:"notes,omitempty"`
}

type routerStatusGateway struct {
	RoutesReady int `json:"routes-ready"`
	RoutesTotal int `json:"routes-total"`
	Blocked     int `json:"blocked"`
}

func (p *Provider) readRouterStatus(ctx context.Context) (routerStatus, error) {
	cm, err := p.Cluster.CoreV1().ConfigMaps(p.Namespace).Get(ctx, routerStatusConfigMap, am.GetOptions{})
	if ae.IsNotFound(err) {
		return routerStatus{}, nil
	}
	if err != nil {
		return routerStatus{}, errors.WithStack(err)
	}

	var st routerStatus
	if err := json.Unmarshal([]byte(cm.Data[routerStatusKey]), &st); err != nil {
		st = routerStatus{}
	}

	return st, nil
}

func (p *Provider) writeRouterStatus(ctx context.Context, old, next routerStatus) error { //nolint:gocritic // copies keep the caller's status unchanged
	next.Blocked = capRouterStatusLines(next.Blocked)
	next.Warnings = capRouterStatusLines(next.Warnings)

	before, err := json.Marshal(old)
	if err != nil {
		return errors.WithStack(err)
	}

	after, err := json.Marshal(next)
	if err != nil {
		return errors.WithStack(err)
	}

	if bytes.Equal(before, after) {
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	cms := p.Cluster.CoreV1().ConfigMaps(p.Namespace)

	cm, err := cms.Get(ctx, routerStatusConfigMap, am.GetOptions{})
	if ae.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: am.ObjectMeta{Name: routerStatusConfigMap, Namespace: p.Namespace},
			Data:       map[string]string{routerStatusKey: string(after)},
		}, am.CreateOptions{FieldManager: routerGatewayFieldManager})
		return errors.WithStack(err)
	}
	if err != nil {
		return errors.WithStack(err)
	}

	if cm.Data[routerStatusKey] == string(after) {
		return nil
	}

	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	cm.Data[routerStatusKey] = string(after)

	if err := ctx.Err(); err != nil {
		return err
	}

	_, err = cms.Update(ctx, cm, am.UpdateOptions{FieldManager: routerGatewayFieldManager})
	return errors.WithStack(err)
}

func capRouterStatusLines(lines []string) []string {
	if len(lines) <= routerStatusMaxLines {
		return lines
	}

	out := make([]string, 0, routerStatusMaxLines+1)
	out = append(out, lines[:routerStatusMaxLines]...)
	return append(out, fmt.Sprintf("rack: %d more not shown", len(lines)-routerStatusMaxLines))
}

func routerDrainClock(st *routerStatus, servingEnvoy, installed bool, now time.Time) {
	switch {
	case servingEnvoy:
		st.LeftEnvoyAt = nil
	case installed && st.LeftEnvoyAt == nil:
		at := now
		st.LeftEnvoyAt = &at
	}
}

func routerDrained(st routerStatus, now time.Time) bool { //nolint:gocritic // read-only copy of the stored status
	return st.LeftEnvoyAt != nil && now.Sub(*st.LeftEnvoyAt) >= routerGatewayDrain
}

func buildSystemRouter(params routerParams, svcs []corev1.Service, st routerStatus, installed bool) *structs.SystemRouter { //nolint:gocritic // by-value params matches readRouterParams
	serving := map[string][]string{}
	allNginx := true

	for i := range svcs {
		gw, ok := routerServiceGateway[svcs[i].Name]
		if !ok {
			continue
		}

		router := servingRouter(gw, svcs[i].Spec.Selector)
		if router != routerTypeNginx {
			allNginx = false
		}
		if router == "" {
			router = "unknown"
		}

		serving[gw] = append(serving[gw], router)
	}

	wantsNginx := !params.Present || params.Type == routerTypeNginx

	if wantsNginx && allNginx && !installed {
		return nil
	}

	r := &structs.SystemRouter{
		Type:     routerTypeNginx,
		Blocked:  st.Blocked,
		Warnings: st.Warnings,
		Notes:    st.Notes,
		Message:  st.Message,
	}

	if params.Present {
		r.Type = params.Type
	}

	if params.Present && params.Type == routerTypeEnvoy {
		r.Migration = params.Migration
	}

	for _, gw := range []string{routerGatewayPublic, routerGatewayInternal} {
		routers, ok := serving[gw]
		if !ok {
			continue
		}

		name := routerGatewayStatusName[gw]
		counts := st.Gateways[name]

		r.Gateways = append(r.Gateways, structs.SystemRouterGateway{
			Name:        name,
			Serving:     gatewayServing(routers),
			RoutesReady: counts.RoutesReady,
			RoutesTotal: counts.RoutesTotal,
			Blocked:     counts.Blocked,
		})
	}

	return r
}

func gatewayServing(routers []string) string {
	for _, r := range routers[1:] {
		if r != routers[0] {
			return "mixed"
		}
	}

	return routers[0]
}

func (p *Provider) systemRouter() (*structs.SystemRouter, error) {
	ctx := p.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	params, err := p.readRouterParams(ctx)
	if err != nil {
		return nil, err
	}

	svcs, err := p.Cluster.CoreV1().Services(p.Namespace).List(ctx, am.ListOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	st, err := p.readRouterStatus(ctx)
	if err != nil {
		return nil, err
	}

	installed := true
	if _, err := p.Cluster.AppsV1().Deployments(p.Namespace).Get(ctx, routerGatewayDeployment, am.GetOptions{}); ae.IsNotFound(err) {
		installed = false
	} else if err != nil {
		return nil, errors.WithStack(err)
	}

	return buildSystemRouter(params, svcs.Items, st, installed), nil
}
