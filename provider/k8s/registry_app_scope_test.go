package k8s

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdapi"
	"github.com/stretchr/testify/require"
)

func TestRegistryAppScope(t *testing.T) {
	const (
		ecr   = "rack1/"
		gcp   = "project1/rack1/"
		plain = ""
	)

	tests := []struct {
		prefix string
		path   string
		ok     bool
	}{
		{ecr, "", true},
		{ecr, "rack1/a/blobs/uploads/", true},
		{ecr, "rack1/a/blobs/uploads/123-abc", true},
		{ecr, "rack1/a/blobs/sha256:abc", true},
		{ecr, "rack1/a/manifests/web.B1", true},
		{ecr, "rack1/a/tags/list", true},
		{ecr, "rack1/a/referrers/sha256:abc", true},
		{gcp, "project1/rack1/a/manifests/web.B1", true},
		{gcp, "project1/rack1/pkg/blobs/uploads/abc123", true},
		{gcp, "project1/rack1/pkg/blobs/uploads/artifacts-uploads/abc123", true},
		{plain, "a/blobs/uploads/", true},

		{ecr, "rack1/b/manifests/web.B1", false},
		{ecr, "rack1/b/tags/list", false},
		{ecr, "rack1/ab/manifests/web.B1", false},
		{ecr, "rack1/a", false},
		{ecr, "rack1/a/b/manifests/1", false},
		{ecr, "a/manifests/web.B1", false},
		{ecr, "_catalog", false},
		{ecr, "rack1/a/../b/manifests/web.B1", false},
		{ecr, "rack1/a/blobs/../../b/manifests/web.B1", false},
		{ecr, "rack1/a/./manifests/web.B1", false},
		{ecr, "rack1/a//manifests/web.B1", false},
		{ecr, "/rack1/a/manifests/web.B1", false},
		{gcp, "project1/rack1/pkg/manifests/1", false},
		{gcp, "project1/rack1/pkg/blobs/uploads/../../../b/manifests/1", false},
		{plain, "b/tags/list", false},
		{plain, "_catalog", false},
	}

	for _, tt := range tests {
		t.Run(tt.prefix+" "+tt.path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v2/", nil)
			r.URL.Path += tt.path

			err := registryAppScope(r, tt.prefix, tt.path, "a")
			if tt.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestRegistryProxyScope(t *testing.T) {
	const mount = "/v2/project1/rack1/app1/blobs/uploads/?from=project1%2Frack1%2Fapp2&mount=sha256%3Aabc&x=1"

	var upstream *http.Request

	ar := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream = r
		w.WriteHeader(http.StatusAccepted)
	}))
	defer ar.Close()

	p, kk, _ := minimalProvider(t)
	p.Engine = artifactRegistryEngine{TestEngine: &mock.TestEngine{}, host: strings.TrimPrefix(ar.URL, "https://")}
	createAppNamespace(t, kk, "rack1", "app1")

	tests := []struct {
		name  string
		scope string
		path  string
		want  string
		form  bool
	}{
		{"rack scope keeps the mount", structs.ConvoxScopeRegistry, mount, mount, true},
		{"no scope keeps the mount", "", mount, mount, true},
		{"app scope drops the mount", "registry:app1", mount, "/v2/project1/rack1/app1/blobs/uploads/?x=1", false},
		{"app scope keeps upload state", "registry:app1", "/v2/project1/rack1/app1/blobs/uploads/abc?_state=a%2Bb%3D&digest=sha256%3Aabc",
			"/v2/project1/rack1/app1/blobs/uploads/abc?_state=a%2Bb%3D&digest=sha256%3Aabc", false},
		{"app scope on another app", "registry:app2", mount, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream = nil

			r := httptest.NewRequest(http.MethodPost, tt.path, nil)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

			w := httptest.NewRecorder()
			c := stdapi.NewContext(w, r)
			c.SetVar("path", strings.TrimPrefix(r.URL.Path, "/v2/"))
			if tt.scope != "" {
				c.Set(structs.ConvoxJwtScopeParam, tt.scope)
			}

			err := p.RegistryProxy(c)
			if tt.want == "" {
				require.ErrorContains(t, err, "this token is limited to the repository of app app2")
				require.Nil(t, upstream)
				return
			}

			require.NoError(t, err)
			require.Equal(t, http.StatusAccepted, w.Code)
			require.Equal(t, tt.want, upstream.URL.RequestURI())
			require.Equal(t, tt.form, upstream.Header.Get("Content-Type") == "application/x-www-form-urlencoded")
		})
	}
}
