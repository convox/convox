package api_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdsdk"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const proxyDialHost = "web.rk-ab12-app.svc.cluster.local"

func stubProxyDNS(t *testing.T, ip string) (asked *atomic.Int32) {
	t.Helper()

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)

	asked = &atomic.Int32{}

	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		if q := r.Question[0]; q.Qtype == dns.TypeA {
			asked.Add(1)
			m.Answer = []dns.RR{&dns.A{
				Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET},
				A:   net.ParseIP(ip),
			}}
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()

	prev := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "udp", pc.LocalAddr().String())
	}}

	t.Cleanup(func() {
		net.DefaultResolver = prev
		_ = srv.Shutdown()
	})

	return asked
}

func proxyPrivateIP(t *testing.T) string {
	t.Helper()

	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)

	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String()
		}
	}

	t.Skip("no private address on this machine")
	return ""
}

func proxyHttpServiceDial(t *testing.T, ip string) (status int, hits int32) {
	t.Helper()

	asked := stubProxyDNS(t, ip)

	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	require.NoError(t, err)

	var served atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Add(1) }))
	s.Listener.Close()
	s.Listener = ln
	s.Start()
	defer s.Close()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)

	testTenantServer(t, func(c *stdsdk.Client, _ *structs.MockProvider) {
		req, err := http.NewRequest(http.MethodGet, c.Endpoint.String()+"/custom/http/proxy/", nil)
		require.NoError(t, err)

		req.Header.Set("X-Host", proxyDialHost)
		req.Header.Set("X-Port", port)
		req.Header.Set("X-Convox-TID", "ab12")

		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()

		status = res.StatusCode
	})

	require.NotZero(t, asked.Load())

	return status, served.Load()
}

func TestProxyHttpServiceRefusesLocalAddress(t *testing.T) {
	status, hits := proxyHttpServiceDial(t, "127.0.0.1")
	require.Equal(t, http.StatusBadGateway, status)
	require.Zero(t, hits)
}

func TestProxyHttpServicePrivateAddress(t *testing.T) {
	status, hits := proxyHttpServiceDial(t, proxyPrivateIP(t))
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, int32(1), hits)
}

func TestProxyTLSOption(t *testing.T) {
	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		opts := structs.ProxyOptions{TLS: options.Bool(true)}
		p.On("Proxy", "host", 5000, mock.Anything, opts).Return(nil)

		ro, err := stdsdk.MarshalOptions(opts)
		require.NoError(t, err)

		r, err := c.Websocket("/proxy/host/5000", ro)
		require.NoError(t, err)

		_, err = io.ReadAll(r)
		require.NoError(t, err)
	})
}
