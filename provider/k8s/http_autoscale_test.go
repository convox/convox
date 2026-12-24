package k8s_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/json"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
)

const httpAutoscaleManifest = `services:
  web:
    build: .
    domain: www.example.org,Shop.example.org
    port: 3000
    timeout: 30
    scale:
      min: 0
      max: 5
      autoscale:
        http:
          concurrency: 10
          requestRate: 50
`

const httpAutoscaleRemovedManifest = `services:
  web:
    build: .
    domain: new.example.org,shop.example.org
    port: 3000
    scale:
      count: 2
`

func httpDynamicClient(objs ...runtime.Object) *fake.FakeDynamicClient {
	return fake.NewSimpleDynamicClientWithCustomListKinds(newDynamicScheme(), map[schema.GroupVersionResource]string{
		{Group: "http.keda.sh", Version: "v1beta1", Resource: "interceptorroutes"}: "InterceptorRouteList",
	}, objs...)
}

func interceptorRoute(ns, name string, hosts ...interface{}) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "http.keda.sh/v1beta1",
		"kind":       "InterceptorRoute",
		"metadata":   map[string]interface{}{"name": name, "namespace": ns},
		"spec":       map[string]interface{}{"rules": []interface{}{map[string]interface{}{"hosts": hosts}}},
	}}
}

type renderedObject struct {
	unstructured.Unstructured
	index int
}

// promoteHttp promotes a release over an active one and returns the applied objects by kind and name.
func promoteHttp(t *testing.T, p *k8s.Provider, active, next string) (map[string]renderedObject, error) {
	t.Helper()

	kk, _ := p.Cluster.(*kfake.Clientset)
	kc, _ := p.Convox.(*cvfake.Clientset)
	aa, _ := p.Atom.(*atom.MockInterface)

	id := "release2"
	require.NoError(t, appCreateAtRelease(kk, "release1"))
	require.NoError(t, buildCreate(kc, "rack1-app1", "build1", "basic"))
	require.NoError(t, releaseCreateInline(kc, "rack1-app1", "release1", active))
	if next == "" {
		id = "release1"
	} else {
		require.NoError(t, releaseCreateInline(kc, "rack1-app1", "release2", next))
	}

	objects := map[string]renderedObject{}

	aa.On("Status", "rack1-app1", "app").Return("Running", "release1", nil).Maybe()
	aa.On("Apply", "rack1-app1", "app", mock.Anything).Return(nil).Maybe().Run(func(args mock.Arguments) {
		cfg, ok := args.Get(2).(*atom.ApplyConfig)
		require.True(t, ok)

		dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(cfg.Template), 4096)
		for i := 0; ; i++ {
			var raw runtime.RawExtension
			err := dec.Decode(&raw)
			if errors.Is(err, io.EOF) {
				return
			}
			require.NoError(t, err)

			o := renderedObject{index: i}
			if len(raw.Raw) > 0 {
				require.NoError(t, json.Unmarshal(raw.Raw, &o.Object))
			}
			if len(o.Object) > 0 {
				objects[o.GetKind()+"/"+o.GetName()] = o
			}
		}
	})

	return objects, p.ReleasePromote("app1", id, structs.ReleasePromoteOptions{})
}

func ingressBackends(t *testing.T, o renderedObject) []string {
	t.Helper()

	backends := []string{}
	rules, _, err := unstructured.NestedSlice(o.Object, "spec", "rules")
	require.NoError(t, err)

	for _, r := range rules {
		rm, ok := r.(map[string]interface{})
		require.True(t, ok)
		paths, _, err := unstructured.NestedSlice(rm, "http", "paths")
		require.NoError(t, err)
		for _, p := range paths {
			pm, ok := p.(map[string]interface{})
			require.True(t, ok)
			name, _, _ := unstructured.NestedString(pm, "backend", "service", "name")
			port, _, _ := unstructured.NestedFieldNoCopy(pm, "backend", "service", "port", "number")
			backends = append(backends, fmt.Sprintf("%s:%v", name, port))
		}
	}

	return backends
}

func triggerNames(t *testing.T, so *unstructured.Unstructured) []string {
	t.Helper()

	names := []string{}
	triggers, _, err := unstructured.NestedSlice(so.Object, "spec", "triggers")
	require.NoError(t, err)
	for _, tr := range triggers {
		tm, ok := tr.(map[string]interface{})
		require.True(t, ok)
		names = append(names, fmt.Sprint(tm["name"]))
	}

	return names
}

func enableHttp(p *k8s.Provider, objs ...runtime.Object) {
	p.IsKedaEnabled = true
	p.IsKedaHttpEnabled = true
	p.DynamicClient = httpDynamicClient(objs...)
}

func TestReleasePromoteHttpAutoscale(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		enableHttp(p)

		objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, httpAutoscaleManifest)
		require.NoError(t, err)

		route, ok := objects["InterceptorRoute/web"]
		require.True(t, ok)
		require.Equal(t, map[string]interface{}{
			"target": map[string]interface{}{"service": "web", "port": int64(3000)},
			"rules": []interface{}{map[string]interface{}{"hosts": []interface{}{
				"shop.example.org", "web-http.rack1-app1", "web-http.rack1-app1.svc", "web-http.rack1-app1.svc.cluster.local", "web.app1.domain1", "www.example.org",
			}}},
			"scalingMetric": map[string]interface{}{
				"concurrency": map[string]interface{}{"targetValue": int64(10)},
				"requestRate": map[string]interface{}{"targetValue": int64(50)},
			},
			"timeouts": map[string]interface{}{"readiness": "29s", "responseHeader": "0s"},
		}, route.Object["spec"])

		svc, ok := objects["Service/web-http"]
		require.True(t, ok)
		require.Equal(t, "rack1-app1", svc.GetNamespace())
		name, _, _ := unstructured.NestedString(svc.Object, "spec", "externalName")
		require.Equal(t, "keda-add-ons-http-interceptor-proxy.keda.svc.cluster.local", name)

		ingress, ok := objects["Ingress/web"]
		require.True(t, ok)
		require.Equal(t, []string{"web-http:8080", "web-http:8080", "web-http:8080"}, ingressBackends(t, ingress))
		require.Less(t, route.index, ingress.index)
		require.Less(t, svc.index, ingress.index)

		so, ok := objects["ScaledObject/web"]
		require.True(t, ok)
		triggers, _, _ := unstructured.NestedSlice(so.Object, "spec", "triggers")
		require.Equal(t, []interface{}{map[string]interface{}{
			"type": "external-push",
			"name": "convox-http",
			"metadata": map[string]interface{}{
				"scalerAddress":    "keda-add-ons-http-external-scaler.keda:9090",
				"interceptorRoute": "web",
				"concurrency":      "10",
				"requestRate":      "50",
				"release":          "RELEASE2",
			},
		}}, triggers)

		minimum, _, _ := unstructured.NestedInt64(so.Object, "spec", "minReplicaCount")
		require.Zero(t, minimum)
	})
}

func TestReleasePromoteHttpAutoscaleVariants(t *testing.T) {
	const autoscale = "    scale:\n      min: 0\n      max: 5\n      autoscale:\n        http:\n          requestRate: 50\n"

	t.Run("request rate alone counts open requests", func(t *testing.T) {
		testProvider(t, func(p *k8s.Provider) {
			enableHttp(p)
			objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, "services:\n  web:\n    build: .\n    port: 3000\n"+autoscale)
			require.NoError(t, err)
			target, _, _ := unstructured.NestedInt64(objects["InterceptorRoute/web"].Object, "spec", "scalingMetric", "concurrency", "targetValue")
			require.Equal(t, int64(2147483647), target)
		})
	})

	t.Run("internal service gets the cluster address only", func(t *testing.T) {
		testProvider(t, func(p *k8s.Provider) {
			enableHttp(p)
			objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, "services:\n  web:\n    build: .\n    internal: true\n    domain: a.example.org\n    port: 3000\n    timeout: 1\n"+autoscale)
			require.NoError(t, err)
			require.NotContains(t, objects, "Ingress/web")
			rules, _, _ := unstructured.NestedSlice(objects["InterceptorRoute/web"].Object, "spec", "rules")
			require.Equal(t, []interface{}{map[string]interface{}{"hosts": []interface{}{
				"web-http.rack1-app1", "web-http.rack1-app1.svc", "web-http.rack1-app1.svc.cluster.local",
			}}}, rules)
			readiness, _, _ := unstructured.NestedString(objects["InterceptorRoute/web"].Object, "spec", "timeouts", "readiness")
			require.Equal(t, "1s", readiness)
		})
	})

	t.Run("internal router", func(t *testing.T) {
		testProvider(t, func(p *k8s.Provider) {
			enableHttp(p)
			objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, "services:\n  web:\n    build: .\n    internalRouter: true\n    port: 3000\n"+autoscale)
			require.NoError(t, err)
			ingress, ok := objects["Ingress/web-internal"]
			require.True(t, ok)
			require.Equal(t, []string{"web-http:8080"}, ingressBackends(t, ingress))
			host := p.ServiceHost("app1", manifest.Service{Name: "web", InternalRouter: true})
			require.Contains(t, fmt.Sprint(objects["InterceptorRoute/web"].Object["spec"]), host)
		})
	})

	t.Run("hosts split into rules of 16", func(t *testing.T) {
		testProvider(t, func(p *k8s.Provider) {
			enableHttp(p)
			domains := make([]string, 30)
			for i := range domains {
				domains[i] = fmt.Sprintf("d%02d.example.org", i)
			}
			objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, "services:\n  web:\n    build: .\n    domain: "+strings.Join(domains, ",")+"\n    port: 3000\n"+autoscale)
			require.NoError(t, err)
			rules, _, _ := unstructured.NestedSlice(objects["InterceptorRoute/web"].Object, "spec", "rules")
			total := 0
			for _, r := range rules {
				rm, ok := r.(map[string]interface{})
				require.True(t, ok)
				hosts, _, _ := unstructured.NestedStringSlice(rm, "hosts")
				require.LessOrEqual(t, len(hosts), 16)
				total += len(hosts)
			}
			require.Equal(t, 34, total)
		})
	})

	t.Run("queue depth without prometheus keeps the http trigger", func(t *testing.T) {
		t.Setenv("PROMETHEUS_URL", "")
		testProvider(t, func(p *k8s.Provider) {
			enableHttp(p)
			objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, "services:\n  web:\n    build: .\n    port: 3000\n"+autoscale+"        queueDepth:\n          threshold: 5\n        cpu:\n          threshold: 70\n")
			require.NoError(t, err)
			so, ok := objects["ScaledObject/web"]
			require.True(t, ok)
			require.Equal(t, []string{"convox-cpu", "convox-http"}, triggerNames(t, &so.Unstructured))
		})
	})
}

func TestReleasePromoteHttpAutoscaleRemoved(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		enableHttp(p)

		objects, err := promoteHttp(t, p, httpAutoscaleManifest, httpAutoscaleRemovedManifest)
		require.NoError(t, err)

		require.Contains(t, objects, "Service/web-http")
		require.NotContains(t, objects, "ScaledObject/web")
		require.Equal(t, []string{"web:3000", "web:3000", "web:3000"}, ingressBackends(t, objects["Ingress/web"]))

		rules, _, _ := unstructured.NestedSlice(objects["InterceptorRoute/web"].Object, "spec", "rules")
		require.Equal(t, []interface{}{map[string]interface{}{"hosts": []interface{}{
			"shop.example.org", "web-http.rack1-app1", "web-http.rack1-app1.svc", "web-http.rack1-app1.svc.cluster.local", "web.app1.domain1",
		}}}, rules)
	})
}

func TestReleasePromoteHttpAutoscaleRemovedSkipsRoute(t *testing.T) {
	tests := map[string]string{
		"no port":     "services:\n  web:\n    build: .\n",
		"name reused": httpAutoscaleRemovedManifest + "  web-http:\n    build: .\n    port: 4000\n",
	}

	for name, next := range tests {
		t.Run(name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p)
				objects, err := promoteHttp(t, p, httpAutoscaleManifest, next)
				require.NoError(t, err)
				require.NotContains(t, objects, "InterceptorRoute/web")
			})
		})
	}
}

func TestReleasePromoteHttpAutoscaleRefused(t *testing.T) {
	internal := strings.Replace(httpAutoscaleManifest, "    port:", "    internal: true\n    port:", 1)

	tests := []struct {
		name  string
		next  string
		setup func(p *k8s.Provider)
		err   string
	}{
		{"add-on off", httpAutoscaleManifest, func(p *k8s.Provider) { p.IsKedaHttpEnabled = false }, "convox rack params set keda_enable=true keda_http_enable=true"},
		{"contour", httpAutoscaleManifest, func(p *k8s.Provider) { p.RouterType = "contour" }, "router_type=contour"},
		{"isolated internal", internal, func(p *k8s.Provider) { p.NetworkPolicyEnabled = true }, "network_policy_enable=true"},
		{"host in another app", httpAutoscaleManifest, func(p *k8s.Provider) {
			p.DynamicClient = httpDynamicClient(interceptorRoute("rack1-prod", "store", "shop.example.org"))
		}, "shop.example.org is already used by service store in namespace rack1-prod"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p)
				tt.setup(p)
				objects, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, tt.next)
				require.ErrorContains(t, err, tt.err)
				require.Empty(t, objects)

				var he *structs.HttpError
				require.ErrorAs(t, err, &he)
				require.Equal(t, 400, he.Code())
			})
		})
	}
}

func TestReleasePromoteHttpAutoscaleOwnRoute(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		enableHttp(p, interceptorRoute("rack1-app1", "old", "shop.example.org"), interceptorRoute("rack1-other", "web", "other.example.org"))
		_, err := promoteHttp(t, p, httpAutoscaleRemovedManifest, httpAutoscaleManifest)
		require.NoError(t, err)
	})
}

func TestReleaseRepromoteHttpAutoscaleAddOnOff(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		p.IsKedaEnabled = true

		objects, err := promoteHttp(t, p, httpAutoscaleManifest, "")
		require.NoError(t, err)

		require.NotContains(t, objects, "InterceptorRoute/web")
		require.NotContains(t, objects, "Service/web-http")
		require.NotContains(t, objects, "ScaledObject/web")
		require.Equal(t, []string{"web:3000", "web:3000", "web:3000"}, ingressBackends(t, objects["Ingress/web"]))
	})
}

func httpOverrideHook(p *k8s.Provider) {
	p.TriggersOverrideManifestServiceHook = func(_, s string) (*manifest.Service, error) {
		ms := &manifest.Service{Name: s, Port: manifest.ServicePortScheme{Port: 3000, Scheme: "http"}}
		ms.Scale.Count.Max = 4
		ms.Scale.Autoscale = &manifest.ServiceAutoscale{Http: &manifest.ServiceAutoscaleHttp{Concurrency: 10}}
		return ms, nil
	}
}

func TestServiceTriggersKedaOverrideKeepsHttp(t *testing.T) {
	t.Setenv("PROMETHEUS_URL", "http://prometheus:9090")

	for name, existing := range map[string][]runtime.Object{
		"create": nil,
		"update": {&unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "keda.sh/v1alpha1",
			"kind":       "ScaledObject",
			"metadata":   map[string]interface{}{"name": "web", "namespace": "rack1-app1"},
			"spec":       map[string]interface{}{"triggers": []interface{}{}},
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk, _ := p.Cluster.(*kfake.Clientset)
				require.NoError(t, appCreate(kk, "rack1", "app1"))
				seedDeployment(t, kk, "rack1-app1", "web", 1)
				enableHttp(p, existing...)
				httpOverrideHook(p)

				require.NoError(t, p.ServiceTriggersEnable("app1", "web", structs.ServiceTriggersOptions{
					Min: 0, Max: 4, Triggers: []structs.TriggerSpec{{Type: structs.TriggerTypeQueueDepth, Threshold: 5}},
				}, "alice@example.com"))

				so, err := p.DynamicClient.Resource(testScaledObjectGVR).Namespace("rack1-app1").Get(context.TODO(), "web", am.GetOptions{})
				require.NoError(t, err)
				require.Equal(t, []string{"convox-queue-depth", "convox-http"}, triggerNames(t, so))
			})
		})
	}
}

func seedOverride(t *testing.T, p *k8s.Provider, crd string) {
	kk, _ := p.Cluster.(*kfake.Clientset)
	seedDeployment(t, kk, "rack1-app1", "web", 1)

	dep, err := kk.AppsV1().Deployments("rack1-app1").Get(context.TODO(), "web", am.GetOptions{})
	require.NoError(t, err)

	dep.Labels["atom"] = "abc"
	dep.Annotations = map[string]string{
		k8s.ServiceTriggersOverrideAnnotation:    k8s.ServiceTriggersOverrideValueOn,
		k8s.ServiceTriggersOverrideCRDAnnotation: crd,
	}

	_, err = kk.AppsV1().Deployments("rack1-app1").Update(context.TODO(), dep, am.UpdateOptions{})
	require.NoError(t, err)
}

func liveScaledObject(triggers ...string) *unstructured.Unstructured {
	ts := []interface{}{}
	for _, name := range triggers {
		ts = append(ts, map[string]interface{}{"name": name})
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "keda.sh/v1alpha1",
		"kind":       "ScaledObject",
		"metadata":   map[string]interface{}{"name": "web", "namespace": "rack1-app1"},
		"spec":       map[string]interface{}{"triggers": ts},
	}}
}

func getScaledObject(t *testing.T, p *k8s.Provider) *unstructured.Unstructured {
	so, err := p.DynamicClient.Resource(testScaledObjectGVR).Namespace("rack1-app1").Get(context.TODO(), "web", am.GetOptions{})
	require.NoError(t, err)

	return so
}

func TestReleasePromoteHttpOverride(t *testing.T) {
	changed := strings.Replace(httpAutoscaleManifest, "concurrency: 10", "concurrency: 20", 1)
	moved := strings.Replace(httpAutoscaleManifest, "port: 3000", "port: 4000", 1)

	for name, tc := range map[string]struct {
		crd, active, next string
		refused           bool
	}{
		"added":            {k8s.TriggersCRDKeda, httpAutoscaleRemovedManifest, httpAutoscaleManifest, true},
		"changed":          {k8s.TriggersCRDKeda, httpAutoscaleManifest, changed, true},
		"removed":          {k8s.TriggersCRDKeda, httpAutoscaleManifest, httpAutoscaleRemovedManifest, true},
		"unchanged":        {k8s.TriggersCRDKeda, httpAutoscaleManifest, moved, false},
		"never had":        {k8s.TriggersCRDKeda, httpAutoscaleRemovedManifest, httpAutoscaleRemovedManifest, false},
		"re-promote":       {k8s.TriggersCRDKeda, httpAutoscaleManifest, "", false},
		"added, hpa":       {k8s.TriggersCRDHPA, httpAutoscaleRemovedManifest, httpAutoscaleManifest, false},
		"added, no toggle": {"", httpAutoscaleRemovedManifest, httpAutoscaleManifest, false},
	} {
		t.Run(name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p, liveScaledObject("convox-queue-depth"))
				if tc.crd != "" {
					seedOverride(t, p, tc.crd)
				}

				_, err := promoteHttp(t, p, tc.active, tc.next)
				if tc.refused {
					require.ErrorContains(t, err, "scale.autoscale.http can not change while a triggers override is active")
					return
				}
				require.NoError(t, err)
			})
		})
	}
}

func TestReleasePromoteHttpRestartsCooldown(t *testing.T) {
	for name, tc := range map[string]struct {
		active string
		want   bool
	}{
		"trigger added": {httpAutoscaleRemovedManifest, true},
		"trigger kept":  {httpAutoscaleManifest, false},
		"new service":   {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p, liveScaledObject("custom"))

				_, err := promoteHttp(t, p, tc.active, httpAutoscaleManifest)
				require.NoError(t, err)

				_, found, _ := unstructured.NestedString(getScaledObject(t, p).Object, "status", "lastActiveTime")
				require.Equal(t, tc.want, found)
			})
		})
	}
}

func TestServiceTriggersOverrideHttpPortFromEnvironment(t *testing.T) {
	t.Setenv("PROMETHEUS_URL", "http://prometheus:9090")

	testProvider(t, func(p *k8s.Provider) {
		enableHttp(p)

		kk, _ := p.Cluster.(*kfake.Clientset)
		kc, _ := p.Convox.(*cvfake.Clientset)
		require.NoError(t, appCreateAtRelease(kk, "release1"))
		seedDeployment(t, kk, "rack1-app1", "web", 1)
		require.NoError(t, releaseCreateInline(kc, "rack1-app1", "release1", strings.Replace(httpAutoscaleManifest, "port: 3000", "port: ${PORT}", 1)))

		r, err := kc.ConvoxV1().Releases("rack1-app1").Get("release1", am.GetOptions{})
		require.NoError(t, err)
		r.Spec.Env = "PORT=3000"
		_, err = kc.ConvoxV1().Releases("rack1-app1").Update(r)
		require.NoError(t, err)

		require.NoError(t, p.ServiceTriggersEnable("app1", "web", structs.ServiceTriggersOptions{
			Min: 0, Max: 4, Triggers: []structs.TriggerSpec{{Type: structs.TriggerTypeQueueDepth, Threshold: 5}},
		}, "alice@example.com"))
		require.Equal(t, []string{"convox-queue-depth", "convox-http"}, triggerNames(t, getScaledObject(t, p)))
	})
}

func TestServiceTriggersDisableReinstatesHttp(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		kk, _ := p.Cluster.(*kfake.Clientset)
		require.NoError(t, appCreate(kk, "rack1", "app1"))
		seedOverride(t, p, k8s.TriggersCRDHPA)

		enableHttp(p)
		httpOverrideHook(p)

		require.NoError(t, p.ServiceTriggersDisable("app1", "web", "alice@example.com"))

		so := getScaledObject(t, p)
		require.Equal(t, []string{"convox-http"}, triggerNames(t, so))
		require.Equal(t, "abc", so.GetLabels()["atom"])
		require.Contains(t, so.GetAnnotations()[ac.LastAppliedConfigAnnotation], `"atom":"abc"`)
	})
}

func TestServiceTriggersDisableWithoutHttpKeepsScaledObjectUnlabeled(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		kk, _ := p.Cluster.(*kfake.Clientset)
		require.NoError(t, appCreate(kk, "rack1", "app1"))
		seedOverride(t, p, k8s.TriggersCRDHPA)

		enableHttp(p)
		p.TriggersOverrideManifestServiceHook = func(_, s string) (*manifest.Service, error) {
			ms := &manifest.Service{Name: s}
			ms.Scale.Count.Max = 4
			ms.Scale.Keda = &manifest.ServiceScaleKeda{Triggers: []kedav1alpha1.ScaleTriggers{{Type: "cron", Name: "own"}}}
			return ms, nil
		}

		require.NoError(t, p.ServiceTriggersDisable("app1", "web", "alice@example.com"))

		so := getScaledObject(t, p)
		require.Equal(t, []string{"own"}, triggerNames(t, so))
		require.Empty(t, so.GetLabels())
		require.Empty(t, so.GetAnnotations())
	})
}

func TestAppUpdateHttpAutoscaleAddOnOff(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		p.IsKedaEnabled = true
		_, err := promoteHttp(t, p, httpAutoscaleManifest, "")
		require.NoError(t, err)
		require.NoError(t, p.AppUpdate("app1", structs.AppUpdateOptions{Lock: options.Bool(true)}))
	})
}

const cronManifest = `services:
  web:
    build: .
    port: 3000
    scale:
      min: 0
      max: 5
      keda:
        idleReplicaCount: 0
        triggers:
          - type: cron
            metadata: {timezone: UTC, start: 0 8 * * *, end: 0 9 * * *, desiredReplicas: "2"}
`

func onContour(p *k8s.Provider) {
	kk, _ := p.Cluster.(*kfake.Clientset)
	kk.Resources = append(kk.Resources, &am.APIResourceList{GroupVersion: "projectcontour.io/v1"})
	p.DiscoveryClient = kk.Discovery()
	p.RouterType = "contour"
}

func TestReleaseRepromoteHttpAutoscaleContour(t *testing.T) {
	const idle = "      keda:\n        idleReplicaCount: 0\n        triggers:\n          - type: cron\n            metadata: {timezone: UTC, start: 0 8 * * *, end: 0 9 * * *, desiredReplicas: \"2\"}\n"
	internal := strings.Replace(httpAutoscaleManifest, "    domain: www.example.org,Shop.example.org\n", "    internal: true\n", 1)

	for _, tt := range []struct {
		name, manifest string
		contour        bool
		min            int64
		idle           bool
	}{
		{"nginx", httpAutoscaleManifest, false, 0, false},
		{"nginx idle", httpAutoscaleManifest + idle, false, 0, true},
		{"contour", httpAutoscaleManifest, true, 1, false},
		{"contour min 2", strings.Replace(httpAutoscaleManifest, "min: 0", "min: 2", 1), true, 2, false},
		{"contour max 1", strings.Replace(httpAutoscaleManifest, "max: 5", "max: 1", 1), true, 1, false},
		{"contour idle", httpAutoscaleManifest + idle, true, 1, false},
		{"contour idle min 2", strings.Replace(httpAutoscaleManifest, "min: 0", "min: 2", 1) + idle, true, 2, false},
		{"contour internal router", strings.Replace(httpAutoscaleManifest, "    port: 3000\n", "    port: 3000\n    internalRouter: true\n", 1), true, 1, false},
		{"contour internal", internal + idle, true, 0, true},
		{"contour without the trigger", cronManifest, true, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p)
				if tt.contour {
					onContour(p)
				}

				objects, err := promoteHttp(t, p, tt.manifest, "")
				require.NoError(t, err)
				if tt.manifest != cronManifest {
					require.Contains(t, objects, "Service/web-http")
				}

				replicas, _, _ := unstructured.NestedInt64(objects["Deployment/web"].Object, "spec", "replicas")
				require.Equal(t, tt.min, replicas)

				minimum, _, _ := unstructured.NestedInt64(objects["ScaledObject/web"].Object, "spec", "minReplicaCount")
				require.Equal(t, tt.min, minimum)

				_, found, _ := unstructured.NestedInt64(objects["ScaledObject/web"].Object, "spec", "idleReplicaCount")
				require.Equal(t, tt.idle, found)
			})
		})
	}
}

func TestServiceTriggersDisableReinstatesHttpContour(t *testing.T) {
	for _, internal := range []bool{false, true} {
		t.Run(fmt.Sprintf("internal %t", internal), func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk, _ := p.Cluster.(*kfake.Clientset)
				require.NoError(t, appCreate(kk, "rack1", "app1"))
				seedOverride(t, p, k8s.TriggersCRDHPA)

				enableHttp(p)
				onContour(p)
				httpOverrideHook(p)

				hook := p.TriggersOverrideManifestServiceHook
				p.TriggersOverrideManifestServiceHook = func(app, s string) (*manifest.Service, error) {
					ms, err := hook(app, s)
					ms.Internal = internal
					ms.Scale.Keda = &manifest.ServiceScaleKeda{IdleReplicaCount: options.Int32(0)}
					return ms, err
				}

				require.NoError(t, p.ServiceTriggersDisable("app1", "web", "alice@example.com"))

				so := getScaledObject(t, p)
				minimum, _, _ := unstructured.NestedInt64(so.Object, "spec", "minReplicaCount")
				require.Equal(t, !internal, minimum == 1)
				_, found, _ := unstructured.NestedInt64(so.Object, "spec", "idleReplicaCount")
				require.Equal(t, internal, found)
			})
		})
	}
}

func TestAppUpdateHttpAutoscaleDeadline(t *testing.T) {
	for _, tt := range []struct {
		name, manifest string
		contour        bool
		want           int32
	}{
		{"nginx", httpAutoscaleManifest, false, 30},
		{"contour", httpAutoscaleManifest, true, 3000},
		{"contour without the trigger", cronManifest, true, 30},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				enableHttp(p)
				if tt.contour {
					onContour(p)
				}

				_, err := promoteHttp(t, p, tt.manifest, "")
				require.NoError(t, err)
				require.NoError(t, p.AppUpdate("app1", structs.AppUpdateOptions{Lock: options.Bool(false)}))

				timeouts := []int32{}
				aa, _ := p.Atom.(*atom.MockInterface)
				for _, c := range aa.Calls {
					if c.Method == "Apply" {
						cfg, ok := c.Arguments.Get(2).(*atom.ApplyConfig)
						require.True(t, ok)
						timeouts = append(timeouts, cfg.Timeout)
					}
				}
				require.Equal(t, []int32{3000, tt.want}, timeouts)
			})
		})
	}
}
