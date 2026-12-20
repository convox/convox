package k8s

import (
	"testing"

	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestProcessFromPodPrimaryContainer(t *testing.T) {
	p := &Provider{Name: "rack", Version: "3.26.3"}

	t.Run("envoy proxy pod", func(t *testing.T) {
		params := rgDOSingle
		ep := envoyProxyObject(&params, rgRackSingle, routerGatewayPublic)
		labels := rgStringMap(t, rgAt(t, ep, rgDeployment+"pod.labels"))

		pod := ac.Pod{
			ObjectMeta: am.ObjectMeta{
				Name:        "envoy-rack-system-router-abc",
				Labels:      labels,
				Annotations: rgStringMap(t, rgAt(t, ep, rgDeployment+"pod.annotations")),
			},
			Spec: ac.PodSpec{Containers: []ac.Container{
				{Name: "envoy", Image: "envoyproxy/envoy:v1", Args: []string{"--service-cluster", "x", "--config-yaml", "a:\n  b: c", "--log-level", "warn"}},
				{Name: "shutdown-manager", Image: "envoyproxy/gateway:v1", Args: []string{"envoy", "shutdown-manager"}},
			}},
			Status: ac.PodStatus{Phase: ac.PodRunning},
		}

		ps, err := p.processFromPod(pod)
		require.NoError(t, err)
		require.Equal(t, "envoyproxy/envoy:v1", ps.Image)
		require.Equal(t, "--service-cluster x --log-level warn", ps.Command)
		require.Equal(t, "running", ps.Status)
		require.Equal(t, labels["service"], ps.Name)
		require.Equal(t, labels["service"], ps.Service)
		require.Equal(t, p.Version, ps.Release)

		pod.Status.ContainerStatuses = []ac.ContainerStatus{
			{Name: "envoy", State: ac.ContainerState{Waiting: &ac.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
			{Name: "shutdown-manager"},
		}

		ps, err = p.processFromPod(pod)
		require.NoError(t, err)
		require.Equal(t, "crashed", ps.Status)
	})

	t.Run("envoy gateway controller pod", func(t *testing.T) {
		pod := ac.Pod{
			ObjectMeta: am.ObjectMeta{
				Name:        "envoy-gateway-abc",
				Labels:      map[string]string{"app": "system", "name": "envoy-gateway-controller", "rack": "rack", "service": "envoy-gateway-controller", "system": "convox"},
				Annotations: map[string]string{AnnotationPrimaryContainer: "envoy-gateway"},
			},
			Spec: ac.PodSpec{Containers: []ac.Container{
				{Name: "envoy-gateway", Image: "envoyproxy/gateway:v1", Args: []string{"server", "--config-path=/config/envoy-gateway.yaml"}},
			}},
			Status: ac.PodStatus{Phase: ac.PodRunning},
		}

		ps, err := p.processFromPod(pod)
		require.NoError(t, err)
		require.Equal(t, "envoyproxy/gateway:v1", ps.Image)
		require.Equal(t, "server --config-path=/config/envoy-gateway.yaml", ps.Command)
		require.Equal(t, "envoy-gateway-controller", ps.Service)
		require.Equal(t, p.Version, ps.Release)
	})

	appPod := func(annotations map[string]string, containers ...ac.Container) ac.Pod {
		return ac.Pod{
			ObjectMeta: am.ObjectMeta{
				Name:        "web-abc",
				Labels:      map[string]string{"app": "app1", "service": "web", "release": "RABC"},
				Annotations: annotations,
			},
			Spec:   ac.PodSpec{Containers: containers},
			Status: ac.PodStatus{Phase: ac.PodRunning},
		}
	}

	app := ac.Container{Name: "app1", Image: "app1:RABC", Args: []string{"sh", "-c", "echo a\necho b"}}

	t.Run("annotation naming no container of the pod", func(t *testing.T) {
		want, err := p.processFromPod(appPod(nil, app))
		require.NoError(t, err)

		got, err := p.processFromPod(appPod(map[string]string{AnnotationPrimaryContainer: "envoy"}, app))
		require.NoError(t, err)
		require.Equal(t, want, got)

		_, err = p.processFromPod(appPod(map[string]string{AnnotationPrimaryContainer: "envoy"}, app, ac.Container{Name: "sidecar"}))
		require.EqualError(t, err, "no containers found")
	})

	t.Run("two containers without the annotation", func(t *testing.T) {
		_, err := p.processFromPod(appPod(nil, app, ac.Container{Name: "sidecar"}))
		require.EqualError(t, err, "no containers found")
	})

	t.Run("one container named neither app nor main", func(t *testing.T) {
		_, err := p.processFromPod(appPod(nil, ac.Container{Name: "other"}))
		require.EqualError(t, err, "unexpected container name")
	})

	t.Run("app pod keeps args with a newline", func(t *testing.T) {
		ps, err := p.processFromPod(appPod(nil, app))
		require.NoError(t, err)
		require.Contains(t, ps.Command, "\n")
		require.Equal(t, "app1:RABC", ps.Image)
		require.Equal(t, "RABC", ps.Release)
	})
}
