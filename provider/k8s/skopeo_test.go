package k8s_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/pkg/validator"
	"github.com/convox/convox/provider/k8s"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func stubSkopeo(t *testing.T, fn func(proxy string)) {
	t.Helper()

	orig := *k8s.SkopeoExecForTest
	t.Cleanup(func() { *k8s.SkopeoExecForTest = orig })

	*k8s.SkopeoExecForTest = func(_ context.Context, proxy string, _ ...string) ([]byte, error) {
		fn(strings.TrimPrefix(proxy, "http://"))
		return nil, nil
	}
}

func runSkopeo(t *testing.T, p *k8s.Provider, repo string, fn func(proxy string)) {
	t.Helper()

	stubSkopeo(t, fn)

	_, err := k8s.SkopeoForTest(p, context.Background(), repo)
	require.NoError(t, err)
}

func skopeoConnect(t *testing.T, proxy, addr string) (net.Conn, string) {
	t.Helper()

	cn, err := net.Dial("tcp", proxy)
	require.NoError(t, err)
	t.Cleanup(func() { cn.Close() })
	require.NoError(t, cn.SetDeadline(time.Now().Add(5*time.Second)))

	_, err = fmt.Fprintf(cn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
	require.NoError(t, err)

	r := bufio.NewReader(cn)
	status, err := r.ReadString('\n')
	require.NoError(t, err)
	_, err = r.ReadString('\n')
	require.NoError(t, err)

	return cn, strings.TrimSpace(strings.TrimPrefix(status, "HTTP/1.1 "))
}

func skopeoGet(t *testing.T, proxy, target string) string {
	t.Helper()

	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxy})}}
	defer c.CloseIdleConnections()

	res, err := c.Get(target)
	require.NoError(t, err)
	defer res.Body.Close()

	return res.Status
}

func skopeoTarget(t *testing.T) (string, *atomic.Int32) {
	t.Helper()

	var conns atomic.Int32

	ln, err := net.Listen("tcp", ":0") //nolint:gosec // the port has to answer on loopback too
	require.NoError(t, err)

	s := &httptest.Server{Listener: ln, Config: &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
		ReadHeaderTimeout: 5 * time.Second,
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				conns.Add(1)
			}
		},
	}}
	s.Start()
	t.Cleanup(s.Close)

	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)

	return port, &conns
}

func TestSkopeoProxyAddresses(t *testing.T) {
	ip := proxyPrivateIP(t)
	port, conns := skopeoTarget(t)

	const ok = "200 OK"
	local, blocked := validator.ErrLocalAddress.Error(), validator.ErrBlockedAddress.Error()

	for name, tc := range map[string]struct {
		p                    *k8s.Provider
		connect, connectLoop string
		plain, plainLoop     string
	}{
		"default":        {&k8s.Provider{}, ok, local, ok, local},
		"network policy": {&k8s.Provider{NetworkPolicyEnabled: true}, ok, local, blocked, blocked},
		"tenant":         {withTID(t, &k8s.Provider{}, "t1"), blocked, blocked, blocked, blocked},
		"tenant gate":    {&k8s.Provider{FeatureGates: map[string]bool{options.FeatureGateTid: true}}, blocked, blocked, blocked, blocked},
	} {
		t.Run(name, func(t *testing.T) {
			runSkopeo(t, tc.p, "registry.example.com/app", func(proxy string) {
				check := func(want string, request func() string) {
					before := conns.Load()
					status := request()
					if want == ok {
						require.Equal(t, ok, status)
						require.Eventually(t, func() bool { return conns.Load() > before }, 5*time.Second, time.Millisecond)
						return
					}
					require.True(t, strings.HasSuffix(status, ": "+want), status)
					require.Equal(t, before, conns.Load())
				}

				for _, c := range []struct{ host, connect, plain string }{
					{ip, tc.connect, tc.plain},
					{"localhost", tc.connectLoop, tc.plainLoop},
				} {
					addr := net.JoinHostPort(c.host, port)
					check(c.connect, func() string { _, status := skopeoConnect(t, proxy, addr); return status })
					check(c.plain, func() string { return skopeoGet(t, proxy, "http://"+addr) })
				}
			})
		})
	}
}

func TestSkopeoProxyRegistry(t *testing.T) {
	ip := proxyPrivateIP(t)
	port, _ := skopeoTarget(t)

	runSkopeo(t, withTID(t, &k8s.Provider{}, "t1"), ip+"/rack1-t1/app1", func(proxy string) {
		_, status := skopeoConnect(t, proxy, net.JoinHostPort(ip, "443"))
		require.NotContains(t, status, validator.ErrBlockedAddress.Error())

		_, status = skopeoConnect(t, proxy, net.JoinHostPort(ip, port))
		require.Contains(t, status, validator.ErrBlockedAddress.Error())
	})
}

func TestSkopeoProxyConnections(t *testing.T) {
	ip := proxyPrivateIP(t)
	ln, port := proxyListener(t, ip)
	addr := fmt.Sprintf("%s:%d", ip, port)

	tunnel := func(proxy string) (net.Conn, net.Conn) {
		cn, status := skopeoConnect(t, proxy, addr)
		require.Equal(t, "200 OK", status)

		up, err := ln.Accept()
		require.NoError(t, err)
		t.Cleanup(func() { up.Close() })
		require.NoError(t, up.SetDeadline(time.Now().Add(5*time.Second)))

		return cn, up
	}

	closed := func(cn net.Conn) {
		n, err := cn.Read(make([]byte, 1))
		require.Zero(t, n)
		require.Error(t, err)
		require.NotErrorIs(t, err, os.ErrDeadlineExceeded)
	}

	var open net.Conn
	var used string

	runSkopeo(t, &k8s.Provider{}, "registry.example.com/app", func(proxy string) {
		used = proxy

		cn, up := tunnel(proxy)
		_, err := up.Write([]byte("hello"))
		require.NoError(t, err)
		up.Close()
		data, err := io.ReadAll(cn)
		require.NoError(t, err)
		require.Equal(t, "hello", string(data))

		cn, up = tunnel(proxy)
		cn.Close()
		closed(up)

		_, open = tunnel(proxy)

		_, proxyPort, err := net.SplitHostPort(proxy)
		require.NoError(t, err)
		_, err = net.Dial("tcp", net.JoinHostPort(ip, proxyPort))
		require.Error(t, err)
	})

	closed(open)

	_, err := net.Dial("tcp", used)
	require.Error(t, err)
}

func TestSkopeoProxyPlainRequest(t *testing.T) {
	ip := proxyPrivateIP(t)
	ln, port := proxyListener(t, ip)

	left := make(chan struct{})
	query := make(chan string, 1)
	s := &http.Server{
		Handler:           http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { query <- r.URL.RawQuery }),
		ReadHeaderTimeout: 5 * time.Second,
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				close(left)
			}
		},
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { s.Close() })

	runSkopeo(t, &k8s.Provider{}, "registry.example.com/app", func(proxy string) {
		require.Equal(t, "200 OK", skopeoGet(t, proxy, fmt.Sprintf("http://%s:%d/?a=1;b=%%zz", ip, port)))
		require.Equal(t, "a=1;b=%zz", <-query)
	})

	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Fatal("connection to the target left open")
	}
}

func TestSkopeoExecEnvironment(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$HTTPS_PROXY,$HTTP_PROXY,$NO_PROXY,$no_proxy,$*\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "skopeo"), []byte(script), 0700)) //nolint:gosec // has to be executable

	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("HTTPS_PROXY", "http://other:1")
	t.Setenv("NO_PROXY", "*")
	t.Setenv("no_proxy", "*")

	out, err := (*k8s.SkopeoExecForTest)(context.Background(), "http://127.0.0.1:1", "copy", "a", "b")
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:1,http://127.0.0.1:1,,,copy a b\n", string(out))
}

func TestSkopeoProxyCallers(t *testing.T) {
	ip := proxyPrivateIP(t)
	port, _ := skopeoTarget(t)
	addr := net.JoinHostPort(ip, port)

	finished := func(t *testing.T, proxy string) {
		t.Helper()
		require.NotEmpty(t, proxy)
		_, err := net.Dial("tcp", proxy)
		require.Error(t, err)
	}

	t.Run("import", func(t *testing.T) {
		var used, status string
		testBuildImport(t, nil, func(p *k8s.Provider, buf *bytes.Buffer) {
			stubSkopeo(t, func(proxy string) {
				used = proxy
				_, status = skopeoConnect(t, proxy, addr)
			})
			_, err := p.BuildImport("app1", buf)
			require.NoError(t, err)
		})
		require.Equal(t, "200 OK", status)
		finished(t, used)
	})

	t.Run("export", func(t *testing.T) {
		var used, status string
		testBuildExport(t, nil, func(p *k8s.Provider, _ func() [][]string) {
			stubSkopeo(t, func(proxy string) {
				used = proxy
				_, status = skopeoConnect(t, proxy, addr)
			})
			require.NoError(t, p.BuildExport("app1", "build1", io.Discard))
		})
		require.Equal(t, "200 OK", status)
		finished(t, used)
	})

	// the request is over when skopeo runs
	t.Run("import-image", func(t *testing.T) {
		var used, status string
		testProvider(t, func(p *k8s.Provider) {
			kk, ok := p.Cluster.(*fake.Clientset)
			require.True(t, ok)
			require.NoError(t, appCreate(kk, "rack1-t1", "app1"))
			spec, err := buildFixture("basic")
			require.NoError(t, err)
			_, err = p.Convox.ConvoxV1().Builds("rack1-t1-app1").Create(&ca.Build{
				ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
				Spec:       *spec,
			})
			require.NoError(t, err)

			answered := make(chan struct{})
			stubSkopeo(t, func(proxy string) {
				<-answered
				used = proxy
				_, status = skopeoConnect(t, proxy, addr)
			})

			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), structs.ConvoxTIDCtxKey, "t1"))
			defer cancel()
			tp, ok := p.WithContext(ctx).(*k8s.Provider)
			require.True(t, ok)
			require.NoError(t, tp.BuildImportImage("app1", "build1", "example/image:1", structs.BuildImportImageOptions{}))
			cancel()
			close(answered)

			waitForBuildStatus(t, tp, "app1", "build1", "complete")
		})
		require.Contains(t, status, validator.ErrBlockedAddress.Error())
		finished(t, used)
	})
}
