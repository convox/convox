package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	cjwt "github.com/convox/convox/pkg/jwt"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestScopedTokenLimitedToRegistryProxy(t *testing.T) {
	testAuditServer(t, func(as *auditServer) {
		registry, err := as.jm.ScopedToken("user1", structs.ConvoxScopeRegistry, time.Hour)
		require.NoError(t, err)
		other, err := as.jm.ScopedToken("user1", "other", time.Hour)
		require.NoError(t, err)

		as.p.On("RegistryProxy", mock.Anything).Return(nil).Twice()
		as.p.On("AppList").Return(structs.Apps{}, nil).Once()

		cases := []struct {
			name   string
			token  string
			method string
			path   string
			status int
		}{
			{"registry ping", registry, http.MethodGet, "/v2/", http.StatusOK},
			{"registry push", registry, http.MethodPut, "/v2/rack1/app1/manifests/web.B1", http.StatusOK},
			{"registry token on a read route", registry, http.MethodGet, "/apps", http.StatusForbidden},
			{"registry token on a write route", registry, http.MethodPost, "/apps/app1/builds", http.StatusForbidden},
			{"registry token minting a token", registry, http.MethodPost, "/system/jwt/token", http.StatusForbidden},
			{"unknown scope on the registry", other, http.MethodGet, "/v2/", http.StatusForbidden},
			{"unscoped write token", as.token(t, "write"), http.MethodGet, "/apps", http.StatusOK},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				status, _ := as.do(t, tc.method, tc.path, map[string]string{"Authorization": basicAuth("jwt", tc.token)}, nil)
				require.Equal(t, tc.status, status)
			})
		}
	})
}

func TestBuildCreateExternalRepositoryToken(t *testing.T) {
	cases := []struct {
		name  string
		auth  func(*auditServer) string
		actor string
	}{
		{"password", func(*auditServer) string { return basicAuth("convox", auditPassword) }, "rack-password"},
		{"token", func(as *auditServer) string { return basicAuth("jwt", as.token(t, "write")) }, "system-write"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testAuditServer(t, func(as *auditServer) {
				opts := structs.BuildCreateOptions{External: options.Bool(true)}
				as.p.On("BuildCreate", "app1", "", opts).Return(&structs.Build{Id: "B1", Repository: "https://api.rack.example.org/rack1/app1"}, nil)

				status, body := as.do(t, http.MethodPost, "/apps/app1/builds", map[string]string{
					"Authorization": tc.auth(as),
					"Content-Type":  "application/x-www-form-urlencoded",
				}, strings.NewReader("external=true"))
				require.Equal(t, http.StatusOK, status, string(body))

				var b structs.Build
				require.NoError(t, json.Unmarshal(body, &b))

				u, err := url.Parse(b.Repository)
				require.NoError(t, err)
				require.Equal(t, "api.rack.example.org", u.Host)
				require.Equal(t, "/rack1/app1", u.Path)
				require.Equal(t, "jwt", u.User.Username())
				require.NotContains(t, b.Repository, auditPassword)

				tk, ok := u.User.Password()
				require.True(t, ok)

				data, err := as.jm.Verify(tk)
				require.NoError(t, err)
				require.Equal(t, structs.ConvoxScopeRegistry, data.Scope)
				require.Equal(t, structs.ConvoxRoleReadWrite, data.Role)
				require.Equal(t, tc.actor, data.User)
				require.WithinDuration(t, time.Now().Add(24*time.Hour), data.ExpiresAt, time.Minute)

				es := as.out.waitRecords(t, 1)
				e := es[len(es)-1]
				require.Equal(t, "BuildCreate", e.Op)
				require.Equal(t, cjwt.Fingerprint(tk), e.Minted)
				require.Equal(t, "registry", e.Granted)
				require.Equal(t, 24, e.Hours)
			})
		})
	}
}

func TestBuildCreateWithoutRepositoryMintsNothing(t *testing.T) {
	testAuditServer(t, func(as *auditServer) {
		as.p.On("BuildCreate", "app1", "", structs.BuildCreateOptions{}).Return(&structs.Build{Id: "B1"}, nil)

		status, body := as.do(t, http.MethodPost, "/apps/app1/builds", map[string]string{"Authorization": basicAuth("convox", auditPassword)}, nil)
		require.Equal(t, http.StatusOK, status, string(body))

		var b structs.Build
		require.NoError(t, json.Unmarshal(body, &b))
		require.Equal(t, "", b.Repository)

		es := as.out.waitRecords(t, 1)
		require.Equal(t, "", es[len(es)-1].Minted)
	})
}
