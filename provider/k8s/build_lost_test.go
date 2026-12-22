package k8s

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

const lostReason = "build pod was deleted before the build reported a result"

func lostBuildPod(status ac.PodStatus) *ac.Pod { //nolint:gocritic // test fixture
	return &ac.Pod{
		ObjectMeta: am.ObjectMeta{
			Name:      "build-abcde",
			Namespace: "rack1-app1",
			Labels:    map[string]string{"app": "app1", "service-type": "build", "type": "process"},
		},
		Spec: ac.PodSpec{Containers: []ac.Container{{
			Name: "app1",
			Env: []ac.EnvVar{
				{Name: "BUILD_APP", Value: "app1"},
				{Name: "BUILD_ID", Value: "BUILD1"},
				{Name: "CONVOX_ACTOR", Value: "user@example.com"},
				{Name: "CONVOX_TID", Value: ""},
			},
		}}},
		Status: status,
	}
}

func captureEvents(t *testing.T, p *Provider) chan event {
	t.Helper()

	events := make(chan event, 10)
	t.Cleanup(SetDispatchWebhookFnForTest(func(_ string, body []byte) error {
		var e event
		if err := json.Unmarshal(body, &e); err != nil {
			return err
		}
		events <- e
		return nil
	}))
	SetWebhooksForTest(p, []string{"https://hooks.example.com"})

	return events
}

func TestFailLostBuildReason(t *testing.T) {
	evicted := ac.PodCondition{Type: ac.DisruptionTarget, Status: ac.ConditionTrue, Reason: "DeletionByTaintManager", Message: "Taint manager: deleting due to NoExecute taint"}
	killed := ac.ContainerStatus{Name: "app1", State: ac.ContainerState{Terminated: &ac.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}}}

	for name, tc := range map[string]struct {
		status ac.PodStatus
		reason string
	}{
		"evicted":          {ac.PodStatus{Conditions: []ac.PodCondition{evicted}, ContainerStatuses: []ac.ContainerStatus{killed}}, lostReason + ": Taint manager: deleting due to NoExecute taint"},
		"container killed": {ac.PodStatus{ContainerStatuses: []ac.ContainerStatus{{Name: "sidecar"}, killed}}, lostReason + ": OOMKilled, exit code 137"},
		"no detail":        {ac.PodStatus{}, lostReason},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, kc := minimalProvider(t)
			events := captureEvents(t, p)
			cancelBuildRecord(t, kc, "rack1-app1", "build1", "running", "build-abcde")

			require.NoError(t, p.failLostBuild(lostBuildPod(tc.status)))

			kb, err := kc.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "failed", kb.Spec.Status)
			require.Equal(t, tc.reason, kb.Spec.Reason)
			require.NotEqual(t, "20200101.000000.000000000", kb.Spec.Ended)

			select {
			case e := <-events:
				require.Equal(t, "build:create", e.Action)
				require.Equal(t, "error", e.Status)
				require.Equal(t, map[string]string{"actor": "user@example.com", "app": "app1", "id": "BUILD1", "message": tc.reason, "rack": "rack1"}, e.Data)
			case <-time.After(5 * time.Second):
				t.Fatal("no event sent")
			}
		})
	}
}

func TestFailLostBuildLeavesOtherBuildsAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		status  string
		process string
		env     []ac.EnvVar
	}{
		"complete":            {"complete", "build-abcde", nil},
		"cancelled":           {"failed", "build-abcde", nil},
		"another process":     {"running", "build-zzzzz", nil},
		"pod without a build": {"running", "build-abcde", []ac.EnvVar{{Name: "BUILD_APP", Value: "app1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, kc := minimalProvider(t)
			cancelBuildRecord(t, kc, "rack1-app1", "build1", tc.status, tc.process)

			pd := lostBuildPod(ac.PodStatus{})
			if tc.env != nil {
				pd.Spec.Containers[0].Env = tc.env
			}
			require.NoError(t, p.failLostBuild(pd))

			kb, err := kc.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, tc.status, kb.Spec.Status)
			require.Empty(t, kb.Spec.Reason)
		})
	}

	t.Run("deleted with its app", func(t *testing.T) {
		p, _, _ := minimalProvider(t)
		require.NoError(t, p.failLostBuild(lostBuildPod(ac.PodStatus{})))
	})
}

func TestFailLostBuildTenant(t *testing.T) {
	p, _, kc := minimalProvider(t)
	cancelBuildRecord(t, kc, "rack1-app1", "build1", "running", "build-abcde")
	cancelBuildRecord(t, kc, "rack1-t1-app1", "build1", "running", "build-abcde")

	pd := lostBuildPod(ac.PodStatus{})
	pd.Spec.Containers[0].Env[3].Value = "t1"
	require.NoError(t, p.failLostBuild(pd))

	for ns, status := range map[string]string{"rack1-app1": "running", "rack1-t1-app1": "failed"} {
		kb, err := kc.ConvoxV1().Builds(ns).Get("build1", am.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, status, kb.Spec.Status, ns)
	}
}

func TestFailLostBuildRetries(t *testing.T) {
	delay := lostBuildRetryDelay
	lostBuildRetryDelay = time.Millisecond
	t.Cleanup(func() { lostBuildRetryDelay = delay })

	builds := schema.GroupResource{Group: "convox.com", Resource: "builds"}

	for name, tc := range map[string]struct {
		verb     string
		err      error
		failures int
		status   string
	}{
		"read error":     {"get", ae.NewInternalError(fmt.Errorf("apiserver unavailable")), 2, "failed"},
		"write conflict": {"update", ae.NewConflict(builds, "build1", fmt.Errorf("modified")), 2, "failed"},
		"gives up":       {"update", ae.NewInternalError(fmt.Errorf("apiserver unavailable")), 100, "running"},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, kc := minimalProvider(t)
			cancelBuildRecord(t, kc, "rack1-app1", "build1", "running", "build-abcde")

			left := tc.failures
			kc.PrependReactor(tc.verb, "builds", func(ktesting.Action) (bool, runtime.Object, error) {
				if left == 0 {
					return false, nil, nil
				}
				left--
				return true, nil, tc.err
			})

			err := p.failLostBuild(lostBuildPod(ac.PodStatus{}))
			left = 0

			if tc.status == "running" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			kb, err := kc.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, tc.status, kb.Spec.Status)
		})
	}
}

func TestPodControllerDeleteFailsTheBuild(t *testing.T) {
	t.Parallel()

	p, _, kc := minimalProvider(t)
	c := &PodController{Provider: p}

	pods := map[string]*ac.Pod{}
	for id, labels := range map[string]map[string]string{
		"build1": {"type": "process", "service-type": "build"},
		"build2": {"type": "service", "service-type": "build"},
		"build3": {"type": "build-helper", "service-type": "build"},
		"build4": {"type": "process"},
	} {
		cancelBuildRecord(t, kc, "rack1-app1", id, "running", "build-abcde")
		pods[id] = lostBuildPod(ac.PodStatus{})
		pods[id].Labels = labels
		pods[id].Spec.Containers[0].Env[1].Value = id
	}

	for _, id := range []string{"build2", "build3", "build4"} {
		require.NoError(t, c.Delete(pods[id]))
	}
	require.NoError(t, c.Delete(cache.DeletedFinalStateUnknown{Key: "rack1-app1/build-abcde", Obj: pods["build1"]}))

	status := func(id string) string {
		kb, err := kc.ConvoxV1().Builds("rack1-app1").Get(id, am.GetOptions{})
		require.NoError(t, err)
		return kb.Spec.Status
	}

	require.Equal(t, "running", status("build1"))
	require.Eventually(t, func() bool { return status("build1") == "failed" }, podCleanupDelay+5*time.Second, 100*time.Millisecond)

	for _, id := range []string{"build2", "build3", "build4"} {
		require.Equal(t, "running", status(id), id)
	}
}

func TestBuildUpdateClearsTheReasonOfACompleteBuild(t *testing.T) {
	for status, reason := range map[string]string{"complete": "", "failed": lostReason} {
		t.Run(status, func(t *testing.T) {
			p, _, kc := minimalProvider(t)
			cancelBuildRecord(t, kc, "rack1-app1", "build1", "running", "build-abcde")
			require.NoError(t, p.failLostBuild(lostBuildPod(ac.PodStatus{})))

			_, err := p.BuildUpdate("app1", "BUILD1", structs.BuildUpdateOptions{Status: options.String(status)})
			require.NoError(t, err)

			kb, err := kc.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, status, kb.Spec.Status)
			require.Equal(t, reason, kb.Spec.Reason)
		})
	}
}
