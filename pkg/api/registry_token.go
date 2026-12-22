package api

import (
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/convox/convox/pkg/jwt"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdapi"
)

const registryTokenHours = 24

func (s *Server) repositoryWithToken(c *stdapi.Context, repository string) (string, error) {
	if s.JwtMngr == nil {
		return "", fmt.Errorf("registry token unavailable")
	}

	u, err := url.Parse(repository)
	if err != nil {
		return "", err
	}

	user, _ := c.Get(structs.ConvoxJwtUserParam).(string)

	scope := structs.ConvoxScopeRegistry
	if os.Getenv("BUILD_REGISTRY_SCOPE") == "app" {
		scope = structs.ConvoxScopeRegistryApp + c.Var("app")
	}

	tk, err := s.JwtMngr.ScopedToken(user, scope, registryTokenHours*time.Hour)
	if err != nil {
		return "", err
	}

	u.User = url.UserPassword("jwt", tk)

	e := auditEntry(c)
	e.Minted, e.Granted, e.Hours = jwt.Fingerprint(tk), scope, registryTokenHours

	return u.String(), nil
}
