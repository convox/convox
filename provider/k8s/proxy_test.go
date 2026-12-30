package k8s_test

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
)

func proxyListener(t *testing.T, ip string) (*net.TCPListener, int) {
	t.Helper()

	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP(ip)})
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })

	addr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)

	return ln, addr.Port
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

func proxyTo(t *testing.T, host string, port int, opts structs.ProxyOptions) (string, error) {
	t.Helper()

	in, w := io.Pipe()
	t.Cleanup(func() { w.Close() })

	var out bytes.Buffer
	rw := struct {
		io.Reader
		io.Writer
	}{in, &out}

	err := (&k8s.Provider{}).Proxy(host, port, rw, opts)

	return out.String(), err
}

func TestProxyRefusesLocalAddress(t *testing.T) {
	for _, secure := range []bool{false, true} {
		ln, port := proxyListener(t, "127.0.0.1")
		require.NoError(t, ln.SetDeadline(time.Now().Add(100*time.Millisecond)))

		accepted := make(chan bool, 1)
		go func() {
			cn, err := ln.Accept()
			if err == nil {
				cn.Close()
			}
			accepted <- err == nil
		}()

		_, err := proxyTo(t, "localhost", port, structs.ProxyOptions{TLS: options.Bool(secure)})

		var herr *structs.HttpError
		require.ErrorAs(t, err, &herr)
		require.Equal(t, http.StatusBadRequest, herr.Code())
		require.EqualError(t, err, "invalid proxy host")
		require.False(t, <-accepted)
	}
}

func TestProxyPrivateAddress(t *testing.T) {
	ip := proxyPrivateIP(t)
	ln, port := proxyListener(t, ip)

	go func() {
		if cn, err := ln.Accept(); err == nil {
			_, _ = io.WriteString(cn, "hello")
			cn.Close()
		}
	}()

	out, _ := proxyTo(t, ip, port, structs.ProxyOptions{TLS: options.Bool(false)})
	require.Equal(t, "hello", out)
}

func TestProxyTLSVerifiesCertificate(t *testing.T) {
	ip := proxyPrivateIP(t)
	ln, port := proxyListener(t, ip)

	s := httptest.NewUnstartedServer(http.NotFoundHandler())
	s.Listener.Close()
	s.Listener = ln
	s.Config.ReadHeaderTimeout = time.Second
	s.StartTLS()
	defer s.Close()

	_, err := proxyTo(t, ip, port, structs.ProxyOptions{TLS: options.Bool(true)})
	require.ErrorContains(t, err, "failed to verify certificate")
}
