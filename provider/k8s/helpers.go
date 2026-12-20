package k8s

import (
	"bytes"
	"context"
	"crypto/sha256"
	gojson "encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/scheme"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer/json"
	"k8s.io/client-go/kubernetes"
	tc "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/client-go/tools/record"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

const (
	ScannerStartSize = 4096
	ScannerMaxSize   = 1024 * 1024
)

var (
	kubernetesNameFilter = regexp.MustCompile(`[^a-z-.]`)
)

type Patch struct {
	Op    string      `json:"op"`
	Path  string      `json:"path"`
	Value interface{} `json:"value"`
}

// skipcq
func (p *Provider) environment(a *structs.App, r *structs.Release, s manifest.Service, e structs.Environment) (map[string]string, error) {
	env := map[string]string{}

	if p.ContextTID() != "" {
		env["TID"] = p.ContextTID()
	} else {
		for k, v := range p.systemEnvironment() {
			env[k] = v
		}
	}

	for k, v := range p.appEnvironment(a) {
		env[k] = v
	}

	for k, v := range p.releaseEnvironment(a, r) {
		env[k] = v
	}

	if r.Build != "" {
		b, err := p.BuildGet(a.Name, r.Build)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		for k, v := range p.buildEnvironment(a, b) {
			env[k] = v
		}
	}

	for k, v := range p.serviceEnvironment(a, s) {
		env[k] = v
	}

	for k, v := range s.EnvironmentDefaults() {
		env[k] = v
	}

	scoped := environmentScoped(a)
	declared := map[string]bool{}

	for _, d := range s.Environment {
		declared[strings.SplitN(d, "=", 2)[0]] = true
	}

	for k, v := range e {
		if !scoped || declared["*"] || declared[k] {
			env[k] = v
		}
	}

	return env, nil
}

func environmentScoped(a *structs.App) bool {
	return a.Parameters[structs.AppParamEnvironmentScope] == "service"
}

func (*Provider) appEnvironment(a *structs.App) map[string]string {
	return map[string]string{
		"APP": a.Name,
	}
}

// skipcq
func (*Provider) buildEnvironment(a *structs.App, b *structs.Build) map[string]string {
	return map[string]string{
		"BUILD":             b.Id,
		"BUILD_DESCRIPTION": b.Description,
		"BUILD_GIT_SHA":     b.GitSha,
	}
}

// skipcq
func (*Provider) releaseEnvironment(a *structs.App, r *structs.Release) map[string]string {
	return map[string]string{
		"RELEASE": r.Id,
	}
}

// skipcq
func (p *Provider) serviceEnvironment(a *structs.App, s manifest.Service) map[string]string {
	env := map[string]string{
		"SERVICE": s.Name,
	}

	if s.Port.Port > 0 {
		env["PORT"] = strconv.Itoa(s.Port.Port)
	}

	return env
}

func (p *Provider) systemEnvironment() map[string]string {
	if p.FeatureGates[options.FeatureGateSystemEnvDisable] {
		return map[string]string{}
	}

	env := map[string]string{"RACK": p.Name}

	if !p.AppRackURLDisable {
		env["RACK_URL"] = fmt.Sprintf("https://convox:%s@api.%s.svc.cluster.local:5443", p.Password, p.Namespace)
	}

	return env
}

func (*Provider) volumeFrom(app, service, v string) string {
	from := strings.Split(v, ":")[0]

	switch {
	case systemVolume(from):
		return from
	case strings.Contains(v, ":"):
		return path.Join("/mnt/volumes", app, "app", from)
	default:
		return path.Join("/mnt/volumes", app, "service", service, from)
	}
}

func (p *Provider) volumeName(app, v string) string {
	hash := sha256.Sum256([]byte(v))
	name := fmt.Sprintf("%s-%s-%x", p.Name, app, hash[0:20])
	if len(name) > 63 {
		name = name[0:62]
	}
	return name
}

func (p *Provider) volumeSources(app, service string, vs []string) []string {
	vsh := map[string]bool{}

	for _, v := range vs {
		vsh[p.volumeFrom(app, service, v)] = true
	}

	var vsu []string

	for v := range vsh {
		vsu = append(vsu, v)
	}

	sort.Strings(vsu)

	return vsu
}

// namespaceTid returns the tenant segment of an app namespace, or "" when it has none.
func (p *Provider) namespaceTid(ns, app string) string {
	rest := strings.TrimPrefix(ns, p.Name+"-")
	if rest == ns || !strings.HasSuffix(rest, "-"+app) {
		return ""
	}
	return strings.TrimSuffix(rest, "-"+app)
}

func nameFilter(name string) string {
	return kubernetesNameFilter.ReplaceAllString(name, "")
}

func nameFilterV2(name string) string {
	name = strings.ToLower(name)
	var builder strings.Builder
	for _, char := range name {
		if unicode.IsLetter(char) || (unicode.IsDigit(char) && builder.Len() > 0) || char == '-' {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func primaryContainer(cs []ac.Container, app string) (*ac.Container, error) {
	if len(cs) != 1 {
		return nil, fmt.Errorf("no containers found")
	}

	switch cs[0].Name {
	case app, "main":
	default:
		return nil, fmt.Errorf("unexpected container name")
	}

	return &(cs[0]), nil
}

func podPrimaryContainer(pd *ac.Pod) (*ac.Container, bool, error) {
	if name := pd.Annotations[AnnotationPrimaryContainer]; name != "" {
		for i := range pd.Spec.Containers {
			if pd.Spec.Containers[i].Name == name {
				return &pd.Spec.Containers[i], true, nil
			}
		}
	}

	c, err := primaryContainer(pd.Spec.Containers, pd.Labels["app"])
	return c, false, err
}

func systemVolume(v string) bool {
	switch v {
	case "/cgroup/":
		return true
	case "/proc/":
		return true
	case "/sys/fs/cgroup/":
		return true
	case "/sys/kernel/debug/":
		return true
	case "/var/log/audit/":
		return true
	case "/var/run/":
		return true
	case "/var/run/docker.sock":
		return true
	case "/var/snap/microk8s/current/docker.sock":
		return true
	}
	return false
}

func volumeTo(v string) (string, error) {
	switch parts := strings.SplitN(v, ":", 2); len(parts) {
	case 1:
		return parts[0], nil
	case 2:
		return parts[1], nil
	default:
		return "", errors.WithStack(structs.ErrBadRequest("invalid volume %q", v))
	}
}

func toCpuCore(millicore int64) float64 {
	// 1000m (milicores) = 1 core = 1 vCPU = 1 AWS vCPU = 1 GCP Core
	return float64(millicore) / 1000
}

func toMemMB(bytes int64) float64 {
	// 1024*1024 bytes = 1 MiB
	return float64(bytes) / (1024 * 1024)
}

func calculatePodCpuAndMem(m *metricsv1beta1.PodMetrics) (cpu float64, mem float64) {
	if m == nil {
		return 0, 0
	}

	var cpuTotal, memTotal int64
	for _, c := range m.Containers {
		cpuTotal += c.Usage.Cpu().MilliValue()
		memTotal += c.Usage.Memory().Value()
	}
	return toCpuCore(cpuTotal), toMemMB(memTotal)
}

func aggregateMetricByPeriod(m *structs.Metric, period int64) *structs.Metric {
	sort.Slice(m.Values, func(i, j int) bool {
		return m.Values[i].Time.After(m.Values[j].Time)
	})

	vs := structs.MetricValues{}
	for _, v := range m.Values {
		withinPeriod := len(vs) > 0 && vs[len(vs)-1].Time.Sub(v.Time).Seconds() <= float64(period)
		if withinPeriod {
			newv := vs[len(vs)-1]
			newv.Count++
			newv.Maximum = math.Max(newv.Maximum, v.Maximum)
			newv.Minimum = math.Min(newv.Minimum, v.Minimum)
			newv.Sum += newv.Sum
		} else {
			vs = append(vs, v)
		}
	}

	for i := range vs {
		if vs[i].Count > 0 {
			vs[i].Average = vs[i].Sum / vs[i].Count
		}
	}

	return &structs.Metric{
		Name:   m.Name,
		Values: vs,
	}
}

func filterMetricByStart(m *structs.Metric, start time.Time) *structs.Metric {
	vs := structs.MetricValues{}
	for _, v := range m.Values {
		if v.Time.After(start) {
			vs = append(vs, v)
		}
	}

	return &structs.Metric{
		Name:   m.Name,
		Values: vs,
	}
}

func caculatePercentage(cur, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return (cur / total) * 100
}

func RunUsingLeaderElection(ctx context.Context, ns, name string, cluster kubernetes.Interface, onStarted func(context.Context), onStopped func()) error {
	identifier, err := os.Hostname()
	if err != nil {
		return err
	}

	fmt.Printf("starting elector: %s/%s (%s)\n", ns, name, identifier)

	eb := record.NewBroadcaster()
	eb.StartRecordingToSink(&tc.EventSinkImpl{Interface: cluster.CoreV1().Events("")})

	recorder := eb.NewRecorder(scheme.Scheme, ac.EventSource{Component: name})

	rl := &resourcelock.LeaseLock{
		LeaseMeta: am.ObjectMeta{Namespace: ns, Name: name},
		Client:    cluster.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{
			Identity:      identifier,
			EventRecorder: recorder,
		},
	}

	el, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock:          rl,
		LeaseDuration: 60 * time.Second,
		RenewDeadline: 15 * time.Second,
		RetryPeriod:   5 * time.Second,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: onStarted,
			OnStoppedLeading: onStopped,
		},
	})
	if err != nil {
		return err
	}

	go func() {
		el.Run(ctx)
		eb.Shutdown()
	}()

	return nil
}

// campaign runs work for each term of leadership, and only starts campaigning again
// once the previous term's work has returned.
func campaign(name string, elect func(onStarted func(context.Context), onStopped func()) error, work func(context.Context)) {
	for {
		done := make(chan struct{})
		stopped := make(chan struct{})

		err := elect(func(ctx context.Context) {
			defer close(done)
			work(ctx)
		}, func() {
			close(stopped)
		})
		if err != nil {
			fmt.Printf("ns=%s at=elect_error error=%q\n", name, err)
			return
		}

		<-stopped
		<-done

		fmt.Printf("ns=%s at=lost_leadership\n", name)
	}
}

func SerializeK8sObjToYaml(obj runtime.Object) ([]byte, error) {
	serializer := json.NewYAMLSerializer(json.DefaultMetaFactory, nil, nil)

	var buf []byte
	w := bytes.NewBuffer(buf)
	err := serializer.Encode(obj, w)
	if err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type tempStateLogStorage struct {
	lock      sync.Mutex
	s         map[string][]string
	threshold int
}

func (t *tempStateLogStorage) Add(tid, app, value string) {
	t.lock.Lock()
	defer t.lock.Unlock()
	key := stateLogKey(tid, app)
	if _, has := t.s[key]; !has {
		t.s[key] = []string{}
	}
	t.s[key] = append(t.s[key], value)

	l := len(t.s[key])
	if l > t.threshold {
		t.s[key] = t.s[key][l-t.threshold:]
	}
}

func (t *tempStateLogStorage) Get(tid, app string) []string {
	t.lock.Lock()
	defer t.lock.Unlock()
	return t.s[stateLogKey(tid, app)]
}

func (t *tempStateLogStorage) Reset(tid, app string) {
	t.lock.Lock()
	defer t.lock.Unlock()
	t.s[stateLogKey(tid, app)] = []string{}
}

func stateLogKey(tid, app string) string {
	return fmt.Sprintf("%s/%s", tid, app)
}

// gpuResourceKey maps a convox.yml gpu.vendor value to the Kubernetes
// extended-resource key. Accepts both the short form (e.g. "nvidia") and the
// ".com"-suffixed form (e.g. "nvidia.com") for backward compatibility with the
// pre-R1 template heuristic. Unknown or unset vendors default to
// "nvidia.com/gpu" (the most common case) instead of emitting garbage.
func gpuResourceKey(vendor string) string {
	switch vendor {
	case "nvidia", "nvidia.com":
		return "nvidia.com/gpu"
	case "amd", "amd.com":
		return "amd.com/gpu"
	case "google", "google.com", "tpu":
		return "google.com/tpu"
	default:
		return "nvidia.com/gpu"
	}
}

// gpuKeyToVendor is the reverse of gpuResourceKey: for each supported resource
// key, the short vendor string that appears on the Service.GpuVendor / Process
// fields returned by the rack API. Kept in sync with gpuResourceKey — adding a
// new vendor here without adding it to gpuResourceKey (or vice versa) will
// produce a rack that reports a vendor it cannot emit.
var gpuKeyToVendor = map[string]string{
	"nvidia.com/gpu": "nvidia",
	"amd.com/gpu":    "amd",
	"google.com/tpu": "google",
}

const podIdentityWaitType = "podidentity-wait"

var podIdentityPropagation = 90 * time.Second

type resourceSubstitution struct {
	App     string
	RType   string
	RName   string
	StateId string
	Tid     string
	Until   int64
}

func resourceSubstitutionId(r *resourceSubstitution) string {
	return fmt.Sprintf("##|app:%s|type:%s|resource:%s|stateId:%s|tid:%s|##", r.App, r.RType, r.RName, r.StateId, r.Tid)
}

func podIdentityWaitId(app, tid string, until time.Time) string {
	return fmt.Sprintf("##|app:%s|type:%s|tid:%s|until:%d|##", app, podIdentityWaitType, tid, until.UnixMilli())
}

func parseResourceSubstitutionId(id string) *resourceSubstitution {
	rs := &resourceSubstitution{}

	for _, part := range strings.Split(id, "|") {
		k, v, has := strings.Cut(part, ":")
		if !has {
			continue
		}

		switch k {
		case "app":
			rs.App = v
		case "type":
			rs.RType = v
		case "resource":
			rs.RName = v
		case "stateId":
			rs.StateId = v
		case "tid":
			rs.Tid = v
		case "until":
			rs.Until, _ = strconv.ParseInt(v, 10, 64)
		}
	}

	return rs
}

// resourceSubstitutionStateId recomputes the id for dependencies recorded before
// the state id travelled in the substitution payload.
func (p *Provider) resourceSubstitutionStateId(rs *resourceSubstitution) string {
	if rs.StateId != "" {
		return rs.StateId
	}
	return generateResourceStateId(p.Name, rs.Tid, rs.App, rs.RName)
}

func patchBytes(patch map[string]interface{}) ([]byte, error) {
	return gojson.Marshal(patch)
}

// serviceSecurityContext maps a manifest service's Privileged flag and
// ServiceSecurityContext block to a Kubernetes container SecurityContext.
// Returns nil when no settings are configured so callers can leave the
// container SecurityContext unset. Mirrors the rendering logic in
// provider/k8s/template/app/{service,timer}.yml.tmpl so one-off `convox run`
// pods apply the same hardening as Deployment and CronJob pods.
func serviceSecurityContext(s *manifest.Service) *ac.SecurityContext {
	if s == nil {
		return nil
	}
	if !s.Privileged && !s.SecurityContext.HasSecurityContext() {
		return nil
	}

	sc := &ac.SecurityContext{}

	if s.Privileged {
		sc.Privileged = options.Bool(true)
	}
	if s.SecurityContext.RunAsNonRoot != nil {
		sc.RunAsNonRoot = options.Bool(*s.SecurityContext.RunAsNonRoot)
	}
	if s.SecurityContext.RunAsUser != nil {
		sc.RunAsUser = options.Int64(*s.SecurityContext.RunAsUser)
	}
	if s.SecurityContext.RunAsGroup != nil {
		sc.RunAsGroup = options.Int64(*s.SecurityContext.RunAsGroup)
	}
	if s.SecurityContext.ReadOnlyRootFilesystem != nil {
		sc.ReadOnlyRootFilesystem = options.Bool(*s.SecurityContext.ReadOnlyRootFilesystem)
	}
	if s.SecurityContext.AllowPrivilegeEscalation != nil {
		sc.AllowPrivilegeEscalation = options.Bool(*s.SecurityContext.AllowPrivilegeEscalation)
	}
	if s.SecurityContext.Capabilities.HasCapabilities() {
		caps := &ac.Capabilities{}
		for _, c := range s.SecurityContext.Capabilities.Add {
			caps.Add = append(caps.Add, ac.Capability(c))
		}
		for _, c := range s.SecurityContext.Capabilities.Drop {
			caps.Drop = append(caps.Drop, ac.Capability(c))
		}
		sc.Capabilities = caps
	}
	if s.SecurityContext.SeccompProfile != "" {
		sc.SeccompProfile = &ac.SeccompProfile{Type: ac.SeccompProfileType(s.SecurityContext.SeccompProfile)}
	}

	return sc
}
