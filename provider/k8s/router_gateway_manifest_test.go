package k8s

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

func decodeManifestDocuments(t *testing.T, data []byte) []*unstructured.Unstructured {
	t.Helper()

	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))

	objs := []*unstructured.Unstructured{}

	for {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			return objs
		}
		require.NoError(t, err)

		j, err := yaml.YAMLToJSON(doc)
		require.NoError(t, err)

		if s := strings.TrimSpace(string(j)); s == "" || s == "null" || s == "{}" {
			continue
		}

		u := &unstructured.Unstructured{}
		require.NoError(t, u.UnmarshalJSON(j))

		objs = append(objs, u)
	}
}

func manifestObject(t *testing.T, objs []*unstructured.Unstructured, kind, name string) *unstructured.Unstructured {
	t.Helper()

	for _, o := range objs {
		if o.GetKind() == kind && o.GetName() == name {
			return o
		}
	}

	require.Failf(t, "object not found", "%s/%s", kind, name)
	return nil
}

func podSpecImages(t *testing.T, o *unstructured.Unstructured) []string {
	t.Helper()

	images := []string{}

	for _, field := range []string{"containers", "initContainers"} {
		cs, _, err := unstructured.NestedSlice(o.Object, "spec", "template", "spec", field)
		require.NoError(t, err)

		for _, c := range cs {
			cm, ok := c.(map[string]interface{})
			require.True(t, ok)
			image, ok := cm["image"].(string)
			require.True(t, ok)
			images = append(images, image)
		}
	}

	return images
}

func renderRouterGatewayManifest(t *testing.T, params *routerParams, rack gatewayRack) []*unstructured.Unstructured {
	t.Helper()

	p := &Provider{}
	p.templater = templater.New(template.TemplatesFS)

	data, err := p.RenderTemplate("system/envoy-gateway", routerGatewayManifestParams(*params, rack))
	require.NoError(t, err)
	require.NotContains(t, string(data), "convox-rack-")

	return decodeManifestDocuments(t, data)
}

func TestRouterGatewayManifestRender(t *testing.T) {
	t.Run("aws with karpenter and pull secret", func(t *testing.T) {
		params := routerParams{Present: true, Type: routerTypeEnvoy, ReplicasMin: 2, ReplicasMax: 10, KarpenterEnabled: true, SetPriorityClass: true, CloudProvider: "aws"}
		objs := renderRouterGatewayManifest(t, &params, gatewayRack{Namespace: "rack-ns", Rack: "rack1", PullSecret: true})

		require.Len(t, objs, 17)

		last := objs[len(objs)-1]
		require.Equal(t, "Deployment", last.GetKind())
		require.Equal(t, "envoy-gateway", last.GetName())

		namespaced := map[string]bool{"ServiceAccount": true, "ConfigMap": true, "Role": true, "RoleBinding": true, "Service": true, "Deployment": true, "Job": true}
		for _, o := range objs {
			if namespaced[o.GetKind()] {
				require.Equal(t, "rack-ns", o.GetNamespace(), "%s/%s", o.GetKind(), o.GetName())
			} else {
				require.Empty(t, o.GetNamespace(), "%s/%s", o.GetKind(), o.GetName())
			}
		}

		dep := manifestObject(t, objs, "Deployment", "envoy-gateway")

		replicas, _, err := unstructured.NestedInt64(dep.Object, "spec", "replicas")
		require.NoError(t, err)
		require.Equal(t, int64(2), replicas)

		require.NotContains(t, dep.GetAnnotations(), routerGatewayManifestAnnotation)

		labels, _, err := unstructured.NestedStringMap(dep.Object, "spec", "template", "metadata", "labels")
		require.NoError(t, err)
		require.Equal(t, "rack1", labels["rack"])
		require.Equal(t, "envoy-gateway-controller", labels["service"])
		require.Equal(t, "convox", labels["system"])
		require.Equal(t, "system", labels["app"])

		nodeSelector, _, err := unstructured.NestedStringMap(dep.Object, "spec", "template", "spec", "nodeSelector")
		require.NoError(t, err)
		require.Equal(t, map[string]string{"convox.io/system-node": "true"}, nodeSelector)

		tolerations, _, err := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "tolerations")
		require.NoError(t, err)
		require.Equal(t, []interface{}{map[string]interface{}{"key": "convox.io/system-node", "operator": "Equal", "value": "true", "effect": "NoSchedule"}}, tolerations)

		priority, _, err := unstructured.NestedString(dep.Object, "spec", "template", "spec", "priorityClassName")
		require.NoError(t, err)
		require.Equal(t, "system-cluster-critical", priority)

		spread, _, err := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "topologySpreadConstraints")
		require.NoError(t, err)
		require.Len(t, spread, 2)
		keys := []string{}
		for _, s := range spread {
			sm, ok := s.(map[string]interface{})
			require.True(t, ok)
			key, ok := sm["topologyKey"].(string)
			require.True(t, ok)
			keys = append(keys, key)
			require.Equal(t, int64(1), sm["maxSkew"])
			require.Equal(t, "ScheduleAnyway", sm["whenUnsatisfiable"])
			require.Equal(t, map[string]interface{}{"matchLabels": map[string]interface{}{"service": "envoy-gateway-controller", "system": "convox"}}, sm["labelSelector"])
			require.Equal(t, []interface{}{"pod-template-hash"}, sm["matchLabelKeys"])
		}
		require.Equal(t, []string{"topology.kubernetes.io/zone", "kubernetes.io/hostname"}, keys)

		job := manifestObject(t, objs, "Job", routerGatewayCertgenJob)

		for _, o := range []*unstructured.Unstructured{dep, job} {
			secrets, _, err := unstructured.NestedSlice(o.Object, "spec", "template", "spec", "imagePullSecrets")
			require.NoError(t, err)
			require.Equal(t, []interface{}{map[string]interface{}{"name": "docker-hub-authentication"}}, secrets, o.GetKind())

			images := podSpecImages(t, o)
			require.NotEmpty(t, images)
			for _, image := range images {
				require.Equal(t, routerGatewayImage, image, o.GetKind())
			}
		}

		cm := manifestObject(t, objs, "ConfigMap", "envoy-gateway-config")
		config, ok, err := unstructured.NestedString(cm.Object, "data", "envoy-gateway.yaml")
		require.NoError(t, err)
		require.True(t, ok)

		var eg struct {
			Gateway struct {
				ControllerName string `json:"controllerName"`
			} `json:"gateway"`
			Debounce struct {
				After string `json:"after"`
				Max   string `json:"max"`
			} `json:"debounce"`
			ExtensionAPIs struct {
				EnableBackend bool `json:"enableBackend"`
			} `json:"extensionApis"`
			Provider struct {
				Type       string `json:"type"`
				Kubernetes struct {
					ShutdownManager struct {
						Image string `json:"image"`
					} `json:"shutdownManager"`
				} `json:"kubernetes"`
			} `json:"provider"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(config), &eg))
		require.Equal(t, routerGatewayControllerName, eg.Gateway.ControllerName)
		require.Equal(t, "100ms", eg.Debounce.After)
		require.Equal(t, "10s", eg.Debounce.Max)
		require.True(t, eg.ExtensionAPIs.EnableBackend)
		require.Equal(t, "Kubernetes", eg.Provider.Type)
		require.Equal(t, routerGatewayImage, eg.Provider.Kubernetes.ShutdownManager.Image)

		sum := sha256.Sum256([]byte(config))
		podAnnotations, _, err := unstructured.NestedStringMap(dep.Object, "spec", "template", "metadata", "annotations")
		require.NoError(t, err)
		require.Equal(t, hex.EncodeToString(sum[:]), podAnnotations["convox.com/router-gateway-config"])
		require.NotContains(t, podAnnotations, routerGatewayManifestAnnotation)

		containers, _, err := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
		require.NoError(t, err)
		require.Len(t, containers, 1)
		primary, ok := containers[0].(map[string]interface{})
		require.True(t, ok)
		require.Equal(t, "envoy-gateway", primary["name"])
		require.Equal(t, "envoy-gateway", podAnnotations[AnnotationPrimaryContainer])

		webhook := manifestObject(t, objs, "MutatingWebhookConfiguration", "envoy-gateway-topology-injector.rack-ns")
		hooks, _, err := unstructured.NestedSlice(webhook.Object, "webhooks")
		require.NoError(t, err)
		require.Len(t, hooks, 1)
		hook, ok := hooks[0].(map[string]interface{})
		require.True(t, ok)
		hookNamespace, _, err := unstructured.NestedString(hook, "clientConfig", "service", "namespace")
		require.NoError(t, err)
		require.Equal(t, "rack-ns", hookNamespace)
		exprs, _, err := unstructured.NestedSlice(hook, "namespaceSelector", "matchExpressions")
		require.NoError(t, err)
		require.Equal(t, []interface{}{map[string]interface{}{"key": "kubernetes.io/metadata.name", "operator": "In", "values": []interface{}{"rack-ns"}}}, exprs)

		manifestObject(t, objs, "ClusterRole", "convox-gateway-helm-certgen:rack-ns")
		manifestObject(t, objs, "ClusterRoleBinding", "convox-gateway-helm-certgen:rack-ns")
	})

	t.Run("do with nothing optional", func(t *testing.T) {
		params := routerParams{Present: true, Type: routerTypeEnvoy, ReplicasMin: 1, ReplicasMax: 10, CloudProvider: "do"}
		objs := renderRouterGatewayManifest(t, &params, gatewayRack{Namespace: "rack-ns", Rack: "rack1"})

		require.Len(t, objs, 17)
		require.Equal(t, "Deployment", objs[len(objs)-1].GetKind())

		dep := manifestObject(t, objs, "Deployment", "envoy-gateway")

		replicas, _, err := unstructured.NestedInt64(dep.Object, "spec", "replicas")
		require.NoError(t, err)
		require.Equal(t, int64(1), replicas)

		for _, field := range []string{"nodeSelector", "tolerations", "topologySpreadConstraints", "priorityClassName"} {
			_, found, err := unstructured.NestedFieldNoCopy(dep.Object, "spec", "template", "spec", field)
			require.NoError(t, err)
			require.False(t, found, field)
		}

		for _, o := range []*unstructured.Unstructured{dep, manifestObject(t, objs, "Job", routerGatewayCertgenJob)} {
			secrets, found, err := unstructured.NestedSlice(o.Object, "spec", "template", "spec", "imagePullSecrets")
			require.NoError(t, err)
			require.True(t, found, o.GetKind())
			require.Empty(t, secrets, o.GetKind())
		}
	})
}

func TestRouterGatewayManifestParams(t *testing.T) {
	tests := []struct {
		name   string
		params routerParams
		rack   gatewayRack
		want   map[string]interface{}
	}{
		{
			name:   "aws",
			params: routerParams{ReplicasMin: 3, KarpenterEnabled: true, SetPriorityClass: true, CloudProvider: "aws"},
			rack:   gatewayRack{Namespace: "rack-ns", Rack: "rack1", PullSecret: true},
			want:   map[string]interface{}{"Namespace": "rack-ns", "Rack": "rack1", "Replicas": 2, "PullSecret": true, "KarpenterEnabled": true, "SetPriorityClass": true, "Spread": true},
		},
		{
			name:   "gcp single",
			params: routerParams{ReplicasMin: 1, CloudProvider: "gcp"},
			rack:   gatewayRack{Namespace: "rack-ns", Rack: "rack1"},
			want:   map[string]interface{}{"Namespace": "rack-ns", "Rack": "rack1", "Replicas": 1, "PullSecret": false, "KarpenterEnabled": false, "SetPriorityClass": false, "Spread": true},
		},
		{
			name:   "azure",
			params: routerParams{ReplicasMin: 2, CloudProvider: "azure"},
			rack:   gatewayRack{Namespace: "rack-ns", Rack: "rack1"},
			want:   map[string]interface{}{"Namespace": "rack-ns", "Rack": "rack1", "Replicas": 2, "PullSecret": false, "KarpenterEnabled": false, "SetPriorityClass": false, "Spread": true},
		},
		{
			name:   "metal",
			params: routerParams{ReplicasMin: 2, SetPriorityClass: true, CloudProvider: "metal"},
			rack:   gatewayRack{Namespace: "rack-ns", Rack: "rack1"},
			want:   map[string]interface{}{"Namespace": "rack-ns", "Rack": "rack1", "Replicas": 2, "PullSecret": false, "KarpenterEnabled": false, "SetPriorityClass": true, "Spread": false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, routerGatewayManifestParams(tt.params, tt.rack))
		})
	}
}

func TestRouterGatewayCRDFile(t *testing.T) {
	data, err := template.TemplatesFS.ReadFile("system/envoy-gateway-crds.yml")
	require.NoError(t, err)

	objs := decodeManifestDocuments(t, data)
	require.Len(t, objs, 20)

	kinds := map[string]int{}
	gatewayAPI, envoyGateway := 0, 0

	for _, o := range objs {
		kinds[o.GetKind()]++

		require.Equal(t, routerGatewayCRDLabelValue, o.GetLabels()[routerGatewayLabel], o.GetName())
		require.False(t, strings.HasPrefix(o.GetName(), "x"), o.GetName())

		annotations := o.GetAnnotations()

		switch {
		case o.GetKind() == "CustomResourceDefinition" && strings.HasSuffix(o.GetName(), ".gateway.envoyproxy.io"):
			envoyGateway++
			require.NotContains(t, annotations, "gateway.networking.k8s.io/bundle-version", o.GetName())
			require.NotContains(t, annotations, "gateway.networking.k8s.io/channel", o.GetName())
		case strings.HasSuffix(o.GetName(), ".gateway.networking.k8s.io"):
			if o.GetKind() == "CustomResourceDefinition" {
				gatewayAPI++
			}
			require.Equal(t, "v1.6.1", annotations["gateway.networking.k8s.io/bundle-version"], o.GetName())
			require.Equal(t, "standard", annotations["gateway.networking.k8s.io/channel"], o.GetName())
		default:
			require.Failf(t, "unexpected object", "%s/%s", o.GetKind(), o.GetName())
		}
	}

	require.Equal(t, map[string]int{"CustomResourceDefinition": 18, "ValidatingAdmissionPolicy": 1, "ValidatingAdmissionPolicyBinding": 1}, kinds)
	require.Equal(t, 10, gatewayAPI)
	require.Equal(t, 8, envoyGateway)

	manifestObject(t, objs, "ValidatingAdmissionPolicy", "safe-upgrades.gateway.networking.k8s.io")
	manifestObject(t, objs, "ValidatingAdmissionPolicyBinding", "safe-upgrades.gateway.networking.k8s.io")

	p := &Provider{}
	p.templater = templater.New(template.TemplatesFS)

	_, err = p.RenderTemplate("system/envoy-gateway-crds", nil)
	require.Error(t, err)
}

func TestRouterGatewayManifestHash(t *testing.T) {
	crds := []byte("crds")
	tmpl := []byte("tmpl")

	params := func(replicas int) map[string]interface{} {
		return map[string]interface{}{"Namespace": "rack-ns", "Rack": "rack1", "Replicas": replicas, "PullSecret": false, "KarpenterEnabled": false, "SetPriorityClass": true, "Spread": true}
	}

	base := routerGatewayManifestHash(crds, tmpl, params(2))
	require.Len(t, base, 64)
	require.Equal(t, base, routerGatewayManifestHash(crds, tmpl, params(2)))
	require.NotEqual(t, base, routerGatewayManifestHash(crds, tmpl, params(1)))
	require.NotEqual(t, base, routerGatewayManifestHash([]byte("crds2"), tmpl, params(2)))
	require.NotEqual(t, base, routerGatewayManifestHash(crds, []byte("tmpl2"), params(2)))
	require.NotEqual(t, routerGatewayManifestHash([]byte("ab"), []byte("c"), params(2)), routerGatewayManifestHash([]byte("a"), []byte("bc"), params(2)))
}
