package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
	ae "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
)

func TestRouterLacksSubsFilterAbsent(t *testing.T) {
	m := &manifest.Manifest{Services: manifest.Services{
		snippetService("web", "nginx.ingress.kubernetes.io/configuration-snippet", "subs_filter a b;"),
	}}

	t.Run("no deployment on aws", func(t *testing.T) {
		p, _ := snippetProvider(t)
		p.Provider = "aws"

		require.True(t, p.routerLacksSubsFilter())
		require.ErrorContains(t, p.validateRouterSnippets(m), subsFilterRefusal)
	})

	t.Run("no deployment on local", func(t *testing.T) {
		p, _ := snippetProvider(t)
		p.Provider = "local"

		require.False(t, p.routerLacksSubsFilter())
		require.NoError(t, p.validateRouterSnippets(m))
	})

	t.Run("forbidden", func(t *testing.T) {
		p, kk := snippetProvider(t)
		p.Provider = "aws"
		kk.PrependReactor("get", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, ae.NewForbidden(schema.GroupResource{Group: "apps", Resource: "deployments"}, "ingress-nginx", nil)
		})

		require.False(t, p.routerLacksSubsFilter())
		require.NoError(t, p.validateRouterSnippets(m))
	})
}
