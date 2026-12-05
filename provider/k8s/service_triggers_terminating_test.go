package k8s_test

import (
	"context"
	"testing"
	"time"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// The fake tracker deletes at once, so the delete reactor keeps the object terminating, as KEDA's
// finalizer does, and the get reactor removes it on read number goneOnGet (0: never).
func terminatingScaledObjectClient(t *testing.T, ns, name string, terminating bool, goneOnGet int) *fake.FakeDynamicClient {
	t.Helper()
	markTerminating := func(u *unstructured.Unstructured) {
		now := am.Now()
		u.SetDeletionTimestamp(&now)
		u.SetFinalizers([]string{"finalizer.keda.sh"})
	}

	so := scaledObjectUnstructured(ns, name, 2, 8)
	if terminating {
		markTerminating(so)
	}
	dyn := fake.NewSimpleDynamicClient(newDynamicScheme(), so)

	dyn.PrependReactor("delete", "scaledobjects", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		obj, err := dyn.Tracker().Get(testScaledObjectGVR, ns, name)
		if err != nil {
			return true, nil, err
		}
		u, ok := obj.(*unstructured.Unstructured)
		if !ok {
			t.Fatalf("tracked ScaledObject is %T", obj)
		}
		markTerminating(u)
		return true, nil, dyn.Tracker().Update(testScaledObjectGVR, u, ns)
	})

	gets := 0
	dyn.PrependReactor("get", "scaledobjects", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		gets++
		if gets == goneOnGet {
			_ = dyn.Tracker().Delete(testScaledObjectGVR, ns, name)
		}
		return false, nil, nil
	})

	return dyn
}

func scaledObjectVerbs(dyn *fake.FakeDynamicClient) map[string]int {
	verbs := map[string]int{}
	for _, a := range dyn.Actions() {
		if a.GetResource().Resource == "scaledobjects" {
			verbs[a.GetVerb()]++
		}
	}
	return verbs
}

func shortenScaledObjectDeleteWait(t *testing.T) {
	prev := *k8s.ScaledObjectDeleteWaitForTest
	*k8s.ScaledObjectDeleteWaitForTest = 300 * time.Millisecond
	t.Cleanup(func() { *k8s.ScaledObjectDeleteWaitForTest = prev })
}

func TestServiceTriggersDisableWaitsForTerminatingScaledObject(t *testing.T) {
	t.Setenv("PROMETHEUS_URL", "http://prometheus:9090")
	shortenScaledObjectDeleteWait(t)

	kedaManifest := func(ms *manifest.Service) {
		ms.Scale.Count.Min = 0
		ms.Scale.Count.Max = 5
		ms.Scale.Keda = &manifest.ServiceScaleKeda{Triggers: []kedav1alpha1.ScaleTriggers{{
			Type:     "cron",
			Name:     "business-hours",
			Metadata: map[string]string{"timezone": "UTC", "start": "0 9 * * *", "end": "0 17 * * *", "desiredReplicas": "1"},
		}}}
	}
	queueManifest := func(ms *manifest.Service) {
		ms.Scale.Count.Min = 1
		ms.Scale.Count.Max = 6
		ms.Scale.Autoscale = &manifest.ServiceAutoscale{
			Cpu:        &manifest.AutoscaleMode{Threshold: 70},
			QueueDepth: &manifest.AutoscaleMode{Threshold: 25},
		}
	}

	cases := []struct {
		name      string
		manifest  func(*manifest.Service)
		goneOnGet int
		wantMax   int64
	}{
		{"scale.keda", kedaManifest, 2, 5},
		{"scale.autoscale queueDepth", queueManifest, 2, 6},
		{"scale.keda, still terminating at the deadline", kedaManifest, 0, 0},
		{"scale.autoscale queueDepth, still terminating at the deadline", queueManifest, 0, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk, _ := p.Cluster.(*kfake.Clientset)
				require.NoError(t, appCreate(kk, "rack1", "app1"))
				seedDeployment(t, kk, "rack1-app1", "worker", 2)
				dep, err := kk.AppsV1().Deployments("rack1-app1").Get(context.TODO(), "worker", am.GetOptions{})
				require.NoError(t, err)
				dep.Annotations = map[string]string{
					k8s.ServiceTriggersOverrideAnnotation:    k8s.ServiceTriggersOverrideValueOn,
					k8s.ServiceTriggersOverrideCRDAnnotation: k8s.TriggersCRDKeda,
				}
				_, err = kk.AppsV1().Deployments("rack1-app1").Update(context.TODO(), dep, am.UpdateOptions{})
				require.NoError(t, err)

				dyn := terminatingScaledObjectClient(t, "rack1-app1", "worker", false, tc.goneOnGet)
				p.DynamicClient = dyn
				p.TriggersOverrideManifestServiceHook = func(_, s string) (*manifest.Service, error) {
					ms := &manifest.Service{Name: s}
					tc.manifest(ms)
					return ms, nil
				}

				require.NoError(t, p.ServiceTriggersDisable("app1", "worker", "alice@example.com"))

				verbs := scaledObjectVerbs(dyn)
				require.Zero(t, verbs["update"], "must never write to a terminating ScaledObject: %v", verbs)

				so, err := dyn.Resource(testScaledObjectGVR).Namespace("rack1-app1").Get(context.TODO(), "worker", am.GetOptions{})
				require.NoError(t, err)

				if tc.goneOnGet == 0 {
					require.Zero(t, verbs["create"], "%v", verbs)
					require.NotNil(t, so.GetDeletionTimestamp())
					return
				}

				require.Equal(t, 1, verbs["create"], "%v", verbs)
				require.Nil(t, so.GetDeletionTimestamp())
				maxReplicas, _, _ := unstructured.NestedInt64(so.Object, "spec", "maxReplicaCount")
				require.Equal(t, tc.wantMax, maxReplicas)
			})
		})
	}
}

func TestServiceTriggersEnableWaitsForTerminatingScaledObject(t *testing.T) {
	t.Setenv("PROMETHEUS_URL", "http://prometheus:9090")
	shortenScaledObjectDeleteWait(t)

	cases := []struct {
		name      string
		goneOnGet int
		wantErr   bool
	}{
		{"deleted during the wait", 2, false},
		{"still terminating at the deadline", 0, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk, _ := p.Cluster.(*kfake.Clientset)
				require.NoError(t, appCreate(kk, "rack1", "app1"))
				seedDeployment(t, kk, "rack1-app1", "worker", 1)
				p.IsKedaEnabled = true
				dyn := terminatingScaledObjectClient(t, "rack1-app1", "worker", true, tc.goneOnGet)
				p.DynamicClient = dyn

				opts := structs.ServiceTriggersOptions{Min: 1, Max: 5, Triggers: []structs.TriggerSpec{{Type: structs.TriggerTypeQueueDepth, Threshold: 10}}}
				err := p.ServiceTriggersEnable("app1", "worker", opts, "alice@example.com")

				verbs := scaledObjectVerbs(dyn)
				require.Zero(t, verbs["update"], "must never write to a terminating ScaledObject: %v", verbs)

				dep, depErr := kk.AppsV1().Deployments("rack1-app1").Get(context.TODO(), "worker", am.GetOptions{})
				require.NoError(t, depErr)

				if tc.wantErr {
					require.ErrorContains(t, err, "still being deleted")
					require.Zero(t, verbs["create"], "%v", verbs)
					require.NotContains(t, dep.Annotations, k8s.ServiceTriggersOverrideAnnotation)
					return
				}

				require.NoError(t, err)
				require.Equal(t, 1, verbs["create"], "%v", verbs)
				require.Equal(t, k8s.TriggersCRDKeda, dep.Annotations[k8s.ServiceTriggersOverrideCRDAnnotation])
			})
		})
	}
}
