package k8s

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	ac "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

const projectedVolumeManifest = `services:
  web:
    build: .
    initContainer:
      image: busybox
      volumeOptions:
        - serviceAccountToken:
            id: snowflake
            mountPath: "/init/snow #1"
    volumeOptions:
      - serviceAccountToken:
          id: snowflake
          audience: snowflakecomputing.com
          mountPath: /var/run/secrets/snowflake
      - serviceAccountToken:
          id: vault
          audience: "https://vault.example.org/?a=1&b: '\"x\"'#"
          expirationSeconds: 7200
          mountPath: "/var/run/secrets/vault: #1"
`

func tokenVolume(name, audience string, expiration *int64) ac.Volume {
	return ac.Volume{
		Name: name,
		VolumeSource: ac.VolumeSource{
			Projected: &ac.ProjectedVolumeSource{
				Sources: []ac.VolumeProjection{
					{ServiceAccountToken: &ac.ServiceAccountTokenProjection{Audience: audience, ExpirationSeconds: expiration, Path: "token"}},
				},
			},
		},
	}
}

func requireTokenVolumes(t *testing.T, spec *ac.PodSpec) {
	t.Helper()

	expiration := int64(7200)
	require.Subset(t, spec.Volumes, []ac.Volume{
		tokenVolume("sat-snowflake", "snowflakecomputing.com", nil),
		tokenVolume("sat-vault", `https://vault.example.org/?a=1&b: '"x"'#`, &expiration),
	})
	require.Subset(t, spec.Containers[0].VolumeMounts, []ac.VolumeMount{
		{Name: "sat-snowflake", MountPath: "/var/run/secrets/snowflake", ReadOnly: true},
		{Name: "sat-vault", MountPath: "/var/run/secrets/vault: #1", ReadOnly: true},
	})
}

func TestRenderServiceAccountToken(t *testing.T) {
	tests := []struct {
		name string
		kind string
		yaml string
	}{
		{"service", "Deployment", ""},
		{"agent", "DaemonSet", "    agent: true\n"},
		{"stateful", "StatefulSet", "    stateful: true\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, params := gpuTemplateFixture(t, projectedVolumeManifest+tt.yaml)
			data, err := p.RenderTemplate("app/service", params)
			require.NoError(t, err)

			var workload struct {
				Kind string
				Spec struct {
					Template ac.PodTemplateSpec
				}
			}
			for _, doc := range strings.Split(string(data), "---\n") {
				if strings.Contains(doc, "kind: "+tt.kind+"\n") {
					require.NoError(t, yaml.Unmarshal([]byte(doc), &workload))
				}
			}

			require.Equal(t, tt.kind, workload.Kind)
			requireTokenVolumes(t, &workload.Spec.Template.Spec)
			require.Equal(t, []ac.VolumeMount{{Name: "sat-snowflake", MountPath: "/init/snow #1", ReadOnly: true}}, workload.Spec.Template.Spec.InitContainers[0].VolumeMounts)
		})
	}
}

func TestRenderTimerServiceAccountToken(t *testing.T) {
	p, params := gpuTemplateFixture(t, projectedVolumeManifest+`timers:
  nightly:
    schedule: "0 0 * * *"
    command: "echo hi"
    service: web
`)
	data, err := p.RenderTemplate("app/timer", params)
	require.NoError(t, err)

	var cj batchv1.CronJob
	for _, doc := range strings.Split(string(data), "---\n") {
		if strings.Contains(doc, "kind: CronJob\n") {
			require.NoError(t, yaml.Unmarshal([]byte(doc), &cj))
		}
	}

	requireTokenVolumes(t, &cj.Spec.JobTemplate.Spec.Template.Spec)
}

func TestReleaseIdentifiersServiceAccountToken(t *testing.T) {
	for _, src := range []string{
		"services:\n  web:\n    volumeOptions:\n      - serviceAccountToken:\n          id: \"a b\"\n",
		"services:\n  web:\n    initContainer:\n      volumeOptions:\n        - serviceAccountToken:\n            id: \"a b\"\n",
	} {
		m, err := manifest.Load([]byte(src), map[string]string{})
		require.NoError(t, err)
		require.EqualError(t, validateReleaseIdentifiers(m), `invalid volume id: "a b"`)
	}
}
