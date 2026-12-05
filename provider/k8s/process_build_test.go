package k8s_test

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBuildProcessRefusesExecAndFileCopy(t *testing.T) {
	const refusal = "exec and file copy are not available on build processes"

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)

		require.NoError(t, appCreate(kk, "rack1", "app1"))
		require.NoError(t, processCreatePhase(kk, "rack1-app1", "build-1", "system=convox,rack=rack1,app=app1,service=build,type=process,service-type=build", "100m", "128Mi", ac.PodRunning))
		require.NoError(t, processCreatePhase(kk, "rack1-app1", "build-1-helper", "system=convox,rack=rack1,app=app1,build=b1,type=build-helper,service-type=build", "100m", "128Mi", ac.PodRunning))

		for _, pid := range []string{"build", "build-1", "build-1-helper"} {
			_, err := p.ProcessExec("app1", pid, "env", nil, structs.ProcessExecOptions{})
			require.EqualError(t, err, refusal, pid)
		}

		for _, pid := range []string{"build-1", "build-1-helper"} {
			require.EqualError(t, p.FilesDelete("app1", pid, []string{"/tmp/file"}), refusal, pid)

			_, err := p.FilesDownload("app1", pid, "/etc/hostname")
			require.EqualError(t, err, refusal, pid)

			require.EqualError(t, p.FilesUpload("app1", pid, strings.NewReader(""), structs.FileTransterOptions{}), refusal, pid)
		}
	})
}
