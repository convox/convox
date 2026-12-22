package common_test

import (
	"testing"

	"github.com/convox/convox/pkg/common"
	"github.com/stretchr/testify/require"
)

func TestOtherAppImage(t *testing.T) {
	const (
		ecr   = "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/a"
		gcp   = "us-east1-docker.pkg.dev/project1/rack1/a"
		azure = "rack1.azurecr.io/a"
		metal = "registry.rack1.example.org/a"
	)

	tests := []struct {
		name       string
		repository string
		image      string
		want       bool
	}{
		{"ecr own tag", ecr, ecr + ":web.B1", false},
		{"ecr own digest", ecr, ecr + "@sha256:abc", false},
		{"ecr own without tag", ecr, ecr, false},
		{"ecr own on the dual-stack host", ecr, "123456789012.dkr-ecr.us-east-1.on.aws/rack1/a:web.B1", false},
		{"ecr other", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/b:web.B1", true},
		{"ecr other digest", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/b@sha256:abc", true},
		{"ecr other without tag", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/b", true},
		{"ecr name prefix", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/ab:web.B1", true},
		{"ecr nested", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/a/b:1", true},
		{"ecr host case", ecr, "123456789012.DKR.ecr.us-east-1.amazonaws.com/rack1/b:web.B1", true},
		{"ecr port", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com:443/rack1/b:web.B1", true},
		{"ecr fips", ecr, "123456789012.dkr.ecr-fips.us-east-1.amazonaws.com/rack1/b:web.B1", true},
		{"ecr dual-stack", ecr, "123456789012.dkr-ecr.us-east-1.on.aws/rack1/b:web.B1", true},
		{"ecr dual-stack fips", ecr, "123456789012.dkr-ecr-fips.us-east-1.on.aws/rack1/b:web.B1", true},
		{"ecr china", "123456789012.dkr.ecr.cn-north-1.amazonaws.com.cn/rack1/a", "123456789012.dkr.ecr.cn-north-1.amazonaws.com.cn/rack1/b:1", true},
		{"ecr repository outside the rack", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/base:1", false},
		{"ecr repository with the rack name inside", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/mycorp/rack1/base:1", false},
		{"ecr docker hub cache", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/docker-hub-rack1/library/redis:7", false},
		{"ecr other rack", ecr, "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack12/b:1", false},
		{"ecr other region", ecr, "123456789012.dkr.ecr.us-west-2.amazonaws.com/rack1/b:1", false},
		{"ecr other account", ecr, "210987654321.dkr.ecr.us-east-1.amazonaws.com/rack1/b:1", false},
		{"gcp own", gcp, gcp + ":web.B1", false},
		{"gcp other", gcp, "us-east1-docker.pkg.dev/project1/rack1/b:web.B1", true},
		{"gcp other repository", gcp, "us-east1-docker.pkg.dev/project1/base/b:1", false},
		{"azure own", azure, azure + ":web.B1", false},
		{"azure other", azure, "rack1.azurecr.io/b:web.B1", true},
		{"azure other registry", azure, "other.azurecr.io/b:1", false},
		{"metal own", metal, metal + ":web.B1", false},
		{"metal other", metal, "registry.rack1.example.org/b:web.B1", true},
		{"metal host is not a pattern", metal, "registry-rack1.example.org/b:1", false},
		{"docker hub", ecr, "redis:7", false},
		{"docker hub with the same path", ecr, "rack1/b:web.B1", false},
		{"empty", ecr, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, common.OtherAppImage(tt.image, tt.repository))
		})
	}
}
