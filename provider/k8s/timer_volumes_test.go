package k8s

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	ac "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestRenderTimerAzureFiles(t *testing.T) {
	p, params := gpuTemplateFixture(t, `services:
  web:
    build: .
    volumeOptions:
      - azureFiles:
          id: shared
          accessMode: ReadWriteMany
          mountPath: /mnt/shared
timers:
  nightly:
    schedule: "0 0 * * *"
    command: "echo hi"
    service: web
`)
	claims, err := p.RenderTemplate("app/azurefiles", params)
	require.NoError(t, err)

	require.Contains(t, string(claims), "\n  name: azurefiles-web-shared\n")

	data, err := p.RenderTemplate("app/timer", params)
	require.NoError(t, err)

	var cj batchv1.CronJob
	for _, doc := range strings.Split(string(data), "---\n") {
		if strings.Contains(doc, "kind: CronJob\n") {
			require.NoError(t, yaml.Unmarshal([]byte(doc), &cj))
		}
	}

	spec := cj.Spec.JobTemplate.Spec.Template.Spec
	require.Contains(t, spec.Containers[0].VolumeMounts, ac.VolumeMount{Name: "azurefiles-shared", MountPath: "/mnt/shared"})
	require.Contains(t, spec.Volumes, ac.Volume{Name: "azurefiles-shared", VolumeSource: ac.VolumeSource{
		PersistentVolumeClaim: &ac.PersistentVolumeClaimVolumeSource{ClaimName: "azurefiles-web-shared"},
	}})
}
