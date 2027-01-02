package k8s

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	shellquote "github.com/kballard/go-shellquote"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/api/validate/content"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/util/exec"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

const podLogsRetries = 30

var (
	podLogsIdle       = 15 * time.Second
	podLogsRetryDelay = 2 * time.Second
)

func (p *Provider) ProcessExec(app, pid, command string, rw io.ReadWriter, opts structs.ProcessExecOptions) (int, error) {
	pss, err := p.ProcessList(app, structs.ProcessListOptions{Service: options.String(pid)})
	if err != nil {
		return 0, err
	}

	runningPs := structs.Processes{}
	for _, pp := range pss {
		if pp.Status == "running" {
			runningPs = append(runningPs, pp)
		}
	}

	if len(runningPs) == 0 {
		ps, err := p.ProcessGet(app, pid)
		if err != nil {
			return 0, err
		}
		runningPs = append(runningPs, *ps)
	}

	// if pid is a service name, pick one at random
	if len(runningPs) > 0 {
		pid = runningPs[rand.Intn(len(runningPs))].Id
	}

	pid, err = p.execTarget(app, pid, runningPs)
	if err != nil {
		return 0, err
	}

	req := p.Cluster.CoreV1().RESTClient().Post().Resource("pods").Name(pid).Namespace(p.AppNamespace(app)).SubResource("exec").Param("container", app)

	cp, err := shellquote.Split(command)
	if err != nil {
		return 0, errors.WithStack(err)
	}

	if common.DefaultBool(opts.Entrypoint, false) {
		ps, err := p.ProcessGet(app, pid)
		if err != nil {
			return 0, errors.WithStack(err)
		}

		r, err := p.ReleaseGet(app, ps.Release)
		if err != nil {
			return 0, errors.WithStack(err)
		}

		b, err := p.BuildGet(app, r.Build)
		if err != nil {
			return 0, errors.WithStack(err)
		}

		if b.Entrypoint != "" {
			ep, err := shellquote.Split(b.Entrypoint)
			if err != nil {
				return 0, errors.WithStack(err)
			}

			cp = append(ep, cp...)
		}
	}

	eo := &ac.PodExecOptions{
		Container: app,
		Command:   cp,
		Stdin:     true,
		Stdout:    true,
		Stderr:    true,
		TTY:       true,
	}

	if opts.DisableStdin != nil && *opts.DisableStdin {
		eo.Stdin = false
	}

	if opts.Tty != nil && !*opts.Tty {
		eo.TTY = false
	}

	req.VersionedParams(eo, scheme.ParameterCodec)

	e, err := remotecommand.NewSPDYExecutor(p.Config, "POST", req.URL())
	if err != nil {
		return 0, errors.WithStack(err)
	}

	err = e.StreamWithContext(p.ctx, execStreamOptions(eo, rw, opts))
	if ee, ok := err.(exec.ExitError); ok {
		return ee.ExitStatus(), nil
	}
	if err != nil {
		return 1, errors.WithStack(err)
	}

	return 0, nil
}

func (p *Provider) ProcessGet(app, pid string) (*structs.Process, error) {
	return p.processGet(p.AppNamespace(app), app, pid)
}

func (p *Provider) processGet(ns, app, pid string) (*structs.Process, error) {
	pd, err := p.GetPodFromInformer(pid, ns)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	ps, err := p.processFromPod(*pd)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	// metrics-server serves nothing for a pod that has already exited, so asking
	// would only log an error on every poll of a retained process
	if !ps.Terminal() {
		m, err := p.MetricsClient.MetricsV1beta1().PodMetricses(ns).Get(context.TODO(), pid, am.GetOptions{})
		if err != nil {
			_ = p.logger.Errorf("failed to fetch pod metrics: %s", err)
		} else if m != nil && len(m.Containers) > 0 {
			ps.Cpu, ps.Memory = calculatePodCpuAndMem(m)
		}
	}

	// GPU runtime telemetry — best-effort enrichment from the rack's
	// prometheus_url when the pod has a GPU resource request. PromClient is nil
	// when prometheus_url is unset → short-circuit. Per-call timeout is applied
	// inside QueryGPUMetrics. Errors are logged and absorbed: the existing
	// process record still returns successfully.
	if p.PromClient != nil && ps.Gpu > 0 {
		gpuByPod, err := p.PromClient.QueryGPUMetrics(context.TODO(), app, []string{ps.Name})
		if err != nil {
			_ = p.logger.Errorf("failed to fetch gpu metrics: %s", err)
		} else if gm, has := gpuByPod[pid]; has {
			// Per-metric per-pod presence: gm fields are now *float64 / *int64.
			// Nil propagates straight through to the Process struct. Each field
			// gets a fresh pointer (allocated by QueryGPUMetrics setter) so no
			// loop-variable aliasing concern remains. Resolver decode of nil =
			// "metric absent for this pod" — UI renders `—`.
			ps.GpuUtil = gm.Util
			ps.GpuMemUsed = gm.MemUsed
			ps.GpuMemTotal = gm.MemTotal
			ps.GpuTensorActive = gm.TensorActive
			ps.GpuSmActive = gm.SmActive
			ps.GpuDramActive = gm.DramActive
			ps.GpuFp16Active = gm.Fp16Active
			ps.GpuFp32Active = gm.Fp32Active
			ps.GpuPowerW = gm.PowerW
		}
	}

	return ps, nil
}

func (p *Provider) ProcessList(app string, opts structs.ProcessListOptions) (structs.Processes, error) {
	filters := []string{
		"system=convox",
		"type in (process,service,timer)",
	}

	if opts.Release != nil {
		filters = append(filters, fmt.Sprintf("release=%s", *opts.Release))
	}

	if opts.Service != nil {
		filters = append(filters, fmt.Sprintf("service=%s", *opts.Service))
	}

	pds, err := p.ListPodsFromInformer(p.AppNamespace(app), strings.Join(filters, ","))
	if err != nil {
		return nil, errors.WithStack(err)
	}

	pss := structs.Processes{}

	for _, pd := range pds.Items {
		ps, err := p.processFromPod(pd)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		pss = append(pss, *ps)
	}

	ms, err := p.MetricsClient.MetricsV1beta1().PodMetricses(p.AppNamespace(app)).List(context.TODO(), am.ListOptions{LabelSelector: strings.Join(filters, ",")})
	if err != nil {
		p.logger.Errorf("failed to fetch pod metrics: %s", err)
	} else {
		metricsByPod := map[string]metricsv1beta1.PodMetrics{}
		for _, m := range ms.Items {
			metricsByPod[m.Name] = m
		}

		for i := range pss {
			if m, has := metricsByPod[pss[i].Id]; has && len(m.Containers) > 0 {
				pss[i].Cpu, pss[i].Memory = calculatePodCpuAndMem(&m)
			}
		}
	}

	// GPU runtime telemetry — single batched Prom query for the whole
	// process slice. Skipped when PromClient is nil (rack without
	// PROMETHEUS_URL). When opts.Service is set, scope the query to that
	// one service; otherwise QueryGPUMetrics's empty-services branch
	// matches all services for the app. Each pss entry is allocated
	// its own pointer to avoid loop-variable aliasing.
	if p.PromClient != nil {
		services := []string{}
		if opts.Service != nil {
			services = append(services, *opts.Service)
		}
		gpuByPod, err := p.PromClient.QueryGPUMetrics(context.TODO(), app, services)
		if err != nil {
			_ = p.logger.Errorf("failed to fetch gpu metrics: %s", err)
		} else {
			for i := range pss {
				if pss[i].Gpu == 0 {
					continue
				}
				if gm, has := gpuByPod[pss[i].Id]; has {
					// Per-metric per-pod presence: gm fields are now *float64 / *int64.
					// Direct pointer propagation — nil = "metric absent for this pod".
					pss[i].GpuUtil = gm.Util
					pss[i].GpuMemUsed = gm.MemUsed
					pss[i].GpuMemTotal = gm.MemTotal
					pss[i].GpuTensorActive = gm.TensorActive
					pss[i].GpuSmActive = gm.SmActive
					pss[i].GpuDramActive = gm.DramActive
					pss[i].GpuFp16Active = gm.Fp16Active
					pss[i].GpuFp32Active = gm.Fp32Active
					pss[i].GpuPowerW = gm.PowerW
				}
			}
		}
	}

	return pss, nil
}

func (p *Provider) ProcessLogs(app, pid string, opts structs.LogsOptions) (io.ReadCloser, error) {
	return p.processLogsNamespace(p.AppNamespace(app), pid, "process", opts)
}

func (p *Provider) processLogsNamespace(ns, pid, subject string, opts structs.LogsOptions) (io.ReadCloser, error) {
	r, w := io.Pipe()

	go p.streamProcessLogs(w, ns, pid, subject, opts)

	return r, nil
}

func (p *Provider) streamProcessLogs(w io.WriteCloser, ns, pid, subject string, opts structs.LogsOptions) {
	defer w.Close() // skipcq

	lopts := &ac.PodLogOptions{
		Follow:     true,
		Timestamps: true,
	}

	if opts.Since != nil {
		since := am.NewTime(time.Now().UTC().Add(*opts.Since))
		lopts.SinceTime = &since
	}

	service := ""
	pendingTimeout := time.After(10 * time.Minute)
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()
	pendingHeartbeat := time.NewTicker(15 * time.Second)
	defer pendingHeartbeat.Stop()

pendingLoop:
	for {
		select {
		case <-pendingTimeout:
			fmt.Fprintf(w, "%s did not start within 10 minutes -- check cluster resources and node availability\n", subject)
			return
		case <-pendingHeartbeat.C:
			if _, err := fmt.Fprintf(w, "waiting for %s to be scheduled...\n", subject); err != nil {
				return
			}
		case <-tick.C:
			pp, err := p.GetPodFromInformer(pid, ns)
			if k8serrors.IsNotFound(err) {
				return
			}
			if err != nil {
				fmt.Printf("err: %+v\n", err)
				fmt.Fprintf(w, "waiting for %s...\n", subject)
				continue
			}

			service = pp.Labels["service"]

			if pp.Status.Phase != "Pending" {
				break pendingLoop
			}

			if pp.DeletionTimestamp != nil {
				return
			}
		}
	}

	tick.Stop()
	pendingHeartbeat.Stop()

	var last, resume time.Time
	retries := 0

	for {
		var werr error

		err := p.readProcessLogs(ns, pid, lopts, func(line string) error {
			parts := strings.SplitN(line, " ", 2)
			if len(parts) != 2 {
				fmt.Printf("err: short line\n")
				return nil
			}

			ts, err := time.Parse(time.RFC3339Nano, parts[0])
			if err != nil {
				fmt.Printf("err: %+v\n", err)
				return nil
			}

			// sinceTime is sent in whole seconds, so a reconnect repeats lines
			if !ts.After(resume) {
				return nil
			}

			prefix := ""

			since := am.NewTime(ts)
			lopts.SinceTime = &since
			last = ts
			retries = 0

			if common.DefaultBool(opts.Prefix, false) {
				prefix = fmt.Sprintf("%s %s ", ts.Format(time.RFC3339), fmt.Sprintf("service/%s/%s", service, pid))
			}

			_, werr = fmt.Fprintf(w, "%s%s\n", prefix, strings.TrimSuffix(parts[1], "\n"))

			return werr
		})
		if err == nil || werr != nil {
			return
		}

		fmt.Printf("err: %+v\n", err)

		if _, err := p.GetPodFromInformer(pid, ns); k8serrors.IsNotFound(err) {
			fmt.Fprintf(w, "pod %s no longer exists\n", pid)
			return
		}

		if retries == podLogsRetries || k8serrors.IsBadRequest(err) {
			return
		}

		if retries == 0 {
			if _, err := fmt.Fprintf(w, "log stream interrupted, retrying...\n"); err != nil {
				return
			}
		}

		retries++
		resume = last
		time.Sleep(podLogsRetryDelay)
	}
}

// readProcessLogs passes each line of a pod's log to emit until the log ends, the read fails, or the pod is gone.
func (p *Provider) readProcessLogs(ns, pid string, lopts *ac.PodLogOptions, emit func(line string) error) error {
	ctx, cancel := context.WithCancel(context.TODO())
	defer cancel()

	r, err := p.Cluster.CoreV1().Pods(ns).GetLogs(pid, lopts).Stream(ctx)
	if err != nil {
		return err
	}
	defer r.Close()

	s := bufio.NewScanner(r)

	s.Buffer(make([]byte, ScannerStartSize), ScannerMaxSize)

	lines := make(chan string)

	go func() {
		defer close(lines)

		// a broken read ends in a partial line, which the reconnect reads whole
		for s.Scan() && s.Err() == nil {
			select {
			case lines <- s.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return s.Err()
			}
			if err := emit(line); err != nil {
				return err
			}
		case <-time.After(podLogsIdle):
			if _, err := p.GetPodFromInformer(pid, ns); k8serrors.IsNotFound(err) {
				return err
			}
		}
	}
}

func (p *Provider) ProcessRun(app, service string, opts structs.ProcessRunOptions) (*structs.Process, error) {
	// Gate ProcessRun on the budget breaker, EXCEPT for build pods. The
	// `service` URL-path parameter is caller-controlled and cannot be
	// trusted for this exemption — instead we key on `opts.IsBuild`, a
	// server-side struct flag set only by BuildCreate at build.go:112.
	// The flag has no `header:` / `flag:` tag so it is not wire-exposed;
	// a client spoofing `service="build"` gets blocked because IsBuild
	// stays false. Build pods themselves must pass to allow users to
	// ship a fix when over cap.
	if !opts.IsBuild {
		if err := p.budgetCircuitBreakerTripped(app); err != nil {
			return nil, errors.WithStack(err)
		}

		if opts.Image != nil {
			if err := p.validateRunImage(app, service, *opts.Image); err != nil {
				return nil, errors.WithStack(err)
			}
		}
	}

	if opts.UseServiceVolume != nil && *opts.UseServiceVolume {
		m, _, err := common.AppManifest(p, app)
		if err != nil {
			return nil, errors.WithStack(err)
		}
		s, err := m.Service(service)
		if err != nil {
			return nil, errors.WithStack(err)
		}
		if s.Stateful {
			return nil, structs.ErrBadRequest("--use-service-volume is not supported for stateful services because each replica has its own volume")
		}
	}

	// Build pods run in a dedicated namespace while PSA enforcement applies so
	// the app namespace's enforce label does not reject them. Ensure it before
	// podSpecFromRunOptions, which writes the pull secret into this namespace.
	createNs := p.AppNamespace(app)
	if opts.IsBuild {
		createNs = p.processBuildNamespace(app)
		if createNs != p.AppNamespace(app) {
			if err := p.ensureBuildNamespace(app); err != nil {
				return nil, errors.WithStack(err)
			}
		}
		if p.BuildImdsBlockEnabled {
			if err := p.ensureBuildImdsBlockPolicy(context.TODO(), createNs); err != nil {
				return nil, errors.WithStack(err)
			}
		}
	}

	s, err := p.podSpecFromRunOptions(app, service, createNs, opts)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	release := common.DefaultString(opts.Release, "")

	if release == "" {
		a, err := p.AppGet(app)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		release = a.Release
	}

	ans := map[string]string{}
	if opts.IsBuild {
		for idx := 0; idx < len(s.Containers); idx++ {
			s.Containers[idx].SecurityContext = &ac.SecurityContext{SeccompProfile: &ac.SeccompProfile{Type: ac.SeccompProfileTypeUnconfined}}
			if opts.Privileged != nil && *opts.Privileged {
				s.Containers[idx].SecurityContext.Privileged = options.Bool(true)
				ans[fmt.Sprintf("container.apparmor.security.beta.kubernetes.io/%s", s.Containers[idx].Name)] = "unconfined"
			}
		}
		s.RestartPolicy = ac.RestartPolicyNever

		if os.Getenv("BUILDKIT_HOST_PATH_CACHE_ENABLE") == "true" {
			// mount persistent BuildKit cache on the host
			hostPathType := ac.HostPathDirectoryOrCreate
			s.Volumes = append(s.Volumes, ac.Volume{
				Name: "buildkit-cache",
				VolumeSource: ac.VolumeSource{
					HostPath: &ac.HostPathVolumeSource{
						Path: "/mnt/buildkit-cache",
						Type: &hostPathType,
					},
				},
			})
			s.Containers[0].VolumeMounts = append(s.Containers[0].VolumeMounts, ac.VolumeMount{
				Name:      "buildkit-cache",
				MountPath: "/var/lib/buildkit",
			})
		}

		p.buildPlacement(s, common.DefaultString(opts.BuildArch, ""))
	}

	if opts.SystemCritical != nil && *opts.SystemCritical {
		s.PriorityClassName = "system-node-critical"
	}

	labels := map[string]string{
		"app":     app,
		"rack":    p.Name,
		"release": release,
		"service": service,
		"system":  "convox",
		"type":    "process",
		"name":    service,
	}

	if opts.IsBuild {
		labels["service-type"] = "build"
	}

	// set ahead of the caller's annotations so the merge below leaves this one alone
	if opts.Retain != nil {
		ans[AnnotationProcessRetain] = strconv.Itoa(*opts.Retain)
	}

	if opts.Annotations != nil {
		kv, err := parseRunKV(*opts.Annotations)
		if err != nil {
			return nil, err
		}
		for k, v := range kv {
			if msgs := content.IsLabelKey(k); len(msgs) > 0 {
				return nil, structs.ErrBadRequest("invalid annotation key %q: %s", k, strings.Join(msgs, "; "))
			}
			if _, ok := ans[k]; ok {
				continue
			}
			ans[k] = v
		}
	}

	if opts.Labels != nil {
		reserved := map[string]bool{
			"app": true, "rack": true, "service": true, "system": true,
			"type": true, "name": true, "release": true, "service-type": true,
			SandboxEgressLabel: true,
		}
		kv, err := parseRunKV(*opts.Labels)
		if err != nil {
			return nil, err
		}
		for k, v := range kv {
			if reserved[k] {
				return nil, structs.ErrBadRequest("label key %q is reserved by convox", k)
			}
			if k == SandboxLabel && v != "true" {
				return nil, structs.ErrBadRequest("label %s can only be \"true\"", SandboxLabel)
			}
			if msgs := content.IsLabelKey(k); len(msgs) > 0 {
				return nil, structs.ErrBadRequest("invalid label key %q: %s", k, strings.Join(msgs, "; "))
			}
			if msgs := content.IsLabelValue(v); len(msgs) > 0 {
				return nil, structs.ErrBadRequest("invalid label value %q: %s", v, strings.Join(msgs, "; "))
			}
			labels[k] = v
		}
	}

	sandboxRun := !opts.IsBuild && labels[SandboxLabel] == "true"

	if id := labels[SandboxIDLabel]; sandboxRun && id != "" {
		if msgs := content.IsDNS1123Label(id); len(msgs) > 0 {
			return nil, structs.ErrBadRequest("invalid %s label %q: %s", SandboxIDLabel, id, strings.Join(msgs, "; "))
		}
	}

	var volumeClaims []SandboxVolumeClaim
	if opts.VolumeClaims != nil && strings.TrimSpace(*opts.VolumeClaims) != "" {
		if !sandboxRun {
			return nil, structs.ErrBadRequest("volume claims are only supported for sandbox processes")
		}
		if p.ContextTID() != "" {
			return nil, structs.ErrBadRequest("volume claims are not available on this rack")
		}
		if labels[SandboxIDLabel] == "" {
			return nil, structs.ErrBadRequest("volume claims need the %s label", SandboxIDLabel)
		}
		vc, err := parseSandboxVolumeClaims(*opts.VolumeClaims)
		if err != nil {
			return nil, err
		}
		volumeClaims = vc
	}

	if sandboxRun && p.ContextTID() != "" && !p.NetworkPolicyEnabled {
		return nil, structs.ErrBadRequest("sandboxes on this rack need network_policy_enable")
	}

	var egress *SandboxNetworkEgress
	if opts.NetworkEgress != nil && strings.TrimSpace(*opts.NetworkEgress) != "" {
		if !sandboxRun {
			return nil, structs.ErrBadRequest("network egress limits are only supported for sandbox processes")
		}
		if !p.NetworkPolicyEnabled {
			return nil, structs.ErrBadRequest("network egress limits need network_policy_enable on the rack")
		}
		if labels[SandboxIDLabel] == "" {
			return nil, structs.ErrBadRequest("network egress limits need the %s label", SandboxIDLabel)
		}
		e, err := parseSandboxNetworkEgress(*opts.NetworkEgress)
		if err != nil {
			return nil, err
		}
		egress = e
	}

	generateName := fmt.Sprintf("%s-", service)

	if sandboxRun {
		gn, err := sandboxPodGenerateName(service)
		if err != nil {
			return nil, errors.WithStack(err)
		}
		generateName = gn

		// Nothing starts a sandbox again after Karpenter consolidates its node.
		if _, ok := ans["karpenter.sh/do-not-disrupt"]; !ok {
			ans["karpenter.sh/do-not-disrupt"] = "true"
		}

		if err := p.prepareSandboxNamespace(context.TODO(), createNs); err != nil {
			return nil, errors.WithStack(err)
		}
		hardenSandboxPod(s)
	}

	if egress != nil {
		if err := p.ensureSandboxNetworkPolicy(context.TODO(), sandboxNetworkPolicy(createNs, p.Namespace, labels[SandboxIDLabel], egress), time.Now()); err != nil {
			return nil, errors.WithStack(err)
		}
		labels[SandboxEgressLabel] = "restricted"
	}

	for i := range volumeClaims {
		vc := &volumeClaims[i]
		if err := p.ensureSandboxVolumeClaim(context.TODO(), createNs, labels[SandboxIDLabel], vc); err != nil {
			return nil, err
		}
		if err := applySandboxVolumeClaim(s, vc); err != nil {
			return nil, errors.WithStack(err)
		}
	}

	pod := &ac.Pod{
		ObjectMeta: am.ObjectMeta{
			Annotations:  ans,
			GenerateName: generateName,
			Labels:       labels,
		},
		Spec: *s,
	}

	pd, err := p.Cluster.CoreV1().Pods(createNs).Create(
		context.TODO(),
		pod,
		am.CreateOptions{},
	)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	ps, err := p.processGet(createNs, app, pd.Name)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return ps, nil
}

func (p *Provider) ProcessStop(app, pid string) error {
	if err := p.Cluster.CoreV1().Pods(p.AppNamespace(app)).Delete(context.TODO(), pid, am.DeleteOptions{}); err != nil {
		return errors.WithStack(err)
	}

	return nil
}

func (p *Provider) ProcessWait(app, pid string) (int, error) {
	for {
		pd, err := p.GetPodFromInformer(pid, p.AppNamespace(app))
		if err != nil {
			return 0, errors.WithStack(err)
		}

		cs := pd.Status.ContainerStatuses

		if len(cs) != 1 || cs[0].Name != app {
			return 0, errors.WithStack(fmt.Errorf("unexpected containers for pid: %s", pid))
		}

		if t := cs[0].State.Terminated; t != nil {
			if err := p.ProcessStop(app, pid); err != nil {
				return 0, errors.WithStack(err)
			}

			return int(t.ExitCode), nil
		}
	}
}

// Promoting a release creates the service's account, so a run from a release that was never promoted
// uses the namespace default.
func (p *Provider) serviceAccountUsable(ns, name string) bool {
	_, err := p.Cluster.CoreV1().ServiceAccounts(ns).Get(context.TODO(), name, am.GetOptions{})
	return !k8serrors.IsNotFound(err)
}

func (p *Provider) podSpecFromService(app, service, release string, isBuild bool) (*ac.PodSpec, error) {
	a, err := p.AppGet(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	if release == "" {
		release = a.Release
	}

	c := ac.Container{
		Env:           []ac.EnvVar{},
		Name:          app,
		Resources:     ac.ResourceRequirements{Requests: ac.ResourceList{}},
		VolumeDevices: []ac.VolumeDevice{},
		VolumeMounts:  []ac.VolumeMount{},
	}

	var vs []ac.Volume

	c.VolumeMounts = append(c.VolumeMounts, ac.VolumeMount{
		Name:      "ca",
		MountPath: "/etc/convox",
	})

	vs = append(vs, ac.Volume{
		Name: "ca",
		VolumeSource: ac.VolumeSource{
			ConfigMap: &ac.ConfigMapVolumeSource{
				LocalObjectReference: ac.LocalObjectReference{
					Name: "ca",
				},
				Optional: options.Bool(true),
			},
		},
	})

	serviceAccountName := ""
	var nodeSelectorLabels map[string]string
	var graceSecs *int64
	if !isBuild && release != "" {
		m, r, err := common.ReleaseManifest(p, app, release)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		e := structs.Environment{}

		if err := e.Load([]byte(r.Env)); err != nil {
			return nil, errors.WithStack(err)
		}

		env := map[string]string{}

		if s, _ := m.Service(service); s != nil {
			if p.serviceAccountUsable(p.AppNamespace(app), s.Name) {
				serviceAccountName = s.Name
			}
			if s.Command != "" {
				parts, err := shellquote.Split(s.Command)
				if err != nil {
					return nil, errors.WithStack(err)
				}
				c.Args = parts
			}

			ee, err := p.environment(a, r, *s, e)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			for k, v := range ee {
				env[k] = v
			}

			repo, _, err := p.Engine.RepositoryHost(app)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			c.Image = fmt.Sprintf("%s:%s.%s", repo, service, r.Build)

			for _, r := range s.ResourceMap() {
				key := r.GetConfigMapKey()
				c.Env = append(c.Env, ac.EnvVar{
					Name: r.Env,
					ValueFrom: &ac.EnvVarSource{
						ConfigMapKeyRef: &ac.ConfigMapKeySelector{
							LocalObjectReference: ac.LocalObjectReference{Name: fmt.Sprintf("resource-%s", nameFilter(r.Name))},
							Key:                  key,
						},
					},
				})
			}

			for _, v := range p.volumeSources(app, s.Name, s.Volumes) {
				vs = append(vs, p.podVolume(app, v))
			}

			for _, v := range s.Volumes {
				to, err := volumeTo(v)
				if err != nil {
					return nil, errors.WithStack(err)
				}

				c.VolumeMounts = append(c.VolumeMounts, ac.VolumeMount{
					Name:      p.volumeName(app, p.volumeFrom(app, s.Name, v)),
					MountPath: to,
				})
			}

			nodeSelectorLabels = s.NodeSelectorLabels

			g := int64(s.Termination.Grace)
			graceSecs = &g

			if sc := serviceSecurityContext(s); sc != nil {
				c.SecurityContext = sc
			}

			if fg := options.GetFeatureGates(); fg[options.FeatureGateTid] && fg[options.FeatureGateAppLimitRequired] {
				c.Resources.Requests["cpu"] = resource.MustParse(fmt.Sprintf("%dm", s.Scale.Cpu))
				c.Resources.Requests["memory"] = resource.MustParse(fmt.Sprintf("%dMi", s.Scale.Memory))
				c.Resources.Limits = ac.ResourceList{
					"cpu":    resource.MustParse(fmt.Sprintf("%dm", s.Scale.Limit.Cpu)),
					"memory": resource.MustParse(fmt.Sprintf("%dMi", s.Scale.Limit.Memory)),
				}
			}
		}

		for k, v := range env {
			c.Env = append(c.Env, ac.EnvVar{Name: k, Value: v})
		}
	}

	ps := &ac.PodSpec{
		ServiceAccountName:    serviceAccountName,
		Containers:            []ac.Container{c},
		ShareProcessNamespace: options.Bool(true),
		Volumes:               vs,
	}

	if graceSecs != nil {
		ps.TerminationGracePeriodSeconds = graceSecs
	}

	if len(nodeSelectorLabels) > 0 {
		matchExpressions := []ac.NodeSelectorRequirement{}
		for k, v := range nodeSelectorLabels {
			matchExpressions = append(matchExpressions, ac.NodeSelectorRequirement{
				Key:      k,
				Operator: ac.NodeSelectorOpIn,
				Values:   []string{v},
			})
		}
		ps.Affinity = &ac.Affinity{
			NodeAffinity: &ac.NodeAffinity{
				RequiredDuringSchedulingIgnoredDuringExecution: &ac.NodeSelector{
					NodeSelectorTerms: []ac.NodeSelectorTerm{
						{MatchExpressions: matchExpressions},
					},
				},
			},
		}

		for k, v := range nodeSelectorLabels {
			if k == "convox.io/label" || k == "convox.io/nodepool" {
				if ps.Tolerations == nil {
					ps.Tolerations = []ac.Toleration{}
				}
				ps.Tolerations = append(ps.Tolerations, ac.Toleration{
					Key:      "dedicated-node",
					Operator: ac.TolerationOpEqual,
					Value:    v,
					Effect:   ac.TaintEffectNoSchedule,
				})
			}
		}

		ps.Tolerations = append(ps.Tolerations, p.azureSpotTolerations(nodeSelectorLabels)...)
	}

	if !isBuild {
		if ip, err := p.Engine.ResolverHost(); err == nil {
			ps.DNSPolicy = "None"
			ps.DNSConfig = &ac.PodDNSConfig{
				Nameservers: []string{ip},
				Options: []ac.PodDNSConfigOption{
					{Name: "ndots", Value: options.String("1")},
				},
				Searches: []string{
					fmt.Sprintf("%s.%s.local", app, p.Name),
					fmt.Sprintf("%s.svc.cluster.local", p.AppNamespace(app)),
					fmt.Sprintf("%s.local", p.Name),
					"svc.cluster.local",
					"cluster.local",
				},
			}
			if options.GetFeatureGates()[options.FeatureGateExternalDnsResolver] {
				ps.DNSConfig.Searches = []string{}
			}
		}
	}

	if isBuild && !p.BuildDisableResolver && p.Resolver != "" {
		ps.DNSPolicy = "None"
		ps.DNSConfig = &ac.PodDNSConfig{
			Nameservers: []string{p.Resolver},
			Options: []ac.PodDNSConfigOption{
				{Name: "ndots", Value: options.String("1")},
			},
			Searches: []string{
				fmt.Sprintf("%s.%s.local", app, p.Name),
				fmt.Sprintf("%s.svc.cluster.local", p.AppNamespace(app)),
				fmt.Sprintf("%s.local", p.Name),
				"svc.cluster.local",
				"cluster.local",
			},
		}
	}

	return ps, nil
}

func parseRunKV(csv string) (map[string]string, error) {
	out := map[string]string{}
	for _, seg := range strings.Split(csv, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		parts := strings.SplitN(seg, "=", 2)
		if len(parts) != 2 || parts[0] == "" {
			return nil, structs.ErrBadRequest("invalid entry %q, use format key=value", seg)
		}
		out[parts[0]] = parts[1]
	}
	return out, nil
}

func parseRunNodeAffinity(csv string) ([]ac.PreferredSchedulingTerm, error) {
	var terms []ac.PreferredSchedulingTerm
	for _, seg := range strings.Split(csv, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		weight := 100
		kv := seg
		if i := strings.Index(seg, ":"); i >= 0 {
			kv = seg[:i]
			w, err := strconv.Atoi(seg[i+1:])
			if err != nil || w < 1 || w > 100 {
				return nil, structs.ErrBadRequest("invalid node-affinity weight in %q, must be an integer 1-100", seg)
			}
			weight = w
		}
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, structs.ErrBadRequest("invalid node-affinity entry %q, use format key=value[:weight]", seg)
		}
		key, value := parts[0], parts[1]
		if msgs := content.IsLabelKey(key); len(msgs) > 0 {
			return nil, structs.ErrBadRequest("invalid node-affinity key %q: %s", key, strings.Join(msgs, "; "))
		}
		if msgs := content.IsLabelValue(value); len(msgs) > 0 {
			return nil, structs.ErrBadRequest("invalid node-affinity value %q: %s", value, strings.Join(msgs, "; "))
		}
		terms = append(terms, ac.PreferredSchedulingTerm{
			Weight: int32(weight), //nolint:gosec // weight range-checked to [1,100]
			Preference: ac.NodeSelectorTerm{
				MatchExpressions: []ac.NodeSelectorRequirement{
					{Key: key, Operator: ac.NodeSelectorOpIn, Values: []string{value}},
				},
			},
		})
	}
	return terms, nil
}

func parseRunTolerations(csv string) ([]ac.Toleration, error) {
	validEffects := map[string]bool{"NoSchedule": true, "PreferNoSchedule": true, "NoExecute": true}
	var tols []ac.Toleration
	for _, seg := range strings.Split(csv, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		left := seg
		effect := ""
		if colon := strings.SplitN(seg, ":", 2); len(colon) == 2 {
			left = colon[0]
			effect = colon[1]
		}
		if effect != "" && !validEffects[effect] {
			return nil, structs.ErrBadRequest("invalid toleration effect %q (must be NoSchedule, PreferNoSchedule, or NoExecute)", effect)
		}
		key := left
		value := ""
		hasValue := false
		if eq := strings.SplitN(left, "=", 2); len(eq) == 2 {
			key, value, hasValue = eq[0], eq[1], true
		}
		if key == "" {
			return nil, structs.ErrBadRequest("invalid toleration entry %q, key must not be empty", seg)
		}
		if hasValue && value == "" {
			return nil, structs.ErrBadRequest("invalid toleration entry %q, value must not be empty after '='", seg)
		}
		if msgs := content.IsLabelKey(key); len(msgs) > 0 {
			return nil, structs.ErrBadRequest("invalid toleration key %q: %s", key, strings.Join(msgs, "; "))
		}
		t := ac.Toleration{Key: key, Effect: ac.TaintEffect(effect)}
		if hasValue {
			if msgs := content.IsLabelValue(value); len(msgs) > 0 {
				return nil, structs.ErrBadRequest("invalid toleration value %q: %s", value, strings.Join(msgs, "; "))
			}
			t.Operator = ac.TolerationOpEqual
			t.Value = value
		} else {
			t.Operator = ac.TolerationOpExists
		}
		tols = append(tols, t)
	}
	return tols, nil
}

const azureSpotKey = "kubernetes.azure.com/scalesetpriority"

func (p *Provider) azureSpotTolerations(labels map[string]string) []ac.Toleration {
	if p.Provider != "azure" {
		return nil
	}
	for _, k := range []string{"convox.io/label", NodePoolLabel, azureSpotKey} {
		if _, ok := labels[k]; ok {
			return []ac.Toleration{{Key: azureSpotKey, Operator: ac.TolerationOpEqual, Value: "spot", Effect: ac.TaintEffectNoSchedule}}
		}
	}
	return nil
}

func (p *Provider) podSpecFromRunOptions(app, service, ns string, opts structs.ProcessRunOptions) (*ac.PodSpec, error) { //nolint:gocritic // by-value opts matches ProcessRun and sibling helpers
	s, err := p.podSpecFromService(app, service, common.DefaultString(opts.Release, ""), opts.IsBuild)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	if options.GetFeatureGates()[options.FeatureGateDisableHostUsersAsDefault] {
		s.HostUsers = options.Bool(false)
	}

	if opts.Command != nil {
		parts, err := shellquote.Split(*opts.Command)
		if err != nil {
			return nil, errors.WithStack(err)
		}
		s.Containers[0].Args = parts
	}

	if opts.Environment != nil {
		for k, v := range opts.Environment {
			s.Containers[0].Env = append(s.Containers[0].Env, ac.EnvVar{Name: k, Value: v})
		}
	}

	if opts.Image != nil {
		s.Containers[0].Image = *opts.Image
	}

	if opts.Cpu != nil {
		s.Containers[0].Resources.Requests["cpu"] = resource.MustParse(fmt.Sprintf("%dm", *opts.Cpu))
	}

	if opts.CpuLimit != nil {
		if opts.Cpu == nil {
			delete(s.Containers[0].Resources.Requests, "cpu")
		}
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Limits["cpu"] = resource.MustParse(fmt.Sprintf("%dm", *opts.CpuLimit))
	} else if options.GetFeatureGates()[options.FeatureGateAppLimitRequired] && opts.Cpu != nil {
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Limits["cpu"] = s.Containers[0].Resources.Requests["cpu"]
	}

	if opts.Gpu != nil {
		vendor := ""
		if opts.GpuVendor != nil {
			vendor = *opts.GpuVendor
		}
		gpuKey := ac.ResourceName(gpuResourceKey(vendor))
		gpuQty := resource.MustParse(fmt.Sprintf("%d", *opts.Gpu))

		s.Containers[0].Resources.Requests[gpuKey] = gpuQty
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Limits[gpuKey] = gpuQty
	}

	if opts.Memory != nil {
		s.Containers[0].Resources.Requests["memory"] = resource.MustParse(fmt.Sprintf("%dMi", *opts.Memory))
	}

	if opts.MemoryLimit != nil {
		if opts.Memory == nil {
			delete(s.Containers[0].Resources.Requests, "memory")
		}
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Limits["memory"] = resource.MustParse(fmt.Sprintf("%dMi", *opts.MemoryLimit))
	} else if options.GetFeatureGates()[options.FeatureGateAppLimitRequired] && opts.Memory != nil {
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Limits["memory"] = s.Containers[0].Resources.Requests["memory"]
	}

	if opts.EphemeralStorage != nil {
		if *opts.EphemeralStorage <= 0 {
			return nil, structs.ErrBadRequest("ephemeral storage must be a positive number of MiB")
		}
		qty := resource.MustParse(fmt.Sprintf("%dMi", *opts.EphemeralStorage))
		if s.Containers[0].Resources.Requests == nil {
			s.Containers[0].Resources.Requests = ac.ResourceList{}
		}
		if s.Containers[0].Resources.Limits == nil {
			s.Containers[0].Resources.Limits = ac.ResourceList{}
		}
		s.Containers[0].Resources.Requests[ac.ResourceEphemeralStorage] = qty
		s.Containers[0].Resources.Limits[ac.ResourceEphemeralStorage] = qty
	}

	if opts.RuntimeClass != nil && *opts.RuntimeClass != "" {
		if !p.runtimeClassAllowed(*opts.RuntimeClass) {
			return nil, structs.ErrBadRequest("runtime class %q is not enabled on this rack", *opts.RuntimeClass)
		}
		s.RuntimeClassName = opts.RuntimeClass

		// gVisor keeps /tmp in memory, where the ephemeral storage limit does not count it.
		if *opts.RuntimeClass == "gvisor" {
			res := &s.Containers[0].Resources
			if res.Limits == nil {
				res.Limits = ac.ResourceList{}
			}
			if _, ok := res.Limits["memory"]; !ok {
				limit, ok := res.Requests["memory"]
				if !ok {
					limit = resource.MustParse(gvisorDefaultMemoryLimit)
				}
				res.Limits["memory"] = limit
			}
		}
	}

	if opts.NodeLabels != nil {
		s.Affinity = nil
		s.Tolerations = nil
		labelStrList := strings.Split(*opts.NodeLabels, ",")
		for _, lb := range labelStrList {
			parts := strings.SplitN(lb, "=", 2)
			if len(parts) == 2 {
				if s.NodeSelector == nil {
					s.NodeSelector = map[string]string{}
				}
				s.NodeSelector[parts[0]] = parts[1]
			}
		}

		if target := s.NodeSelector[NodePoolLabel]; target != "" {
			subject := "--node-labels"
			if opts.IsBuild {
				subject = "the BuildLabels app parameter"
			}

			if pools, ok := p.karpenterNodePools(); ok {
				if err := validateNodePool(target, pools, subject); err != nil {
					return nil, err
				}
			}
		}

		if s.Tolerations == nil {
			s.Tolerations = []ac.Toleration{}
		}
		s.Tolerations = append(s.Tolerations, ac.Toleration{
			Key:      "dedicated-node",
			Operator: ac.TolerationOpExists,
			Effect:   ac.TaintEffectNoSchedule,
		})
		s.Tolerations = append(s.Tolerations, p.azureSpotTolerations(s.NodeSelector)...)
	}

	if opts.Gpu != nil && *opts.Gpu > 0 {
		vendor := ""
		if opts.GpuVendor != nil {
			vendor = *opts.GpuVendor
		}
		gpuKey := gpuResourceKey(vendor)
		hasGpuToleration := false
		for _, t := range s.Tolerations {
			if t.Key == gpuKey && t.Effect == ac.TaintEffectNoSchedule && t.Operator == ac.TolerationOpExists {
				hasGpuToleration = true
				break
			}
		}
		if !hasGpuToleration {
			s.Tolerations = append(s.Tolerations, ac.Toleration{
				Key:      gpuKey,
				Operator: ac.TolerationOpExists,
				Effect:   ac.TaintEffectNoSchedule,
			})
		}
	}

	if opts.NodeAffinity != nil {
		terms, err := parseRunNodeAffinity(*opts.NodeAffinity)
		if err != nil {
			return nil, err
		}
		if len(terms) > 0 {
			if s.Affinity == nil {
				s.Affinity = &ac.Affinity{}
			}
			if s.Affinity.NodeAffinity == nil {
				s.Affinity.NodeAffinity = &ac.NodeAffinity{}
			}
			s.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution = append(
				s.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution, terms...)
		}
	}

	if opts.Tolerations != nil {
		tols, err := parseRunTolerations(*opts.Tolerations)
		if err != nil {
			return nil, err
		}
		s.Tolerations = append(s.Tolerations, tols...)
	}

	if opts.UseServiceLifecycle != nil && *opts.UseServiceLifecycle {
		release := common.DefaultString(opts.Release, "")
		if release == "" {
			a, err := p.AppGet(app)
			if err != nil {
				return nil, errors.WithStack(err)
			}
			release = a.Release
		}

		m, _, err := common.ReleaseManifest(p, app, release)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		svc, err := m.Service(service)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		if svc.Lifecycle.PostStart != "" || svc.Lifecycle.PreStop != "" {
			s.Containers[0].Lifecycle = &ac.Lifecycle{}

			if svc.Lifecycle.PostStart != "" {
				cmd, err := shellquote.Split(svc.Lifecycle.PostStart)
				if err != nil {
					return nil, errors.WithStack(err)
				}
				s.Containers[0].Lifecycle.PostStart = &ac.LifecycleHandler{Exec: &ac.ExecAction{Command: cmd}}
			}

			if svc.Lifecycle.PreStop != "" {
				cmd, err := shellquote.Split(svc.Lifecycle.PreStop)
				if err != nil {
					return nil, errors.WithStack(err)
				}
				s.Containers[0].Lifecycle.PreStop = &ac.LifecycleHandler{Exec: &ac.ExecAction{Command: cmd}}
			}
		}
	}

	if opts.TerminationGrace != nil {
		if *opts.TerminationGrace < 0 {
			return nil, structs.ErrBadRequest("termination-grace must be a non-negative integer")
		}
		g := int64(*opts.TerminationGrace)
		s.TerminationGracePeriodSeconds = &g
	}

	if p.hasDockerHubAuth() {
		if err := p.ensureDockerHubSecret(ns); err != nil {
			return nil, errors.WithStack(err)
		}

		s.ImagePullSecrets = append(s.ImagePullSecrets, ac.LocalObjectReference{Name: "docker-hub-authentication"})
	}

	// Per-service private-registry pull secrets declared in convox.yml.
	// The Secrets themselves are created by the release promote flow; here we
	// only reference them so convox run Pods can pull from those registries.
	// Build pods use the rack's internal build image and have no user
	// imagePullSecrets to apply, so skip the manifest read in that case.
	if !opts.IsBuild {
		if m, _, merr := common.AppManifest(p, app); merr == nil {
			if sm, serr := m.Service(service); serr == nil {
				for _, name := range imagePullSecretNames(app, service, sm.ImagePullSecrets) {
					s.ImagePullSecrets = append(s.ImagePullSecrets, ac.LocalObjectReference{Name: name})
				}
			}
		}
	}

	if !opts.IsBuild && p.hasRegistryPullCredentials() {
		if err := p.ensureRegistryPullSecret(p.ctx, ns); err != nil {
			return nil, errors.WithStack(err)
		}

		s.ImagePullSecrets = append(s.ImagePullSecrets, ac.LocalObjectReference{Name: registryPullSecretName})
	}

	if opts.Volumes != nil && opts.UseServiceVolume == nil {
		var vs []string

		for from, to := range opts.Volumes {
			vs = append(vs, fmt.Sprintf("%s:%s", from, to))
		}

		for _, v := range p.volumeSources(app, service, vs) {
			s.Volumes = append(s.Volumes, p.podVolume(app, v))
		}

		for _, v := range vs {
			to, err := volumeTo(v)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			s.Containers[0].VolumeMounts = append(s.Containers[0].VolumeMounts, ac.VolumeMount{
				Name:      p.volumeName(app, p.volumeFrom(app, service, v)),
				MountPath: to,
			})
		}
	}

	if opts.UseServiceVolume != nil && *opts.UseServiceVolume {
		m, _, err := common.AppManifest(p, app)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		sManifest, err := m.Service(service)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		if sManifest.Agent.Enabled {
			ds, err := p.serviceDaemonset(app, service)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			s.Volumes = ds.Spec.Template.Spec.Volumes
			s.Containers[0].VolumeMounts = ds.Spec.Template.Spec.Containers[0].VolumeMounts
		} else {
			dp, err := p.serviceDeployment(app, service)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			s.Volumes = dp.Spec.Template.Spec.Volumes
			s.Containers[0].VolumeMounts = dp.Spec.Template.Spec.Containers[0].VolumeMounts
		}
	}

	s.RestartPolicy = "Never"

	return s, nil
}

func (p *Provider) ensureDockerHubSecret(namespace string) error {
	_, err := p.CreateOrPatchSecret(p.ctx, am.ObjectMeta{
		Name:      "docker-hub-authentication",
		Namespace: namespace,
	}, func(s *ac.Secret) *ac.Secret {
		s.Data = map[string][]byte{
			".dockerconfigjson": []byte(fmt.Sprintf(
				`{
				"auths": {
				  "https://index.docker.io/v1/": {
					"auth": "%s"
				  }
				}
			  }`, base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", p.DockerUsername, p.DockerPassword))))),
		}
		s.Type = "kubernetes.io/dockerconfigjson"
		return s
	}, am.PatchOptions{
		FieldManager: "convox",
	})
	return errors.WithStack(err)
}

func (p *Provider) hasDockerHubAuth() bool {
	return p.DockerUsername != "" && p.DockerPassword != ""
}

func (p *Provider) podVolume(app, from string) ac.Volume {
	v := ac.Volume{
		Name: p.volumeName(app, from),
		VolumeSource: ac.VolumeSource{
			PersistentVolumeClaim: &ac.PersistentVolumeClaimVolumeSource{
				ClaimName: p.volumeName(app, from),
			},
		},
	}

	if systemVolume(from) {
		v.VolumeSource = ac.VolumeSource{
			HostPath: &ac.HostPathVolumeSource{
				Path: from,
			},
		}
	}

	return v
}

func (p *Provider) processFromPod(pd ac.Pod) (*structs.Process, error) {
	app := pd.ObjectMeta.Labels["app"]

	c, annotated, err := podPrimaryContainer(&pd)
	if err != nil {
		return nil, err
	}

	args := c.Args
	statusName := app
	if annotated {
		args = nil
		statusName = c.Name
		for _, a := range c.Args {
			if !strings.Contains(a, "\n") {
				args = append(args, a)
				continue
			}
			if n := len(args); n > 0 && strings.HasPrefix(args[n-1], "--") && !strings.Contains(args[n-1], "=") {
				args = args[:n-1]
			}
		}
	}

	status := "unknown"

	switch pd.Status.Phase {
	case "Failed":
		status = "failed"
	case "Pending":
		status = "pending"
	case "Running":
		status = "running"
	case "Succeeded":
		status = "complete"
	}

	if cds := pd.Status.Conditions; len(cds) > 0 && status != "complete" && status != "failed" && status != "pending" {
		for _, cd := range cds {
			if cd.Type == "Ready" && cd.Status == "False" {
				// The kubelet sets Ready=False on two unrelated paths:
				// the normal-startup window (initial-delay before the
				// first readiness probe runs, init containers pending,
				// container still being created) AND a genuine probe
				// failure or container crash. Routing both to
				// "unhealthy" leaks a spurious red status into the
				// CLI/Console for every pod during a normal promote.
				// Inspect Reason to split the two: documented startup
				// reasons → "starting"; everything else (including
				// empty Reason on older kubelets) stays on the
				// conservative "unhealthy" verdict so we never mask a
				// real probe failure.
				switch cd.Reason {
				case "ContainersNotReady", "PodInitializing", "ContainerCreating":
					status = "starting"
				default:
					status = "unhealthy"
				}
			}
		}
	}

	var exitCode *int

	if css := pd.Status.ContainerStatuses; len(css) > 0 && css[0].Name == statusName {
		if cs := css[0]; cs.State.Waiting != nil {
			switch cs.State.Waiting.Reason {
			case "CrashLoopBackOff":
				status = "crashed"
			}
		}

		if t := css[0].State.Terminated; t != nil {
			exitCode = options.Int(int(t.ExitCode))
		}
	}

	var ports []string
	for _, p := range c.Ports {
		if p.HostPort == 0 {
			ports = append(ports, fmt.Sprint(p.ContainerPort))
		} else {
			ports = append(ports, fmt.Sprintf("%d:%d", p.HostPort, p.ContainerPort))
		}
	}

	ps := &structs.Process{
		Id:       pd.ObjectMeta.Name,
		App:      app,
		Command:  shellquote.Join(args...),
		Host:     pd.Status.PodIP,
		Image:    c.Image,
		Instance: pd.Spec.NodeName,
		Name:     pd.ObjectMeta.Labels["service"],
		Service:  pd.ObjectMeta.Labels["service"],
		Ports:    ports,
		Release:  pd.ObjectMeta.Labels["release"],
		Started:  pd.CreationTimestamp.Time,
		Status:   status,
		ExitCode: exitCode,
	}

	if status == "pending" || status == "crashed" {
		ps.Reason = pendingReason(&pd, p.ContextTID() != "")
	}

	for key := range gpuKeyToVendor {
		if q, ok := c.Resources.Requests[ac.ResourceName(key)]; ok {
			ps.Gpu = int(q.Value())
			break
		}
	}

	if ps.App == "system" {
		ps.Release = p.Version
	}

	return ps, nil
}

const pendingReasonMax = 300

var stuckWaitingReasons = map[string]bool{
	"CrashLoopBackOff":           true,
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
	"ErrImagePull":               true,
	"ImageInspectError":          true,
	"ImagePullBackOff":           true,
	"InvalidImageName":           true,
}

// On a tenant rack the scheduler and pull messages name other tenants' nodes and internal addresses.
func pendingReason(pd *ac.Pod, shared bool) string {
	reason := ""
	for _, cd := range pd.Status.Conditions {
		if cd.Type == ac.PodScheduled && cd.Status == ac.ConditionFalse && cd.Message != "" {
			reason = "unschedulable: " + cd.Message
			if shared {
				reason = "unschedulable: no node is available"
				if strings.Contains(cd.Message, "Insufficient") {
					reason = "unschedulable: Insufficient capacity"
				}
			}
		}
	}
	if reason == "" {
		statuses := append(append([]ac.ContainerStatus{}, pd.Status.InitContainerStatuses...), pd.Status.ContainerStatuses...)
		for i := range statuses {
			if w := statuses[i].State.Waiting; w != nil && stuckWaitingReasons[w.Reason] {
				reason = w.Reason
				if w.Message != "" && !shared {
					reason += ": " + w.Message
				}
				break
			}
		}
	}
	if len(reason) > pendingReasonMax {
		reason = strings.ToValidUTF8(reason[:pendingReasonMax], "")
	}
	return reason
}

func execStreamOptions(eo *ac.PodExecOptions, rw io.ReadWriter, opts structs.ProcessExecOptions) remotecommand.StreamOptions {
	sopts := remotecommand.StreamOptions{
		Stdout: rw,
		Stderr: rw,
		Tty:    eo.TTY,
	}

	if eo.Stdin {
		sopts.Stdin = stdinPipe(rw)
	}

	if opts.Height != nil && opts.Width != nil {
		sopts.TerminalSizeQueue = &terminalSize{Height: *opts.Height, Width: *opts.Width}
	}

	return sopts
}

func stdinPipe(r io.Reader) io.Reader {
	pr, pw := io.Pipe()

	go func() {
		if _, err := io.Copy(pw, r); err == nil {
			pw.Close()
		}
	}()

	return pr
}

type terminalSize struct {
	Height int
	Width  int
	sent   bool
}

func (ts *terminalSize) Next() *remotecommand.TerminalSize {
	if ts.sent {
		return nil
	}

	ts.sent = true

	return &remotecommand.TerminalSize{Height: uint16(ts.Height), Width: uint16(ts.Width)}
}
