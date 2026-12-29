package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/convox/convox/pkg/api"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdapi"
	"github.com/stretchr/testify/require"
)

type stopProvider struct {
	structs.Provider
	stopped chan struct{}
}

func (p *stopProvider) BeginStop() {
	close(p.stopped)
}

type testServer struct {
	addr    string
	client  *http.Client
	served  chan error
	signal  chan os.Signal
	started chan struct{}
	release chan struct{}
	stopped chan struct{}
}

func startServer(t *testing.T, delay, timeout time.Duration) *testServer {
	d, to := shutdownDelay, shutdownTimeout
	shutdownDelay, shutdownTimeout = delay, timeout
	t.Cleanup(func() { shutdownDelay, shutdownTimeout = d, to })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, l.Close())

	ts := &testServer{
		addr: l.Addr().String(),
		client: &http.Client{Transport: &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the api certificate is self-signed
		}},
		served:  make(chan error, 1),
		signal:  make(chan os.Signal, 1),
		started: make(chan struct{}),
		release: make(chan struct{}),
		stopped: make(chan struct{}),
	}

	s := &api.Server{Server: stdapi.New("api", "api"), Provider: &stopProvider{stopped: ts.stopped}}
	s.Route("PUT", "/slow", func(c *stdapi.Context) error {
		close(ts.started)
		<-ts.release
		return c.RenderOK()
	})

	go func() { ts.served <- serve(s, ts.addr, ts.signal) }()

	require.Eventually(t, func() bool { return ts.get("/check") == http.StatusOK }, 10*time.Second, 10*time.Millisecond)

	return ts
}

func (ts *testServer) do(method, path string) int {
	req, err := http.NewRequest(method, "https://"+ts.addr+path, http.NoBody)
	if err != nil {
		return 0
	}
	res, err := ts.client.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	return res.StatusCode
}

func (ts *testServer) get(path string) int {
	return ts.do(http.MethodGet, path)
}

func (ts *testServer) slow() chan int {
	status := make(chan int, 1)
	go func() { status <- ts.do(http.MethodPut, "/slow") }()
	<-ts.started
	return status
}

func TestServeFinishesRequestsAfterSignal(t *testing.T) {
	ts := startServer(t, time.Second, 30*time.Second)
	slow := ts.slow()

	ts.signal <- syscall.SIGTERM

	select {
	case <-ts.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("provider was not told about the signal")
	}

	require.Equal(t, http.StatusOK, ts.get("/check"), "a request that arrives before the listener closes")
	require.Eventually(t, func() bool { return ts.get("/check") == 0 }, 10*time.Second, 10*time.Millisecond)

	select {
	case err := <-ts.served:
		t.Fatalf("serve returned with a request in flight: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	close(ts.release)
	require.Equal(t, http.StatusOK, <-slow)
	require.NoError(t, <-ts.served)
}

func TestServeStopsAtShutdownTimeout(t *testing.T) {
	ts := startServer(t, 0, 100*time.Millisecond)
	ts.slow()
	defer close(ts.release)

	ts.signal <- syscall.SIGTERM

	select {
	case err := <-ts.served:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not return")
	}
}

func TestServeReturnsListenError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	require.Error(t, serve(&api.Server{Server: stdapi.New("api", "api")}, l.Addr().String(), nil))
}

func TestShutdownFitsRouterRetry(t *testing.T) {
	const (
		connectTimeout = 5 * time.Second
		gracePeriod    = 30 * time.Second
		endpointLag    = 4300 * time.Millisecond
	)

	data, err := os.ReadFile("../../terraform/api/k8s/main.tf")
	require.NoError(t, err)
	m := regexp.MustCompile(`"nginx\.ingress\.kubernetes\.io/proxy-next-upstream-timeout"\s*[:=]\s*"(\d+)"`).FindAllSubmatch(data, -1)
	require.Len(t, m, 1)
	seconds, err := strconv.Atoi(string(m[0][1]))
	require.NoError(t, err)
	retry := time.Duration(seconds) * time.Second

	require.Greater(t, retry, 2*connectTimeout, "nginx makes its third try only after two connect timeouts")
	require.Less(t, retry, shutdownTimeout, "a request cut at the shutdown timeout is repeated")
	require.Greater(t, shutdownDelay, endpointLag, "nginx still sends requests to a closed listener")
	require.Less(t, shutdownDelay+shutdownTimeout, gracePeriod, "the pod is killed before the shutdown ends")
}
