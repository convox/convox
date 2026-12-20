package structs

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemRouterServingEnvoyGateway(t *testing.T) {
	r := func(pairs ...string) *SystemRouter {
		sr := &SystemRouter{Type: "envoy-gateway"}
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
		{&SystemRouter{Type: "envoy-gateway"}, false},
		{r("public", "envoy-gateway"), true},
		{r("public", "envoy-gateway", "internal", "envoy-gateway"), true},
		{r("public", "envoy-gateway", "internal", "nginx"), false},
		{r("public", "mixed"), false},
		{r("public", "nginx"), false},
	}

	for i, tt := range tests {
		assert.Equalf(t, tt.want, tt.r.ServingEnvoyGateway(), "row %d", i)
	}
}

func TestSystemRouterJSON(t *testing.T) {
	data, err := json.Marshal(System{Name: "x"})
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"router"`)

	data, err = json.Marshal(SystemRouter{
		Type:      "envoy-gateway",
		Migration: "auto",
		Gateways:  []SystemRouterGateway{{Name: "public", Serving: "nginx", RoutesReady: 41, RoutesTotal: 43, Blocked: 2}},
		Blocked:   []string{"rack: x"},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"envoy-gateway","migration":"auto","gateways":[{"name":"public","serving":"nginx","routes-ready":41,"routes-total":43,"blocked":2}],"blocked":["rack: x"]}`, string(data))
}

func TestEnvoyCiphers(t *testing.T) {
	tests := []struct {
		in          string
		supported   []string
		unsupported []string
	}{
		{"", nil, nil},
		{"null", nil, nil},
		{
			"ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES256-GCM-SHA384",
			[]string{"ECDHE-RSA-AES128-GCM-SHA256", "ECDHE-ECDSA-AES256-GCM-SHA384"},
			nil,
		},
		{
			"ECDHE-RSA-AES128-GCM-SHA256: DHE-RSA-AES256-GCM-SHA384 :CAMELLIA128-SHA",
			[]string{"ECDHE-RSA-AES128-GCM-SHA256"},
			[]string{"DHE-RSA-AES256-GCM-SHA384", "CAMELLIA128-SHA"},
		},
		{
			"AES256-SHA:AES256-SHA:DHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES128-GCM-SHA256",
			[]string{"AES256-SHA"},
			[]string{"DHE-RSA-AES128-GCM-SHA256"},
		},
	}

	for _, tt := range tests {
		supported, unsupported := EnvoyCiphers(tt.in)
		assert.Equalf(t, tt.supported, supported, "%q supported", tt.in)
		assert.Equalf(t, tt.unsupported, unsupported, "%q unsupported", tt.in)
	}

	allowed := []string{
		"ECDHE-ECDSA-AES128-GCM-SHA256",
		"ECDHE-RSA-AES128-GCM-SHA256",
		"ECDHE-ECDSA-AES256-GCM-SHA384",
		"ECDHE-RSA-AES256-GCM-SHA384",
		"ECDHE-ECDSA-CHACHA20-POLY1305",
		"ECDHE-RSA-CHACHA20-POLY1305",
		"ECDHE-ECDSA-AES128-SHA",
		"ECDHE-RSA-AES128-SHA",
		"AES128-GCM-SHA256",
		"AES128-SHA",
		"ECDHE-ECDSA-AES256-SHA",
		"ECDHE-RSA-AES256-SHA",
		"AES256-GCM-SHA384",
		"AES256-SHA",
	}
	require.Len(t, allowed, 14)

	for _, name := range allowed {
		supported, unsupported := EnvoyCiphers(name)
		assert.Equalf(t, []string{name}, supported, name)
		assert.Nilf(t, unsupported, name)
	}
}
