package k8s

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func brokenApiProxy(t *testing.T, dial func(context.Context, string, string) (net.Conn, error)) *httptest.Server {
	t.Helper()

	upstream := httptest.NewServer(http.NotFoundHandler())
	upstream.Close()

	p := testProxyProvider("rackpassword")
	p.Config = &rest.Config{Host: upstream.URL, Dial: dial}

	ap, err := p.apiProxy()
	require.NoError(t, err)

	s := httptest.NewServer(ap.handler)
	t.Cleanup(s.Close)

	return s
}

func TestApiProxyUpstreamFailure(t *testing.T) {
	timeout := func(context.Context, string, string) (net.Conn, error) {
		return nil, os.ErrDeadlineExceeded
	}

	cases := []struct {
		name    string
		dial    func(context.Context, string, string) (net.Conn, error)
		method  string
		path    string
		upgrade string
		code    int
		reason  am.StatusReason
		cause   string
	}{
		{"read", nil, "GET", "api/v1/namespaces", "", http.StatusBadGateway, am.StatusReasonInternalError, "connection refused"},
		{"write", nil, "POST", "api/v1/namespaces", "", http.StatusBadGateway, am.StatusReasonInternalError, "connection refused"},
		{"exec", nil, "POST", "api/v1/namespaces/app/pods/web-1/exec", "SPDY/3.1", http.StatusBadGateway, am.StatusReasonInternalError, "connection refused"},
		{"timeout", timeout, "PATCH", "api/v1/namespaces/app", "", http.StatusGatewayTimeout, am.StatusReasonTimeout, "i/o timeout"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := brokenApiProxy(t, tc.dial)

			req, err := http.NewRequest(tc.method, s.URL+apiProxyPrefix+tc.path, http.NoBody)
			require.NoError(t, err)
			req.SetBasicAuth("convox", "rackpassword")
			if tc.upgrade != "" {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", tc.upgrade)
			}

			res, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()

			require.Equal(t, tc.code, res.StatusCode)
			require.Equal(t, "application/json", res.Header.Get("Content-Type"))
			require.Empty(t, res.Header.Get("Retry-After"))

			var status am.Status
			require.NoError(t, json.NewDecoder(res.Body).Decode(&status))
			require.Equal(t, am.TypeMeta{Kind: "Status", APIVersion: "v1"}, status.TypeMeta)
			require.Equal(t, am.StatusFailure, status.Status)
			require.Equal(t, tc.code, int(status.Code))
			require.Equal(t, tc.reason, status.Reason)
			require.Contains(t, status.Message, tc.cause)
		})
	}
}

func TestApiProxyUpstreamFailureFailsDelete(t *testing.T) {
	s := brokenApiProxy(t, nil)

	c, err := kubernetes.NewForConfig(&rest.Config{Host: s.URL + apiProxyPrefix, Username: "convox", Password: "rackpassword"})
	require.NoError(t, err)

	err = c.CoreV1().Namespaces().Delete(context.Background(), "app", am.DeleteOptions{})
	require.True(t, apierrors.IsInternalError(err), "%v", err)
	require.ErrorContains(t, err, "connection refused")
}
