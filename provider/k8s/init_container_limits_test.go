package k8s_test

import (
	"bytes"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	kfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

const initContainerManifest = `services:
  web:
    build: .
    port: 5000
    initContainer:
      command: bin/migrate
    scale:
      cpu: 100
      memory: 256
      limit:
        cpu: 500
        memory: 1024
  agent:
    build: .
    agent: true
    initContainer:
      command: bin/setup
  db:
    build: .
    stateful: true
    initContainer:
      command: bin/setup
    scale:
      cpu: 200
      memory: 384
`

func renderedPodSpecs(t *testing.T, src string) map[string]ac.PodSpec {
	t.Helper()

	m, err := manifest.Load([]byte(src), structs.Environment{})
	require.NoError(t, err)

	specs := map[string]ac.PodSpec{}

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*kfake.Clientset)
		require.True(t, ok)
		require.NoError(t, appCreate(kk, "rack1", "app1"))
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Running", "", nil)

		data, err := k8s.ReleaseTemplateServicesForTest(p, &structs.App{Name: "app1"}, structs.Environment{},
			&structs.Release{Id: "R1", App: "app1"}, m.Services, structs.ReleasePromoteOptions{})
		require.NoError(t, err)

		for _, doc := range bytes.Split(data, []byte("---\n")) {
			var w struct {
				Kind string `json:"kind"`
				Spec struct {
					Template ac.PodTemplateSpec `json:"template"`
				} `json:"spec"`
			}
			require.NoError(t, yaml.Unmarshal(doc, &w))
			switch w.Kind {
			case "Deployment", "DaemonSet", "StatefulSet":
				specs[w.Kind] = w.Spec.Template.Spec
			}
		}
	})

	return specs
}

func TestInitContainerLimits(t *testing.T) {
	resources := func(cpu, mem, cpuLimit, memLimit string) ac.ResourceRequirements {
		return ac.ResourceRequirements{
			Requests: ac.ResourceList{ac.ResourceCPU: resource.MustParse(cpu), ac.ResourceMemory: resource.MustParse(mem)},
			Limits:   ac.ResourceList{ac.ResourceCPU: resource.MustParse(cpuLimit), ac.ResourceMemory: resource.MustParse(memLimit)},
		}
	}

	t.Setenv("FEATURE_GATES", "app-limit-required=true")

	specs := renderedPodSpecs(t, initContainerManifest)

	for kind, want := range map[string]ac.ResourceRequirements{
		"Deployment":  resources("100m", "256Mi", "500m", "1024Mi"),
		"DaemonSet":   resources("250m", "512Mi", "250m", "512Mi"),
		"StatefulSet": resources("200m", "384Mi", "200m", "384Mi"),
	} {
		spec, ok := specs[kind]
		require.True(t, ok, kind)
		require.Len(t, spec.InitContainers, 1, kind)
		require.Equal(t, want, spec.InitContainers[0].Resources, kind)
		require.Equal(t, want, spec.Containers[0].Resources, kind)
	}
}

func TestInitContainerLimits_GPUStaysOnTheMainContainer(t *testing.T) {
	t.Setenv("FEATURE_GATES", "app-limit-required=true")

	spec := renderedPodSpecs(t, `services:
  web:
    build: .
    initContainer:
      command: bin/fetch-model
    scale:
      gpu: 1
`)["Deployment"]

	require.Len(t, spec.InitContainers, 1)
	require.Contains(t, spec.Containers[0].Resources.Limits, ac.ResourceName("nvidia.com/gpu"))
	require.NotContains(t, spec.InitContainers[0].Resources.Limits, ac.ResourceName("nvidia.com/gpu"))
	require.Contains(t, spec.InitContainers[0].Resources.Limits, ac.ResourceMemory)
}

func TestInitContainerLimits_WithoutTheGate(t *testing.T) {
	specs := renderedPodSpecs(t, initContainerManifest)
	require.Len(t, specs, 3)

	for kind := range specs {
		require.Len(t, specs[kind].InitContainers, 1, kind)
		require.Empty(t, specs[kind].InitContainers[0].Resources, kind)
	}
}
