package build

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildEnvs(t *testing.T) {
	tests := []struct {
		Name string
		Tid  string
		Env  map[string]string
	}{
		{Name: "SingleTenant", Tid: "", Env: map[string]string{"BUILD_APP": "app1", "BUILD_AUTH": "{}", "BUILD_PUSH": "registry.test.com", "FOO": "bar"}},
		{Name: "Tenant", Tid: "t1", Env: map[string]string{"BUILD_APP": "app1", "FOO": "bar"}},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Setenv("BUILD_APP", "app1")
			t.Setenv("BUILD_AUTH", "{}")
			t.Setenv("BUILD_PUSH", "registry.test.com")
			t.Setenv("RACK_URL", "https://api.rack1.svc.cluster.local:5443")
			t.Setenv("CONVOX_TID", test.Tid)
			t.Setenv("PROVIDER", "aws")

			out := &bytes.Buffer{}
			bb := &Build{Options: Options{BuildArgs: []string{"RACK_URL", "BUILD_APP", "BUILD_AUTH", "BUILD_PUSH", "FOO=bar"}}, writer: out}

			env, err := bb.buildEnvs()
			require.NoError(t, err)
			require.Equal(t, test.Env, env)
			require.Equal(t, "Skipping build argument RACK_URL: pass RACK_URL=<url> to set it\n", out.String())
		})
	}
}

func TestBuildEnvsExplicitRackUrl(t *testing.T) {
	t.Setenv("RACK_URL", "https://api.rack1.svc.cluster.local:5443")
	t.Setenv("CONVOX_TID", "")

	out := &bytes.Buffer{}
	bb := &Build{Options: Options{BuildArgs: []string{"RACK_URL=https://rack.example.org"}}, writer: out}

	env, err := bb.buildEnvs()
	require.NoError(t, err)
	require.Equal(t, map[string]string{"RACK_URL": "https://rack.example.org"}, env)
	require.Empty(t, out.String())
}

func TestBuildEnvsAuth(t *testing.T) {
	const (
		first = `"a.example.org":{"Username":"u\u003c\u0026\u003e","Password":"p$1"}`
		rack  = `"registry.test.com/app1":{"Username":"rack","Password":"p"}`
		last  = `"z.example.org":{"Username":"u","Password":"p"}`
	)

	all := "{" + first + "," + rack + "," + last + "}"
	kept := "{" + first + "," + last + "}"

	require.True(t, json.Valid([]byte(all)))

	tests := []struct {
		Name     string
		Provider string
		Auth     string
		Want     string
	}{
		{Name: "aws", Provider: "aws", Auth: all, Want: all},
		{Name: "gcp", Provider: "gcp", Auth: all, Want: kept},
		{Name: "azure", Provider: "azure", Auth: all, Want: kept},
		{Name: "unset", Provider: "", Auth: all, Want: kept},
		{Name: "invalid", Provider: "gcp", Auth: "not json", Want: "{}"},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Setenv("BUILD_AUTH", test.Auth)
			t.Setenv("CONVOX_TID", "")
			t.Setenv("PROVIDER", test.Provider)

			bb := &Build{Options: Options{BuildArgs: []string{"BUILD_AUTH"}, Push: "registry.test.com/app1"}, writer: io.Discard}

			env, err := bb.buildEnvs()
			require.NoError(t, err)
			require.Equal(t, map[string]string{"BUILD_AUTH": test.Want}, env)
		})
	}
}
