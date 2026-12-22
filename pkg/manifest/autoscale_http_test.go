package manifest_test

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/manifest"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	"github.com/stretchr/testify/require"
)

func loadHttpService(t *testing.T, service string) (*manifest.Manifest, error) {
	t.Helper()
	m, err := manifest.Load([]byte("services:\n  web:\n    build: .\n"+service), map[string]string{})
	if err != nil {
		return nil, err
	}
	err = m.Validate()
	return m, err
}

func TestAutoscaleHttpLoad(t *testing.T) {
	m, err := loadHttpService(t, `
    port: 3000
    scale:
      min: 0
      max: 5
      autoscale:
        http:
          concurrency: 10
          requestRate: 50
`)
	require.NoError(t, err)

	s, err := m.Service("web")
	require.NoError(t, err)
	require.True(t, s.Scale.Autoscale.IsEnabled())
	require.Equal(t, &manifest.ServiceAutoscaleHttp{Concurrency: 10, RequestRate: 50}, s.Scale.Autoscale.Http)
	require.Equal(t, 0, s.Scale.Count.Min)
	require.Equal(t, 5, s.Scale.Count.Max)
	require.Empty(t, s.Scale.Autoscale.BuildTriggers("app", "web", ""))
}

func TestAutoscaleHttpInitialCooldown(t *testing.T) {
	seconds := func(v int32) *int32 { return &v }

	tests := []struct {
		name  string
		scale manifest.ServiceScale
		want  *int32
	}{
		{"default", manifest.ServiceScale{Autoscale: &manifest.ServiceAutoscale{Http: &manifest.ServiceAutoscaleHttp{Concurrency: 1}}}, seconds(300)},
		{"cooldown", manifest.ServiceScale{Autoscale: &manifest.ServiceAutoscale{CooldownPeriod: seconds(60), Http: &manifest.ServiceAutoscaleHttp{Concurrency: 1}}}, seconds(60)},
		{"own value", manifest.ServiceScale{Autoscale: &manifest.ServiceAutoscale{Http: &manifest.ServiceAutoscaleHttp{Concurrency: 1}}, Keda: &manifest.ServiceScaleKeda{InitialCooldownPeriod: seconds(0)}}, seconds(0)},
		{"without http", manifest.ServiceScale{Autoscale: &manifest.ServiceAutoscale{CooldownPeriod: seconds(60)}}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			so := manifest.Service{Name: "web", Scale: tt.scale}.KedaScaledObject(manifest.KedaScaledObjectParameters{
				ServiceName: "web",
				Triggers:    []kedav1alpha1.ScaleTriggers{{Type: "external-push"}},
			})
			require.Equal(t, tt.want, so.Spec.InitialCooldownPeriod)
		})
	}
}

func TestAutoscaleHttpValidate(t *testing.T) {
	const scale = "    scale:\n      min: 0\n      max: 5\n      autoscale:\n        http:\n"

	tests := []struct {
		name    string
		service string
		err     string
	}{
		{"concurrency", "    port: 3000\n" + scale + "          concurrency: 10\n", ""},
		{"request rate", "    port: 3000\n" + scale + "          requestRate: 1\n", ""},
		{"http scheme", "    port: http:3000\n" + scale + "          concurrency: 10\n", ""},
		{"internal", "    port: 3000\n    internal: true\n" + scale + "          concurrency: 10\n", ""},
		{"internal router", "    port: 3000\n    internalRouter: true\n" + scale + "          concurrency: 10\n", ""},
		{"with cpu", "    port: 3000\n" + scale + "          concurrency: 10\n        cpu:\n          threshold: 70\n", ""},
		{"empty", "    port: 3000\n" + scale + "          concurrency: 0\n", "scale.autoscale.http requires concurrency or requestRate"},
		{"no body", "    port: 3000\n" + scale, "scale.autoscale.http requires concurrency or requestRate"},
		{"negative", "    port: 3000\n" + scale + "          concurrency: -1\n          requestRate: 5\n", "scale.autoscale.http.concurrency and requestRate must be between 1 and 2147483647"},
		{"too large", "    port: 3000\n" + scale + "          concurrency: 2147483648\n", "scale.autoscale.http.concurrency and requestRate must be between 1 and 2147483647"},
		{"no port", scale + "          concurrency: 10\n", "scale.autoscale.http requires port"},
		{"https port", "    port: https:3000\n" + scale + "          concurrency: 10\n", "scale.autoscale.http requires an http port, got https"},
		{"grpc port", "    port: grpc:3000\n" + scale + "          concurrency: 10\n", "scale.autoscale.http requires an http port, got grpc"},
		{"sticky", "    port: 3000\n    sticky: true\n" + scale + "          concurrency: 10\n", "scale.autoscale.http can not be used with sticky"},
		{"upstream vhost", "    port: 3000\n    ingressAnnotations:\n      - nginx.ingress.kubernetes.io/upstream-vhost=other\n" + scale + "          concurrency: 10\n", "ingressAnnotations nginx.ingress.kubernetes.io/upstream-vhost"},
		{"server alias", "    port: 3000\n    ingressAnnotations:\n      - nginx.ingress.kubernetes.io/server-alias=other\n" + scale + "          concurrency: 10\n", "ingressAnnotations nginx.ingress.kubernetes.io/server-alias"},
		{"name in use", "    port: 3000\n" + scale + "          concurrency: 10\n  web-http:\n    build: .\n", "service web: generated service name web-http conflicts with another service"},
		{"agent ignored", "    agent: true\n    port: https:3000\n" + scale + "          concurrency: 10\n", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadHttpService(t, tt.service)
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.err)
		})
	}
}

func TestAutoscaleHttpNameLength(t *testing.T) {
	const body = ":\n    build: .\n    port: 3000\n    scale:\n      min: 0\n      max: 2\n      autoscale:\n        http:\n          concurrency: 1\n"

	for length, ok := range map[int]bool{58: true, 59: false} {
		m, err := manifest.Load([]byte("services:\n  "+strings.Repeat("a", length)+body), map[string]string{})
		require.NoError(t, err)
		err = m.Validate()
		if ok {
			require.NoError(t, err)
			continue
		}
		require.ErrorContains(t, err, "must be 58 characters or fewer")
	}
}

func TestAutoscaleZeroMinimumNamesHttp(t *testing.T) {
	_, err := loadHttpService(t, "    port: 3000\n    scale:\n      min: 0\n      max: 5\n      autoscale:\n        cpu:\n          threshold: 70\n")
	require.ErrorContains(t, err, "scale.autoscale.http")
}
