package k8s

import (
	"context"
	"fmt"
	"net"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
)

const (
	routerTypeNginx   = "nginx"
	routerTypeContour = "contour"
	routerTypeEnvoy   = "envoy-gateway"

	routerMigrationAuto     = "auto"
	routerMigrationHold     = "hold"
	routerMigrationForce    = "force"
	routerMigrationComplete = "complete"

	routerGatewayPublic   = "router"
	routerGatewayInternal = "router-internal"

	routerParamsConfigMap  = "router-params"
	routerStatusConfigMap  = "router-status"
	routerGatewayLeaseName = "router-gateway"

	routerGatewayClassName      = "convox"
	routerGatewayControllerName = "convox.com/gateway-controller"
	routerGatewayFieldManager   = "convox-router-gateway"

	routerGatewayLabel              = "convox.com/router-gateway"
	routerGatewayCRDLabelValue      = "crd"
	routerIngressAnnotation         = "convox.com/router-ingress"
	routerGatewayHashAnnotation     = "convox.com/router-gateway-hash"
	routerGatewayManifestAnnotation = "convox.com/router-gateway-manifest"

	routerDefaultCertSecret = "router-default-cert"
	routerDefaultCertCN     = "Convox Router Default Certificate"

	routerGatewaySecretSelector = "type!=helm.sh/release.v1,type!=kubernetes.io/service-account-token" //nolint:gosec // a field selector, not a credential

	routerGatewayImage = "docker.io/envoyproxy/gateway:v1.10.1@sha256:2a44052a88f02ae07e693543b19f88a8b800e6487433b9ec63d3eefff05cf9fd"
	routerEnvoyImage   = "docker.io/envoyproxy/envoy:distroless-v1.40.2@sha256:09ca6f2140a61ad8df11779a4a30d52b48433d444466328494f9188c9c35eded"

	routerGatewayTick   = 10 * time.Second
	routerGatewayMinGap = 2 * time.Second
	routerGatewaySettle = 30 * time.Second
)

var routerGatewayDrain = 15 * time.Minute

type routerParams struct {
	Present               bool
	Type                  string
	Migration             string
	InternalRouter        bool
	ReplicasMin           int
	ReplicasMax           int
	ProxyProtocol         bool
	SSLProtocols          string
	SSLCiphers            string
	NginxAdditionalConfig bool
	KarpenterEnabled      bool
	SetPriorityClass      bool
	CloudProvider         string
}

type gatewayRack struct {
	Namespace    string
	Rack         string
	PullSecret   bool
	ProxyMin     map[string]int
	Certificates map[string][]gatewaySecretRef
}

func parseRouterParams(data map[string]string) routerParams {
	value := func(key string) string {
		return strings.ToLower(strings.TrimSpace(data[key]))
	}

	flag := func(key string, def bool) bool {
		b, err := strconv.ParseBool(strings.TrimSpace(data[key]))
		if err != nil {
			return def
		}
		return b
	}

	count := func(key string, def int) int {
		n, err := strconv.Atoi(strings.TrimSpace(data[key]))
		if err != nil || n < 1 {
			return def
		}
		return n
	}

	rp := routerParams{Type: value("type")}

	switch rp.Type {
	case routerTypeNginx, routerTypeContour, routerTypeEnvoy:
	default:
		return routerParams{}
	}

	rp.Present = true

	rp.Migration = value("migration")
	switch rp.Migration {
	case routerMigrationAuto, routerMigrationHold, routerMigrationForce, routerMigrationComplete:
	default:
		rp.Migration = routerMigrationHold
	}

	rp.InternalRouter = flag("internal_router", false)
	rp.ReplicasMin = count("replicas_min", 2)
	rp.ReplicasMax = count("replicas_max", 10)
	if rp.ReplicasMax < rp.ReplicasMin {
		rp.ReplicasMax = rp.ReplicasMin
	}
	rp.ProxyProtocol = flag("proxy_protocol", false)
	rp.SSLProtocols = data["ssl_protocols"]
	rp.SSLCiphers = data["ssl_ciphers"]
	rp.NginxAdditionalConfig = flag("nginx_additional_config", false)
	rp.KarpenterEnabled = flag("karpenter_enabled", false)
	rp.SetPriorityClass = flag("set_priority_class", true)
	rp.CloudProvider = value("cloud_provider")

	return rp
}

func (p *Provider) readRouterParams(ctx context.Context) (routerParams, error) {
	cm, err := p.Cluster.CoreV1().ConfigMaps(p.Namespace).Get(ctx, routerParamsConfigMap, am.GetOptions{})
	if ae.IsNotFound(err) {
		return routerParams{}, nil
	}
	if err != nil {
		return routerParams{}, errors.WithStack(err)
	}

	return parseRouterParams(cm.Data), nil
}

var routerGatewaySyncWait = 30 * time.Second

const (
	routerGatewayOwnerName      = "gateway.envoyproxy.io/owning-gateway-name"
	routerGatewayOwnerNamespace = "gateway.envoyproxy.io/owning-gateway-namespace"
	routerGatewayInternalProbe  = "router-check.invalid"
	routerGatewayMessageLength  = 300
)

var routerGatewayGateways = []string{routerGatewayPublic, routerGatewayInternal}

var routerGatewayCountedKinds = map[string]bool{
	"HTTPRoute":            true,
	"GRPCRoute":            true,
	"ListenerSet":          true,
	"ClientTrafficPolicy":  true,
	"BackendTrafficPolicy": true,
	"SecurityPolicy":       true,
}

func routerGatewayEnabled(provider string) bool {
	switch provider {
	case "aws", "azure", "do", "gcp", "metal":
		return true
	}

	return false
}

func (p *Provider) runRouterGateway(ctx context.Context) {
	p.routerGatewayRun(ctx, newRouterGatewayState(time.Now()), routerGatewayTick, routerGatewayMinGap)
}

func (p *Provider) routerGatewayRun(ctx context.Context, st *routerGatewayState, tick, gap time.Duration) {
	defer routerGatewayStopInformers(st)

	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	for {
		p.routerGatewaySafePass(ctx, st)
		last := time.Now()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-st.wake:
		}

		if wait := gap - time.Since(last); wait > 0 {
			timer := time.NewTimer(wait)

			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func (p *Provider) routerGatewaySafePass(ctx context.Context, st *routerGatewayState) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("ns=router_gateway at=panic recover=%q stack=%q\n", fmt.Sprint(r), debug.Stack())
		}
	}()

	if err := p.routerGatewayPass(ctx, st); err != nil && ctx.Err() == nil {
		fmt.Printf("ns=router_gateway at=pass error=%q\n", err)
	}
}

func (p *Provider) routerGatewayPass(ctx context.Context, st *routerGatewayState) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	params, err := p.readRouterParams(ctx)
	if err != nil {
		return err
	}

	list, err := p.Cluster.CoreV1().Services(p.Namespace).List(ctx, am.ListOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	routers := routerGatewayServices(list.Items)
	servingAtRead := routerGatewayOnEnvoy(routers)

	plain, err := p.routerGatewayPlain(ctx, &params, routers)
	if err != nil {
		return err
	}
	if plain {
		routerGatewayStopInformers(st)
		return nil
	}

	c, err := p.routerGatewayReadCluster(ctx, list.Items)
	if err != nil {
		return err
	}

	installed := c.deployment(routerGatewayDeployment) != nil

	status, err := p.readRouterStatus(ctx)
	if err != nil {
		return err
	}

	old := status
	now := st.now()

	moves := routerGatewayFreeMoves(&params, routers, c)

	envoyInUse := servingAtRead
	for _, m := range moves {
		if m.target == routerTypeEnvoy && !m.portsOnly {
			envoyInUse = true
		}
	}

	routerDrainClock(&status, envoyInUse || params.Type == routerTypeEnvoy, installed, now)

	if old.LeftEnvoyAt != nil && status.LeftEnvoyAt == nil {
		if err := p.writeRouterStatus(ctx, old, status); err != nil {
			return err
		}
		old = status
	}

	var passErr error

	if err := p.routerGatewayPatch(ctx, moves); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		passErr = err
	}

	if !params.Present {
		if err := p.writeRouterStatus(ctx, old, status); err != nil {
			return err
		}
		return passErr
	}

	next := routerStatus{LeftEnvoyAt: status.LeftEnvoyAt}
	messages := []string{}
	envoyNow := routerGatewayOnEnvoy(routers)
	translate := params.Type == routerTypeEnvoy || envoyNow
	rack := gatewayRack{Namespace: p.Namespace, Rack: p.Name}

	if translate {
		if rack.PullSecret, err = p.routerGatewayPullSecret(ctx); err != nil {
			return err
		}
	}

	installFailed := false

	if params.Type == routerTypeEnvoy {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := p.routerGatewayInstall(ctx, st, params, rack); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			messages = append(messages, "envoy-gateway install: "+routerGatewayFirstLine(err.Error(), routerGatewayMessageLength))
			translate = envoyNow
			installFailed = true

			if !envoyNow {
				next.Gateways, next.Blocked, next.Warnings, next.Notes = old.Gateways, old.Blocked, old.Warnings, old.Notes
			}
		}
	}

	var translated *routerGatewayTranslation

	if translate {
		if err := ctx.Err(); err != nil {
			return err
		}

		tr, message := p.routerGatewaySync(ctx, st, &params, rack, c, routers, now)
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if tr.counted {
			next.Gateways, next.Blocked, next.Warnings, next.Notes = tr.statusGateways(), tr.blocked, tr.warnings, tr.notes
		} else {
			next.Gateways, next.Blocked, next.Warnings, next.Notes = old.Gateways, old.Blocked, old.Warnings, old.Notes
		}

		if message != "" {
			messages = append(messages, message)
		} else {
			translated = &tr
		}
	}

	if translated != nil && !installFailed && params.Type == routerTypeEnvoy && params.Migration != routerMigrationHold {
		if err := ctx.Err(); err != nil {
			return err
		}

		reasons, err := p.routerGatewaySwitch(ctx, st, &params, routers, c, translated, now)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if passErr == nil {
				passErr = err
			}
		}

		messages = append(messages, reasons...)
	}

	if params.Type != routerTypeEnvoy && installed {
		if err := ctx.Err(); err != nil {
			return err
		}

		done, err := p.routerGatewayUninstallStep(ctx, st, &status, envoyInUse, now)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			messages = append(messages, "envoy-gateway uninstall: "+routerGatewayFirstLine(err.Error(), routerGatewayMessageLength))
		case done:
			return passErr
		case len(messages) == 0:
			messages = append(messages, "envoy-gateway uninstall pending")
		}
	}

	next.Message = strings.Join(messages, "; ")

	if next.Message != "" && next.Message != old.Message {
		fmt.Printf("ns=router_gateway at=status message=%q\n", next.Message)
	}

	if err := p.writeRouterStatus(ctx, old, next); err != nil {
		return err
	}

	return passErr
}

func routerGatewayServices(items []corev1.Service) []*corev1.Service {
	out := []*corev1.Service{}

	for i := range items {
		if _, ok := routerServiceGateway[items[i].Name]; ok {
			out = append(out, &items[i])
		}
	}

	return out
}

func routerGatewayServing(svc *corev1.Service) string {
	return servingRouter(routerServiceGateway[svc.Name], svc.Spec.Selector)
}

func routerGatewayOnEnvoy(routers []*corev1.Service) bool {
	for _, svc := range routers {
		if routerGatewayServing(svc) == routerTypeEnvoy {
			return true
		}
	}

	return false
}

func (p *Provider) routerGatewayPlain(ctx context.Context, params *routerParams, routers []*corev1.Service) (bool, error) {
	if params.Present && params.Type != routerTypeNginx {
		return false, nil
	}

	for _, svc := range routers {
		if routerGatewayServing(svc) != routerTypeNginx || routerPortsDrift(svc, routerTypeNginx) {
			return false, nil
		}
	}

	_, err := p.Cluster.AppsV1().Deployments(p.Namespace).Get(ctx, routerGatewayDeployment, am.GetOptions{})
	if ae.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	return false, nil
}

type routerGatewayCluster struct {
	namespace   string
	services    []corev1.Service
	deployments []appsv1.Deployment
	daemonSets  []appsv1.DaemonSet
}

func (p *Provider) routerGatewayReadCluster(ctx context.Context, services []corev1.Service) (*routerGatewayCluster, error) {
	deployments, err := p.Cluster.AppsV1().Deployments(p.Namespace).List(ctx, am.ListOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	daemonSets, err := p.Cluster.AppsV1().DaemonSets(p.Namespace).List(ctx, am.ListOptions{})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return &routerGatewayCluster{
		namespace:   p.Namespace,
		services:    services,
		deployments: deployments.Items,
		daemonSets:  daemonSets.Items,
	}, nil
}

func routerSelectorMatches(selector, labels map[string]string) bool {
	if len(selector) == 0 {
		return false
	}

	for k, v := range selector {
		if l, ok := labels[k]; !ok || l != v {
			return false
		}
	}

	return true
}

func (c *routerGatewayCluster) deployment(name string) *appsv1.Deployment {
	for i := range c.deployments {
		if c.deployments[i].Name == name {
			return &c.deployments[i]
		}
	}

	return nil
}

func (c *routerGatewayCluster) workloadExists(selector map[string]string) bool {
	for i := range c.deployments {
		if routerSelectorMatches(selector, c.deployments[i].Spec.Template.Labels) {
			return true
		}
	}

	for i := range c.daemonSets {
		if routerSelectorMatches(selector, c.daemonSets[i].Spec.Template.Labels) {
			return true
		}
	}

	return false
}

func (c *routerGatewayCluster) nginx(gateway string) *appsv1.Deployment {
	selector := routerSelector(routerTypeNginx, gateway)

	for i := range c.deployments {
		if routerSelectorMatches(selector, c.deployments[i].Spec.Template.Labels) {
			return &c.deployments[i]
		}
	}

	return nil
}

func (c *routerGatewayCluster) contourReady(gateway string) bool {
	selector := routerSelector(routerTypeContour, gateway)

	for i := range c.daemonSets {
		ds := &c.daemonSets[i]
		if routerSelectorMatches(selector, ds.Spec.Template.Labels) && ds.Status.NumberReady > 0 && ds.Status.NumberReady >= ds.Status.DesiredNumberScheduled-1 {
			return true
		}
	}

	return false
}

func (c *routerGatewayCluster) owned(labels map[string]string, gateway string) bool {
	return labels[routerGatewayOwnerName] == gateway && labels[routerGatewayOwnerNamespace] == c.namespace
}

func (c *routerGatewayCluster) proxy(gateway string) *appsv1.Deployment {
	for i := range c.deployments {
		if c.owned(c.deployments[i].Labels, gateway) {
			return &c.deployments[i]
		}
	}

	return nil
}

func (c *routerGatewayCluster) proxyService(gateway string) *corev1.Service {
	for i := range c.services {
		if c.owned(c.services[i].Labels, gateway) {
			return &c.services[i]
		}
	}

	return nil
}

func routerDeploymentAvailable(d *appsv1.Deployment) bool {
	if d == nil || d.Status.AvailableReplicas < 1 {
		return false
	}

	for i := range d.Status.Conditions {
		if d.Status.Conditions[i].Type == appsv1.DeploymentAvailable {
			return d.Status.Conditions[i].Status == corev1.ConditionTrue
		}
	}

	return false
}

func routerDeploymentReplicas(d *appsv1.Deployment) int32 {
	if d.Spec.Replicas != nil {
		return *d.Spec.Replicas
	}

	return d.Status.Replicas
}

type routerGatewayMove struct {
	service   *corev1.Service
	target    string
	portsOnly bool
}

func routerGatewaySwitchInput(params *routerParams, svc *corev1.Service, routers []*corev1.Service, c *routerGatewayCluster, r *gatewayReadiness) routerSwitchInput {
	gateway := routerServiceGateway[svc.Name]

	others := false
	for _, o := range routers {
		if o != svc && routerServiceGateway[o.Name] == gateway && routerGatewayServing(o) == routerTypeEnvoy {
			others = true
		}
	}

	proxy := c.proxy(gateway)

	return routerSwitchInput{
		Params:          *params,
		Service:         svc,
		Gateway:         gateway,
		WorkloadExists:  c.workloadExists(svc.Spec.Selector),
		NginxAvailable:  routerDeploymentAvailable(c.nginx(gateway)),
		ContourReady:    c.contourReady(gateway),
		EnvoyProxyReady: proxy != nil && proxy.Status.ReadyReplicas > 0,
		GatewayOnEnvoy:  others,
		Readiness:       *r,
	}
}

func routerGatewayFreeMoves(params *routerParams, routers []*corev1.Service, c *routerGatewayCluster) []routerGatewayMove {
	r := gatewayReadiness{Force: params.Migration == routerMigrationForce, Live: errLivePending}

	moves := []routerGatewayMove{}

	for _, svc := range routers {
		d := decideRouterSwitch(routerGatewaySwitchInput(params, svc, routers, c, &r))

		switch {
		case d.Target != "":
			moves = append(moves, routerGatewayMove{service: svc, target: d.Target})
		case d.RepairPorts:
			moves = append(moves, routerGatewayMove{service: svc, target: routerGatewayServing(svc), portsOnly: true})
		}
	}

	return moves
}

func (p *Provider) routerGatewayPatch(ctx context.Context, moves []routerGatewayMove) error {
	var first error

	for _, m := range moves {
		moved, err := p.patchRouterService(ctx, m.service, m.target, m.portsOnly)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if first == nil {
				first = err
			}
			continue
		}

		if moved {
			routerGatewayMoved(m.service, m.target, m.portsOnly)
		}
	}

	return first
}

func routerGatewayMoved(svc *corev1.Service, target string, portsOnly bool) {
	if !portsOnly {
		svc.Spec.Selector = routerSelector(target, routerServiceGateway[svc.Name])
	}

	httpIndex, httpsIndex := routerServicePorts(svc)
	httpPort, httpsPort := routerTargetPorts(target)

	if httpIndex >= 0 {
		svc.Spec.Ports[httpIndex].TargetPort = httpPort
	}
	if httpsIndex >= 0 {
		svc.Spec.Ports[httpsIndex].TargetPort = httpsPort
	}
}

func (p *Provider) routerGatewayPullSecret(ctx context.Context) (bool, error) {
	_, err := p.Cluster.CoreV1().Secrets(p.Namespace).Get(ctx, "docker-hub-authentication", am.GetOptions{})
	if ae.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	return true, nil
}

func (p *Provider) routerGatewayInformers(ctx context.Context, st *routerGatewayState) bool {
	p.routerGatewayStartTyped(ctx, st)
	p.routerGatewayStartDynamic(ctx, st)

	wait, cancel := context.WithTimeout(ctx, routerGatewaySyncWait)
	defer cancel()

	return cache.WaitForCacheSync(wait.Done(), st.synced...)
}

func routerGatewayInformerContext(ctx context.Context, st *routerGatewayState) context.Context {
	child, cancel := context.WithCancel(ctx)

	if prev := st.stopInformers; prev != nil {
		st.stopInformers = func() {
			cancel()
			prev()
		}
	} else {
		st.stopInformers = cancel
	}

	return child
}

func routerGatewayInformer(ctx context.Context, st *routerGatewayState, client any, lw *cache.ListWatch, example runtime.Object, transform cache.TransformFunc, relevant func(interface{}) bool) cache.Store {
	informer := cache.NewSharedIndexInformer(cache.ToListWatcherWithWatchListSemantics(lw, client), example, 0, cache.Indexers{})

	if transform != nil {
		if err := informer.SetTransform(transform); err != nil {
			fmt.Printf("ns=router_gateway at=informer error=%q\n", err)
		}
	}

	wake := st.wake
	notify := func(objs ...interface{}) {
		if relevant != nil && !slices.ContainsFunc(objs, relevant) {
			return
		}

		select {
		case wake <- struct{}{}:
		default:
		}
	}

	if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    func(obj interface{}) { notify(obj) },
		UpdateFunc: func(old, obj interface{}) { notify(old, obj) },
		DeleteFunc: func(obj interface{}) { notify(obj) },
	}); err != nil {
		fmt.Printf("ns=router_gateway at=informer error=%q\n", err)
	}

	go informer.RunWithContext(ctx)

	st.synced = append(st.synced, informer.HasSynced)

	return informer.GetStore()
}

func (p *Provider) routerGatewayStartTyped(ctx context.Context, st *routerGatewayState) {
	if st.ingresses != nil && st.secrets != nil && st.services != nil {
		return
	}

	child := routerGatewayInformerContext(ctx, st)

	if st.ingresses == nil {
		ingresses := p.Cluster.NetworkingV1().Ingresses(am.NamespaceAll)
		st.ingresses = routerGatewayInformer(child, st, p.Cluster, &cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, opts am.ListOptions) (runtime.Object, error) {
				return ingresses.List(ctx, opts)
			},
			WatchFuncWithContext: func(ctx context.Context, opts am.ListOptions) (watch.Interface, error) {
				return ingresses.Watch(ctx, opts)
			},
		}, &networkingv1.Ingress{}, nil, nil)
	}

	if st.secrets == nil {
		secrets := p.Cluster.CoreV1().Secrets(am.NamespaceAll)
		st.secrets = routerGatewayInformer(child, st, p.Cluster, &cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, opts am.ListOptions) (runtime.Object, error) {
				opts.FieldSelector = routerGatewaySecretSelector
				return secrets.List(ctx, opts)
			},
			WatchFuncWithContext: func(ctx context.Context, opts am.ListOptions) (watch.Interface, error) {
				opts.FieldSelector = routerGatewaySecretSelector
				return secrets.Watch(ctx, opts)
			},
		}, &corev1.Secret{}, routerGatewaySecretTransform, routerGatewaySecretRelevant)
	}

	if st.services == nil {
		services := p.Cluster.CoreV1().Services(am.NamespaceAll)
		st.services = routerGatewayInformer(child, st, p.Cluster, &cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, opts am.ListOptions) (runtime.Object, error) {
				return services.List(ctx, opts)
			},
			WatchFuncWithContext: func(ctx context.Context, opts am.ListOptions) (watch.Interface, error) {
				return services.Watch(ctx, opts)
			},
		}, &corev1.Service{}, nil, nil)
	}
}

func routerGatewaySecretTransform(obj interface{}) (interface{}, error) {
	s, ok := obj.(*corev1.Secret)
	if !ok {
		return obj, nil
	}

	record, recorded := routerSecretRecord(s)

	keys := map[string][]byte{}
	for k, v := range s.Data {
		if len(v) > 0 || v == nil {
			keys[k] = nil
		}
	}

	var annotations map[string]string
	if v, ok := s.Annotations[routerGatewaySourceVersion]; ok {
		annotations = map[string]string{routerGatewaySourceVersion: v}
	}
	if recorded {
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[routerGatewayCertificateRecord] = record
	}

	s.Data = keys
	s.StringData = nil
	s.Annotations = annotations
	s.ManagedFields = nil

	return s, nil
}

func (p *Provider) routerGatewayStartDynamic(ctx context.Context, st *routerGatewayState) {
	if p.DynamicClient == nil {
		return
	}

	if st.stores == nil {
		st.stores = map[schema.GroupVersionResource]cache.Store{}
	}

	missing := []schema.GroupVersionResource{}
	for kind, gvr := range routerGatewayGVRs {
		if kind != "GatewayClass" && st.stores[gvr] == nil {
			missing = append(missing, gvr)
		}
	}

	if len(missing) == 0 {
		return
	}

	slices.SortFunc(missing, func(a, b schema.GroupVersionResource) int {
		return strings.Compare(a.String(), b.String())
	})

	served := p.routerGatewayServed(missing)

	var child context.Context

	for _, gvr := range missing {
		if !served[gvr] {
			continue
		}

		if child == nil {
			child = routerGatewayInformerContext(ctx, st)
		}

		resource := p.DynamicClient.Resource(gvr)
		st.stores[gvr] = routerGatewayInformer(child, st, p.DynamicClient, &cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, opts am.ListOptions) (runtime.Object, error) {
				opts.LabelSelector = routerGatewayLabel
				return resource.List(ctx, opts)
			},
			WatchFuncWithContext: func(ctx context.Context, opts am.ListOptions) (watch.Interface, error) {
				opts.LabelSelector = routerGatewayLabel
				return resource.Watch(ctx, opts)
			},
		}, &unstructured.Unstructured{}, nil, nil)
	}
}

func (p *Provider) routerGatewayServed(gvrs []schema.GroupVersionResource) map[schema.GroupVersionResource]bool {
	dc := p.DiscoveryClient
	if dc == nil {
		dc = p.Cluster.Discovery()
	}

	served := map[schema.GroupVersionResource]bool{}
	asked := map[string]bool{}

	for _, gvr := range gvrs {
		gv := gvr.GroupVersion()
		if asked[gv.String()] {
			continue
		}
		asked[gv.String()] = true

		list, err := dc.ServerResourcesForGroupVersion(gv.String())
		if err != nil {
			continue
		}

		for i := range list.APIResources {
			served[gv.WithResource(list.APIResources[i].Name)] = true
		}
	}

	return served
}

type routerGatewayTally struct {
	ready, total, blocked, notAccepted, untranslated int
	lastChange                                       time.Time
}

type routerGatewayTranslation struct {
	gateways []string
	tally    map[string]*routerGatewayTally
	proxyMin map[string]int
	blocked  []string
	warnings []string
	notes    []string
	counted  bool
}

func (tr *routerGatewayTranslation) statusGateways() map[string]routerStatusGateway {
	out := map[string]routerStatusGateway{}

	for _, gw := range tr.gateways {
		t := tr.tally[gw]
		out[routerGatewayStatusName[gw]] = routerStatusGateway{RoutesReady: t.ready, RoutesTotal: t.total, Blocked: t.blocked}
	}

	return out
}

func (p *Provider) routerGatewaySync(ctx context.Context, st *routerGatewayState, params *routerParams, rack gatewayRack, c *routerGatewayCluster, routers []*corev1.Service, now time.Time) (routerGatewayTranslation, string) {
	if !p.routerGatewayInformers(ctx, st) {
		return routerGatewayTranslation{}, "waiting for the cluster cache"
	}

	tr, err := p.routerGatewayTranslate(ctx, st, params, rack, c, routers, now)
	if err != nil {
		return tr, "envoy-gateway translate: " + routerGatewayFirstLine(err.Error(), routerGatewayMessageLength)
	}

	return tr, ""
}

func (p *Provider) routerGatewayTranslate(ctx context.Context, st *routerGatewayState, params *routerParams, rack gatewayRack, c *routerGatewayCluster, routers []*corev1.Service, now time.Time) (tr routerGatewayTranslation, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("ns=router_gateway at=panic recover=%q stack=%q\n", fmt.Sprint(r), debug.Stack())
			tr = routerGatewayTranslation{}
			err = fmt.Errorf("%v", r)
		}
	}()

	tr.gateways = []string{routerGatewayPublic}
	if params.InternalRouter {
		tr.gateways = append(tr.gateways, routerGatewayInternal)
	}

	ings := routerGatewayStoreIngresses(st.ingresses)

	nginx := map[string]bool{}
	nginxReplicas := map[string]int32{}
	lb := map[string][]networkingv1.IngressLoadBalancerIngress{}

	for _, gw := range routerGatewayGateways {
		if d := c.nginx(gw); d != nil {
			nginx[gw] = true
			nginxReplicas[gw] = routerDeploymentReplicas(d)
		}
	}

	for _, svc := range routers {
		if gw := routerServiceGateway[svc.Name]; svc.Name == gw {
			lb[gw] = routerIngressLoadBalancer(svc)
		}
	}

	tr.proxyMin = routerProxyMin(*params, nginxReplicas)
	rack.ProxyMin = tr.proxyMin

	if rack.Certificates, err = p.routerGatewayStoredRefs(ctx, st, tr.gateways); err != nil {
		return tr, err
	}

	base, baseBlocked, baseWarnings := gatewayBaseObjects(*params, rack)

	res, err := p.routerGatewayApplyPass(ctx, st, ings, tr.gateways, now, rack, base)
	if res == nil {
		return tr, err
	}

	results := make([]ingressResult, 0, len(res.plan.Ingresses))
	for i := range res.plan.Ingresses {
		if slices.Contains(tr.gateways, res.plan.Ingresses[i].Gateway) {
			results = append(results, res.plan.Ingresses[i])
		}
	}

	if serr := p.routerGatewayIngressStatus(ctx, ings, nginx, lb); err == nil {
		err = serr
	}

	p.routerGatewayCount(st, &tr, results, res.desired, res.observed, res.rejected, baseBlocked, baseWarnings, res.plan.Shared)

	return tr, err
}

func routerShortOwner(line, rack string) string {
	i := strings.LastIndex(line, gatewayHostServedBy)
	if i < 0 || (!strings.HasPrefix(line, "hostname ") && !strings.HasPrefix(line, "path ")) {
		return line
	}

	return line[:i] + gatewayHostServedBy + strings.TrimPrefix(line[i+len(gatewayHostServedBy):], rack+"-")
}

func (p *Provider) routerGatewayCount(st *routerGatewayState, tr *routerGatewayTranslation, results []ingressResult, desired []*unstructured.Unstructured, observed map[string]string, rejected map[string][]string, baseBlocked, baseWarnings []string, shared map[string]string) {
	gateways := []*unstructured.Unstructured{}
	for _, u := range routerGatewayStoreList(st, "Gateway") {
		if u.GetNamespace() == p.Namespace && slices.Contains(tr.gateways, u.GetName()) {
			gateways = append(gateways, u)
		}
	}

	sharedWarnings, sharedBlocked := routerSharedCertificates(routerGatewayStoreList(st, "ListenerSet"), gateways, routerGatewayStoreList(st, "GRPCRoute"), shared)
	gatewayBlocked := routerGatewayListenerRefusals(gateways)

	tr.tally = map[string]*routerGatewayTally{}
	for _, gw := range tr.gateways {
		tr.tally[gw] = &routerGatewayTally{lastChange: st.leaderSince}
	}

	notAccepted := map[string][]string{}

	for _, u := range desired {
		t := tr.tally[u.GetLabels()[routerGatewayLabel]]
		if t == nil || !routerGatewayCountedKinds[u.GetKind()] {
			continue
		}

		stored := routerGatewayStoreGet(st, u.GetKind(), u.GetNamespace(), u.GetName())
		if stored != nil && gatewayObjectAccepted(stored) {
			continue
		}

		t.notAccepted++

		if stored == nil {
			continue
		}

		if reason, message, ok := gatewayObjectRefusal(stored); ok {
			key := routerGatewayIngressOf(u)
			notAccepted[key] = append(notAccepted[key], fmt.Sprintf("%s %s was not accepted: %s: %s", u.GetKind(), u.GetName(), routerGatewayFirstLine(reason, 64), routerGatewayFirstLine(message, 200)))
		}
	}

	for i := range results {
		r := &results[i]

		t := tr.tally[r.Gateway]
		if t == nil {
			continue
		}

		key := r.Namespace + "/" + r.Name
		prefix := strings.TrimPrefix(r.Namespace, p.Name+"-") + "/" + r.Name + ": "

		blocked := sortedUnique(slices.Concat(r.Blocked, sharedBlocked[key], rejected[key], notAccepted[key]))
		warnings := sortedUnique(slices.Concat(r.Warnings, sharedWarnings[key]))

		for _, line := range blocked {
			tr.blocked = append(tr.blocked, prefix+routerShortOwner(line, p.Name))
		}
		for _, line := range warnings {
			if r.Namespace == p.Namespace && strings.HasPrefix(line, "certificate api-certificate ") {
				note := "rack API " + line + ". The convox CLI and the Console do not check it, except for builds with --external"
				if p.Provider == "aws" && p.APICertIssuer != ISSUER_SELF_SIGNED && strings.Contains(line, " is still not issued, ") {
					note += ". If Let's Encrypt cannot reach port 80 of this rack, set api_cert_issuer=self-signed"
				}
				tr.notes = append(tr.notes, note)
				continue
			}
			tr.warnings = append(tr.warnings, prefix+routerShortOwner(line, p.Name))
		}

		t.blocked += len(blocked)
		t.total += len(r.Routes)

		for _, name := range r.Routes {
			if u := routerGatewayStoredRoute(st, r.Namespace, name); u != nil && gatewayObjectAccepted(u) {
				t.ready++
			}
		}

		if version, ok := st.translated[key]; !ok || version != observed[key] {
			t.untranslated++
		}
	}

	rackBlocked := sortedUnique(slices.Concat(baseBlocked, rejected[routerGatewayRackKey], notAccepted[routerGatewayRackKey]))

	lines := slices.Clone(rackBlocked)
	for _, gw := range tr.gateways {
		lines = append(lines, gatewayBlocked[gw]...)
	}

	for _, line := range sortedUnique(lines) {
		tr.blocked = append(tr.blocked, routerGatewayRackKey+": "+line)
	}
	for _, line := range baseWarnings {
		tr.warnings = append(tr.warnings, routerGatewayRackKey+": "+line)
	}

	for _, gw := range tr.gateways {
		t := tr.tally[gw]
		t.blocked += len(rackBlocked) + len(gatewayBlocked[gw])
		if at := st.routeChanged[gw]; at.After(t.lastChange) {
			t.lastChange = at
		}
	}

	for _, kind := range []string{"HTTPRoute", "GRPCRoute"} {
		for _, u := range routerGatewayStoreList(st, kind) {
			t := tr.tally[u.GetLabels()[routerGatewayLabel]]
			if created := u.GetCreationTimestamp(); t != nil && created.After(t.lastChange) {
				t.lastChange = created.Time
			}
		}
	}

	tr.notes = sortedUnique(tr.notes)
	tr.counted = true
}

func routerGatewayStoreIngresses(store cache.Store) []*networkingv1.Ingress {
	if store == nil {
		return nil
	}

	out := []*networkingv1.Ingress{}
	for _, item := range store.List() {
		if ing, ok := item.(*networkingv1.Ingress); ok {
			out = append(out, ing)
		}
	}

	return out
}

func routerGatewayStoreGet(st *routerGatewayState, kind, namespace, name string) *unstructured.Unstructured {
	store := st.stores[routerGatewayGVRs[kind]]
	if store == nil {
		return nil
	}

	key := name
	if namespace != "" {
		key = namespace + "/" + name
	}

	item, exists, err := store.GetByKey(key)
	if err != nil || !exists {
		return nil
	}

	u, ok := item.(*unstructured.Unstructured)
	if !ok {
		return nil
	}

	if u.GetKind() == "" {
		u = u.DeepCopy()
		u.SetKind(kind)
	}

	return u
}

func routerGatewayStoredRoute(st *routerGatewayState, namespace, name string) *unstructured.Unstructured {
	if u := routerGatewayStoreGet(st, "HTTPRoute", namespace, name); u != nil {
		return u
	}

	return routerGatewayStoreGet(st, "GRPCRoute", namespace, name)
}

func routerGatewayStoreList(st *routerGatewayState, kind string) []*unstructured.Unstructured {
	store := st.stores[routerGatewayGVRs[kind]]
	if store == nil {
		return nil
	}

	out := []*unstructured.Unstructured{}
	for _, item := range store.List() {
		u, ok := item.(*unstructured.Unstructured)
		if !ok {
			continue
		}
		if u.GetKind() == "" {
			u = u.DeepCopy()
			u.SetKind(kind)
		}
		out = append(out, u)
	}

	return out
}

func routerGatewayEnv(namespace string, st *routerGatewayState, failed map[string]bool, now time.Time) gatewayEnv {
	secrets, services := st.secrets, st.services

	return gatewayEnv{
		RackNamespace: namespace,
		Now:           now,
		SecretExists: func(ns, name string) bool {
			return !failed[ns+"/"+name] && routerSecretUsable(routerGatewaySecret(secrets, ns, name))
		},
		Certificate: func(ns, name string) *gatewayCertificate {
			return routerSecretCertificate(routerGatewaySecret(secrets, ns, name))
		},
		SecretCopy: func(ns, name string) string {
			if s := routerGatewaySecret(secrets, ns, name); s != nil && s.Type != corev1.SecretTypeTLS {
				return routerGatewayCertificateCopy(ns, name)
			}
			return ""
		},
		ExternalName: func(ns, name string) string {
			if services == nil {
				return ""
			}

			item, exists, err := services.GetByKey(ns + "/" + name)
			if err != nil || !exists {
				return ""
			}

			svc, ok := item.(*corev1.Service)
			if !ok || svc.Spec.Type != corev1.ServiceTypeExternalName {
				return ""
			}

			return svc.Spec.ExternalName
		},
	}
}

func (p *Provider) routerGatewaySwitch(ctx context.Context, st *routerGatewayState, params *routerParams, routers []*corev1.Service, c *routerGatewayCluster, tr *routerGatewayTranslation, now time.Time) ([]string, error) {
	reasons := []string{}

	var first error

	for _, gw := range routerGatewayGateways {
		t := tr.tally[gw]
		if t == nil {
			continue
		}

		services := []*corev1.Service{}
		onEnvoy := false

		for _, svc := range routers {
			if routerServiceGateway[svc.Name] != gw {
				continue
			}
			services = append(services, svc)
			if routerGatewayServing(svc) == routerTypeEnvoy {
				onEnvoy = true
			}
		}

		if len(services) == 0 || onEnvoy {
			continue
		}

		r := routerGatewayReadiness(params, c, t, gw, tr.proxyMin[gw], now)

		check := r
		check.Live = nil

		if gatewayNotReady(check) == "" {
			if err := ctx.Err(); err != nil {
				return reasons, err
			}
			r.Live = p.routerGatewayProbe(ctx, st, params, c, gw)
		}

		if reason := gatewayNotReady(r); reason != "" {
			if gw == routerGatewayInternal {
				reason = "internal: " + reason
			}
			reasons = append(reasons, reason)
			continue
		}

		for _, svc := range services {
			if d := decideRouterSwitch(routerGatewaySwitchInput(params, svc, routers, c, &r)); d.Target != routerTypeEnvoy {
				continue
			}

			moved, err := p.patchRouterService(ctx, svc, routerTypeEnvoy, false)
			if err != nil {
				if ctx.Err() != nil {
					return reasons, ctx.Err()
				}
				if first == nil {
					first = err
				}
				continue
			}

			if moved {
				routerGatewayMoved(svc, routerTypeEnvoy, false)
			}
		}
	}

	return reasons, first
}

func routerGatewayReadiness(params *routerParams, c *routerGatewayCluster, t *routerGatewayTally, gateway string, proxyMin int, now time.Time) gatewayReadiness {
	r := gatewayReadiness{
		ControllerAvailable: routerDeploymentAvailable(c.deployment(routerGatewayDeployment)),
		ProxyMin:            proxyMin,
		Untranslated:        t.untranslated,
		NotAccepted:         t.notAccepted,
		Blocked:             t.blocked,
		Force:               params.Migration == routerMigrationForce,
		LastRouteChange:     t.lastChange,
		Now:                 now,
		Live:                errLivePending,
	}

	if d := c.proxy(gateway); d != nil {
		r.ProxyReplicas = d.Status.Replicas
		r.ProxyReady = d.Status.ReadyReplicas
	}

	return r
}

func (p *Provider) routerGatewayProbe(ctx context.Context, st *routerGatewayState, params *routerParams, c *routerGatewayCluster, gateway string) error {
	svc := c.proxyService(gateway)
	if svc == nil || svc.Spec.ClusterIP == "" || svc.Spec.ClusterIP == corev1.ClusterIPNone {
		return errors.New("proxy service not found")
	}

	probe := gatewayProbe{Address: net.JoinHostPort(svc.Spec.ClusterIP, "443")}

	if gateway == routerGatewayPublic {
		probe.ServerName = "api." + p.Domain
		probe.ProxyProtocol = params.ProxyProtocol
	} else {
		probe.ServerName = routerGatewayInternalProbe
		probe.Internal = true
	}

	return st.prober.Probe(ctx, probe)
}
