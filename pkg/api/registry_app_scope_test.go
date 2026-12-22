package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestBuildCreateExternalRepositoryTokenAppScope(t *testing.T) {
	for env, want := range map[string]string{"": "registry", "rack": "registry", "app": "registry:app1"} {
		t.Run("scope "+env, func(t *testing.T) {
			t.Setenv("BUILD_REGISTRY_SCOPE", env)

			testAuditServer(t, func(as *auditServer) {
				opts := structs.BuildCreateOptions{External: options.Bool(true)}
				as.p.On("BuildCreate", "app1", "", opts).Return(&structs.Build{Id: "B1", Repository: "https://api.rack.example.org/rack1/app1"}, nil)

				status, body := as.do(t, http.MethodPost, "/apps/app1/builds", map[string]string{
					"Authorization": basicAuth("convox", auditPassword),
					"Content-Type":  "application/x-www-form-urlencoded",
				}, strings.NewReader("external=true"))
				require.Equal(t, http.StatusOK, status, string(body))

				var b structs.Build
				require.NoError(t, json.Unmarshal(body, &b))
				u, err := url.Parse(b.Repository)
				require.NoError(t, err)
				tk, ok := u.User.Password()
				require.True(t, ok)

				data, err := as.jm.Verify(tk)
				require.NoError(t, err)
				require.Equal(t, want, data.Scope)

				es := as.out.waitRecords(t, 1)
				require.Equal(t, want, es[len(es)-1].Granted)
			})
		})
	}
}

func TestAppScopedTokenLimitedToRegistryProxy(t *testing.T) {
	testAuditServer(t, func(as *auditServer) {
		scoped, err := as.jm.ScopedToken("user1", structs.ConvoxScopeRegistryApp+"app1", time.Hour)
		require.NoError(t, err)

		as.p.On("RegistryProxy", mock.Anything).Return(nil).Once()

		for path, want := range map[string]int{
			"/v2/rack1/app1/manifests/web.B1": http.StatusOK,
			"/apps":                           http.StatusForbidden,
			"/apps/app1":                      http.StatusForbidden,
		} {
			status, _ := as.do(t, http.MethodGet, path, map[string]string{"Authorization": basicAuth("jwt", scoped)}, nil)
			require.Equal(t, want, status, path)
		}
	})
}
