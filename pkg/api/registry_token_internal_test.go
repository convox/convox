package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/convox/stdapi"
	"github.com/stretchr/testify/require"
)

func TestRepositoryWithTokenNeedsJwtManager(t *testing.T) {
	c := stdapi.NewContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "http://example.com/apps/app1/builds", nil))

	_, err := (&Server{}).repositoryWithToken(c, "https://api.rack.example.org/rack1/app1")
	require.Error(t, err)
}
