package build

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteSourcePolicy(t *testing.T) {
	file, err := writeSourcePolicy("registry.example.org/app1")
	require.NoError(t, err)
	defer os.Remove(file)

	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, `{"rules":[`+
		`{"action":"DENY","selector":{"identifier":"(?i)^docker-image(\\+blob)?://registry\\.example\\.org(:443)?/","match_type":"REGEX"}},`+
		`{"action":"ALLOW","selector":{"identifier":"(?i)^docker-image(\\+blob)?://registry\\.example\\.org(:443)?/app1([:@]|$)","match_type":"REGEX"}}`+
		`]}`, string(data))

	var policy struct{ Rules []policyRule }
	require.NoError(t, json.Unmarshal(data, &policy))

	for source, want := range map[string]string{
		"docker-image://registry.example.org/app1:web.B1":          "ALLOW",
		"docker-image+blob://registry.example.org/app1@sha256:abc": "ALLOW",
		"docker-image://registry.example.org/app2:web.B1":          "DENY",
		"docker-image+blob://registry.example.org/app2@sha256:abc": "DENY",
		"docker-image://REGISTRY.example.org:443/app2:web.B1":      "DENY",
		"docker-image://docker.io/library/alpine:latest":           "",
		"https://registry.example.org/app2":                        "",
	} {
		got := ""
		for _, r := range policy.Rules {
			if regexp.MustCompile(r.Selector.Identifier).MatchString(source) {
				got = r.Action
			}
		}
		require.Equal(t, want, got, source)
	}
}

func TestBuildEnvsAuthRegistryScope(t *testing.T) {
	const (
		cache = `"123456789012.dkr.ecr.us-east-1.amazonaws.com":{"Username":"AWS","Password":"p","Rack":true}`
		push  = `"registry.test.com/app1":{"Username":"AWS","Password":"p","Rack":true}`
		user  = `"z.example.org":{"Username":"u","Password":"p"}`
	)

	for _, tt := range []struct {
		name     string
		provider string
		scope    string
		want     string
	}{
		{"aws app", "aws", "app", "{" + user + "}"},
		{"aws unset", "aws", "", "{" + cache + "," + push + "," + user + "}"},
		{"gcp app", "gcp", "app", "{" + user + "}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BUILD_AUTH", "{"+cache+","+push+","+user+"}")
			t.Setenv("BUILD_REGISTRY_SCOPE", tt.scope)
			t.Setenv("CONVOX_TID", "")
			t.Setenv("PROVIDER", tt.provider)

			bb := &Build{Options: Options{BuildArgs: []string{"BUILD_AUTH"}, Push: "registry.test.com/app1"}, writer: io.Discard}

			env, err := bb.buildEnvs()
			require.NoError(t, err)
			require.Equal(t, map[string]string{"BUILD_AUTH": tt.want}, env)
		})
	}
}
