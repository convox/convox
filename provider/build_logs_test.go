package provider_test

import (
	"context"
	"io"
	"strings"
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
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type buildLogger interface {
	BuildLogs(app, id string, opts structs.LogsOptions) (io.ReadCloser, error)
}

func TestBuildLogsRunningBuildNamespace(t *testing.T) {
	providers := map[string]func(*k8s.Provider) buildLogger{
		"aws":   func(p *k8s.Provider) buildLogger { return &aws.Provider{Provider: p} },
		"azure": func(p *k8s.Provider) buildLogger { return &azure.Provider{Provider: p} },
		"do":    func(p *k8s.Provider) buildLogger { return &do.Provider{Provider: p} },
		"gcp":   func(p *k8s.Provider) buildLogger { return &gcp.Provider{Provider: p} },
		"metal": func(p *k8s.Provider) buildLogger { return &metal.Provider{Provider: p} },
	}

	for name, provider := range providers {
		for mode, namespace := range map[string]string{"warn": "rack1-app1", "enforce": "rack1-build-app1"} {
			t.Run(name+" "+mode, func(t *testing.T) {
				t.Parallel()

				kk, kc := fake.NewSimpleClientset(), cvfake.NewSimpleClientset()

				_, err := kk.CoreV1().Pods(namespace).Create(context.TODO(), &ac.Pod{
					ObjectMeta: am.ObjectMeta{Name: "build-abcde"},
					Status:     ac.PodStatus{Phase: "Running"},
				}, am.CreateOptions{})
				require.NoError(t, err)

				_, err = kc.ConvoxV1().Builds("rack1-app1").Create(&ca.Build{
					ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
					Spec:       ca.BuildSpec{Status: "running", Process: "build-abcde", Started: "20200101.000000.000000000", Ended: "20200101.000000.000000000"},
				})
				require.NoError(t, err)

				p := provider(&k8s.Provider{Cluster: kk, Convox: kc, Name: "rack1", Namespace: "rack1-system", PodSecurityStandard: "baseline", PodSecurityMode: mode})

				r, err := p.BuildLogs("app1", "build1", structs.LogsOptions{})
				require.NoError(t, err)
				_, err = io.ReadAll(r)
				require.NoError(t, err)

				got := []string{}
				for _, a := range kk.Actions() {
					if a.GetResource().Resource == "pods" && a.GetSubresource() == "log" {
						got = append(got, a.GetNamespace())
					}
				}
				require.Equal(t, []string{namespace}, got)
			})
		}
	}
}

func TestBuildLogsFinishedBuild(t *testing.T) {
	providers := map[string]func(*k8s.Provider) buildLogger{
		"aws":   func(p *k8s.Provider) buildLogger { return &aws.Provider{Provider: p} },
		"azure": func(p *k8s.Provider) buildLogger { return &azure.Provider{Provider: p} },
		"do":    func(p *k8s.Provider) buildLogger { return &do.Provider{Provider: p} },
		"gcp":   func(p *k8s.Provider) buildLogger { return &gcp.Provider{Provider: p} },
		"k8s":   func(p *k8s.Provider) buildLogger { return p },
		"local": func(p *k8s.Provider) buildLogger { return &local.Provider{Provider: p} },
		"metal": func(p *k8s.Provider) buildLogger { return &metal.Provider{Provider: p} },
	}
	onDisk := map[string]bool{"k8s": true, "local": true, "metal": true}

	for name, provider := range providers {
		for logs, own := range map[string]bool{
			"object://app1/build/BUILD1/logs":     true,
			"object://app2/build/B2/logs":         false,
			"object://app1/../app2/build/B2/logs": false,
			"object:///app2/build/B2/logs":        false,
		} {
			if own && !onDisk[name] {
				continue
			}

			t.Run(name+" "+logs, func(t *testing.T) {
				kc := cvfake.NewSimpleClientset()
				_, err := kc.ConvoxV1().Builds("rack1-app1").Create(&ca.Build{
					ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
					Spec:       ca.BuildSpec{Status: "complete", Logs: logs, Started: "20200101.000000.000000000", Ended: "20200101.000000.000000000"},
				})
				require.NoError(t, err)

				kp := &k8s.Provider{Cluster: fake.NewSimpleClientset(), Convox: kc, Name: "rack1", Namespace: "rack1-system", Storage: t.TempDir()}
				_, err = kp.ObjectStore("app1", "build/BUILD1/logs", strings.NewReader("logs of app1"), structs.ObjectStoreOptions{})
				require.NoError(t, err)
				_, err = kp.ObjectStore("app2", "build/B2/logs", strings.NewReader("logs of app2"), structs.ObjectStoreOptions{})
				require.NoError(t, err)

				r, err := provider(kp).BuildLogs("app1", "build1", structs.LogsOptions{})
				if !own {
					require.EqualError(t, err, "unable to read logs for build: BUILD1")
					return
				}
				require.NoError(t, err)
				defer r.Close()

				data, err := io.ReadAll(r)
				require.NoError(t, err)
				require.Equal(t, "logs of app1", string(data))
			})
		}
	}
}
