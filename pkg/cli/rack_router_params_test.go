package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	routerDirectError   = "cannot change router_type from %s to %s directly.\n  Set router_type=nginx first: convox rack params set router_type=nginx"
	routerCompleteAlone = "router_migration=complete must be set on its own: convox rack params set router_migration=complete"
	routerRedeploy      = "requires redeploying all apps"
)

func TestRouterParamsKnown(t *testing.T) {
	for _, p := range []string{"aws", "gcp", "azure", "do", "metal"} {
		assert.True(t, providerKnownParams[p]["router_type"], p)
		assert.True(t, providerKnownParams[p]["router_migration"], p)
	}

	err := validateAndMutateParams(map[string]string{"router_migration": "auto"}, "local", map[string]string{}, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown parameter 'router_migration' for local provider")

	assert.True(t, paramGroups["ingress"]["router_type"])
	assert.True(t, paramGroups["ingress"]["router_migration"])
}

func TestRouterParamValues(t *testing.T) {
	for _, p := range []string{"aws", "gcp", "azure", "metal"} {
		params := map[string]string{"router_type": " Envoy-Gateway "}
		require.NoError(t, validateAndMutateParams(params, p, nil, false), p)
		assert.Equal(t, "envoy-gateway", params["router_type"], p)
	}

	err := validateAndMutateParams(map[string]string{"router_type": "contour"}, "gcp", nil, false)
	require.EqualError(t, err, "param 'router_type' must be 'nginx' or 'envoy-gateway'")

	err = validateAndMutateParams(map[string]string{"router_type": "istio"}, "aws", nil, false)
	require.EqualError(t, err, "param 'router_type' must be 'nginx', 'contour' or 'envoy-gateway'")

	params := map[string]string{"router_migration": "HOLD"}
	require.NoError(t, validateAndMutateParams(params, "aws", nil, false))
	assert.Equal(t, "hold", params["router_migration"])

	err = validateAndMutateParams(map[string]string{"router_migration": "later"}, "aws", nil, false)
	require.EqualError(t, err, "param 'router_migration' must be 'auto', 'hold', 'force' or 'complete'")
}

func TestRouterParamRules(t *testing.T) {
	for _, tt := range []struct {
		name    string
		params  map[string]string
		current map[string]string
		force   bool
		err     string
		want    map[string]string
		stderr  []string
		quiet   []string
	}{
		{
			name:    "contour to envoy-gateway",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_type": "contour"},
			err:     "cannot change router_type from contour to envoy-gateway directly.\n  Set router_type=nginx first: convox rack params set router_type=nginx",
		},
		{
			name:    "contour to envoy-gateway forced",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_type": "contour"},
			force:   true,
			err:     "cannot change router_type from contour to envoy-gateway directly.\n  Set router_type=nginx first: convox rack params set router_type=nginx",
		},
		{
			name:    "envoy-gateway to contour",
			params:  map[string]string{"router_type": "Contour"},
			current: map[string]string{"router_type": "envoy-gateway"},
			err:     "cannot change router_type from envoy-gateway to contour directly.\n  Set router_type=nginx first: convox rack params set router_type=nginx",
		},
		{
			name:    "envoy-gateway to contour forced",
			params:  map[string]string{"router_type": "contour"},
			current: map[string]string{"router_type": "envoy-gateway"},
			force:   true,
			err:     "cannot change router_type from envoy-gateway to contour directly.\n  Set router_type=nginx first: convox rack params set router_type=nginx",
		},
		{
			name:    "complete with another key",
			params:  map[string]string{"router_migration": "complete", "idle_timeout": "120"},
			current: map[string]string{"router_type": "envoy-gateway"},
			err:     routerCompleteAlone,
		},
		{
			name:    "complete with another key forced",
			params:  map[string]string{"router_migration": "Complete", "idle_timeout": "120"},
			current: map[string]string{"router_type": "envoy-gateway"},
			force:   true,
			err:     routerCompleteAlone,
		},
		{
			name:    "complete with a router_type change",
			params:  map[string]string{"router_migration": "complete", "router_type": "envoy-gateway"},
			current: map[string]string{},
			err:     routerCompleteAlone,
		},
		{
			name:    "complete alone",
			params:  map[string]string{"router_migration": "complete"},
			current: map[string]string{"router_type": "envoy-gateway"},
			want:    map[string]string{"router_migration": "complete"},
		},
		{
			name:    "complete reset on a move back",
			params:  map[string]string{"router_type": "nginx"},
			current: map[string]string{"router_type": "envoy-gateway", "router_migration": "complete"},
			want:    map[string]string{"router_type": "nginx", "router_migration": "auto"},
			stderr:  []string{"NOTICE: router_migration was complete, set to auto for this router_type change\n"},
			quiet:   []string{routerRedeploy},
		},
		{
			name:    "hold reset on a new migration",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_type": "nginx", "router_migration": " Hold "},
			want:    map[string]string{"router_type": "envoy-gateway", "router_migration": "auto"},
			stderr:  []string{"NOTICE: router_migration was hold, set to auto for this router_type change\n"},
		},
		{
			name:    "auto kept",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_migration": "auto"},
			want:    map[string]string{"router_type": "envoy-gateway"},
			quiet:   []string{"NOTICE", routerRedeploy},
		},
		{
			name:    "migration in the call is kept",
			params:  map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"},
			current: map[string]string{"router_migration": "force"},
			want:    map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"},
			quiet:   []string{"NOTICE"},
		},
		{
			name:    "same router_type keeps the stored migration",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_type": "envoy-gateway", "router_migration": "complete"},
			want:    map[string]string{"router_type": "envoy-gateway"},
			quiet:   []string{"NOTICE"},
		},
		{
			name:    "nginx_additional_config stored",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"nginx_additional_config": "a2V5OiB2YWx1ZQ=="},
			want:    map[string]string{"router_type": "envoy-gateway"},
			stderr:  []string{"WARNING: nginx_additional_config is not applied by envoy-gateway. Traffic does not switch while it is set, unless router_migration=force\n"},
		},
		{
			name:    "nginx_additional_config null",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"nginx_additional_config": "null"},
			want:    map[string]string{"router_type": "envoy-gateway"},
			quiet:   []string{"nginx_additional_config"},
		},
		{
			name:    "nginx_additional_config in the call",
			params:  map[string]string{"nginx_additional_config": "a2V5OiB2YWx1ZQ=="},
			current: map[string]string{"router_type": "envoy-gateway"},
			want:    map[string]string{"nginx_additional_config": "a2V5OiB2YWx1ZQ=="},
			stderr:  []string{"WARNING: nginx_additional_config is not applied by envoy-gateway"},
		},
		{
			name:    "nginx_additional_config on nginx",
			params:  map[string]string{"nginx_additional_config": "a2V5OiB2YWx1ZQ=="},
			current: map[string]string{"router_type": "nginx"},
			want:    map[string]string{"nginx_additional_config": "a2V5OiB2YWx1ZQ=="},
			quiet:   []string{"WARNING"},
		},
		{
			name:    "unsupported ciphers",
			params:  map[string]string{"router_type": "envoy-gateway", "ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES256-GCM-SHA384"},
			current: map[string]string{},
			want:    map[string]string{"router_type": "envoy-gateway", "ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256:DHE-RSA-AES256-GCM-SHA384"},
			stderr:  []string{"WARNING: ssl_ciphers not supported by envoy-gateway are left out: DHE-RSA-AES256-GCM-SHA384. Traffic does not switch while any of them is set, unless router_migration=force\n"},
			quiet:   []string{"ECDHE-RSA-AES128-GCM-SHA256"},
		},
		{
			name:    "unsupported ciphers stored",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"ssl_ciphers": "CAMELLIA128-SHA:DHE-RSA-AES256-GCM-SHA384:AES128-SHA"},
			want:    map[string]string{"router_type": "envoy-gateway"},
			stderr:  []string{"WARNING: ssl_ciphers not supported by envoy-gateway are left out: CAMELLIA128-SHA:DHE-RSA-AES256-GCM-SHA384. Traffic"},
		},
		{
			name:    "supported ciphers",
			params:  map[string]string{"router_type": "envoy-gateway", "ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256:AES256-SHA"},
			current: map[string]string{},
			want:    map[string]string{"router_type": "envoy-gateway", "ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256:AES256-SHA"},
			quiet:   []string{"ssl_ciphers"},
		},
		{
			name:    "proxy_protocol change",
			params:  map[string]string{"proxy_protocol": "true"},
			current: map[string]string{"router_type": "envoy-gateway"},
			want:    map[string]string{"proxy_protocol": "true"},
			stderr:  []string{"WARNING: Changing proxy_protocol while router_type=envoy-gateway interrupts new connections briefly: the load balancer and Envoy Gateway apply it at different moments. Plan this change during a maintenance window.\n"},
		},
		{
			name:    "proxy_protocol unchanged",
			params:  map[string]string{"proxy_protocol": "false"},
			current: map[string]string{"router_type": "envoy-gateway"},
			want:    map[string]string{"proxy_protocol": "false"},
			quiet:   []string{"proxy_protocol"},
		},
		{
			name:    "proxy_protocol on nginx",
			params:  map[string]string{"proxy_protocol": "true"},
			current: map[string]string{},
			want:    map[string]string{"proxy_protocol": "true"},
			quiet:   []string{"envoy-gateway"},
		},
		{
			name:    "nginx to envoy-gateway",
			params:  map[string]string{"router_type": "envoy-gateway"},
			current: map[string]string{"router_type": "nginx"},
			want:    map[string]string{"router_type": "envoy-gateway"},
			quiet:   []string{routerRedeploy},
		},
		{
			name:    "nginx to contour",
			params:  map[string]string{"router_type": "contour"},
			current: map[string]string{"router_type": "nginx"},
			want:    map[string]string{"router_type": "contour"},
			stderr:  []string{"WARNING: Changing router_type requires redeploying all apps.\n"},
		},
		{
			name:    "contour to nginx",
			params:  map[string]string{"router_type": "nginx"},
			current: map[string]string{"router_type": "contour"},
			want:    map[string]string{"router_type": "nginx"},
			stderr:  []string{"WARNING: Changing router_type requires redeploying all apps.\n"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			stderr := captureStderr(t, func() {
				err = validateAndMutateParams(tt.params, "aws", tt.current, tt.force)
			})

			if tt.err != "" {
				require.EqualError(t, err, tt.err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, tt.params)
			for _, s := range tt.stderr {
				assert.Contains(t, stderr, s)
			}
			for _, s := range tt.quiet {
				assert.NotContains(t, stderr, s)
			}
		})
	}
}

func TestRouterParamValuesMatchParamsYAML(t *testing.T) {
	type paramsFile struct {
		Groups []struct {
			Params []struct {
				Name          string   `yaml:"name"`
				AllowedValues []string `yaml:"allowedValues,omitempty"`
			} `yaml:"params"`
		} `yaml:"Groups"`
	}

	for _, p := range []string{"aws", "gcp", "azure", "do"} {
		t.Run(p, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "assets", "provider", p, "params.yaml"))
			require.NoError(t, err)

			var file paramsFile
			require.NoError(t, yaml.Unmarshal(data, &file))

			allowed := map[string][]string{}
			for _, g := range file.Groups {
				for _, param := range g.Params {
					allowed[param.Name] = param.AllowedValues
				}
			}

			if p == "do" {
				assert.Equal(t, []string{"nginx"}, routerTypeValues[p])
				assert.NotContains(t, allowed, "router_type")
				assert.NotContains(t, allowed, "router_migration")
				return
			}

			assert.ElementsMatch(t, routerTypeValues[p], allowed["router_type"])
			assert.ElementsMatch(t, routerMigrationValues, allowed["router_migration"])
		})
	}
}

func TestRouterOptInNotice(t *testing.T) {
	moves := "NOTICE: Envoy Gateway installs beside nginx, and traffic moves to it once every route is ready. Run convox rack to follow progress"
	holds := "NOTICE: Envoy Gateway installs beside nginx. Traffic stays on nginx while router_migration=hold. Run convox rack to follow progress"

	for _, tt := range []struct {
		name            string
		params, current map[string]string
		want            string
	}{
		{"nothing stored", map[string]string{"router_type": "envoy-gateway"}, map[string]string{}, moves},
		{"hold in the call", map[string]string{"router_type": "envoy-gateway", "router_migration": "hold"}, map[string]string{}, holds},
		{"hold stored", map[string]string{"router_type": "envoy-gateway"}, map[string]string{"router_migration": " HOLD "}, holds},
		{"hold stored and auto in the call", map[string]string{"router_type": "envoy-gateway", "router_migration": "auto"}, map[string]string{"router_migration": "hold"}, moves},
		{"force stored", map[string]string{"router_type": "envoy-gateway"}, map[string]string{"router_migration": "force"}, moves},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, routerOptInNotice(tt.params, tt.current))
		})
	}
}
