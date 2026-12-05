package k8s

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func readProcessLogs(t *testing.T, r io.Reader, within time.Duration) string {
	t.Helper()

	out := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(r)
		out <- b
	}()

	select {
	case b := <-out:
		return string(b)
	case <-time.After(within):
		t.Fatalf("log stream still open after %s", within)
		return ""
	}
}

func TestProcessLogsEndWhenThePendingPodIsDeleted(t *testing.T) {
	p, kk, _ := minimalProvider(t)

	_, err := kk.CoreV1().Pods("rack1-app1").Create(context.TODO(), &ac.Pod{
		ObjectMeta: am.ObjectMeta{Name: "build-abcde"},
		Status:     ac.PodStatus{Phase: ac.PodPending},
	}, am.CreateOptions{})
	require.NoError(t, err)

	seen := make(chan struct{}, 1)
	kk.PrependReactor("get", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
		select {
		case seen <- struct{}{}:
		default:
		}
		return false, nil, nil
	})

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("pod never read")
	}

	require.NoError(t, kk.CoreV1().Pods("rack1-app1").Delete(context.TODO(), "build-abcde", am.DeleteOptions{}))

	require.Empty(t, readProcessLogs(t, r, 5*time.Second))
}

func TestProcessLogsEndWhenThePendingPodIsTerminating(t *testing.T) {
	p, kk, _ := minimalProvider(t)

	_, err := kk.CoreV1().Pods("rack1-app1").Create(context.TODO(), &ac.Pod{
		ObjectMeta: am.ObjectMeta{Name: "build-abcde", DeletionTimestamp: &am.Time{Time: time.Now()}},
		Status:     ac.PodStatus{Phase: ac.PodPending},
	}, am.CreateOptions{})
	require.NoError(t, err)

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	require.Empty(t, readProcessLogs(t, r, 5*time.Second))
}

func TestProcessLogsRetryAReadErrorUntilNotFound(t *testing.T) {
	p, kk, _ := minimalProvider(t)

	failures := 2
	kk.PrependReactor("get", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
		if failures > 0 {
			failures--
			return true, nil, ae.NewInternalError(fmt.Errorf("apiserver unavailable"))
		}
		return false, nil, nil
	})

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	require.Equal(t, "waiting for build pod...\nwaiting for build pod...\n", readProcessLogs(t, r, 8*time.Second))
}
