package manifest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestElastiCacheNameValidate(t *testing.T) {
	require.NoError(t, Resource{Name: strings.Repeat("a", 20)}.ElastiCacheNameValidate())
	require.EqualError(t, Resource{Name: strings.Repeat("a", 21)}.ElastiCacheNameValidate(), "elasticache resource name must not exceed 20 char limit")
}

func TestValidateMemcachedOptions(t *testing.T) {
	const elasticache, aws = "type: elasticache-memcached", "type: memcached\n    provider: aws"

	for name, tt := range map[string]struct {
		resource string
		options  []string
		refused  []string
	}{
		"supported":                {elasticache, []string{"nodes: 2", "class: cache.t3.micro", "version: '1.6.22'", "deletionProtection: true", "transitEncryptionEnabled: true"}, nil},
		"refused":                  {elasticache, []string{"password: x", "encrypted: true", "durable: false", "transitencryptionmode: required"}, []string{"durable", "encrypted", "password", "transitencryptionmode"}},
		"provider aws":             {aws, []string{"encrypted: false"}, []string{"encrypted"}},
		"no value":                 {elasticache, []string{"encrypted:"}, []string{"encrypted"}},
		"unknown option":           {elasticache, []string{"Encrypted: true", "Password: x", "foo: bar"}, nil},
		"import":                   {elasticache, []string{"import: cluster1", "encrypted: true"}, nil},
		"import without a value":   {elasticache, []string{"Import: ''", "encrypted: true"}, nil},
		"engine":                   {elasticache, []string{"engine: redis", "encrypted: true"}, nil},
		"redis":                    {"type: elasticache-redis", []string{"encrypted: true", "durable: true", "password: x"}, nil},
		"container":                {"type: memcached", []string{"encrypted: true", "password: x"}, nil},
		"container named provider": {"type: memcached\n    provider: container", []string{"encrypted: true"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := Load([]byte(fmt.Sprintf("resources:\n  cache:\n    %s\n    options:\n      %s\n", tt.resource, strings.Join(tt.options, "\n      "))), nil)
			require.NoError(t, err)

			got := []string{}
			for _, err := range m.validateResources() {
				got = append(got, err.Error())
			}

			want := []string{}
			for _, o := range tt.refused {
				want = append(want, fmt.Sprintf("resource %q: option %q is not supported for memcached", "cache", o))
			}
			require.Equal(t, want, got)
		})
	}
}
