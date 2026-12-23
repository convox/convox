package k8s_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type delivery struct {
	method, body, signature string
}

func webhookTarget(t *testing.T) (*httptest.Server, chan delivery) {
	t.Helper()
	got := make(chan delivery, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- delivery{r.Method, string(body), r.Header.Get("Convox-Signature")}
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func webhookAnswering(t *testing.T, status int, location string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(respondWith(status, location))
	t.Cleanup(srv.Close)
	return srv
}

func respondWith(status int, location string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(status)
	}
}

func urlHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u.Host
}

func urlPort(t *testing.T, raw string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(urlHost(t, raw))
	require.NoError(t, err)
	return port
}

var webhookKeys = [][]byte{[]byte("0123456789abcdef0123456789abcdef")}

func TestWebhookRedirectFollowed(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			target, got := webhookTarget(t)
			first := webhookAnswering(t, status, target.URL+"/moved")

			require.NoError(t, k8s.DispatchWebhookSignedForTest(first.URL, []byte(`{"action":"test"}`), webhookKeys))
			require.Len(t, got, 1)
			d := <-got
			assert.Equal(t, http.MethodPost, d.method)
			assert.Equal(t, `{"action":"test"}`, d.body)
			assert.NotEmpty(t, d.signature)
		})
	}
}

func TestWebhookRedirectNotFollowed(t *testing.T) {
	cases := []struct {
		status   int
		location bool
	}{
		{http.StatusMovedPermanently, true},
		{http.StatusFound, true},
		{http.StatusSeeOther, true},
		{http.StatusNotModified, false},
		{http.StatusTemporaryRedirect, false},
	}
	for _, c := range cases {
		t.Run(strconv.Itoa(c.status), func(t *testing.T) {
			target, got := webhookTarget(t)
			location, want := "", ""
			if c.location {
				location = target.URL + "/moved?token=secret"
				want = ` location_host="` + urlHost(t, target.URL) + `"`
			}
			first := webhookAnswering(t, c.status, location)

			read := captureStdout(t)
			err := k8s.DispatchWebhookSignedForTest(first.URL, []byte(`{}`), webhookKeys)
			out := read()

			status := strconv.Itoa(c.status)
			require.ErrorContains(t, err, "returned "+status)
			assert.Equal(t, "ns=event_dispatch at=non2xx url_host="+urlHost(t, first.URL)+" status="+status+want+"\n", out)
			assert.Empty(t, got)
		})
	}
}

func TestWebhookRedirectLocationQuoted(t *testing.T) {
	first := webhookAnswering(t, http.StatusMovedPermanently, "http://[fe80::1%25en0%20status=200]/x")

	read := captureStdout(t)
	err := k8s.DispatchWebhookSignedForTest(first.URL, []byte(`{}`), webhookKeys)
	out := read()

	require.ErrorContains(t, err, "returned 301")
	assert.Contains(t, out, `location_host="[fe80::1%en0 status=200]"`)
}

func TestWebhookRedirectHTTPSToHTTP(t *testing.T) {
	target, got := webhookTarget(t)
	first := httptest.NewTLSServer(respondWith(http.StatusTemporaryRedirect, target.URL))
	defer first.Close()
	defer k8s.SetWebhookClientTransportForTest(first.Client().Transport)()

	err := k8s.DispatchWebhookSignedForTest(first.URL, []byte(`{}`), webhookKeys)
	require.ErrorContains(t, err, "redirect from https to http refused: "+urlHost(t, target.URL))
	assert.Empty(t, got)
}

func TestWebhookRedirectLimit(t *testing.T) {
	var hits atomic.Int32
	loop := respondWith(http.StatusTemporaryRedirect, "/again")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		loop(w, r)
	}))
	defer srv.Close()

	err := k8s.DispatchWebhookSignedForTest(srv.URL, []byte(`{}`), webhookKeys)
	require.ErrorContains(t, err, "stopped after 10 redirects")
	assert.EqualValues(t, 10, hits.Load())
}

func TestWebhookRedirectPerURLTimeout(t *testing.T) {
	target, got := webhookTarget(t)
	first := webhookAnswering(t, http.StatusMovedPermanently, target.URL)

	err := k8s.DispatchWebhookSignedWithTimeoutForTest(first.URL, []byte(`{}`), webhookKeys, 5*time.Second)
	require.ErrorContains(t, err, "returned 301")
	assert.Empty(t, got)

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)

	start := time.Now()
	err = k8s.DispatchWebhookSignedWithTimeoutForTest(slow.URL, []byte(`{}`), webhookKeys, 100*time.Millisecond)
	require.ErrorContains(t, err, "deadline exceeded")
	assert.Less(t, time.Since(start), 2*time.Second)
}

func lookupSequence(host string, answers ...string) func(string) ([]net.IP, error) {
	var calls atomic.Int32
	return func(h string) ([]net.IP, error) {
		if h != host {
			return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
		}
		n := min(int(calls.Add(1)), len(answers))
		return []net.IP{net.ParseIP(answers[n-1])}, nil
	}
}

func sendTo(t *testing.T, p *k8s.Provider, target string) string {
	t.Helper()
	k8s.SetWebhooksForTest(p, []string{target})
	read := captureStdout(t)
	err := p.EventSend("app:create", structs.EventSendOptions{Data: map[string]string{"app": "demo"}})
	drainPendingDispatches()
	out := read()
	require.NoError(t, err)
	return out
}

func TestWebhookDialRebind(t *testing.T) {
	defer k8s.SetDialCheckForTest(true)()
	defer k8s.UseDefaultWebhookSSRFValidatorForTest()()
	defer k8s.SetWebhookLookupIPForTest(lookupSequence("hooks.example.com", "203.0.113.5", "10.0.0.5"))()

	testProvider(t, func(p *k8s.Provider) {
		out := sendTo(t, p, "http://hooks.example.com:8080/x")
		assert.Contains(t, out, "at=error url_host=hooks.example.com:8080 ")
		assert.Contains(t, out, "address not allowed: hooks.example.com (10.0.0.5)")
	})
}

func TestWebhookDialHairpin(t *testing.T) {
	defer k8s.SetDialCheckForTest(true)()
	defer k8s.UseDefaultWebhookSSRFValidatorForTest()()

	testProvider(t, func(p *k8s.Provider) {
		createHairpinService(t, p, "router", "127.0.0.1")

		t.Run("https", func(t *testing.T) {
			defer k8s.SetWebhookLookupIPForTest(lookupSequence("console.example.com", "127.0.0.1"))()
			srv := httptest.NewTLSServer(respondWith(http.StatusOK, ""))
			defer srv.Close()

			out := sendTo(t, p, "https://console.example.com:"+urlPort(t, srv.URL)+"/x")
			assert.Contains(t, out, "at=error url_host=console.example.com:")
			assert.Contains(t, out, "failed to verify certificate")
			assert.NotContains(t, out, "address not allowed")
		})

		t.Run("http", func(t *testing.T) {
			defer k8s.SetWebhookLookupIPForTest(lookupSequence("console.example.com", "203.0.113.5", "127.0.0.1"))()
			srv, got := webhookTarget(t)

			out := sendTo(t, p, "http://console.example.com:"+urlPort(t, srv.URL)+"/x")
			assert.Contains(t, out, "address not allowed: console.example.com (127.0.0.1)")
			assert.Empty(t, got)
		})
	})
}

func TestPrometheusDialRefused(t *testing.T) {
	defer k8s.SetDialCheckForTest(true)()
	srv, got := webhookTarget(t)

	pc, err := k8s.NewPrometheusClient(srv.URL)
	require.NoError(t, err)
	_, err = pc.QueryGPUMetrics(context.Background(), "app1", nil)
	require.ErrorContains(t, err, "address not allowed: 127.0.0.1")
	assert.Empty(t, got)
}
