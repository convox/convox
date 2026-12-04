package k8s

import (
	"context"
	"testing"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const manifestRunResources = `services:
  web:
    build: .
    scale:
      cpu: 100
      memory: 128
  bare:
    build: .
  sized:
    build: .
    scale:
      cpu: 100
      memory: 256
      limit:
        cpu: 500
        memory: 1024
`

func TestProcessRun_ResourcesFromService(t *testing.T) {
	const cloud = "tid=true,app-limit-required=true"

	for name, tc := range map[string]struct {
		gates    string
		service  string
		opts     structs.ProcessRunOptions
		requests map[string]string
		limits   map[string]string
	}{
		"Declared": {
			gates: cloud, service: "web",
			requests: map[string]string{"cpu": "100m", "memory": "128Mi"},
			limits:   map[string]string{"cpu": "100m", "memory": "128Mi"},
		},
		"Defaults": {
			gates: cloud, service: "bare",
			requests: map[string]string{"cpu": "250m", "memory": "512Mi"},
			limits:   map[string]string{"cpu": "250m", "memory": "512Mi"},
		},
		"DeclaredLimit": {
			gates: cloud, service: "sized",
			requests: map[string]string{"cpu": "100m", "memory": "256Mi"},
			limits:   map[string]string{"cpu": "500m", "memory": "1024Mi"},
		},
		"CpuLimitOnly": {
			gates: cloud, service: "sized", opts: structs.ProcessRunOptions{CpuLimit: options.Int(50)},
			requests: map[string]string{"memory": "256Mi"},
			limits:   map[string]string{"cpu": "50m", "memory": "1024Mi"},
		},
		"MemoryLimitOnly": {
			gates: cloud, service: "sized", opts: structs.ProcessRunOptions{MemoryLimit: options.Int(64)},
			requests: map[string]string{"cpu": "100m"},
			limits:   map[string]string{"cpu": "500m", "memory": "64Mi"},
		},
		"CpuOnly": {
			gates: cloud, service: "sized", opts: structs.ProcessRunOptions{Cpu: options.Int(2000)},
			requests: map[string]string{"cpu": "2000m", "memory": "256Mi"},
			limits:   map[string]string{"cpu": "2000m", "memory": "1024Mi"},
		},
		"CpuBothFlags": {
			gates: cloud, service: "sized", opts: structs.ProcessRunOptions{Cpu: options.Int(200), CpuLimit: options.Int(400)},
			requests: map[string]string{"cpu": "200m", "memory": "256Mi"},
			limits:   map[string]string{"cpu": "400m", "memory": "1024Mi"},
		},
		"MemoryBothFlags": {
			gates: cloud, service: "sized", opts: structs.ProcessRunOptions{Memory: options.Int(32), MemoryLimit: options.Int(48)},
			requests: map[string]string{"cpu": "100m", "memory": "32Mi"},
			limits:   map[string]string{"cpu": "500m", "memory": "48Mi"},
		},
		"Build": {
			gates: cloud, service: "web", opts: structs.ProcessRunOptions{IsBuild: true},
		},
		"UnknownService": {
			gates: cloud, service: "missing",
		},
		"LimitGateOnly": {
			gates: "app-limit-required=true", service: "web",
		},
		"TidOnly": {
			gates: "tid=true", service: "web",
		},
		"NoGates": {
			service: "web",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FEATURE_GATES", tc.gates)

			p, kk, kc := minimalProvider(t)
			p.FeatureGates = options.GetFeatureGates()
			createAppNamespace(t, kk, "rack1", "app1")
			createBuild(t, kc, "rack1-app1", "build1")
			createRelease(t, kc, "rack1-app1", "rel1", manifestRunResources)

			tc.opts.Release = options.String("rel1")

			_, err := p.ProcessRun("app1", tc.service, tc.opts)
			require.NoError(t, err)

			pods, err := kk.CoreV1().Pods("").List(context.TODO(), am.ListOptions{})
			require.NoError(t, err)
			require.Len(t, pods.Items, 1)

			res := pods.Items[0].Spec.Containers[0].Resources
			require.Equal(t, canonical(tc.requests), listed(res.Requests), "requests")
			require.Equal(t, canonical(tc.limits), listed(res.Limits), "limits")
		})
	}
}

func canonical(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		q := resource.MustParse(v)
		out[k] = q.String()
	}
	return out
}

func listed(rl ac.ResourceList) map[string]string {
	out := map[string]string{}
	for k, v := range rl {
		out[string(k)] = v.String()
	}
	return out
}
