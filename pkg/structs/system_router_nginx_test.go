package structs

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSystemRouterServingNginx(t *testing.T) {
	r := func(pairs ...string) *SystemRouter {
		sr := &SystemRouter{Type: "nginx"}
		for i := 0; i+1 < len(pairs); i += 2 {
			sr.Gateways = append(sr.Gateways, SystemRouterGateway{Name: pairs[i], Serving: pairs[i+1]})
		}
		return sr
	}

	tests := []struct {
		r    *SystemRouter
		want bool
	}{
		{nil, false},
		{&SystemRouter{Type: "nginx"}, false},
		{r("public", "nginx"), true},
		{r("public", "nginx", "internal", "nginx"), true},
		{r("public", "nginx", "internal", "envoy-gateway"), false},
		{r("public", "envoy-gateway"), false},
		{r("public", "mixed"), false},
		{r("public", "unknown"), false},
	}

	for i, tt := range tests {
		assert.Equalf(t, tt.want, tt.r.ServingNginx(), "row %d", i)
	}
}
