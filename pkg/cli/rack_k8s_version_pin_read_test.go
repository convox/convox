package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/convox/convox/sdk"
	"github.com/stretchr/testify/require"
)

func TestRunningK8sVersionRequest(t *testing.T) {
	var paths []string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)

		if r.Header.Get("Content-Type") == "application/octet-stream" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"415: Unsupported Media Type","reason":"UnsupportedMediaType","details":{},"code":415}`)
			return
		}

		fmt.Fprint(w, `{"major":"1","minor":"36","gitVersion":"v1.36.5","platform":"linux/amd64"}`)
	}))
	defer ts.Close()

	cl, err := sdk.New(ts.URL)
	require.NoError(t, err)

	v := runningK8sVersion(cl)
	require.Equal(t, []string{"GET /kubernetes/version"}, paths)
	require.NotNil(t, v)
	require.Equal(t, "1.36.5", v.String())
}
