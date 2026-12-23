package validator

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubDNS struct {
	mu      sync.Mutex
	answers map[string][]string
	calls   map[string]int
}

func newStubDNS(answers map[string][]string) *stubDNS {
	return &stubDNS{answers: answers, calls: map[string]int{}}
}

func (s *stubDNS) resolve(host string) ([]net.IP, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[host]++
	answer, ok := s.answers[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return parseIPs(answer...), nil
}

func (s *stubDNS) lookups(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[host]
}

func parseIPs(ss ...string) []net.IP {
	ips := make([]net.IP, 0, len(ss))
	for _, s := range ss {
		ips = append(ips, net.ParseIP(s))
	}
	return ips
}

type allowCall struct {
	scheme string
	ips    []net.IP
}

type allowRecorder struct {
	mu     sync.Mutex
	answer bool
	calls  []allowCall
}

func (a *allowRecorder) allow(scheme string, ips []net.IP) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, allowCall{scheme, ips})
	return a.answer
}

func (a *allowRecorder) take() []allowCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	calls := a.calls
	a.calls = nil
	return calls
}

type testServer struct {
	*httptest.Server
	port string
	hits atomic.Int32
}

func serve(t *testing.T, start func(*httptest.Server), handler http.HandlerFunc) *testServer {
	t.Helper()
	s := &testServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		handler(w, r)
	}))
	start(s.Server)
	t.Cleanup(s.Close)

	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	require.NoError(t, err)
	s.port = port
	return s
}

func respondOK(http.ResponseWriter, *http.Request) {}

func redirectTo(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	}
}

func trust(tr *Transport, s *testServer) {
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	tr.direct.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

func get(ctx context.Context, tr *Transport, target string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return 0, err
	}
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return res.StatusCode, err
}

func TestTransportConnects(t *testing.T) {
	srv := serve(t, (*httptest.Server).Start, respondOK)
	dns := newStubDNS(map[string][]string{"hook.ns.svc.cluster.local": {"127.0.0.1"}})

	status, err := get(context.Background(), NewTransport(dns.resolve), "http://hook.ns.svc.cluster.local:"+srv.port)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, 1, dns.lookups("hook.ns.svc.cluster.local"))
}

func TestTransportRefuses(t *testing.T) {
	srv := serve(t, (*httptest.Server).Start, respondOK)
	dns := newStubDNS(map[string][]string{
		"private.test": {"10.0.0.5"},
		"mixed.test":   {"203.0.113.5", "127.0.0.1"},
	})

	cases := []struct {
		name string
		host string
		want string
	}{
		{"literal", "127.0.0.1", `address not allowed: 127\.0\.0\.1$`},
		{"localhost", "localhost", `address not allowed: localhost$`},
		{"zoned_literal", "[::ffff:169.254.169.254%25x.svc.cluster.local]", `address not allowed`},
		{"private_answer", "private.test", `address not allowed: private\.test \(10\.0\.0\.5\)$`},
		{"mixed_answer", "mixed.test", `address not allowed: mixed\.test \(127\.0\.0\.1\)$`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := get(context.Background(), NewTransport(dns.resolve), "http://"+c.host+":"+srv.port+"/")
			require.Error(t, err)
			require.Regexp(t, c.want, err.Error())
			require.Zero(t, srv.hits.Load())
		})
	}
}

func TestTransportAllow(t *testing.T) {
	srv := serve(t, (*httptest.Server).Start, respondOK)
	dns := newStubDNS(map[string][]string{"hooks.test": {"127.0.0.1", "10.0.0.5"}})
	target := "http://hooks.test:" + srv.port

	rec := &allowRecorder{answer: true}
	status, err := get(WithAllow(context.Background(), rec.allow), NewTransport(dns.resolve), target)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, []allowCall{{"http", parseIPs("127.0.0.1", "10.0.0.5")}}, rec.take())
	require.EqualValues(t, 1, srv.hits.Load())

	rec.answer = false
	_, err = get(WithAllow(context.Background(), rec.allow), NewTransport(dns.resolve), target)
	require.ErrorContains(t, err, "address not allowed: hooks.test (127.0.0.1)")

	_, err = get(WithAllow(context.Background(), nil), NewTransport(dns.resolve), target)
	require.ErrorContains(t, err, "address not allowed: hooks.test (127.0.0.1)")
	require.EqualValues(t, 1, srv.hits.Load())
}

func TestTransportAllowSchemePerHop(t *testing.T) {
	second := serve(t, (*httptest.Server).StartTLS, respondOK)
	first := serve(t, (*httptest.Server).Start, redirectTo("https://example.com:"+second.port))
	dns := newStubDNS(map[string][]string{"example.com": {"127.0.0.1"}})
	tr := NewTransport(dns.resolve)
	trust(tr, second)

	rec := &allowRecorder{answer: true}
	status, err := get(WithAllow(context.Background(), rec.allow), tr, "http://example.com:"+first.port)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.EqualValues(t, 1, second.hits.Load())

	calls := rec.take()
	require.Len(t, calls, 2)
	require.Equal(t, "http", calls[0].scheme)
	require.Equal(t, "https", calls[1].scheme)
}

func TestTransportTLSServerName(t *testing.T) {
	srv := serve(t, (*httptest.Server).StartTLS, respondOK)
	dns := newStubDNS(map[string][]string{"example.com": {"127.0.0.1"}, "other.test": {"127.0.0.1"}})
	tr := NewTransport(dns.resolve)
	trust(tr, srv)

	rec := &allowRecorder{answer: true}
	ctx := WithAllow(context.Background(), rec.allow)
	status, err := get(ctx, tr, "https://example.com:"+srv.port)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)

	_, err = get(ctx, tr, "https://other.test:"+srv.port)
	var hostErr x509.HostnameError
	require.ErrorAs(t, err, &hostErr)
	require.Equal(t, "other.test", hostErr.Host)
}

func TestTransportHTTP2(t *testing.T) {
	srv := serve(t, func(s *httptest.Server) {
		s.EnableHTTP2 = true
		s.StartTLS()
	}, respondOK)
	dns := newStubDNS(map[string][]string{"example.com": {"127.0.0.1"}})
	tr := NewTransport(dns.resolve)
	trust(tr, srv)

	rec := &allowRecorder{answer: true}
	req, err := http.NewRequestWithContext(WithAllow(context.Background(), rec.allow), http.MethodGet, "https://example.com:"+srv.port, http.NoBody)
	require.NoError(t, err)
	res, err := (&http.Client{Transport: tr}).Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, 2, res.ProtoMajor)
}

func TestTransportNoProxy(t *testing.T) {
	tr := NewTransport(nil)
	require.Nil(t, tr.direct.Proxy)
	require.Nil(t, tr.redirected.Proxy)
}

func TestTransportSecondAddress(t *testing.T) {
	srv := serve(t, (*httptest.Server).Start, respondOK)
	dns := newStubDNS(map[string][]string{"hook.ns.svc.cluster.local": {"127.0.0.2", "127.0.0.1"}})

	status, err := get(context.Background(), NewTransport(dns.resolve), "http://hook.ns.svc.cluster.local:"+srv.port)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
}

func TestTransportRedirectMovesHost(t *testing.T) {
	target := serve(t, (*httptest.Server).Start, respondOK)
	dns := newStubDNS(map[string][]string{
		"hooks.test":               {"127.0.0.1"},
		"other.test":               {"127.0.0.1"},
		"svc.ns.svc.cluster.local": {"127.0.0.1"},
	})

	cases := []struct {
		name string
		url  string
		warm bool
	}{
		{"link_local", "http://169.254.169.254/", false},
		{"in_cluster", "http://svc.ns.svc.cluster.local:" + target.port, true},
		{"allowed_name", "http://other.test:" + target.port, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first := serve(t, (*httptest.Server).Start, redirectTo(c.url))
			tr := NewTransport(dns.resolve)
			rec := &allowRecorder{answer: true}
			ctx := WithAllow(context.Background(), rec.allow)

			// A direct request leaves an idle connection to the target that the redirect must not reuse.
			if c.warm {
				status, err := get(ctx, tr, c.url)
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, status)
				target.hits.Store(0)
				rec.take()
			}

			_, err := get(ctx, tr, "http://hooks.test:"+first.port)
			require.ErrorContains(t, err, "address not allowed")
			require.EqualValues(t, 1, first.hits.Load())
			require.Zero(t, target.hits.Load())
			require.Len(t, rec.take(), 1)
		})
	}
}

func TestTransportRedirectKeepsHost(t *testing.T) {
	dns := newStubDNS(map[string][]string{
		"a.ns.svc.cluster.local": {"127.0.0.1"},
		"b.ns.svc.cluster.local": {"127.0.0.1"},
		"hooks.test":             {"127.0.0.1"},
	})

	cases := []struct{ name, from, to string }{
		{"in_cluster_to_in_cluster", "a.ns.svc.cluster.local", "b.ns.svc.cluster.local"},
		{"same_name_other_port", "hooks.test", "hooks.test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			second := serve(t, (*httptest.Server).Start, respondOK)
			first := serve(t, (*httptest.Server).Start, redirectTo("http://"+c.to+":"+second.port))
			rec := &allowRecorder{answer: true}

			status, err := get(WithAllow(context.Background(), rec.allow), NewTransport(dns.resolve), "http://"+c.from+":"+first.port)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, status)
			require.EqualValues(t, 1, second.hits.Load())
		})
	}
}

func TestMovedHost(t *testing.T) {
	cases := []struct {
		name string
		hops []string
		want bool
	}{
		{"single_request", []string{"http://a.test"}, false},
		{"same_host_other_port", []string{"http://a.test:1", "http://a.test:2"}, false},
		{"case_only", []string{"http://a.test", "http://A.Test"}, false},
		{"in_cluster_to_in_cluster", []string{"http://a.ns.svc.cluster.local", "http://b.ns.svc.cluster.local"}, false},
		{"in_cluster_to_public", []string{"http://a.ns.svc.cluster.local", "http://a.test"}, true},
		{"other_host", []string{"http://a.test", "http://b.test"}, true},
		{"other_host_then_stays", []string{"http://a.test", "http://b.test", "http://b.test/x"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var req *http.Request
			for _, raw := range c.hops {
				u, err := url.Parse(raw)
				require.NoError(t, err)
				next := &http.Request{URL: u}
				if req != nil {
					next.Response = &http.Response{Request: req}
				}
				req = next
			}
			require.Equal(t, c.want, movedHost(req))
		})
	}
}

func TestGuardZonedLiteral(t *testing.T) {
	dns := newStubDNS(nil)
	err := ValidateExternalURL("http://[::ffff:169.254.169.254%25x.svc.cluster.local]/", dns.resolve)
	require.ErrorIs(t, err, errNonRoutable)
	require.Empty(t, dns.calls)
}
