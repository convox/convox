package manifest

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/convox/convox/pkg/options"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	autoscaling "k8s.io/api/autoscaling/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	vpav1 "k8s.io/autoscaler/vertical-pod-autoscaler/pkg/apis/autoscaling.k8s.io/v1"
)

const (
	PVCAccessModeReadWriteOnce = "ReadWriteOnce"
	PVCAccessModeReadOnlyMany  = "ReadOnlyMany"
	PVCAccessModeReadWriteMany = "ReadWriteMany"
)

const (
	SpreadAcrossNodesBalanced   = "balanced"
	SpreadAcrossNodesOnePerNode = "one-per-node"
)

type Service struct {
	Name string `yaml:"-"`

	Agent              ServiceAgent             `yaml:"agent,omitempty"`
	Annotations        Annotations              `yaml:"annotations,omitempty"`
	Build              ServiceBuild             `yaml:"build,omitempty"`
	Certificate        Certificate              `yaml:"certificate,omitempty"`
	Command            string                   `yaml:"command,omitempty"`
	ConfigMounts       ConfigMounts             `yaml:"configMounts,omitempty"`
	Deployment         ServiceDeployment        `yaml:"deployment,omitempty"`
	DnsConfig          ServiceDnsConfig         `yaml:"dnsConfig,omitempty"`
	Domains            ServiceDomains           `yaml:"domain,omitempty"`
	Drain              int                      `yaml:"drain,omitempty"`
	DisableHostUsers   bool                     `yaml:"disableHostUsers,omitempty"`
	Environment        Environment              `yaml:"environment,omitempty"`
	GrpcHealthEnabled  bool                     `yaml:"grpcHealthEnabled,omitempty"`
	Health             ServiceHealth            `yaml:"health,omitempty"`
	Liveness           ServiceLiveness          `yaml:"liveness,omitempty"`
	StartupProbe       ServiceStartupProbe      `yaml:"startupProbe,omitempty"`
	Image              string                   `yaml:"image,omitempty"`
	ImagePullSecrets   []ServiceImagePullSecret `yaml:"imagePullSecrets,omitempty" json:"imagePullSecrets,omitempty"`
	Init               bool                     `yaml:"init,omitempty"`
	InitContainer      *InitContainer           `yaml:"initContainer,omitempty"`
	Internal           bool                     `yaml:"internal,omitempty"`
	InternalRouter     bool                     `yaml:"internalRouter,omitempty"`
	IngressAnnotations Annotations              `yaml:"ingressAnnotations,omitempty"`
	Labels             Labels                   `yaml:"labels,omitempty"`
	NodeAffinityLabels Affinities               `yaml:"nodeAffinityLabels,omitempty"`
	NodeSelectorLabels Labels                   `yaml:"nodeSelectorLabels,omitempty"`
	SpreadAcrossZones  bool                     `yaml:"spreadAcrossZones,omitempty"`
	SpreadAcrossNodes  string                   `yaml:"spreadAcrossNodes,omitempty"`
	Lifecycle          ServiceLifecycle         `yaml:"lifecycle,omitempty"`
	Port               ServicePortScheme        `yaml:"port,omitempty"`
	Ports              []ServicePortProtocol    `yaml:"ports,omitempty"`
	Privileged         bool                     `yaml:"privileged,omitempty"`
	Resources          []string                 `yaml:"resources,omitempty"`
	SecurityContext    ServiceSecurityContext   `yaml:"securityContext,omitempty"`
	Scale              ServiceScale             `yaml:"scale,omitempty"`
	Singleton          bool                     `yaml:"singleton,omitempty"`
	Stateful           bool                     `yaml:"stateful,omitempty"`
	Sticky             bool                     `yaml:"sticky,omitempty"`
	Termination        ServiceTermination       `yaml:"termination,omitempty"`
	Test               string                   `yaml:"test,omitempty"`
	Timeout            int                      `yaml:"timeout,omitempty"`
	Tls                ServiceTls               `yaml:"tls,omitempty"`
	Volumes            []string                 `yaml:"volumes,omitempty"`
	VolumeOptions      []VolumeOption           `yaml:"volumeOptions,omitempty"`
	Whitelist          string                   `yaml:"whitelist,omitempty"`
	AccessControl      AccessControlOptions     `yaml:"accessControl,omitempty"`

	PodManagementPolicy string `yaml:"podManagementPolicy,omitempty"`
}

// ServiceImagePullSecret declares a private-registry credential for pulling a
// service's container image. Password is the literal credential (quick-test
// path). PasswordEnv references an app env var holding the credential and is
// the recommended form. Exactly one must be set.
//
// Password is intentionally excluded from JSON marshaling (`json:"-"`) so that
// it cannot leak through any API boundary that encodes Service as JSON. The
// yaml tag keeps Password parseable so users can write `password: literal`
// in convox.yml, but a custom MarshalYAML method strips it on the way back
// out — any code path that yaml.Marshals a Service (tests, future tooling,
// debug dumps) will NOT emit the literal credential.
type ServiceImagePullSecret struct {
	Registry    string `yaml:"registry" json:"registry"`
	Username    string `yaml:"username" json:"username"`
	Password    string `yaml:"password,omitempty" json:"-"`
	PasswordEnv string `yaml:"passwordEnv,omitempty" json:"passwordEnv,omitempty"`
}

// MarshalYAML strips the literal Password from any yaml.Marshal output.
// Parsing (default UnmarshalYAML) is unaffected — the yaml tag still binds
// the field for reads. This is purely an egress guard.
func (s ServiceImagePullSecret) MarshalYAML() (interface{}, error) {
	return struct {
		Registry    string `yaml:"registry"`
		Username    string `yaml:"username"`
		PasswordEnv string `yaml:"passwordEnv,omitempty"`
	}{
		Registry:    s.Registry,
		Username:    s.Username,
		PasswordEnv: s.PasswordEnv,
	}, nil
}

type Affinities []Affinity

type Affinity struct {
	Label  string `yaml:"label"`
	Weight int    `yaml:"weight"`
	Value  string `yaml:"value"`
}

type Annotations []Annotation

type Annotation struct {
	Key   string `yaml:"key"`
	Value string `yaml:"value"`
}

type InitContainer struct {
	Image         string         `yaml:"image,omitempty"`
	Command       string         `yaml:"command,omitempty"`
	VolumeOptions []VolumeOption `yaml:"volumeOptions,omitempty"`
	ConfigMounts  ConfigMounts   `yaml:"configMounts,omitempty"`
}

type VolumeOption struct {
	EmptyDir              *VolumeEmptyDir              `yaml:"emptyDir,omitempty"`
	AwsEfs                *VolumeAwsEfs                `yaml:"awsEfs,omitempty"`
	AzureFiles            *VolumeAzureFiles            `yaml:"azureFiles,omitempty"`
	PersistentVolumeClaim *VolumePersistentVolumeClaim `yaml:"persistentVolumeClaim,omitempty"`
	GcpFilestore          *VolumeGcpFilestore          `yaml:"gcpFilestore,omitempty"`
	ServiceAccountToken   *VolumeServiceAccountToken   `yaml:"serviceAccountToken,omitempty"`
}

func (v VolumeOption) Validate() error {
	if v.EmptyDir != nil {
		if err := v.EmptyDir.Validate(); err != nil {
			return err
		}
	}
	if v.AwsEfs != nil {
		if err := v.AwsEfs.Validate(); err != nil {
			return err
		}
	}
	if v.AzureFiles != nil {
		if err := v.AzureFiles.Validate(); err != nil {
			return err
		}
	}
	if v.PersistentVolumeClaim != nil {
		if err := v.PersistentVolumeClaim.Validate(); err != nil {
			return err
		}
	}
	if v.GcpFilestore != nil {
		if err := v.GcpFilestore.Validate(); err != nil {
			return err
		}
	}
	if v.ServiceAccountToken != nil {
		if err := v.ServiceAccountToken.Validate(); err != nil {
			return err
		}
	}
	return nil
}

type VolumePersistentVolumeClaim struct {
	Id           string `yaml:"id"`
	AccessMode   string `yaml:"accessMode,omitempty"`
	MountPath    string `yaml:"mountPath"`
	Size         string `yaml:"size"`
	StorageClass string `yaml:"storageClass,omitempty"`
}

func (v *VolumePersistentVolumeClaim) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("persistentVolumeClaim.id is required")
	}
	if !NameValidator.MatchString(v.Id) {
		return fmt.Errorf("persistentVolumeClaim.id must match %s", NameValidator.String())
	}
	if len(v.Id) > 59 {
		return fmt.Errorf("persistentVolumeClaim.id must be 59 characters or fewer")
	}
	if v.MountPath == "" {
		return fmt.Errorf("persistentVolumeClaim.mountPath is required")
	}
	if !path.IsAbs(v.MountPath) || path.Clean(v.MountPath) != strings.TrimSuffix(v.MountPath, "/") {
		return fmt.Errorf("persistentVolumeClaim.mountPath must be an absolute path with no . or .. segments")
	}
	if v.StorageClass != "" {
		if errs := validation.IsDNS1123Subdomain(v.StorageClass); len(errs) > 0 {
			return fmt.Errorf("persistentVolumeClaim.storageClass is invalid: %s", strings.Join(errs, ", "))
		}
	}
	qty, err := resource.ParseQuantity(v.Size)
	if err != nil || qty.Sign() <= 0 {
		return fmt.Errorf("persistentVolumeClaim.size is invalid: %s", v.Size)
	}
	if v.AccessMode != "" {
		allowedModes := []string{PVCAccessModeReadOnlyMany, PVCAccessModeReadWriteMany, PVCAccessModeReadWriteOnce}
		if !containsInStringSlice(allowedModes, v.AccessMode) {
			return fmt.Errorf("persistentVolumeClaim.accessMode must be one of these values: %s", strings.Join(allowedModes, ", "))
		}
	}
	return nil
}

type VolumeEmptyDir struct {
	Id        string `yaml:"id"`
	Medium    string `yaml:"medium,omitempty"`
	MountPath string `yaml:"mountPath"`
	SizeLimit string `yaml:"sizeLimit,omitempty"`
}

func (v VolumeEmptyDir) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("emptyDir.id is required")
	}
	if v.MountPath == "" {
		return fmt.Errorf("emptyDir.mountPath is required")
	}
	if v.Medium != "" {
		if v.Medium != "Memory" {
			return fmt.Errorf("emptyDir.medium's allowed values: Memory")
		}
	}
	if v.SizeLimit != "" {
		if _, err := resource.ParseQuantity(v.SizeLimit); err != nil {
			return fmt.Errorf("emptyDir.sizeLimit is not a valid quantity: %v", err)
		}
	}
	return nil
}

type VolumeAwsEfs struct {
	Id string `yaml:"id"`

	AccessMode   string `yaml:"accessMode,omitempty"`
	MountPath    string `yaml:"mountPath"`
	StorageClass string `yaml:"storageClass,omitempty"`
	VolumeHandle string `yaml:"volumeHandle,omitempty"`
}

func (v VolumeAwsEfs) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("awsEfs.id is required")
	}
	if v.MountPath == "" {
		return fmt.Errorf("awsEfs.mountPath is required")
	}

	allowedModes := []string{
		PVCAccessModeReadOnlyMany,
		PVCAccessModeReadWriteMany,
		PVCAccessModeReadWriteOnce,
	}

	if !containsInStringSlice(allowedModes, v.AccessMode) {
		return fmt.Errorf("awsEfs.accessMode must be one of these values: %s", strings.Join(allowedModes, ", "))
	}
	return nil
}

func (v *VolumeAwsEfs) ProcessTemplate(efsFsId, app, service string) {
	if !strings.Contains(v.VolumeHandle, ":") {
		v.VolumeHandle = fmt.Sprintf("%s:%s", efsFsId, v.VolumeHandle)
	}

	v.VolumeHandle = strings.ReplaceAll(v.VolumeHandle, "[APP]", app)
	v.VolumeHandle = strings.ReplaceAll(v.VolumeHandle, "[SERVICE]", service)
}

type VolumeAzureFiles struct {
	Id string `yaml:"id"`

	AccessMode string `yaml:"accessMode,omitempty"`
	MountPath  string `yaml:"mountPath"`
	ShareSize  string `yaml:"shareSize,omitempty"`
}

func (v VolumeAzureFiles) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("azureFiles.id is required")
	}
	if !NameValidator.MatchString(v.Id) {
		return fmt.Errorf("azureFiles.id must match %s", NameValidator.String())
	}
	if v.MountPath == "" {
		return fmt.Errorf("azureFiles.mountPath is required")
	}

	allowedModes := []string{
		PVCAccessModeReadOnlyMany,
		PVCAccessModeReadWriteMany,
		PVCAccessModeReadWriteOnce,
	}

	if !containsInStringSlice(allowedModes, v.AccessMode) {
		return fmt.Errorf("azureFiles.accessMode must be one of these values: %s", strings.Join(allowedModes, ", "))
	}

	if v.ShareSize != "" {
		qty, err := resource.ParseQuantity(v.ShareSize)
		if err != nil {
			return fmt.Errorf("azureFiles.shareSize is invalid: %s", v.ShareSize)
		}
		minQty := resource.MustParse("100Gi")
		if qty.Cmp(minQty) < 0 {
			return fmt.Errorf("azureFiles.shareSize must be at least 100Gi (Azure Premium NFS minimum)")
		}
	}

	return nil
}

type VolumeGcpFilestore struct {
	Id string `yaml:"id"`

	AccessMode string `yaml:"accessMode,omitempty"`
	Capacity   string `yaml:"capacity,omitempty"`
	MountPath  string `yaml:"mountPath"`
}

func (v VolumeGcpFilestore) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("gcpFilestore.id is required")
	}
	if !NameValidator.MatchString(v.Id) {
		return fmt.Errorf("gcpFilestore.id must match %s", NameValidator.String())
	}
	if len(v.Id) > 53 {
		return fmt.Errorf("gcpFilestore.id must be 53 characters or fewer")
	}
	if v.MountPath == "" {
		return fmt.Errorf("gcpFilestore.mountPath is required")
	}
	if !path.IsAbs(v.MountPath) || path.Clean(v.MountPath) != strings.TrimSuffix(v.MountPath, "/") {
		return fmt.Errorf("gcpFilestore.mountPath must be an absolute path with no . or .. segments")
	}

	allowedModes := []string{
		PVCAccessModeReadOnlyMany,
		PVCAccessModeReadWriteMany,
		PVCAccessModeReadWriteOnce,
	}

	if !containsInStringSlice(allowedModes, v.AccessMode) {
		return fmt.Errorf("gcpFilestore.accessMode must be one of these values: %s", strings.Join(allowedModes, ", "))
	}

	if v.Capacity != "" {
		qty, err := resource.ParseQuantity(v.Capacity)
		if err != nil {
			return fmt.Errorf("gcpFilestore.capacity is invalid: %s", v.Capacity)
		}
		minQty := resource.MustParse("1Ti")
		if qty.Cmp(minQty) < 0 {
			return fmt.Errorf("gcpFilestore.capacity must be at least 1Ti (Filestore instance minimum)")
		}
	}

	return nil
}

type VolumeServiceAccountToken struct {
	Id                string `yaml:"id"`
	Audience          string `yaml:"audience"`
	ExpirationSeconds int    `yaml:"expirationSeconds,omitempty"`
	MountPath         string `yaml:"mountPath"`
}

func (v VolumeServiceAccountToken) Validate() error {
	if v.Id == "" {
		return fmt.Errorf("serviceAccountToken.id is required")
	}
	if !NameValidator.MatchString(v.Id) || strings.HasSuffix(v.Id, "-") {
		return fmt.Errorf("serviceAccountToken.id must match %s and not end with a dash", NameValidator.String())
	}
	if len(v.Id) > 59 {
		return fmt.Errorf("serviceAccountToken.id must be 59 characters or fewer")
	}
	if v.Audience == "" {
		return fmt.Errorf("serviceAccountToken.audience is required")
	}
	if strings.ContainsFunc(v.Audience, unicode.IsSpace) {
		return fmt.Errorf("serviceAccountToken.audience must not contain whitespace")
	}
	if v.ExpirationSeconds != 0 && v.ExpirationSeconds < 600 {
		return fmt.Errorf("serviceAccountToken.expirationSeconds must be 600 or more")
	}

	return v.validateMountPath()
}

func (v VolumeServiceAccountToken) validateMountPath() error {
	if v.MountPath == "" {
		return fmt.Errorf("serviceAccountToken.mountPath is required")
	}
	if !path.IsAbs(v.MountPath) || path.Clean(v.MountPath) != strings.TrimSuffix(v.MountPath, "/") {
		return fmt.Errorf("serviceAccountToken.mountPath must be an absolute path with no . or .. segments")
	}

	// Most images link /var/run to /run, so a read-only volume at /run or /run/secrets blocks the mount of the default token.
	p := path.Clean(v.MountPath)
	if p == "/run" || p == "/run/secrets" || strings.HasPrefix(strings.TrimPrefix(p, "/var")+"/", "/run/secrets/kubernetes.io/") {
		return fmt.Errorf("serviceAccountToken.mountPath can not be /run, /run/secrets or inside /var/run/secrets/kubernetes.io, use a directory such as /var/run/secrets/tokens")
	}

	return nil
}

type Services []Service

type Certificate struct {
	Id       string `yaml:"id,omitempty"`
	Duration string `yaml:"duration,omitempty"`
}

type ServiceAgent struct {
	Enabled bool `yaml:"enabled,omitempty"`
}

type ServiceAnnotations []string

type ServiceBuild struct {
	Args     []string `yaml:"args,omitempty"`
	Manifest string   `yaml:"manifest,omitempty"`
	Path     string   `yaml:"path,omitempty"`
}

type ServiceDeployment struct {
	Maximum           int `yaml:"maximum,omitempty"`
	Minimum           int `yaml:"minimum,omitempty"`
	ProgressDeadline  int `yaml:"progressDeadline,omitempty"`
	CrashRestartLimit int `yaml:"crashRestartLimit,omitempty"`
}

type ServiceDomains []string

type ServiceDnsConfig struct {
	Ndots int
}

type ServiceHealth struct {
	Disable     bool
	Grace       int
	GrpcService string `yaml:"grpcService,omitempty"`
	Interval    int
	Path        string
	Port        ServicePortScheme `yaml:"port,omitempty"`
	Timeout     int
}

type ServiceLiveness struct {
	Grace            int               `yaml:"grace,omitempty"`
	GrpcService      string            `yaml:"grpcService,omitempty"`
	Interval         int               `yaml:"interval,omitempty"`
	Path             string            `yaml:"path,omitempty"`
	Port             ServicePortScheme `yaml:"port,omitempty"`
	Timeout          int               `yaml:"timeout,omitempty"`
	SuccessThreshold int               `yaml:"successThreshold,omitempty"`
	FailureThreshold int               `yaml:"failureThreshold,omitempty"`
}

type ServiceStartupProbe struct {
	Grace            int    `yaml:"grace,omitempty"`
	Interval         int    `yaml:"interval,omitempty"`
	Path             string `yaml:"path,omitempty"`
	TcpSocketPort    string `yaml:"tcpSocketPort,omitempty"`
	Timeout          int    `yaml:"timeout,omitempty"`
	SuccessThreshold int    `yaml:"successThreshold,omitempty"`
	FailureThreshold int    `yaml:"failureThreshold,omitempty"`
}

type ServiceLifecycle struct {
	PreStop   string `yaml:"preStop,omitempty"`
	PostStart string `yaml:"postStart,omitempty"`
}

type ServicePortProtocol struct {
	Port     int    `yaml:"port,omitempty"`
	Protocol string `yaml:"protocol,omitempty"`
}

type ServicePortScheme struct {
	Port   int    `yaml:"port,omitempty"`
	Scheme string `yaml:"scheme,omitempty"`
}

type ServiceScale struct {
	Count     ServiceScaleCount
	Cpu       int
	Gpu       ServiceScaleGpu `yaml:"gpu,omitempty"`
	Memory    int
	Limit     ServiceResourceLimit `yaml:"limit,omitempty"`
	Targets   ServiceScaleTargets  `yaml:"targets,omitempty"`
	Keda      *ServiceScaleKeda    `yaml:"keda,omitempty"`
	VPA       *VPA                 `yaml:"vpa,omitempty"`
	Min       *int                 `yaml:"min,omitempty"       json:"min,omitempty"`
	Max       *int                 `yaml:"max,omitempty"       json:"max,omitempty"`
	Autoscale *ServiceAutoscale    `yaml:"autoscale,omitempty" json:"autoscale,omitempty"`
}

type ServiceAutoscale struct {
	Cpu             *AutoscaleMode               `yaml:"cpu,omitempty"             json:"cpu,omitempty"`
	Memory          *AutoscaleMode               `yaml:"memory,omitempty"          json:"memory,omitempty"`
	GpuUtilization  *AutoscaleMode               `yaml:"gpuUtilization,omitempty"  json:"gpuUtilization,omitempty"`
	QueueDepth      *AutoscaleMode               `yaml:"queueDepth,omitempty"      json:"queueDepth,omitempty"`
	Http            *ServiceAutoscaleHttp        `yaml:"http,omitempty"            json:"http,omitempty"`
	Custom          []kedav1alpha1.ScaleTriggers `yaml:"custom,omitempty"          json:"custom,omitempty"`
	CooldownPeriod  *int32                       `yaml:"cooldownPeriod,omitempty"  json:"cooldownPeriod,omitempty"`
	PollingInterval *int32                       `yaml:"pollingInterval,omitempty" json:"pollingInterval,omitempty"`
}

// ServiceAutoscaleHttp scales on requests per process. Zero leaves a target unset.
type ServiceAutoscaleHttp struct {
	Concurrency int `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
	RequestRate int `yaml:"requestRate,omitempty" json:"requestRate,omitempty"`
}

// HttpServiceName returns the name of the Service that routes to a service through the HTTP autoscaler.
func HttpServiceName(service string) string {
	return service + "-http"
}

// AutoscaleMode is the unified shape for an autoscale trigger configuration.
// Mode is a discriminator naming the trigger family — `threshold` for
// utilization-based triggers (cpu/memory/gpuUtilization) and `queue` for
// queue-depth triggers. Users do not write `mode:` in their YAML; the
// value is populated post-load from the parent slot name and emitted only
// when explicitly set (omitempty keeps the user wire format clean).
type AutoscaleMode struct {
	Mode          string  `yaml:"mode,omitempty"          json:"mode,omitempty"`
	Threshold     float64 `yaml:"threshold"               json:"threshold"`
	MetricName    string  `yaml:"metricName,omitempty"    json:"metricName,omitempty"`
	PrometheusUrl string  `yaml:"prometheusUrl,omitempty" json:"prometheusUrl,omitempty"`
	Query         string  `yaml:"query,omitempty"         json:"query,omitempty"`
}

// AutoscaleMode discriminator values. Pinned to single-word lowercase strings
// to dodge YAML/JSON dual-tag drift on the value itself.
const (
	AutoscaleModeThreshold = "threshold"
	AutoscaleModeQueue     = "queue"
)

func (ss ServiceScale) IsKedaEnabled() bool {
	return ss.Keda != nil && len(ss.Keda.Triggers) > 0
}

func (ss ServiceScale) IsVpaEnabled() bool {
	return ss.VPA != nil
}

// applyModeDiscriminator populates the Mode field of each populated
// AutoscaleMode slot from its parent field name. Called from
// ApplyDefaults so that user YAML (which does not write `mode:`)
// round-trips through to in-memory triggers with the discriminator
// set. Mode values are pinned to single-word lowercase strings.
func (a *ServiceAutoscale) applyModeDiscriminator() {
	if a == nil {
		return
	}
	if a.Cpu != nil && a.Cpu.Mode == "" {
		a.Cpu.Mode = AutoscaleModeThreshold
	}
	if a.Memory != nil && a.Memory.Mode == "" {
		a.Memory.Mode = AutoscaleModeThreshold
	}
	if a.GpuUtilization != nil && a.GpuUtilization.Mode == "" {
		a.GpuUtilization.Mode = AutoscaleModeThreshold
	}
	if a.QueueDepth != nil && a.QueueDepth.Mode == "" {
		a.QueueDepth.Mode = AutoscaleModeQueue
	}
}

func (a *ServiceAutoscale) IsEnabled() bool {
	if a == nil {
		return false
	}
	return a.Cpu != nil || a.Memory != nil || a.GpuUtilization != nil ||
		a.QueueDepth != nil || a.Http != nil || len(a.Custom) > 0
}

func (a *ServiceAutoscale) NeedsPrometheus() bool {
	if a == nil {
		return false
	}
	if a.GpuUtilization != nil && a.GpuUtilization.PrometheusUrl == "" {
		return true
	}
	if a.QueueDepth != nil && a.QueueDepth.PrometheusUrl == "" {
		return true
	}
	return false
}

func (a *ServiceAutoscale) BuildTriggers(app, service, defaultPromURL string) []kedav1alpha1.ScaleTriggers {
	if a == nil {
		return nil
	}

	var triggers []kedav1alpha1.ScaleTriggers

	if a.Cpu != nil {
		triggers = append(triggers, kedav1alpha1.ScaleTriggers{
			Type:       "cpu",
			Name:       "convox-cpu",
			MetricType: autoscalingv2.UtilizationMetricType,
			Metadata: map[string]string{
				"value": fmt.Sprintf("%g", a.Cpu.Threshold),
			},
		})
	}

	if a.Memory != nil {
		triggers = append(triggers, kedav1alpha1.ScaleTriggers{
			Type:       "memory",
			Name:       "convox-memory",
			MetricType: autoscalingv2.UtilizationMetricType,
			Metadata: map[string]string{
				"value": fmt.Sprintf("%g", a.Memory.Threshold),
			},
		})
	}

	if a.GpuUtilization != nil {
		metric := a.GpuUtilization.MetricName
		if metric == "" {
			metric = "DCGM_FI_DEV_GPU_UTIL"
		}
		query := a.GpuUtilization.Query
		if query == "" {
			query = fmt.Sprintf("max(%s{app=%q,service=%q})", metric, app, service)
		}
		promURL := a.GpuUtilization.PrometheusUrl
		if promURL == "" {
			promURL = defaultPromURL
		}
		activation := a.GpuUtilization.Threshold / 2
		if activation < 1 {
			activation = 1
		}
		triggers = append(triggers, kedav1alpha1.ScaleTriggers{
			Type: "prometheus",
			Name: "convox-gpu-utilization",
			Metadata: map[string]string{
				"serverAddress":       promURL,
				"metricName":          metric,
				"threshold":           fmt.Sprintf("%g", a.GpuUtilization.Threshold),
				"activationThreshold": fmt.Sprintf("%g", activation),
				"query":               query,
			},
		})
	}

	if a.QueueDepth != nil {
		metric := a.QueueDepth.MetricName
		if metric == "" {
			metric = "vllm:num_requests_waiting"
		}
		query := a.QueueDepth.Query
		if query == "" {
			query = fmt.Sprintf("max(%s{app=%q,service=%q})", metric, app, service)
		}
		promURL := a.QueueDepth.PrometheusUrl
		if promURL == "" {
			promURL = defaultPromURL
		}
		activation := a.QueueDepth.Threshold / 2
		if activation < 1 {
			activation = 1
		}
		triggers = append(triggers, kedav1alpha1.ScaleTriggers{
			Type: "prometheus",
			Name: "convox-queue-depth",
			Metadata: map[string]string{
				"serverAddress":       promURL,
				"metricName":          metric,
				"threshold":           fmt.Sprintf("%g", a.QueueDepth.Threshold),
				"activationThreshold": fmt.Sprintf("%g", activation),
				"query":               query,
			},
		})
	}

	if len(a.Custom) > 0 {
		triggers = append(triggers, a.Custom...)
	}

	return triggers
}

type KedaScaledObjectParameters struct {
	MinCount    int32
	MaxCount    int32
	ServiceName string
	Namespace   string
	Triggers    []kedav1alpha1.ScaleTriggers
}

func (ss Service) KedaScaledObject(params KedaScaledObjectParameters) *kedav1alpha1.ScaledObject {
	triggers := params.Triggers
	if len(triggers) == 0 && ss.Scale.Keda != nil {
		triggers = ss.Scale.Keda.Triggers
	}
	if len(triggers) == 0 {
		return nil
	}

	so := kedav1alpha1.ScaledObject{}
	so.TypeMeta.Kind = "ScaledObject"
	so.TypeMeta.APIVersion = "keda.sh/v1alpha1"
	so.ObjectMeta.Name = params.ServiceName
	so.ObjectMeta.Namespace = params.Namespace

	so.Spec.ScaleTargetRef = &kedav1alpha1.ScaleTarget{
		Name: params.ServiceName,
		Kind: "Deployment",
	}
	so.Spec.Triggers = triggers
	so.Spec.MinReplicaCount = &params.MinCount
	so.Spec.MaxReplicaCount = &params.MaxCount

	if ss.Scale.Keda != nil {
		so.Spec.CooldownPeriod = ss.Scale.Keda.CooldownPeriod
		so.Spec.PollingInterval = ss.Scale.Keda.PollingInterval
		so.Spec.InitialCooldownPeriod = ss.Scale.Keda.InitialCooldownPeriod
		so.Spec.Advanced = ss.Scale.Keda.Advanced
		so.Spec.Fallback = ss.Scale.Keda.Fallback
		so.Spec.IdleReplicaCount = ss.Scale.Keda.IdleReplicaCount
	}
	if ss.Scale.Autoscale != nil {
		so.Spec.CooldownPeriod = cmp.Or(so.Spec.CooldownPeriod, ss.Scale.Autoscale.CooldownPeriod)
		so.Spec.PollingInterval = cmp.Or(so.Spec.PollingInterval, ss.Scale.Autoscale.PollingInterval)

		// KEDA stops a running service as soon as its ScaledObject is created unless this is set.
		if ss.Scale.Autoscale.Http != nil {
			cooldown := int32(300)
			so.Spec.InitialCooldownPeriod = cmp.Or(so.Spec.InitialCooldownPeriod, so.Spec.CooldownPeriod, &cooldown)
		}
	}

	if name := KedaHPAName(params.ServiceName); name != "" {
		adv := &kedav1alpha1.AdvancedConfig{}
		if so.Spec.Advanced != nil {
			adv = so.Spec.Advanced.DeepCopy()
		}
		if adv.HorizontalPodAutoscalerConfig == nil {
			adv.HorizontalPodAutoscalerConfig = &kedav1alpha1.HorizontalPodAutoscalerConfig{}
		}
		if adv.HorizontalPodAutoscalerConfig.Name == "" {
			adv.HorizontalPodAutoscalerConfig.Name = name
		}
		so.Spec.Advanced = adv
	}

	auth := ss.DefaultTriggerAuthentionIfAws(params.Namespace)
	if auth != nil {
		for i := range so.Spec.Triggers {
			if so.Spec.Triggers[i].AuthenticationRef != nil {
				continue
			}
			if !strings.HasPrefix(so.Spec.Triggers[i].Type, "aws-") {
				continue
			}
			so.Spec.Triggers[i].AuthenticationRef = &kedav1alpha1.AuthenticationRef{
				Name: auth.ObjectMeta.Name,
				Kind: auth.TypeMeta.Kind,
			}
		}
	}

	return &so
}

// KedaHPAName returns an HPA name for services whose default keda-hpa-<service> name exceeds 63 characters, or "" when the default fits.
func KedaHPAName(service string) string {
	if len("keda-hpa-"+service) <= 63 {
		return ""
	}
	sum := sha256.Sum256([]byte(service))
	return fmt.Sprintf("keda-hpa-%s-%x", service[:45], sum[:4])
}

func (ss Service) DefaultTriggerAuthentionIfAws(namespace string) *kedav1alpha1.TriggerAuthentication {
	if os.Getenv("PROVIDER") == "aws" {
		auth := &kedav1alpha1.TriggerAuthentication{
			TypeMeta: v1.TypeMeta{
				Kind:       "TriggerAuthentication",
				APIVersion: "keda.sh/v1alpha1",
			},
			ObjectMeta: v1.ObjectMeta{
				Name:      "keda-aws-auth-default",
				Namespace: namespace,
			},
			Spec: kedav1alpha1.TriggerAuthenticationSpec{
				PodIdentity: &kedav1alpha1.AuthPodIdentity{
					Provider:      "aws",
					IdentityOwner: options.String("keda"),
				},
			},
		}
		return auth
	}
	return nil
}

type ServiceScaleKeda struct {
	// +optional
	PollingInterval *int32 `yaml:"pollingInterval,omitempty"`
	// +optional
	InitialCooldownPeriod *int32 `yaml:"initialCooldownPeriod,omitempty"`
	// +optional
	CooldownPeriod *int32 `yaml:"cooldownPeriod,omitempty"`
	// +optional
	IdleReplicaCount *int32 `yaml:"idleReplicaCount,omitempty"`
	// +optional
	Advanced *kedav1alpha1.AdvancedConfig `yaml:"advanced,omitempty"`

	Triggers []kedav1alpha1.ScaleTriggers `yaml:"triggers"`
	// +optional
	Fallback *kedav1alpha1.Fallback `yaml:"fallback,omitempty"`
}

type VPA struct {
	// default: Recreate
	// allowed: Off, Initial, Recreate, InPlaceOrRecreate
	UpdateMode        string  `yaml:"updateMode,omitempty"`
	MinCpu            *string `yaml:"minCpu,omitempty"`
	MaxCpu            *string `yaml:"maxCpu,omitempty"`
	MinMem            *string `yaml:"minMem,omitempty"`
	MaxMem            *string `yaml:"maxMem,omitempty"`
	CpuOnly           *bool   `yaml:"cpuOnly,omitempty"`
	MemOnly           *bool   `yaml:"memOnly,omitempty"`
	UpdateRequestOnly *bool   `yaml:"updateRequestOnly,omitempty"`
}

func (vpa *VPA) Validate() error {
	allowedModes := []string{"Off", "Initial", "Recreate"}
	match := false
	if vpa.UpdateMode == "" {
		return fmt.Errorf("vpa.updateMode is required. Allowed values: %s", strings.Join(allowedModes, ", "))
	}

	for _, mode := range allowedModes {
		if strings.ToLower(vpa.UpdateMode) == strings.ToLower(mode) {
			vpa.UpdateMode = mode
			match = true
		}
	}

	if !match {
		return fmt.Errorf("vpa.updateMode must be one of these values: %s", strings.Join(allowedModes, ", "))
	}

	if vpa.CpuOnly != nil && vpa.MemOnly != nil && *vpa.CpuOnly && *vpa.MemOnly {
		return fmt.Errorf("vpa.cpuOnly and vpa.memOnly cannot both be true")
	}
	return nil
}

func (vpa *VPA) VpaObject(serviceName, namespace string, labels map[string]string) (*vpav1.VerticalPodAutoscaler, error) {
	if vpa.Validate() != nil {
		return nil, vpa.Validate()
	}

	updateMode := vpav1.UpdateMode(vpa.UpdateMode)
	vpaObj := &vpav1.VerticalPodAutoscaler{
		TypeMeta: v1.TypeMeta{
			Kind:       "VerticalPodAutoscaler",
			APIVersion: "autoscaling.k8s.io/v1",
		},
		ObjectMeta: v1.ObjectMeta{
			Name:      serviceName,
			Namespace: namespace,
			Labels:    labels,
		},
		Spec: vpav1.VerticalPodAutoscalerSpec{
			TargetRef: &autoscaling.CrossVersionObjectReference{
				Kind:       "Deployment",
				Name:       serviceName,
				APIVersion: "apps/v1",
			},
			UpdatePolicy: &vpav1.PodUpdatePolicy{
				UpdateMode: &updateMode,
			},
		},
	}

	if vpa.MinCpu != nil || vpa.MinMem != nil || vpa.MaxCpu != nil || vpa.MaxMem != nil {
		vpaObj.Spec.ResourcePolicy = &vpav1.PodResourcePolicy{
			ContainerPolicies: []vpav1.ContainerResourcePolicy{
				{
					ContainerName: "*",
					MinAllowed:    corev1.ResourceList{},
					MaxAllowed:    corev1.ResourceList{},
				},
			},
		}

		if vpa.MinCpu != nil {
			qty, err := resource.ParseQuantity(fmt.Sprintf("%sm", *vpa.MinCpu))
			if err != nil {
				return nil, fmt.Errorf("invalid vpa.minCpu value: %v", err)
			}
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].MinAllowed[corev1.ResourceCPU] = qty
		}
		if vpa.MinMem != nil {
			qty, err := resource.ParseQuantity(fmt.Sprintf("%sMi", *vpa.MinMem))
			if err != nil {
				return nil, fmt.Errorf("invalid vpa.minMem value: %v", err)
			}
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].MinAllowed[corev1.ResourceMemory] = qty
		}
		if vpa.MaxCpu != nil {
			qty, err := resource.ParseQuantity(fmt.Sprintf("%sm", *vpa.MaxCpu))
			if err != nil {
				return nil, fmt.Errorf("invalid vpa.maxCpu value: %v", err)
			}
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].MaxAllowed[corev1.ResourceCPU] = qty
		}
		if vpa.MaxMem != nil {
			qty, err := resource.ParseQuantity(fmt.Sprintf("%sMi", *vpa.MaxMem))
			if err != nil {
				return nil, fmt.Errorf("invalid vpa.maxMem value: %v", err)
			}
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].MaxAllowed[corev1.ResourceMemory] = qty
		}
	}

	if vpa.CpuOnly != nil || vpa.MemOnly != nil || vpa.UpdateRequestOnly != nil {
		if vpaObj.Spec.ResourcePolicy == nil {
			vpaObj.Spec.ResourcePolicy = &vpav1.PodResourcePolicy{
				ContainerPolicies: []vpav1.ContainerResourcePolicy{
					{
						ContainerName: "*",
						MinAllowed:    corev1.ResourceList{},
						MaxAllowed:    corev1.ResourceList{},
					},
				},
			}
		}

		if vpa.CpuOnly != nil && *vpa.CpuOnly {
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].ControlledResources = &[]corev1.ResourceName{corev1.ResourceCPU}
		}

		if vpa.MemOnly != nil && *vpa.MemOnly {
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].ControlledResources = &[]corev1.ResourceName{corev1.ResourceMemory}
		}

		if vpa.UpdateRequestOnly != nil && *vpa.UpdateRequestOnly {
			v := vpav1.ContainerControlledValuesRequestsOnly
			vpaObj.Spec.ResourcePolicy.ContainerPolicies[0].ControlledValues = &v
		}
	}

	return vpaObj, nil
}

type ServiceResourceLimit struct {
	Cpu    int
	Memory int
}

type ServiceScaleCount struct {
	Min int
	Max int
}
type ServiceScaleExternalMetric struct {
	AverageValue *float64          `yaml:"averageValue,omitempty"`
	MatchLabels  map[string]string `yaml:"matchLabels,omitempty"`
	Name         string            `yaml:"name"`
	Value        *float64          `yaml:"value,omitempty"`
}

type ServiceScaleExternalMetrics []ServiceScaleExternalMetric

type ServiceScaleGpu struct {
	Count  int
	Vendor string
}

type ServiceScaleMetric struct {
	Aggregate  string
	Dimensions map[string]string
	Namespace  string
	Name       string
	Value      float64
}

type ServiceScaleMetrics []ServiceScaleMetric

type ServiceScaleTargets struct {
	Cpu      int
	Custom   ServiceScaleMetrics
	External ServiceScaleExternalMetrics
	Memory   int
	Requests int
}

type ServiceTermination struct {
	Grace int `yaml:"grace,omitempty"`
}

type ServiceTls struct {
	Redirect bool
}

// ServiceSecurityContext defines container security settings
type ServiceSecurityContext struct {
	RunAsNonRoot             *bool                               `yaml:"runAsNonRoot,omitempty"`
	RunAsUser                *int64                              `yaml:"runAsUser,omitempty"`
	RunAsGroup               *int64                              `yaml:"runAsGroup,omitempty"`
	FsGroup                  *int64                              `yaml:"fsGroup,omitempty"`
	ReadOnlyRootFilesystem   *bool                               `yaml:"readOnlyRootFilesystem,omitempty"`
	AllowPrivilegeEscalation *bool                               `yaml:"allowPrivilegeEscalation,omitempty"`
	Capabilities             *ServiceSecurityContextCapabilities `yaml:"capabilities,omitempty"`
	SeccompProfile           string                              `yaml:"seccompProfile,omitempty"`
}

// ServiceSecurityContextCapabilities defines Linux capabilities to add or drop
type ServiceSecurityContextCapabilities struct {
	Add  []string `yaml:"add,omitempty"`
	Drop []string `yaml:"drop,omitempty"`
}

// HasCapabilities returns true if any add or drop capability is configured.
// Pointer receiver is nil-safe so this is usable from templates without a wrapper check.
func (c *ServiceSecurityContextCapabilities) HasCapabilities() bool {
	if c == nil {
		return false
	}
	return len(c.Add) > 0 || len(c.Drop) > 0
}

// HasSecurityContext returns true if any security context settings are configured
func (s ServiceSecurityContext) HasSecurityContext() bool {
	return s.RunAsNonRoot != nil ||
		s.RunAsUser != nil ||
		s.RunAsGroup != nil ||
		s.ReadOnlyRootFilesystem != nil ||
		s.AllowPrivilegeEscalation != nil ||
		s.Capabilities.HasCapabilities() ||
		s.SeccompProfile != ""
}

var (
	validSeccompProfile = map[string]bool{
		"RuntimeDefault": true,
		"Unconfined":     true,
	}
	validCapabilityName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// Validate checks manifest-level security context configuration for shape and
// internal consistency. It catches errors that would otherwise only surface at
// kubelet pod admission (seccomp enum, capability names) and flags combinations
// that render a manifest self-contradictory (privileged + capabilities drop,
// runAsNonRoot with runAsUser=0).
func (s ServiceSecurityContext) Validate() error {
	if s.SeccompProfile != "" && !validSeccompProfile[s.SeccompProfile] {
		if s.SeccompProfile == "Localhost" {
			return fmt.Errorf("securityContext.seccompProfile: Localhost is not supported (no localhostProfile field); use RuntimeDefault or Unconfined")
		}
		return fmt.Errorf("securityContext.seccompProfile: %q is not a supported value; allowed: RuntimeDefault, Unconfined", s.SeccompProfile)
	}

	if s.Capabilities != nil {
		for _, c := range s.Capabilities.Add {
			if err := validateCapabilityName(c); err != nil {
				return fmt.Errorf("securityContext.capabilities.add: %s", err)
			}
		}
		for _, c := range s.Capabilities.Drop {
			if err := validateCapabilityName(c); err != nil {
				return fmt.Errorf("securityContext.capabilities.drop: %s", err)
			}
		}
	}

	if s.RunAsNonRoot != nil && *s.RunAsNonRoot && s.RunAsUser != nil && *s.RunAsUser == 0 {
		return fmt.Errorf("securityContext: runAsNonRoot=true is incompatible with runAsUser=0")
	}

	return nil
}

func validateCapabilityName(c string) error {
	if strings.HasPrefix(c, "CAP_") {
		return fmt.Errorf("%q must not include CAP_ prefix (use %q)", c, strings.TrimPrefix(c, "CAP_"))
	}
	if !validCapabilityName.MatchString(c) {
		return fmt.Errorf("%q is not a valid capability name (expected uppercase letters, digits, underscores)", c)
	}
	return nil
}

// skipcq
func (s Service) BuildHash(key string) string {
	return fmt.Sprintf("%x", sha256.Sum224([]byte(fmt.Sprintf("key=%q build[path=%q, manifest=%q, args=%v] image=%q", key, s.Build.Path, s.Build.Manifest, s.Build.Args, s.Image))))
}

// skipcq
func (s Service) Domain() string {
	if len(s.Domains) < 1 {
		return ""
	}

	return s.Domains[0]
}

// skipcq
func (s Service) EnvironmentDefaults() map[string]string {
	defaults := map[string]string{}

	for _, e := range s.Environment {
		switch parts := strings.SplitN(e, "=", 2); len(parts) {
		case 2:
			defaults[parts[0]] = parts[1]
		}
	}

	return defaults
}

// skipcq
func (s Service) EnvironmentKeys() string {
	kh := map[string]bool{}

	for _, e := range s.Environment {
		kh[strings.SplitN(e, "=", 2)[0]] = true
	}

	keys := []string{}

	for k := range kh {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return strings.Join(keys, ",")
}

// skipcq
func (s Service) GetName() string {
	return s.Name
}

// skipcq
func (s Service) Autoscale() bool {
	if s.Agent.Enabled {
		return false
	}

	switch {
	case s.Scale.Count.Min == s.Scale.Count.Max:
		return false
	case s.Scale.Targets.Cpu > 0:
		return true
	case len(s.Scale.Targets.Custom) > 0:
		return true
	case s.Scale.Targets.Memory > 0:
		return true
	case s.Scale.Targets.Requests > 0:
		return true
	}

	return false
}

type ServiceResource struct {
	Name string
	Env  string
}

func (sr ServiceResource) GetConfigMapKey() string {
	parts := strings.Split(sr.Env, "_")
	key := parts[len(parts)-1]

	for _, en := range AdditionalEnvNames {
		if key == en {
			return key
		}
	}

	return DEFAULT_RESOURCE_ENV_NAME
}

func (s Service) AnnotationsMap() map[string]string {
	annotations := map[string]string{}

	for _, a := range s.Annotations {
		annotations[a.Key] = a.Value
	}

	return annotations
}

// skipcq
func (s Service) IngressAnnotationsMap() map[string]string {
	annotations := map[string]string{}

	for _, a := range s.IngressAnnotations {
		annotations[a.Key] = a.Value
	}

	return annotations
}

// skipcq
func (s Service) ResourceMap() []ServiceResource {
	srs := []ServiceResource{}

	for _, r := range s.Resources {
		parts := strings.SplitN(r, ":", 2)

		switch len(parts) {
		case 1:
			envs := Resource{Name: parts[0]}.LoadEnv()
			for _, e := range envs {
				srs = append(srs, ServiceResource{Name: parts[0], Env: e})
			}
		case 2:
			srs = append(srs, ServiceResource{Name: parts[0], Env: strings.TrimSpace(parts[1])})
		}
	}

	return srs
}

// skipcq
func (s Service) ResourcesName() []string {
	srs := []string{}

	for _, r := range s.Resources {
		parts := strings.SplitN(r, ":", 2)
		srs = append(srs, parts[0])
	}

	return srs
}

func (ss Services) External() Services {
	return ss.Filter(func(s Service) bool {
		return !s.Internal && !s.InternalRouter
	})
}

func (ss Services) Filter(fn func(s Service) bool) Services {
	fss := Services{}

	// skipcq
	for _, s := range ss {
		if fn(s) {
			fss = append(fss, s)
		}
	}

	return fss
}

func (ss Services) InternalRouter() Services {
	return ss.Filter(func(s Service) bool {
		return s.InternalRouter
	})
}

func (ss Services) Routable() Services {
	return ss.Filter(func(s Service) bool {
		return s.Port.Port > 0
	})
}

type AccessControlOptions struct {
	AWSPodIdentity *AWSPodIdentityOptions `yaml:"awsPodIdentity,omitempty"`
}

// registryHostValidator matches a lowercase DNS hostname with optional port.
// Rejects uppercase letters, schemes, and paths.
var registryHostValidator = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*(:[0-9]+)?$`)

func (s ServiceImagePullSecret) Validate() error {
	if strings.TrimSpace(s.Registry) == "" {
		return fmt.Errorf("registry is required")
	}

	if strings.Contains(s.Registry, "://") {
		return fmt.Errorf("registry %q must not include a scheme (drop http:// or https://)", s.Registry)
	}

	if strings.Contains(s.Registry, "/") {
		return fmt.Errorf("registry %q must not include a path (use the host only)", s.Registry)
	}

	if s.Registry != strings.ToLower(s.Registry) {
		return fmt.Errorf("registry %q must be lowercase", s.Registry)
	}

	if !registryHostValidator.MatchString(s.Registry) {
		return fmt.Errorf("registry %q is not a valid registry hostname", s.Registry)
	}

	if strings.TrimSpace(s.Username) == "" {
		return fmt.Errorf("username is required")
	}

	hasPassword := s.Password != ""
	hasPasswordEnv := s.PasswordEnv != ""

	if hasPassword && hasPasswordEnv {
		return fmt.Errorf("use passwordEnv to reference an env var, OR password for a literal value, not both")
	}

	if !hasPassword && !hasPasswordEnv {
		return fmt.Errorf("password or passwordEnv is required")
	}

	return nil
}

type AWSPodIdentityOptions struct {
	PolicyArns []string `yaml:"policyArns"`
}

// BudgetSettings is the manifest-tier budget block. The five
// auto-shutdown fields ride alongside the existing 3.24.5 fields
// (monthlyCapUsd, alertThresholdPercent, atCapAction,
// pricingAdjustment, atCapWebhookUrl). All fields are camelCase per
// the manifest convention; defaults applied at parse time when
// non-zero behavior is desired.
//
// A user who never sets any of these fields sees zero behavior
// change (BudgetSettings is the YAML manifest tier; rack-side
// AppBudget is the runtime state derived from it).
type BudgetSettings struct {
	MonthlyCapUsd         float64 `yaml:"monthlyCapUsd,omitempty"`
	AlertThresholdPercent float64 `yaml:"alertThresholdPercent,omitempty"`
	AtCapAction           string  `yaml:"atCapAction,omitempty"`
	AtCapWebhookUrl       string  `yaml:"atCapWebhookUrl,omitempty"`
	PricingAdjustment     float64 `yaml:"pricingAdjustment,omitempty"`

	// Auto-shutdown fields — ignored when AtCapAction is not
	// "auto-shutdown"; manifest validation enforces the cross-field
	// rules at parse time.
	NeverAutoShutdown   []string `yaml:"neverAutoShutdown,omitempty"`
	ShutdownOrder       string   `yaml:"shutdownOrder,omitempty"`
	NotifyBeforeMinutes int      `yaml:"notifyBeforeMinutes,omitempty"`
	ShutdownGracePeriod string   `yaml:"shutdownGracePeriod,omitempty"`
	RecoveryMode        string   `yaml:"recoveryMode,omitempty"`
}
