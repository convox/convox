package provider_test

import (
	"io"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/aws"
	"github.com/convox/convox/provider/azure"
	"github.com/convox/convox/provider/do"
	"github.com/convox/convox/provider/gcp"
	"github.com/convox/convox/provider/k8s"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	"github.com/convox/convox/provider/local"
	"github.com/convox/convox/provider/metal"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBuildLogsWithoutStoredLogs(t *testing.T) {
	type buildLogs func(app, id string, opts structs.LogsOptions) (io.ReadCloser, error)

	for name, logs := range map[string]func(*k8s.Provider) buildLogs{
		"aws":   func(p *k8s.Provider) buildLogs { return (&aws.Provider{Provider: p}).BuildLogs },
		"azure": func(p *k8s.Provider) buildLogs { return (&azure.Provider{Provider: p}).BuildLogs },
		"do":    func(p *k8s.Provider) buildLogs { return (&do.Provider{Provider: p}).BuildLogs },
		"gcp":   func(p *k8s.Provider) buildLogs { return (&gcp.Provider{Provider: p}).BuildLogs },
		"k8s":   func(p *k8s.Provider) buildLogs { return p.BuildLogs },
		"local": func(p *k8s.Provider) buildLogs { return (&local.Provider{Provider: p}).BuildLogs },
		"metal": func(p *k8s.Provider) buildLogs { return (&metal.Provider{Provider: p}).BuildLogs },
	} {
		for reason, want := range map[string]string{
			"":                  "unable to read logs for build: BUILD1",
			"cancelled by user": "build failed: cancelled by user",
		} {
			t.Run(name+" "+reason, func(t *testing.T) {
				t.Parallel()

				kc := cvfake.NewSimpleClientset()
				_, err := kc.ConvoxV1().Builds("rack1-app1").Create(&ca.Build{
					ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
					Spec:       ca.BuildSpec{Status: "failed", Reason: reason, Started: "20200101.000000.000000000", Ended: "20200101.000000.000000000"},
				})
				require.NoError(t, err)

				_, err = logs(&k8s.Provider{Cluster: fake.NewSimpleClientset(), Convox: kc, Name: "rack1", Namespace: "rack1-system"})("app1", "BUILD1", structs.LogsOptions{})
				require.EqualError(t, err, want)
			})
		}
	}
}
