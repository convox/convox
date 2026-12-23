package validator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const dialTimeout = 30 * time.Second

type allowKey struct{}

type schemeKey struct{}

// AllowFunc reports whether a request with the given scheme may connect to a name whose resolved addresses include a blocked one.
type AllowFunc func(scheme string, ips []net.IP) bool

func WithAllow(ctx context.Context, allow AllowFunc) context.Context {
	return context.WithValue(ctx, allowKey{}, allow)
}

// Transport is an http.RoundTripper that applies the SSRF guard to every connection it opens and uses no proxy.
type Transport struct {
	resolve    ResolveFunc
	direct     *http.Transport
	redirected *http.Transport
}

func NewTransport(resolve ResolveFunc) *Transport {
	if resolve == nil {
		resolve = net.LookupIP
	}
	t := &Transport{resolve: resolve}
	t.direct = newHTTPTransport(t.dialer(true))
	t.redirected = newHTTPTransport(t.dialer(false))
	return t
}

func newHTTPTransport(dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	return &http.Transport{
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// RoundTrip limits a request that a redirect moved to another host to public addresses.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.direct
	if movedHost(req) {
		base = t.redirected
	}
	return base.RoundTrip(req.WithContext(context.WithValue(req.Context(), schemeKey{}, req.URL.Scheme)))
}

func movedHost(req *http.Request) bool {
	for r := req; r.Response != nil && r.Response.Request != nil; r = r.Response.Request {
		from, to := r.Response.Request.URL.Hostname(), r.URL.Hostname()
		if !strings.EqualFold(from, to) && (!inClusterName(from) || !inClusterName(to)) {
			return true
		}
	}
	return false
}

func (t *Transport) dialer(internal bool) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}

		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()

		var allow func([]net.IP) bool
		if internal {
			allow = hostAllow(ctx, host)
		}

		ips, refused, err := hostAddrs(host, t.resolve, allow)
		switch {
		case errors.Is(err, errNonRoutable):
			return nil, refusal(host, refused)
		case err != nil:
			return nil, &net.OpError{Op: "dial", Net: network, Err: err}
		}

		d := net.Dialer{KeepAlive: 30 * time.Second}
		for i, ip := range ips {
			deadline, _ := ctx.Deadline()
			actx, acancel := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(ips)-i))
			conn, derr := d.DialContext(actx, network, net.JoinHostPort(ip.String(), port))
			acancel()
			if derr == nil {
				return conn, nil
			}
			if err == nil {
				err = derr
			}
		}
		return nil, err
	}
}

func hostAllow(ctx context.Context, host string) func([]net.IP) bool {
	if inClusterName(host) {
		return func([]net.IP) bool { return true }
	}
	fn, _ := ctx.Value(allowKey{}).(AllowFunc)
	if fn == nil {
		return nil
	}
	scheme, _ := ctx.Value(schemeKey{}).(string)
	return func(ips []net.IP) bool { return fn(scheme, ips) }
}

func refusal(host string, ip net.IP) error {
	if ip == nil || ip.String() == host {
		return fmt.Errorf("address not allowed: %s", host)
	}
	return fmt.Errorf("address not allowed: %s (%s)", host, ip)
}
