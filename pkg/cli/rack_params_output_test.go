package cli

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type rackParamsOutputCase struct {
	provider string
	current  map[string]string
	request  map[string]string
}

func rackParamsOutputCases() []rackParamsOutputCase {
	type m = map[string]string

	contour := m{"router_type": "contour"}
	envoy := m{"router_type": "envoy-gateway"}
	karpenter := m{"karpenter_enabled": "true", "karpenter_auth_mode": "true", "node_type": "t3.medium"}

	return []rackParamsOutputCase{
		{"aws", m{}, m{"release": "3.26.3"}},
		{"aws", m{}, m{"node_tpye": "t3.large"}},
		{"aws", m{}, m{"cidr": "10.0.0.0/16"}},
		{"aws", m{}, m{"node_type": " "}},
		{"gcp", m{}, m{"karpenter_enabled": "true"}},
		{"aws", m{"HighAvailability": "true"}, m{"anything": "goes"}},

		{"aws", m{}, m{"router_type": "contour"}},
		{"aws", contour, m{"router_type": "nginx"}},
		{"aws", contour, m{"router_type": "envoy-gateway"}},
		{"aws", contour, m{"proxy_protocol": "true"}},
		{"aws", contour, m{"nginx_additional_config": "keep-alive: 10"}},
		{"aws", contour, m{"ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256"}},
		{"aws", contour, m{"ssl_protocols": "TLSv1.3"}},
		{"aws", envoy, m{"nginx_additional_config": "keep-alive: 10"}},
		{"aws", envoy, m{"ssl_ciphers": "DES-CBC3-SHA"}},
		{"aws", envoy, m{"proxy_protocol": "true"}},
		{"aws", envoy, m{"router_migration": "complete", "idle_timeout": "60"}},
		{"aws", m{"router_type": "envoy-gateway", "router_migration": "complete"}, m{"router_type": "nginx"}},
		{"aws", m{"router_migration": "hold"}, m{"router_type": "envoy-gateway"}},

		{"aws", m{}, m{"pod_security_standard": "restricted", "pod_security_mode": "enforce"}},
		{"aws", m{"pod_security_standard": "baseline", "pod_security_mode": "enforce"}, m{"gpu_metrics_max_pods": "501"}},
		{"aws", m{}, m{"app_rack_url_disable": "1"}},
		{"aws", m{}, m{"router_user_snippets_disable": "true"}},
		{"aws", m{}, m{"build_registry_scope": "app"}},
		{"gcp", m{"app_rack_url_disable": "true"}, m{"build_registry_scope": "app"}},
		{"aws", m{}, m{"cloudwatch_disable": "true"}},
		{"aws", m{}, m{"fluentd_disable": "true"}},
		{"aws", m{"app_cloudwatch_disable": "true"}, m{"cloudwatch_disable": "true"}},
		{"aws", m{}, m{"sandbox_runtime_classes": "gvisor"}},
		{"aws", m{}, m{"keda_http_enable": "true"}},

		{"aws", m{}, m{"whitelist": "10.0.0.5/8"}},
		{"aws", m{}, m{"whitelist": "10.0.0.5/8, 0.0.0.0/0"}},
		{"gcp", m{"elasticsearch_disk": "50Gi"}, m{"elasticsearch_disk": "20Gi"}},
		{"gcp", m{}, m{"node_type": "t2a-standard-2"}},
		{"azure", m{}, m{"node_type": "Standard_D4ps_v5"}},
		{"aws", m{}, m{"imds_http_hop_limit": "1", "imds_http_tokens": "required"}},
		{"aws", m{"pod_identity_agent_enable": "true"}, m{"pod_identity_agent_enable": "false", "node_disk": "50"}},
		{"aws", m{}, m{"fast_image_pull_enable": "true"}},
		{"aws", m{"private_subnets_ids": "subnet-1"}, m{"eks_control_plane_private_subnets": "true"}},
		{"aws", m{"private": "false"}, m{"eks_control_plane_private_subnets": "true"}},

		{"aws", m{}, m{"karpenter_enabled": "true"}},
		{"aws", m{"karpenter_auth_mode": "true", "node_capacity_type": "spot"}, m{"karpenter_enabled": "true"}},
		{"aws", m{"karpenter_auth_mode": "true", "high_availability": "false"}, m{"karpenter_enabled": "true", "user_data": "x"}},
		{"aws", m{"karpenter_auth_mode": "true", "karpenter_cpu_limit": "x"}, m{"karpenter_enabled": "true"}},
		{"aws", karpenter, m{"node_capacity_type": "spot"}},
		{"aws", karpenter, m{"karpenter_instance_families": "c6g"}},
		{"aws", karpenter, m{"karpenter_auth_mode": "false"}},
		{"aws", m{"karpenter_enabled": "true", "build_node_enabled": "true", "karpenter_build_native_arch_enabled": "true", "karpenter_build_instance_families": "c5"}, m{"karpenter_arch": "amd64, arm64"}},
		{"aws", karpenter, m{"karpenter_node_os": "Bottlerocket"}},
		{"aws", m{"karpenter_node_volume_iops": "4000"}, m{"karpenter_node_volume_type": "io1"}},
		{"aws", m{"karpenter_enabled": "true", "karpenter_node_volume_type": "io1", "node_volume_throughput": "600"}, m{"fast_image_pull_enable": "true"}},
		{"aws", karpenter, m{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI", "karpenter_disruption_block_duration": "8h"}},
		{"aws", karpenter, m{"karpenter_disruption_block_schedule": "0 9 * * MON-FRI"}},

		{"aws", m{}, m{"additional_node_groups_config": `[{"type":"t3.medium"},{"type":"c5.large","label":"batch"}]`}},
		{"aws", m{"additional_node_groups_config": `[{"id":7,"type":"t3.medium"}]`}, m{"additional_node_groups_config": `[{"type":"t3.large"}]`}},
		{"aws", m{"additional_node_groups_config": `[{"id":0,"type":"c5.large","label":"batch"}]`}, m{"additional_node_groups_config": ""}},
		{"aws", karpenter, m{"additional_node_groups_config": `[{"type":"t3.medium"}]`}},
		{"azure", m{}, m{"additional_node_groups_config": `[{"type":"Standard_D4ps_v5"}]`}},
		{"azure", m{}, m{"additional_build_groups_config": `[{"type":"Standard_D4ps_v5"}]`}},
		{"aws", m{}, m{"additional_build_groups_config": `[{"type":"t3.medium","disk":10}]`}},
		{"aws", m{}, m{"additional_node_groups_config": "[{"}},
		{"aws", m{}, m{"additional_node_groups_config": "missing.json"}},
		{"aws", karpenter, m{"additional_karpenter_nodepools_config": `[{"name":"web"},{"name":"gpu","dedicated":true}]`}},
		{"aws", karpenter, m{"karpenter_node_overlays_config": `[{"name":"a","requirements":[{"key":"k","operator":"Exists"}],"price":"1"}]`}},
		{"aws", karpenter, m{"karpenter_config": `{"nodePool":{"weight":5}}`}},
		{"aws", karpenter, m{"karpenter_config": `{"ec2NodeClass":{"role":"x"}}`}},
	}
}

func TestRackParamsSetOutput(t *testing.T) {
	const golden = "testdata/rack-params-set.golden"

	line := func(m map[string]string) string {
		s := ""
		for _, k := range slices.Sorted(maps.Keys(m)) {
			s += fmt.Sprintf(" %s=%s", k, m[k])
		}
		return s
	}

	run := func(c rackParamsOutputCase, force bool) string {
		params := maps.Clone(c.request)
		var err error
		stderr := captureStderr(t, func() {
			err = validateAndMutateParams(params, c.provider, maps.Clone(c.current), force)
		})
		if err != nil {
			return fmt.Sprintf("%serror: %s\n", stderr, err)
		}
		return fmt.Sprintf("%sstored:%s\n", stderr, line(params))
	}

	var out bytes.Buffer

	for _, c := range rackParamsOutputCases() {
		plain, forced := run(c, false), run(c, true)
		fmt.Fprintf(&out, "# %s\ncurrent:%s\nset:%s\n%s", c.provider, line(c.current), line(c.request), plain)
		if forced != plain {
			fmt.Fprintf(&out, "with --force:\n%s", forced)
		}
		out.WriteString("\n")
	}

	if os.Getenv("UPDATE_GOLDEN") == "1" {
		require.NoError(t, os.WriteFile(golden, out.Bytes(), 0600))
	}

	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.Equal(t, strings.Split(string(want), "\n"), strings.Split(out.String(), "\n"))
}
