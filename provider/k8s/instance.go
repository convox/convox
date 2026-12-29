package k8s

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/pkg/errors"
	"golang.org/x/crypto/ssh"
	ac "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func (p *Provider) InstanceKeyroll() (*structs.KeyPair, error) {
	return nil, errors.WithStack(structs.ErrNotImplemented("unimplemented"))
}

func (p *Provider) InstanceList() (structs.Instances, error) {
	ns, err := p.ListNodesFromInformer("")
	if err != nil {
		return nil, errors.WithStack(err)
	}

	metricsByNode := map[string]metricsv1beta1.NodeMetrics{}
	ms, err := p.MetricsClient.MetricsV1beta1().NodeMetricses().List(context.TODO(), am.ListOptions{})
	if err != nil {
		p.logger.Errorf("failed to fetch node metrics: %s", err)
	} else {
		for _, m := range ms.Items {
			metricsByNode[m.ObjectMeta.Name] = m
		}
	}

	is := structs.Instances{}

	for _, n := range ns.Items {
		pds, err := p.Cluster.CoreV1().Pods("").List(context.TODO(), am.ListOptions{FieldSelector: fmt.Sprintf("spec.nodeName=%s", n.ObjectMeta.Name)})
		if err != nil {
			return nil, errors.WithStack(err)
		}

		status := "pending"

		for _, c := range n.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				status = "running"
			}
		}

		private := ""
		public := ""

		for _, na := range n.Status.Addresses {
			switch na.Type {
			case ac.NodeExternalIP:
				public = na.Address
			case ac.NodeInternalIP:
				private = na.Address
			}
		}

		var cpu, mem float64
		if m, has := metricsByNode[n.ObjectMeta.Name]; has {
			cpu = toCpuCore(m.Usage.Cpu().MilliValue())
			mem = toMemMB(m.Usage.Memory().Value())
		}

		cpuCapacity := toCpuCore(n.Status.Capacity.Cpu().MilliValue())
		memCapacity := toMemMB(n.Status.Capacity.Memory().Value())

		cpuAllocatable := toCpuCore(n.Status.Allocatable.Cpu().MilliValue())
		memAllocatable := toMemMB(n.Status.Allocatable.Memory().Value())

		var gpuCapacity, gpuAllocatable int
		for key := range gpuKeyToVendor {
			if q, ok := n.Status.Capacity[ac.ResourceName(key)]; ok {
				gpuCapacity += int(q.Value())
			}
			if q, ok := n.Status.Allocatable[ac.ResourceName(key)]; ok {
				gpuAllocatable += int(q.Value())
			}
		}

		is = append(is, structs.Instance{
			Cpu:               cpu,
			CpuCapacity:       cpuCapacity,
			CpuAllocatable:    cpuAllocatable,
			GpuCapacity:       gpuCapacity,
			GpuAllocatable:    gpuAllocatable,
			Id:                n.ObjectMeta.Name,
			InstanceType:      nodeInstanceType(&n),
			Memory:            mem,
			MemoryCapacity:    memCapacity,
			MemoryAllocatable: memAllocatable,
			PrivateIp:         private,
			Processes:         len(pds.Items),
			PublicIp:          public,
			Started:           n.CreationTimestamp.Time,
			Status:            status,
		})
	}

	return is, nil
}

func (p *Provider) InstanceShell(id string, rw io.ReadWriter, opts structs.InstanceShellOptions) (int, error) {
	instances, err := p.InstanceList()
	if err != nil {
		return 0, err
	}

	var instance *structs.Instance
	for i := range instances {
		if instances[i].Id == id {
			instance = &instances[i]
		}
	}
	if instance == nil {
		return 0, structs.ErrNotFound("instance not found")
	}

	if opts.PrivateKey == nil || *opts.PrivateKey == "" {
		return 0, structs.ErrBadRequest("private key is not provided")
	}

	privateKeyBytes, err := base64.StdEncoding.DecodeString(*opts.PrivateKey)
	if len(privateKeyBytes) == 0 {
		return 0, err
	}

	// configure SSH client
	signer, err := ssh.ParsePrivateKey(privateKeyBytes)
	if err != nil {
		return 0, err
	}

	config := &ssh.ClientConfig{
		User:            "ec2-user",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // skipcq
	}

	ip := instance.PrivateIp
	conn, err := ssh.Dial("tcp", fmt.Sprintf("%s:22", ip), config)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	session, err := conn.NewSession()
	if err != nil {
		return 0, err
	}
	defer session.Close()

	// Setup I/O
	session.Stdout = rw
	session.Stdin = rw
	session.Stderr = rw

	width := 0
	height := 0

	if opts.Width != nil {
		width = *opts.Width
	}

	if opts.Height != nil {
		height = *opts.Height
	}

	if err := session.RequestPty("xterm", height, width, ssh.TerminalModes{}); err != nil {
		return 0, err
	}

	code := 0

	if opts.Command != nil {
		if err := session.Start(*opts.Command); err != nil {
			return 0, err
		}
	} else {
		if err := session.Shell(); err != nil {
			return 0, err
		}
	}

	if err := session.Wait(); err != nil {
		if ee, ok := err.(*ssh.ExitError); ok {
			code = ee.Waitmsg.ExitStatus()
		}
	}

	return code, nil
}

const (
	// AnnotationInstanceTerminate names the api pod that is terminating the node.
	AnnotationInstanceTerminate = "convox.com/terminate"

	// Console stops waiting at 55s, counted from the first request when the router repeats one
	instanceTerminateAnswer       = 45 * time.Second
	instanceTerminateRepeatAnswer = 5 * time.Second

	drainTimeout          = 5 * time.Minute
	evictionRetryInterval = 5 * time.Second

	// orphanedPodReaperNotReadyThreshold is how long a node must remain
	// NotReady (or Unknown) before its Terminating pods are force-deleted.
	// 5 minutes is comfortably longer than the kubelet's typical recovery
	// window (~minutes for OOM/crash-loop) but short enough to unblock
	// stuck StatefulSet replacements within an operator-noticeable window.
	orphanedPodReaperNotReadyThreshold = 5 * time.Minute

	// orphanedPodReaperTickInterval is the cadence between reaper passes.
	// Each pass is a node list + per-NotReady-node pod list, so 60s keeps
	// API server load negligible even on large clusters.
	orphanedPodReaperTickInterval = 60 * time.Second
)

type instanceTerminate struct {
	done chan struct{}
	err  error
}

var instanceTerminates sync.Map

func (p *Provider) InstanceTerminate(id string) error {
	ctx := context.TODO()

	node, err := p.Cluster.CoreV1().Nodes().Get(ctx, id, am.GetOptions{})
	if err != nil {
		if ae.IsNotFound(err) {
			return errors.WithStack(structs.ErrNotFound("instance not found: %s", id))
		}
		return errors.WithStack(err)
	}

	host, err := os.Hostname()
	if err != nil {
		return errors.WithStack(err)
	}

	wait := instanceTerminateAnswer
	if node.Annotations[AnnotationInstanceTerminate] != "" {
		wait = instanceTerminateRepeatAnswer
	}

	v, running := instanceTerminates.LoadOrStore(id, &instanceTerminate{done: make(chan struct{})})
	run, _ := v.(*instanceTerminate)

	if !running {
		go func() {
			own, err := p.terminateNode(ctx, node, host)
			run.err = err
			instanceTerminates.Delete(id)
			close(run.done)

			// this ends the process, so the answer goes out first
			if own != nil {
				_ = p.removePod(ctx, own, time.Now().Add(drainTimeout), isNodeReady(node))
			}
		}()
	}

	stopping, answer := p.stopping, time.After(wait)

	for {
		select {
		case <-run.done:
			return run.err
		case <-stopping:
			stopping, answer = nil, time.After(instanceTerminateRepeatAnswer)
		case <-answer:
			fmt.Printf("ns=instance at=terminate id=%s state=draining\n", id)
			return nil
		}
	}
}

func (p *Provider) terminateNode(ctx context.Context, node *ac.Node, host string) (own *ac.Pod, err error) {
	defer func() {
		if r := recover(); r != nil {
			own, err = nil, errors.WithStack(fmt.Errorf("panic: %v", r))
		}

		if err == nil {
			fmt.Printf("ns=instance at=terminate id=%s state=done\n", node.Name)
			return
		}

		fmt.Printf("ns=instance at=terminate id=%s state=failed error=%q\n", node.Name, err)
		p.unmarkInstanceTerminate(ctx, node.Name, host)
	}()

	// cordon the node (mark unschedulable)
	patch := fmt.Appendf(nil, `{"metadata":{"annotations":{%q:%q}},"spec":{"unschedulable":true}}`, AnnotationInstanceTerminate, host)
	if _, err := p.Cluster.CoreV1().Nodes().Patch(ctx, node.Name, types.StrategicMergePatchType, patch, am.PatchOptions{}); err != nil {
		return nil, errors.WithStack(fmt.Errorf("failed to cordon node %s: %s", node.Name, err))
	}

	own, err = p.drainNode(ctx, node.Name, host, isNodeReady(node))
	if err != nil {
		return nil, errors.WithStack(fmt.Errorf("failed to drain node %s: %s", node.Name, err))
	}

	// the node is deleted last, it carries the annotation another api pod resumes from
	if e, ok := p.Engine.(InstanceEngine); ok {
		if err := e.TerminateNodeInstance(node); err != nil {
			return nil, err
		}
	}

	if err := p.Cluster.CoreV1().Nodes().Delete(ctx, node.Name, am.DeleteOptions{}); err != nil && !ae.IsNotFound(err) {
		return nil, errors.WithStack(fmt.Errorf("failed to delete node %s: %s", node.Name, err))
	}

	return own, nil
}

func (p *Provider) unmarkInstanceTerminate(ctx context.Context, id, owner string) {
	patch := fmt.Appendf(nil, `[{"op":"test","path":"/metadata/annotations/convox.com~1terminate","value":%q},{"op":"remove","path":"/metadata/annotations/convox.com~1terminate"}]`, owner)
	_, _ = p.Cluster.CoreV1().Nodes().Patch(ctx, id, types.JSONPatchType, patch, am.PatchOptions{})
}

// resumeInstanceTerminate finishes a terminate whose api pod went away.
func (p *Provider) resumeInstanceTerminate(node *ac.Node) {
	ctx := context.TODO()

	if node.Annotations[AnnotationInstanceTerminate] == "" {
		return
	}

	if _, ok := instanceTerminates.Load(node.Name); ok {
		return
	}

	// the event can be older than the end of a terminate
	node, err := p.Cluster.CoreV1().Nodes().Get(ctx, node.Name, am.GetOptions{})
	if err != nil {
		return
	}

	owner := node.Annotations[AnnotationInstanceTerminate]
	if owner == "" || node.DeletionTimestamp != nil {
		return
	}

	if !node.Spec.Unschedulable {
		p.unmarkInstanceTerminate(ctx, node.Name, owner)
		return
	}

	if host, err := os.Hostname(); err != nil || owner != host {
		pod, err := p.Cluster.CoreV1().Pods(p.Namespace).Get(ctx, owner, am.GetOptions{})
		if err != nil && !ae.IsNotFound(err) {
			return
		}
		if err == nil && pod.DeletionTimestamp == nil && pod.Status.Phase == ac.PodRunning {
			return
		}
	}

	fmt.Printf("ns=instance at=terminate id=%s state=resumed from=%s\n", node.Name, owner)

	_ = p.InstanceTerminate(node.Name)
}

func isNodeReady(node *ac.Node) bool {
	for _, c := range node.Status.Conditions {
		if c.Type == ac.NodeReady {
			return c.Status == ac.ConditionTrue
		}
	}
	return false
}

func (p *Provider) drainNode(ctx context.Context, nodeName, host string, nodeReady bool) (*ac.Pod, error) {
	pods, err := p.Cluster.CoreV1().Pods("").List(ctx, am.ListOptions{
		FieldSelector: fmt.Sprintf("spec.nodeName=%s", nodeName),
	})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	var own *ac.Pod

	deadline := time.Now().Add(drainTimeout)

	for i := range pods.Items {
		pod := &pods.Items[i]

		// skip mirror pods (managed by kubelet directly)
		if _, isMirror := pod.Annotations[ac.MirrorPodAnnotationKey]; isMirror {
			continue
		}

		// skip DaemonSet-managed pods
		if isDaemonSetPod(pod) {
			continue
		}

		if pod.Namespace == p.Namespace && pod.Name == host {
			own = pod
			continue
		}

		if err := p.removePod(ctx, pod, deadline, nodeReady); err != nil {
			return nil, err
		}
	}

	// wait for the budget of the pod this runs in, without evicting it yet
	if own != nil {
		if err := p.removePod(ctx, own, deadline, nodeReady, am.DryRunAll); err != nil {
			return nil, err
		}
	}

	return own, nil
}

func (p *Provider) removePod(ctx context.Context, pod *ac.Pod, deadline time.Time, nodeReady bool, dryRun ...string) error {
	if nodeReady {
		return p.evictPod(ctx, pod, deadline, dryRun...)
	}

	// on NotReady nodes the kubelet can't process evictions
	return p.forceDeletePod(ctx, pod, dryRun...)
}

func isDaemonSetPod(pod *ac.Pod) bool {
	for _, ref := range pod.OwnerReferences {
		if ref.Kind == "DaemonSet" {
			return true
		}
	}
	return false
}

func (p *Provider) evictPod(ctx context.Context, pod *ac.Pod, deadline time.Time, dryRun ...string) error {
	eviction := &policyv1.Eviction{
		ObjectMeta: am.ObjectMeta{
			Name:      pod.Name,
			Namespace: pod.Namespace,
		},
		DeleteOptions: &am.DeleteOptions{
			DryRun:        dryRun,
			Preconditions: am.NewUIDPreconditions(string(pod.UID)),
		},
	}

	for {
		err := p.Cluster.CoreV1().Pods(pod.Namespace).EvictV1(ctx, eviction)
		if err == nil {
			return nil
		}

		if ae.IsNotFound(err) {
			return nil
		}

		// PDB is blocking eviction — retry until deadline
		if ae.IsTooManyRequests(err) {
			if time.Now().After(deadline) {
				return p.forceDeletePod(ctx, pod, dryRun...)
			}
			time.Sleep(evictionRetryInterval)
			continue
		}

		// other errors — force delete
		return p.forceDeletePod(ctx, pod, dryRun...)
	}
}

func (p *Provider) forceDeletePod(ctx context.Context, pod *ac.Pod, dryRun ...string) error {
	grace := int64(0)
	err := p.Cluster.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, am.DeleteOptions{
		DryRun:             dryRun,
		GracePeriodSeconds: &grace,
		Preconditions:      am.NewUIDPreconditions(string(pod.UID)),
	})
	// a conflict is a new pod with the same name
	if err != nil && !ae.IsNotFound(err) && !ae.IsConflict(err) {
		return errors.WithStack(fmt.Errorf("failed to force-delete pod %s/%s: %s", pod.Namespace, pod.Name, err))
	}
	return nil
}
