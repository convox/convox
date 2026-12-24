package k8s

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	"github.com/pkg/errors"
	networkingv1 "k8s.io/api/networking/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

const (
	kedaNamespace     = "keda"
	httpScalerAddress = "keda-add-ons-http-external-scaler.keda:9090"

	httpHostsPerRule = 16 // InterceptorRoute CRD limit
)

var interceptorRouteGVR = schema.GroupVersionResource{Group: "http.keda.sh", Version: "v1beta1", Resource: "interceptorroutes"}

func (p *Provider) httpAutoscaled(s *manifest.Service) bool {
	return p.IsKedaHttpEnabled && wantsHttpAutoscale(s) && s.Port.Port > 0 && s.Scale.Count.Max > s.Scale.Count.Min
}

// httpBypassed reports a service that Contour sends requests to directly, so none could start it again once it stops.
func (p *Provider) httpBypassed(s *manifest.Service) bool {
	return p.RouterType == "contour" && !s.Internal && p.httpAutoscaled(s)
}

func (p *Provider) minCount(s *manifest.Service) int {
	if p.httpBypassed(s) {
		return max(s.Scale.Count.Min, 1)
	}

	return s.Scale.Count.Min
}

func wantsHttpAutoscale(s *manifest.Service) bool {
	return s.Scale.Autoscale != nil && s.Scale.Autoscale.Http != nil && !s.Agent.Enabled
}

func (p *Provider) httpHosts(app string, s *manifest.Service) []string {
	internal := fmt.Sprintf("%s.%s", manifest.HttpServiceName(s.Name), p.AppNamespace(app))
	hosts := []string{internal, internal + ".svc", internal + ".svc.cluster.local"}

	if !s.Internal {
		hosts = append(append(hosts, p.ServiceHost(app, *s)), s.Domains...)
	}

	for i := range hosts {
		hosts[i] = strings.ToLower(hosts[i])
	}

	slices.Sort(hosts)

	return slices.Compact(hosts)
}

func (p *Provider) validateHttpAutoscale(app string, m *manifest.Manifest) error {
	hosts := map[string]string{}

	for i := range m.Services {
		s := &m.Services[i]

		if !wantsHttpAutoscale(s) {
			continue
		}

		if !p.IsKedaHttpEnabled {
			return structs.ErrBadRequest("service %s: scale.autoscale.http needs the KEDA HTTP add-on, which is available on AWS racks: convox rack params set keda_enable=true keda_http_enable=true", s.Name)
		}

		if p.RouterType == "contour" {
			return structs.ErrBadRequest("service %s: scale.autoscale.http is not supported on a rack with router_type=contour", s.Name)
		}

		if s.Internal && p.NetworkPolicyEnabled {
			return structs.ErrBadRequest("service %s: scale.autoscale.http is not supported on an internal service on a rack with network_policy_enable=true, no app could send the request that starts it", s.Name)
		}

		for _, h := range p.httpHosts(app, s) {
			hosts[h] = s.Name
		}
	}

	if len(hosts) == 0 {
		return nil
	}

	routes, err := p.DynamicClient.Resource(interceptorRouteGVR).List(context.TODO(), am.ListOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	for i := range routes.Items {
		r := &routes.Items[i]

		if r.GetNamespace() == p.AppNamespace(app) {
			continue
		}

		for _, h := range interceptorRouteHosts(r) {
			if s, ok := hosts[h]; ok {
				return structs.ErrBadRequest("service %s: %s is already used by service %s in namespace %s, a hostname can only be used by one service with scale.autoscale.http", s, h, r.GetName(), r.GetNamespace())
			}
		}
	}

	return nil
}

func (p *Provider) validateHttpOverride(app string, m, active *manifest.Manifest) error {
	if active == nil {
		return nil
	}

	for i := range m.Services {
		s := &m.Services[i]

		previous, err := active.Service(s.Name)
		if err != nil {
			continue
		}

		on := p.httpAutoscaled(s)
		if on == p.httpAutoscaled(previous) && (!on || *s.Scale.Autoscale.Http == *previous.Scale.Autoscale.Http) {
			continue
		}

		d, err := p.Cluster.AppsV1().Deployments(p.AppNamespace(app)).Get(context.TODO(), s.Name, am.GetOptions{})
		if err != nil {
			if kerr.IsNotFound(err) {
				continue
			}
			return errors.WithStack(err)
		}

		if d.Annotations[ServiceTriggersOverrideAnnotation] == ServiceTriggersOverrideValueOn && d.Annotations[ServiceTriggersOverrideCRDAnnotation] == TriggersCRDKeda {
			return structs.ErrBadRequest("service %s: scale.autoscale.http can not change while a triggers override is active. Turn the override off in the Console, then deploy again", s.Name)
		}
	}

	return nil
}

func interceptorRouteHosts(r *unstructured.Unstructured) []string {
	hosts := []string{}

	rules, _, _ := unstructured.NestedSlice(r.Object, "spec", "rules")
	for _, rule := range rules {
		if rm, ok := rule.(map[string]interface{}); ok {
			hs, _, _ := unstructured.NestedStringSlice(rm, "hosts")
			hosts = append(hosts, hs...)
		}
	}

	return hosts
}

// releaseTemplateHttpRoutes keeps the route of a service that just dropped the trigger for one more release,
// since the router can keep sending requests to it for a few seconds after the ingress changes.
func (p *Provider) releaseTemplateHttpRoutes(a *structs.App, m, active *manifest.Manifest) ([][]byte, error) {
	items := [][]byte{}

	for i := range m.Services {
		s := &m.Services[i]
		routed := s
		hosts := p.httpHosts(a.Name, s)

		if !p.httpAutoscaled(s) {
			if active == nil || s.Port.Port == 0 {
				continue
			}
			if _, err := m.Service(manifest.HttpServiceName(s.Name)); err == nil {
				continue
			}
			previous, err := active.Service(s.Name)
			if err != nil || !p.httpAutoscaled(previous) {
				continue
			}
			routed = previous

			// A host it did not have before may belong to a route in another app.
			had := p.httpHosts(a.Name, previous)
			hosts = slices.DeleteFunc(hosts, func(h string) bool { return !slices.Contains(had, h) })
		}

		h := routed.Scale.Autoscale.Http

		concurrency := h.Concurrency
		if concurrency == 0 {
			// A request rate alone reads as idle while long requests are still open.
			concurrency = math.MaxInt32
		}

		data, err := p.RenderTemplate("app/http-route", map[string]interface{}{
			"App":              a.Name,
			"Concurrency":      concurrency,
			"Hosts":            slices.Collect(slices.Chunk(hosts, httpHostsPerRule)),
			"Name":             manifest.HttpServiceName(s.Name),
			"Namespace":        p.AppNamespace(a.Name),
			"Rack":             p.Name,
			"ReadinessTimeout": max(s.Timeout-1, 1),
			"RequestRate":      h.RequestRate,
			"Service":          s,
		})
		if err != nil {
			return nil, errors.WithStack(err)
		}

		items = append(items, data)
	}

	return items, nil
}

// httpTrigger carries values the add-on does not read: KEDA only rebuilds the HPA when the ScaledObject changes.
func httpTrigger(s *manifest.Service, release string) kedav1alpha1.ScaleTriggers {
	return kedav1alpha1.ScaleTriggers{
		Type: "external-push",
		Name: "convox-http",
		Metadata: map[string]string{
			"scalerAddress":    httpScalerAddress,
			"interceptorRoute": s.Name,
			"concurrency":      fmt.Sprint(s.Scale.Autoscale.Http.Concurrency),
			"requestRate":      fmt.Sprint(s.Scale.Autoscale.Http.RequestRate),
			"release":          release,
		},
	}
}

// restartHttpCooldown keeps a service running when the http trigger joins an existing ScaledObject,
// which KEDA would otherwise stop before the first request is counted.
func (p *Provider) restartHttpCooldown(app string, m, active *manifest.Manifest) error {
	if active == nil {
		return nil
	}

	patch := fmt.Appendf(nil, `{"status":{"lastActiveTime":%q}}`, time.Now().UTC().Format(time.RFC3339))

	for i := range m.Services {
		s := &m.Services[i]

		previous, err := active.Service(s.Name)
		if err != nil || !p.httpAutoscaled(s) || p.httpAutoscaled(previous) {
			continue
		}

		_, err = p.DynamicClient.Resource(scaledObjectGVR).Namespace(p.AppNamespace(app)).Patch(context.TODO(), s.Name, types.MergePatchType, patch, am.PatchOptions{}, "status")
		if err != nil && !kerr.IsNotFound(err) {
			return errors.WithStack(err)
		}
	}

	return nil
}

func (p *Provider) autoscaleTriggers(app string, s *manifest.Service, promURL, release string) []kedav1alpha1.ScaleTriggers {
	triggers := []kedav1alpha1.ScaleTriggers{}

	if s.Scale.Autoscale.IsEnabled() {
		for _, t := range s.Scale.Autoscale.BuildTriggers(app, s.Name, promURL) {
			if strings.HasPrefix(t.Name, "convox-") && t.Type == "prometheus" && t.Metadata["serverAddress"] == "" {
				continue
			}
			triggers = append(triggers, t)
		}
	}

	if p.httpAutoscaled(s) {
		triggers = append(triggers, httpTrigger(s, release))
	}

	if s.Scale.Keda != nil {
		triggers = append(triggers, s.Scale.Keda.Triggers...)
	}

	return triggers
}

func interceptorLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/component": "interceptor",
		"app.kubernetes.io/name":      "http-add-on",
	}
}

func interceptorPeer() networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		NamespaceSelector: &am.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": kedaNamespace}},
		PodSelector:       &am.LabelSelector{MatchLabels: interceptorLabels()},
	}
}

// reconcileInterceptorPolicy closes the interceptor to app pods, which could otherwise use it to reach a service in another app.
func (p *Provider) reconcileInterceptorPolicy(ctx context.Context) error {
	if !p.IsKedaHttpEnabled {
		return nil
	}

	if !p.NetworkPolicyEnabled {
		return p.removeNetworkIsolationPolicy(ctx, kedaNamespace)
	}

	np := networkIsolationPolicy(kedaNamespace, p.Namespace, p.Name, "")
	np.Spec.PodSelector = am.LabelSelector{MatchLabels: interceptorLabels()}

	_, err := p.ensureNetworkPolicy(ctx, np)

	return err
}
