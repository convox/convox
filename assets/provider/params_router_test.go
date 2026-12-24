package provider_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParamsYAML_RouterGateway(t *testing.T) {
	routerTypes := map[string][]string{
		"aws":   {"nginx", "contour", "envoy-gateway"},
		"gcp":   {"nginx", "envoy-gateway"},
		"azure": {"nginx", "envoy-gateway"},
	}

	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			allowed, offered := routerTypes[provider]
			want := map[string]struct {
				def     string
				allowed []string
			}{
				"router_type":      {"nginx", allowed},
				"router_migration": {"auto", []string{"auto", "hold", "force", "complete"}},
			}

			found := map[string]bool{}

			for _, g := range loadParams(t, provider).Groups {
				for _, p := range g.Params {
					w, ok := want[p.Name]
					if !ok {
						continue
					}
					found[p.Name] = true
					if !offered {
						continue
					}

					assert.Equalf(t, "Networking", g.Name, "%s group", p.Name)
					assert.Equalf(t, "string", p.Type, "%s type", p.Name)
					assert.Equalf(t, w.def, p.Default, "%s default", p.Name)
					assert.Equalf(t, w.allowed, p.AllowedValues, "%s allowedValues", p.Name)
				}
			}

			for name := range want {
				assert.Equalf(t, offered, found[name], "%s offered", name)
			}
		})
	}
}
