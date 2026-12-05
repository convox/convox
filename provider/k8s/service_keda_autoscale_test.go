package k8s_test

import (
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
)

const kedaTriggersManifest = `services:
  worker:
    image: docker.io/library/nginx
    scale:
      count: 0-10
      keda:
        triggers:
        - type: aws-sqs-queue
          metadata:
            queueURL: https://sqs.us-east-1.amazonaws.com/123456789012/jobs
            queueLength: "5"
            awsRegion: us-east-1
        - type: cron
          metadata:
            timezone: UTC
            start: 0 8 * * *
            end: 0 18 * * *
            desiredReplicas: "2"
`

const fixedCountManifest = `services:
  worker:
    image: docker.io/library/nginx
    scale:
      count: 1
`

func TestServiceListReportsScaleKedaAsAutoscale(t *testing.T) {
	kedaState := &structs.ServiceAutoscaleState{Enabled: true, CustomTriggers: 2}

	cases := []struct {
		name         string
		manifest     string
		kedaEnabled  bool
		scaledObject bool
		annotations  map[string]string
		override     bool
		autoscale    *structs.ServiceAutoscaleState
		paused       *bool
	}{
		{"scaled object", kedaTriggersManifest, true, true, nil, false, kedaState, nil},
		{"paused scaled object", kedaTriggersManifest, true, true, pauseAnnosManual, false, kedaState, options.Bool(true)},
		{"no scaled object", kedaTriggersManifest, true, false, nil, false, nil, nil},
		{"keda disabled", kedaTriggersManifest, false, true, nil, false, nil, nil},
		{"triggers override", kedaTriggersManifest, true, true, nil, true, &structs.ServiceAutoscaleState{Enabled: true}, nil},
		{"no scale.keda", fixedCountManifest, true, true, nil, false, nil, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk, _ := p.Cluster.(*kfake.Clientset)
				require.NoError(t, appCreate(kk, "rack1", "app1"))
				if tc.override {
					seedDeploymentWithTriggersOverride(t, kk, "rack1-app1", "worker", 0)
				} else {
					scaleSeedDeployment(t, kk, "rack1-app1", "worker", 0, "")
				}

				aa, _ := p.Atom.(*atom.MockInterface)
				aa.On("Status", "rack1-app1", "app").Return("Running", "release1", nil)
				cc, _ := p.Convox.(*cvfake.Clientset)
				require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release1", tc.manifest))

				objects := []runtime.Object{}
				if tc.scaledObject {
					objects = append(objects, pausedScaledObject("worker", 0, 10, tc.annotations))
				}
				p.DynamicClient = fake.NewSimpleDynamicClient(newDynamicScheme(), objects...)
				p.IsKedaEnabled = tc.kedaEnabled

				ss, err := p.ServiceList("app1")

				require.NoError(t, err)
				require.Len(t, ss, 1)
				require.Equal(t, tc.autoscale, ss[0].Autoscale)
				require.Equal(t, tc.paused, ss[0].Paused)
			})
		})
	}
}
