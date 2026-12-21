package k8s

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func rsReady(now time.Time) gatewayReadiness {
	return gatewayReadiness{
		ControllerAvailable: true,
		ProxyReplicas:       2,
		ProxyReady:          2,
		ProxyMin:            2,
		LastRouteChange:     now.Add(-31 * time.Second),
		Now:                 now,
		Live:                nil,
	}
}

func TestGatewayNotReady(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		change func(r *gatewayReadiness)
		want   string
	}{
		{"ready", func(r *gatewayReadiness) {}, ""},
		{"controller unavailable", func(r *gatewayReadiness) { r.ControllerAvailable = false }, "envoy-gateway controller not available"},
		{"proxies not all ready", func(r *gatewayReadiness) { r.ProxyReady = 1 }, "proxies 1/2 ready"},
		{"no proxies", func(r *gatewayReadiness) { r.ProxyReplicas, r.ProxyReady = 0, 0 }, "proxies 0/0 ready"},
		{"proxies not ready force", func(r *gatewayReadiness) { r.ProxyReady = 1; r.Force = true }, "proxies 1/2 ready"},
		{"below capacity", func(r *gatewayReadiness) { r.ProxyMin = 8 }, "proxies 2, need 8 to match nginx"},
		{"untranslated", func(r *gatewayReadiness) { r.Untranslated = 1 }, "1 ingress not translated"},
		{"untranslated several", func(r *gatewayReadiness) { r.Untranslated = 2 }, "2 ingresses not translated"},
		{"untranslated force", func(r *gatewayReadiness) { r.Untranslated = 1; r.Force = true }, "1 ingress not translated"},
		{"not accepted", func(r *gatewayReadiness) { r.NotAccepted = 2 }, "2 routes not accepted"},
		{"one not accepted", func(r *gatewayReadiness) { r.NotAccepted = 1 }, "1 route not accepted"},
		{"not accepted force", func(r *gatewayReadiness) { r.NotAccepted = 2; r.Force = true }, ""},
		{"blocked", func(r *gatewayReadiness) { r.Blocked = 3 }, "3 blocked items"},
		{"one blocked", func(r *gatewayReadiness) { r.Blocked = 1 }, "1 blocked item"},
		{"blocked force", func(r *gatewayReadiness) { r.Blocked = 3; r.Force = true }, ""},
		{"settling", func(r *gatewayReadiness) { r.LastRouteChange = now.Add(-29 * time.Second) }, "settling"},
		{"settled", func(r *gatewayReadiness) { r.LastRouteChange = now.Add(-30 * time.Second) }, ""},
		{"live pending", func(r *gatewayReadiness) { r.Live = errLivePending }, "live request pending"},
		{"live failed", func(r *gatewayReadiness) { r.Live = errors.New("status 404") }, "live request failed: status 404"},
		{"order", func(r *gatewayReadiness) {
			r.ProxyReady = 1
			r.Untranslated = 1
			r.Blocked = 3
			r.Live = errLivePending
		}, "proxies 1/2 ready"},
		{"order after proxies", func(r *gatewayReadiness) {
			r.Untranslated = 1
			r.NotAccepted = 1
			r.Blocked = 3
			r.Live = errLivePending
		}, "1 ingress not translated"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := rsReady(now)
			tt.change(&r)
			require.Equal(t, tt.want, gatewayNotReady(r))
		})
	}
}

func rsConnectionReset(port int) error {
	return &net.OpError{
		Op:     "read",
		Net:    "tcp",
		Source: &net.TCPAddr{IP: net.ParseIP("10.0.1.5"), Port: port},
		Addr:   &net.TCPAddr{IP: net.ParseIP("172.20.9.9"), Port: 443},
		Err:    &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET},
	}
}

func TestGatewayNotReadyNetworkError(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	text := func(err error) string {
		r := rsReady(now)
		r.Live = err
		return gatewayNotReady(r)
	}

	require.Equal(t, "read tcp 10.0.1.5:51234->172.20.9.9:443: read: connection reset by peer", rsConnectionReset(51234).Error())
	require.Equal(t, "live request failed: read: connection reset by peer", text(rsConnectionReset(51234)))
	require.Equal(t, text(rsConnectionReset(51234)), text(rsConnectionReset(51299)))

	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("172.20.9.9"), Port: 443}, Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	require.Equal(t, "live request failed: dial: connection refused", text(refused))

	timeout := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("172.20.9.9"), Port: 443}, Err: errors.New("i/o timeout")}
	require.Equal(t, "live request failed: dial: i/o timeout", text(timeout))

	require.Equal(t, "live request failed: handshake: read: connection reset by peer", text(fmt.Errorf("handshake: %w", rsConnectionReset(51234))))
	require.Equal(t, "live request failed: status 503", text(errors.New("status 503")))
}

func TestProxyV2Header(t *testing.T) {
	sig := "\r\n\r\n\x00\r\nQUIT\n"

	h := proxyV2Header(&net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 40000}, &net.TCPAddr{IP: net.ParseIP("172.20.1.2"), Port: 443})
	require.Equal(t, []byte("\r\n\r\n\x00\r\nQUIT\n\x21\x11\x00\x0c\x0a\x00\x00\x05\xac\x14\x01\x02\x9c\x40\x01\xbb"), h)

	h = proxyV2Header(&net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 51000}, &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 443})
	require.Equal(t, []byte(sig+"\x21\x11\x00\x0c"+"\xcb\x00\x71\x07"+"\x0a\x00\x00\x01"+"\xc7\x38\x01\xbb"), h)

	src, dst := net.ParseIP("fd00::5"), net.ParseIP("fd00::1")
	h = proxyV2Header(&net.TCPAddr{IP: src, Port: 40000}, &net.TCPAddr{IP: dst, Port: 443})
	want := []byte(sig + "\x21\x21\x00\x24")
	want = append(want, src.To16()...)
	want = append(want, dst.To16()...)
	want = append(want, 0x9c, 0x40, 0x01, 0xbb)
	require.Equal(t, want, h)
	require.Len(t, h, 52)
}

func rsCertificate(t *testing.T, cn string) tls.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type rsProxyListener struct {
	net.Listener
	proxy bool
	cert  tls.Certificate

	mu      sync.Mutex
	headers [][]byte
}

func (l *rsProxyListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		if l.proxy {
			header := make([]byte, 28)
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				conn.Close()
				continue
			}
			if _, err := io.ReadFull(conn, header); err != nil {
				conn.Close()
				continue
			}
			if err := conn.SetReadDeadline(time.Time{}); err != nil {
				conn.Close()
				continue
			}

			l.mu.Lock()
			l.headers = append(l.headers, header)
			l.mu.Unlock()

			if !bytes.Equal(header[:12], []byte("\r\n\r\n\x00\r\nQUIT\n")) {
				conn.Close()
				continue
			}
		}

		return tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{l.cert}, MinVersion: tls.VersionTLS12}), nil
	}
}

func rsProbeServer(t *testing.T, cn string, proxy bool, status int) *rsProxyListener {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	pl := &rsProxyListener{Listener: ln, proxy: proxy, cert: rsCertificate(t, cn)}

	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/check" && r.Host == "api.rack.test" {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("ok"))
				return
			}
			http.NotFound(w, r)
		}),
	}

	go func() { _ = srv.Serve(pl) }()
	t.Cleanup(func() { _ = srv.Close() })

	return pl
}

func TestTLSGatewayProber(t *testing.T) {
	ctx := context.Background()

	t.Run("public", func(t *testing.T) {
		srv := rsProbeServer(t, "router", false, http.StatusOK)
		require.NoError(t, tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "api.rack.test"}))
	})

	t.Run("public with proxy protocol", func(t *testing.T) {
		srv := rsProbeServer(t, "router", true, http.StatusOK)
		require.NoError(t, tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "api.rack.test", ProxyProtocol: true}))

		srv.mu.Lock()
		defer srv.mu.Unlock()
		require.Len(t, srv.headers, 1)
		h := srv.headers[0]
		require.Equal(t, []byte("\r\n\r\n\x00\r\nQUIT\n"), h[:12])
		require.Equal(t, []byte{0x21, 0x11, 0x00, 0x0c}, h[12:16])
		require.Equal(t, net.ParseIP("127.0.0.1").To4(), net.IP(h[16:20]))
		require.Equal(t, net.ParseIP("127.0.0.1").To4(), net.IP(h[20:24]))
	})

	t.Run("public unavailable", func(t *testing.T) {
		srv := rsProbeServer(t, "router", false, http.StatusServiceUnavailable)
		err := tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "api.rack.test"})
		require.EqualError(t, err, "status 503")
	})

	t.Run("public without proxy header refused", func(t *testing.T) {
		srv := rsProbeServer(t, "router", true, http.StatusOK)
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		require.Error(t, tlsGatewayProber{}.Probe(tctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "api.rack.test"}))
	})

	t.Run("internal default certificate", func(t *testing.T) {
		srv := rsProbeServer(t, routerDefaultCertCN, false, http.StatusOK)
		require.NoError(t, tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "router-check.invalid", Internal: true}))
	})

	t.Run("internal other certificate", func(t *testing.T) {
		srv := rsProbeServer(t, "something else", false, http.StatusOK)
		err := tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: srv.Addr().String(), ServerName: "router-check.invalid", Internal: true})
		require.Error(t, err)
	})

	t.Run("dial seam", func(t *testing.T) {
		srv := rsProbeServer(t, "router", false, http.StatusOK)

		dial := routerGatewayDial
		t.Cleanup(func() { routerGatewayDial = dial })

		var dialed string
		routerGatewayDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed = address
			return dial(ctx, network, srv.Addr().String())
		}

		require.NoError(t, tlsGatewayProber{}.Probe(ctx, gatewayProbe{Address: "172.20.9.9:443", ServerName: "api.rack.test"}))
		require.Equal(t, "172.20.9.9:443", dialed)
	})
}

func rsCondition(kind, status, reason string, generation int64) map[string]interface{} {
	return map[string]interface{}{"type": kind, "status": status, "reason": reason, "observedGeneration": generation}
}

func rsListenerSet(name, ingress, hostname string, generation int64, conditions ...map[string]interface{}) *unstructured.Unstructured {
	conds := []interface{}{}
	for _, c := range conditions {
		conds = append(conds, c)
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": gatewayAPIVersion,
		"kind":       "ListenerSet",
		"metadata": map[string]interface{}{
			"name":        name,
			"namespace":   "rack-app",
			"generation":  generation,
			"labels":      map[string]interface{}{routerGatewayLabel: routerGatewayPublic},
			"annotations": map[string]interface{}{routerIngressAnnotation: ingress},
		},
		"spec": map[string]interface{}{
			"listeners": []interface{}{map[string]interface{}{"name": "https", "hostname": hostname, "port": int64(443), "protocol": "HTTPS"}},
		},
		"status": map[string]interface{}{
			"listeners": []interface{}{map[string]interface{}{"name": "https", "conditions": conds}},
		},
	}}
}

func rsGRPCRoute(name, ingress string, listenerSets ...string) *unstructured.Unstructured {
	parents := []interface{}{}
	for _, ls := range listenerSets {
		parents = append(parents, map[string]interface{}{"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": ls, "sectionName": "https"})
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": gatewayAPIVersion,
		"kind":       "GRPCRoute",
		"metadata": map[string]interface{}{
			"name":        name,
			"namespace":   "rack-app",
			"annotations": map[string]interface{}{routerIngressAnnotation: ingress},
		},
		"spec": map[string]interface{}{"parentRefs": parents},
	}}
}

func TestRouterSharedCertificates(t *testing.T) {
	ready := []map[string]interface{}{
		rsCondition("Programmed", "True", "Programmed", 1),
		rsCondition("Conflicted", "False", "NoConflicts", 1),
	}

	listenerSets := []*unstructured.Unstructured{
		rsListenerSet("host-a", "rack-app/web", "a.example.com", 1, append(ready, rsCondition("OverlappingTLSConfig", "True", "OverlappingCertificates", 1))...),
		rsListenerSet("host-b", "rack-app/other", "b.example.com", 1, append(ready, rsCondition("OverlappingTLSConfig", "True", "OverlappingHostnames", 1))...),
		rsListenerSet("host-c", "rack-app/third", "c.example.com", 1, ready...),
		rsListenerSet("host-d", "rack-app/stale", "d.example.com", 3, append(ready, rsCondition("OverlappingTLSConfig", "True", "OverlappingCertificates", 2))...),
	}

	grpc := []*unstructured.Unstructured{
		rsGRPCRoute("rpc-https", "rack-app/rpc", "host-a", "host-b"),
		rsGRPCRoute("other-https", "rack-app/other-rpc", "host-c"),
		rsGRPCRoute("stale-https", "rack-app/stale-rpc", "host-d"),
	}

	warnings, blocked := routerSharedCertificates(listenerSets, nil, grpc, nil)
	require.Equal(t, map[string][]string{
		"rack-app/web": {"hostname a.example.com is served over HTTP/1.1: its certificate also covers another hostname on this router"},
	}, warnings)
	require.Equal(t, map[string][]string{
		"rack-app/rpc": {"hostname a.example.com is served over HTTP/1.1 (shared certificate): grpc needs HTTP/2"},
	}, blocked)

	warnings, blocked = routerSharedCertificates(nil, nil, nil, nil)
	require.Empty(t, warnings)
	require.Empty(t, blocked)
}

func rsRoute(kind string, generation int64, parentRefs int, parents ...[]map[string]interface{}) *unstructured.Unstructured {
	refs := []interface{}{}
	for i := 0; i < parentRefs; i++ {
		refs = append(refs, map[string]interface{}{"name": routerGatewayPublic})
	}

	entries := []interface{}{}
	for _, conds := range parents {
		cs := []interface{}{}
		for _, c := range conds {
			cs = append(cs, c)
		}
		entries = append(entries, map[string]interface{}{"controllerName": routerGatewayControllerName, "conditions": cs})
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": gatewayAPIVersion,
		"kind":       kind,
		"metadata":   map[string]interface{}{"name": "web-https", "namespace": "rack-app", "generation": generation},
		"spec":       map[string]interface{}{"parentRefs": refs},
		"status":     map[string]interface{}{"parents": entries},
	}}
}

func TestGatewayObjectAccepted(t *testing.T) {
	good := []map[string]interface{}{rsCondition("Accepted", "True", "Accepted", 2), rsCondition("ResolvedRefs", "True", "ResolvedRefs", 2)}
	unresolved := []map[string]interface{}{rsCondition("Accepted", "True", "Accepted", 2), rsCondition("ResolvedRefs", "False", "BackendNotFound", 2)}
	stale := []map[string]interface{}{rsCondition("Accepted", "True", "Accepted", 1), rsCondition("ResolvedRefs", "True", "ResolvedRefs", 1)}

	require.True(t, gatewayObjectAccepted(rsRoute("HTTPRoute", 2, 1, good)))
	require.True(t, gatewayObjectAccepted(rsRoute("GRPCRoute", 2, 2, good, good)))
	require.False(t, gatewayObjectAccepted(rsRoute("HTTPRoute", 2, 2, good)))
	require.False(t, gatewayObjectAccepted(rsRoute("HTTPRoute", 2, 1, unresolved)))
	require.False(t, gatewayObjectAccepted(rsRoute("HTTPRoute", 2, 1, stale)))
	require.False(t, gatewayObjectAccepted(rsRoute("HTTPRoute", 2, 1)))

	foreign := rsRoute("HTTPRoute", 2, 1, good)
	entries, _, _ := unstructured.NestedSlice(foreign.Object, "status", "parents")
	entry, ok := entries[0].(map[string]interface{})
	require.True(t, ok)
	entry["controllerName"] = "example.com/other"
	require.NoError(t, unstructured.SetNestedSlice(foreign.Object, entries, "status", "parents"))
	require.False(t, gatewayObjectAccepted(foreign))

	programmed := []map[string]interface{}{rsCondition("Programmed", "True", "Programmed", 1), rsCondition("Conflicted", "False", "NoConflicts", 1), rsCondition("OverlappingTLSConfig", "True", "OverlappingTLSConfig", 1)}
	require.True(t, gatewayObjectAccepted(rsListenerSet("host-a", "rack-app/web", "a.example.com", 1, programmed...)))
	require.False(t, gatewayObjectAccepted(rsListenerSet("host-a", "rack-app/web", "a.example.com", 1, rsCondition("Programmed", "True", "Programmed", 1), rsCondition("Conflicted", "True", "HostnameConflict", 1))))
	require.False(t, gatewayObjectAccepted(rsListenerSet("host-a", "rack-app/web", "a.example.com", 1, rsCondition("Programmed", "False", "Invalid", 1))))
	require.False(t, gatewayObjectAccepted(rsListenerSet("host-a", "rack-app/web", "a.example.com", 2, programmed...)))

	policy := func(generation int64, ancestors ...map[string]interface{}) *unstructured.Unstructured {
		entries := []interface{}{}
		for _, a := range ancestors {
			entries = append(entries, map[string]interface{}{"controllerName": routerGatewayControllerName, "conditions": []interface{}{a}})
		}
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": envoyGatewayAPIVersion,
			"kind":       "ClientTrafficPolicy",
			"metadata":   map[string]interface{}{"name": routerGatewayPublic, "namespace": "rack-system", "generation": generation},
			"status":     map[string]interface{}{"ancestors": entries},
		}}
	}

	require.True(t, gatewayObjectAccepted(policy(1, rsCondition("Accepted", "True", "Accepted", 1))))
	require.False(t, gatewayObjectAccepted(policy(1, rsCondition("Accepted", "False", "Invalid", 1))))
	require.False(t, gatewayObjectAccepted(policy(2, rsCondition("Accepted", "True", "Accepted", 1))))
	require.False(t, gatewayObjectAccepted(policy(1)))
}

func TestGatewayObjectRefusal(t *testing.T) {
	cond := func(kind, status, reason, message string, generation int64) map[string]interface{} {
		c := rsCondition(kind, status, reason, generation)
		c["message"] = message
		return c
	}

	accepted := cond("Accepted", "True", "Accepted", "Route is accepted", 2)
	missing := cond("ResolvedRefs", "False", "BackendNotFound", "Service rack-app/web not found\nmore detail", 2)

	tests := []struct {
		name            string
		u               *unstructured.Unstructured
		reason, message string
		ok              bool
	}{
		{"accepted route", rsRoute("HTTPRoute", 2, 1, []map[string]interface{}{accepted, cond("ResolvedRefs", "True", "ResolvedRefs", "", 2)}), "", "", false},
		{"backend not found", rsRoute("HTTPRoute", 2, 1, []map[string]interface{}{accepted, missing}), "BackendNotFound", "Service rack-app/web not found\nmore detail", true},
		{"grpc route not accepted", rsRoute("GRPCRoute", 2, 1, []map[string]interface{}{cond("Accepted", "False", "NotAllowedByListeners", "no listener", 2)}), "NotAllowedByListeners", "no listener", true},
		{"older generation", rsRoute("HTTPRoute", 3, 1, []map[string]interface{}{accepted, missing}), "", "", false},
		{"no status", rsRoute("HTTPRoute", 2, 1), "", "", false},
		{"listener not programmed", rsListenerSet("host-a", "rack-app/web", "a.example.com", 1,
			cond("Programmed", "False", "Invalid", "certificate is invalid", 1), cond("Conflicted", "False", "NoConflicts", "", 1)), "Invalid", "certificate is invalid", true},
		{"listener conflicted", rsListenerSet("host-a", "rack-app/web", "a.example.com", 1,
			cond("Programmed", "True", "Programmed", "", 1), cond("Conflicted", "True", "HostnameConflict", "hostname taken", 1)), "HostnameConflict", "hostname taken", true},
		{"listener overlapping hostnames", rsListenerSet("host-a", "rack-app/web", "a.example.com", 1,
			cond("Programmed", "True", "Programmed", "", 1), cond("OverlappingTLSConfig", "True", "OverlappingHostnames", "overlaps", 1)), "", "", false},
		{"listener older generation", rsListenerSet("host-a", "rack-app/web", "a.example.com", 2, cond("Programmed", "False", "Invalid", "old", 1)), "", "", false},
		{"listener certificate refused", rsListenerSet("host-a", "rack-app/web", "a.example.com", 1,
			cond("Accepted", "True", "Accepted", "Listener has been successfully translated", 1),
			cond("Programmed", "False", "ListenersNotValid", "Listener is invalid, see other Conditions for details.", 1),
			cond("ResolvedRefs", "False", "InvalidCertificateRef", "Secret rack-app/my-cert must be of type kubernetes.io/tls.", 1)),
			"InvalidCertificateRef", "Secret rack-app/my-cert must be of type kubernetes.io/tls.", true},
		{"listener certificate refused at an older generation", rsListenerSet("host-a", "rack-app/web", "a.example.com", 2,
			cond("Programmed", "False", "ListenersNotValid", "Listener is invalid, see other Conditions for details.", 2),
			cond("ResolvedRefs", "False", "InvalidCertificateRef", "old certificate", 1)),
			"ListenersNotValid", "Listener is invalid, see other Conditions for details.", true},
		{"listener overlapping certificates", rsListenerSet("host-a", "rack-app/web", "a.example.com", 1,
			cond("Programmed", "True", "Programmed", "", 1), cond("ResolvedRefs", "True", "ResolvedRefs", "", 1),
			cond("OverlappingTLSConfig", "True", "OverlappingCertificates", "certificates overlap", 1)), "", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, message, ok := gatewayObjectRefusal(tt.u)
			require.Equal(t, tt.ok, ok)
			require.Equal(t, tt.reason, reason)
			require.Equal(t, tt.message, message)
		})
	}

	foreign := rsRoute("HTTPRoute", 2, 1, []map[string]interface{}{accepted, missing})
	entries, _, _ := unstructured.NestedSlice(foreign.Object, "status", "parents")
	entry, ok := entries[0].(map[string]interface{})
	require.True(t, ok)
	entry["controllerName"] = "example.com/other"
	require.NoError(t, unstructured.SetNestedSlice(foreign.Object, entries, "status", "parents"))
	_, _, ok = gatewayObjectRefusal(foreign)
	require.False(t, ok)

	policy := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": envoyGatewayAPIVersion,
		"kind":       "BackendTrafficPolicy",
		"metadata":   map[string]interface{}{"name": "web-https", "namespace": "rack-app", "generation": int64(1)},
		"status": map[string]interface{}{"ancestors": []interface{}{map[string]interface{}{
			"controllerName": routerGatewayControllerName,
			"conditions":     []interface{}{cond("Accepted", "False", "Invalid", "retry is invalid", 1)},
		}}},
	}}
	reason, message, ok := gatewayObjectRefusal(policy)
	require.True(t, ok)
	require.Equal(t, "Invalid", reason)
	require.Equal(t, "retry is invalid", message)
}
