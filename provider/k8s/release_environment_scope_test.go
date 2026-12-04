package k8s_test

import (
	"bytes"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	kfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

const environmentScopeManifest = `environment:
  - G
services:
  web:
    build: .
    port: 5000
    annotations:
      - team=web
    environment:
      - A
    imagePullSecrets:
      - registry: registry.example.com
        username: deploy
        passwordEnv: REGISTRY_PASSWORD
  agent:
    build: .
    agent: true
    environment:
      - B
  db:
    build: .
    stateful: true
    environment:
      - A
`

type environmentScopeObject struct {
	Kind     string `json:"kind"`
	Type     string `json:"type"`
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Data map[string][]byte `json:"data"`
	Spec struct {
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
		} `json:"template"`
	} `json:"spec"`
}

func renderEnvironmentScope(t *testing.T, params map[string]string) []byte {
	t.Helper()

	e := structs.Environment{"A": "1", "B": "2", "C": "3", "G": "g", "REGISTRY_PASSWORD": "secret"}

	m, err := manifest.Load([]byte(environmentScopeManifest), e)
	require.NoError(t, err)

	var out []byte

	testProvider(t, func(p *k8s.Provider) {
		kk, _ := p.Cluster.(*kfake.Clientset)
		require.NoError(t, appCreate(kk, "rack1", "app1"))

		aa, _ := p.Atom.(*atom.MockInterface)
		aa.On("Status", "rack1-app1", "app").Return("Running", "", nil)

		out, err = k8s.ReleaseTemplateServicesForTest(p,
			&structs.App{Name: "app1", Parameters: params},
			e,
			&structs.Release{Id: "R1", App: "app1"},
			m.Services,
			structs.ReleasePromoteOptions{})
		require.NoError(t, err)
	})

	return out
}

func environmentScopeObjects(t *testing.T, data []byte) map[string]environmentScopeObject {
	t.Helper()

	objs := map[string]environmentScopeObject{}

	for _, doc := range bytes.Split(data, []byte("---\n")) {
		var obj environmentScopeObject
		require.NoError(t, yaml.Unmarshal(doc, &obj))
		if obj.Kind != "" {
			objs[obj.Kind+"/"+obj.Metadata.Name] = obj
		}
	}

	return objs
}

func secretKeys(obj environmentScopeObject) map[string]string {
	keys := map[string]string{}
	for _, k := range []string{"A", "B", "C", "G", "REGISTRY_PASSWORD"} {
		if v, ok := obj.Data[k]; ok {
			keys[k] = string(v)
		}
	}
	return keys
}

func TestReleaseEnvironmentScopeUnscoped(t *testing.T) {
	unset := renderEnvironmentScope(t, nil)

	require.Equal(t, string(unset), string(renderEnvironmentScope(t, map[string]string{})))
	require.Equal(t, string(unset), string(renderEnvironmentScope(t, map[string]string{structs.AppParamEnvironmentScope: "app"})))

	objs := environmentScopeObjects(t, unset)
	all := map[string]string{"A": "1", "B": "2", "C": "3", "G": "g", "REGISTRY_PASSWORD": "secret"}

	for _, svc := range []string{"web", "agent", "db"} {
		require.Equal(t, all, secretKeys(objs["Secret/env-"+svc]), svc)
	}

	for _, workload := range []string{"Deployment/web", "DaemonSet/agent", "StatefulSet/db"} {
		require.NotContains(t, objs[workload].Spec.Template.Metadata.Annotations, "convox.com/environment-scope", workload)
	}
}

func TestReleaseEnvironmentScopeService(t *testing.T) {
	objs := environmentScopeObjects(t, renderEnvironmentScope(t, map[string]string{structs.AppParamEnvironmentScope: "service"}))

	require.Equal(t, map[string]string{"A": "1", "G": "g"}, secretKeys(objs["Secret/env-web"]))
	require.Equal(t, map[string]string{"B": "2", "G": "g"}, secretKeys(objs["Secret/env-agent"]))
	require.Equal(t, map[string]string{"A": "1", "G": "g"}, secretKeys(objs["Secret/env-db"]))

	require.Equal(t, "web", string(objs["Secret/env-web"].Data["SERVICE"]))

	for _, workload := range []string{"Deployment/web", "DaemonSet/agent", "StatefulSet/db"} {
		require.Equal(t, "service", objs[workload].Spec.Template.Metadata.Annotations["convox.com/environment-scope"], workload)
	}

	require.Equal(t, "web", objs["Deployment/web"].Spec.Template.Metadata.Annotations["team"])

	pulls := 0
	for _, obj := range objs {
		if obj.Type == "kubernetes.io/dockerconfigjson" {
			pulls++
			require.Contains(t, string(obj.Data[".dockerconfigjson"]), "registry.example.com")
		}
	}
	require.Equal(t, 1, pulls)
}
