package rackparams

import (
	"encoding/base64"
	"errors"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type m = map[string]string

const badBase64JSON = "bm90IGpzb24="

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	require.ErrorAs(t, err, &e)
	return e
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestRules(t *testing.T) {
	removed := sortedKeys(removedIn3_24_6)[0]
	window, length := "karpenter_disruption_block_schedule", "karpenter_disruption_block_duration"
	imds := []string{"imds_http_hop_limit", "imds_http_tokens", "pod_identity_agent_enable"}
	capacity := []string{"karpenter_enabled", "node_capacity_type"}
	keda := []string{"keda_enable", "keda_http_enable"}

	for name, tc := range map[string]struct {
		provider string
		current  m
		request  m
		rule     string
		params   []string
		needs    m
	}{
		"managed":                   {"aws", m{}, m{"release": "3.26.3"}, RuleManaged, []string{"release"}, nil},
		"unknown":                   {"aws", m{}, m{"node_tpye": "t3.large"}, RuleUnknown, []string{"node_tpye"}, nil},
		"elasticsearch disk shrink": {"gcp", m{"elasticsearch_disk": "50Gi"}, m{"elasticsearch_disk": "20Gi"}, RuleElasticsearchDiskShrink, []string{"elasticsearch_disk"}, nil},
		"arm node type":             {"gcp", m{}, m{"node_type": "t2a-standard-2"}, RuleNodeTypeArm, []string{"node_type"}, nil},
		"node group removal": {"aws", m{"additional_node_groups_config": `[{"id":0,"type":"c5.large","label":"batch"}]`}, m{"additional_node_groups_config": ""},
			RuleNodePoolRemoval, []string{"additional_node_groups_config"}, nil},
		"fast image pull": {"aws", m{}, m{"fast_image_pull_enable": "true"}, RuleFastImagePullThroughput,
			append(sortedKeys(nodeVolumeParams), "fast_image_pull_enable", "karpenter_enabled", "karpenter_node_volume_type", "additional_karpenter_nodepools_config"), m{"node_volume_throughput": "600"}},
		"fast image pull on a slow node pool": {"aws", m{"karpenter_enabled": "true", "node_volume_throughput": "600", "karpenter_node_volume_throughput": "200"},
			m{"fast_image_pull_enable": "true", "additional_karpenter_nodepools_config": `[{"name":"web","volume_throughput":300}]`}, RuleFastImagePullThroughput,
			append(sortedKeys(nodeVolumeParams), "fast_image_pull_enable", "karpenter_enabled", "karpenter_node_volume_type", "additional_karpenter_nodepools_config"),
			m{"karpenter_node_volume_throughput": "600", "additional_karpenter_nodepools_config": ""}},
		"fast image pull on a pool that inherits a stored value": {"aws",
			m{"karpenter_enabled": "true", "node_volume_throughput": "600", "karpenter_node_volume_throughput": "200", "karpenter_node_volume_type": "io1", "additional_karpenter_nodepools_config": `[{"name":"web","volume_type":"gp3"}]`},
			m{"fast_image_pull_enable": "true"}, RuleFastImagePullThroughput,
			append(sortedKeys(nodeVolumeParams), "fast_image_pull_enable", "karpenter_enabled", "karpenter_node_volume_type", "additional_karpenter_nodepools_config"),
			m{"additional_karpenter_nodepools_config": ""}},
		"one private subnet": {"aws", m{"private_subnets_ids": "subnet-1"}, m{"eks_control_plane_private_subnets": "true"},
			RuleControlPlaneSubnets, []string{"eks_control_plane_private_subnets", "private_subnets_ids"}, nil},
		"public rack": {"aws", m{"private": "false"}, m{"eks_control_plane_private_subnets": "true"},
			RuleControlPlaneSubnets, []string{"eks_control_plane_private_subnets", "private"}, nil},
		"closed whitelist": {"aws", m{}, m{"whitelist": "10.0.0.0/8"}, RuleWhitelistClosed, []string{"whitelist"}, nil},

		"metadata options without the agent": {"aws", m{}, m{"imds_http_hop_limit": "1", "imds_http_tokens": "required"},
			RuleImdsPodIdentity, imds, m{"pod_identity_agent_enable": "true"}},
		"agent off under the metadata options": {"aws", m{"pod_identity_agent_enable": "true", "imds_http_hop_limit": "1", "imds_http_tokens": "required"}, m{"pod_identity_agent_enable": "false"},
			RuleImdsPodIdentity, imds, m{"imds_http_hop_limit": "3"}},
		"agent off with the hop limit raised": {"aws", m{"pod_identity_agent_enable": "true", "imds_http_hop_limit": "1", "imds_http_tokens": "required"}, m{"pod_identity_agent_enable": "false", "imds_http_hop_limit": "3"},
			RuleImdsPodIdentity, imds, m{"imds_http_hop_limit": "3"}},
		"agent off with the metadata options": {"aws", m{"pod_identity_agent_enable": "true"}, m{"pod_identity_agent_enable": "false", "imds_http_hop_limit": "1", "imds_http_tokens": "required"},
			RuleImdsPodIdentity, imds, nil},
		"agent off with another parameter": {"aws", m{"pod_identity_agent_enable": "true"}, m{"pod_identity_agent_enable": "false", "idle_timeout": "60"},
			RuleImdsPodIdentity, imds, nil},

		"install only":          {"aws", m{}, m{"cidr": "10.0.0.0/16"}, RuleInstallOnly, []string{"cidr"}, nil},
		"removed":               {"aws", m{}, m{removed: "true"}, RuleRemoved, []string{removed}, nil},
		"karpenter outside aws": {"gcp", m{}, m{"karpenter_enabled": "true"}, RuleUnsupportedProvider, []string{"karpenter_enabled"}, nil},
		"envoy on digitalocean": {"do", m{}, m{"router_type": "envoy-gateway"}, RuleUnsupportedProvider, []string{"router_type"}, nil},
		"access entries off":    {"aws", m{"eks_access_entries": "true"}, m{"eks_access_entries": "false"}, RuleOneWay, []string{"eks_access_entries"}, nil},
		"auth mode off":         {"aws", m{"karpenter_auth_mode": "true"}, m{"karpenter_auth_mode": "false"}, RuleOneWay, []string{"karpenter_auth_mode"}, nil},

		"scale down schedule alone": {"aws", m{}, m{"schedule_rack_scale_down": "0 18 * * 5"}, RuleSetTogether,
			[]string{"schedule_rack_scale_down", "schedule_rack_scale_up"}, m{"schedule_rack_scale_up": ""}},
		"scale up schedule alone": {"aws", m{}, m{"schedule_rack_scale_up": "0 8 * * 1"}, RuleSetTogether,
			[]string{"schedule_rack_scale_down", "schedule_rack_scale_up"}, m{"schedule_rack_scale_down": ""}},
		"window without a length":        {"aws", m{}, m{window: "0 9 * * MON-FRI"}, RuleSetTogether, []string{window, length}, m{length: ""}},
		"length without a window":        {"aws", m{}, m{length: "8h"}, RuleSetTogether, []string{window, length}, m{window: ""}},
		"length cleared, window kept":    {"aws", m{window: "0 9 * * *", length: "8h"}, m{length: ""}, RuleSetTogether, []string{window, length}, m{window: ""}},
		"window set with a cleared size": {"aws", m{}, m{window: "0 9 * * *", length: ""}, RuleSetTogether, []string{window, length}, m{length: ""}},

		"karpenter without auth mode": {"aws", m{}, m{"karpenter_enabled": "true"}, RuleNeedsParam, []string{"karpenter_enabled", "karpenter_auth_mode"}, m{"karpenter_auth_mode": "true"}},
		"gpu metrics without the plugin": {"aws", m{}, m{"gpu_observability_enable": "true"}, RuleNeedsParam,
			[]string{"gpu_observability_enable", "nvidia_device_plugin_enable"}, m{"nvidia_device_plugin_enable": "true"}},
		"docker hub cache without a password": {"aws", m{"docker_hub_username": "user"}, m{"ecr_docker_hub_cache": "true"}, RuleNeedsParam,
			[]string{"ecr_docker_hub_cache", "docker_hub_username", "docker_hub_password"}, m{"docker_hub_password": ""}},
		"shared node group under karpenter": {"aws", m{"karpenter_enabled": "true"}, m{"additional_node_groups_config": `[{"type":"t3.medium"}]`}, RuleNeedsParam,
			[]string{"karpenter_enabled", "additional_node_groups_config"}, m{"additional_node_groups_config": ""}},
		"native builds without build nodes": {"aws", m{"karpenter_enabled": "true"}, m{nativeBuildParam: "true"}, RuleNeedsParam,
			[]string{nativeBuildParam, "karpenter_enabled", "build_node_enabled"}, m{"build_node_enabled": "true"}},
		"native builds without karpenter": {"aws", m{"build_node_enabled": "true"}, m{nativeBuildParam: "true"}, RuleNeedsParam,
			[]string{nativeBuildParam, "karpenter_enabled", "build_node_enabled"}, m{"karpenter_enabled": "true"}},
		"volume iops on io1": {"aws", m{"karpenter_node_volume_type": "io1"}, m{"karpenter_node_volume_iops": "4000"}, RuleNeedsParam,
			[]string{"karpenter_node_volume_iops", "karpenter_node_volume_type"}, m{"karpenter_node_volume_type": "gp3"}},
		"keda http without keda":   {"aws", m{}, m{"keda_http_enable": "true"}, RuleNeedsParam, keda, m{"keda_enable": "true"}},
		"keda off under keda http": {"aws", m{"keda_enable": "true", "keda_http_enable": "true"}, m{"keda_enable": "false"}, RuleNeedsParam, keda, m{"keda_http_enable": "false"}},

		"karpenter on a spot rack": {"aws", m{"karpenter_auth_mode": "true", "node_capacity_type": "spot"}, m{"karpenter_enabled": "true"},
			RuleNeedsEarlierUpdate, capacity, m{"node_capacity_type": "ON_DEMAND"}},
		"karpenter with a launch template change": {"aws", m{"karpenter_auth_mode": "true", "high_availability": "false"}, m{"karpenter_enabled": "true", "user_data": "x", "key_pair_name": "y"},
			RuleNeedsEarlierUpdate, []string{"user_data", "key_pair_name", "karpenter_enabled"}, m{"user_data": "", "key_pair_name": ""}},
		"contour to envoy": {"aws", m{"router_type": "contour"}, m{"router_type": "envoy-gateway"}, RuleNeedsEarlierUpdate, []string{"router_type"}, m{"router_type": "nginx"}},
		"migration complete with another parameter": {"aws", m{"router_type": "envoy-gateway"}, m{"router_migration": "complete", "idle_timeout": "60"},
			RuleNeedsOwnUpdate, []string{"router_migration"}, nil},

		"karpenter with spot in one request": {"aws", m{"karpenter_auth_mode": "true"}, m{"karpenter_enabled": "true", "node_capacity_type": "spot"}, RuleInvalidValue, capacity, nil},
		"spot under karpenter":               {"aws", m{"karpenter_enabled": "true"}, m{"node_capacity_type": "spot"}, RuleInvalidValue, capacity, nil},
		"node type outside the instance families": {"aws", m{"karpenter_enabled": "true", "node_type": "c5.large", "karpenter_instance_families": "c5,m5"}, m{"node_type": "t4g.large"},
			RuleInvalidValue, []string{"karpenter_instance_families", "karpenter_arch", "node_type"}, nil},
		"native builds without an arm family": {"aws", m{"karpenter_enabled": "true", "build_node_enabled": "true", nativeBuildParam: "true", "karpenter_build_instance_families": "c5"}, m{"karpenter_arch": "amd64,arm64"},
			RuleInvalidValue, []string{"karpenter_build_instance_families", nativeBuildParam, "karpenter_arch", "node_type", "additional_karpenter_nodepools_config"}, nil},
		"window longer than its schedule": {"aws", m{window: "0 9 * * *", length: "8h"}, m{window: "@hourly"}, RuleInvalidValue, []string{window, length}, nil},
		"empty name":                      {"aws", m{}, m{"": "x"}, RuleInvalidValue, nil, nil},
		"empty value":                     {"aws", m{}, m{"node_type": " "}, RuleInvalidValue, []string{"node_type"}, nil},
		"signing key":                     {"aws", m{}, m{"webhook_signing_key": "zz"}, RuleInvalidValue, []string{"webhook_signing_key"}, nil},
		"node group json":                 {"aws", m{}, m{"additional_build_groups_config": badBase64JSON}, RuleInvalidValue, []string{"additional_build_groups_config"}, nil},
		"node group entry":                {"aws", m{}, m{"additional_node_groups_config": `[{"disk":50}]`}, RuleInvalidValue, []string{"additional_node_groups_config"}, nil},
		"node pool entry":                 {"aws", m{}, m{"additional_karpenter_nodepools_config": `[{"name":"Bad"}]`}, RuleInvalidValue, []string{"additional_karpenter_nodepools_config"}, nil},
		"node overlay entry":              {"aws", m{}, m{"karpenter_node_overlays_config": `[{"name":"a"}]`}, RuleInvalidValue, []string{"karpenter_node_overlays_config"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Validate(tc.provider, tc.request, tc.current, Options{})
			e := refusal(t, err)
			require.Equal(t, tc.rule, e.Rule, e.Text)
			require.Equal(t, tc.params, e.Params)
			require.Equal(t, tc.needs, e.Needs)
		})
	}
}

func TestOverride(t *testing.T) {
	cases := map[string]struct {
		provider         string
		current, request m
		message          bool
	}{
		RuleManaged:                 {"aws", m{}, m{"release": "3.26.3"}, true},
		RuleUnknown:                 {"aws", m{}, m{"node_tpye": "t3.large"}, false},
		RuleElasticsearchDiskShrink: {"gcp", m{"elasticsearch_disk": "50Gi"}, m{"elasticsearch_disk": "20Gi"}, false},
		RuleNodeTypeArm:             {"gcp", m{}, m{"node_type": "t2a-standard-2"}, true},
		RuleNodePoolRemoval:         {"aws", m{"additional_node_groups_config": `[{"id":0,"type":"c5.large","label":"batch"}]`}, m{"additional_node_groups_config": ""}, false},
		RuleImdsPodIdentity:         {"aws", m{}, m{"imds_http_hop_limit": "1", "imds_http_tokens": "required"}, false},
		RuleFastImagePullThroughput: {"aws", m{}, m{"fast_image_pull_enable": "true"}, true},
		RuleControlPlaneSubnets:     {"aws", m{"private": "false"}, m{"eks_control_plane_private_subnets": "true"}, false},
		RuleWhitelistClosed:         {"aws", m{}, m{"whitelist": "10.0.0.0/8"}, true},
	}
	require.ElementsMatch(t, ForceableRules(), sortedKeys(cases))

	for rule, tc := range cases {
		t.Run(rule, func(t *testing.T) {
			others := slices.DeleteFunc(ForceableRules(), func(r string) bool { return r == rule })
			_, err := Validate(tc.provider, tc.request, tc.current, Options{Override: others})
			refused := refusal(t, err)
			require.Equal(t, rule, refused.Rule)

			res, err := Validate(tc.provider, tc.request, tc.current, Options{Override: []string{rule}})
			require.NoError(t, err)

			rules := []string{}
			for _, msg := range res.Messages {
				require.Equal(t, LevelWarning, msg.Level)
				require.Equal(t, refused.Params, msg.Params)
				rules = append(rules, msg.Rule)
			}
			if tc.message {
				require.Equal(t, []string{rule}, rules)
			} else {
				require.Empty(t, rules)
			}
		})
	}
}

func TestMessages(t *testing.T) {
	res, err := Validate("aws", m{"idle_timeout": "60"}, m{"router_type": "contour", "ssl_ciphers": "a", "pod_security_mode": "enforce", "pod_security_standard": "baseline"}, Options{})
	require.NoError(t, err)
	require.Len(t, res.Messages, 2)
	require.Equal(t, []string{"router_type", "ssl_ciphers"}, res.Messages[0].Params)
	require.Equal(t, []string{"pod_security_mode", "pod_security_standard"}, res.Messages[1].Params)
	require.Equal(t, 4, len(strings.Split(res.Messages[1].Text, "\n")))

	res, err = Validate("aws", m{"sandbox_runtime_classes": "kata"}, m{}, Options{})
	require.NoError(t, err)
	require.Len(t, res.Messages, 1)
	require.Equal(t, []string{"network_policy_enable", "sandbox_runtime_classes", "sandbox_storage_class", "additional_node_groups_config", "additional_karpenter_nodepools_config"}, res.Messages[0].Params)

	res, err = Validate("aws", m{"node_volume_iops": "4000"}, m{"fast_image_pull_enable": "true", "karpenter_enabled": "true", "karpenter_node_volume_type": "io1", "node_volume_throughput": "600"}, Options{})
	require.NoError(t, err)
	require.Len(t, res.Messages, 1)
	require.Contains(t, res.Messages[0].Params, "node_volume_iops")

	res, err = Validate("aws", m{"router_type": "envoy-gateway"}, m{"router_migration": "hold"}, Options{})
	require.NoError(t, err)
	require.Equal(t, m{"router_type": "envoy-gateway", "router_migration": "auto"}, res.Params)
	require.Equal(t, LevelNotice, res.Messages[0].Level)
	require.Equal(t, []string{"router_type", "router_migration"}, res.Messages[0].Params)

	res, err = Validate("aws", m{"app_rack_url_disable": "true", "whitelist": "x"}, m{}, Options{})
	require.Error(t, err)
	require.Len(t, res.Messages, 1)
	require.Nil(t, res.Params)
}

func TestSameResultEveryRun(t *testing.T) {
	for range 50 {
		res, err := Validate("aws", m{"release": "a", "image": "b", "name": "c"}, m{}, Options{Override: ForceableRules()})
		require.NoError(t, err)
		names := []string{}
		for _, msg := range res.Messages {
			names = append(names, msg.Params...)
		}
		require.Equal(t, []string{"image", "name", "release"}, names)

		_, err = Validate("aws", m{"apcloudwatch_disable": "true"}, m{}, Options{})
		require.ErrorContains(t, err, "Did you mean 'app_cloudwatch_disable'?")

		for first, tc := range map[string]struct {
			provider string
			request  m
		}{
			"cidr":           {"aws", m{"vpc_id": "a", "cidr": "b"}},
			"aaa_param":      {"aws", m{"zzz_param": "a", "aaa_param": "b"}},
			"idle_timeout":   {"aws", m{"node_type": "", "idle_timeout": ""}},
			"gpu_tag_enable": {"aws", m{"imds_tags_enable": "x", "gpu_tag_enable": "x"}},
			"karpenter_arch": {"gcp", m{"karpenter_enabled": "true", "karpenter_arch": "amd64"}},
		} {
			_, err = Validate(tc.provider, tc.request, m{}, Options{})
			require.Equal(t, []string{first}, refusal(t, err).Params)
		}
	}
}

func TestInputsUnchanged(t *testing.T) {
	current := m{"karpenter_auth_mode": "true", "karpenter_arch": "amd64", "router_migration": "hold", "additional_node_groups_config": b64(`[{"id":4,"type":"c5.large","dedicated":true,"label":"a"}]`)}

	for name, tc := range map[string]struct {
		request, want m
	}{
		"normalized": {
			m{"karpenter_enabled": "true", "router_type": " Envoy-Gateway ", "imds_tags_enable": "1", "karpenter_node_os": "AL2023", "whitelist": "0.0.0.0/0, 10.0.0.5/8", "user_data": "  ",
				"additional_node_groups_config": `[{"type":"c5.large","dedicated":true,"label":"a"}]`},
			m{"karpenter_enabled": "true", "router_type": "envoy-gateway", "router_migration": "auto", "imds_tags_enable": "true", "karpenter_node_os": "al2023", "whitelist": "0.0.0.0/0,10.0.0.0/8", "user_data": ""},
		},
		"refused late": {m{"karpenter_enabled": "true", "router_type": "NGINX", "imds_tags_enable": "1", "whitelist": "x"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			request, stored := maps.Clone(tc.request), maps.Clone(current)
			res, err := Validate("aws", request, stored, Options{})
			require.Equal(t, tc.request, request)
			require.Equal(t, current, stored)

			if tc.want == nil {
				require.Equal(t, []string{"whitelist"}, refusal(t, err).Params)
				return
			}
			require.NoError(t, err)

			groups, err := base64.StdEncoding.DecodeString(res.Params["additional_node_groups_config"])
			require.NoError(t, err)
			require.Contains(t, string(groups), `"id":4`)
			delete(res.Params, "additional_node_groups_config")
			require.Equal(t, tc.want, res.Params)
		})
	}
}

func TestReadFile(t *testing.T) {
	for k, content := range map[string]string{
		"additional_node_groups_config":         `[{"type":"c5.large"}]`,
		"additional_build_groups_config":        `[{"type":"c5.large"}]`,
		"additional_karpenter_nodepools_config": `[{"name":"web"}]`,
		"karpenter_node_overlays_config":        `[{"name":"a","requirements":[{"key":"k","operator":"Exists"}],"price":"1"}]`,
		"karpenter_config":                      `{"nodePool":{}}`,
	} {
		t.Run(k, func(t *testing.T) {
			_, err := Validate("aws", m{k: "/etc/config.json"}, m{}, Options{})
			e := refusal(t, err)
			require.Equal(t, RuleInvalidValue, e.Rule)
			require.Equal(t, []string{k}, e.Params)
			require.Contains(t, e.Text, "a file path is not accepted here")

			res, err := Validate("aws", m{k: "/etc/config.json"}, m{}, Options{ReadFile: func(path string) ([]byte, error) {
				require.Equal(t, "/etc/config.json", path)
				return []byte(content), nil
			}})
			require.NoError(t, err)
			require.NotContains(t, res.Params[k], ".json")

			_, err = Validate("aws", m{k: "/etc/config.json"}, m{}, Options{ReadFile: func(string) ([]byte, error) { return nil, errors.New("gone") }})
			require.ErrorContains(t, err, "failed to read the file: gone")
		})
	}
}

func TestListsAreCopies(t *testing.T) {
	aws := func() map[string]bool { return KnownParams("aws") }
	for _, list := range []func() map[string]bool{aws, BoolParams, ClearableParams, InstallOnlyParams, ManagedParams, SensitiveParams} {
		require.NotEmpty(t, list())
		list()["added"] = true
		require.NotContains(t, list(), "added")
	}
	ForceableRules()[0] = "added"
	require.NotContains(t, ForceableRules(), "added")
	require.Nil(t, KnownParams("other"))
}

func TestImports(t *testing.T) {
	allowed := []string{"pkg/hmac", "pkg/manifest", "pkg/options", "pkg/structs", "pkg/validator"}
	seen := map[string]bool{"pkg/rackparams": true}

	for dirs := []string{"pkg/rackparams"}; len(dirs) > 0; dirs = dirs[1:] {
		files, err := filepath.Glob(filepath.Join("..", "..", dirs[0], "*.go"))
		require.NoError(t, err)
		require.NotEmpty(t, files, dirs[0])

		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			require.NoError(t, err)
			for _, i := range f.Imports {
				path, err := strconv.Unquote(i.Path.Value)
				require.NoError(t, err)
				require.NotEqual(t, "github.com/convox/stdcli", path, file)

				dir, ok := strings.CutPrefix(path, "github.com/convox/convox/")
				if !ok || seen[dir] {
					continue
				}
				require.Contains(t, allowed, dir, "%s: the Console imports pkg/rackparams", file)
				seen[dir] = true
				dirs = append(dirs, dir)
			}
		}
	}
}
