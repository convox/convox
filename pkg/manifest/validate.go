package manifest

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	ValidNameDescription = "must contain only lowercase alphanumeric and dashes"
)

var (
	NameValidator         = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	prometheusMetricNameR = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
)

func (m *Manifest) validate() []error {
	errs := []error{}

	for i := range m.Configs {
		if err := m.Configs[i].Validate(); err != nil {
			errs = append(errs, err)
			break
		}
	}

	errs = append(errs, m.validateBalancers()...)
	errs = append(errs, m.validateBudget()...)
	errs = append(errs, m.validateEnv()...)
	errs = append(errs, m.validateLabels()...)
	errs = append(errs, m.validateResources()...)
	errs = append(errs, m.validateServices()...)
	errs = append(errs, m.validateTimers()...)

	return errs
}

func (m *Manifest) validateBalancers() []error {
	errs := []error{}

	for _, b := range m.Balancers {
		if len(b.Ports) == 0 {
			errs = append(errs, fmt.Errorf("balancer %s has no ports", b.Name))
		}

		if b.Service == "" {
			errs = append(errs, fmt.Errorf("balancer %s has blank service", b.Name))
		} else {
			serviceFound := false

			for _, s := range m.Services {
				if s.Name == b.Service {
					serviceFound = true
					break
				}
			}

			if !serviceFound {
				errs = append(errs, fmt.Errorf("balancer %s refers to unknown service %s", b.Name, b.Service))
			}
		}

		for _, w := range b.Whitelist {
			if _, _, err := net.ParseCIDR(w); err != nil {
				errs = append(errs, fmt.Errorf("balancer %s whitelist %s is not a valid cidr range", b.Name, w))
			}
		}

		for _, a := range b.Annotations {
			if !strings.Contains(a, "=") {
				errs = append(errs, fmt.Errorf("balancer %s annotation %s must be in key=value format", b.Name, a))
			}
		}

		seen := map[int]bool{}
		tcp := false
		udp := false

		for _, p := range b.Ports {
			switch p.Protocol {
			case BalancerProtocolUdp:
				udp = true
			case "", BalancerProtocolTcp:
				tcp = true
			case BalancerProtocolTcpUdp:
				tcp = true
				udp = true

				if !b.AwsLoadBalancerController {
					errs = append(errs, fmt.Errorf("balancer %s port %d uses protocol TCP_UDP, which requires awsLoadBalancerController: true", b.Name, p.Source))
				}

				if p.Target == 0 {
					errs = append(errs, fmt.Errorf("balancer %s port %d uses protocol TCP_UDP and must set a target port", b.Name, p.Source))
				}
			default:
				errs = append(errs, fmt.Errorf("balancer %s port %d has unsupported protocol %s", b.Name, p.Source, p.Protocol))
			}

			if b.AwsLoadBalancerController && seen[p.Source] {
				errs = append(errs, fmt.Errorf("balancer %s declares port %d more than once, use protocol: TCP_UDP on a single entry to serve both protocols on one port number", b.Name, p.Source))
			}

			seen[p.Source] = true
		}

		if b.AwsLoadBalancerController && udp && !tcp {
			annotations := b.AnnotationsMap()
			_, hasPort := annotations["service.beta.kubernetes.io/aws-load-balancer-healthcheck-port"]
			_, hasProtocol := annotations["service.beta.kubernetes.io/aws-load-balancer-healthcheck-protocol"]

			if !hasPort && !hasProtocol {
				errs = append(errs, fmt.Errorf("balancer %s has UDP ports and no TCP port, set service.beta.kubernetes.io/aws-load-balancer-healthcheck-port in annotations", b.Name))
			}
		}
	}

	return errs
}

func (m *Manifest) validateEnv() []error {
	errs := []error{}

	for _, s := range m.Services {
		if _, err := m.ServiceEnvironment(s.Name); err != nil {
			errs = append(errs, err)
		}
	}

	return errs
}

func (m *Manifest) validateResources() []error {
	errs := []error{}

	for _, r := range m.Resources {
		if !NameValidator.MatchString(r.Name) {
			errs = append(errs, fmt.Errorf("resource name %s invalid, %s", r.Name, ValidNameDescription))
		} else if strings.HasSuffix(ResourceObjectName(r.Name), "-") {
			errs = append(errs, fmt.Errorf("resource name %s invalid, must not end with a dash after digits are removed", r.Name))
		}

		if strings.TrimSpace(r.Type) == "" {
			errs = append(errs, fmt.Errorf("resource %q has blank type", r.Name))
		}

		switch r.Provider {
		case "", ResourceProviderAws, ResourceProviderContainer:
		default:
			errs = append(errs, fmt.Errorf("resource %q has unknown provider %q", r.Name, r.Provider))
		}

		for _, o := range r.unsupportedOptions() {
			errs = append(errs, fmt.Errorf("resource %q: option %q is not supported for memcached", r.Name, o))
		}
	}

	return errs
}

func (m *Manifest) validateServices() []error {
	errs := []error{}

	configMap := map[string]struct{}{}
	for i := range m.Configs {
		configMap[m.Configs[i].Id] = struct{}{}
	}
	serviceNames := map[string]struct{}{}
	for i := range m.Services {
		serviceNames[m.Services[i].Name] = struct{}{}
	}

	for _, s := range m.Services {
		if !NameValidator.MatchString(s.Name) {
			errs = append(errs, fmt.Errorf("service name %s invalid, %s", s.Name, ValidNameDescription))
		}

		if s.Deployment.Minimum < 0 {
			errs = append(errs, fmt.Errorf("service %s deployment minimum can not be less than 0", s.Name))
		}

		if s.Deployment.Minimum > 100 {
			errs = append(errs, fmt.Errorf("service %s deployment minimum can not be greater than 100", s.Name))
		}

		if s.Deployment.Maximum < 100 {
			errs = append(errs, fmt.Errorf("service %s deployment maximum can not be less than 100", s.Name))
		}

		if s.Deployment.Maximum > 200 {
			errs = append(errs, fmt.Errorf("service %s deployment maximum can not be greater than 200", s.Name))
		}

		if s.Deployment.ProgressDeadline != 0 && (s.Deployment.ProgressDeadline < ProgressDeadlineFloor || s.Deployment.ProgressDeadline > ProgressDeadlineCeiling) {
			errs = append(errs, fmt.Errorf("service %s deployment progressDeadline must be 0 or between %d and %d seconds", s.Name, ProgressDeadlineFloor, ProgressDeadlineCeiling))
		}

		if s.Deployment.CrashRestartLimit < -1 {
			errs = append(errs, fmt.Errorf("service %s deployment crashRestartLimit must be -1 to disable, 0 to inherit the rack default, or a positive number of restarts", s.Name))
		}

		if s.Internal && s.InternalRouter {
			errs = append(errs, fmt.Errorf("service %s can not have both internal and internalRouter set as true", s.Name))
		}

		if strings.HasPrefix(s.Health.GrpcService, "/") {
			errs = append(errs, fmt.Errorf("service %s health grpcService must be a grpc service name such as myapp.v1.Greeter, not a path", s.Name))
		}

		if strings.HasPrefix(s.Liveness.GrpcService, "/") {
			errs = append(errs, fmt.Errorf("service %s liveness grpcService must be a grpc service name such as myapp.v1.Greeter, not a path", s.Name))
		}

		if s.Liveness.GrpcService != "" && s.Liveness.GrpcService == s.Health.GrpcService {
			fmt.Fprintf(os.Stderr,
				"WARNING: service %q: liveness grpcService matches health grpcService; setting that name NOT_SERVING fails the liveness probe and restarts the container instead of draining it\n",
				s.Name)
		}

		if s.Agent.Enabled && s.SpreadAcrossZones {
			errs = append(errs, fmt.Errorf("service %s can not set spreadAcrossZones when agent is enabled", s.Name))
		}

		switch s.SpreadAcrossNodes {
		case "", SpreadAcrossNodesBalanced, SpreadAcrossNodesOnePerNode:
		default:
			errs = append(errs, fmt.Errorf("service %s spreadAcrossNodes must be one of %q, %q; got %q", s.Name, SpreadAcrossNodesBalanced, SpreadAcrossNodesOnePerNode, s.SpreadAcrossNodes))
		}

		if s.Agent.Enabled && s.SpreadAcrossNodes != "" {
			errs = append(errs, fmt.Errorf("service %s can not set spreadAcrossNodes when agent is enabled", s.Name))
		}

		for _, r := range s.ResourcesName() {
			if _, err := m.Resource(r); err != nil {
				if strings.HasPrefix(err.Error(), "no such resource") {
					errs = append(errs, fmt.Errorf("service %s references a resource that does not exist: %s", s.Name, r))
				}
			}
		}

		claimIds := map[string]bool{}
		filestoreIds := map[string]bool{}
		tokenIds := map[string]bool{}

		for i := range s.VolumeOptions {
			if err := s.VolumeOptions[i].Validate(); err != nil {
				errs = append(errs, err)
			}
			if fs := s.VolumeOptions[i].GcpFilestore; fs != nil {
				if filestoreIds[fs.Id] {
					errs = append(errs, fmt.Errorf("service %s: duplicate gcpFilestore id %s", s.Name, fs.Id))
				}
				if len(s.Name)+len(fs.Id) > 52 {
					errs = append(errs, fmt.Errorf("service %s: gcpFilestore id %s is too long, the service name and id together must be 52 characters or fewer", s.Name, fs.Id))
				}
				filestoreIds[fs.Id] = true
			}
			if token := s.VolumeOptions[i].ServiceAccountToken; token != nil {
				if tokenIds[token.Id] {
					errs = append(errs, fmt.Errorf("service %s: duplicate serviceAccountToken id %s", s.Name, token.Id))
				}
				tokenIds[token.Id] = true
			}
			claim := s.VolumeOptions[i].PersistentVolumeClaim
			if claim == nil {
				continue
			}
			if !s.Stateful {
				errs = append(errs, fmt.Errorf("service %s: persistentVolumeClaim requires stateful: true", s.Name))
			}
			if claimIds[claim.Id] {
				errs = append(errs, fmt.Errorf("service %s: duplicate persistentVolumeClaim id %s", s.Name, claim.Id))
			}
			claimIds[claim.Id] = true
		}

		if s.Scale.Autoscale != nil && s.Scale.Autoscale.Http != nil && !s.Agent.Enabled {
			httpName := HttpServiceName(s.Name)
			if len(httpName) > 63 {
				errs = append(errs, fmt.Errorf("service %s: the name of a service with scale.autoscale.http must be 58 characters or fewer", s.Name))
			}
			if _, exists := serviceNames[httpName]; exists {
				errs = append(errs, fmt.Errorf("service %s: generated service name %s conflicts with another service", s.Name, httpName))
			}
		}

		if s.Stateful {
			headlessName := s.Name + "-headless"
			if len(headlessName) > 63 {
				errs = append(errs, fmt.Errorf("service %s: stateful service name must be 54 characters or fewer", s.Name))
			}
			if _, exists := serviceNames[headlessName]; exists {
				errs = append(errs, fmt.Errorf("service %s: generated headless service name %s conflicts with another service", s.Name, headlessName))
			}
			if len(claimIds) == 0 {
				errs = append(errs, fmt.Errorf("service %s: stateful services require a persistentVolumeClaim", s.Name))
			}
			if s.Agent.Enabled {
				errs = append(errs, fmt.Errorf("service %s: stateful services can not run as agents", s.Name))
			}
			if s.Scale.Count.Min != s.Scale.Count.Max || s.Scale.Autoscale.IsEnabled() || s.Scale.IsKedaEnabled() {
				errs = append(errs, fmt.Errorf("service %s: stateful services require a fixed scale count", s.Name))
			}
			if s.Scale.VPA != nil {
				errs = append(errs, fmt.Errorf("service %s: stateful services do not support vpa", s.Name))
			}
			switch s.PodManagementPolicy {
			case "", "OrderedReady", "Parallel":
			default:
				errs = append(errs, fmt.Errorf("service %s: podManagementPolicy must be OrderedReady or Parallel", s.Name))
			}
		} else if s.PodManagementPolicy != "" {
			errs = append(errs, fmt.Errorf("service %s: podManagementPolicy requires stateful: true", s.Name))
		}
		errs = append(errs, validateTokenMounts("service "+s.Name+":", s.VolumeOptions, s.ConfigMounts)...)

		if s.InitContainer != nil {
			errs = append(errs, validateTokenMounts("service "+s.Name+": initContainer", s.InitContainer.VolumeOptions, s.InitContainer.ConfigMounts)...)

			for i := range s.InitContainer.VolumeOptions {
				if fs := s.InitContainer.VolumeOptions[i].GcpFilestore; fs != nil && !filestoreIds[fs.Id] {
					errs = append(errs, fmt.Errorf("service %s: initContainer gcpFilestore id %s is not declared in volumeOptions", s.Name, fs.Id))
				}
				if token := s.InitContainer.VolumeOptions[i].ServiceAccountToken; token != nil {
					if !tokenIds[token.Id] {
						errs = append(errs, fmt.Errorf("service %s: initContainer serviceAccountToken id %s is not declared in volumeOptions", s.Name, token.Id))
					}
					if err := token.validateMountPath(); err != nil {
						errs = append(errs, fmt.Errorf("service %s: initContainer %s", s.Name, err))
					}
				}
				claim := s.InitContainer.VolumeOptions[i].PersistentVolumeClaim
				if claim == nil {
					continue
				}
				if !s.Stateful {
					errs = append(errs, fmt.Errorf("service %s: initContainer persistentVolumeClaim requires stateful: true", s.Name))
					continue
				}
				if !claimIds[claim.Id] {
					errs = append(errs, fmt.Errorf("service %s: initContainer persistentVolumeClaim id %s is not declared in volumeOptions", s.Name, claim.Id))
				}
				if claim.MountPath == "" {
					errs = append(errs, fmt.Errorf("service %s: initContainer persistentVolumeClaim.mountPath is required", s.Name))
				}
			}
		}

		if err := s.SecurityContext.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("service %s: %s", s.Name, err))
		}

		seenRegistries := map[string]int{}
		for i := range s.ImagePullSecrets {
			if err := s.ImagePullSecrets[i].Validate(); err != nil {
				errs = append(errs, fmt.Errorf("service %s imagePullSecrets[%d]: %s", s.Name, i, err))
				continue
			}
			reg := strings.ToLower(s.ImagePullSecrets[i].Registry)
			if prev, has := seenRegistries[reg]; has {
				errs = append(errs, fmt.Errorf("service %s imagePullSecrets[%d]: duplicate registry %q (also declared at index %d); each registry may be declared at most once per service", s.Name, i, s.ImagePullSecrets[i].Registry, prev))
				continue
			}
			seenRegistries[reg] = i
		}

		for i := range s.ConfigMounts {
			cm := &s.ConfigMounts[i]
			if err := cm.Validate(); err != nil {
				errs = append(errs, err)
			}

			if _, has := configMap[cm.Id]; !has {
				errs = append(errs, fmt.Errorf("config id: '%s' not found", cm.Id))
			}
		}

		errs = append(errs, validateServiceScale(&s)...)
	}
	return errs
}

func validateTokenMounts(owner string, vos []VolumeOption, cms ConfigMounts) []error {
	var errs []error

	seen := map[string]bool{}

	for _, vo := range vos {
		if vo.ServiceAccountToken == nil {
			continue
		}

		dir := path.Clean(vo.ServiceAccountToken.MountPath)

		if seen[dir] {
			errs = append(errs, fmt.Errorf("%s serviceAccountToken.mountPath %s is used more than once", owner, dir))
		}
		seen[dir] = true

		for _, cm := range cms {
			if strings.HasPrefix(path.Join(cm.Dir, cm.Filename), dir+"/") {
				errs = append(errs, fmt.Errorf("%s config mount %s can not be inside serviceAccountToken.mountPath %s", owner, cm.Id, dir))
			}
		}
	}

	return errs
}

func validateServiceScale(s *Service) []error {
	var errs []error

	// agent + scale.autoscale|keda used to hard-fail; demoted to a
	// stderr WARNING so legacy manifests in the wild keep parsing.
	// Early-return stops the function from running the autoscale-aware
	// checks below against a config the runtime will ignore
	// (releaseTemplateServices drops wantsAutoscale for agent services
	// and emits release:agent-autoscale-ignored). Without the
	// early-return, scale.min==max / threshold-range / trigger-name
	// rules would re-fire on already-ignored config.
	if s.Agent.Enabled && (s.Scale.Autoscale.IsEnabled() || s.Scale.IsKedaEnabled()) {
		fmt.Fprintf(os.Stderr,
			"WARNING: service %q: agent runs as DaemonSet; scale.autoscale and scale.keda configuration is ignored. Remove autoscale/keda or set agent:false to use autoscaling.\n",
			s.Name)
		return errs
	}

	// Validate against EFFECTIVE Count (populated by ApplyDefaults from both
	// the legacy scale.count shape and the new scale.min/scale.max pointer
	// shape). Checking pointer-only would let legacy scale.count: 1-5 callers
	// bypass every autoscale-aware rule.
	effMin := s.Scale.Count.Min
	effMax := s.Scale.Count.Max

	if effMin < 0 {
		errs = append(errs, fmt.Errorf("service %s: scale.min must be >= 0", s.Name))
	}
	if effMax < 0 {
		errs = append(errs, fmt.Errorf("service %s: scale.max must be >= 0", s.Name))
	}
	if effMax < effMin {
		errs = append(errs, fmt.Errorf("service %s: scale.max must be >= scale.min", s.Name))
	}

	if k := s.Scale.Keda; k != nil && effMax > effMin && (s.Scale.IsKedaEnabled() || s.Scale.Autoscale.IsEnabled()) {
		if idle := k.IdleReplicaCount; idle != nil && (*idle < 0 || int(*idle) >= max(effMin, 1)) {
			errs = append(errs, fmt.Errorf("service %s: scale.keda.idleReplicaCount must be lower than scale.min, and 0 when scale.min is 0 or 1", s.Name))
		}
		if c := k.InitialCooldownPeriod; c != nil && *c < 0 {
			errs = append(errs, fmt.Errorf("service %s: scale.keda.initialCooldownPeriod must be >= 0", s.Name))
		}
	}
	if s.Scale.IsKedaEnabled() && effMax == effMin && !s.Scale.Autoscale.IsEnabled() {
		fmt.Fprintf(os.Stderr,
			"WARNING: service %q: scale.keda triggers are ignored because scale.count is fixed at %d; set a range such as 0-10 to let KEDA scale this service.\n",
			s.Name, effMin)
	}

	a := s.Scale.Autoscale
	if !a.IsEnabled() {
		return errs
	}

	if effMax < 1 {
		errs = append(errs, fmt.Errorf("service %s: scale.max must be >= 1 when autoscale is enabled", s.Name))
	}
	if effMax == effMin && effMax >= 1 {
		errs = append(errs, fmt.Errorf("service %s: scale.max must be > scale.min when autoscale is enabled (ScaledObject would be a no-op)", s.Name))
	}

	if a.Cpu != nil && invalidPercent(a.Cpu.Threshold) {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.cpu.threshold must be between 1 and 100", s.Name))
	}
	if a.Memory != nil && invalidPercent(a.Memory.Threshold) {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.memory.threshold must be between 1 and 100", s.Name))
	}
	if a.GpuUtilization != nil {
		if invalidPercent(a.GpuUtilization.Threshold) {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.gpuUtilization.threshold must be > 0 and <= 100", s.Name))
		}
		if s.Scale.Gpu.Count == 0 {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.gpuUtilization requires scale.gpu.count >= 1", s.Name))
		}
	}
	if a.QueueDepth != nil {
		if math.IsNaN(a.QueueDepth.Threshold) || a.QueueDepth.Threshold <= 0 {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.queueDepth.threshold must be > 0", s.Name))
		}
	}

	errs = append(errs, validateAutoscaleHttp(s)...)

	errs = append(errs, validateAutoscaleMode(s.Name, "cpu", a.Cpu)...)
	errs = append(errs, validateAutoscaleMode(s.Name, "memory", a.Memory)...)
	errs = append(errs, validateAutoscaleMode(s.Name, "gpuUtilization", a.GpuUtilization)...)
	errs = append(errs, validateAutoscaleMode(s.Name, "queueDepth", a.QueueDepth)...)

	for i, trig := range a.Custom {
		if trig.Name != "" && !NameValidator.MatchString(trig.Name) {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.custom[%d].name %q invalid, %s", s.Name, i, trig.Name, ValidNameDescription))
		}
		if strings.HasPrefix(strings.ToLower(trig.Name), "convox-") {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.custom[%d].name: %q uses reserved prefix 'convox-'", s.Name, i, trig.Name))
		}
		if trig.AuthenticationRef != nil && trig.AuthenticationRef.Kind == "ClusterTriggerAuthentication" {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.custom[%d].authenticationRef.kind: ClusterTriggerAuthentication is not permitted", s.Name, i))
		}
	}

	if effMin == 0 && !autoscaleCanScaleToZero(a, s.Scale.Keda) {
		errs = append(errs, fmt.Errorf(
			"service %s: scale.min: 0 combined with only always-active autoscale triggers (cpu/memory) will never scale to zero; "+
				"add scale.autoscale.http, scale.autoscale.queueDepth, scale.autoscale.gpuUtilization, or a scale.autoscale.custom[] trigger such as prometheus or cron, "+
				"or raise scale.min to 1",
			s.Name,
		))
	}

	return errs
}

func invalidPercent(v float64) bool {
	return math.IsNaN(v) || v <= 0 || v > 100
}

// KEDA keeps a ScaledObject active while every trigger is cpu or memory, so it never reaches zero.
func autoscaleCanScaleToZero(a *ServiceAutoscale, k *ServiceScaleKeda) bool {
	if a == nil {
		return false
	}
	if a.GpuUtilization != nil || a.QueueDepth != nil || a.Http != nil {
		return true
	}
	triggers := a.Custom
	if k != nil {
		triggers = slices.Concat(a.Custom, k.Triggers)
	}
	for i := range triggers {
		t := strings.ToLower(triggers[i].Type)
		if t != "cpu" && t != "memory" {
			return true
		}
	}
	return false
}

func validateAutoscaleHttp(s *Service) []error {
	h := s.Scale.Autoscale.Http
	if h == nil {
		return nil
	}

	var errs []error

	switch {
	case min(h.Concurrency, h.RequestRate) < 0 || max(h.Concurrency, h.RequestRate) > math.MaxInt32:
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http.concurrency and requestRate must be between 1 and %d", s.Name, math.MaxInt32))
	case h.Concurrency == 0 && h.RequestRate == 0:
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http requires concurrency or requestRate", s.Name))
	}

	if s.Port.Port == 0 {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http requires port", s.Name))
	} else if !strings.EqualFold(s.Port.Scheme, "http") {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http requires an http port, got %s", s.Name, strings.ToLower(s.Port.Scheme)))
	}

	if s.Sticky {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http can not be used with sticky", s.Name))
	}

	ans := s.IngressAnnotationsMap()
	for _, k := range []string{"nginx.ingress.kubernetes.io/server-alias", "nginx.ingress.kubernetes.io/upstream-vhost"} {
		if _, ok := ans[k]; ok {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.http can not be used with ingressAnnotations %s", s.Name, k))
		}
	}

	return errs
}

func validateAutoscaleMode(service, field string, t *AutoscaleMode) []error {
	if t == nil {
		return nil
	}
	var errs []error
	if t.PrometheusUrl != "" {
		if err := validatePrometheusURL(t.PrometheusUrl); err != nil {
			errs = append(errs, fmt.Errorf("service %s: scale.autoscale.%s.prometheusUrl %s", service, field, err))
		}
	}
	if t.MetricName != "" && !prometheusMetricNameR.MatchString(t.MetricName) {
		errs = append(errs, fmt.Errorf("service %s: scale.autoscale.%s.metricName %q must match %s", service, field, t.MetricName, prometheusMetricNameR.String()))
	}
	return errs
}

func validatePrometheusURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("is not a valid URL: %s", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("must use http or https scheme, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("must include a host")
	}
	return nil
}

func (m *Manifest) validateTimers() []error {
	errs := []error{}

	for _, t := range m.Timers {
		if !NameValidator.MatchString(t.Name) {
			errs = append(errs, fmt.Errorf("timer name %s invalid, %s", t.Name, ValidNameDescription))
		}

		if _, err := m.Service(t.Service); err != nil {
			if strings.HasPrefix(err.Error(), "no such service") {
				errs = append(errs, fmt.Errorf("timer %s references a service that does not exist: %s", t.Name, t.Service))
			}
		}

		if strings.Contains(t.Schedule, "?") {
			errs = append(errs, fmt.Errorf("timer %s invalid, schedule cannot contain ?", t.Name))
		}
	}

	return errs
}

// validateBudget enforces the cross-field rules on the manifest budget
// block. Rule 3 and pricingAdjustment only print a warning to stderr.
func (m *Manifest) validateBudget() []error {
	b := m.Budget
	errs := []error{}

	if b.PricingAdjustment != 0 {
		fmt.Fprintln(os.Stderr, "WARNING: budget.pricingAdjustment in convox.yml is not read; set it with convox budget set --pricing-adjustment")
	}

	if b.ShutdownGracePeriod != "" {
		fmt.Fprintln(os.Stderr, "WARNING: budget.shutdownGracePeriod in convox.yml has no effect; auto-shutdown uses each service's termination.grace")
	}

	// Skip the entire pass when no budget block is configured. This
	// preserves backward compatibility -- manifests that never declare
	// budget see zero behavior change.
	if b.AtCapAction == "" && b.MonthlyCapUsd == 0 && b.AtCapWebhookUrl == "" &&
		len(b.NeverAutoShutdown) == 0 && b.ShutdownOrder == "" &&
		b.NotifyBeforeMinutes == 0 && b.ShutdownGracePeriod == "" &&
		b.RecoveryMode == "" {
		return errs
	}

	if b.AtCapAction != "" {
		switch b.AtCapAction {
		case "alert-only", "block-new-deploys", "auto-shutdown":
		default:
			errs = append(errs, fmt.Errorf(
				"budget.atCapAction must be one of %q, %q, %q; got %q",
				"alert-only", "block-new-deploys", "auto-shutdown", b.AtCapAction))
		}
	}

	autoShutdown := b.AtCapAction == "auto-shutdown"

	// Rule 2: refuse auto-shutdown without monthlyCapUsd > 0
	if autoShutdown && !(b.MonthlyCapUsd > 0) {
		errs = append(errs, fmt.Errorf(
			"budget.atCapAction %q requires budget.monthlyCapUsd > 0; cannot shut down on cap breach without a cap",
			"auto-shutdown"))
	}

	// Rule 3 (WARN only): unknown service in neverAutoShutdown
	if len(b.NeverAutoShutdown) > 0 {
		known := map[string]bool{}
		for i := range m.Services {
			known[m.Services[i].Name] = true
		}
		for _, name := range b.NeverAutoShutdown {
			if !known[name] {
				fmt.Fprintf(os.Stderr,
					"WARNING: budget.neverAutoShutdown contains %q which is not a service in this manifest; ignoring at runtime\n",
					name)
			}
		}
	}

	// Rule 4: notifyBeforeMinutes range
	if b.NotifyBeforeMinutes != 0 {
		if b.NotifyBeforeMinutes < 5 || b.NotifyBeforeMinutes > 1440 {
			errs = append(errs, fmt.Errorf(
				"budget.notifyBeforeMinutes must be between 5 and 1440; got %d",
				b.NotifyBeforeMinutes))
		}
	}

	// Rule 5/6: shutdownGracePeriod parse + range
	if strings.TrimSpace(b.ShutdownGracePeriod) != "" {
		d, err := time.ParseDuration(b.ShutdownGracePeriod)
		if err != nil {
			errs = append(errs, fmt.Errorf(
				"budget.shutdownGracePeriod must be a Go duration string (e.g. %q, %q); got %q",
				"5m", "30s", b.ShutdownGracePeriod))
		} else {
			if d < 0 || d > time.Hour {
				errs = append(errs, fmt.Errorf(
					"budget.shutdownGracePeriod must be between 0s and 1h; got %s",
					b.ShutdownGracePeriod))
			}
		}
	}

	// Rule 7/7a: shutdownOrder enum
	if b.ShutdownOrder != "" {
		switch b.ShutdownOrder {
		case "largest-cost", "newest":
		case "priority-annotation":
			errs = append(errs, fmt.Errorf(
				"budget.shutdownOrder %q reserved for a future release; use %q or %q",
				"priority-annotation", "largest-cost", "newest"))
		default:
			errs = append(errs, fmt.Errorf(
				"budget.shutdownOrder must be one of %q, %q; got %q",
				"largest-cost", "newest", b.ShutdownOrder))
		}
	}

	// Rule 8/9: recoveryMode enum
	if b.RecoveryMode != "" {
		switch b.RecoveryMode {
		case "auto-on-reset", "manual":
		case "scheduled":
			errs = append(errs, fmt.Errorf(
				"budget.recoveryMode %q reserved for 3.25.0; use %q or %q",
				"scheduled", "auto-on-reset", "manual"))
		default:
			errs = append(errs, fmt.Errorf(
				"budget.recoveryMode must be one of %q, %q; got %q",
				"auto-on-reset", "manual", b.RecoveryMode))
		}
	}

	if autoShutdown {
		// Rule 10a: timer-only (no services)
		if len(m.Services) == 0 {
			errs = append(errs, fmt.Errorf(
				"budget.atCapAction %q requires at least one service in the services block; timer-only apps cannot be auto-shut. Use %q or remove auto-shutdown.",
				"auto-shutdown", "block-new-deploys"))
		} else {
			// Rule 10: every service exempt. Exempt entries that do not
			// match a service name (rule 3) are silently skipped at
			// runtime, so they do not count toward "all eligible
			// excluded" here.
			exempt := map[string]bool{}
			knownService := map[string]bool{}
			for i := range m.Services {
				knownService[m.Services[i].Name] = true
			}
			for _, s := range b.NeverAutoShutdown {
				if knownService[s] {
					exempt[s] = true
				}
			}
			anyEligible := false
			for i := range m.Services {
				if !exempt[m.Services[i].Name] {
					anyEligible = true
					break
				}
			}
			if !anyEligible {
				errs = append(errs, fmt.Errorf(
					"budget.atCapAction %q with all services listed in neverAutoShutdown leaves no services eligible; either remove a service from neverAutoShutdown or use atCapAction %q",
					"auto-shutdown", "block-new-deploys"))
			}
		}
	}

	return errs
}

var tenantDeniedIngressAnnotation = regexp.MustCompile(`^nginx\.ingress\.kubernetes\.io/(.+-snippet|canary|canary-.+|auth-url|mirror-.+)$`)

// ValidateTenantIngressAnnotations rejects ingress annotations a tenant may not set on a shared router.
func (m *Manifest) ValidateTenantIngressAnnotations() error {
	messages := []string{}

	for i := range m.Services {
		name := m.Services[i].Name

		for _, a := range m.Services[i].IngressAnnotations {
			key := strings.TrimSpace(a.Key)

			if len(validation.IsQualifiedName(strings.ToLower(key))) > 0 {
				messages = append(messages, fmt.Sprintf("service %s: ingressAnnotations key %q is not a valid annotation key", name, a.Key))
				continue
			}

			if tenantDeniedIngressAnnotation.MatchString(strings.ToLower(key)) {
				messages = append(messages, fmt.Sprintf("service %s: ingress annotation %s is not supported on this rack", name, key))
			}
		}
	}

	if len(messages) > 0 {
		return fmt.Errorf("validation errors:\n%s", strings.Join(messages, "\n"))
	}

	return nil
}
