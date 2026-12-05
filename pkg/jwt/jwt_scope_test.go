package jwt_test

import (
	"testing"
	"time"

	"github.com/convox/convox/pkg/jwt"
	"github.com/convox/convox/pkg/structs"
	golangjwt "github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/require"
)

func TestScopedToken(t *testing.T) {
	jm := jwt.NewJwtManager("TEST")

	tk, err := jm.ScopedToken("user1", structs.ConvoxScopeRegistry, time.Hour)
	require.NoError(t, err)

	data, err := jm.Verify(tk)
	require.NoError(t, err)
	require.Equal(t, "user1", data.User)
	require.Equal(t, structs.ConvoxRoleReadWrite, data.Role)
	require.Equal(t, structs.ConvoxScopeRegistry, data.Scope)
	require.WithinDuration(t, time.Now().Add(time.Hour), data.ExpiresAt, time.Minute)
}

func TestScopedTokenRequiresScope(t *testing.T) {
	_, err := jwt.NewJwtManager("TEST").ScopedToken("user1", "", time.Hour)
	require.Error(t, err)
}

func TestVerifyUnscopedTokens(t *testing.T) {
	jm := jwt.NewJwtManager("TEST")

	for name, mint := range map[string]func(time.Duration) (string, error){
		"read":  jm.ReadToken,
		"write": jm.WriteToken,
		"admin": jm.AdminToken,
	} {
		t.Run(name, func(t *testing.T) {
			tk, err := mint(time.Hour)
			require.NoError(t, err)

			data, err := jm.Verify(tk)
			require.NoError(t, err)
			require.Equal(t, "", data.Scope)
		})
	}
}

func TestVerifyRejectsMalformedScope(t *testing.T) {
	jm := jwt.NewJwtManager("TEST")

	for name, scope := range map[string]interface{}{
		"number": 1,
		"list":   []string{"registry"},
		"empty":  "",
	} {
		t.Run(name, func(t *testing.T) {
			tk, err := golangjwt.NewWithClaims(golangjwt.SigningMethodHS256, golangjwt.MapClaims{
				"user":      "user1",
				"role":      structs.ConvoxRoleReadWrite,
				"scope":     scope,
				"expiresAt": time.Now().Add(time.Hour).Unix(),
			}).SignedString([]byte("TEST"))
			require.NoError(t, err)

			_, err = jm.Verify(tk)
			require.Error(t, err)
		})
	}
}
