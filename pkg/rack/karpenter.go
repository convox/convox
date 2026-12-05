package rack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/convox/convox/pkg/common"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

var (
	karpenterCleanupInterval = 10 * time.Second
	karpenterCleanupBudget   = 5 * time.Minute

	errKarpenterTerminate = errors.New("could not terminate Karpenter instances before uninstall")
)

type karpenterKind struct {
	name string
	gvr  schema.GroupVersionResource
}

var (
	karpenterNodePools      = karpenterKind{"nodepool", schema.GroupVersionResource{Group: "karpenter.sh", Version: "v1", Resource: "nodepools"}}
	karpenterNodeClaims     = karpenterKind{"nodeclaim", schema.GroupVersionResource{Group: "karpenter.sh", Version: "v1", Resource: "nodeclaims"}}
	karpenterEC2NodeClasses = karpenterKind{"ec2nodeclass", schema.GroupVersionResource{Group: "karpenter.k8s.aws", Version: "v1", Resource: "ec2nodeclasses"}}

	karpenterKinds = []karpenterKind{karpenterNodePools, karpenterNodeClaims, karpenterEC2NodeClasses}
)

type karpenterCleanup struct {
	dyn     dynamic.Interface
	kube    kubernetes.Interface
	cluster string
	region  string
	out     io.Writer
}

// cleanupKarpenter returns a warning to print after destroy, or "".
func (t Terraform) cleanupKarpenter() string {
	if t.provider != "aws" && t.provider != "unknown" {
		return ""
	}

	vars, err := t.vars()
	if err != nil {
		return ""
	}

	if !strings.EqualFold(vars["karpenter_auth_mode"], "true") && !strings.EqualFold(vars["karpenter_enabled"], "true") {
		return ""
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	cluster := strings.ToLower(common.CoalesceString(vars["name"], t.name))

	cfg, err := eksRestConfig(ctx, cluster, vars)
	if err != nil {
		if strings.Contains(err.Error(), "ResourceNotFoundException") {
			return ""
		}
		return karpenterCleanupWarning(err, vars)
	}

	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return karpenterCleanupWarning(err, vars)
	}

	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return karpenterCleanupWarning(err, vars)
	}

	k := &karpenterCleanup{
		dyn:     dyn,
		kube:    kube,
		cluster: cluster,
		region:  awsRegion(vars),
		out:     os.Stderr,
	}

	if err := k.run(ctx); err != nil {
		return karpenterCleanupWarning(err, vars)
	}

	return ""
}

func karpenterCleanupWarning(err error, vars map[string]string) string {
	switch {
	case errors.Is(err, errKarpenterTerminate):
		return fmt.Sprintf("WARNING: %v\n", err)
	case vars["private_eks_host"] != "":
		return "WARNING: could not clean up Karpenter before uninstall\n"
	default:
		return fmt.Sprintf("WARNING: could not clean up Karpenter before uninstall: %v\n", err)
	}
}

// run deletes the NodePools first so a live controller stops provisioning, then
// terminates the rack's Karpenter instances so no drain can hold the NodeClaims.
func (k *karpenterCleanup) run(ctx context.Context) error {
	if err := k.deleteAll(ctx, karpenterNodePools); err != nil {
		return err
	}

	if err := k.terminate(ctx); err != nil {
		return err
	}

	for _, kind := range []karpenterKind{karpenterNodeClaims, karpenterEC2NodeClasses} {
		if err := k.deleteAll(ctx, kind); err != nil {
			return err
		}
	}

	if k.controllerReady(ctx) {
		k.waitGone(ctx)
	}

	if err := k.terminate(ctx); err != nil {
		return err
	}

	return k.release(ctx)
}

func (k *karpenterCleanup) list(ctx context.Context, kind karpenterKind) ([]unstructured.Unstructured, error) {
	l, err := k.dyn.Resource(kind.gvr).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return l.Items, nil
}

func (k *karpenterCleanup) delete(ctx context.Context, kind karpenterKind, name string) error {
	if err := k.dyn.Resource(kind.gvr).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	return nil
}

func (k *karpenterCleanup) deleteAll(ctx context.Context, kind karpenterKind) error {
	items, err := k.list(ctx, kind)
	if err != nil {
		return err
	}

	for i := range items {
		if items[i].GetDeletionTimestamp() != nil {
			continue
		}

		if err := k.delete(ctx, kind, items[i].GetName()); err != nil {
			return err
		}
	}

	return nil
}

func (k *karpenterCleanup) controllerReady(ctx context.Context) bool {
	d, err := k.kube.AppsV1().Deployments("kube-system").Get(ctx, "karpenter", metav1.GetOptions{})

	return err == nil && d.Status.ReadyReplicas > 0
}

func (k *karpenterCleanup) waitGone(ctx context.Context) {
	deadline := time.Now().Add(karpenterCleanupBudget)

	for {
		if k.empty(ctx) || !time.Now().Before(deadline) {
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(karpenterCleanupInterval):
		}
	}
}

func (k *karpenterCleanup) empty(ctx context.Context) bool {
	for _, kind := range karpenterKinds {
		items, err := k.list(ctx, kind)
		if err != nil || len(items) > 0 {
			return false
		}
	}

	return true
}

func (k *karpenterCleanup) release(ctx context.Context) error {
	var released []string

	defer func() {
		if len(released) > 0 {
			fmt.Fprintf(k.out, "NOTICE: released Karpenter resources the controller did not finalize: %s\n", strings.Join(released, ", "))
		}
	}()

	for _, kind := range karpenterKinds {
		items, err := k.list(ctx, kind)
		if err != nil {
			return err
		}

		for i := range items {
			name := items[i].GetName()

			if items[i].GetDeletionTimestamp() == nil {
				if err := k.delete(ctx, kind, name); err != nil {
					return err
				}
			}

			if len(items[i].GetFinalizers()) == 0 {
				continue
			}

			_, err := k.dyn.Resource(kind.gvr).Patch(ctx, name, types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`), metav1.PatchOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}

			released = append(released, kind.name+"/"+name)
		}
	}

	return nil
}

type karpenterInstance struct {
	ID   string `json:"id"`
	Tags []struct {
		Key   string `json:"Key"`
		Value string `json:"Value"`
	} `json:"tags"`
}

func (i karpenterInstance) belongsTo(cluster string) bool {
	pool, owner := false, false

	for _, t := range i.Tags {
		switch t.Key {
		case "karpenter.sh/nodepool":
			pool = true
		case "eks:eks-cluster-name":
			owner = t.Value == cluster
		}
	}

	return pool && owner
}

func (k *karpenterCleanup) terminate(ctx context.Context) error {
	out, err := awsCLI(ctx, k.region, "ec2", "describe-instances",
		"--filters",
		"Name=tag-key,Values=karpenter.sh/nodepool",
		"Name=tag:eks:eks-cluster-name,Values="+k.cluster,
		"Name=instance-state-name,Values=pending,running,stopping,stopped",
		"--query", "Reservations[].Instances[].{id:InstanceId,tags:Tags}",
		"--output", "json")
	if err != nil {
		return fmt.Errorf("%w: %v", errKarpenterTerminate, err)
	}

	var instances []karpenterInstance
	if err := json.Unmarshal(out, &instances); err != nil {
		return fmt.Errorf("%w: %v", errKarpenterTerminate, err)
	}

	var ids []string
	for _, i := range instances {
		if i.belongsTo(k.cluster) {
			ids = append(ids, i.ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	if _, err := awsCLI(ctx, k.region, append([]string{"ec2", "terminate-instances", "--instance-ids"}, ids...)...); err != nil {
		return fmt.Errorf("%w: %v", errKarpenterTerminate, err)
	}

	fmt.Fprintf(k.out, "NOTICE: terminated Karpenter instances before uninstall: %s\n", strings.Join(ids, ", "))

	return nil
}
