package k8s

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestParseRouterParams(t *testing.T) {
	tests := []struct {
		name string
		data map[string]string
		want routerParams
	}{
		{
			name: "full",
			data: map[string]string{
				"type": "envoy-gateway", "migration": "force", "internal_router": "true", "replicas_min": "3", "replicas_max": "7",
				"proxy_protocol": "true", "ssl_protocols": "TLSv1.2", "ssl_ciphers": "ECDHE-RSA-AES128-GCM-SHA256",
				"nginx_additional_config": "true", "karpenter_enabled": "true", "set_priority_class": "false", "cloud_provider": "aws",
			},
			want: routerParams{
				Present: true, Type: routerTypeEnvoy, Migration: routerMigrationForce, InternalRouter: true, ReplicasMin: 3, ReplicasMax: 7,
				ProxyProtocol: true, SSLProtocols: "TLSv1.2", SSLCiphers: "ECDHE-RSA-AES128-GCM-SHA256", NginxAdditionalConfig: true,
				KarpenterEnabled: true, SetPriorityClass: false, CloudProvider: "aws",
			},
		},
		{
			name: "defaults",
			data: map[string]string{"type": "nginx"},
			want: routerParams{Present: true, Type: routerTypeNginx, Migration: routerMigrationHold, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true},
		},
		{
			name: "spaces and case",
			data: map[string]string{"type": " Envoy-Gateway ", "migration": " AUTO"},
			want: routerParams{Present: true, Type: routerTypeEnvoy, Migration: routerMigrationAuto, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true},
		},
		{
			name: "unknown migration",
			data: map[string]string{"type": "contour", "migration": "later"},
			want: routerParams{Present: true, Type: routerTypeContour, Migration: routerMigrationHold, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true},
		},
		{
			name: "unknown type",
			data: map[string]string{"type": "traefik", "migration": "force", "internal_router": "true"},
			want: routerParams{},
		},
		{
			name: "missing type",
			data: map[string]string{"migration": "auto"},
			want: routerParams{},
		},
		{
			name: "malformed numbers",
			data: map[string]string{"type": "nginx", "replicas_min": "x", "replicas_max": "0"},
			want: routerParams{Present: true, Type: routerTypeNginx, Migration: routerMigrationHold, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true},
		},
		{
			name: "max below min",
			data: map[string]string{"type": "nginx", "replicas_min": "4", "replicas_max": "2"},
			want: routerParams{Present: true, Type: routerTypeNginx, Migration: routerMigrationHold, ReplicasMin: 4, ReplicasMax: 4, SetPriorityClass: true},
		},
		{
			name: "malformed bools",
			data: map[string]string{"type": "nginx", "internal_router": "yes", "set_priority_class": "maybe"},
			want: routerParams{Present: true, Type: routerTypeNginx, Migration: routerMigrationHold, ReplicasMin: 2, ReplicasMax: 10, SetPriorityClass: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, parseRouterParams(tt.data))
		})
	}
}

func TestReadRouterParams(t *testing.T) {
	ctx := context.Background()

	p := &Provider{Namespace: "rack-system", Cluster: fake.NewSimpleClientset()}
	params, err := p.readRouterParams(ctx)
	require.NoError(t, err)
	require.Equal(t, routerParams{}, params)

	p.Cluster = fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: am.ObjectMeta{Namespace: "rack-system", Name: routerParamsConfigMap},
		Data:       map[string]string{"type": "envoy-gateway", "migration": "auto", "internal_router": "true", "cloud_provider": "gcp"},
	})
	params, err = p.readRouterParams(ctx)
	require.NoError(t, err)
	require.Equal(t, routerParams{
		Present: true, Type: routerTypeEnvoy, Migration: routerMigrationAuto, InternalRouter: true, ReplicasMin: 2, ReplicasMax: 10,
		SetPriorityClass: true, CloudProvider: "gcp",
	}, params)

	c := fake.NewSimpleClientset()
	c.PrependReactor("get", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, ae.NewForbidden(schema.GroupResource{Resource: "configmaps"}, routerParamsConfigMap, errors.New("denied"))
	})
	p.Cluster = c
	params, err = p.readRouterParams(ctx)
	require.Error(t, err)
	require.True(t, ae.IsForbidden(err))
	require.Equal(t, routerParams{}, params)
}

func TestRouterGatewayImagesPinned(t *testing.T) {
	digest := regexp.MustCompile(`^docker\.io/envoyproxy/[a-z]+:[a-z0-9.-]+@sha256:[0-9a-f]{64}$`)
	require.Regexp(t, digest, routerGatewayImage)
	require.Regexp(t, digest, routerEnvoyImage)
	require.Contains(t, routerGatewayImage, "/gateway:v1.10.1@")
	require.Contains(t, routerEnvoyImage, "/envoy:distroless-v1.40.2@")
}
