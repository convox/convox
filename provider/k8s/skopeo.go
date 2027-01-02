package k8s

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/validator"
	"github.com/pkg/errors"
)

// skopeoExec wraps the skopeo binary; overridden in tests.
var skopeoExec = func(ctx context.Context, proxy string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "skopeo", args...)
	cmd.Env = append(os.Environ(), "HTTPS_PROXY="+proxy, "HTTP_PROXY="+proxy, "NO_PROXY=", "no_proxy=")
	return cmd.CombinedOutput()
}

// skopeo runs the binary behind a proxy that checks the address of each connection, redirects and token requests included.
func (p *Provider) skopeo(ctx context.Context, repo string, args ...string) ([]byte, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.WithStack(err)
	}
	defer ln.Close()

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return pctx },
		Handler:           p.skopeoProxy(repo),
		ReadHeaderTimeout: 10 * time.Second,
	}
	defer srv.Close()

	go func() { _ = srv.Serve(ln) }()

	return skopeoExec(ctx, "http://"+ln.Addr().String(), args...)
}

type dialControl func(network, address string, c syscall.RawConn) error

func (p *Provider) skopeoProxy(repo string) http.Handler {
	registry, _, _ := strings.Cut(repo, "/")
	tenant := p.ContextTID() != "" || p.FeatureGates[options.FeatureGateTid]

	connect, plain := dialControl(validator.DenyLocal), dialControl(validator.DenyLocal)
	if tenant {
		connect = validator.DenyBlocked
	}
	if tenant || p.NetworkPolicyEnabled {
		plain = validator.DenyBlocked
	}

	forward := &httputil.ReverseProxy{
		ErrorHandler: skopeoProxyError,
		Rewrite:      func(r *httputil.ProxyRequest) { r.Out.URL.RawQuery = r.In.URL.RawQuery },
		Transport:    &http.Transport{DialContext: skopeoDialer(plain).DialContext, DisableCompression: true, DisableKeepAlives: true},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodConnect:
			forward.ServeHTTP(w, r)
		case r.Host == registry+":443":
			skopeoTunnel(w, r, validator.DenyLocal)
		default:
			skopeoTunnel(w, r, connect)
		}
	})
}

func skopeoDialer(control dialControl) *net.Dialer {
	return &net.Dialer{Timeout: 30 * time.Second, Control: control}
}

func skopeoTunnel(w http.ResponseWriter, r *http.Request, control dialControl) {
	up, err := skopeoDialer(control).DialContext(r.Context(), "tcp", r.Host)
	if err != nil {
		skopeoProxyError(w, r, err)
		return
	}
	defer up.Close()

	cn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer cn.Close()

	// the server does not close a hijacked connection
	defer context.AfterFunc(r.Context(), func() {
		cn.Close()
		up.Close()
	})()

	if _, err := io.WriteString(cn, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
		return
	}

	go func() {
		_, _ = io.Copy(up, cn)
		up.Close()
	}()

	_, _ = io.Copy(cn, up)
}

// skopeoProxyError puts the error in the status line, which skopeo prints.
func skopeoProxyError(w http.ResponseWriter, _ *http.Request, err error) {
	cn, _, herr := http.NewResponseController(w).Hijack()
	if herr != nil {
		return
	}
	defer cn.Close()

	_, _ = fmt.Fprintf(cn, "HTTP/1.1 502 %s\r\n\r\n", err)
}
