package k8s

import (
	"fmt"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func buildProcessPod(name string, labels map[string]string) *ac.Pod {
	return &ac.Pod{ObjectMeta: am.ObjectMeta{Namespace: "rack1-app1", Name: name, Labels: labels}}
}

func buildProcessProvider() *Provider {
	return &Provider{
		Name: "rack1",
		Cluster: fake.NewSimpleClientset(
			buildProcessPod("build-1", map[string]string{"service": "build", "type": "process", "service-type": "build"}),
			buildProcessPod("build-1-helper", map[string]string{"type": "build-helper", "service-type": "build"}),
			buildProcessPod("build-service-1", map[string]string{"service": "build", "type": "service"}),
			buildProcessPod("ci-1", map[string]string{"service": "ci", "type": "service", "service-type": "build"}),
			buildProcessPod("web-1", map[string]string{"service": "web", "type": "service"}),
		),
	}
}

func TestBuildProcess(t *testing.T) {
	p := buildProcessProvider()

	for pid, want := range map[string]bool{
		"build-1":         true,
		"build-1-helper":  true,
		"build-service-1": false,
		"ci-1":            false,
		"web-1":           false,
		"missing":         false,
	} {
		got, err := p.buildProcess("app1", pid)
		require.NoError(t, err, pid)
		require.Equal(t, want, got, pid)
	}

	require.NoError(t, p.refuseBuildProcess("app1", "web-1"))
	require.NoError(t, p.refuseBuildProcess("app1", "missing"))
	require.EqualError(t, p.refuseBuildProcess("app1", "build-1"), buildProcessRefusal)
	require.EqualError(t, p.refuseBuildProcess("app1", "build-1-helper"), buildProcessRefusal)
}

func TestExecTargetIsNeverBuildProcess(t *testing.T) {
	p := buildProcessProvider()

	tests := []struct {
		pid  string
		pss  structs.Processes
		want string
	}{
		{pid: "web-1", pss: structs.Processes{{Id: "web-1"}}, want: "web-1"},
		{pid: "ci-1", pss: structs.Processes{{Id: "ci-1"}}, want: "ci-1"},
		{pid: "missing", pss: structs.Processes{{Id: "missing"}}, want: "missing"},
		{pid: "build-1", pss: structs.Processes{{Id: "build-1"}, {Id: "build-service-1"}}, want: "build-service-1"},
		{pid: "build-service-1", pss: structs.Processes{{Id: "build-1"}, {Id: "build-service-1"}}, want: "build-service-1"},
		{pid: "build-1", pss: structs.Processes{{Id: "build-1"}}},
		{pid: "build-1-helper", pss: structs.Processes{{Id: "build-1-helper"}}},
	}

	for _, test := range tests {
		got, err := p.execTarget("app1", test.pid, test.pss)
		if test.want == "" {
			require.EqualError(t, err, buildProcessRefusal, test.pid)
			continue
		}

		require.NoError(t, err, test.pid)
		require.Equal(t, test.want, got, test.pid)
	}
}

func TestBuildProcessLookupError(t *testing.T) {
	c := fake.NewSimpleClientset()
	c.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("lookup failed")
	})

	p := &Provider{Name: "rack1", Cluster: c}

	require.Error(t, p.refuseBuildProcess("app1", "web-1"))

	_, err := p.execTarget("app1", "web-1", structs.Processes{{Id: "web-1"}})
	require.Error(t, err)
}
