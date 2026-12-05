package k8s_test

import (
	"errors"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const labelsBaseManifest = "services:\n  web:\n    image: docker.io/library/nginx\n    port: 5000\n"

func promoteLabels(t *testing.T, repromote bool, env string) (bool, error) {
	t.Helper()

	var applied bool
	var perr error

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)
		require.NoError(t, appCreate(kk, "rack1", "app1"))

		cc, ok := p.Convox.(*cvfake.Clientset)
		require.True(t, ok)
		require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release0", labelsBaseManifest))
		_, err := cc.ConvoxV1().Releases("rack1-app1").Create(&ca.Release{
			ObjectMeta: am.ObjectMeta{Name: "release1"},
			Spec: ca.ReleaseSpec{
				Build:    "build1",
				Env:      env,
				Manifest: labelsBaseManifest + "    labels:\n      version: ${VERSION}\n",
				Created:  "20200101.000000.000000000",
			},
		})
		require.NoError(t, err)
		require.NoError(t, buildCreate(cc, "rack1-app1", "build1", "basic"))

		current := "release0"
		if repromote {
			current = "release1"
		}

		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Running", current, nil)
		aa.On("Apply", "rack1-app1", "app", mock.Anything).Return(nil).Maybe().Run(func(mock.Arguments) {
			applied = true
		})

		perr = p.ReleasePromote("app1", "release1", structs.ReleasePromoteOptions{})
	})

	return applied, perr
}

func TestReleasePromoteLabels(t *testing.T) {
	t.Run("RejectsInterpolatedValue", func(t *testing.T) {
		applied, err := promoteLabels(t, false, "VERSION=1.2+x")
		require.ErrorContains(t, err, `service web: label version value "1.2+x" is not a valid Kubernetes label value: `)
		var he *structs.HttpError
		require.True(t, errors.As(err, &he))
		require.Equal(t, 400, he.Code())
		require.False(t, applied)
	})

	t.Run("SkipsRepromote", func(t *testing.T) {
		applied, err := promoteLabels(t, true, "VERSION=1.2+x")
		require.NoError(t, err)
		require.True(t, applied)
	})

	t.Run("AcceptsValidValue", func(t *testing.T) {
		applied, err := promoteLabels(t, false, "VERSION=1.2.3")
		require.NoError(t, err)
		require.True(t, applied)
	})
}
