package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/provider/aws/provisioner/elasticache"
	"github.com/stretchr/testify/require"
)

func TestMemcachedOptionsMatchTheProvisioner(t *testing.T) {
	p := &Provider{}
	install, update := elasticache.GetParametersMetaDataForCacheClusterInstall(), elasticache.GetParametersMetaDataForCacheClusterUpdate()

	options := append(elasticache.ParametersNameList(),
		"class", "deletionProtection", "durable", "encrypted", "instance", "nodes", "password", "subnets", "version",
		"Durable", "Encrypted", "Password", "authtoken", "transitencryptionmode", "unknown",
	)

	for _, o := range options {
		params, _ := p.MapToElasticacheParameter("elasticache-memcached", "app1", map[string]string{o: "x"})

		accepted := true
		if _, imported := params[elasticache.ParamImport]; !imported && params[elasticache.ParamEngine] == "memcached" {
			for k := range params {
				if install[k] == nil || update[k] == nil {
					accepted = false
				}
			}
		}

		m := &manifest.Manifest{Resources: manifest.Resources{{Name: "cache", Type: "elasticache-memcached", Options: map[string]string{o: "x"}}}}
		if accepted {
			require.NoError(t, m.Validate(), o)
		} else {
			require.ErrorContains(t, m.Validate(), "is not supported for memcached", o)
		}
	}
}
