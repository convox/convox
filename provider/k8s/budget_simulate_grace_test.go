package k8s

import (
	"context"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestAppBudgetSimulateReportsTerminationGrace(t *testing.T) {
	seconds := func(s int64) *int64 { return &s }
	const services = "services:\n  web:\n    build: .\n  worker:\n    build: .\n  jobs:\n    build: .\nbudget:\n"

	for _, tc := range []struct {
		name, budget string
		graces       map[string]*int64
		want         string
	}{
		{"longest service grace", "  shutdownGracePeriod: 20s\n", map[string]*int64{"web": seconds(30), "worker": seconds(90), "jobs": nil}, "1m30s"},
		{"exempt service is left out", "  shutdownGracePeriod: 20s\n  neverAutoShutdown: [worker]\n", map[string]*int64{"web": seconds(10), "worker": seconds(90), "jobs": nil}, "30s"},
		{"value that is not a duration", "  shutdownGracePeriod: \" \"\n", map[string]*int64{"web": seconds(30)}, "30s"},
		{"no service to stop", "", nil, "0s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, kk, kc := minimalProvider(t)
			createAppNamespace(t, kk, "rack1", "app1")
			createRelease(t, kc, "rack1-app1", "rel1", services+tc.budget)
			p.DynamicClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
				scaledObjectGVR: "ScaledObjectList",
			})

			ns, err := kk.CoreV1().Namespaces().Get(context.TODO(), "rack1-app1", am.GetOptions{})
			require.NoError(t, err)
			if ns.Annotations == nil {
				ns.Annotations = map[string]string{}
			}
			ns.Annotations[structs.BudgetConfigAnnotation] = `{"monthly-cap-usd":100,"at-cap-action":"auto-shutdown"}`
			_, err = kk.CoreV1().Namespaces().Update(context.TODO(), ns, am.UpdateOptions{})
			require.NoError(t, err)

			for name, grace := range tc.graces {
				_, err := kk.AppsV1().Deployments("rack1-app1").Create(context.TODO(), &appsv1.Deployment{
					ObjectMeta: am.ObjectMeta{Name: name},
					Spec:       appsv1.DeploymentSpec{Template: ac.PodTemplateSpec{Spec: ac.PodSpec{TerminationGracePeriodSeconds: grace}}},
				}, am.CreateOptions{})
				require.NoError(t, err)
			}

			res, err := p.AppBudgetSimulate("app1")
			require.NoError(t, err)
			require.Equal(t, tc.want, res.ShutdownGracePeriod)
		})
	}
}
