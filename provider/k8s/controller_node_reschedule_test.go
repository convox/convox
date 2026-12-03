package k8s

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
	appsv1 "k8s.io/api/apps/v1"
	ac "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const rescheduleAnnotation = "convox.com/triggered-reschedule-for-node"

func TestTriggerDeploymentRescheduleTakesKeyFromTerraform(t *testing.T) {
	ctx := context.TODO()
	cs := fake.NewClientset()

	d := &appsv1.Deployment{ObjectMeta: am.ObjectMeta{Namespace: "rack-system", Name: "api"}}
	d.Spec.Template.Annotations = map[string]string{rescheduleAnnotation: ""}
	_, err := cs.AppsV1().Deployments("rack-system").Create(ctx, d, am.CreateOptions{FieldManager: "HashiCorp"})
	require.NoError(t, err)

	require.NoError(t, newGpuTestController(cs, &gpuTestEngine{}).triggerDeploymentReschedule("api", "rack-system", "node1/hash1"))

	d, err = cs.AppsV1().Deployments("rack-system").Get(ctx, "api", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "node1/hash1", d.Spec.Template.Annotations[rescheduleAnnotation])
}

func TestRescheduleWritesOneValuePerDeployment(t *testing.T) {
	const ns = "rack1-app1"

	pod := func(namespace, name, hash string, created time.Time, labels map[string]string) *ac.Pod {
		p := &ac.Pod{
			ObjectMeta: am.ObjectMeta{Namespace: namespace, Name: name, CreationTimestamp: am.NewTime(created), Labels: map[string]string{}},
			Spec:       ac.PodSpec{NodeName: "node1"},
			Status:     ac.PodStatus{Phase: ac.PodRunning},
		}
		if hash != "" {
			p.Labels["pod-template-hash"] = hash
		}
		maps.Copy(p.Labels, labels)
		return p
	}
	web := map[string]string{"app": "app1", "service": "web", "system": "convox"}
	autoscaler := map[string]string{"app": "cluster-autoscaler"}
	now := time.Now()

	client := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: am.ObjectMeta{Namespace: ns, Name: "web"}},
		&appsv1.Deployment{ObjectMeta: am.ObjectMeta{Namespace: "kube-system", Name: "cluster-autoscaler"}},
		&policyv1.PodDisruptionBudget{
			ObjectMeta: am.ObjectMeta{Namespace: ns, Name: "web", Labels: map[string]string{"app": "app1", "service": "web", "system": "convox"}},
		},
		pod(ns, "web-new", "hash-new", now, web),
		pod(ns, "web-old", "hash-old", now.Add(-time.Hour), web),
		pod(ns, "timer-1", "", now.Add(-2*time.Hour), map[string]string{"app": "app1", "service": "web", "system": "convox", "type": "timer"}),
		pod("kube-system", "cluster-autoscaler-new", "ca-new", now, autoscaler),
		pod("kube-system", "cluster-autoscaler-old", "ca-old", now.Add(-time.Hour), autoscaler),
	)
	c := newGpuTestController(client, &gpuTestEngine{})

	for range 3 {
		c.findAndRescheduleDeploymentWithOneReplica("node1")
	}

	values := map[string]map[string]bool{}
	for _, a := range client.Actions() {
		p, ok := a.(k8stesting.PatchAction)
		if !ok || p.GetResource().Resource != "deployments" {
			continue
		}
		var d appsv1.Deployment
		require.NoError(t, json.Unmarshal(p.GetPatch(), &d))
		if values[p.GetName()] == nil {
			values[p.GetName()] = map[string]bool{}
		}
		values[p.GetName()][d.Spec.Template.Annotations[rescheduleAnnotation]] = true
	}
	require.Equal(t, map[string]map[string]bool{
		"web":                {"node1/hash-old": true},
		"cluster-autoscaler": {"node1/ca-old": true},
	}, values)
}

func TestRescheduleAnnotationKeptByTerraform(t *testing.T) {
	const ignored = `spec[0].template[0].metadata[0].annotations["` + rescheduleAnnotation + `"]`

	tests := []struct {
		file       string
		deployment string
	}{
		{file: "api/k8s/main.tf", deployment: "api"},
		{file: "api/k8s/atom.tf", deployment: "atom"},
		{file: "resolver/k8s/main.tf", deployment: "resolver"},
		{file: "router/nginx/main.tf", deployment: "ingress-nginx"},
		{file: "router/nginx/main.tf", deployment: "ingress-nginx-internal"},
		{file: "cluster/aws/autoscaler.tf", deployment: "autoscaler"},
	}

	for _, tt := range tests {
		t.Run(tt.deployment, func(t *testing.T) {
			body, src := parseTerraformFile(t, filepath.Join("..", "..", "terraform", tt.file))
			d := terraformModule{body: body, src: src}.deployment(t, tt.deployment)

			annotations, ok := nestedTerraformBlock(t, d, "spec", "template", "metadata").Body.Attributes["annotations"]
			require.True(t, ok, "pod template annotations")
			assert.True(t, hasEmptyKey(annotations.Expr, rescheduleAnnotation), "Terraform 0.13 applies ignore_changes only to a key present in the config, with any value")

			lifecycle := nestedTerraformBlock(t, d, "lifecycle").Body.Attributes["ignore_changes"]
			require.NotNil(t, lifecycle, "lifecycle ignore_changes")

			tuple, ok := lifecycle.Expr.(*hclsyntax.TupleConsExpr)
			require.True(t, ok, "ignore_changes is a list")

			var entries []string
			for _, e := range tuple.Exprs {
				entries = append(entries, string(e.Range().SliceBytes(src)))
			}
			assert.Contains(t, entries, ignored)
		})
	}
}

func hasEmptyKey(expr hclsyntax.Expression, key string) bool {
	found := false

	_ = hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		obj, ok := n.(*hclsyntax.ObjectConsExpr)
		if !ok {
			return nil
		}

		for _, item := range obj.Items {
			k, _ := item.KeyExpr.Value(nil)
			v, _ := item.ValueExpr.Value(nil)

			if k.RawEquals(cty.StringVal(key)) && v.RawEquals(cty.StringVal("")) {
				found = true
			}
		}

		return nil
	})

	return found
}
