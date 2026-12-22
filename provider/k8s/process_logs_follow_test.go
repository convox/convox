package k8s

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type podLogServer struct {
	gone  atomic.Bool
	reads atomic.Int32

	mu    sync.Mutex
	since []string
}

// followPodLog serves pod build-abcde from an api server whose nth log read is answered by read.
func followPodLog(t *testing.T, read func(s *podLogServer, n int, w http.ResponseWriter, r *http.Request)) (*Provider, *podLogServer) {
	t.Helper()

	idle, delay := podLogsIdle, podLogsRetryDelay
	podLogsIdle, podLogsRetryDelay = 200*time.Millisecond, time.Millisecond
	t.Cleanup(func() { podLogsIdle, podLogsRetryDelay = idle, delay })

	s := &podLogServer{}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/log") {
			s.mu.Lock()
			s.since = append(s.since, r.URL.Query().Get("sinceTime"))
			s.mu.Unlock()
			read(s, int(s.reads.Add(1)), w, r)
			return
		}
		if s.gone.Load() {
			kubeError(w, http.StatusNotFound, am.StatusReasonNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&ac.Pod{
			TypeMeta:   am.TypeMeta{APIVersion: "v1", Kind: "Pod"},
			ObjectMeta: am.ObjectMeta{Name: "build-abcde", Namespace: "rack1-app1"},
			Status:     ac.PodStatus{Phase: ac.PodRunning},
		})
	}))
	t.Cleanup(ts.Close)

	kc, err := kubernetes.NewForConfig(&rest.Config{Host: ts.URL, QPS: -1})
	require.NoError(t, err)

	p, _, _ := minimalProvider(t)
	p.Cluster = kc

	return p, s
}

func kubeError(w http.ResponseWriter, code int, reason am.StatusReason) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(am.Status{
		TypeMeta: am.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   am.StatusFailure,
		Reason:   reason,
		Code:     int32(code), //nolint:gosec // http status
	})
}

func logText(sec, nano int, text string) string {
	return fmt.Sprintf("2026-12-22T10:00:%02d.%09dZ %s\n", sec, nano, text)
}

func sendLog(w http.ResponseWriter, text string) {
	_, _ = w.Write([]byte(text))
	_ = http.NewResponseController(w).Flush()
}

func streamedLogs(t *testing.T, p *Provider) string {
	t.Helper()

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	return readProcessLogs(t, r, 10*time.Second)
}

const interrupted = "log stream interrupted, retrying...\n"

func TestProcessLogsRetryAFailedOpen(t *testing.T) {
	for name, fail := range map[string]func(http.ResponseWriter){
		"kubelet certificate": func(w http.ResponseWriter) {
			kubeError(w, http.StatusInternalServerError, am.StatusReasonInternalError)
		},
		"kubelet restarted": func(w http.ResponseWriter) { kubeError(w, http.StatusNotFound, am.StatusReasonNotFound) },
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := followPodLog(t, func(_ *podLogServer, n int, w http.ResponseWriter, _ *http.Request) {
				if n < 4 {
					fail(w)
					return
				}
				sendLog(w, logText(1, 1, "one")+logText(2, 1, "two"))
			})

			require.Equal(t, interrupted+"one\ntwo\n", streamedLogs(t, p))
		})
	}
}

func TestProcessLogsResumeWithoutRepeatingOrCuttingALine(t *testing.T) {
	p, s := followPodLog(t, func(_ *podLogServer, n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			sendLog(w, logText(1, 1, "one")+logText(1, 2, "two")+strings.TrimSuffix(logText(1, 3, "thr"), "\n"))
			panic(http.ErrAbortHandler)
		}
		sendLog(w, logText(1, 1, "one")+logText(1, 2, "two")+logText(1, 3, "three")+logText(2, 1, "four"))
	})

	require.Equal(t, "one\ntwo\n"+interrupted+"three\nfour\n", streamedLogs(t, p))
	require.Equal(t, []string{"", "2026-12-22T10:00:01Z"}, s.since)
}

func TestProcessLogsEndWhenThePodIsGone(t *testing.T) {
	gone := "pod build-abcde no longer exists\n"

	t.Run("while retrying", func(t *testing.T) {
		p, _ := followPodLog(t, func(s *podLogServer, n int, w http.ResponseWriter, _ *http.Request) {
			s.gone.Store(n == 3)
			kubeError(w, http.StatusInternalServerError, am.StatusReasonInternalError)
		})

		require.Equal(t, interrupted+gone, streamedLogs(t, p))
	})

	t.Run("while the read is silent", func(t *testing.T) {
		closed := make(chan struct{})
		p, _ := followPodLog(t, func(s *podLogServer, _ int, w http.ResponseWriter, r *http.Request) {
			defer close(closed)
			sendLog(w, logText(1, 1, "one"))
			time.Sleep(3 * podLogsIdle)
			s.gone.Store(true)
			<-r.Context().Done()
		})

		require.Equal(t, "one\n"+gone, streamedLogs(t, p))

		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("log request still open")
		}
	})
}

func TestProcessLogsKeepOutputForASlowReader(t *testing.T) {
	p, _ := followPodLog(t, func(s *podLogServer, _ int, w http.ResponseWriter, _ *http.Request) {
		s.gone.Store(true)
		for i := 1; i <= 50; i++ {
			sendLog(w, logText(1, i, "line"))
		}
	})

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	buf := make([]byte, 5)
	_, err = r.Read(buf)
	require.NoError(t, err)
	time.Sleep(5 * podLogsIdle)

	require.Equal(t, strings.Repeat("line\n", 50), string(buf)+readProcessLogs(t, r, 5*time.Second))
}

func TestProcessLogsRetryLimits(t *testing.T) {
	t.Run("no new line", func(t *testing.T) {
		p, s := followPodLog(t, func(_ *podLogServer, _ int, w http.ResponseWriter, _ *http.Request) {
			kubeError(w, http.StatusInternalServerError, am.StatusReasonInternalError)
		})

		require.Equal(t, interrupted, streamedLogs(t, p))
		require.EqualValues(t, podLogsRetries+1, s.reads.Load())
	})

	t.Run("bad request", func(t *testing.T) {
		p, s := followPodLog(t, func(_ *podLogServer, _ int, w http.ResponseWriter, _ *http.Request) {
			kubeError(w, http.StatusBadRequest, am.StatusReasonBadRequest)
		})

		require.Empty(t, streamedLogs(t, p))
		require.EqualValues(t, 1, s.reads.Load())
	})
}

func TestProcessLogsStopWhenTheClientLeaves(t *testing.T) {
	closed := make(chan struct{})
	p, _ := followPodLog(t, func(_ *podLogServer, _ int, w http.ResponseWriter, r *http.Request) {
		defer close(closed)
		for i := 1; r.Context().Err() == nil; i++ {
			sendLog(w, logText(1, i, "line"))
			time.Sleep(10 * time.Millisecond)
		}
	})

	r, err := p.ProcessLogs("app1", "build-abcde", structs.LogsOptions{})
	require.NoError(t, err)

	_, err = r.Read(make([]byte, 5))
	require.NoError(t, err)
	require.NoError(t, r.Close())

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("log request still open")
	}
}
